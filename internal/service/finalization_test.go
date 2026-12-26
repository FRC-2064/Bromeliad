//go:build linux

package service

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

func TestFinalizeAfterLastWrite(t *testing.T) {
	for _, stop := range []string{"mode off", "shutdown"} {
		t.Run(stop, func(t *testing.T) {
			root := t.TempDir()
			// Hold the child in its SIGINT handler until the test permits the final write.
			fake := filepath.Join(root, "ffmpeg")
			const script = `#!/bin/sh
set -eu
for pattern do :; done
file=$(printf "$pattern" 1)
finish() {
	touch "$0.stopping"
	while [ ! -f "$0.release" ]; do sleep 0.01; done
	printf trailer >> "$file"
	exit 0
}
trap finish INT
printf video > "$file"
touch "$0.ready"
while :; do sleep 0.01; done
`
			if err := os.WriteFile(fake, []byte(script), 0755); err != nil {
				t.Fatal(err)
			}
			svc, err := NewService(config.Config{
				Storage: config.StorageConfig{RecordingRoot: root},
				Media:   config.MediaConfig{FFmpegPath: fake},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Run the service event loop without connecting to NetworkTables.
			svc.startEventLoop()
			svc.submit(func() {
				svc.applyEffects(svc.reducer.HandleCameraDiscovery(model.CameraCandidateSet{
					CameraID: "front", Valid: true, Selected: model.StreamCandidate{ParsedURL: "http://camera.invalid/stream"},
				}))
			})
			var closed chan struct{}
			t.Cleanup(func() {
				_ = os.WriteFile(fake+".release", nil, 0644)
				if t.Failed() {
					svc.cancel()
				}
				if closed != nil {
					<-closed
				}
				_ = svc.Close()
			})
			st, err := svc.SetMode(model.ModeForce)
			if err != nil {
				t.Fatal(err)
			}
			id := st.CurrentSessionID
			waitFor := func(path string) {
				t.Helper()
				deadline := time.Now().Add(5 * time.Second)
				for {
					if _, err := os.Stat(path); err == nil {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("timed out waiting for %s, status %+v", path, svc.Status())
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			waitFor(fake + ".ready")
			updates, unsubscribe := svc.SubscribeStatus()
			defer unsubscribe()
			if stop == "shutdown" {
				closed = make(chan struct{})
				go func() {
					defer close(closed)
					if err := svc.Close(); err != nil {
						t.Error(err)
					}
				}()
			} else if _, err := svc.SetMode(model.ModeOff); err != nil {
				t.Fatal(err)
			}
			waitFor(fake + ".stopping")
			timeout := time.After(5 * time.Second)
			for st.SessionState == model.SessionActive {
				select {
				case st = <-updates:
				case <-timeout:
					t.Fatal("missing closing status")
				}
			}
			select {
			case <-closed:
				t.Fatal("shutdown returned before the last write")
			default:
			}
			st = svc.Status()
			if st.SessionState != model.SessionClosing || st.CurrentSessionID != id {
				t.Fatalf("during final write got state %s, id %q, want closing with %q", st.SessionState, st.CurrentSessionID, id)
			}
			marker := filepath.Join(root, "sessions", id, ".inprogress")
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("missing marker during final write: %v", err)
			}
			detail, err := svc.Store().GetSession(id, st.CurrentSessionID)
			if err != nil {
				t.Fatal(err)
			}
			if !detail.Active || detail.Finalized || detail.Interrupted || detail.Manifest.Finalized {
				t.Fatalf("prematurely available for sync: %+v", detail.SessionSummary)
			}
			if err := svc.Store().DeleteSession(id, st.CurrentSessionID); !errors.Is(err, storage.ErrSessionActive) {
				t.Fatalf("session cleanup: %v", err)
			}
			if len(detail.CameraDetails) != 1 || len(detail.CameraDetails[0].Logs) != 1 {
				t.Fatalf("missing active camera log: %+v", detail.CameraDetails)
			}
			logPath := detail.CameraDetails[0].Logs[0].RelativePath
			if err := svc.Store().DeleteSessionLog(id, logPath, st.CurrentSessionID); !errors.Is(err, storage.ErrSessionActive) {
				t.Fatalf("log cleanup: %v", err)
			}

			if err := os.WriteFile(fake+".release", nil, 0644); err != nil {
				t.Fatal(err)
			}
			for st.CurrentSessionID != "" {
				select {
				case st = <-updates:
				case <-timeout:
					t.Fatal("session never finalized")
				}
			}
			if stop == "shutdown" {
				select {
				case <-closed:
				case <-timeout:
					t.Fatal("shutdown never completed")
				}
			}
			detail, err = svc.Store().GetSession(id, "")
			if err != nil {
				t.Fatal(err)
			}
			const size = int64(len("videotrailer"))
			m := detail.Manifest
			if !detail.Finalized || !m.Finalized || m.TotalSegments != 1 || m.TotalBytes != size || m.Cameras["front"].TotalBytes != size {
				t.Fatalf("incorrect final manifest: %+v", m)
			}
			if len(detail.CameraDetails) != 1 || len(detail.CameraDetails[0].Segments) != 1 {
				t.Fatalf("missing final segment: %+v", detail.CameraDetails)
			}
			seg := detail.CameraDetails[0].Segments[0]
			if seg.Partial || seg.FileName != "000001.mkv" || seg.Bytes != size ||
				seg.Sidecar == nil || seg.Sidecar.RelativeMediaFile != seg.FileName || seg.Sidecar.Bytes != size {
				t.Fatalf("incorrect final segment: %+v", seg)
			}
		})
	}
}
