package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/pitstate"
	"github.com/FRC-2064/Bromeliad/internal/transfer"
)

func (s *Server) registerPitDashboardRoutes(mux *http.ServeMux) {
	// Competition data (TBA + Nexus + Statbotics)
	mux.HandleFunc("GET /api/pit/event", s.handleGetPitEvent)
	mux.HandleFunc("POST /api/pit/event/refresh", s.handleRefreshPitEvent)

	// Pit operations state (batteries, checklist, issues)
	mux.HandleFunc("GET /api/pit/state", s.handleGetPitState)

	mux.HandleFunc("POST /api/pit/batteries", s.handleUpsertBattery)
	mux.HandleFunc("PUT /api/pit/batteries/{id}", s.handleUpsertBattery)
	mux.HandleFunc("POST /api/pit/batteries/{id}/swap", s.handleSwapBattery)
	mux.HandleFunc("DELETE /api/pit/batteries/{id}", s.handleDeleteBattery)

	mux.HandleFunc("POST /api/pit/checklist/toggle", s.handleToggleChecklist)
	mux.HandleFunc("POST /api/pit/checklist/reset", s.handleResetChecklist)
	mux.HandleFunc("PUT /api/pit/checklist/template", s.handleReplaceChecklistTemplate)

	mux.HandleFunc("POST /api/pit/issues", s.handleUpsertIssue)
	mux.HandleFunc("PUT /api/pit/issues/{id}", s.handleUpsertIssue)
	mux.HandleFunc("DELETE /api/pit/issues/{id}", s.handleDeleteIssue)

	// Stand-to-Pit QR / LAN Ingest & Scouting
	mux.HandleFunc("POST /api/pit/ingest", s.handleIngestBundle)
	mux.HandleFunc("GET /api/pit/setup-bundle", s.handleSetupBundle)
	mux.HandleFunc("GET /api/pit/scouting/schema", s.handleGetScoutingSchema)
	mux.HandleFunc("PUT /api/pit/scouting/schema", s.handlePutScoutingSchema)
	mux.HandleFunc("DELETE /api/pit/scouting/entries/{id}", s.handleDeleteScoutingEntry)
	mux.HandleFunc("GET /api/pit/scouting/export.csv", s.handleExportScoutingCSV)
	mux.HandleFunc("GET /api/pit/scouting/export.json", s.handleExportScoutingJSON)
}

func (s *Server) handleGetPitEvent(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitData == nil {
		writeError(w, http.StatusBadRequest, "event feed is only available in pit mode")
		return
	}
	writeJSON(w, http.StatusOK, s.pitData.Snapshot())
}

func (s *Server) handleRefreshPitEvent(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitData == nil {
		writeError(w, http.StatusBadRequest, "event feed is only available in pit mode")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.pitData.RefreshNow(ctx))
}

func (s *Server) handleGetPitState(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit state is only available in pit mode")
		return
	}
	writeJSON(w, http.StatusOK, s.pitState.Snapshot())
}

func (s *Server) handleUpsertBattery(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	var b pitstate.Battery
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if pathID := r.PathValue("id"); pathID != "" {
		b.ID = pathID
	}
	snap, err := s.pitState.UpsertBattery(b)
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleSwapBattery(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	id := r.PathValue("id")
	var body struct {
		MatchLabel string `json:"match_label"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.MatchLabel == "" && s.pitData != nil {
		if nm := s.pitData.Snapshot().NextMatch; nm != nil {
			body.MatchLabel = nm.Label
		}
	}
	snap, err := s.pitState.SwapBatteryOntoRobot(id, body.MatchLabel)
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleDeleteBattery(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	snap, err := s.pitState.DeleteBattery(r.PathValue("id"))
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleToggleChecklist(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	var body struct {
		ID      string `json:"id"`
		Checked bool   `json:"checked"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	snap, err := s.pitState.ToggleChecklistItem(body.ID, body.Checked)
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleResetChecklist(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	var body struct {
		MatchLabel string `json:"match_label"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	snap, err := s.pitState.ResetChecklist(body.MatchLabel)
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleReplaceChecklistTemplate(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	var body struct {
		Items []pitstate.ChecklistItem `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	snap, err := s.pitState.ReplaceChecklistTemplate(body.Items)
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleUpsertIssue(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	var issue pitstate.PitIssue
	if err := json.NewDecoder(r.Body).Decode(&issue); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if pathID := r.PathValue("id"); pathID != "" {
		issue.ID = pathID
	}
	snap, err := s.pitState.UpsertIssue(issue)
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleDeleteIssue(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	snap, err := s.pitState.DeleteIssue(r.PathValue("id"))
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleIngestBundle(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	var wrapper struct {
		Source string                 `json:"source"`
		Bundle *pitstate.IngestBundle `json:"bundle"`
		// Also accept a flat IngestBundle directly
		pitstate.IngestBundle
	}
	if err := json.NewDecoder(r.Body).Decode(&wrapper); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	bundle := wrapper.IngestBundle
	if wrapper.Bundle != nil {
		bundle = *wrapper.Bundle
	}
	source := wrapper.Source
	if source == "" {
		source = "qr"
	}
	res, err := s.pitState.IngestBundle(bundle, source)
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSetupBundle(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	cfg := s.currentPitConfig()
	st := s.pitState.Snapshot()

	type compactMatch struct {
		M int      `json:"m"`
		C string   `json:"c"`
		L string   `json:"l"`
		R []string `json:"r"`
		B []string `json:"b"`
	}
	var schedule []compactMatch
	eventName := ""
	if s.pitData != nil {
		ev := s.pitData.Snapshot()
		eventName = ev.EventName
		for _, m := range ev.Matches {
			schedule = append(schedule, compactMatch{
				M: m.MatchNumber,
				C: m.CompLevel,
				L: m.ShortLabel,
				R: m.RedTeams,
				B: m.BlueTeams,
			})
		}
	}
	if schedule == nil {
		schedule = []compactMatch{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"v":           1,
		"kind":        "setup",
		"event_key":   cfg.EventKey,
		"event_name":  eventName,
		"team_number": cfg.TeamNumber,
		"schema":      st.ScoutingSchema,
		"schedule":    schedule,
	})
}

func (s *Server) handleGetScoutingSchema(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	writeJSON(w, http.StatusOK, s.pitState.Snapshot().ScoutingSchema)
}

func (s *Server) handlePutScoutingSchema(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	var schema pitstate.ScoutingSchema
	if err := json.NewDecoder(r.Body).Decode(&schema); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	snap, err := s.pitState.UpdateScoutingSchema(schema)
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleDeleteScoutingEntry(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	snap, err := s.pitState.DeleteScoutingEntry(r.PathValue("id"))
	if err != nil {
		writePitStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleExportScoutingCSV(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	data, err := s.pitState.ExportScoutingCSV()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg := s.currentPitConfig()
	name := "bromeliad_scouting.csv"
	if cfg.EventKey != "" {
		name = fmt.Sprintf("bromeliad_scouting_%s.csv", cfg.EventKey)
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	_, _ = w.Write(data)
}

func (s *Server) handleExportScoutingJSON(w http.ResponseWriter, r *http.Request) {
	if s.mode != ModePit || s.pitState == nil {
		writeError(w, http.StatusBadRequest, "pit mode required")
		return
	}
	cfg := s.currentPitConfig()
	name := "bromeliad_scouting.json"
	if cfg.EventKey != "" {
		name = fmt.Sprintf("bromeliad_scouting_%s.json", cfg.EventKey)
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	snap := s.pitState.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"event_key": cfg.EventKey,
		"schema":    snap.ScoutingSchema,
		"entries":   snap.ScoutingEntries,
	})
}

func writePitStateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pitstate.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, pitstate.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// StartAutoSyncWatcher monitors coprocessor connectivity in Pit mode and queues a sync
// when AutoSyncOnConnect is enabled and the robot transitions into an idle connected state.
func (s *Server) StartAutoSyncWatcher(ctx context.Context) {
	if s.mode != ModePit || s.mgr == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()

		wasReady := false
		var lastSessionID string

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cfg := s.currentPitConfig()
				if !cfg.AutoSyncOnConnect {
					wasReady = false
					continue
				}
				st, err := s.fetchRemoteStatus(ctx, cfg.CoprocessorURL)
				if err != nil {
					wasReady = false
					continue
				}
				// Auto-sync when robot connects idle, or immediately after a recording finishes.
				isIdle := !st.Recording && st.CurrentSessionID == ""
				sessionJustEnded := lastSessionID != "" && st.CurrentSessionID == ""
				lastSessionID = st.CurrentSessionID

				if isIdle && (!wasReady || sessionJustEnded) {
					wasReady = true
					if !s.hasActiveSyncAll() {
						slog.Info("auto-sync triggered on robot pit connection", "coprocessor", cfg.CoprocessorURL)
						s.mgr.QueueSyncAll()
					}
				} else if !isIdle {
					wasReady = false
				}
			}
		}
	}()
}

func (s *Server) hasActiveSyncAll() bool {
	if s.mgr == nil {
		return false
	}
	for _, j := range s.mgr.ListJobs() {
		if j.Kind == transfer.JobKindSyncAll && (j.State == transfer.JobRunning || j.State == transfer.JobQueued) {
			return true
		}
	}
	return false
}

// DetectLANURLs returns reachable non-loopback IPv4 URLs for sharing the Pit Dashboard / Pit TV on the pit LAN.
func DetectLANURLs(listenAddr string) []string {
	_, port, err := net.SplitHostPort(listenAddr)
	if err != nil || port == "" {
		port = "5806"
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var urls []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
				continue
			}
			urls = append(urls, fmt.Sprintf("http://%s:%s", v4.String(), port))
		}
	}
	return urls
}
