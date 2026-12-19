package transfer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/riologs"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

const pitIndexFileName = ".bromeliad-pit-index.json"

// SyncedFileRecord tracks a single transferred file on the Pit PC.
type SyncedFileRecord struct {
	LocalPath string    `json:"local_path"`
	Bytes     int64     `json:"bytes"`
	ModTime   time.Time `json:"mod_time,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	SyncedAt  time.Time `json:"synced_at"`
}

// SyncedSessionRecord tracks a transferred footage session on the Pit PC.
type SyncedSessionRecord struct {
	SessionID  string                      `json:"session_id"`
	MatchLabel string                      `json:"match_label"`
	LocalDir   string                      `json:"local_dir"`
	TotalBytes int64                       `json:"total_bytes"`
	Files      map[string]SyncedFileRecord `json:"files"`
	MP4Files   []string                    `json:"mp4_files,omitempty"`
	SyncedAt   time.Time                   `json:"synced_at"`
	Transcoded bool                        `json:"transcoded"`
}

// PitIndex persists what has already been transferred to the Pit PC destination folder.
type PitIndex struct {
	SchemaVersion int                            `json:"schema_version"`
	UpdatedAt     time.Time                      `json:"updated_at"`
	Sessions      map[string]SyncedSessionRecord `json:"sessions"`
	RoboRIOLogs   map[string]SyncedFileRecord    `json:"roborio_logs"`
}

// SyncStateSnapshot is returned to the UI so every row shows live Synced / New / MP4 badges.
type SyncStateSnapshot struct {
	DestDir         string                         `json:"dest_dir"`
	FFmpegAvailable bool                           `json:"ffmpeg_available"`
	DiskAvailable   uint64                         `json:"disk_available_bytes"`
	DiskTotal       uint64                         `json:"disk_total_bytes"`
	Sessions        map[string]SyncedSessionRecord `json:"sessions"`
	RoboRIOLogs     map[string]SyncedFileRecord    `json:"roborio_logs"`
}

type indexStore struct {
	mu      sync.RWMutex
	destDir string
	data    PitIndex
}

func newIndexStore(destDir string) *indexStore {
	s := &indexStore{
		destDir: destDir,
		data:    emptyIndex(),
	}
	_ = s.reload(destDir)
	return s
}

func emptyIndex() PitIndex {
	return PitIndex{
		SchemaVersion: 1,
		Sessions:      make(map[string]SyncedSessionRecord),
		RoboRIOLogs:   make(map[string]SyncedFileRecord),
	}
}

func (s *indexStore) reload(destDir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.destDir = destDir
	s.data = emptyIndex()

	if destDir == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(destDir, pitIndexFileName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var parsed PitIndex
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return err
	}
	if parsed.Sessions == nil {
		parsed.Sessions = make(map[string]SyncedSessionRecord)
	}
	if parsed.RoboRIOLogs == nil {
		parsed.RoboRIOLogs = make(map[string]SyncedFileRecord)
	}
	s.data = parsed
	return nil
}

func (s *indexStore) saveLocked() error {
	if s.destDir == "" {
		return nil
	}
	if err := os.MkdirAll(s.destDir, 0755); err != nil {
		return err
	}
	s.data.SchemaVersion = 1
	s.data.UpdatedAt = time.Now().UTC()
	return storage.WriteAtomicJSON(filepath.Join(s.destDir, pitIndexFileName), s.data)
}

func (s *indexStore) recordSessionFile(sessionID, matchLabel, localDir, relPath string, rec SyncedFileRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.data.Sessions[sessionID]
	if !ok {
		sess = SyncedSessionRecord{
			SessionID:  sessionID,
			MatchLabel: matchLabel,
			LocalDir:   localDir,
			Files:      make(map[string]SyncedFileRecord),
		}
	}
	if sess.Files == nil {
		sess.Files = make(map[string]SyncedFileRecord)
	}
	sess.MatchLabel = matchLabel
	sess.LocalDir = localDir
	sess.Files[relPath] = rec
	sess.SyncedAt = time.Now().UTC()
	var total int64
	for _, f := range sess.Files {
		total += f.Bytes
	}
	sess.TotalBytes = total
	s.data.Sessions[sessionID] = sess
	return s.saveLocked()
}

func (s *indexStore) recordSessionMP4(sessionID, mp4Path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.data.Sessions[sessionID]
	if !ok {
		return nil
	}
	exists := false
	for _, p := range sess.MP4Files {
		if p == mp4Path {
			exists = true
			break
		}
	}
	if !exists {
		sess.MP4Files = append(sess.MP4Files, mp4Path)
	}
	sess.Transcoded = len(sess.MP4Files) > 0
	s.data.Sessions[sessionID] = sess
	return s.saveLocked()
}

func (s *indexStore) recordRoboRIOLog(remotePath string, rec SyncedFileRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.RoboRIOLogs[remotePath] = rec
	return s.saveLocked()
}

func (s *indexStore) hasMatchingSessionFile(sessionID, relPath string, wantBytes int64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.data.Sessions[sessionID]
	if !ok {
		return false
	}
	rec, ok := sess.Files[relPath]
	if !ok || rec.Bytes != wantBytes {
		return false
	}
	fi, err := os.Stat(rec.LocalPath)
	return err == nil && fi.Size() == wantBytes
}

func (s *indexStore) hasMatchingRoboRIOLog(log riologs.RemoteLog) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.data.RoboRIOLogs[log.Path]
	if !ok || rec.Bytes != log.Bytes {
		return false
	}
	fi, err := os.Stat(rec.LocalPath)
	return err == nil && fi.Size() == log.Bytes
}

func (s *indexStore) getSession(sessionID string) (SyncedSessionRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.data.Sessions[sessionID]
	return rec, ok
}

func (s *indexStore) snapshot(ffmpegAvail bool) SyncStateSnapshot {
	s.mu.RLock()
	dest := s.destDir
	sessions := make(map[string]SyncedSessionRecord, len(s.data.Sessions))
	for k, v := range s.data.Sessions {
		filesCopy := make(map[string]SyncedFileRecord, len(v.Files))
		for fk, fv := range v.Files {
			filesCopy[fk] = fv
		}
		v.Files = filesCopy
		if v.MP4Files != nil {
			v.MP4Files = append([]string(nil), v.MP4Files...)
		}
		sessions[k] = v
	}
	logs := make(map[string]SyncedFileRecord, len(s.data.RoboRIOLogs))
	for k, v := range s.data.RoboRIOLogs {
		logs[k] = v
	}
	s.mu.RUnlock()

	var avail, total uint64
	if dest != "" {
		_ = os.MkdirAll(dest, 0755)
		avail, total, _ = storage.DiskStats(dest)
	}

	return SyncStateSnapshot{
		DestDir:         dest,
		FFmpegAvailable: ffmpegAvail,
		DiskAvailable:   avail,
		DiskTotal:       total,
		Sessions:        sessions,
		RoboRIOLogs:     logs,
	}
}
