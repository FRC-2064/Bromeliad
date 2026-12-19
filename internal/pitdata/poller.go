package pitdata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

const cacheFileName = ".bromeliad-pit-cache.json"

// SourceHealth reports fetch health for one external FRC API source.
type SourceHealth struct {
	Configured  bool       `json:"configured"`
	OK          bool       `json:"ok"`
	LastFetched *time.Time `json:"last_fetched,omitempty"`
	Error       string     `json:"error,omitempty"`
}

// PitMatch is a unified match record combining TBA schedule/scores, Nexus queueing, and Statbotics EPA.
type PitMatch struct {
	Key           string     `json:"key"`
	Label         string     `json:"label"`       // e.g. "Qualification 14", "Playoff 3"
	ShortLabel    string     `json:"short_label"` // e.g. "Q14", "SF3", "F1"
	CompLevel     string     `json:"comp_level"`  // "pm", "qm", "sf", "f"
	MatchNumber   int        `json:"match_number"`
	SetNumber     int        `json:"set_number"`
	RedTeams      []string   `json:"red_teams"`
	BlueTeams     []string   `json:"blue_teams"`
	OurAlliance   string     `json:"our_alliance"` // "red" | "blue" | ""
	RedScore      int        `json:"red_score"`    // -1 when unplayed
	BlueScore     int        `json:"blue_score"`   // -1 when unplayed
	Played        bool       `json:"played"`
	Outcome       string     `json:"outcome,omitempty"` // "win" | "loss" | "tie" | ""
	ScheduledTime *time.Time `json:"scheduled_time,omitempty"`
	PredictedTime *time.Time `json:"predicted_time,omitempty"`
	ActualTime    *time.Time `json:"actual_time,omitempty"`
	QueueStatus   string     `json:"queue_status,omitempty"` // "Queuing soon", "Now queuing", "On deck", "On field"
	EstQueueTime  *time.Time `json:"est_queue_time,omitempty"`
	RedWinProb    *float64   `json:"red_win_prob,omitempty"` // 0..1 from Statbotics
	PredRedScore  *float64   `json:"pred_red_score,omitempty"`
	PredBlueScore *float64   `json:"pred_blue_score,omitempty"`
}

// PitAnnouncement is an event-wide notice posted by pit administration in FRC Nexus.
type PitAnnouncement struct {
	ID         string    `json:"id"`
	Text       string    `json:"text"`
	PostedTime time.Time `json:"posted_time"`
}

// PartsRequest is an active pit parts request from FRC Nexus.
type PartsRequest struct {
	ID              string    `json:"id"`
	Parts           string    `json:"parts"`
	RequestedByTeam string    `json:"requested_by_team"`
	PostedTime      time.Time `json:"posted_time"`
}

// EventSnapshot is the complete offline-cached competition feed pushed to Pit PC & Pit TV UIs.
type EventSnapshot struct {
	SchemaVersion int                     `json:"schema_version"`
	EventKey      string                  `json:"event_key"`
	EventName     string                  `json:"event_name"`
	TeamNumber    int                     `json:"team_number"`
	Rank          int                     `json:"rank"`
	TotalTeams    int                     `json:"total_teams"`
	Wins          int                     `json:"wins"`
	Losses        int                     `json:"losses"`
	Ties          int                     `json:"ties"`
	RankingScore  float64                 `json:"ranking_score"`
	TeamEPA       float64                 `json:"team_epa"`
	NowQueuing    string                  `json:"now_queuing,omitempty"`
	NextMatch     *PitMatch               `json:"next_match,omitempty"`
	Matches       []PitMatch              `json:"matches"`
	Announcements []PitAnnouncement       `json:"announcements"`
	PartsRequests []PartsRequest          `json:"parts_requests"`
	Sources       map[string]SourceHealth `json:"sources"`
	UpdatedAt     *time.Time              `json:"updated_at,omitempty"`
	FromCache     bool                    `json:"from_cache"`
}

// Endpoints allows overriding upstream API base URLs in tests.
type Endpoints struct {
	TBABase        string
	NexusBase      string
	StatboticsBase string
}

// Poller periodically fetches TBA v3, FRC Nexus v1, and Statbotics v3 data with local disk caching.
type Poller struct {
	mu        sync.RWMutex
	cfg       config.PitConfig
	endpoints Endpoints
	client    *http.Client
	snapshot  EventSnapshot
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	triggerCh chan struct{}
	subMu     sync.Mutex
	subs      map[uint64]chan EventSnapshot
	nextSubID uint64
}

// NewPoller initializes a competition data poller and loads any cached snapshot from DestDir.
func NewPoller(cfg config.PitConfig, ep *Endpoints) *Poller {
	endpoints := Endpoints{
		TBABase:        "https://www.thebluealliance.com/api/v3",
		NexusBase:      "https://frc.nexus/api/v1",
		StatboticsBase: "https://api.statbotics.io/v3",
	}
	if ep != nil {
		if ep.TBABase != "" {
			endpoints.TBABase = strings.TrimRight(ep.TBABase, "/")
		}
		if ep.NexusBase != "" {
			endpoints.NexusBase = strings.TrimRight(ep.NexusBase, "/")
		}
		if ep.StatboticsBase != "" {
			endpoints.StatboticsBase = strings.TrimRight(ep.StatboticsBase, "/")
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	p := &Poller{
		cfg:       cfg,
		endpoints: endpoints,
		client:    &http.Client{Timeout: 8 * time.Second},
		snapshot:  emptySnapshot(cfg),
		ctx:       ctx,
		cancel:    cancel,
		triggerCh: make(chan struct{}, 1),
		subs:      make(map[uint64]chan EventSnapshot),
	}
	p.loadCache(cfg.DestDir)
	return p
}

// Start launches the background polling loop.
func (p *Poller) Start() {
	p.wg.Add(1)
	go p.loop()
	p.TriggerRefresh()
}

// Close stops background polling cleanly.
func (p *Poller) Close() {
	p.cancel()
	p.wg.Wait()
}

// UpdateConfig applies new PitConfig settings and triggers an immediate refresh.
func (p *Poller) UpdateConfig(cfg config.PitConfig) {
	p.mu.Lock()
	eventChanged := cfg.EventKey != p.cfg.EventKey || cfg.TeamNumber != p.cfg.TeamNumber
	destChanged := cfg.DestDir != p.cfg.DestDir
	p.cfg = cfg
	if eventChanged {
		p.snapshot = emptySnapshot(cfg)
	}
	p.mu.Unlock()

	if destChanged || eventChanged {
		p.loadCache(cfg.DestDir)
	}
	p.TriggerRefresh()
}

// TriggerRefresh requests an immediate asynchronous refresh.
func (p *Poller) TriggerRefresh() {
	select {
	case p.triggerCh <- struct{}{}:
	default:
	}
}

// RefreshNow executes one synchronous fetch cycle and returns the updated snapshot.
func (p *Poller) RefreshNow(ctx context.Context) EventSnapshot {
	p.pollOnce(ctx)
	return p.Snapshot()
}

// Snapshot returns the latest EventSnapshot.
func (p *Poller) Snapshot() EventSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneSnapshot(p.snapshot)
}

// Subscribe streams live EventSnapshot updates over SSE.
func (p *Poller) Subscribe() (<-chan EventSnapshot, func()) {
	p.subMu.Lock()
	p.nextSubID++
	id := p.nextSubID
	ch := make(chan EventSnapshot, 8)
	p.subs[id] = ch
	p.subMu.Unlock()

	return ch, func() {
		p.subMu.Lock()
		if c, ok := p.subs[id]; ok {
			delete(p.subs, id)
			close(c)
		}
		p.subMu.Unlock()
	}
}

func (p *Poller) broadcast(snap EventSnapshot) {
	p.subMu.Lock()
	subs := make([]chan EventSnapshot, 0, len(p.subs))
	for _, ch := range p.subs {
		subs = append(subs, ch)
	}
	p.subMu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- snap:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- snap:
			default:
			}
		}
	}
}

func (p *Poller) loop() {
	defer p.wg.Done()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-p.ctx.Done():
			return
		case <-p.triggerCh:
			p.pollOnce(p.ctx)
		case <-ticker.C:
			p.pollOnce(p.ctx)
		}
	}
}

func (p *Poller) pollOnce(ctx context.Context) {
	p.mu.RLock()
	cfg := p.cfg
	prev := cloneSnapshot(p.snapshot)
	p.mu.RUnlock()

	if cfg.EventKey == "" || cfg.TeamNumber <= 0 {
		next := emptySnapshot(cfg)
		p.setSnapshot(next, false)
		return
	}

	next := cloneSnapshot(prev)
	next.SchemaVersion = 1
	next.EventKey = cfg.EventKey
	next.TeamNumber = cfg.TeamNumber
	if next.Sources == nil {
		next.Sources = make(map[string]SourceHealth)
	}

	teamKey := fmt.Sprintf("frc%d", cfg.TeamNumber)
	teamNumStr := strconv.Itoa(cfg.TeamNumber)
	matchesByKey := make(map[string]*PitMatch)
	anyFresh := false

	// 1. Fetch The Blue Alliance v3 (schedule, scores, rankings)
	if cfg.TBAApiKey != "" {
		tbaHealth := SourceHealth{Configured: true}
		if err := p.fetchTBA(ctx, cfg, teamKey, &next, matchesByKey); err != nil {
			tbaHealth.Error = err.Error()
		} else {
			now := time.Now().UTC()
			tbaHealth.OK = true
			tbaHealth.LastFetched = &now
			anyFresh = true
		}
		next.Sources["tba"] = tbaHealth
	} else {
		next.Sources["tba"] = SourceHealth{Configured: false}
	}

	// 2. Fetch FRC Nexus v1 (live queueing, estimated times, announcements, parts requests)
	if cfg.NexusApiKey != "" {
		nexusHealth := SourceHealth{Configured: true}
		if err := p.fetchNexus(ctx, cfg, teamNumStr, &next, matchesByKey); err != nil {
			nexusHealth.Error = err.Error()
		} else {
			now := time.Now().UTC()
			nexusHealth.OK = true
			nexusHealth.LastFetched = &now
			anyFresh = true
		}
		next.Sources["nexus"] = nexusHealth
	} else {
		next.Sources["nexus"] = SourceHealth{Configured: false}
	}

	// 3. Fetch Statbotics v3 (no API key required — EPA & win probabilities)
	if cfg.EnableStatbotics {
		sbHealth := SourceHealth{Configured: true}
		if err := p.fetchStatbotics(ctx, cfg, &next, matchesByKey); err != nil {
			sbHealth.Error = err.Error()
		} else {
			now := time.Now().UTC()
			sbHealth.OK = true
			sbHealth.LastFetched = &now
			anyFresh = true
		}
		next.Sources["statbotics"] = sbHealth
	} else {
		next.Sources["statbotics"] = SourceHealth{Configured: false}
	}

	if len(matchesByKey) > 0 {
		list := make([]PitMatch, 0, len(matchesByKey))
		for _, m := range matchesByKey {
			list = append(list, *m)
		}
		sortMatches(list)
		next.Matches = list
		next.NextMatch = pickNextMatch(list)
	} else if !anyFresh {
		// Offline: preserve cached matches & mark FromCache
		next.FromCache = next.UpdatedAt != nil
	}

	if anyFresh {
		now := time.Now().UTC()
		next.UpdatedAt = &now
		next.FromCache = false
	}

	p.setSnapshot(next, anyFresh)
}

func (p *Poller) setSnapshot(snap EventSnapshot, persist bool) {
	p.mu.Lock()
	p.snapshot = snap
	destDir := p.cfg.DestDir
	p.mu.Unlock()

	if persist && destDir != "" {
		_ = os.MkdirAll(destDir, 0755)
		_ = storage.WriteAtomicJSON(filepath.Join(destDir, cacheFileName), snap)
	}
	p.broadcast(cloneSnapshot(snap))
}

func (p *Poller) loadCache(destDir string) {
	if destDir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(destDir, cacheFileName))
	if err != nil {
		return
	}
	var cached EventSnapshot
	if json.Unmarshal(raw, &cached) != nil {
		return
	}
	p.mu.Lock()
	if cached.EventKey == p.cfg.EventKey && cached.TeamNumber == p.cfg.TeamNumber {
		cached.FromCache = true
		p.snapshot = cached
	}
	p.mu.Unlock()
}

// --- TBA v3 ---

func (p *Poller) fetchTBA(
	ctx context.Context,
	cfg config.PitConfig,
	teamKey string,
	out *EventSnapshot,
	matchesByKey map[string]*PitMatch,
) error {
	headers := map[string]string{"X-TBA-Auth-Key": cfg.TBAApiKey}

	// Event simple info
	var ev struct {
		Name string `json:"name"`
	}
	if err := p.getJSON(ctx, fmt.Sprintf("%s/event/%s/simple", p.endpoints.TBABase, cfg.EventKey), headers, &ev); err != nil {
		return err
	}
	if ev.Name != "" {
		out.EventName = ev.Name
	}

	// Team ranking status (best-effort; may be null before quals start)
	var status struct {
		Qual *struct {
			NumTeams int `json:"num_teams"`
			Ranking  *struct {
				Rank   int `json:"rank"`
				Record *struct {
					Wins   int `json:"wins"`
					Losses int `json:"losses"`
					Ties   int `json:"ties"`
				} `json:"record"`
				SortOrders []float64 `json:"sort_orders"`
			} `json:"ranking"`
		} `json:"qual"`
	}
	if err := p.getJSON(ctx, fmt.Sprintf("%s/team/%s/event/%s/status", p.endpoints.TBABase, teamKey, cfg.EventKey), headers, &status); err == nil {
		if status.Qual != nil {
			out.TotalTeams = status.Qual.NumTeams
			if status.Qual.Ranking != nil {
				out.Rank = status.Qual.Ranking.Rank
				if status.Qual.Ranking.Record != nil {
					out.Wins = status.Qual.Ranking.Record.Wins
					out.Losses = status.Qual.Ranking.Record.Losses
					out.Ties = status.Qual.Ranking.Record.Ties
				}
				if len(status.Qual.Ranking.SortOrders) > 0 {
					out.RankingScore = status.Qual.Ranking.SortOrders[0]
				}
			}
		}
	}

	// Team matches
	var tbaMatches []struct {
		Key             string `json:"key"`
		CompLevel       string `json:"comp_level"`
		SetNumber       int    `json:"set_number"`
		MatchNumber     int    `json:"match_number"`
		Time            int64  `json:"time"`
		PredictedTime   int64  `json:"predicted_time"`
		ActualTime      int64  `json:"actual_time"`
		WinningAlliance string `json:"winning_alliance"`
		Alliances       struct {
			Red struct {
				Score    int      `json:"score"`
				TeamKeys []string `json:"team_keys"`
			} `json:"red"`
			Blue struct {
				Score    int      `json:"score"`
				TeamKeys []string `json:"team_keys"`
			} `json:"blue"`
		} `json:"alliances"`
	}
	if err := p.getJSON(ctx, fmt.Sprintf("%s/team/%s/event/%s/matches/simple", p.endpoints.TBABase, teamKey, cfg.EventKey), headers, &tbaMatches); err != nil {
		return err
	}

	for _, tm := range tbaMatches {
		red := stripFRCPrefix(tm.Alliances.Red.TeamKeys)
		blue := stripFRCPrefix(tm.Alliances.Blue.TeamKeys)
		our := findAlliance(strconv.Itoa(cfg.TeamNumber), red, blue)
		played := tm.Alliances.Red.Score >= 0 && tm.Alliances.Blue.Score >= 0 && tm.ActualTime > 0
		outcome := ""
		if played && our != "" {
			if tm.WinningAlliance == "" {
				outcome = "tie"
			} else if tm.WinningAlliance == our {
				outcome = "win"
			} else {
				outcome = "loss"
			}
		}

		label, short := formatMatchLabels(tm.CompLevel, tm.SetNumber, tm.MatchNumber)
		m := &PitMatch{
			Key:           tm.Key,
			Label:         label,
			ShortLabel:    short,
			CompLevel:     tm.CompLevel,
			MatchNumber:   tm.MatchNumber,
			SetNumber:     tm.SetNumber,
			RedTeams:      red,
			BlueTeams:     blue,
			OurAlliance:   our,
			RedScore:      tm.Alliances.Red.Score,
			BlueScore:     tm.Alliances.Blue.Score,
			Played:        played,
			Outcome:       outcome,
			ScheduledTime: unixSecPtr(tm.Time),
			PredictedTime: unixSecPtr(tm.PredictedTime),
			ActualTime:    unixSecPtr(tm.ActualTime),
		}
		matchesByKey[canonicalMatchKey(tm.CompLevel, tm.SetNumber, tm.MatchNumber)] = m
	}
	return nil
}

// --- FRC Nexus v1 ---

func (p *Poller) fetchNexus(
	ctx context.Context,
	cfg config.PitConfig,
	teamNum string,
	out *EventSnapshot,
	matchesByKey map[string]*PitMatch,
) error {
	headers := map[string]string{"Nexus-Api-Key": cfg.NexusApiKey}

	var payload struct {
		EventKey   string `json:"eventKey"`
		NowQueuing string `json:"nowQueuing"`
		Matches    []struct {
			Label     string   `json:"label"`
			Status    string   `json:"status"`
			RedTeams  []string `json:"redTeams"`
			BlueTeams []string `json:"blueTeams"`
			Times     struct {
				ScheduledStartTime int64 `json:"scheduledStartTime"`
				EstimatedQueueTime int64 `json:"estimatedQueueTime"`
				EstimatedStartTime int64 `json:"estimatedStartTime"`
			} `json:"times"`
		} `json:"matches"`
		Announcements []struct {
			ID           string `json:"id"`
			Announcement string `json:"announcement"`
			PostedTime   int64  `json:"postedTime"`
		} `json:"announcements"`
		PartsRequests []struct {
			ID              string `json:"id"`
			Parts           string `json:"parts"`
			RequestedByTeam string `json:"requestedByTeam"`
			PostedTime      int64  `json:"postedTime"`
		} `json:"partsRequests"`
	}

	if err := p.getJSON(ctx, fmt.Sprintf("%s/event/%s", p.endpoints.NexusBase, cfg.EventKey), headers, &payload); err != nil {
		return err
	}

	out.NowQueuing = payload.NowQueuing

	anns := make([]PitAnnouncement, 0, len(payload.Announcements))
	for _, a := range payload.Announcements {
		if strings.TrimSpace(a.Announcement) == "" {
			continue
		}
		anns = append(anns, PitAnnouncement{
			ID:         a.ID,
			Text:       a.Announcement,
			PostedTime: time.UnixMilli(a.PostedTime).UTC(),
		})
	}
	out.Announcements = anns

	parts := make([]PartsRequest, 0, len(payload.PartsRequests))
	for _, pr := range payload.PartsRequests {
		parts = append(parts, PartsRequest{
			ID:              pr.ID,
			Parts:           pr.Parts,
			RequestedByTeam: pr.RequestedByTeam,
			PostedTime:      time.UnixMilli(pr.PostedTime).UTC(),
		})
	}
	out.PartsRequests = parts

	for _, nm := range payload.Matches {
		our := findAlliance(teamNum, nm.RedTeams, nm.BlueTeams)
		if our == "" {
			continue
		}
		compLevel, setNum, matchNum := parseNexusLabel(nm.Label)
		ck := canonicalMatchKey(compLevel, setNum, matchNum)
		existing, ok := matchesByKey[ck]
		if !ok {
			label, short := formatMatchLabels(compLevel, setNum, matchNum)
			if nm.Label != "" {
				label = nm.Label
			}
			existing = &PitMatch{
				Key:         fmt.Sprintf("%s_%s", cfg.EventKey, ck),
				Label:       label,
				ShortLabel:  short,
				CompLevel:   compLevel,
				SetNumber:   setNum,
				MatchNumber: matchNum,
				RedTeams:    nm.RedTeams,
				BlueTeams:   nm.BlueTeams,
				OurAlliance: our,
				RedScore:    -1,
				BlueScore:   -1,
			}
			matchesByKey[ck] = existing
		}
		existing.QueueStatus = nm.Status
		if t := unixMilliPtr(nm.Times.EstimatedQueueTime); t != nil {
			existing.EstQueueTime = t
		}
		if t := unixMilliPtr(nm.Times.EstimatedStartTime); t != nil {
			existing.PredictedTime = t
		}
		if existing.ScheduledTime == nil {
			existing.ScheduledTime = unixMilliPtr(nm.Times.ScheduledStartTime)
		}
	}
	return nil
}

// --- Statbotics v3 ---

func (p *Poller) fetchStatbotics(
	ctx context.Context,
	cfg config.PitConfig,
	out *EventSnapshot,
	matchesByKey map[string]*PitMatch,
) error {
	// Team EPA at this event
	var te struct {
		EventName string `json:"event_name"`
		EPA       struct {
			TotalPoints struct {
				Mean float64 `json:"mean"`
			} `json:"total_points"`
			Breakdown struct {
				TotalPoints float64 `json:"total_points"`
			} `json:"breakdown"`
		} `json:"epa"`
		Record *struct {
			Qual *struct {
				Rank   int `json:"rank"`
				Wins   int `json:"wins"`
				Losses int `json:"losses"`
				Ties   int `json:"ties"`
			} `json:"qual"`
		} `json:"record"`
	}
	if err := p.getJSON(ctx, fmt.Sprintf("%s/team_event/%d/%s", p.endpoints.StatboticsBase, cfg.TeamNumber, cfg.EventKey), nil, &te); err != nil {
		return err
	}
	if te.EventName != "" && out.EventName == "" {
		out.EventName = te.EventName
	}
	if te.EPA.TotalPoints.Mean > 0 {
		out.TeamEPA = te.EPA.TotalPoints.Mean
	} else if te.EPA.Breakdown.TotalPoints > 0 {
		out.TeamEPA = te.EPA.Breakdown.TotalPoints
	}
	if te.Record != nil && te.Record.Qual != nil && out.Rank == 0 {
		out.Rank = te.Record.Qual.Rank
		out.Wins = te.Record.Qual.Wins
		out.Losses = te.Record.Qual.Losses
		out.Ties = te.Record.Qual.Ties
	}

	// Per-match predictions
	var sbMatches []struct {
		Key         string `json:"key"`
		CompLevel   string `json:"comp_level"`
		SetNumber   int    `json:"set_number"`
		MatchNumber int    `json:"match_number"`
		Status      string `json:"status"`
		Alliances   struct {
			Red struct {
				TeamKeys []int `json:"team_keys"`
			} `json:"red"`
			Blue struct {
				TeamKeys []int `json:"team_keys"`
			} `json:"blue"`
		} `json:"alliances"`
		Pred struct {
			RedWinProb float64 `json:"red_win_prob"`
			RedScore   float64 `json:"red_score"`
			BlueScore  float64 `json:"blue_score"`
		} `json:"pred"`
		Result struct {
			RedScore  int    `json:"red_score"`
			BlueScore int    `json:"blue_score"`
			Winner    string `json:"winner"`
		} `json:"result"`
	}
	url := fmt.Sprintf("%s/matches?team=%d&event=%s", p.endpoints.StatboticsBase, cfg.TeamNumber, cfg.EventKey)
	if err := p.getJSON(ctx, url, nil, &sbMatches); err != nil {
		return err
	}

	for _, sm := range sbMatches {
		ck := canonicalMatchKey(sm.CompLevel, sm.SetNumber, sm.MatchNumber)
		existing, ok := matchesByKey[ck]
		if !ok {
			red := intsToStrings(sm.Alliances.Red.TeamKeys)
			blue := intsToStrings(sm.Alliances.Blue.TeamKeys)
			our := findAlliance(strconv.Itoa(cfg.TeamNumber), red, blue)
			label, short := formatMatchLabels(sm.CompLevel, sm.SetNumber, sm.MatchNumber)
			played := sm.Status == "Completed"
			redScore, blueScore := -1, -1
			outcome := ""
			if played {
				redScore = sm.Result.RedScore
				blueScore = sm.Result.BlueScore
				if sm.Result.Winner == "" || sm.Result.Winner == "tie" {
					outcome = "tie"
				} else if sm.Result.Winner == our {
					outcome = "win"
				} else {
					outcome = "loss"
				}
			}
			existing = &PitMatch{
				Key:         sm.Key,
				Label:       label,
				ShortLabel:  short,
				CompLevel:   sm.CompLevel,
				SetNumber:   sm.SetNumber,
				MatchNumber: sm.MatchNumber,
				RedTeams:    red,
				BlueTeams:   blue,
				OurAlliance: our,
				RedScore:    redScore,
				BlueScore:   blueScore,
				Played:      played,
				Outcome:     outcome,
			}
			matchesByKey[ck] = existing
		}
		wp := sm.Pred.RedWinProb
		rs := sm.Pred.RedScore
		bs := sm.Pred.BlueScore
		existing.RedWinProb = &wp
		existing.PredRedScore = &rs
		existing.PredBlueScore = &bs
	}
	return nil
}

func (p *Poller) getJSON(ctx context.Context, rawURL string, headers map[string]string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Bromeliad-Pit/2.0 (FRC-2064)")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, rawURL)
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

func emptySnapshot(cfg config.PitConfig) EventSnapshot {
	return EventSnapshot{
		SchemaVersion: 1,
		EventKey:      cfg.EventKey,
		TeamNumber:    cfg.TeamNumber,
		Matches:       []PitMatch{},
		Announcements: []PitAnnouncement{},
		PartsRequests: []PartsRequest{},
		Sources: map[string]SourceHealth{
			"tba":        {Configured: cfg.TBAApiKey != ""},
			"nexus":      {Configured: cfg.NexusApiKey != ""},
			"statbotics": {Configured: cfg.EnableStatbotics},
		},
	}
}

func cloneSnapshot(s EventSnapshot) EventSnapshot {
	out := s
	out.Matches = append([]PitMatch(nil), s.Matches...)
	out.Announcements = append([]PitAnnouncement(nil), s.Announcements...)
	out.PartsRequests = append([]PartsRequest(nil), s.PartsRequests...)
	if s.NextMatch != nil {
		cp := *s.NextMatch
		out.NextMatch = &cp
	}
	if s.Sources != nil {
		out.Sources = make(map[string]SourceHealth, len(s.Sources))
		for k, v := range s.Sources {
			out.Sources[k] = v
		}
	}
	return out
}

func stripFRCPrefix(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = strings.TrimPrefix(k, "frc")
	}
	return out
}

func intsToStrings(vals []int) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = strconv.Itoa(v)
	}
	return out
}

func findAlliance(teamNum string, red, blue []string) string {
	for _, t := range red {
		if strings.TrimPrefix(t, "frc") == teamNum {
			return "red"
		}
	}
	for _, t := range blue {
		if strings.TrimPrefix(t, "frc") == teamNum {
			return "blue"
		}
	}
	return ""
}

func canonicalMatchKey(compLevel string, setNum, matchNum int) string {
	switch compLevel {
	case "pm":
		return fmt.Sprintf("pm%d", matchNum)
	case "qm":
		return fmt.Sprintf("qm%d", matchNum)
	case "sf":
		if setNum > 0 {
			return fmt.Sprintf("sf%dm%d", setNum, matchNum)
		}
		return fmt.Sprintf("sf%d", matchNum)
	case "f":
		return fmt.Sprintf("f1m%d", matchNum)
	default:
		return fmt.Sprintf("%s_%d_%d", compLevel, setNum, matchNum)
	}
}

func formatMatchLabels(compLevel string, setNum, matchNum int) (string, string) {
	switch compLevel {
	case "pm":
		return fmt.Sprintf("Practice %d", matchNum), fmt.Sprintf("P%d", matchNum)
	case "qm":
		return fmt.Sprintf("Qualification %d", matchNum), fmt.Sprintf("Q%d", matchNum)
	case "sf":
		if setNum > 0 {
			return fmt.Sprintf("Playoff %d", setNum), fmt.Sprintf("SF%d", setNum)
		}
		return fmt.Sprintf("Playoff %d", matchNum), fmt.Sprintf("SF%d", matchNum)
	case "f":
		return fmt.Sprintf("Final %d", matchNum), fmt.Sprintf("F%d", matchNum)
	default:
		return fmt.Sprintf("Match %d", matchNum), fmt.Sprintf("M%d", matchNum)
	}
}

var nexusLabelRegex = regexp.MustCompile(`(?i)(practice|qualification|playoff|final)\s+(\d+)`)

func parseNexusLabel(label string) (compLevel string, setNum int, matchNum int) {
	m := nexusLabelRegex.FindStringSubmatch(label)
	if len(m) != 3 {
		return "qm", 1, 0
	}
	num, _ := strconv.Atoi(m[2])
	switch strings.ToLower(m[1]) {
	case "practice":
		return "pm", 1, num
	case "qualification":
		return "qm", 1, num
	case "playoff":
		return "sf", num, 1
	case "final":
		return "f", 1, num
	default:
		return "qm", 1, num
	}
}

func compOrder(level string) int {
	switch level {
	case "pm":
		return 0
	case "qm":
		return 1
	case "sf":
		return 2
	case "f":
		return 3
	default:
		return 4
	}
}

func sortMatches(matches []PitMatch) {
	sort.Slice(matches, func(i, j int) bool {
		ci, cj := compOrder(matches[i].CompLevel), compOrder(matches[j].CompLevel)
		if ci != cj {
			return ci < cj
		}
		if matches[i].SetNumber != matches[j].SetNumber {
			return matches[i].SetNumber < matches[j].SetNumber
		}
		return matches[i].MatchNumber < matches[j].MatchNumber
	})
}

func pickNextMatch(matches []PitMatch) *PitMatch {
	// Prefer any match actively queuing / on deck / on field
	for i := range matches {
		st := strings.ToLower(matches[i].QueueStatus)
		if !matches[i].Played && (st == "now queuing" || st == "on deck" || st == "on field") {
			cp := matches[i]
			return &cp
		}
	}
	for i := range matches {
		if !matches[i].Played {
			cp := matches[i]
			return &cp
		}
	}
	return nil
}

func unixSecPtr(sec int64) *time.Time {
	if sec <= 0 {
		return nil
	}
	t := time.Unix(sec, 0).UTC()
	return &t
}

func unixMilliPtr(ms int64) *time.Time {
	if ms <= 0 {
		return nil
	}
	t := time.UnixMilli(ms).UTC()
	return &t
}
