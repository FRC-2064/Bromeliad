package controller

import (
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
)

func newTestReducer(t *testing.T, clk clock.Clock) *Reducer {
	t.Helper()
	cfg := config.Config{}
	norm, err := config.NormalizeConfig(cfg)
	if err != nil {
		t.Fatalf("NormalizeConfig: %v", err)
	}
	return NewReducer(norm, clk, "test-boot-id")
}

// T01: Initial and repeated intent, truthful recording boolean
func TestT01_InitialAndRepeatedIntent(t *testing.T) {
	start := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	clk := clock.NewMockClock(start)
	r := newTestReducer(t, clk)

	// Register a camera candidate
	camID := model.CameraID("/CameraPublisher/Front/streams")
	r.HandleCameraDiscovery(model.CameraCandidateSet{
		CameraID: camID,
		Revision: 1,
		Selected: model.StreamCandidate{
			RawURL:    "mjpg:http://10.20.64.2:1181/?action=stream",
			ParsedURL: "http://10.20.64.2:1181/?action=stream",
		},
		Valid: true,
	})

	// Before control: Idle, Recording=false
	status := r.Status()
	if status.SessionState != model.SessionIdle {
		t.Fatalf("expected SessionIdle, got %v", status.SessionState)
	}
	if status.Recording {
		t.Fatal("recording should be false while idle")
	}

	// Trigger true (Enabled)
	meta := model.MatchMetadata{
		ControlValid:   true,
		RawControlData: model.ControlEnabled,
	}
	effs := r.HandleControl(model.ControlKnowledge{State: model.ControlKnownCurrent, Epoch: 1}, meta)

	// Should start session and request camera start
	var startedSession bool
	var desiredRecord bool
	for _, eff := range effs {
		if eff.Kind == EffectStartSession {
			startedSession = true
		}
		if eff.Kind == EffectApplyCameraDesired && eff.DesiredState.Record {
			desiredRecord = true
		}
	}
	if !startedSession || !desiredRecord {
		t.Fatalf("expected session start and camera desired start, got: %+v", effs)
	}

	// But Recording must STILL be false until first packet arrives! (Truthful recording)
	status = r.Status()
	if status.Recording {
		t.Fatal("recording must NOT be true before first packet arrives")
	}

	// Worker reports first packet
	r.HandleWorkerReport(model.WorkerReport{
		Kind:       model.WorkerFirstPacket,
		CameraID:   camID,
		Generation: 1,
	})

	// Now Recording is true!
	status = r.Status()
	if !status.Recording {
		t.Fatal("recording should be true after first packet progress")
	}

	// Repeated true: should NOT create another session or restart camera
	effs2 := r.HandleControl(model.ControlKnowledge{State: model.ControlKnownCurrent, Epoch: 1}, meta)
	for _, eff := range effs2 {
		if eff.Kind == EffectStartSession {
			t.Fatal("unexpected second session created on repeated true")
		}
	}
}

// T02: Trigger / Linger truth table and duplicate false
func TestT02_TriggerAndLingerTruthTable(t *testing.T) {
	start := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	clk := clock.NewMockClock(start)
	r := newTestReducer(t, clk)

	camID := model.CameraID("/CameraPublisher/Front/streams")
	r.HandleCameraDiscovery(model.CameraCandidateSet{
		CameraID: camID,
		Revision: 1,
		Selected: model.StreamCandidate{ParsedURL: "http://10.20.64.2:1181/?action=stream"},
		Valid:    true,
	})

	// Start recording via FMSAttached
	r.HandleControl(
		model.ControlKnowledge{State: model.ControlKnownCurrent, Epoch: 1},
		model.MatchMetadata{ControlValid: true, RawControlData: model.ControlFMSAttached},
	)
	r.HandleWorkerReport(model.WorkerReport{Kind: model.WorkerFirstPacket, CameraID: camID, Generation: 1})

	if r.Status().SessionState != model.SessionActive {
		t.Fatal("expected session active")
	}

	// FMSAttached cleared (trigger becomes false) -> enter 20s linger
	r.HandleControl(
		model.ControlKnowledge{State: model.ControlKnownCurrent, Epoch: 1},
		model.MatchMetadata{ControlValid: true, RawControlData: 0},
	)
	if !r.lingerActive {
		t.Fatal("expected linger active after trigger clears")
	}
	firstDeadline := r.lingerDeadline

	// Advance 5 seconds
	clk.Advance(5 * time.Second)
	r.HandleTick(clk.Now())

	// Duplicate false arrives: must NOT reset or extend the linger deadline
	r.HandleControl(
		model.ControlKnowledge{State: model.ControlKnownCurrent, Epoch: 1},
		model.MatchMetadata{ControlValid: true, RawControlData: 0},
	)
	if !r.lingerDeadline.Equal(firstDeadline) {
		t.Fatalf("duplicate false extended deadline: was %v, now %v", firstDeadline, r.lingerDeadline)
	}

	// Advance past 20s linger (16 more seconds)
	clk.Advance(16 * time.Second)
	effs := r.HandleTick(clk.Now())

	st := r.Status()
	if st.SessionState != model.SessionClosing || st.CurrentSessionID == "" {
		t.Fatalf("expected session closing after linger, got %+v", st)
	}
	if len(effs) != 2 || effs[0].Kind != EffectApplyCameraDesired || effs[0].DesiredState.Record ||
		effs[0].DesiredState.SessionID != st.CurrentSessionID || effs[1].Kind != EffectNotifyStatus {
		t.Fatalf("expected only camera stop and status, got %+v", effs)
	}

	effs = r.HandleWorkerReport(model.WorkerReport{
		Kind: model.WorkerStopped, CameraID: camID, Generation: 1, SessionID: st.CurrentSessionID,
	})
	var finalized bool
	for _, eff := range effs {
		if eff.Kind == EffectFinalizeSession {
			finalized = true
		}
	}
	if !finalized {
		t.Fatal("expected session finalization after linger expiration")
	}
	if r.Status().SessionState != model.SessionIdle {
		t.Fatalf("expected SessionIdle after linger expiry, got %v", r.Status().SessionState)
	}
}

// T04: Outage continuity for capturing cameras
func TestT04_OutageContinuity(t *testing.T) {
	start := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	clk := clock.NewMockClock(start)
	r := newTestReducer(t, clk)

	cam1 := model.CameraID("/CameraPublisher/Front/streams")
	cam2 := model.CameraID("/CameraPublisher/Back/streams")

	r.HandleCameraDiscovery(model.CameraCandidateSet{
		CameraID: cam1,
		Revision: 1,
		Selected: model.StreamCandidate{ParsedURL: "http://10.20.64.2:1181/?action=stream"},
		Valid:    true,
	})

	// Start recording
	r.HandleControl(
		model.ControlKnowledge{State: model.ControlKnownCurrent, Epoch: 1},
		model.MatchMetadata{ControlValid: true, RawControlData: model.ControlEnabled},
	)

	// Cam1 reports progress
	r.HandleWorkerReport(model.WorkerReport{Kind: model.WorkerFirstPacket, CameraID: cam1, Generation: 1})

	// NetworkTables disconnects: control becomes ControlUnknown
	r.HandleControl(model.ControlKnowledge{State: model.ControlUnknown, Reason: "NT disconnected"}, model.MatchMetadata{})

	// Cam1 was capturing, so it must continue capturing under continue-existing policy!
	status := r.Status()
	if status.SessionState != model.SessionActive {
		t.Fatalf("expected session to remain active during outage, got %v", status.SessionState)
	}

	// Late camera 2 appears during outage: should NOT be started automatically while control is unknown
	effs := r.HandleCameraDiscovery(model.CameraCandidateSet{
		CameraID: cam2,
		Revision: 1,
		Selected: model.StreamCandidate{ParsedURL: "http://10.20.64.2:1182/?action=stream"},
		Valid:    true,
	})
	for _, eff := range effs {
		if eff.Kind == EffectApplyCameraDesired && eff.DesiredState.CameraID == cam2 && eff.DesiredState.Record {
			t.Fatal("late camera should not be admitted during control outage")
		}
	}
}

// T05: Constant control is not a heartbeat
func TestT05_ConstantControlIsNotHeartbeat(t *testing.T) {
	start := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	clk := clock.NewMockClock(start)
	r := newTestReducer(t, clk)

	cam := model.CameraID("/CameraPublisher/Front/streams")
	r.HandleCameraDiscovery(model.CameraCandidateSet{
		CameraID: cam,
		Revision: 1,
		Selected: model.StreamCandidate{ParsedURL: "http://10.20.64.2:1181/?action=stream"},
		Valid:    true,
	})

	// Start recording
	r.HandleControl(
		model.ControlKnowledge{State: model.ControlKnownCurrent, Epoch: 1},
		model.MatchMetadata{ControlValid: true, RawControlData: model.ControlEnabled},
	)
	r.HandleWorkerReport(model.WorkerReport{Kind: model.WorkerFirstPacket, CameraID: cam, Generation: 1})

	// Advance 10 minutes without any new control messages arriving
	clk.Advance(10 * time.Minute)
	r.HandleTick(clk.Now())

	// Recording must STILL be active because FMS control is change-only state!
	status := r.Status()
	if status.SessionState != model.SessionActive {
		t.Fatalf("expected session to stay active after 10m of constant control, got %v", status.SessionState)
	}
	if !status.DesiredRecording {
		t.Fatal("desired recording should stay true")
	}
}

// Disk safety overrides everything
func TestDiskSafetyOverridesForceMode(t *testing.T) {
	start := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	clk := clock.NewMockClock(start)
	r := newTestReducer(t, clk)

	// Set Force mode
	r.HandleModeOverride(model.ModeForce)
	if r.Status().SessionState != model.SessionActive {
		t.Fatal("expected session active in force mode")
	}

	// Trip disk safety
	effs := r.HandleDiskStatus(model.DiskStatus{Mounted: true, Writable: true, ReserveSufficient: false})
	var finalized bool
	for _, eff := range effs {
		if eff.Kind == EffectFinalizeSession {
			finalized = true
		}
	}
	if !finalized {
		t.Fatal("expected session finalization when disk reserve fails, even in force mode")
	}
	if r.Status().SessionState != model.SessionBlocked {
		t.Fatalf("expected SessionBlocked, got %v", r.Status().SessionState)
	}
}

func TestClosingWaitsForAllSupervisorsBeforeRestart(t *testing.T) {
	r := newTestReducer(t, clock.NewMockClock(time.Now()))
	for _, id := range []model.CameraID{"front", "rear"} {
		r.HandleCameraDiscovery(model.CameraCandidateSet{
			CameraID: id, Valid: true, Selected: model.StreamCandidate{ParsedURL: "http://camera.invalid/stream"},
		})
	}
	r.HandleModeOverride(model.ModeForce)
	id := r.Status().CurrentSessionID
	checkClosing := func(effects []Effect) {
		t.Helper()
		for _, eff := range effects {
			if eff.Kind != EffectNotifyStatus {
				t.Fatalf("unexpected effect while waiting for stops: %+v", eff)
			}
		}
		if st := r.Status(); st.SessionState != model.SessionClosing || st.CurrentSessionID != id {
			t.Fatalf("lost closing session %s: %+v", id, st)
		}
	}

	// Removal must not hide an outstanding worker from the session close.
	stops := make(map[model.CameraID]bool)
	for _, effects := range [][]Effect{
		r.HandleCameraRemoval("front"),
		r.HandleDiskStatus(model.DiskStatus{Mounted: true, Writable: true}),
	} {
		for _, eff := range effects {
			switch eff.Kind {
			case EffectApplyCameraDesired:
				d := eff.DesiredState
				if d.Record || d.SessionID != id || stops[d.CameraID] {
					t.Fatalf("unexpected camera request: %+v", d)
				}
				stops[d.CameraID] = true
			case EffectNotifyStatus:
			default:
				t.Fatalf("unexpected effect before stop acknowledgments: %+v", eff)
			}
		}
	}
	if !stops["front"] || !stops["rear"] {
		t.Fatalf("missing stop requests: %v", stops)
	}
	checkClosing(r.HandleDiskStatus(model.DiskStatus{Mounted: true, Writable: true, ReserveSufficient: true}))

	// A prior attempt may exit and retry before the supervisor reads the stop.
	for _, kind := range []model.WorkerReportKind{model.WorkerExited, model.WorkerStarted, model.WorkerProgress, model.WorkerSegmentClosed} {
		checkClosing(r.HandleWorkerReport(model.WorkerReport{Kind: kind, CameraID: "front", Generation: 1, SessionID: id}))
	}
	ack := model.WorkerReport{Kind: model.WorkerStopped, CameraID: "rear", Generation: 1, SessionID: id}
	checkClosing(r.HandleWorkerReport(ack))
	checkClosing(r.HandleWorkerReport(ack))
	ack.CameraID = "front"
	ack.Generation = 0
	checkClosing(r.HandleWorkerReport(ack))
	ack.Generation = 1
	ack.SessionID = "stale"
	checkClosing(r.HandleWorkerReport(ack))

	ack.SessionID = id
	effs := r.HandleWorkerReport(ack)
	if len(effs) < 2 || effs[0].Kind != EffectFinalizeSession || effs[0].SessionID != id ||
		effs[0].StopReason != "storage safety stop" || effs[1].Kind != EffectStartSession || effs[1].SessionID == id {
		t.Fatalf("expected original stop reason and finalization before restart: %+v", effs)
	}
	if late := r.HandleWorkerReport(ack); len(late) != 0 {
		t.Fatalf("accepted stale stop after restart: %+v", late)
	}
}
