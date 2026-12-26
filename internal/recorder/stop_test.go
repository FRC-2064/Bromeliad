package recorder

import (
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

func TestStopDuringRetryBackoff(t *testing.T) {
	root := t.TempDir()
	store, err := storage.NewStore(config.StorageConfig{RecordingRoot: root}, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	synctest.Test(t, func(t *testing.T) {
		cfg := config.MediaConfig{FFmpegPath: filepath.Join(root, "missing-ffmpeg"), MaxRetryBackoff: time.Minute}
		var reports []model.WorkerReport
		s := NewSupervisor(cfg, clock.NewSystemClock(), "front", "front", store, func(rep model.WorkerReport) {
			reports = append(reports, rep)
		})
		defer s.Close()
		d := model.DesiredState{Generation: 1, CameraID: "front", SessionID: "test", SelectedURL: "http://camera.invalid/", Record: true}
		s.ApplyDesired(d)
		synctest.Wait() // The failed attempt exited and the retry timer is pending.
		if len(reports) != 2 || reports[1].Kind != model.WorkerExited {
			t.Fatalf("expected a failed attempt, got %+v", reports)
		}
		d.Record = false
		s.ApplyDesired(d)
		synctest.Wait()
		if len(reports) != 3 || reports[2].Kind != model.WorkerStopped || reports[2].SessionID != d.SessionID || reports[2].Generation != d.Generation {
			t.Fatalf("missing stop acknowledgment: %+v", reports)
		}
	})
}
