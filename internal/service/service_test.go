package service

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
)

func TestStaticCameraStartup(t *testing.T) {
	front := config.StaticCamera{ID: "front", URL: "http://127.0.0.1:18081/front"}
	back := config.StaticCamera{ID: "back", URL: "http://127.0.0.1:18082/back"}
	for _, tc := range []struct {
		name    string
		mode    model.Mode
		sources []config.StaticCamera
	}{
		{"force", model.ModeForce, []config.StaticCamera{front}},
		{"force shared session", model.ModeForce, []config.StaticCamera{front, back}},
		{"auto without control", model.ModeAuto, []config.StaticCamera{front}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Reserve a loopback port without serving any NetworkTables events.
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()

			root := t.TempDir()
			ffmpeg := filepath.Join(root, "fake-ffmpeg")
			// Log each invocation and simulate first-packet progress until stopped.
			const script = `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$0.log"
for out do :; done
printf data > "${out%/*}/000001.partial.mkv"
exec sleep 30
`
			if err := os.WriteFile(ffmpeg, []byte(script), 0755); err != nil {
				t.Fatal(err)
			}
			clk := clock.NewMockClock(time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC))
			svc, err := NewService(config.Config{
				Instance:  config.InstanceConfig{Name: "test-static"},
				NT:        config.NTConfig{ServerAddress: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port},
				Recording: config.RecordingConfig{Mode: tc.mode},
				Cameras:   config.CamerasConfig{AllowLocalhost: true, StaticSources: tc.sources},
				Media:     config.MediaConfig{FFmpegPath: ffmpeg},
				Storage:   config.StorageConfig{RecordingRoot: root, ReserveBytes: 1024},
			}, clk)
			if err != nil {
				t.Fatal(err)
			}
			defer svc.Close()
			if err := svc.Start(); err != nil {
				t.Fatal(err)
			}

			st := svc.Status()
			sessions, err := os.ReadDir(filepath.Join(root, "sessions"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.mode == model.ModeAuto {
				cam := st.Cameras[front.ID]
				if len(sessions) != 0 || st.SessionState != model.SessionIdle || cam.State != model.CameraIdle || cam.SelectedURL != front.URL {
					t.Fatalf("expected idle static camera without control, got %+v", st)
				}
				return
			}

			if st.SessionState != model.SessionActive || len(sessions) != 1 || sessions[0].Name() != st.CurrentSessionID {
				t.Fatalf("expected one active session, got %v on disk and status %+v", sessions, st)
			}
			for _, file := range []string{"session.json", ".inprogress"} {
				if _, err := os.Stat(filepath.Join(root, "sessions", st.CurrentSessionID, file)); err != nil {
					t.Fatal(err)
				}
			}

			deadline := time.Now().Add(3 * time.Second)
			for _, source := range tc.sources {
				for svc.Status().Cameras[source.ID].State != model.CameraRecording {
					if time.Now().After(deadline) {
						t.Fatalf("waiting for %s to record, got %+v", source.ID, svc.Status())
					}
					clk.Advance(500 * time.Millisecond)
					time.Sleep(10 * time.Millisecond)
				}
			}
			if got := svc.Status(); !got.Recording || got.CurrentSessionID != st.CurrentSessionID {
				t.Fatalf("expected recording in original session, got %+v", got)
			}
			log, err := os.ReadFile(ffmpeg + ".log")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(log), "\n") != len(tc.sources) {
				t.Fatalf("expected one worker per source, got %s", log)
			}
			for _, source := range tc.sources {
				if strings.Count(string(log), "-i "+source.URL+" ") != 1 {
					t.Fatalf("expected one invocation for %s, got %s", source.ID, log)
				}
			}
		})
	}
}
