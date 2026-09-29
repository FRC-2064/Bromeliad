package model

import "time"

// SchemaVersionManifest defines the canonical manifest schema version.
const SchemaVersionManifest = 2

// SessionManifest represents the schema-2 session.json metadata file.
type SessionManifest struct {
	SchemaVersion     int                         `json:"schema_version"`
	ApplicationBuild  string                      `json:"application_build"`
	ConfigFingerprint string                      `json:"config_fingerprint"`
	RootDirID         string                      `json:"root_dir_id"`
	BootID            string                      `json:"boot_id"`
	SessionID         string                      `json:"session_id"`
	Mode              Mode                        `json:"mode"`
	Trigger           TriggerType                 `json:"trigger"`
	OutagePolicy      OutagePolicy                `json:"outage_policy"`
	State             SessionState                `json:"state"`
	StopReason        string                      `json:"stop_reason,omitempty"`
	StartedAt         time.Time                   `json:"started_at"`
	EndedAt           *time.Time                  `json:"ended_at,omitempty"`
	MonotonicDuration time.Duration               `json:"monotonic_duration"`
	Finalized         bool                        `json:"finalized"`
	Interrupted       bool                        `json:"interrupted"`
	Metadata          MatchMetadata               `json:"metadata"`
	Cameras           map[CameraID]CameraManifest `json:"cameras"`
	TotalSegments     int                         `json:"total_segments"`
	TotalBytes        int64                       `json:"total_bytes"`
	ErrorCount        uint64                      `json:"error_count"`
	NTGapCount        uint64                      `json:"nt_gap_count"`
	RelatedSessionIDs []string                    `json:"related_session_ids,omitempty"`
}

// CameraManifest summarizes recorded output for a single camera within a session.
type CameraManifest struct {
	CameraID       CameraID `json:"camera_id"`
	DisplayName    string   `json:"display_name"`
	SafeDirName    string   `json:"safe_dir_name"`
	TotalAttempts  uint64   `json:"total_attempts"`
	TotalSegments  int      `json:"total_segments"`
	TotalBytes     int64    `json:"total_bytes"`
	TotalFrames    int64    `json:"total_frames"`
	Status         string   `json:"status"`
	LastStopReason string   `json:"last_stop_reason,omitempty"`
}

// SegmentSidecar represents the schema-2 per-segment sidecar metadata (e.g. 000001.segment.json).
type SegmentSidecar struct {
	SchemaVersion     int       `json:"schema_version"`
	SessionID         string    `json:"session_id"`
	CameraID          CameraID  `json:"camera_id"`
	DisplayName       string    `json:"display_name"`
	AttemptID         uint64    `json:"attempt_id"`
	Generation        uint64    `json:"generation"`
	Sequence          uint64    `json:"sequence"`
	Profile           string    `json:"profile"`
	FFmpegVersion     string    `json:"ffmpeg_version,omitempty"`
	SourceEndpoint    string    `json:"source_endpoint"` // Redacted URL
	EndpointRevision  uint64    `json:"endpoint_revision"`
	RelativeMediaFile string    `json:"relative_media_file"`
	SourceCodec       string    `json:"source_codec,omitempty"`
	ObservedWidth     int       `json:"observed_width,omitempty"`
	ObservedHeight    int       `json:"observed_height,omitempty"`
	ObservedFPS       float64   `json:"observed_fps,omitempty"`
	LocalStartTime    time.Time `json:"local_start_time"`
	LocalEndTime      time.Time `json:"local_end_time"`
	MediaPTSStart     int64     `json:"media_pts_start"`
	MediaPTSEnd       int64     `json:"media_pts_end"`
	Bytes             int64     `json:"bytes"`
	Frames            int64     `json:"frames"`
	ExitReason        string    `json:"exit_reason"`
	ValidationResult  string    `json:"validation_result"`
	ClosedEvidence    string    `json:"closed_evidence"`
	DerivedFrom       string    `json:"derived_from,omitempty"`
}
