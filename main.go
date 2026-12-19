// Bromeliad is a dedicated Linux recording appliance for FRC robot coprocessors.
// It watches NetworkTables for robot/FMS state and CameraServer announcements,
// streams video directly from camera servers to local storage via FFmpeg, and
// provides a web UI + Pit PC collector for transferring footage and robot logs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/service"
	"github.com/FRC-2064/Bromeliad/internal/webui"
)

// Version is stamped at build time via -ldflags "-X main.Version=...".
var Version = "v2.0.0-rewrite"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "presenter" {
		if err := runPresenter(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "bromeliad presenter: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "pit" {
		if err := runPit(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "bromeliad pit: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "bromeliad: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	fs := flag.NewFlagSet("bromeliad", flag.ContinueOnError)

	configPath := fs.String("config", "", "path to JSON configuration file")
	teamNum := fs.Int("team", 0, "FRC team number; derives 10.TE.AM.2")
	serverAddr := fs.String("server", "", "NetworkTables server address override")
	port := fs.Int("port", 0, "NetworkTables server port override")
	recPath := fs.String("path", "", "storage recording root directory")
	modeStr := fs.String("mode", "", "recording mode override: auto, force, off")
	httpAddr := fs.String("http", "", "HTTP web UI/API listen address override (e.g. :5805, or 'off' to disable)")
	checkMode := fs.Bool("check", false, "validate configuration and system dependencies, then exit")
	showVersion := fs.Bool("version", false, "print version information and exit")

	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if *showVersion {
		fmt.Printf("bromeliad %s\n", Version)
		return nil
	}

	// 1. Load initial configuration
	var cfg config.Config
	var err error
	if *configPath != "" {
		cfg, err = config.LoadFromFile(*configPath)
		if err != nil {
			return fmt.Errorf("failed to load config file %q: %w", *configPath, err)
		}
	} else {
		cfg, err = config.NormalizeConfig(config.Config{})
		if err != nil {
			return fmt.Errorf("failed to load default config: %w", err)
		}
	}

	// 2. Apply CLI overrides
	if *teamNum > 0 {
		cfg.NT.TeamNumber = *teamNum
		addr, err := config.DeriveRobotAddress(*teamNum)
		if err != nil {
			return err
		}
		cfg.NT.ServerAddress = addr
		cfg.HTTP.RoboRIOHost = addr
	}
	if *serverAddr != "" {
		cfg.NT.ServerAddress = *serverAddr
		cfg.HTTP.RoboRIOHost = *serverAddr
	}
	if *port > 0 {
		cfg.NT.Port = *port
	}
	if *recPath != "" {
		cfg.Storage.RecordingRoot = *recPath
	}
	if *modeStr != "" {
		cfg.Recording.Mode = model.Mode(*modeStr)
	}
	if *httpAddr != "" {
		if strings.EqualFold(*httpAddr, "off") || strings.EqualFold(*httpAddr, "false") || strings.EqualFold(*httpAddr, "none") {
			disabled := false
			cfg.HTTP.Enabled = &disabled
		} else {
			enabled := true
			cfg.HTTP.Enabled = &enabled
			cfg.HTTP.ListenAddr = *httpAddr
		}
	}

	cfg, err = config.NormalizeConfig(cfg)
	if err != nil {
		return fmt.Errorf("invalid effective configuration: %w", err)
	}

	// 3. Verify media dependencies
	if err := CheckFFmpeg(); err != nil {
		if *checkMode {
			fmt.Printf("Dependency check failed: %v\n", err)
			return err
		}
		return err
	}

	if *checkMode {
		fmt.Printf("Configuration check: OK (profile: %s, mode: %s, server: %s:%d, root: %s, http: %s)\n",
			cfg.Instance.Profile, cfg.Recording.Mode, cfg.NT.ServerAddress, cfg.NT.Port, cfg.Storage.RecordingRoot, cfg.HTTP.ListenAddr)
		return nil
	}

	// 4. Initialize logger (teed to in-memory ring buffer for live web UI diagnostics)
	logBuf := service.NewLogRingBuffer(500)
	textHandler := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: cfg.Observability.LogLevel,
	})
	logger := slog.New(service.NewTeeLogHandler(textHandler, logBuf))
	slog.SetDefault(logger)

	slog.Info("starting bromeliad",
		"version", Version,
		"instance", cfg.Instance.Name,
		"profile", cfg.Instance.Profile,
		"server", fmt.Sprintf("%s:%d", cfg.NT.ServerAddress, cfg.NT.Port),
		"mode", cfg.Recording.Mode,
		"path", cfg.Storage.RecordingRoot,
		"http_enabled", cfg.HTTP.IsEnabled(),
		"http_addr", cfg.HTTP.ListenAddr,
	)

	// 5. Instantiate and start service
	svc, err := service.NewService(cfg, nil)
	if err != nil {
		return fmt.Errorf("failed to initialize service: %w", err)
	}
	defer svc.Close()

	if err := svc.Start(); err != nil {
		return fmt.Errorf("failed to start service: %w", err)
	}

	// 6. Start embedded HTTP UI & API server (coprocessor mode)
	var httpSrv *http.Server
	if cfg.HTTP.IsEnabled() {
		uiSrv := webui.NewCoprocessorServer(svc, logBuf, nil, Version)
		httpSrv = &http.Server{
			Addr:              cfg.HTTP.ListenAddr,
			Handler:           uiSrv.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() {
			slog.Info("web UI listening", "addr", cfg.HTTP.ListenAddr)
			if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("http server error", "err", err)
			}
		}()
	}

	// 7. Wait for OS signals for graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	sig := <-sigChan
	slog.Info("received shutdown signal", "signal", sig.String())

	if httpSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = httpSrv.Shutdown(ctx)
		cancel()
	}

	// svc.Close() is called via defer
	return nil
}
