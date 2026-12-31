// Package api serves the recorder's HTTP API for Kapok and other LAN clients.
package api

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/service"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

type server struct {
	version string
	svc     *service.Service
	logBuf  *service.LogRingBuffer
}

// NewHandler serves recording state, media and diagnostics from this coprocessor.
func NewHandler(svc *service.Service, logBuf *service.LogRingBuffer, version string) http.Handler {
	s := &server{svc: svc, logBuf: logBuf, version: version}
	mux := http.NewServeMux()

	// Info, status & live SSE
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("POST /api/mode", s.handleSetMode)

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

	return mux
}

func (s *server) handleInfo(w http.ResponseWriter, r *http.Request) {
	hostname, _ := os.Hostname()
	_, ffmpegErr := exec.LookPath("ffmpeg")

	cfg := s.svc.Config()
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":             "coprocessor",
		"version":          s.version,
		"hostname":         hostname,
		"ffmpeg_available": ffmpegErr == nil,
		"instance_name":    cfg.Instance.Name,
		"profile":          cfg.Instance.Profile,
		"team_number":      cfg.NT.TeamNumber,
		"systemcore_host":  cfg.NT.ServerAddress,
		"roborio_host":     cfg.NT.ServerAddress, // legacy clients
		"recording_root":   cfg.Storage.RecordingRoot,
	})
}

func (s *server) handleStatus(w http.ResponseWriter, r *http.Request) {
	st := s.svc.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":                  "coprocessor",
		"coprocessor_reachable": true,
		"service":               st,
		"systemcore_host":       s.svc.Config().NT.ServerAddress,
		"roborio_host":          s.svc.Config().NT.ServerAddress, // legacy clients
	})
}

func (s *server) handleEvents(w http.ResponseWriter, r *http.Request) {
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

func (s *server) handleSetMode(w http.ResponseWriter, r *http.Request) {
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

func (s *server) handleListSessions(w http.ResponseWriter, r *http.Request) {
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

func (s *server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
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

func (s *server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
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

func (s *server) handleCleanupSessions(w http.ResponseWriter, r *http.Request) {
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

func (s *server) handleSessionFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rel := r.PathValue("path")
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
	// Only sync clients need a content validator. Ordinary playback and
	// previews keep their existing first-byte latency.
	w.Header().Add("Vary", "X-Kapok-Transfer")
	if r.Header.Get("X-Kapok-Transfer") == "1" {
		marker := filepath.Join(s.svc.Store().Root(), "sessions", id, ".inprogress")
		if _, err := os.Stat(marker); !os.IsNotExist(err) || s.svc.Status().CurrentSessionID == id {
			writeError(w, http.StatusConflict, "session is not finalized")
			return
		}
		h := sha256.New()
		buf := make([]byte, 256<<10)
		for {
			if r.Context().Err() != nil {
				return
			}
			n, err := f.Read(buf)
			h.Write(buf[:n])
			if err == io.EOF {
				break
			}
			if err != nil {
				writeError(w, 500, "reading session file")
				return
			}
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			writeError(w, 500, "seeking session file")
			return
		}
		w.Header().Set("ETag", fmt.Sprintf(`"sha256-%x"`, h.Sum(nil)))
	}
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
}

func (s *server) handleSessionArchive(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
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

func (s *server) handleListBromeliadLogs(w http.ResponseWriter, r *http.Request) {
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

func (s *server) handleCleanupBromeliadLogs(w http.ResponseWriter, r *http.Request) {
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

func (s *server) handleServiceLogs(w http.ResponseWriter, r *http.Request) {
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

func (s *server) handleClearServiceLogs(w http.ResponseWriter, r *http.Request) {
	if s.logBuf != nil {
		s.logBuf.Clear()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, code int, val any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(val)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
