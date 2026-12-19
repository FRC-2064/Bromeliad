package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/pitdata"
	"github.com/FRC-2064/Bromeliad/internal/pitstate"
	"github.com/FRC-2064/Bromeliad/internal/transfer"
	"github.com/FRC-2064/Bromeliad/internal/webui"
)

func runPit(args []string) error {
	fs := flag.NewFlagSet("bromeliad pit", flag.ContinueOnError)

	cfgPath := fs.String("config", config.DefaultPitConfigPath(), "path to Pit PC configuration JSON")
	teamNum := fs.Int("team", 0, "FRC team number; derives 10.TE.AM.2 for roboRIO")
	eventKey := fs.String("event", "", "FRC event key for TBA/Nexus/Statbotics (e.g. 2026cthar)")
	coprocURL := fs.String("coprocessor", "", "coprocessor Bromeliad URL (e.g. http://bromeliad.local:5805)")
	roborioHost := fs.String("roborio", "", "roboRIO SFTP host override")
	destDir := fs.String("dest", "", "Pit PC destination folder for footage and robot logs")
	listenAddr := fs.String("listen", "", "local Pit UI listen address (default 127.0.0.1:5806, or 0.0.0.0:5806 with -lan)")
	allowLAN := fs.Bool("lan", false, "bind on all network interfaces so Pit TV and pit tablets can connect over LAN")
	noOpen := fs.Bool("no-open", false, "do not automatically open the Pit UI in a web browser")
	showVersion := fs.Bool("version", false, "print version information and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if *showVersion {
		fmt.Printf("bromeliad pit %s\n", Version)
		return nil
	}

	cfg, err := config.LoadPitConfig(*cfgPath)
	if err != nil {
		return fmt.Errorf("failed to load pit config: %w", err)
	}

	if *teamNum > 0 {
		cfg.TeamNumber = *teamNum
		addr, err := config.DeriveRobotAddress(*teamNum)
		if err != nil {
			return err
		}
		cfg.RoboRIOHost = addr
	}
	if *eventKey != "" {
		cfg.EventKey = *eventKey
	}
	if *coprocURL != "" {
		cfg.CoprocessorURL = *coprocURL
	}
	if *roborioHost != "" {
		cfg.RoboRIOHost = *roborioHost
	}
	if *destDir != "" {
		cfg.DestDir = *destDir
	}
	if *allowLAN {
		cfg.AllowLAN = true
	}
	if *listenAddr != "" {
		cfg.ListenAddr = *listenAddr
	}

	cfg, err = config.NormalizePitConfig(cfg)
	if err != nil {
		return fmt.Errorf("invalid pit configuration: %w", err)
	}

	// Ensure destination directory exists
	if err := os.MkdirAll(cfg.DestDir, 0755); err != nil {
		return fmt.Errorf("failed to create destination folder %q: %w", cfg.DestDir, err)
	}
	_ = config.SavePitConfig(*cfgPath, cfg)

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	mgr := transfer.NewManager(cfg, nil)
	defer mgr.Close()

	pitState := pitstate.NewStore(cfg.DestDir)
	pitPoller := pitdata.NewPoller(cfg, nil)
	pitPoller.Start()
	defer pitPoller.Close()

	uiSrv := webui.NewPitServer(
		*cfgPath,
		cfg,
		mgr,
		nil,
		Version,
		webui.WithPitState(pitState),
		webui.WithPitData(pitPoller),
	)

	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()
	uiSrv.StartAutoSyncWatcher(bgCtx)

	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", cfg.ListenAddr, err)
	}

	displayURL := formatDisplayURL(ln.Addr().String())
	httpSrv := &http.Server{
		Handler:           uiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	logAttrs := []any{
		"version", Version,
		"ui_url", displayURL,
		"pit_tv_url", displayURL + "/display",
		"coprocessor", cfg.CoprocessorURL,
		"roborio", cfg.RoboRIOHost,
		"dest", cfg.DestDir,
		"event", cfg.EventKey,
		"allow_lan", cfg.AllowLAN,
		"ffmpeg_available", mgr.FFmpegAvailable(),
	}
	if cfg.AllowLAN {
		if lanURLs := webui.DetectLANURLs(ln.Addr().String()); len(lanURLs) > 0 {
			logAttrs = append(logAttrs, "lan_urls", strings.Join(lanURLs, ", "))
		}
	}
	slog.Info("starting bromeliad pit dashboard", logAttrs...)

	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("pit HTTP server error", "err", err)
		}
	}()

	if !*noOpen {
		go openBrowser(displayURL)
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	sig := <-sigChan
	slog.Info("shutting down pit dashboard", "signal", sig.String())

	bgCancel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
	return nil
}

func formatDisplayURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("http://%s:%s", host, port)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return
	}
	_ = cmd.Start()
}
