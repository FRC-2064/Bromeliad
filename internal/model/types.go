package model

import (
	"fmt"
	"time"
)

// Mode represents user or service intent.
type Mode string

const (
	ModeAuto  Mode = "auto"
	ModeForce Mode = "force"
	ModeOff   Mode = "off"
)

// ControlKnowledgeState indicates the trustworthiness of current control data.
type ControlKnowledgeState string

const (
	ControlKnownCurrent ControlKnowledgeState = "known-current"
	ControlUnverified   ControlKnowledgeState = "unverified"
	ControlUnknown      ControlKnowledgeState = "unknown"
)

// ControlKnowledge tracks the confidence and source epoch of current control state.
type ControlKnowledge struct {
	State      ControlKnowledgeState `json:"state"`
	Reason     string                `json:"reason"`
	Epoch      uint64                `json:"epoch"`
	ReceivedAt time.Time             `json:"received_at"`
}

// TriggerType defines the policy for automatic recording activation.
type TriggerType string

const (
	TriggerFMSAttachedOrEnabled TriggerType = "fms-attached-or-enabled"
	TriggerFMSAttached          TriggerType = "fms-attached"
	TriggerEnabled              TriggerType = "enabled"
)

// OutagePolicy defines how active capture responds to control uncertainty or NT loss.
type OutagePolicy string

const (
	OutageContinueExisting OutagePolicy = "continue-existing"
	OutageStopAfter        OutagePolicy = "stop-after"
)

// SessionState models the overall recording-session lifecycle.
type SessionState string

const (
	SessionIdle    SessionState = "idle"
	SessionOpening SessionState = "opening"
	SessionActive  SessionState = "active"
	SessionClosing SessionState = "closing"
	SessionBlocked SessionState = "blocked"
	SessionClosed  SessionState = "closed"
)

// CameraState models an individual camera supervisor's lifecycle.
type CameraState string

const (
	CameraUnavailable CameraState = "unavailable"
	CameraIdle        CameraState = "idle"
	CameraStarting    CameraState = "starting"
	CameraRecording   CameraState = "recording"
	CameraStopping    CameraState = "stopping"
	CameraBackoff     CameraState = "backoff"
	CameraBlocked     CameraState = "blocked"
)

// CaptureHealth indicates whether an active camera process is producing video data.
type CaptureHealth string

const (
	CapturePendingFirstPacket CaptureHealth = "pending-first-packet"
	CaptureProgressing        CaptureHealth = "progressing"
	CaptureStalled            CaptureHealth = "stalled"
	CaptureFailed             CaptureHealth = "failed"
)

// FMS Control word bit masks according to released WPILib v2026.2.2.
const (
	ControlEnabled       uint32 = 0x01
	ControlAutonomous    uint32 = 0x02
	ControlTest          uint32 = 0x04
	ControlEmergencyStop uint32 = 0x08
	ControlFMSAttached   uint32 = 0x10
	ControlDSAttached    uint32 = 0x20
)

// MatchType represents standard FRC match types.
type MatchType int

const (
	MatchTypeNone          MatchType = 0
	MatchTypePractice      MatchType = 1
	MatchTypeQualification MatchType = 2
	MatchTypeElimination   MatchType = 3
)

func (m MatchType) String() string {
	switch m {
	case MatchTypePractice:
		return "Practice"
	case MatchTypeQualification:
		return "Qualification"
	case MatchTypeElimination:
		return "Elimination"
	default:
		return "None"
	}
}

// MatchMetadata captures snapshot observations from WPILib FMS / DriverStation topics.
type MatchMetadata struct {
	EventName       string    `json:"event_name"`
	MatchNumber     int       `json:"match_number"`
	ReplayNumber    int       `json:"replay_number"`
	MatchType       MatchType `json:"match_type"`
	StationNumber   int       `json:"station_number"`
	IsRedAlliance   bool      `json:"is_red_alliance"`
	AllianceValid   bool      `json:"alliance_valid"`
	RawControlData  uint32    `json:"raw_control_data"`
	ControlValid    bool      `json:"control_valid"`
	Epoch           uint64    `json:"epoch"`
	ServerTimestamp int64     `json:"server_timestamp_us"`
	ReceivedAt      time.Time `json:"received_at"`
}

// Label formats a human-readable match summary string.
func (m MatchMetadata) Label() string {
	if m.MatchNumber <= 0 {
		return "Unidentified"
	}
	typeStr := m.MatchType.String()
	if m.ReplayNumber > 0 {
		return fmt.Sprintf("%s_%d_Replay_%d", typeStr, m.MatchNumber, m.ReplayNumber)
	}
	return fmt.Sprintf("%s_%d", typeStr, m.MatchNumber)
}

// CameraID represents a full, unique camera topic path or static ID.
type CameraID string

// StreamCandidate represents an advertised camera stream URL and scoring.
type StreamCandidate struct {
	RawURL    string `json:"raw_url"`
	ParsedURL string `json:"parsed_url"`
	Score     int    `json:"score"`
}

// CameraCandidateSet holds the current verified candidate endpoints for a camera.
type CameraCandidateSet struct {
	CameraID  CameraID          `json:"camera_id"`
	Revision  uint64            `json:"revision"`
	Selected  StreamCandidate   `json:"selected"`
	Available []StreamCandidate `json:"available"`
	Valid     bool              `json:"valid"`
}

// DesiredState is the command model dispatched from the controller to a camera supervisor.
type DesiredState struct {
	Generation       uint64   `json:"generation"`
	SessionID        string   `json:"session_id"`
	CameraID         CameraID `json:"camera_id"`
	EndpointRevision uint64   `json:"endpoint_revision"`
	SelectedURL      string   `json:"selected_url"`
	Record           bool     `json:"record"`
	Profile          string   `json:"profile"`
}

// WorkerReportKind distinguishes events reported back from camera supervisors.
type WorkerReportKind uint8

const (
	WorkerStarted WorkerReportKind = iota
	WorkerFirstPacket
	WorkerProgress
	WorkerSegmentClosed
	WorkerExited  // One attempt exited. The supervisor may retry.
	WorkerStopped // The supervisor applied a stop and finished all writes.
	WorkerSegmentFailed
)

// SegmentReport contains verified completion metadata for a single closed segment.
type SegmentReport struct {
	Sequence       uint64        `json:"sequence"`
	RelativePath   string        `json:"relative_path"`
	MediaPTSStart  int64         `json:"media_pts_start"`
	MediaPTSEnd    int64         `json:"media_pts_end"`
	Duration       time.Duration `json:"duration"`
	Bytes          int64         `json:"bytes"`
	Frames         int64         `json:"frames"`
	ClosedEvidence string        `json:"closed_evidence"`
}

// WorkerReport carries an asynchronous progress or exit report from an owned supervisor.
type WorkerReport struct {
	Kind           WorkerReportKind `json:"kind"`
	Generation     uint64           `json:"generation"`
	SessionID      string           `json:"session_id"`
	CameraID       CameraID         `json:"camera_id"`
	AttemptID      uint64           `json:"attempt_id"`
	At             time.Time        `json:"at"`
	Error          error            `json:"error,omitempty"`
	ExitCode       int              `json:"exit_code"`
	Segment        *SegmentReport   `json:"segment,omitempty"`
	ProgressBytes  int64            `json:"progress_bytes"`
	ProgressFrames int64            `json:"progress_frames"`
}

// CameraStatus summarizes current observable telemetry for a single camera.
type CameraStatus struct {
	CameraID       CameraID      `json:"camera_id"`
	DisplayName    string        `json:"display_name"`
	State          CameraState   `json:"state"`
	Health         CaptureHealth `json:"health"`
	SelectedURL    string        `json:"selected_url"`
	AttemptID      uint64        `json:"attempt_id"`
	TotalSegments  uint64        `json:"total_segments"`
	TotalBytes     int64         `json:"total_bytes"`
	LastProgressAt time.Time     `json:"last_progress_at"`
	LastError      string        `json:"last_error,omitempty"`
}

// DiskStatus summarizes storage health and reserve margins.
type DiskStatus struct {
	RootPath          string `json:"root_path"`
	FilesystemID      string `json:"filesystem_id"`
	Mounted           bool   `json:"mounted"`
	Writable          bool   `json:"writable"`
	AvailableBytes    uint64 `json:"available_bytes"`
	TotalBytes        uint64 `json:"total_bytes"`
	ReserveBytes      uint64 `json:"reserve_bytes"`
	ReserveSufficient bool   `json:"reserve_sufficient"`
}

// ServiceStatus is the point-in-time diagnostic snapshot published to NT or local status.
type ServiceStatus struct {
	SchemaVersion    int                       `json:"schema_version"`
	BootID           string                    `json:"boot_id"`
	Sequence         uint64                    `json:"sequence"`
	InstanceName     string                    `json:"instance_name"`
	Timestamp        time.Time                 `json:"timestamp"`
	Mode             Mode                      `json:"mode"`
	Control          ControlKnowledge          `json:"control"`
	DesiredRecording bool                      `json:"desired_recording"`
	DesiredReason    string                    `json:"desired_reason"`
	SessionState     SessionState              `json:"session_state"`
	CurrentSessionID string                    `json:"current_session_id,omitempty"`
	ActiveCameras    int                       `json:"active_cameras"`
	Recording        bool                      `json:"recording"` // True only when at least 1 camera has proven progress
	Disk             DiskStatus                `json:"disk"`
	Cameras          map[CameraID]CameraStatus `json:"cameras"`
	Metadata         MatchMetadata             `json:"metadata"`
	DroppedEvents    uint64                    `json:"dropped_events"`
	ErrorCount       uint64                    `json:"error_count"`
}
