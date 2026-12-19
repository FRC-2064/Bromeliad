package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/model"
)

var (
	ErrInvalidConfig   = errors.New("config: invalid configuration")
	ErrUnknownField    = errors.New("config: unknown field")
	ErrInvalidByteSize = errors.New("config: invalid byte size")
)

// Config represents the complete validated configuration for Bromeliad.
type Config struct {
	Instance      InstanceConfig      `json:"instance"`
	NT            NTConfig            `json:"nt"`
	Recording     RecordingConfig     `json:"recording"`
	Cameras       CamerasConfig       `json:"cameras"`
	Media         MediaConfig         `json:"media"`
	Storage       StorageConfig       `json:"storage"`
	Observability ObservabilityConfig `json:"observability"`
	Resources     ResourcesConfig     `json:"resources"`
	HTTP          HTTPConfig          `json:"http"`
}

// HTTPConfig configures the embedded web UI and REST API server.
type HTTPConfig struct {
	Enabled         *bool    `json:"enabled,omitempty"`
	ListenAddr      string   `json:"listen_addr"`
	RoboRIOHost     string   `json:"roborio_host,omitempty"`
	RoboRIOPort     int      `json:"roborio_port,omitempty"`
	RoboRIOUser     string   `json:"roborio_user,omitempty"`
	RoboRIOPassword string   `json:"roborio_password,omitempty"`
	RoboRIOLogPaths []string `json:"roborio_log_paths,omitempty"`
}

// IsEnabled reports whether the HTTP server should run (defaults to true).
func (h HTTPConfig) IsEnabled() bool {
	if h.Enabled == nil {
		return true
	}
	return *h.Enabled
}

// DefaultRoboRIOLogPaths returns the standard FRC roboRIO log directories scanned over SFTP.
func DefaultRoboRIOLogPaths() []string {
	return []string{
		"/u/logs",
		"/u",
		"/home/lvuser/logs",
		"/home/lvuser",
		"/var/local/natinst/log",
	}
}

type InstanceConfig struct {
	Name    string `json:"name"`
	Profile string `json:"profile"`
}

type NTConfig struct {
	ServerAddress        string        `json:"server_address"`
	Port                 int           `json:"port"`
	TeamNumber           int           `json:"team_number"`
	ClientName           string        `json:"client_name"`
	SourceProfile        string        `json:"source_profile"`
	NumericCompatibility bool          `json:"numeric_compatibility"`
	CommandCapacity      int           `json:"command_capacity"`
	InboundCapacity      int           `json:"inbound_capacity"`
	DialTimeout          time.Duration `json:"dial_timeout"`
}

type RecordingConfig struct {
	Mode                model.Mode         `json:"mode"`
	Trigger             model.TriggerType  `json:"trigger"`
	LingerDuration      time.Duration      `json:"linger_duration"`
	OnControlUnknown    model.OutagePolicy `json:"on_control_unknown"`
	ControlUnknownGrace time.Duration      `json:"control_unknown_grace"`
}

type StaticCamera struct {
	ID   model.CameraID `json:"id"`
	Name string         `json:"name"`
	URL  string         `json:"url"`
}

type CamerasConfig struct {
	MaxAdmitted       int            `json:"max_admitted"`
	MaxCandidates     int            `json:"max_candidates"`
	StaticSources     []StaticCamera `json:"static_sources"`
	PreferredNetworks []string       `json:"preferred_networks"`
	AllowLocalhost    bool           `json:"allow_localhost"`
	AllowHTTPS        bool           `json:"allow_https"`
}

type MediaConfig struct {
	Profile                 string        `json:"profile"`
	FFmpegPath              string        `json:"ffmpeg_path"`
	FFprobePath             string        `json:"ffprobe_path"`
	SegmentTargetDuration   time.Duration `json:"segment_target_duration"`
	MaxSegmentBytes         int64         `json:"max_segment_bytes"`
	ConnectTimeout          time.Duration `json:"connect_timeout"`
	WatchdogTimeout         time.Duration `json:"watchdog_timeout"`
	StopTimeout             time.Duration `json:"stop_timeout"`
	WholeServiceStopTimeout time.Duration `json:"whole_service_stop_timeout"`
	MaxRetryBackoff         time.Duration `json:"max_retry_backoff"`
}

type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		parsed, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("invalid duration %q: %w", s, err)
		}
		*d = Duration(parsed)
		return nil
	}
	var n float64
	if err := json.Unmarshal(b, &n); err == nil {
		*d = Duration(time.Duration(n))
		return nil
	}
	return errors.New("cannot unmarshal duration")
}

func (n *NTConfig) UnmarshalJSON(b []byte) error {
	type Alias NTConfig
	aux := struct {
		*Alias
		DialTimeout Duration `json:"dial_timeout"`
	}{
		Alias: (*Alias)(n),
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	if aux.DialTimeout != 0 {
		n.DialTimeout = time.Duration(aux.DialTimeout)
	}
	return nil
}

func (r *RecordingConfig) UnmarshalJSON(b []byte) error {
	type Alias RecordingConfig
	aux := struct {
		*Alias
		LingerDuration      Duration `json:"linger_duration"`
		ControlUnknownGrace Duration `json:"control_unknown_grace"`
	}{
		Alias: (*Alias)(r),
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	if aux.LingerDuration != 0 {
		r.LingerDuration = time.Duration(aux.LingerDuration)
	}
	if aux.ControlUnknownGrace != 0 {
		r.ControlUnknownGrace = time.Duration(aux.ControlUnknownGrace)
	}
	return nil
}

func (m *MediaConfig) UnmarshalJSON(b []byte) error {
	type Alias MediaConfig
	aux := struct {
		*Alias
		SegmentTargetDuration   Duration `json:"segment_target_duration"`
		ConnectTimeout          Duration `json:"connect_timeout"`
		WatchdogTimeout         Duration `json:"watchdog_timeout"`
		StopTimeout             Duration `json:"stop_timeout"`
		WholeServiceStopTimeout Duration `json:"whole_service_stop_timeout"`
		MaxRetryBackoff         Duration `json:"max_retry_backoff"`
	}{
		Alias: (*Alias)(m),
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	if aux.SegmentTargetDuration != 0 {
		m.SegmentTargetDuration = time.Duration(aux.SegmentTargetDuration)
	}
	if aux.ConnectTimeout != 0 {
		m.ConnectTimeout = time.Duration(aux.ConnectTimeout)
	}
	if aux.WatchdogTimeout != 0 {
		m.WatchdogTimeout = time.Duration(aux.WatchdogTimeout)
	}
	if aux.StopTimeout != 0 {
		m.StopTimeout = time.Duration(aux.StopTimeout)
	}
	if aux.WholeServiceStopTimeout != 0 {
		m.WholeServiceStopTimeout = time.Duration(aux.WholeServiceStopTimeout)
	}
	if aux.MaxRetryBackoff != 0 {
		m.MaxRetryBackoff = time.Duration(aux.MaxRetryBackoff)
	}
	return nil
}

func (s *StorageConfig) UnmarshalJSON(b []byte) error {
	type Alias StorageConfig
	aux := struct {
		*Alias
		CheckpointInterval Duration `json:"checkpoint_interval"`
	}{
		Alias: (*Alias)(s),
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	if aux.CheckpointInterval != 0 {
		s.CheckpointInterval = time.Duration(aux.CheckpointInterval)
	}
	return nil
}

func (o *ObservabilityConfig) UnmarshalJSON(b []byte) error {
	type Alias ObservabilityConfig
	aux := struct {
		*Alias
		StatusPublishInterval Duration `json:"status_publish_interval"`
	}{
		Alias: (*Alias)(o),
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	if aux.StatusPublishInterval != 0 {
		o.StatusPublishInterval = time.Duration(aux.StatusPublishInterval)
	}
	return nil
}

type StorageConfig struct {
	RecordingRoot         string        `json:"recording_root"`
	ExpectedMountIdentity string        `json:"expected_mount_identity,omitempty"`
	ReserveBytes          uint64        `json:"reserve_bytes"`
	ResumeReserveBytes    uint64        `json:"resume_reserve_bytes"`
	CheckpointInterval    time.Duration `json:"checkpoint_interval"`
	RetentionEnabled      bool          `json:"retention_enabled"`
	MaxRetainedSessions   int           `json:"max_retained_sessions"`
}

type ObservabilityConfig struct {
	LogLevel              slog.Level    `json:"log_level"`
	NTStatusPrefix        string        `json:"nt_status_prefix"`
	StatusPublishInterval time.Duration `json:"status_publish_interval"`
	StatusFilePath        string        `json:"status_file_path,omitempty"`
}

type ResourcesConfig struct {
	MaxLogLineBytes    int `json:"max_log_line_bytes"`
	MaxJournalBytes    int `json:"max_journal_bytes"`
	MaxURLBytes        int `json:"max_url_bytes"`
	MaxCameraNameBytes int `json:"max_camera_name_bytes"`
}

// DeriveRobotAddress converts an FRC team number to standard robot IP 10.TE.AM.2.
func DeriveRobotAddress(team int) (string, error) {
	if team <= 0 || team > 25599 {
		return "", fmt.Errorf("%w: invalid team number %d (must be 1-25599)", ErrInvalidConfig, team)
	}
	te := team / 100
	am := team % 100
	return fmt.Sprintf("10.%d.%d.2", te, am), nil
}

var byteSizeRegex = regexp.MustCompile(`(?i)^\s*([0-9]+(?:\.[0-9]+)?)\s*([a-z]*)\s*$`)

// ParseByteSize parses human-readable byte sizes (e.g. "512MB", "2GB", "1024").
func ParseByteSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("%w: empty size string", ErrInvalidByteSize)
	}
	m := byteSizeRegex.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("%w: cannot parse %q", ErrInvalidByteSize, s)
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0, fmt.Errorf("%w: invalid numeric value in %q", ErrInvalidByteSize, s)
	}

	unit := strings.ToUpper(m[2])
	var multiplier float64
	switch unit {
	case "", "B":
		multiplier = 1
	case "K", "KB", "KIB":
		multiplier = 1024
	case "M", "MB", "MIB":
		multiplier = 1024 * 1024
	case "G", "GB", "GIB":
		multiplier = 1024 * 1024 * 1024
	case "T", "TB", "TIB":
		multiplier = 1024 * 1024 * 1024 * 1024
	default:
		return 0, fmt.Errorf("%w: unknown unit %q in %q", ErrInvalidByteSize, m[2], s)
	}

	result := val * multiplier
	if result > float64(math.MaxInt64) {
		return 0, fmt.Errorf("%w: byte size overflow in %q", ErrInvalidByteSize, s)
	}
	return int64(result), nil
}

// ParseLogLevel converts string log levels to slog.Level.
func ParseLogLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("%w: unknown log level %q", ErrInvalidConfig, s)
	}
}

// NormalizeConfig validates and fills defaults for all configuration fields.
func NormalizeConfig(c Config) (Config, error) {
	// Instance
	if c.Instance.Name == "" {
		c.Instance.Name = "default"
	}
	if c.Instance.Profile == "" {
		c.Instance.Profile = "desktop-dev"
	}

	// NT
	if c.NT.Port <= 0 || c.NT.Port > 65535 {
		if c.NT.Port == 0 {
			c.NT.Port = 5810
		} else {
			return c, fmt.Errorf("%w: port %d out of valid range (1-65535)", ErrInvalidConfig, c.NT.Port)
		}
	}
	if c.NT.ClientName == "" {
		c.NT.ClientName = "Bromeliad"
	}
	if c.NT.SourceProfile == "" {
		c.NT.SourceProfile = "wpilib-2026-fmsinfo"
	}
	if c.NT.ServerAddress == "" {
		if c.NT.TeamNumber > 0 {
			addr, err := DeriveRobotAddress(c.NT.TeamNumber)
			if err != nil {
				return c, err
			}
			c.NT.ServerAddress = addr
		} else {
			c.NT.ServerAddress = "127.0.0.1"
		}
	}
	if c.NT.CommandCapacity <= 0 {
		c.NT.CommandCapacity = 256
	}
	if c.NT.InboundCapacity <= 0 {
		c.NT.InboundCapacity = 256
	}
	if c.NT.DialTimeout <= 0 {
		c.NT.DialTimeout = 5 * time.Second
	}

	// Recording
	if c.Recording.Mode == "" {
		c.Recording.Mode = model.ModeAuto
	}
	switch c.Recording.Mode {
	case model.ModeAuto, model.ModeForce, model.ModeOff:
	default:
		return c, fmt.Errorf("%w: invalid recording mode %q", ErrInvalidConfig, c.Recording.Mode)
	}

	if c.Recording.Trigger == "" {
		c.Recording.Trigger = model.TriggerFMSAttachedOrEnabled
	}
	switch c.Recording.Trigger {
	case model.TriggerFMSAttachedOrEnabled, model.TriggerFMSAttached, model.TriggerEnabled:
	default:
		return c, fmt.Errorf("%w: invalid recording trigger %q", ErrInvalidConfig, c.Recording.Trigger)
	}

	if c.Recording.LingerDuration <= 0 {
		c.Recording.LingerDuration = 20 * time.Second
	}

	if c.Recording.OnControlUnknown == "" {
		c.Recording.OnControlUnknown = model.OutageContinueExisting
	}
	switch c.Recording.OnControlUnknown {
	case model.OutageContinueExisting:
	case model.OutageStopAfter:
		if c.Recording.ControlUnknownGrace <= 0 {
			return c, fmt.Errorf("%w: control_unknown_grace must be positive when on_control_unknown is stop-after", ErrInvalidConfig)
		}
	default:
		return c, fmt.Errorf("%w: invalid on_control_unknown policy %q", ErrInvalidConfig, c.Recording.OnControlUnknown)
	}

	// Cameras
	if c.Cameras.MaxAdmitted <= 0 {
		c.Cameras.MaxAdmitted = 4
	}
	if c.Cameras.MaxCandidates <= 0 {
		c.Cameras.MaxCandidates = 8
	}

	// Media
	if c.Media.Profile == "" {
		c.Media.Profile = "http-mjpeg-copy-matroska"
	}
	if c.Media.FFmpegPath == "" {
		c.Media.FFmpegPath = "ffmpeg"
	}
	if c.Media.FFprobePath == "" {
		c.Media.FFprobePath = "ffprobe"
	}
	if c.Media.SegmentTargetDuration <= 0 {
		c.Media.SegmentTargetDuration = 300 * time.Second
	}
	if c.Media.MaxSegmentBytes <= 0 {
		c.Media.MaxSegmentBytes = 2 * 1024 * 1024 * 1024 // 2 GiB
	}
	if c.Media.ConnectTimeout <= 0 {
		c.Media.ConnectTimeout = 10 * time.Second
	}
	if c.Media.WatchdogTimeout <= 0 {
		c.Media.WatchdogTimeout = 10 * time.Second
	}
	if c.Media.StopTimeout <= 0 {
		c.Media.StopTimeout = 10 * time.Second
	}
	if c.Media.WholeServiceStopTimeout <= 0 {
		c.Media.WholeServiceStopTimeout = 30 * time.Second
	}
	if c.Media.MaxRetryBackoff <= 0 {
		c.Media.MaxRetryBackoff = 30 * time.Second
	}

	// Storage
	if c.Storage.RecordingRoot == "" {
		c.Storage.RecordingRoot = "./recordings"
	}
	c.Storage.RecordingRoot = filepath.Clean(c.Storage.RecordingRoot)
	if c.Storage.ReserveBytes == 0 {
		c.Storage.ReserveBytes = 2 * 1024 * 1024 * 1024 // 2 GiB
	}
	if c.Storage.ResumeReserveBytes == 0 {
		c.Storage.ResumeReserveBytes = c.Storage.ReserveBytes + (1 * 1024 * 1024 * 1024) // reserve + 1 GiB
	}
	if c.Storage.ResumeReserveBytes < c.Storage.ReserveBytes {
		return c, fmt.Errorf("%w: resume_reserve_bytes (%d) cannot be less than reserve_bytes (%d)", ErrInvalidConfig, c.Storage.ResumeReserveBytes, c.Storage.ReserveBytes)
	}
	if c.Storage.CheckpointInterval <= 0 {
		c.Storage.CheckpointInterval = 10 * time.Second
	}

	// Observability
	if c.Observability.NTStatusPrefix == "" {
		c.Observability.NTStatusPrefix = "/Bromeliad"
	}
	if c.Observability.StatusPublishInterval <= 0 {
		c.Observability.StatusPublishInterval = 1 * time.Second
	}

	// Resources
	if c.Resources.MaxLogLineBytes <= 0 {
		c.Resources.MaxLogLineBytes = 16384
	}
	if c.Resources.MaxJournalBytes <= 0 {
		c.Resources.MaxJournalBytes = 8 * 1024 * 1024
	}
	if c.Resources.MaxURLBytes <= 0 {
		c.Resources.MaxURLBytes = 2048
	}
	if c.Resources.MaxCameraNameBytes <= 0 {
		c.Resources.MaxCameraNameBytes = 1024
	}

	// HTTP / Web UI
	if c.HTTP.ListenAddr == "" {
		c.HTTP.ListenAddr = ":5805"
	}
	if c.HTTP.RoboRIOPort <= 0 || c.HTTP.RoboRIOPort > 65535 {
		if c.HTTP.RoboRIOPort == 0 {
			c.HTTP.RoboRIOPort = 22
		} else {
			return c, fmt.Errorf("%w: roborio_port %d out of valid range (1-65535)", ErrInvalidConfig, c.HTTP.RoboRIOPort)
		}
	}
	if c.HTTP.RoboRIOUser == "" {
		c.HTTP.RoboRIOUser = "lvuser"
	}
	if c.HTTP.RoboRIOHost == "" && c.NT.ServerAddress != "" {
		c.HTTP.RoboRIOHost = c.NT.ServerAddress
	}
	if len(c.HTTP.RoboRIOLogPaths) == 0 {
		c.HTTP.RoboRIOLogPaths = DefaultRoboRIOLogPaths()
	}

	return c, nil
}

// LoadFromJSON parses strict JSON configuration with unknown-field rejection.
func LoadFromJSON(r io.Reader) (Config, error) {
	var c Config
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	return NormalizeConfig(c)
}

// LoadFromFile reads and validates configuration from a file path.
func LoadFromFile(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	return LoadFromJSON(f)
}
