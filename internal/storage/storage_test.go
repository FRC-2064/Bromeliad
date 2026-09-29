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
