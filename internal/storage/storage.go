package storage

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
)

var (
	ErrRootLocked       = errors.New("storage: root directory is locked by another instance")
	ErrInvalidRoot      = errors.New("storage: invalid or missing recording root")
	ErrInsufficientDisk = errors.New("storage: insufficient free disk space")
	ErrSessionNotFound  = errors.New("storage: session not found")
	ErrSessionActive    = errors.New("storage: cannot modify or delete active recording session")
	ErrInvalidPath      = errors.New("storage: invalid or unsafe relative path")
)

type RootIdentity struct {
	SchemaVersion int       `json:"schema_version"`
	RootID        string    `json:"root_id"`
	InstanceName  string    `json:"instance_name"`
	CreatedAt     time.Time `json:"created_at"`
}

// RootLock holds an exclusive advisory lock file on the recording root.
type RootLock struct {
	file *os.File
}

func (l *RootLock) Close() error {
	if l.file != nil {
		_ = unlockFile(l.file)
		err := l.file.Close()
		l.file = nil
		return err
	}
	return nil
}

// Store manages recording directories, atomic manifests, segment outputs, and recovery.
type Store struct {
	cfg      config.StorageConfig
	root     string
	instance string
	lock     *RootLock
	mu       sync.Mutex
}

// NewStore initializes root directories, establishes exclusive lock, and verifies identity.
func NewStore(cfg config.StorageConfig, instanceName string) (*Store, error) {
	root := filepath.Clean(cfg.RecordingRoot)
	if err := os.MkdirAll(root, 0755); err != nil {
		return nil, fmt.Errorf("%w: failed to create root %q: %v", ErrInvalidRoot, root, err)
	}

	// 1. Acquire exclusive lock
	lockPath := filepath.Join(root, ".lock")
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return nil, fmt.Errorf("failed to open lock file %q: %w", lockPath, err)
	}
	if err := lockFileExclusive(lockFile); err != nil {
		_ = lockFile.Close()
		return nil, fmt.Errorf("%w: %q", ErrRootLocked, root)
	}
	lock := &RootLock{file: lockFile}

	// 2. Verify or initialize .bromeliad-root.json
	identityPath := filepath.Join(root, ".bromeliad-root.json")
	if _, err := os.Stat(identityPath); os.IsNotExist(err) {
		idBytes := make([]byte, 8)
		_, _ = rand.Read(idBytes)
		identity := RootIdentity{
			SchemaVersion: model.SchemaVersionManifest,
			RootID:        hex.EncodeToString(idBytes),
			InstanceName:  instanceName,
			CreatedAt:     time.Now().UTC(),
		}
		if err := WriteAtomicJSON(identityPath, identity); err != nil {
			_ = lock.Close()
			return nil, fmt.Errorf("failed to initialize root identity: %w", err)
		}
	}

	// 3. Ensure sessions directory exists
	sessionsDir := filepath.Join(root, "sessions")
	if err := os.MkdirAll(sessionsDir, 0755); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("failed to create sessions dir: %w", err)
	}

	return &Store{
		cfg:      cfg,
		root:     root,
		instance: instanceName,
		lock:     lock,
	}, nil
}

// Root returns the cleaned recording root directory path.
func (s *Store) Root() string {
	return s.root
}

// Close releases the root directory lock.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock != nil {
		err := s.lock.Close()
		s.lock = nil
		return err
	}
	return nil
}

// CheckDisk verifies available free bytes and mount status.
func (s *Store) CheckDisk() model.DiskStatus {
	avail, total, err := DiskStats(s.root)
	if err != nil {
		return model.DiskStatus{
			RootPath:          s.root,
			Mounted:           false,
			Writable:          false,
			ReserveSufficient: false,
		}
	}

	sufficient := avail >= s.cfg.ReserveBytes
	return model.DiskStatus{
		RootPath:          s.root,
		Mounted:           true,
		Writable:          true,
		AvailableBytes:    avail,
		TotalBytes:        total,
		ReserveBytes:      s.cfg.ReserveBytes,
		ReserveSufficient: sufficient,
	}
}

// InitSession reserves a session folder, marks it .inprogress, and commits the initial manifest.
func (s *Store) InitSession(sessionID string, manifest model.SessionManifest) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sessionDir := filepath.Join(s.root, "sessions", sessionID)
	if err := os.MkdirAll(sessionDir, 0755); err != nil {
		return err
	}

	// Create .inprogress marker
	inProgressPath := filepath.Join(sessionDir, ".inprogress")
	if err := os.WriteFile(inProgressPath, []byte(time.Now().UTC().Format(time.RFC3339)), 0644); err != nil {
		return err
	}

	// Create events and cameras directories
	for _, subdir := range []string{"events", "cameras"} {
		if err := os.MkdirAll(filepath.Join(sessionDir, subdir), 0755); err != nil {
			return err
		}
	}

	manifestPath := filepath.Join(sessionDir, "session.json")
	return WriteAtomicJSON(manifestPath, manifest)
}

// InitCameraAttempt creates a dedicated directory for an attempt.
func (s *Store) InitCameraAttempt(sessionID string, safeDirName string, attemptID uint64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	attemptDir := filepath.Join(s.root, "sessions", sessionID, "cameras", safeDirName, fmt.Sprintf("%04d", attemptID))
	if err := os.MkdirAll(attemptDir, 0755); err != nil {
		return "", err
	}
	return attemptDir, nil
}

// CommitSegment renames .partial.mkv to .mkv and atomically writes the segment sidecar.
func (s *Store) CommitSegment(sessionID string, safeDirName string, attemptID uint64, seq uint64, sidecar model.SegmentSidecar) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	attemptDir := filepath.Join(s.root, "sessions", sessionID, "cameras", safeDirName, fmt.Sprintf("%04d", attemptID))
	partialFile := filepath.Join(attemptDir, fmt.Sprintf("%06d.partial.mkv", seq))
	finalFile := filepath.Join(attemptDir, fmt.Sprintf("%06d.mkv", seq))

	// 1. Rename partial to finalized mkv
	if err := os.Rename(partialFile, finalFile); err != nil {
		return fmt.Errorf("failed to finalize segment mkv: %w", err)
	}

	// 2. Commit sidecar
	sidecar.RelativeMediaFile = filepath.Base(finalFile)
	sidecarPath := filepath.Join(attemptDir, fmt.Sprintf("%06d.segment.json", seq))
	if err := WriteAtomicJSON(sidecarPath, sidecar); err != nil {
		return fmt.Errorf("failed to write segment sidecar: %w", err)
	}

	// 3. Sync attempt dir
	return syncDir(attemptDir)
}

// FinalizeSession writes the completed manifest, removes .inprogress, and syncs the directory.
func (s *Store) FinalizeSession(sessionID string, manifest model.SessionManifest) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sessionDir := filepath.Join(s.root, "sessions", sessionID)
	manifestPath := filepath.Join(sessionDir, "session.json")

	// Preserve fields written during InitSession when caller supplies a partial finalize manifest.
	if data, err := os.ReadFile(manifestPath); err == nil {
		var existing model.SessionManifest
		if err := json.Unmarshal(data, &existing); err == nil {
			if manifest.SchemaVersion == 0 {
				manifest.SchemaVersion = existing.SchemaVersion
			}
			if manifest.ApplicationBuild == "" {
				manifest.ApplicationBuild = existing.ApplicationBuild
			}
			if manifest.ConfigFingerprint == "" {
				manifest.ConfigFingerprint = existing.ConfigFingerprint
			}
			if manifest.RootDirID == "" {
				manifest.RootDirID = existing.RootDirID
			}
			if manifest.BootID == "" {
				manifest.BootID = existing.BootID
			}
			if manifest.Mode == "" {
				manifest.Mode = existing.Mode
			}
			if manifest.Trigger == "" {
				manifest.Trigger = existing.Trigger
			}
			if manifest.OutagePolicy == "" {
				manifest.OutagePolicy = existing.OutagePolicy
			}
			if manifest.StartedAt.IsZero() {
				manifest.StartedAt = existing.StartedAt
			}
			if manifest.Metadata.MatchNumber == 0 && existing.Metadata.MatchNumber > 0 {
				manifest.Metadata = existing.Metadata
			}
		}
	}

	if manifest.SchemaVersion == 0 {
		manifest.SchemaVersion = model.SchemaVersionManifest
	}
	if manifest.SessionID == "" {
		manifest.SessionID = sessionID
	}
	if manifest.EndedAt != nil && !manifest.StartedAt.IsZero() && manifest.MonotonicDuration == 0 {
		if d := manifest.EndedAt.Sub(manifest.StartedAt); d > 0 {
			manifest.MonotonicDuration = d
		}
	}

	// Recompute camera/segment/byte summaries from disk so session.json is always accurate.
	if detail, err := inspectSessionDir(sessionID, sessionDir, false); err == nil {
		cams := make(map[model.CameraID]model.CameraManifest, len(detail.CameraDetails))
		for _, cd := range detail.CameraDetails {
			cams[cd.CameraID] = model.CameraManifest{
				CameraID:      cd.CameraID,
				DisplayName:   cd.DisplayName,
				SafeDirName:   cd.SafeDirName,
				TotalAttempts: cd.TotalAttempts,
				TotalSegments: cd.TotalSegments,
				TotalBytes:    cd.TotalBytes,
				TotalFrames:   cd.TotalFrames,
				Status:        "finalized",
			}
		}
		manifest.Cameras = cams
		manifest.TotalSegments = detail.TotalSegments
		manifest.TotalBytes = detail.TotalBytes
	}

	manifest.State = model.SessionClosed
	manifest.Finalized = true
	manifest.Interrupted = false
	if err := WriteAtomicJSON(manifestPath, manifest); err != nil {
		return fmt.Errorf("failed to write final manifest: %w", err)
	}

	// Remove .inprogress
	inProgressPath := filepath.Join(sessionDir, ".inprogress")
	if err := os.Remove(inProgressPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove session marker: %w", err)
	}

	return syncDir(sessionDir)
}

// InterruptedSession represents an unfinalized session discovered on startup.
type InterruptedSession struct {
	SessionID   string
	Dir         string
	Manifest    model.SessionManifest
	ValidSchema bool
}

// ScanInterrupted finds all past sessions with an .inprogress marker.
func (s *Store) ScanInterrupted(activeSessionID string) ([]InterruptedSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sessionsDir := filepath.Join(s.root, "sessions")
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		return nil, err
	}

	var results []InterruptedSession
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == activeSessionID || strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		sessionDir := filepath.Join(sessionsDir, entry.Name())
		inProgressPath := filepath.Join(sessionDir, ".inprogress")
		if _, err := os.Stat(inProgressPath); err != nil {
			continue // Already finalized or not in progress
		}

		manifestPath := filepath.Join(sessionDir, "session.json")
		var manifest model.SessionManifest
		valid := false
		if data, err := os.ReadFile(manifestPath); err == nil {
			if err := json.Unmarshal(data, &manifest); err == nil && manifest.SchemaVersion == model.SchemaVersionManifest {
				valid = true
			}
		}

		results = append(results, InterruptedSession{
			SessionID:   entry.Name(),
			Dir:         sessionDir,
			Manifest:    manifest,
			ValidSchema: valid,
		})
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].SessionID < results[j].SessionID
	})

	return results, nil
}

// WriteAtomicJSON writes data to a unique temporary file and renames it atomically.
func WriteAtomicJSON(targetPath string, val any) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	randBytes := make([]byte, 6)
	_, _ = rand.Read(randBytes)
	tempPath := filepath.Join(dir, fmt.Sprintf(".tmp_%s_%s", filepath.Base(targetPath), hex.EncodeToString(randBytes)))

	f, err := os.OpenFile(tempPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}

	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(val); err != nil {
		_ = f.Close()
		_ = os.Remove(tempPath)
		return err
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tempPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tempPath)
		return err
	}

	if err := os.Rename(tempPath, targetPath); err != nil {
		_ = os.Remove(tempPath)
		return err
	}

	return syncDir(dir)
}

func syncDir(dirPath string) error {
	d, err := os.Open(dirPath)
	if err != nil {
		return nil
	}
	defer d.Close()
	_ = d.Sync()
	return nil
}
