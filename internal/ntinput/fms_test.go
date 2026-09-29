package nt4input

import (
	"math"
	"testing"

	"github.com/FRC-2064/Bromeliad/internal/model"
)

func TestFMSParserControlData(t *testing.T) {
	p := NewFMSParser(false)

	// Valid control word: 0x11 (Enabled | FMSAttached)
	ok := p.ParseTopicUpdate("/FMSInfo/FMSControlData", int64(0x11), 1, 1000)
	if !ok {
		t.Fatal("expected ParseTopicUpdate to return true")
	}
	meta := p.CurrentMetadata()
	if !meta.ControlValid {
		t.Fatal("expected ControlValid true")
	}
	if meta.RawControlData != 0x11 {
		t.Fatalf("expected RawControlData 0x11, got 0x%x", meta.RawControlData)
	}

	// Negative value should be rejected
	p.ParseTopicUpdate("/FMSInfo/FMSControlData", int64(-1), 1, 2000)
	meta = p.CurrentMetadata()
	if meta.ControlValid {
		t.Fatal("expected ControlValid false for negative value")
	}

	// Float rejected when numericCompatibility is false
	p.ParseTopicUpdate("/FMSInfo/FMSControlData", float64(0x11), 1, 3000)
	meta = p.CurrentMetadata()
	if meta.ControlValid {
		t.Fatal("expected ControlValid false for float when numericCompatibility is false")
	}

	// Float accepted when numericCompatibility is true and value is integral
	pCompat := NewFMSParser(true)
	pCompat.ParseTopicUpdate("/FMSInfo/FMSControlData", float64(0x11), 1, 4000)
	metaCompat := pCompat.CurrentMetadata()
	if !metaCompat.ControlValid || metaCompat.RawControlData != 0x11 {
		t.Fatalf("expected ControlValid true for integral float, got %+v", metaCompat)
	}

	// Fractional float rejected even with numericCompatibility
	pCompat.ParseTopicUpdate("/FMSInfo/FMSControlData", float64(1.5), 1, 5000)
	metaCompat = pCompat.CurrentMetadata()
	if metaCompat.ControlValid {
		t.Fatal("expected ControlValid false for fractional float")
	}

	// NaN and Inf rejected
	pCompat.ParseTopicUpdate("/FMSInfo/FMSControlData", math.NaN(), 1, 6000)
	if pCompat.CurrentMetadata().ControlValid {
		t.Fatal("expected ControlValid false for NaN")
	}
}

func TestFMSParserMatchMetadata(t *testing.T) {
	p := NewFMSParser(false)

	p.ParseTopicUpdate("/FMSInfo/EventName", "2026cmp", 1, 100)
	p.ParseTopicUpdate("/FMSInfo/MatchNumber", int64(42), 1, 200)
	p.ParseTopicUpdate("/FMSInfo/ReplayNumber", int64(1), 1, 300)
	p.ParseTopicUpdate("/FMSInfo/MatchType", int64(model.MatchTypeQualification), 1, 400)
	p.ParseTopicUpdate("/FMSInfo/StationNumber", int64(2), 1, 500)
	p.ParseTopicUpdate("/FMSInfo/IsRedAlliance", true, 1, 600)

	meta := p.CurrentMetadata()
	if meta.EventName != "2026cmp" {
		t.Errorf("EventName = %q, want '2026cmp'", meta.EventName)
	}
	if meta.MatchNumber != 42 {
		t.Errorf("MatchNumber = %d, want 42", meta.MatchNumber)
	}
	if meta.ReplayNumber != 1 {
		t.Errorf("ReplayNumber = %d, want 1", meta.ReplayNumber)
	}
	if meta.MatchType != model.MatchTypeQualification {
		t.Errorf("MatchType = %v, want Qualification", meta.MatchType)
	}
	if meta.StationNumber != 2 {
		t.Errorf("StationNumber = %d, want 2", meta.StationNumber)
	}
	if !meta.IsRedAlliance || !meta.AllianceValid {
		t.Errorf("expected Red Alliance true and valid")
	}
	if meta.Label() != "Qualification_42_Replay_1" {
		t.Errorf("Label = %q, want 'Qualification_42_Replay_1'", meta.Label())
	}
}
