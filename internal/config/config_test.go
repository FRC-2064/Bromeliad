package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/model"
)

func TestParseByteSize(t *testing.T) {
	ok := map[string]int64{
		"0":       0,
		"1024":    1024,
		"512MB":   512 << 20,
		"512mb":   512 << 20,
		"2GB":     2 << 30,
		"2G":      2 << 30,
		"1.5GB":   1610612736,
		"  4GB  ": 4 << 30,
		"900KB":   900 << 10,
		"1TB":     1 << 40,
	}
	for in, want := range ok {
		got, err := ParseByteSize(in)
		if err != nil {
			t.Errorf("ParseByteSize(%q) returned %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ParseByteSize(%q) = %d, want %d", in, got, want)
		}
	}

	invalid := []string{"", "lots", "-1GB", "GB", "1 2 GB", "NaN MB", "Inf GB"}
	for _, in := range invalid {
		if _, err := ParseByteSize(in); err == nil {
			t.Errorf("ParseByteSize(%q) accepted an invalid size", in)
		}
	}
}

func TestParseLogLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"debug": slog.LevelDebug,
		"info":  slog.LevelInfo,
		"":      slog.LevelInfo,
		"WARN":  slog.LevelWarn,
		"error": slog.LevelError,
	}
	for in, want := range cases {
		got, err := ParseLogLevel(in)
		if err != nil {
			t.Errorf("ParseLogLevel(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ParseLogLevel(%q) = %v, want %v", in, got, want)
		}
	}

	if _, err := ParseLogLevel("chatty"); err == nil {
		t.Error("ParseLogLevel accepted an unknown level")
	}
}

func TestDeriveRobotAddress(t *testing.T) {
	tests := []struct {
		team int
		want string
		err  bool
	}{
		{team: 2064, want: "10.20.64.2"},
		{team: 99, want: "10.0.99.2"},
		{team: 1, want: "10.0.1.2"},
		{team: 0, err: true},
		{team: -5, err: true},
		{team: 99999, err: true},
	}

	for _, tt := range tests {
		got, err := DeriveRobotAddress(tt.team)
		if tt.err {
			if err == nil {
				t.Errorf("DeriveRobotAddress(%d) expected error, got nil", tt.team)
			}
			continue
		}
		if err != nil {
			t.Errorf("DeriveRobotAddress(%d) unexpected error: %v", tt.team, err)
			continue
		}
		if got != tt.want {
			t.Errorf("DeriveRobotAddress(%d) = %q, want %q", tt.team, got, tt.want)
		}
	}
}

func TestNormalizeConfigDefaults(t *testing.T) {
	cfg, err := NormalizeConfig(Config{})
	if err != nil {
		t.Fatalf("NormalizeConfig failed: %v", err)
	}

	if cfg.NT.ServerAddress != "127.0.0.1" {
		t.Errorf("expected ServerAddress 127.0.0.1, got %q", cfg.NT.ServerAddress)
	}
	if cfg.NT.Port != 5810 {
		t.Errorf("expected Port 5810, got %d", cfg.NT.Port)
	}
	if cfg.Recording.Mode != model.ModeAuto {
		t.Errorf("expected Mode auto, got %q", cfg.Recording.Mode)
	}
	if cfg.Recording.Trigger != model.TriggerFMSAttachedOrEnabled {
		t.Errorf("expected Trigger fms-attached-or-enabled, got %q", cfg.Recording.Trigger)
	}
	if cfg.Recording.LingerDuration != 20*time.Second {
		t.Errorf("expected LingerDuration 20s, got %v", cfg.Recording.LingerDuration)
	}
	if cfg.Media.SegmentTargetDuration != 300*time.Second {
		t.Errorf("expected SegmentTargetDuration 300s, got %v", cfg.Media.SegmentTargetDuration)
	}
	if cfg.Storage.ReserveBytes != 2*1024*1024*1024 {
		t.Errorf("expected ReserveBytes 2GiB, got %d", cfg.Storage.ReserveBytes)
	}
	if cfg.Storage.ResumeReserveBytes <= cfg.Storage.ReserveBytes {
		t.Errorf("expected ResumeReserveBytes > ReserveBytes, got %d vs %d", cfg.Storage.ResumeReserveBytes, cfg.Storage.ReserveBytes)
	}
}

func TestNormalizeConfigValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		mod  func(c *Config)
	}{
		{
			name: "invalid port",
			mod:  func(c *Config) { c.NT.Port = 70000 },
		},
		{
			name: "invalid mode",
			mod:  func(c *Config) { c.Recording.Mode = "invalid-mode" },
		},
		{
			name: "invalid trigger",
			mod:  func(c *Config) { c.Recording.Trigger = "bad-trigger" },
		},
		{
			name: "stop-after without grace",
			mod: func(c *Config) {
				c.Recording.OnControlUnknown = model.OutageStopAfter
				c.Recording.ControlUnknownGrace = 0
			},
		},
		{
			name: "resume reserve less than reserve",
			mod: func(c *Config) {
				c.Storage.ReserveBytes = 2 * 1024 * 1024 * 1024
				c.Storage.ResumeReserveBytes = 1 * 1024 * 1024 * 1024
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var cfg Config
			tt.mod(&cfg)
			if _, err := NormalizeConfig(cfg); err == nil {
				t.Errorf("expected NormalizeConfig error for %s, got nil", tt.name)
			}
		})
	}
}

func TestLoadFromJSONStrict(t *testing.T) {
	validJSON := `{
		"instance": {"name": "test-box"},
		"nt": {"team_number": 2064}
	}`
	cfg, err := LoadFromJSON(strings.NewReader(validJSON))
	if err != nil {
		t.Fatalf("unexpected error parsing valid JSON: %v", err)
	}
	if cfg.NT.ServerAddress != "10.20.64.2" {
		t.Errorf("expected ServerAddress 10.20.64.2, got %q", cfg.NT.ServerAddress)
	}

	unknownFieldJSON := `{
		"instance": {"name": "test-box"},
		"unknown_field_surprise": 123
	}`
	if _, err := LoadFromJSON(strings.NewReader(unknownFieldJSON)); err == nil {
		t.Error("expected error for unknown field in JSON, got nil")
	}
}

func TestLegacyRecorderHTTPConfig(t *testing.T) {
	cfg, err := LoadFromJSON(strings.NewReader(`{"http":{
		"enabled":false, "listen_addr":":5100", "roborio_host":"10.20.64.2",
		"roborio_port":22, "roborio_user":"lvuser", "roborio_password":"old",
		"roborio_log_paths":["/u/logs"]
	}}`))
	if err != nil || cfg.HTTP.IsEnabled() || cfg.HTTP.ListenAddr != ":5100" {
		t.Fatalf("legacy config: %+v (%v)", cfg.HTTP, err)
	}
	if _, err := LoadFromJSON(strings.NewReader(`{"http":{"listen_adrr":":5100"}}`)); err == nil {
		t.Fatal("unknown HTTP settings should still be rejected")
	}
}
