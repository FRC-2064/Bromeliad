package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
)

func TestSessionManifestFailure(t *testing.T) {
	for _, phase := range []string{"initialize", "finalize"} {
		t.Run(phase, func(t *testing.T) {
			cfg := config.Config{Storage: config.StorageConfig{RecordingRoot: t.TempDir(), ReserveBytes: 1}}
			s, err := NewService(cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Run effects synchronously without starting NetworkTables.
			defer s.store.Close()
			defer s.adapter.Close()
			defer s.cancel()
			defer func() {
				for _, sup := range s.supervisors {
					_ = sup.Close()
				}
			}()
			if phase == "initialize" {
				s.applyEffects(s.reducer.HandleCameraDiscovery(model.CameraCandidateSet{CameraID: "front", Valid: true}))
			}
			effects := s.reducer.HandleModeOverride(model.ModeForce)
			id := s.reducer.Status().CurrentSessionID
			dir := filepath.Join(s.store.Root(), "sessions", id)
			manifest := filepath.Join(dir, "session.json")
			if phase == "finalize" {
				s.applyEffects(effects)
				if err := os.Rename(manifest, manifest+".saved"); err != nil {
					t.Fatal(err)
				}
				effects = s.reducer.HandleModeOverride(model.ModeOff)
			}
			// A directory blocks atomic replacement even when the tests run as root.
			if err := os.MkdirAll(manifest, 0755); err != nil {
				t.Fatal(err)
			}
			updates, unsubscribe := s.SubscribeStatus()
			defer unsubscribe()
			if err := s.applyEffects(effects); err == nil || !strings.Contains(err.Error(), phase) {
				t.Fatalf("expected %s error, got %v", phase, err)
			}
			select {
			case update := <-updates:
				if update.SessionState != model.SessionBlocked {
					t.Errorf("published stale session state %q", update.SessionState)
				}
			default:
				t.Fatal("missing session failure notification")
			}
			for _, st := range []model.ServiceStatus{s.Status(), s.reducer.Status()} {
				if st.SessionState != model.SessionBlocked || st.DesiredRecording || st.Recording ||
					st.CurrentSessionID != "" || st.Disk.Writable || st.ErrorCount != 1 || !strings.Contains(st.DesiredReason, id) {
					t.Errorf("failed %s status: %+v", phase, st)
				}
			}
			s.applyEffects(s.reducer.HandleTick(s.clk.Now()))
			if s.Status().SessionState != model.SessionBlocked || len(s.supervisors) != 0 {
				t.Errorf("failure was lost or a camera started: %+v", s.Status())
			}
			interrupted, err := s.store.ScanInterrupted("")
			if err != nil || len(interrupted) != 1 || interrupted[0].SessionID != id {
				t.Fatalf("interrupted sessions: %+v, %v", interrupted, err)
			}
			s.applyEffects(s.reducer.HandleDiskStatus(s.store.CheckDisk()))
			if phase == "initialize" {
				if st := s.Status(); st.SessionState != model.SessionActive || st.CurrentSessionID == id || len(s.supervisors) != 1 || st.ErrorCount != 1 {
					t.Errorf("expected a fresh session after recovery: %+v", st)
				}
			} else if st := s.Status(); st.SessionState != model.SessionBlocked || !strings.Contains(st.DesiredReason, id) {
				t.Errorf("free space check hid the finalization failure: %+v", st)
			}
		})
	}
}

// A failed final write must unblock Close and return its error to the caller.
func TestShutdownReturnsFinalizationError(t *testing.T) {
	root := t.TempDir()
	s, err := NewService(config.Config{Storage: config.StorageConfig{RecordingRoot: root, ReserveBytes: 1}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.startEventLoop()
	t.Cleanup(func() { s.cancel(); s.wg.Wait(); _ = s.adapter.Close(); _ = s.store.Close() })
	st, err := s.SetMode(model.ModeForce)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "sessions", st.CurrentSessionID)
	manifest := filepath.Join(dir, "session.json")
	if err := os.Rename(manifest, manifest+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(manifest, 0755); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Close() }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "finalize session") {
			t.Fatalf("shutdown returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown stalled after failed finalization")
	}
	if _, err := os.Stat(filepath.Join(dir, ".inprogress")); err != nil {
		t.Fatal(err)
	}
}
