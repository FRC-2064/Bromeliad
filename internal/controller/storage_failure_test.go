package controller

import (
	"errors"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/model"
)

func TestSegmentFailureHealthAndRecovery(t *testing.T) {
	clk := clock.NewMockClock(time.Now())
	r := newTestReducer(t, clk)
	const cam = "front"
	r.HandleCameraDiscovery(model.CameraCandidateSet{CameraID: cam, Valid: true})
	r.HandleModeOverride(model.ModeForce)
	id := r.Status().CurrentSessionID
	report := func(kind model.WorkerReportKind, err error) {
		rep := model.WorkerReport{
			Kind: kind, Generation: 1, SessionID: id, CameraID: cam, Error: err,
		}
		if kind == model.WorkerSegmentClosed {
			rep.Segment = &model.SegmentReport{Sequence: 2, Bytes: 5}
		}
		if kind == model.WorkerProgress {
			rep.ProgressBytes = 1
		}
		r.HandleWorkerReport(rep)
	}
	report(model.WorkerFirstPacket, nil)
	writeErr := errors.New("commit segment 1: rename failed")
	report(model.WorkerSegmentFailed, writeErr)
	report(model.WorkerProgress, nil)
	clk.Advance(time.Minute)
	r.HandleTick(clk.Now())
	st := r.Status()
	c := st.Cameras[cam]
	if st.Recording || st.ErrorCount != 1 || c.TotalSegments != 0 || c.Health != model.CaptureFailed || c.LastError != writeErr.Error() {
		t.Fatalf("failed commit should remain visible: %+v", st)
	}

	report(model.WorkerProgress, nil)
	report(model.WorkerSegmentClosed, nil)
	st = r.Status()
	if !st.Recording || st.Cameras[cam].TotalSegments != 1 || st.ErrorCount != 1 {
		t.Fatalf("expected recovery on the next successful commit: %+v", st)
	}

	report(model.WorkerSegmentFailed, writeErr)
	report(model.WorkerExited, errors.New("exit status 1"))
	if c := r.Status().Cameras[cam]; c.LastError != writeErr.Error() || c.TotalSegments != 1 {
		t.Errorf("exit obscured failed commit: %+v", c)
	}
	for _, eff := range r.HandleModeOverride(model.ModeOff) {
		if eff.Kind == EffectFinalizeSession {
			t.Fatal("finalized before stop acknowledgment")
		}
	}
	for _, eff := range r.HandleWorkerReport(model.WorkerReport{
		Kind: model.WorkerStopped, CameraID: cam, Generation: 1, SessionID: id,
	}) {
		if eff.Kind == EffectFinalizeSession {
			if eff.ErrorCount != 2 {
				t.Fatalf("expected both commit failures in the manifest, got %d", eff.ErrorCount)
			}
			return
		}
	}
	t.Fatal("missing finalize effect")
}
