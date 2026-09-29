package model

import (
	"testing"
	"time"
)

func TestMatchMetadataLabel(t *testing.T) {
	tests := []struct {
		meta MatchMetadata
		want string
	}{
		{
			meta: MatchMetadata{MatchNumber: 0},
			want: "Unidentified",
		},
		{
			meta: MatchMetadata{
				MatchType:   MatchTypeQualification,
				MatchNumber: 42,
			},
			want: "Qualification_42",
		},
		{
			meta: MatchMetadata{
				MatchType:    MatchTypeElimination,
				MatchNumber:  3,
				ReplayNumber: 1,
			},
			want: "Elimination_3_Replay_1",
		},
		{
			meta: MatchMetadata{
				MatchType:   MatchTypePractice,
				MatchNumber: 1,
			},
			want: "Practice_1",
		},
	}

	for _, tt := range tests {
		got := tt.meta.Label()
		if got != tt.want {
			t.Errorf("Label() = %q, want %q", got, tt.want)
		}
	}
}

func TestControlWordMasks(t *testing.T) {
	// Bit definitions:
	// Enabled: 0x01
	// Autonomous: 0x02
	// Test: 0x04
	// EmergencyStop: 0x08
	// FMSAttached: 0x10
	// DSAttached: 0x20
	word := ControlEnabled | ControlFMSAttached | ControlDSAttached
	if word&ControlEnabled == 0 {
		t.Fatal("expected Enabled bit")
	}
	if word&ControlAutonomous != 0 {
		t.Fatal("unexpected Autonomous bit")
	}
	if word&ControlFMSAttached == 0 {
		t.Fatal("expected FMSAttached bit")
	}
	if word&ControlDSAttached == 0 {
		t.Fatal("expected DSAttached bit")
	}
}

func TestServiceStatusClone(t *testing.T) {
	now := time.Now()
	s := ServiceStatus{
		InstanceName: "test-instance",
		Timestamp:    now,
		Cameras: map[CameraID]CameraStatus{
			"cam1": {
				CameraID:    "cam1",
				DisplayName: "Front",
				TotalBytes:  1024,
			},
		},
	}

	cpy := s.Clone()
	cpy.InstanceName = "modified"
	cpy.Cameras["cam1"] = CameraStatus{TotalBytes: 9999}
	cpy.Cameras["cam2"] = CameraStatus{TotalBytes: 500}

	if s.InstanceName == "modified" {
		t.Errorf("s.InstanceName mutated")
	}
	if s.Cameras["cam1"].TotalBytes != 1024 {
		t.Errorf("s.Cameras[cam1] mutated in original")
	}
	if _, exists := s.Cameras["cam2"]; exists {
		t.Errorf("s.Cameras leaked cam2 into original")
	}
}
