package webui

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/pitdata"
	"github.com/FRC-2064/Bromeliad/internal/pitstate"
	"github.com/FRC-2064/Bromeliad/internal/riologs"
	"github.com/FRC-2064/Bromeliad/internal/service"
	"github.com/FRC-2064/Bromeliad/internal/storage"
	"github.com/FRC-2064/Bromeliad/internal/transfer"
)

// ServerMode distinguishes whether this HTTP server runs on the robot coprocessor or on a Pit PC.
type ServerMode string

const (
	ModeCoprocessor ServerMode = "coprocessor"
	ModePit         ServerMode = "pit"
)

// Server serves the embedded @frc2064/ui SPA and REST/SSE APIs for Bromeliad.
type Server struct {
	mode    ServerMode
	version string

	// Coprocessor mode fields
	svc    *service.Service
	logBuf *service.LogRingBuffer

	// Pit mode fields
	mu         sync.RWMutex
	pitCfgPath string
	pitCfg     config.PitConfig
	mgr        *transfer.Manager
	pitState   *pitstate.Store
	pitData    *pitdata.Poller

	rio          riologs.Provider
	proxyClient  *http.Client
	streamClient *http.Client
	mux          *http.ServeMux
}

// NewCoprocessorServer creates an HTTP server backed by the local recording Service.
func NewCoprocessorServer(
	svc *service.Service,
	logBuf *service.LogRingBuffer,
	rio riologs.Provider,
	version string,
) *Server {
	if rio == nil {
		rio = riologs.NewSFTPProvider()
	}
	s := &Server{
		mode:    ModeCoprocessor,
		version: version,
		svc:     svc,
		logBuf:  logBuf,
		rio:     rio,
		proxyClient: &http.Client{
			Timeout: 4 * time.Second,
		},
		streamClient: &http.Client{
			Timeout: 0,
		},
	}
	s.mux = s.buildMux()
	return s
}

// NewPitServer creates a Pit PC HTTP server backed by transfer.Manager, pitstate.Store, and pitdata.Poller.
func NewPitServer(
	cfgPath string,
	cfg config.PitConfig,
	mgr *transfer.Manager,
	rio riologs.Provider,
	version string,
	opts ...PitServerOption,
) *Server {
	if rio == nil {
		rio = riologs.NewSFTPProvider()
	}
	s := &Server{
		mode:       ModePit,
		version:    version,
		pitCfgPath: cfgPath,
		pitCfg:     cfg,
		mgr:        mgr,
		rio:        rio,
		proxyClient: &http.Client{
			Timeout: 3 * time.Second,
		},
		streamClient: &http.Client{
			Timeout: 0,
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.pitState == nil {
		s.pitState = pitstate.NewStore(cfg.DestDir)
	}
	if s.pitData == nil {
		s.pitData = pitdata.NewPoller(cfg, nil)
	}
	s.mux = s.buildMux()
	return s
}

// PitServerOption customizes optional Pit Dashboard stores on NewPitServer.
type PitServerOption func(*Server)

// WithPitState supplies a pre-initialized pitstate.Store.
func WithPitState(st *pitstate.Store) PitServerOption {
	return func(s *Server) { s.pitState = st }
}

// WithPitData supplies a pre-initialized pitdata.Poller.
func WithPitData(pd *pitdata.Poller) PitServerOption {
	return func(s *Server) { s.pitData = pd }
}

// Handler returns the root http.Handler.
func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) buildMux() *http.ServeMux {
	mux := http.NewServeMux()

	// Info, status & live SSE
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("POST /api/mode", s.handleSetMode)
	mux.HandleFunc("POST /api/test-connections", s.handleTestConnections)

	// Sessions & footage
	mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	mux.HandleFunc("POST /api/sessions/cleanup", s.handleCleanupSessions)
	mux.HandleFunc("GET /api/sessions/{id}", s.handleGetSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", s.handleDeleteSession)
	mux.HandleFunc("GET /api/sessions/{id}/archive.tar", s.handleSessionArchive)
	mux.HandleFunc("GET /api/sessions/{id}/files/{path...}", s.handleSessionFile)

	// Bromeliad logs (session logs + live daemon ring buffer)
	mux.HandleFunc("GET /api/logs/bromeliad", s.handleListBromeliadLogs)
	mux.HandleFunc("POST /api/logs/bromeliad/cleanup", s.handleCleanupBromeliadLogs)
	mux.HandleFunc("GET /api/logs/service", s.handleServiceLogs)
	mux.HandleFunc("DELETE /api/logs/service", s.handleClearServiceLogs)

	// roboRIO SFTP logs (all robot logs + cleanup)
	mux.HandleFunc("GET /api/roborio/logs", s.handleListRoboRIOLogs)
	mux.HandleFunc("GET /api/roborio/logs/file", s.handleRoboRIOLogFile)
	mux.HandleFunc("POST /api/roborio/logs/cleanup", s.handleCleanupRoboRIOLogs)

	// Pit PC transfer & configuration endpoints
	mux.HandleFunc("GET /api/pit/config", s.handleGetPitConfig)
	mux.HandleFunc("PUT /api/pit/config", s.handlePutPitConfig)
	mux.HandleFunc("GET /api/pit/sync-state", s.handlePitSyncState)
	mux.HandleFunc("GET /api/pit/transfers", s.handleListTransfers)
	mux.HandleFunc("POST /api/pit/transfers", s.handleCreateTransfer)
	mux.HandleFunc("DELETE /api/pit/transfers/{id}", s.handleCancelTransfer)

	// Pit Dashboard (event feed, batteries, checklist, issues)
	s.registerPitDashboardRoutes(mux)

	// Embedded SPA
	mux.Handle("/", spaHandler())
	return mux
}

func (s *Server) currentPitConfig() config.PitConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pitCfg
}

func (s *Server) currentRoboRIOTarget() riologs.Target {
	if s.mode == ModePit {
		cfg := s.currentPitConfig()
		return riologs.Target{
			Host:     cfg.RoboRIOHost,
			Port:     cfg.RoboRIOPort,
			User:     cfg.RoboRIOUser,
			Password: cfg.RoboRIOPassword,
			LogPaths: cfg.RoboRIOLogPaths,
		}
	}
	cfg := s.svc.Config()
	return riologs.Target{
		Host:     cfg.HTTP.RoboRIOHost,
		Port:     cfg.HTTP.RoboRIOPort,
		User:     cfg.HTTP.RoboRIOUser,
		Password: cfg.HTTP.RoboRIOPassword,
		LogPaths: cfg.HTTP.RoboRIOLogPaths,
	}
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	hostname, _ := os.Hostname()
	_, ffmpegErr := exec.LookPath("ffmpeg")

	resp := map[string]any{
		"mode":             s.mode,
		"version":          s.version,
		"hostname":         hostname,
		"ffmpeg_available": ffmpegErr == nil,
	}
	if s.mode == ModePit {
		cfg := s.currentPitConfig()
		resp["team_number"] = cfg.TeamNumber
		resp["coprocessor_url"] = cfg.CoprocessorURL
		resp["roborio_host"] = cfg.RoboRIOHost
		resp["dest_dir"] = cfg.DestDir
		resp["event_key"] = cfg.EventKey
		resp["allow_lan"] = cfg.AllowLAN
		resp["auto_sync_on_connect"] = cfg.AutoSyncOnConnect
		resp["queue_alert_sound"] = cfg.QueueAlertSound
		if cfg.AllowLAN {
			resp["lan_urls"] = DetectLANURLs(cfg.ListenAddr)
		}
	} else {
		cfg := s.svc.Config()
		resp["instance_name"] = cfg.Instance.Name
		resp["profile"] = cfg.Instance.Profile
		resp["team_number"] = cfg.NT.TeamNumber
		resp["roborio_host"] = cfg.HTTP.RoboRIOHost
		resp["recording_root"] = cfg.Storage.RecordingRoot
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if s.mode == ModeCoprocessor {
		st := s.svc.Status()
		writeJSON(w, http.StatusOK, map[string]any{
			"mode":                  s.mode,
			"coprocessor_reachable": true,
			"service":               st,
			"roborio_host":          s.svc.Config().HTTP.RoboRIOHost,
		})
		return
	}

	// Pit mode: fetch coprocessor status (non-blocking if offline) + attach local sync state
	cfg := s.currentPitConfig()
	resp := map[string]any{
		"mode":                  s.mode,
		"coprocessor_url":       cfg.CoprocessorURL,
		"roborio_host":          cfg.RoboRIOHost,
		"coprocessor_reachable": false,
		"pit_sync":              s.mgr.SyncState(),
	}

	st, err := s.fetchRemoteStatus(r.Context(), cfg.CoprocessorURL)
	if err != nil {
		resp["coprocessor_error"] = err.Error()
	} else {
		resp["coprocessor_reachable"] = true
		resp["service"] = st
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) fetchRemoteStatus(ctx context.Context, baseURL string) (*model.ServiceStatus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/status", nil)
	if err != nil {
		return nil, err
	}
	res, err := s.proxyClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("coprocessor returned HTTP %d", res.StatusCode)
	}
	var payload struct {
		Service *model.ServiceStatus `json:"service"`
	}
	if err := json.NewDecoder(res.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if payload.Service == nil {
		return nil, errors.New("coprocessor response missing service status")
	}
	return payload.Service, nil
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	sendEvent := func(event string, payload any) {
		data, err := json.Marshal(payload)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		flusher.Flush()
	}

	if s.mode == ModeCoprocessor {
		statusCh, cancelStatus := s.svc.SubscribeStatus()
		defer cancelStatus()

		var logCh <-chan service.LogEntry
		var cancelLog func()
		if s.logBuf != nil {
			logCh, cancelLog = s.logBuf.Subscribe()
			defer cancelLog()
		}

		// Initial snapshot
		sendEvent("status", map[string]any{
			"coprocessor_reachable": true,
			"service":               s.svc.Status(),
		})

		heartbeat := time.NewTicker(15 * time.Second)
		defer heartbeat.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case st, ok := <-statusCh:
				if !ok {
					return
				}
				sendEvent("status", map[string]any{
					"coprocessor_reachable": true,
					"service":               st,
				})
			case entry, ok := <-logCh:
				if !ok {
					logCh = nil
					continue
				}
				sendEvent("log", entry)
			case <-heartbeat.C:
				_, _ = fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			}
		}
	}

	// Pit mode SSE: push transfer jobs, pit state, competition feed, and periodic coprocessor status
	jobCh, cancelJobs := s.mgr.Subscribe()
	defer cancelJobs()

	var stateCh <-chan pitstate.PitState
	if s.pitState != nil {
		var cancelState func()
		stateCh, cancelState = s.pitState.Subscribe()
		defer cancelState()
		sendEvent("pit_state", s.pitState.Snapshot())
	}

	var eventCh <-chan pitdata.EventSnapshot
	if s.pitData != nil {
		var cancelEvent func()
		eventCh, cancelEvent = s.pitData.Subscribe()
		defer cancelEvent()
		sendEvent("event_data", s.pitData.Snapshot())
	}

	sendEvent("jobs", s.mgr.ListJobs())
	sendEvent("sync", s.mgr.SyncState())

	pollTicker := time.NewTicker(2500 * time.Millisecond)
	defer pollTicker.Stop()

	pushRemoteStatus := func() {
		cfg := s.currentPitConfig()
		st, err := s.fetchRemoteStatus(r.Context(), cfg.CoprocessorURL)
		if err != nil {
			sendEvent("status", map[string]any{
				"coprocessor_reachable": false,
				"coprocessor_error":     err.Error(),
			})
			return
		}
		sendEvent("status", map[string]any{
			"coprocessor_reachable": true,
			"service":               st,
		})
	}
	pushRemoteStatus()

	for {
		select {
		case <-r.Context().Done():
			return
		case jobs, ok := <-jobCh:
			if !ok {
				return
			}
			sendEvent("jobs", jobs)
			sendEvent("sync", s.mgr.SyncState())
		case st, ok := <-stateCh:
			if !ok {
				stateCh = nil
				continue
			}
			sendEvent("pit_state", st)
		case ev, ok := <-eventCh:
			if !ok {
				eventCh = nil
				continue
			}
			sendEvent("event_data", ev)
		case <-pollTicker.C:
			pushRemoteStatus()
		}
	}
}

func (s *Server) handleSetMode(w http.ResponseWriter, r *http.Request) {
	if s.mode == ModePit {
		s.proxyJSON(w, r, http.MethodPost, "/api/mode")
		return
	}
	var body struct {
		Mode model.Mode `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	st, err := s.svc.SetMode(body.Mode)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"mode":    st.Mode,
		"service": st,
	})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	if s.mode == ModePit {
		cfg := s.currentPitConfig()
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, cfg.CoprocessorURL+"/api/sessions", nil)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"reachable": false, "error": err.Error(), "sessions": []any{}})
			return
		}
		resp, err := s.proxyClient.Do(req)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"reachable": false, "error": err.Error(), "sessions": []any{}})
			return
		}
		defer resp.Body.Close()
		var payload map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"reachable": false, "error": err.Error(), "sessions": []any{}})
			return
		}
		payload["reachable"] = resp.StatusCode == http.StatusOK
		writeJSON(w, http.StatusOK, payload)
		return
	}

	activeID := s.svc.Status().CurrentSessionID
	sessions, err := s.svc.Store().ListSessions(activeID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reachable": true,
		"sessions":  sessions,
	})
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.mode == ModePit {
		s.proxyJSON(w, r, http.MethodGet, "/api/sessions/"+url.PathEscape(id))
		return
	}
	activeID := s.svc.Status().CurrentSessionID
	detail, err := s.svc.Store().GetSession(id, activeID)
	if err != nil {
		if errors.Is(err, storage.ErrSessionNotFound) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		if errors.Is(err, storage.ErrInvalidPath) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.mode == ModePit {
		s.proxyJSON(w, r, http.MethodDelete, "/api/sessions/"+url.PathEscape(id))
		return
	}
	activeID := s.svc.Status().CurrentSessionID
	if err := s.svc.Store().DeleteSession(id, activeID); err != nil {
		switch {
		case errors.Is(err, storage.ErrSessionActive):
			writeError(w, http.StatusConflict, "cannot delete an actively recording session")
		case errors.Is(err, storage.ErrSessionNotFound):
			writeError(w, http.StatusNotFound, "session not found")
		case errors.Is(err, storage.ErrInvalidPath):
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleCleanupSessions(w http.ResponseWriter, r *http.Request) {
	if s.mode == ModePit {
		s.proxyJSON(w, r, http.MethodPost, "/api/sessions/cleanup")
		return
	}
	var body struct {
		SessionIDs []string `json:"session_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	activeID := s.svc.Status().CurrentSessionID
	deleted := make([]string, 0, len(body.SessionIDs))
	type failure struct {
		SessionID string `json:"session_id"`
		Error     string `json:"error"`
	}
	var failed []failure
	var freedBytes int64

	for _, id := range body.SessionIDs {
		var sz int64
		if detail, err := s.svc.Store().GetSession(id, activeID); err == nil {
			sz = detail.TotalBytes + detail.LogBytes
		}
		if err := s.svc.Store().DeleteSession(id, activeID); err != nil {
			failed = append(failed, failure{SessionID: id, Error: err.Error()})
			continue
		}
		deleted = append(deleted, id)
		freedBytes += sz
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":     deleted,
		"failed":      failed,
		"freed_bytes": freedBytes,
	})
}

func (s *Server) handleSessionFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rel := r.PathValue("path")
	if s.mode == ModePit {
		parts := strings.Split(rel, "/")
		for i, p := range parts {
			parts[i] = url.PathEscape(p)
		}
		target := "/api/sessions/" + url.PathEscape(id) + "/files/" + strings.Join(parts, "/")
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		s.proxyStream(w, r, target)
		return
	}

	fullPath, err := s.svc.Store().ResolveSessionFile(id, rel)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	f, err := os.Open(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}

	if r.URL.Query().Get("preview") == "1" {
		const maxPreview = 256 * 1024
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.Copy(w, io.LimitReader(f, maxPreview))
		return
	}

	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(fullPath)))
	}
	if strings.HasSuffix(strings.ToLower(fullPath), ".mkv") {
		w.Header().Set("Content-Type", "video/x-matroska")
	}
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
}

func (s *Server) handleSessionArchive(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.mode == ModePit {
		s.proxyStream(w, r, "/api/sessions/"+url.PathEscape(id)+"/archive.tar")
		return
	}
	activeID := s.svc.Status().CurrentSessionID
	detail, err := s.svc.Store().GetSession(id, activeID)
	if err != nil {
		if errors.Is(err, storage.ErrSessionNotFound) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	sessionDir := filepath.Join(s.svc.Store().Root(), "sessions", detail.SessionID)
	fileName := fmt.Sprintf("bromeliad_%s.tar", detail.SessionID)
	if detail.MatchLabel != "" && detail.MatchLabel != "Unidentified" {
		fileName = fmt.Sprintf("bromeliad_%s_%s.tar", detail.MatchLabel, detail.SessionID)
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fileName))

	tw := tar.NewWriter(w)
	defer tw.Close()

	_ = filepath.WalkDir(sessionDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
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
		hdr, err := tar.FileInfoHeader(fi, "")
		if err != nil {
			return nil
		}
		hdr.Name = path.Join(detail.SessionID, filepath.ToSlash(rel))
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		_, copyErr := io.Copy(tw, f)
		_ = f.Close()
		return copyErr
	})
}

func (s *Server) handleListBromeliadLogs(w http.ResponseWriter, r *http.Request) {
	if s.mode == ModePit {
		cfg := s.currentPitConfig()
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, cfg.CoprocessorURL+"/api/logs/bromeliad", nil)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"reachable": false, "error": err.Error(), "logs": []any{}})
			return
		}
		resp, err := s.proxyClient.Do(req)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"reachable": false, "error": err.Error(), "logs": []any{}})
			return
		}
		defer resp.Body.Close()
		var payload map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"reachable": false, "error": err.Error(), "logs": []any{}})
			return
		}
		payload["reachable"] = resp.StatusCode == http.StatusOK
		writeJSON(w, http.StatusOK, payload)
		return
	}

	activeID := s.svc.Status().CurrentSessionID
	logs, err := s.svc.Store().ListAllLogs(activeID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reachable": true,
		"logs":      logs,
	})
}

func (s *Server) handleCleanupBromeliadLogs(w http.ResponseWriter, r *http.Request) {
	if s.mode == ModePit {
		s.proxyJSON(w, r, http.MethodPost, "/api/logs/bromeliad/cleanup")
		return
	}
	var body struct {
		Items []struct {
			SessionID    string `json:"session_id"`
			RelativePath string `json:"relative_path"`
		} `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	activeID := s.svc.Status().CurrentSessionID
	deleted := make([]string, 0, len(body.Items))
	type failure struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	var failed []failure
	var freed int64

	for _, item := range body.Items {
		id := item.SessionID + "/" + item.RelativePath
		var sz int64
		if full, err := s.svc.Store().ResolveSessionFile(item.SessionID, item.RelativePath); err == nil {
			if fi, err := os.Stat(full); err == nil {
				sz = fi.Size()
			}
		}
		if err := s.svc.Store().DeleteSessionLog(item.SessionID, item.RelativePath, activeID); err != nil {
			failed = append(failed, failure{ID: id, Error: err.Error()})
			continue
		}
		deleted = append(deleted, id)
		freed += sz
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":     deleted,
		"failed":      failed,
		"freed_bytes": freed,
	})
}

func (s *Server) handleServiceLogs(w http.ResponseWriter, r *http.Request) {
	if s.mode == ModePit {
		cfg := s.currentPitConfig()
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, cfg.CoprocessorURL+"/api/logs/service", nil)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"reachable": false, "entries": []any{}})
			return
		}
		resp, err := s.proxyClient.Do(req)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"reachable": false, "entries": []any{}})
			return
		}
		defer resp.Body.Close()
		var payload map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"reachable": false, "entries": []any{}})
			return
		}
		payload["reachable"] = resp.StatusCode == http.StatusOK
		writeJSON(w, http.StatusOK, payload)
		return
	}

	var entries []service.LogEntry
	if s.logBuf != nil {
		entries = s.logBuf.Snapshot()
	} else {
		entries = []service.LogEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reachable": true,
		"entries":   entries,
	})
}

func (s *Server) handleClearServiceLogs(w http.ResponseWriter, r *http.Request) {
	if s.mode == ModePit {
		s.proxyJSON(w, r, http.MethodDelete, "/api/logs/service")
		return
	}
	if s.logBuf != nil {
		s.logBuf.Clear()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListRoboRIOLogs(w http.ResponseWriter, r *http.Request) {
	target := s.currentRoboRIOTarget()
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	logs, err := s.rio.ListLogs(ctx, target)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"reachable": false,
			"host":      target.Host,
			"error":     err.Error(),
			"logs":      []riologs.RemoteLog{},
		})
		return
	}
	if logs == nil {
		logs = []riologs.RemoteLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reachable": true,
		"host":      target.Host,
		"logs":      logs,
	})
}

func (s *Server) handleRoboRIOLogFile(w http.ResponseWriter, r *http.Request) {
	remotePath := r.URL.Query().Get("path")
	if remotePath == "" {
		writeError(w, http.StatusBadRequest, "missing path query parameter")
		return
	}
	target := s.currentRoboRIOTarget()
	rc, size, err := s.rio.OpenLog(r.Context(), target, remotePath)
	if err != nil {
		if errors.Is(err, riologs.ErrPathNotAllowed) {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer rc.Close()

	if r.URL.Query().Get("preview") == "1" {
		const maxPreview = 256 * 1024
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.Copy(w, io.LimitReader(rc, maxPreview))
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(remotePath)))
	if size > 0 {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
	}
	_, _ = io.Copy(w, rc)
}

func (s *Server) handleCleanupRoboRIOLogs(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if len(body.Paths) == 0 {
		writeError(w, http.StatusBadRequest, "no log paths provided")
		return
	}

	target := s.currentRoboRIOTarget()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	res, err := s.rio.DeleteLogs(ctx, target, body.Paths)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTestConnections(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CoprocessorURL  string   `json:"coprocessor_url"`
		RoboRIOHost     string   `json:"roborio_host"`
		RoboRIOPort     int      `json:"roborio_port"`
		RoboRIOUser     string   `json:"roborio_user"`
		RoboRIOPassword string   `json:"roborio_password"`
		RoboRIOLogPaths []string `json:"roborio_log_paths"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	coprocURL := strings.TrimRight(strings.TrimSpace(body.CoprocessorURL), "/")
	target := s.currentRoboRIOTarget()
	if body.RoboRIOHost != "" {
		target.Host = body.RoboRIOHost
	}
	if body.RoboRIOPort > 0 {
		target.Port = body.RoboRIOPort
	}
	if body.RoboRIOUser != "" {
		target.User = body.RoboRIOUser
	}
	if body.RoboRIOPassword != "" {
		target.Password = body.RoboRIOPassword
	}
	if len(body.RoboRIOLogPaths) > 0 {
		target.LogPaths = body.RoboRIOLogPaths
	}

	coprocResult := map[string]any{"reachable": true, "latency_ms": 0}
	if s.mode == ModePit {
		if coprocURL == "" {
			coprocURL = s.currentPitConfig().CoprocessorURL
		}
		start := time.Now()
		_, err := s.fetchRemoteStatus(r.Context(), coprocURL)
		if err != nil {
			coprocResult = map[string]any{"reachable": false, "error": err.Error()}
		} else {
			coprocResult = map[string]any{"reachable": true, "latency_ms": time.Since(start).Milliseconds()}
		}
	}

	rioStart := time.Now()
	rioCtx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	rioErr := s.rio.Check(rioCtx, target)
	rioResult := map[string]any{"reachable": true, "host": target.Host, "latency_ms": time.Since(rioStart).Milliseconds()}
	if rioErr != nil {
		rioResult = map[string]any{"reachable": false, "host": target.Host, "error": rioErr.Error()}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"coprocessor": coprocResult,
		"roborio":     rioResult,
	})
}

func (s *Server) handleGetPitConfig(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit {
		writeError(w, http.StatusBadRequest, "pit config is only available in pit mode")
		return
	}
	writeJSON(w, http.StatusOK, s.currentPitConfig())
}

func (s *Server) handlePutPitConfig(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit {
		writeError(w, http.StatusBadRequest, "pit config is only available in pit mode")
		return
	}
	var incoming config.PitConfig
	if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	norm, err := config.NormalizePitConfig(incoming)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mgr.UpdateConfig(norm); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mu.Lock()
	prevDest := s.pitCfg.DestDir
	s.pitCfg = norm
	cfgPath := s.pitCfgPath
	s.mu.Unlock()

	if s.pitState != nil && prevDest != norm.DestDir {
		_ = s.pitState.Reload(norm.DestDir)
	}
	if s.pitData != nil {
		s.pitData.UpdateConfig(norm)
	}

	if cfgPath != "" {
		_ = config.SavePitConfig(cfgPath, norm)
	}
	writeJSON(w, http.StatusOK, norm)
}

func (s *Server) handlePitSyncState(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit {
		writeJSON(w, http.StatusOK, map[string]any{
			"pit_mode": false,
		})
		return
	}
	writeJSON(w, http.StatusOK, s.mgr.SyncState())
}

func (s *Server) handleListTransfers(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit {
		writeJSON(w, http.StatusOK, map[string]any{"jobs": []transfer.Job{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.mgr.ListJobs()})
}

func (s *Server) handleCreateTransfer(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit {
		writeError(w, http.StatusBadRequest, "transfers are only available in pit mode (run `bromeliad pit` on the Pit PC)")
		return
	}
	var body struct {
		Kind         transfer.JobKind `json:"kind"`
		SessionID    string           `json:"session_id"`
		SessionIDs   []string         `json:"session_ids"`
		RoboRIOPaths []string         `json:"roborio_paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}

	var queued []transfer.Job
	switch body.Kind {
	case transfer.JobKindSyncAll:
		queued = append(queued, s.mgr.QueueSyncAll())
	case transfer.JobKindSession:
		if body.SessionID != "" {
			queued = append(queued, s.mgr.QueueSessionSync(body.SessionID))
		}
		for _, id := range body.SessionIDs {
			if id != "" {
				queued = append(queued, s.mgr.QueueSessionSync(id))
			}
		}
		if len(queued) == 0 {
			writeError(w, http.StatusBadRequest, "session_id or session_ids required")
			return
		}
	case transfer.JobKindRoboRIO:
		queued = append(queued, s.mgr.QueueRoboRIOLogSync(body.RoboRIOPaths))
	case transfer.JobKindTranscode:
		if body.SessionID == "" {
			writeError(w, http.StatusBadRequest, "session_id required for MP4 conversion")
			return
		}
		job, err := s.mgr.QueueTranscodeMP4(body.SessionID)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		queued = append(queued, job)
	default:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown transfer kind %q", body.Kind))
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]any{"jobs": queued})
}

func (s *Server) handleCancelTransfer(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit {
		writeError(w, http.StatusBadRequest, "transfers are only available in pit mode")
		return
	}
	id := r.PathValue("id")
	if !s.mgr.CancelJob(id) {
		writeError(w, http.StatusNotFound, "active job not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": id})
}

func (s *Server) proxyJSON(w http.ResponseWriter, r *http.Request, method, suffix string) {
	cfg := s.currentPitConfig()
	var bodyReader io.Reader
	if r.Body != nil {
		data, _ := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
		bodyReader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(r.Context(), method, cfg.CoprocessorURL+suffix, bodyReader)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	resp, err := s.proxyClient.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("coprocessor unreachable: %v", err))
		return
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) proxyStream(w http.ResponseWriter, r *http.Request, suffix string) {
	cfg := s.currentPitConfig()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, cfg.CoprocessorURL+suffix, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := s.streamClient.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("coprocessor unreachable: %v", err))
		return
	}
	defer resp.Body.Close()

	for _, hdr := range []string{"Content-Type", "Content-Length", "Content-Disposition", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(hdr); v != "" {
			w.Header().Set(hdr, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func writeJSON(w http.ResponseWriter, code int, val any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(val)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
