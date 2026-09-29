package discovery

import (
	"strings"
	"testing"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
)

func TestExtractCameraIdentityAndCollision(t *testing.T) {
	topic1 := "/CameraPublisher/Front Left/streams"
	topic2 := "/CameraPublisher/Front_Left/streams"

	id1, name1, dir1, err1 := ExtractCameraIdentity(topic1)
	if err1 != nil {
		t.Fatalf("topic1 error: %v", err1)
	}
	id2, name2, dir2, err2 := ExtractCameraIdentity(topic2)
	if err2 != nil {
		t.Fatalf("topic2 error: %v", err2)
	}

	if id1 == id2 {
		t.Fatalf("IDs collided: %v vs %v", id1, id2)
	}
	if name1 != "Front Left" || name2 != "Front_Left" {
		t.Fatalf("names mismatched: %q vs %q", name1, name2)
	}
	// Crucial: distinct directory names despite sanitized base being identical!
	if dir1 == dir2 {
		t.Fatalf("safe directory collided between 'Front Left' and 'Front_Left': %q vs %q", dir1, dir2)
	}
}

func TestParseStreamURL(t *testing.T) {
	// Standard multipart wrapper
	got, err := ParseStreamURL("mjpg:http://10.20.64.2:1181/?action=stream", false, false, 2048)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "http://10.20.64.2:1181/?action=stream" {
		t.Errorf("got %q, want http://10.20.64.2:1181/?action=stream", got)
	}

	// Case-insensitive mjpeg: wrapper
	got, err = ParseStreamURL("MJPEG:http://10.20.64.2:1181/stream", false, false, 2048)
	if err != nil {
		t.Fatalf("unexpected error for MJPEG: %v", err)
	}
	if got != "http://10.20.64.2:1181/stream" {
		t.Errorf("got %q", got)
	}

	// Credentials forbidden
	_, err = ParseStreamURL("http://admin:secret@10.20.64.2:1181/stream", false, false, 2048)
	if err == nil || !strings.Contains(err.Error(), "credentials forbidden") {
		t.Errorf("expected credentials forbidden, got %v", err)
	}

	// Unsupported scheme / nested wrapper
	_, err = ParseStreamURL("concat:http://10.20.64.2:1181/stream", false, false, 2048)
	if err == nil {
		t.Errorf("expected error for nested scheme concat:, got nil")
	}

	// Localhost disallowed
	_, err = ParseStreamURL("http://127.0.0.1:1181/stream", false, false, 2048)
	if err == nil {
		t.Errorf("expected error for loopback when disabled, got nil")
	}

	// Localhost allowed
	got, err = ParseStreamURL("http://127.0.0.1:1181/stream", true, false, 2048)
	if err != nil {
		t.Errorf("unexpected error for loopback when allowed: %v", err)
	}
	if got != "http://127.0.0.1:1181/stream" {
		t.Errorf("got %q", got)
	}
}

func TestRegistrySelectionAndStability(t *testing.T) {
	cfg := config.CamerasConfig{
		MaxCandidates: 8,
		PreferredNetworks: []string{
			"10.20.64.0/24",
		},
	}
	reg := NewRegistry(cfg, 2064)

	camID := model.CameraID("/CameraPublisher/Front/streams")
	urls := []string{
		"http://192.168.1.50:1181/stream", // Private IP
		"http://10.20.64.11:1181/stream",  // Preferred robot network
		"http://example.com/stream",       // Other
	}

	set, changed := reg.UpdateStreams(camID, urls)
	if !changed || !set.Valid {
		t.Fatalf("expected initial candidate set valid and changed: %+v", set)
	}
	// Must select preferred robot network candidate (10.20.64.11)
	if set.Selected.ParsedURL != "http://10.20.64.11:1181/stream" {
		t.Fatalf("expected 10.20.64.11 selected, got %q", set.Selected.ParsedURL)
	}
	initRevision := set.Revision

	// Stability check: candidate list arrives in reverse order
	reordered := []string{
		"http://example.com/stream",
		"http://10.20.64.11:1181/stream",
		"http://192.168.1.50:1181/stream",
	}
	set2, changed2 := reg.UpdateStreams(camID, reordered)
	if changed2 {
		t.Fatalf("reordering should NOT trigger endpoint change: %+v", set2)
	}
	if set2.Revision != initRevision {
		t.Fatalf("revision should not increment on reordered equivalent list")
	}
	if set2.Selected.ParsedURL != "http://10.20.64.11:1181/stream" {
		t.Fatalf("selected candidate mutated on reorder")
	}

	// Replacement check: preferred candidate removed
	newURLs := []string{
		"http://192.168.1.50:1181/stream",
	}
	set3, changed3 := reg.UpdateStreams(camID, newURLs)
	if !changed3 {
		t.Fatalf("expected change when selected candidate removed")
	}
	if set3.Revision <= initRevision {
		t.Fatalf("expected revision increment")
	}
	if set3.Selected.ParsedURL != "http://192.168.1.50:1181/stream" {
		t.Fatalf("expected fallback candidate selected, got %q", set3.Selected.ParsedURL)
	}

	// Empty list marks invalid
	set4, changed4 := reg.UpdateStreams(camID, nil)
	if !changed4 || set4.Valid {
		t.Fatalf("expected valid=false on empty stream list")
	}
}
