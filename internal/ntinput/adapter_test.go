package nt4input

import (
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/controller"
	"github.com/FRC-2064/Bromeliad/internal/model"
	nt4 "github.com/levifitzpatrick1/go-nt4"
)

func subscriptionFailure(a *Adapter, isFMS bool) {
	errs := make(chan error, 1)
	errs <- nt4.ErrSubscriptionOverflow
	close(errs)
	a.wg.Add(1)
	a.consumeSubscription(nil, errs, isFMS)
}

func TestMatchUpdatesAndControlLoss(t *testing.T) {
	clk := clock.NewMockClock(time.Unix(100, 0))
	cfg := config.Config{}
	cfg.Recording.Mode = model.ModeAuto
	r := controller.NewReducer(cfg, clk, "test")
	a := &Adapter{
		ctx:       t.Context(),
		fmsParser: NewFMSParser(false),
		onControl: func(k model.ControlKnowledge, m model.MatchMetadata) {
			r.HandleControl(k, m)
		},
		onMetadata: func(m model.MatchMetadata) {
			effects := r.HandleMetadata(m)
			if len(effects) != 1 || effects[0].Kind != controller.EffectNotifyStatus {
				t.Fatalf("expected only a status update, got %+v", effects)
			}
		},
	}
	send := func(kind nt4.EventKind, field string, value any) {
		a.handleEvent(nt4.Event{
			Kind:       kind,
			Topic:      nt4.TopicSnapshot{Name: "/FMSInfo/" + field},
			Epoch:      1,
			ReceivedAt: clk.Now(),
			Sample:     nt4.Sample{Value: value, Timestamp: clk.Now().UnixMicro()},
		}, true)
	}

	send(nt4.ValueReceived, "MatchType", int64(model.MatchTypeQualification))
	if got := r.Status(); got.Control.State != model.ControlUnknown || got.Metadata.MatchType != model.MatchTypeQualification {
		t.Fatalf("metadata before control: %+v, control %+v", got.Metadata, got.Control)
	}
	send(nt4.ValueReceived, "FMSControlData", int64(0x21))
	start := r.Status()
	if start.Control.State != model.ControlKnownCurrent || start.SessionState != model.SessionActive {
		t.Fatalf("control failed to start a session: %+v", start)
	}
	clk.Advance(time.Minute)
	send(nt4.ValueReceived, "MatchNumber", int64(42))
	send(nt4.ValueReceived, "EventName", "Test Event")
	want := start.Metadata
	want.MatchNumber = 42
	want.EventName = "Test Event"
	if got := r.Status(); got.Metadata != want || got.Control != start.Control || got.CurrentSessionID != start.CurrentSessionID {
		t.Errorf("late metadata: got %+v, control %+v, want %+v, control %+v", got.Metadata, got.Control, want, start.Control)
	}

	subscriptionFailure(a, false)
	if got := r.Status().Control; got != start.Control {
		t.Errorf("camera subscription failure changed control: %+v", got)
	}
	send(nt4.ServerUnannounced, "EventName", nil)
	if got := r.Status().Control; got != start.Control {
		t.Errorf("metadata unannounce changed control: %+v", got)
	}
	send(nt4.LocalInvalidated, "MatchNumber", nil)
	if got := r.Status().Control; got != start.Control {
		t.Errorf("metadata invalidation changed control: %+v", got)
	}

	send(nt4.ServerUnannounced, "FMSControlData", nil)
	lost := r.Status().Control
	if lost.State != model.ControlUnknown {
		t.Fatalf("control unannounce left control %+v", lost)
	}
	send(nt4.ValueReceived, "ReplayNumber", int64(1))
	want.ReplayNumber = 1
	if got := r.Status(); got.Control != lost || got.Metadata != want {
		t.Errorf("metadata during outage: %+v, control %+v", got.Metadata, got.Control)
	}
	for _, eff := range r.HandleShutdown() {
		if eff.Kind == controller.EffectFinalizeSession {
			if eff.SessionID != start.CurrentSessionID || eff.MatchMeta != want {
				t.Fatalf("finalized wrong session or metadata: %+v", eff)
			}
			return
		}
	}
	t.Fatal("missing session finalization")
}

func TestControlSourceFailure(t *testing.T) {
	var state model.ControlKnowledgeState
	a := &Adapter{
		ctx:       t.Context(),
		fmsParser: NewFMSParser(false),
		onControl: func(k model.ControlKnowledge, _ model.MatchMetadata) {
			state = k.State
		},
	}
	topic := nt4.TopicSnapshot{Name: "/FMSInfo/FMSControlData"}
	sample := nt4.Event{Kind: nt4.ValueReceived, Topic: topic, Sample: nt4.Sample{Value: int64(0x21)}}
	a.handleEvent(sample, true)
	a.handleEvent(nt4.Event{Kind: nt4.LocalInvalidated, Topic: topic}, true)
	if state != model.ControlUnknown {
		t.Errorf("local control invalidation left control %q", state)
	}
	a.handleEvent(sample, true)
	if state != model.ControlKnownCurrent {
		t.Fatalf("fresh control sample left control %q", state)
	}
	subscriptionFailure(a, true)
	if state != model.ControlUnknown {
		t.Errorf("FMS subscription failure left control %q", state)
	}
}
