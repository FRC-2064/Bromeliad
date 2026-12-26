package storage

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/model"
)

// SegmentFile describes one recorded media segment on disk.
type SegmentFile struct {
	AttemptID       uint64                `json:"attempt_id"`
	Sequence        uint64                `json:"sequence"`
	RelativePath    string                `json:"relative_path"`
	FileName        string                `json:"file_name"`
	Bytes           int64                 `json:"bytes"`
	DurationSeconds float64               `json:"duration_seconds"`
	Frames          int64                 `json:"frames"`
	Partial         bool                  `json:"partial"`
	ModTime         time.Time             `json:"mod_time"`
	Sidecar         *model.SegmentSidecar `json:"sidecar,omitempty"`
}

// SessionFile describes a non-video file (log, manifest, sidecar, journal) inside a session.
type SessionFile struct {
	RelativePath string    `json:"relative_path"`
	FileName     string    `json:"file_name"`
	Kind         string    `json:"kind"` // "ffmpeg-log", "event-log", "manifest", "sidecar", "other"
	CameraName   string    `json:"camera_name,omitempty"`
	Bytes        int64     `json:"bytes"`
	ModTime      time.Time `json:"mod_time"`
}

// CameraSummary is a compact per-camera summary for session list rows.
type CameraSummary struct {
	CameraID      model.CameraID `json:"camera_id"`
	DisplayName   string         `json:"display_name"`
	SafeDirName   string         `json:"safe_dir_name"`
	TotalAttempts uint64         `json:"total_attempts"`
	TotalSegments int            `json:"total_segments"`
	TotalBytes    int64          `json:"total_bytes"`
	TotalFrames   int64          `json:"total_frames"`
}

// CameraDetail extends CameraSummary with every segment and camera log file.
type CameraDetail struct {
	CameraSummary
	Segments []SegmentFile `json:"segments"`
	Logs     []SessionFile `json:"logs"`
}

// SessionSummary describes a single recorded session in the sessions catalog.
type SessionSummary struct {
	SessionID       string          `json:"session_id"`
	MatchLabel      string          `json:"match_label"`
	EventName       string          `json:"event_name"`
	MatchNumber     int             `json:"match_number"`
	ReplayNumber    int             `json:"replay_number"`
	MatchType       model.MatchType `json:"match_type"`
	StationNumber   int             `json:"station_number"`
	IsRedAlliance   bool            `json:"is_red_alliance"`
	AllianceValid   bool            `json:"alliance_valid"`
	StartedAt       time.Time       `json:"started_at"`
	EndedAt         *time.Time      `json:"ended_at,omitempty"`
	DurationSeconds float64         `json:"duration_seconds"`
	Mode            model.Mode      `json:"mode"`
	StopReason      string          `json:"stop_reason,omitempty"`
	Finalized       bool            `json:"finalized"`
	Interrupted     bool            `json:"interrupted"`
	Active          bool            `json:"active"`
	CameraCount     int             `json:"camera_count"`
	TotalSegments   int             `json:"total_segments"`
	TotalBytes      int64           `json:"total_bytes"`
	LogCount        int             `json:"log_count"`
	LogBytes        int64           `json:"log_bytes"`
	Cameras         []CameraSummary `json:"cameras"`
}

// SessionDetail returns full metadata, camera segments, and session logs.
type SessionDetail struct {
	SessionSummary
	Manifest      model.SessionManifest `json:"manifest"`
	CameraDetails []CameraDetail        `json:"camera_details"`
	Logs          []SessionFile         `json:"logs"`
}

// BromeliadLogFile represents a log file owned by Bromeliad inside a session folder.
type BromeliadLogFile struct {
	ID           string    `json:"id"`
	SessionID    string    `json:"session_id"`
	MatchLabel   string    `json:"match_label"`
	RelativePath string    `json:"relative_path"`
	FileName     string    `json:"file_name"`
	Kind         string    `json:"kind"`
	CameraName   string    `json:"camera_name,omitempty"`
	Bytes        int64     `json:"bytes"`
	ModTime      time.Time `json:"mod_time"`
	Active       bool      `json:"active"`
}

func validateSessionID(sessionID string) error {
	if sessionID == "" || strings.HasPrefix(sessionID, ".") ||
		strings.Contains(sessionID, "/") || strings.Contains(sessionID, "\\") ||
		strings.Contains(sessionID, "..") {
		return fmt.Errorf("%w: invalid session ID %q", ErrInvalidPath, sessionID)
	}
	return nil
}

// ResolveSessionFile validates sessionID and relPath and returns the safe absolute path on disk.
func (s *Store) ResolveSessionFile(sessionID, relPath string) (string, error) {
	if err := validateSessionID(sessionID); err != nil {
		return "", err
	}
	normalized := strings.ReplaceAll(relPath, "\\", "/")
	if normalized == "" || strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, relPath)
	}
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: %q", ErrInvalidPath, relPath)
		}
	}
	cleaned := path.Clean(normalized)
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "..") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, relPath)
	}

	sessionDir := filepath.Join(s.root, "sessions", sessionID)
	target := filepath.Join(sessionDir, filepath.FromSlash(cleaned))

	absSession, err := filepath.Abs(sessionDir)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	prefix := absSession + string(os.PathSeparator)
	if !strings.HasPrefix(absTarget, prefix) {
		return "", fmt.Errorf("%w: path escapes session root", ErrInvalidPath)
	}
	return absTarget, nil
}

// ListSessions scans the sessions root and returns summaries sorted newest-first.
func (s *Store) ListSessions(activeSessionID string) ([]SessionSummary, error) {
	sessionsDir := filepath.Join(s.root, "sessions")
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []SessionSummary{}, nil
		}
		return nil, err
	}

	summaries := make([]SessionSummary, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		sid := entry.Name()
		detail, err := inspectSessionDir(sid, filepath.Join(sessionsDir, sid), sid == activeSessionID)
		if err != nil {
			continue
		}
		summaries = append(summaries, detail.SessionSummary)
	}

	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].SessionID > summaries[j].SessionID
	})
	return summaries, nil
}

// GetSession returns complete details for one session.
func (s *Store) GetSession(sessionID, activeSessionID string) (*SessionDetail, error) {
	if err := validateSessionID(sessionID); err != nil {
		return nil, err
	}
	sessionDir := filepath.Join(s.root, "sessions", sessionID)
	fi, err := os.Stat(sessionDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}
	if !fi.IsDir() {
		return nil, ErrSessionNotFound
	}
	return inspectSessionDir(sessionID, sessionDir, sessionID == activeSessionID)
}

// ListAllLogs enumerates all FFmpeg, event, and manifest log files across all sessions.
func (s *Store) ListAllLogs(activeSessionID string) ([]BromeliadLogFile, error) {
	sessionsDir := filepath.Join(s.root, "sessions")
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BromeliadLogFile{}, nil
		}
		return nil, err
	}

	var out []BromeliadLogFile
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		sid := entry.Name()
		detail, err := inspectSessionDir(sid, filepath.Join(sessionsDir, sid), sid == activeSessionID)
		if err != nil {
			continue
		}
		for _, lf := range detail.Logs {
			out = append(out, BromeliadLogFile{
				ID:           sid + "/" + lf.RelativePath,
				SessionID:    sid,
				MatchLabel:   detail.MatchLabel,
				RelativePath: lf.RelativePath,
				FileName:     lf.FileName,
				Kind:         lf.Kind,
				CameraName:   lf.CameraName,
				Bytes:        lf.Bytes,
				ModTime:      lf.ModTime,
				Active:       detail.Active,
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// DeleteSession permanently removes a non-active session directory.
func (s *Store) DeleteSession(sessionID, activeSessionID string) error {
	if err := validateSessionID(sessionID); err != nil {
		return err
	}
	if activeSessionID != "" && sessionID == activeSessionID {
		return ErrSessionActive
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	sessionDir := filepath.Join(s.root, "sessions", sessionID)
	if _, err := os.Stat(sessionDir); err != nil {
		if os.IsNotExist(err) {
			return ErrSessionNotFound
		}
		return err
	}
	if err := os.RemoveAll(sessionDir); err != nil {
		return err
	}
	return syncDir(filepath.Join(s.root, "sessions"))
}

// DeleteSessionLog deletes a specific log file (ffmpeg log or event journal) inside a non-active session.
func (s *Store) DeleteSessionLog(sessionID, relPath, activeSessionID string) error {
	if activeSessionID != "" && sessionID == activeSessionID {
		return ErrSessionActive
	}
	fullPath, err := s.ResolveSessionFile(sessionID, relPath)
	if err != nil {
		return err
	}
	// Only permit deleting log files, not video segments or session.json manifests.
	base := filepath.Base(fullPath)
	normRel := filepath.ToSlash(relPath)
	isLog := strings.HasSuffix(base, ".log") || strings.HasPrefix(normRel, "events/")
	if !isLog {
		return fmt.Errorf("%w: only log files may be deleted individually", ErrInvalidPath)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.Remove(fullPath); err != nil {
		if os.IsNotExist(err) {
			return ErrSessionNotFound
		}
		return err
	}
	return nil
}

func inspectSessionDir(sessionID, sessionDir string, isActive bool) (*SessionDetail, error) {
	var manifest model.SessionManifest
	manifestPath := filepath.Join(sessionDir, "session.json")
	if data, err := os.ReadFile(manifestPath); err == nil {
		_ = json.Unmarshal(data, &manifest)
	}
	if manifest.SessionID == "" {
		manifest.SessionID = sessionID
	}

	_, inProgressErr := os.Stat(filepath.Join(sessionDir, ".inprogress"))
	hasInProgress := inProgressErr == nil
	interrupted := hasInProgress && !isActive
	finalized := !hasInProgress && (manifest.Finalized || !isActive)

	// Parse fallback StartedAt from sessionID prefix YYYYMMDD_HHMMSS_xxxx
	startedAt := manifest.StartedAt
	if startedAt.IsZero() {
		if len(sessionID) >= 15 {
			if parsed, err := time.Parse("20060102_150405", sessionID[:15]); err == nil {
				startedAt = parsed.UTC()
			}
		}
	}
	if startedAt.IsZero() {
		if fi, err := os.Stat(sessionDir); err == nil {
			startedAt = fi.ModTime().UTC()
		}
	}

	// Collect all session-level logs + camera directories
	var allLogs []SessionFile
	if fi, err := os.Stat(manifestPath); err == nil {
		allLogs = append(allLogs, SessionFile{
			RelativePath: "session.json",
			FileName:     "session.json",
			Kind:         "manifest",
			Bytes:        fi.Size(),
			ModTime:      fi.ModTime().UTC(),
		})
	}

	eventsDir := filepath.Join(sessionDir, "events")
	_ = filepath.WalkDir(eventsDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(sessionDir, p)
		if err != nil {
			return nil
		}
		allLogs = append(allLogs, SessionFile{
			RelativePath: filepath.ToSlash(rel),
			FileName:     d.Name(),
			Kind:         "event-log",
			Bytes:        fi.Size(),
			ModTime:      fi.ModTime().UTC(),
		})
		return nil
	})

	// Scan cameras/
	camerasDir := filepath.Join(sessionDir, "cameras")
	camEntries, _ := os.ReadDir(camerasDir)
	camDetails := make([]CameraDetail, 0, len(camEntries))
	camSummaries := make([]CameraSummary, 0, len(camEntries))

	var totalSegments int
	var totalBytes int64
	var latestMod time.Time

	for _, camEntry := range camEntries {
		if !camEntry.IsDir() || strings.HasPrefix(camEntry.Name(), ".") {
			continue
		}
		safeDir := camEntry.Name()
		camPath := filepath.Join(camerasDir, safeDir)
		cd := inspectCameraDir(sessionDir, safeDir, camPath, manifest.Cameras)
		camDetails = append(camDetails, cd)
		camSummaries = append(camSummaries, cd.CameraSummary)
		totalSegments += cd.TotalSegments
		totalBytes += cd.TotalBytes
		allLogs = append(allLogs, cd.Logs...)
		for _, seg := range cd.Segments {
			if seg.ModTime.After(latestMod) {
				latestMod = seg.ModTime
			}
		}
	}

	sort.Slice(camDetails, func(i, j int) bool {
		return camDetails[i].SafeDirName < camDetails[j].SafeDirName
	})
	sort.Slice(camSummaries, func(i, j int) bool {
		return camSummaries[i].SafeDirName < camSummaries[j].SafeDirName
	})
	sort.Slice(allLogs, func(i, j int) bool {
		return allLogs[i].RelativePath < allLogs[j].RelativePath
	})

	var logBytes int64
	for _, lf := range allLogs {
		logBytes += lf.Bytes
	}

	var durationSec float64
	if manifest.MonotonicDuration > 0 {
		durationSec = manifest.MonotonicDuration.Seconds()
	} else if manifest.EndedAt != nil && !startedAt.IsZero() {
		if d := manifest.EndedAt.Sub(startedAt); d > 0 {
			durationSec = d.Seconds()
		}
	} else if !latestMod.IsZero() && latestMod.After(startedAt) {
		durationSec = latestMod.Sub(startedAt).Seconds()
	}

	matchLabel := manifest.Metadata.Label()
	if matchLabel == "" || matchLabel == "Unidentified" {
		if manifest.Metadata.EventName != "" {
			matchLabel = manifest.Metadata.EventName
		} else {
			matchLabel = "Unidentified"
		}
	}

	summary := SessionSummary{
		SessionID:       sessionID,
		MatchLabel:      matchLabel,
		EventName:       manifest.Metadata.EventName,
		MatchNumber:     manifest.Metadata.MatchNumber,
		ReplayNumber:    manifest.Metadata.ReplayNumber,
		MatchType:       manifest.Metadata.MatchType,
		StationNumber:   manifest.Metadata.StationNumber,
		IsRedAlliance:   manifest.Metadata.IsRedAlliance,
		AllianceValid:   manifest.Metadata.AllianceValid,
		StartedAt:       startedAt,
		EndedAt:         manifest.EndedAt,
		DurationSeconds: durationSec,
		Mode:            manifest.Mode,
		StopReason:      manifest.StopReason,
		Finalized:       finalized,
		Interrupted:     interrupted,
		Active:          isActive,
		CameraCount:     len(camDetails),
		TotalSegments:   totalSegments,
		TotalBytes:      totalBytes,
		LogCount:        len(allLogs),
		LogBytes:        logBytes,
		Cameras:         camSummaries,
	}

	return &SessionDetail{
		SessionSummary: summary,
		Manifest:       manifest,
		CameraDetails:  camDetails,
		Logs:           allLogs,
	}, nil
}

func inspectCameraDir(
	sessionDir, safeDir, camPath string,
	manifestCams map[model.CameraID]model.CameraManifest,
) CameraDetail {
	displayName := safeDir
	var cameraID model.CameraID = model.CameraID(safeDir)

	// Try to recover nicer DisplayName/CameraID from manifest first.
	for id, cm := range manifestCams {
		if cm.SafeDirName == safeDir {
			cameraID = id
			if cm.DisplayName != "" {
				displayName = cm.DisplayName
			}
			break
		}
	}

	attemptEntries, _ := os.ReadDir(camPath)
	var segments []SegmentFile
	var committed int
	var logs []SessionFile
	var totalBytes int64
	var totalFrames int64
	var totalAttempts uint64

	for _, attEntry := range attemptEntries {
		if !attEntry.IsDir() || strings.HasPrefix(attEntry.Name(), ".") {
			continue
		}
		attID, _ := strconv.ParseUint(attEntry.Name(), 10, 64)
		if attID > totalAttempts {
			totalAttempts = attID
		}
		attPath := filepath.Join(camPath, attEntry.Name())
		files, _ := os.ReadDir(attPath)

		sidecars := make(map[string]*model.SegmentSidecar)
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".segment.json") {
				continue
			}
			full := filepath.Join(attPath, f.Name())
			if data, err := os.ReadFile(full); err == nil {
				var sc model.SegmentSidecar
				if json.Unmarshal(data, &sc) == nil {
					sidecars[sc.RelativeMediaFile] = &sc
					if sc.CameraID != "" {
						cameraID = sc.CameraID
					}
					if sc.DisplayName != "" && displayName == safeDir {
						displayName = cleanCameraDisplayName(sc.DisplayName)
					}
				}
			}
		}

		for _, f := range files {
			if f.IsDir() || strings.HasPrefix(f.Name(), ".") {
				continue
			}
			fi, err := f.Info()
			if err != nil {
				continue
			}
			full := filepath.Join(attPath, f.Name())
			rel, err := filepath.Rel(sessionDir, full)
			if err != nil {
				continue
			}
			relSlash := filepath.ToSlash(rel)

			switch {
			case strings.HasSuffix(f.Name(), ".mkv"):
				seqStr := strings.TrimSuffix(strings.TrimSuffix(f.Name(), ".partial.mkv"), ".mkv")
				seq, _ := strconv.ParseUint(seqStr, 10, 64)
				sc := sidecars[f.Name()]
				// A failed sidecar write leaves a renamed MKV. Keep all media
				// discoverable, but only count complete media/sidecar pairs.
				isPartial := strings.HasSuffix(f.Name(), ".partial.mkv") || sc == nil
				var dur float64
				var frames int64
				if sc != nil {
					frames = sc.Frames
					if !sc.LocalStartTime.IsZero() && !sc.LocalEndTime.IsZero() && sc.LocalEndTime.After(sc.LocalStartTime) {
						dur = sc.LocalEndTime.Sub(sc.LocalStartTime).Seconds()
					}
				}
				segments = append(segments, SegmentFile{
					AttemptID:       attID,
					Sequence:        seq,
					RelativePath:    relSlash,
					FileName:        f.Name(),
					Bytes:           fi.Size(),
					DurationSeconds: dur,
					Frames:          frames,
					Partial:         isPartial,
					ModTime:         fi.ModTime().UTC(),
					Sidecar:         sc,
				})
				if !isPartial {
					committed++
					totalBytes += fi.Size()
					totalFrames += frames
				}

			case strings.HasSuffix(f.Name(), ".log"):
				logs = append(logs, SessionFile{
					RelativePath: relSlash,
					FileName:     f.Name(),
					Kind:         "ffmpeg-log",
					CameraName:   displayName,
					Bytes:        fi.Size(),
					ModTime:      fi.ModTime().UTC(),
				})
			}
		}
	}

	sort.Slice(segments, func(i, j int) bool {
		if segments[i].AttemptID != segments[j].AttemptID {
			return segments[i].AttemptID < segments[j].AttemptID
		}
		return segments[i].Sequence < segments[j].Sequence
	})
	sort.Slice(logs, func(i, j int) bool {
		return logs[i].RelativePath < logs[j].RelativePath
	})

	return CameraDetail{
		CameraSummary: CameraSummary{
			CameraID:      cameraID,
			DisplayName:   displayName,
			SafeDirName:   safeDir,
			TotalAttempts: totalAttempts,
			TotalSegments: committed,
			TotalBytes:    totalBytes,
			TotalFrames:   totalFrames,
		},
		Segments: segments,
		Logs:     logs,
	}
}

func cleanCameraDisplayName(raw string) string {
	trimmed := strings.TrimPrefix(raw, "/CameraPublisher/")
	trimmed = strings.TrimSuffix(trimmed, "/streams")
	if trimmed != "" {
		return trimmed
	}
	return raw
}
