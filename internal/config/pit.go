package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PitConfig holds persistent configuration for `bromeliad pit` running on a Pit PC.
type PitConfig struct {
	TeamNumber        int      `json:"team_number"`
	CoprocessorURL    string   `json:"coprocessor_url"`
	RoboRIOHost       string   `json:"roborio_host"`
	RoboRIOPort       int      `json:"roborio_port"`
	RoboRIOUser       string   `json:"roborio_user"`
	RoboRIOPassword   string   `json:"roborio_password"`
	RoboRIOLogPaths   []string `json:"roborio_log_paths"`
	DestDir           string   `json:"dest_dir"`
	FolderLayout      string   `json:"folder_layout"` // "event-match" | "session-id"
	AutoTranscodeMP4  bool     `json:"auto_transcode_mp4"`
	VerifyChecksums   bool     `json:"verify_checksums"`
	ListenAddr        string   `json:"listen_addr"`
	AllowLAN          bool     `json:"allow_lan"`
	EventKey          string   `json:"event_key"`
	TBAApiKey         string   `json:"tba_api_key"`
	NexusApiKey       string   `json:"nexus_api_key"`
	EnableStatbotics  bool     `json:"enable_statbotics"`
	AutoSyncOnConnect bool     `json:"auto_sync_on_connect"`
	QueueAlertSound   bool     `json:"queue_alert_sound"`
}

// DefaultPitConfig returns a PitConfig populated with sensible competition defaults.
func DefaultPitConfig() PitConfig {
	return PitConfig{
		TeamNumber:       2064,
		EnableStatbotics: true,
		QueueAlertSound:  true,
	}
}

// DefaultPitConfigPath returns the platform-appropriate user config path for Pit PC settings.
func DefaultPitConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home, _ := os.UserHomeDir()
		if home == "" {
			return "bromeliad-pit.json"
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "bromeliad", "pit.json")
}

// DefaultPitDestDir returns a sensible default footage & log destination on the Pit PC.
func DefaultPitDestDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "./bromeliad-pit-data"
	}
	return filepath.Join(home, "Bromeliad")
}

// NormalizePitConfig fills defaults and validates a PitConfig.
func NormalizePitConfig(c PitConfig) (PitConfig, error) {
	if c.TeamNumber < 0 || c.TeamNumber > 25599 {
		return c, fmt.Errorf("%w: invalid team number %d", ErrInvalidConfig, c.TeamNumber)
	}
	if c.RoboRIOHost == "" {
		if c.TeamNumber > 0 {
			addr, err := DeriveRobotAddress(c.TeamNumber)
			if err != nil {
				return c, err
			}
			c.RoboRIOHost = addr
		} else {
			c.RoboRIOHost = "127.0.0.1"
		}
	}
	if c.RoboRIOPort == 0 {
		c.RoboRIOPort = 22
	}
	if c.RoboRIOPort < 1 || c.RoboRIOPort > 65535 {
		return c, fmt.Errorf("%w: roborio_port %d out of range", ErrInvalidConfig, c.RoboRIOPort)
	}
	if c.RoboRIOUser == "" {
		c.RoboRIOUser = "lvuser"
	}
	if len(c.RoboRIOLogPaths) == 0 {
		c.RoboRIOLogPaths = DefaultRoboRIOLogPaths()
	} else {
		cleaned := make([]string, 0, len(c.RoboRIOLogPaths))
		for _, p := range c.RoboRIOLogPaths {
			p = strings.TrimSpace(p)
			if p != "" {
				cleaned = append(cleaned, p)
			}
		}
		if len(cleaned) == 0 {
			cleaned = DefaultRoboRIOLogPaths()
		}
		c.RoboRIOLogPaths = cleaned
	}

	c.CoprocessorURL = strings.TrimRight(strings.TrimSpace(c.CoprocessorURL), "/")
	if c.CoprocessorURL == "" {
		c.CoprocessorURL = "http://bromeliad.local:5805"
	}
	if !strings.HasPrefix(c.CoprocessorURL, "http://") && !strings.HasPrefix(c.CoprocessorURL, "https://") {
		c.CoprocessorURL = "http://" + c.CoprocessorURL
	}

	if strings.TrimSpace(c.DestDir) == "" {
		c.DestDir = DefaultPitDestDir()
	}
	c.DestDir = filepath.Clean(c.DestDir)

	switch c.FolderLayout {
	case "", "event-match":
		c.FolderLayout = "event-match"
	case "session-id":
	default:
		return c, fmt.Errorf("%w: invalid folder_layout %q", ErrInvalidConfig, c.FolderLayout)
	}

	c.EventKey = strings.TrimSpace(strings.ToLower(c.EventKey))
	c.TBAApiKey = strings.TrimSpace(c.TBAApiKey)
	c.NexusApiKey = strings.TrimSpace(c.NexusApiKey)

	if strings.TrimSpace(c.ListenAddr) == "" {
		if c.AllowLAN {
			c.ListenAddr = "0.0.0.0:5806"
		} else {
			c.ListenAddr = "127.0.0.1:5806"
		}
	} else if c.AllowLAN && strings.HasPrefix(c.ListenAddr, "127.0.0.1:") {
		c.ListenAddr = "0.0.0.0:" + strings.TrimPrefix(c.ListenAddr, "127.0.0.1:")
	}

	return c, nil
}

// LoadPitConfig reads a PitConfig file if it exists, returning defaults otherwise.
func LoadPitConfig(path string) (PitConfig, error) {
	if path == "" {
		path = DefaultPitConfigPath()
	}
	cfg := DefaultPitConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NormalizePitConfig(cfg)
		}
		return PitConfig{}, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return PitConfig{}, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	return NormalizePitConfig(cfg)
}

// SavePitConfig atomically persists PitConfig to disk.
func SavePitConfig(path string, cfg PitConfig) error {
	if path == "" {
		path = DefaultPitConfigPath()
	}
	norm, err := NormalizePitConfig(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
