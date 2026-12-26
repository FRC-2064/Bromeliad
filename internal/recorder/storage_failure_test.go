package recorder

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

func TestFailedSegmentCommits(t *testing.T) {
	store, err := storage.NewStore(config.StorageConfig{RecordingRoot: t.TempDir()}, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const id = "storage-failure"
	if err := store.InitSession(id, model.SessionManifest{SessionID: id}); err != nil {
		t.Fatal(err)
	}
	dir, err := store.InitCameraAttempt(id, "front", 1)
	if err != nil {
		t.Fatal(err)
	}
	// Pre-stage three segments for an immediately exiting subprocess. Block the
	// first rotation's rename and the final sidecar, leaving the middle valid.
	for _, name := range []string{"000001.partial.mkv", "000002.partial.mkv", "000003.partial.mkv"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("video"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"000001.mkv", "000003.segment.json"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	collector := newReportCollector()
	s := Supervisor{
		ctx: context.Background(), clk: clock.NewSystemClock(), store: store,
		cameraID: "front", safeDirName: "front", onReport: collector.handle,
		cfg: config.MediaConfig{FFmpegPath: "/bin/true"},
	}
	cancel, done, _ := s.spawnAttempt(model.DesiredState{Generation: 1, SessionID: id}, 1)
	defer cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("attempt did not exit")
	}

	var closed, failures int
	for _, rep := range collector.snapshot() {
		if rep.Kind == model.WorkerSegmentClosed {
			closed++
			if rep.Segment == nil || rep.Segment.Sequence != 2 {
				t.Errorf("reported failed commit as closed: %+v", rep.Segment)
			}
		}
		if rep.Kind == model.WorkerSegmentFailed {
			failures++
			if rep.SessionID != id || rep.CameraID != "front" || rep.Generation != 1 || rep.AttemptID != 1 ||
				rep.Error == nil || !strings.Contains(rep.Error.Error(), "segment") || rep.Segment != nil {
				t.Errorf("missing commit context: %+v", rep)
			}
		}
	}
	if closed != 1 || failures != 2 {
		t.Errorf("closed=%d failures=%d, want 1 and 2", closed, failures)
	}
	for _, name := range []string{"000001.partial.mkv", "000002.mkv", "000003.mkv"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != "video" {
			t.Errorf("recoverable media %s: %q, %v", name, data, err)
		}
	}
	if err := store.FinalizeSession(id, model.SessionManifest{}); err != nil {
		t.Fatal(err)
	}
	detail, err := store.GetSession(id, "")
	if err != nil {
		t.Fatal(err)
	}
	if detail.TotalSegments != 1 || detail.Manifest.TotalSegments != 1 || detail.TotalBytes != 5 || detail.Manifest.TotalBytes != 5 {
		t.Errorf("catalog and manifest should count only the successful commit: %+v", detail.SessionSummary)
	}
	segments := detail.CameraDetails[0].Segments
	if len(segments) != 3 || !segments[0].Partial || segments[1].Partial || !segments[2].Partial {
		t.Errorf("expected both incomplete files to remain available: %+v", segments)
	}
}
