package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
)

func TestStoreLifecycleAndLockExclusivity(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "bromeliad-store-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	cfg := config.StorageConfig{
		RecordingRoot: tmpDir,
		ReserveBytes:  1024 * 1024,
	}

	// 1. First store instance acquires lock successfully
	store1, err := NewStore(cfg, "unit-test")
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	defer store1.Close()

	// 2. Second instance on the same directory must fail with ErrRootLocked
	_, err = NewStore(cfg, "unit-test-2")
	if err == nil {
		t.Fatal("expected ErrRootLocked for concurrent store, got nil")
	}

	// 3. Init session
	sessionID := "20260928_120000_abcd"
	initManifest := model.SessionManifest{
		SchemaVersion: model.SchemaVersionManifest,
		SessionID:     sessionID,
		StartedAt:     time.Now().UTC(),
	}
	if err := store1.InitSession(sessionID, initManifest); err != nil {
		t.Fatalf("InitSession failed: %v", err)
	}

	sessionDir := filepath.Join(tmpDir, "sessions", sessionID)
	inProgressPath := filepath.Join(sessionDir, ".inprogress")
	if _, err := os.Stat(inProgressPath); err != nil {
		t.Fatal("expected .inprogress file created")
	}

	// 4. Init camera attempt
	attemptDir, err := store1.InitCameraAttempt(sessionID, "Front_Cam", 1)
	if err != nil {
		t.Fatalf("InitCameraAttempt failed: %v", err)
	}

	// Create dummy partial file
	partialPath := filepath.Join(attemptDir, "000001.partial.mkv")
	if err := os.WriteFile(partialPath, []byte("fake-video-bytes"), 0644); err != nil {
		t.Fatal(err)
	}

	// 5. Commit segment: renames to 000001.mkv and writes 000001.segment.json
	sidecar := model.SegmentSidecar{
		SchemaVersion: model.SchemaVersionManifest,
		SessionID:     sessionID,
		Sequence:      1,
		Bytes:         16,
	}
	if err := store1.CommitSegment(sessionID, "Front_Cam", 1, 1, sidecar); err != nil {
		t.Fatalf("CommitSegment failed: %v", err)
	}

	if _, err := os.Stat(partialPath); err == nil {
		t.Fatal("000001.partial.mkv should have been renamed")
	}
	finalMKV := filepath.Join(attemptDir, "000001.mkv")
	if _, err := os.Stat(finalMKV); err != nil {
		t.Fatal("000001.mkv should exist")
	}
	finalSidecar := filepath.Join(attemptDir, "000001.segment.json")
	if _, err := os.Stat(finalSidecar); err != nil {
		t.Fatal("000001.segment.json should exist")
	}

	// 6. Finalize session: removes .inprogress
	if err := store1.FinalizeSession(sessionID, initManifest); err != nil {
		t.Fatalf("FinalizeSession failed: %v", err)
	}
	if _, err := os.Stat(inProgressPath); err == nil {
		t.Fatal(".inprogress should be removed after FinalizeSession")
	}
}

func TestStoreScanInterrupted(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "bromeliad-recovery-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	cfg := config.StorageConfig{
		RecordingRoot: tmpDir,
		ReserveBytes:  1024 * 1024,
	}

	store, err := NewStore(cfg, "unit-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Session 1: Interrupted
	sess1 := "20260928_100000_1111"
	_ = store.InitSession(sess1, model.SessionManifest{
		SchemaVersion: model.SchemaVersionManifest,
		SessionID:     sess1,
	})

	// Session 2: Finalized
	sess2 := "20260928_103000_2222"
	_ = store.InitSession(sess2, model.SessionManifest{
		SchemaVersion: model.SchemaVersionManifest,
		SessionID:     sess2,
	})
	_ = store.FinalizeSession(sess2, model.SessionManifest{
		SchemaVersion: model.SchemaVersionManifest,
		SessionID:     sess2,
	})

	// Session 3: Currently active session
	activeSess := "20260928_110000_3333"
	_ = store.InitSession(activeSess, model.SessionManifest{
		SchemaVersion: model.SchemaVersionManifest,
		SessionID:     activeSess,
	})

	// Scan: should return ONLY sess1 (sess2 is finalized, activeSess is current)
	interrupted, err := store.ScanInterrupted(activeSess)
	if err != nil {
		t.Fatalf("ScanInterrupted failed: %v", err)
	}

	if len(interrupted) != 1 {
		t.Fatalf("expected exactly 1 interrupted session, got %d", len(interrupted))
	}
	if interrupted[0].SessionID != sess1 {
		t.Errorf("expected session %s, got %s", sess1, interrupted[0].SessionID)
	}
	if !interrupted[0].ValidSchema {
		t.Errorf("expected ValidSchema true")
	}
}

func TestStoreIndexResolveAndDelete(t *testing.T) {
	tmpDir := t.TempDir()
	store, err := NewStore(config.StorageConfig{
		RecordingRoot: tmpDir,
		ReserveBytes:  1024,
	}, "test-coproc")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	started := time.Date(2026, 3, 14, 15, 30, 0, 0, time.UTC)
	ended := started.Add(145 * time.Second)
	sessID := "20260314_153000_abcd1234"
	if err := store.InitSession(sessID, model.SessionManifest{
		SchemaVersion: model.SchemaVersionManifest,
		SessionID:     sessID,
		Mode:          model.ModeAuto,
		StartedAt:     started,
		Metadata: model.MatchMetadata{
			EventName:     "2026cthar",
			MatchNumber:   14,
			MatchType:     model.MatchTypeQualification,
			StationNumber: 2,
			IsRedAlliance: true,
			AllianceValid: true,
		},
	}); err != nil {
		t.Fatal(err)
	}

	attDir, err := store.InitCameraAttempt(sessID, "Front_Left_1234", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "000001.partial.mkv"), []byte("video-data-123456"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "ffmpeg.0001.log"), []byte("ffmpeg stderr line\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := store.CommitSegment(sessID, "Front_Left_1234", 1, 1, model.SegmentSidecar{
		SchemaVersion:     model.SchemaVersionManifest,
		SessionID:         sessID,
		CameraID:          "/CameraPublisher/Front Left/streams",
		DisplayName:       "/CameraPublisher/Front Left/streams",
		Sequence:          1,
		RelativeMediaFile: "000001.mkv",
		Bytes:             17,
		Frames:            300,
		LocalStartTime:    started,
		LocalEndTime:      ended,
	}); err != nil {
		t.Fatal(err)
	}

	// Finalize with partial manifest (like service.go used to do) — must preserve StartedAt, Mode, and compute totals!
	if err := store.FinalizeSession(sessID, model.SessionManifest{
		SessionID:  sessID,
		EndedAt:    &ended,
		StopReason: "linger expired",
	}); err != nil {
		t.Fatal(err)
	}

	sessions, err := store.ListSessions("")
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	s := sessions[0]
	if s.MatchLabel != "Qualification_14" {
		t.Errorf("MatchLabel = %q, want Qualification_14", s.MatchLabel)
	}
	if s.CameraCount != 1 || s.TotalSegments != 1 || s.TotalBytes != 17 {
		t.Errorf("unexpected totals: cams=%d segs=%d bytes=%d", s.CameraCount, s.TotalSegments, s.TotalBytes)
	}
	if s.DurationSeconds < 140 {
		t.Errorf("DurationSeconds = %v, want ~145", s.DurationSeconds)
	}
	if !s.Finalized || s.Interrupted {
		t.Errorf("expected finalized=true interrupted=false, got %v/%v", s.Finalized, s.Interrupted)
	}

	// Path traversal protection
	if _, err := store.ResolveSessionFile(sessID, "../../etc/passwd"); err == nil {
		t.Error("expected path traversal rejection for ../../etc/passwd")
	}
	if _, err := store.ResolveSessionFile("../bad", "session.json"); err == nil {
		t.Error("expected rejection for bad sessionID")
	}
	okPath, err := store.ResolveSessionFile(sessID, "cameras/Front_Left_1234/0001/000001.mkv")
	if err != nil {
		t.Fatalf("expected valid path to resolve, got %v", err)
	}
	if _, err := os.Stat(okPath); err != nil {
		t.Fatalf("resolved file missing: %v", err)
	}

	// ListAllLogs should include ffmpeg.0001.log and session.json
	logs, err := store.ListAllLogs("")
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) < 2 {
		t.Fatalf("expected at least 2 logs (session.json + ffmpeg log), got %d", len(logs))
	}

	// Cannot delete active session
	if err := store.DeleteSession(sessID, sessID); err != ErrSessionActive {
		t.Errorf("expected ErrSessionActive, got %v", err)
	}
	// Can delete finalized session log
	if err := store.DeleteSessionLog(sessID, "cameras/Front_Left_1234/0001/ffmpeg.0001.log", ""); err != nil {
		t.Fatalf("DeleteSessionLog failed: %v", err)
	}
	// Cannot delete video file via DeleteSessionLog
	if err := store.DeleteSessionLog(sessID, "cameras/Front_Left_1234/0001/000001.mkv", ""); err == nil {
		t.Error("expected DeleteSessionLog to reject .mkv file")
	}
	// Can delete non-active session
	if err := store.DeleteSession(sessID, ""); err != nil {
		t.Fatalf("DeleteSession failed: %v", err)
	}
	sessionsAfter, _ := store.ListSessions("")
	if len(sessionsAfter) != 0 {
		t.Fatalf("expected 0 sessions after delete, got %d", len(sessionsAfter))
	}
}
