package recorder

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/controller"
	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

func TestSegmentProgressAccounting(t *testing.T) {
	for _, scenario := range []string{"stalled", "rotation", "quick exit"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				testSegmentProgress(t, scenario)
			})
		})
	}
}

func testSegmentProgress(t *testing.T, scenario string) {
	const id model.CameraID = "test-camera"
	clk := clock.NewMockClock(time.Unix(1, 0))
	cfg := config.Config{}
	cfg.Storage.RecordingRoot = t.TempDir()
	cfg.Media.WatchdogTimeout = 3 * time.Second
	cfg.Cameras.MaxAdmitted = 1
	cfg.Recording.Mode = model.ModeForce
	r := controller.NewReducer(cfg, clk, "test")
	r.HandleCameraDiscovery(model.CameraCandidateSet{CameraID: id, Valid: true})
	d := model.DesiredState{CameraID: id, Generation: 1, SessionID: r.Status().CurrentSessionID}

	store, err := storage.NewStore(cfg.Storage, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	dir, err := store.InitCameraAttempt(d.SessionID, "camera", 1)
	if err != nil {
		t.Fatal(err)
	}
	write := func(seq, size int) {
		t.Helper()
		path := filepath.Join(dir, fmt.Sprintf("%06d.partial.mkv", seq))
		if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
	}

	var deltas, closed []int64
	s := &Supervisor{cfg: cfg.Media, clk: clk, cameraID: id, safeDirName: "camera", store: store}
	s.onReport = func(rep model.WorkerReport) {
		switch rep.Kind {
		case model.WorkerFirstPacket, model.WorkerProgress:
			if (rep.Kind == model.WorkerFirstPacket) != (len(deltas) == 0) {
				t.Errorf("unexpected progress kind %v after deltas %v", rep.Kind, deltas)
			}
			deltas = append(deltas, rep.ProgressBytes)
		case model.WorkerSegmentClosed:
			closed = append(closed, rep.Segment.Bytes)
		}
		r.HandleWorkerReport(rep)
	}
	exit := make(chan error)
	go s.monitorAttempt(d, 1, dir, exit)
	// Wait for ticker setup, then let each poll finish before checking the watchdog.
	synctest.Wait()
	poll := func() {
		clk.Advance(500 * time.Millisecond)
		synctest.Wait()
		r.HandleTick(clk.Now())
	}

	write(1, 1024)
	wantDeltas := []int64{1024}
	wantClosed := []int64{1024}
	switch scenario {
	case "stalled":
		poll()
		lastGrowth := clk.Now()
		if cam := r.Status().Cameras[id]; cam.TotalBytes != 1024 || cam.Health != model.CaptureProgressing {
			t.Errorf("after first packet: %+v", cam)
		}
		for range 10 {
			poll()
		}
		status := r.Status()
		cam := status.Cameras[id]
		if status.Recording || cam.Health != model.CaptureStalled || cam.TotalBytes != 1024 || !cam.LastProgressAt.Equal(lastGrowth) {
			t.Errorf("after ten unchanged polls: recording=%t camera=%+v", status.Recording, cam)
		}
	case "rotation":
		poll()
		write(1, 1152)
		poll()
		if cam := r.Status().Cameras[id]; cam.TotalBytes != 1152 || !cam.LastProgressAt.Equal(clk.Now()) {
			t.Errorf("after growth: %+v", cam)
		}
		write(1, 1280)
		write(2, 64)
		write(3, 32)
		poll()
		write(3, 48)
		wantDeltas = []int64{1024, 128, 128, 64, 32, 16}
		wantClosed = []int64{1280, 64, 48}
	case "quick exit":
		write(2, 128)
		write(3, 48)
		wantDeltas = []int64{1024, 128, 48}
		wantClosed = wantDeltas
	}
	close(exit)
	synctest.Wait()
	if !slices.Equal(deltas, wantDeltas) || !slices.Equal(closed, wantClosed) {
		t.Errorf("progress deltas %v, closed sizes %v, want %v and %v", deltas, closed, wantDeltas, wantClosed)
	}
	var total int64
	for _, size := range wantClosed {
		total += size
	}
	if cam := r.Status().Cameras[id]; cam.TotalBytes != total || cam.TotalSegments != uint64(len(wantClosed)) {
		t.Errorf("after exit: %d bytes in %d segments, want %d in %d", cam.TotalBytes, cam.TotalSegments, total, len(wantClosed))
	}
}
