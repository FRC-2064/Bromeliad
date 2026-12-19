package pitstate

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/storage"
)

const stateFileName = ".bromeliad-pit-state.json"

var (
	ErrNotFound     = errors.New("pitstate: item not found")
	ErrInvalidInput = errors.New("pitstate: invalid input")
)

// BatteryStatus represents where a robot battery is in the pit rotation.
type BatteryStatus string

const (
	BatteryReady       BatteryStatus = "ready"
	BatteryOnRobot     BatteryStatus = "on_robot"
	BatteryCharging    BatteryStatus = "charging"
	BatteryNeedsCharge BatteryStatus = "needs_charge"
	BatteryRetired     BatteryStatus = "retired"
)

// Battery tracks a single numbered FRC robot battery in the pit cart.
type Battery struct {
	ID             string        `json:"id"`
	Label          string        `json:"label"`
	Status         BatteryStatus `json:"status"`
	ChargerSlot    string        `json:"charger_slot,omitempty"`
	RintMilliOhm   float64       `json:"rint_mohm,omitempty"`
	Voltage        float64       `json:"voltage,omitempty"`
	Cycles         int           `json:"cycles"`
	LastMatch      string        `json:"last_match,omitempty"`
	Notes          string        `json:"notes,omitempty"`
	StateChangedAt time.Time     `json:"state_changed_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

// BatterySwap records a single swap onto the robot.
type BatterySwap struct {
	ID            string    `json:"id"`
	BatteryID     string    `json:"battery_id"`
	BatteryLabel  string    `json:"battery_label"`
	ReplacedLabel string    `json:"replaced_label,omitempty"`
	MatchLabel    string    `json:"match_label,omitempty"`
	At            time.Time `json:"at"`
}

// ChecklistItem is one item in the between-match pit turnaround checklist.
type ChecklistItem struct {
	ID        string     `json:"id"`
	Category  string     `json:"category"`
	Title     string     `json:"title"`
	AutoKey   string     `json:"auto_key,omitempty"` // "", "footage_synced", "roborio_logs_synced"
	Checked   bool       `json:"checked"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

// ChecklistRunRecord archives a completed turnaround checklist when reset for the next match.
type ChecklistRunRecord struct {
	ID           string    `json:"id"`
	MatchLabel   string    `json:"match_label"`
	CompletedAt  time.Time `json:"completed_at"`
	CheckedCount int       `json:"checked_count"`
	TotalCount   int       `json:"total_count"`
}

// IssuePriority ranks urgency of a pit maintenance ticket.
type IssuePriority string

const (
	PriorityHigh   IssuePriority = "high"
	PriorityNormal IssuePriority = "normal"
	PriorityLow    IssuePriority = "low"
)

// IssueStatus tracks progress on a pit issue.
type IssueStatus string

const (
	IssueOpen       IssueStatus = "open"
	IssueInProgress IssueStatus = "in_progress"
	IssueFixed      IssueStatus = "fixed"
)

// PitIssue tracks a mechanical, electrical, software, or strategy pit task.
type PitIssue struct {
	ID         string        `json:"id"`
	Title      string        `json:"title"`
	Details    string        `json:"details,omitempty"`
	Category   string        `json:"category"` // "mechanical", "electrical", "software", "strategy"
	Priority   IssuePriority `json:"priority"`
	Status     IssueStatus   `json:"status"`
	MatchTag   string        `json:"match_tag,omitempty"`
	CreatedAt  time.Time     `json:"created_at"`
	UpdatedAt  time.Time     `json:"updated_at"`
	ResolvedAt *time.Time    `json:"resolved_at,omitempty"`
}

// PitState is the complete persisted pit operations state synchronized across all pit screens.
type PitState struct {
	SchemaVersion     int                  `json:"schema_version"`
	UpdatedAt         time.Time            `json:"updated_at"`
	TurnaroundMatch   string               `json:"turnaround_match,omitempty"`
	TurnaroundStarted time.Time            `json:"turnaround_started"`
	Batteries         []Battery            `json:"batteries"`
	SwapHistory       []BatterySwap        `json:"swap_history"`
	Checklist         []ChecklistItem      `json:"checklist"`
	ChecklistHistory  []ChecklistRunRecord `json:"checklist_history"`
	Issues            []PitIssue           `json:"issues"`
	ScoutingSchema    ScoutingSchema       `json:"scouting_schema"`
	ScoutingEntries   []ScoutingEntry      `json:"scouting_entries"`
}

// Store manages atomic persistence and live SSE broadcast of PitState.
type Store struct {
	mu        sync.RWMutex
	destDir   string
	state     PitState
	subMu     sync.Mutex
	subs      map[uint64]chan PitState
	nextSubID uint64
}

// NewStore opens or initializes .bromeliad-pit-state.json inside destDir.
func NewStore(destDir string) *Store {
	s := &Store{
		destDir: destDir,
		state:   defaultPitState(),
		subs:    make(map[uint64]chan PitState),
	}
	_ = s.Reload(destDir)
	return s
}

// Reload loads pit state from a new destination directory (or initializes defaults if absent).
func (s *Store) Reload(destDir string) error {
	s.mu.Lock()
	s.destDir = destDir
	s.state = defaultPitState()

	if destDir != "" {
		raw, err := os.ReadFile(filepath.Join(destDir, stateFileName))
		if err == nil {
			var parsed PitState
			if json.Unmarshal(raw, &parsed) == nil && parsed.SchemaVersion > 0 {
				if parsed.Batteries == nil {
					parsed.Batteries = []Battery{}
				}
				if parsed.SwapHistory == nil {
					parsed.SwapHistory = []BatterySwap{}
				}
				if parsed.Checklist == nil {
					parsed.Checklist = defaultChecklist()
				}
				if parsed.ChecklistHistory == nil {
					parsed.ChecklistHistory = []ChecklistRunRecord{}
				}
				if parsed.Issues == nil {
					parsed.Issues = []PitIssue{}
				}
				if len(parsed.ScoutingSchema.Fields) == 0 {
					parsed.ScoutingSchema = DefaultScoutingSchema()
				}
				if parsed.ScoutingEntries == nil {
					parsed.ScoutingEntries = []ScoutingEntry{}
				}
				s.state = parsed
			}
		}
	}
	snap := cloneState(s.state)
	s.mu.Unlock()
	s.broadcast(snap)
	return nil
}

// Snapshot returns a deep copy of the current PitState.
func (s *Store) Snapshot() PitState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneState(s.state)
}

// Subscribe receives live PitState snapshots on every mutation.
func (s *Store) Subscribe() (<-chan PitState, func()) {
	s.subMu.Lock()
	s.nextSubID++
	id := s.nextSubID
	ch := make(chan PitState, 16)
	s.subs[id] = ch
	s.subMu.Unlock()

	return ch, func() {
		s.subMu.Lock()
		if c, ok := s.subs[id]; ok {
			delete(s.subs, id)
			close(c)
		}
		s.subMu.Unlock()
	}
}

func (s *Store) saveAndBroadcastLocked() (PitState, error) {
	s.state.SchemaVersion = 1
	s.state.UpdatedAt = time.Now().UTC()
	snap := cloneState(s.state)
	var err error
	if s.destDir != "" {
		if mkErr := os.MkdirAll(s.destDir, 0755); mkErr != nil {
			return snap, mkErr
		}
		err = storage.WriteAtomicJSON(filepath.Join(s.destDir, stateFileName), s.state)
	}
	return snap, err
}

func (s *Store) broadcast(snap PitState) {
	s.subMu.Lock()
	subs := make([]chan PitState, 0, len(s.subs))
	for _, ch := range s.subs {
		subs = append(subs, ch)
	}
	s.subMu.Unlock()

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

// --- Battery Operations ---

func validateBatteryStatus(st BatteryStatus) bool {
	switch st {
	case BatteryReady, BatteryOnRobot, BatteryCharging, BatteryNeedsCharge, BatteryRetired:
		return true
	default:
		return false
	}
}

// UpsertBattery creates a new battery (if ID empty) or updates an existing battery.
func (s *Store) UpsertBattery(b Battery) (PitState, error) {
	b.Label = strings.TrimSpace(b.Label)
	if b.Label == "" {
		return PitState{}, fmt.Errorf("%w: battery label is required", ErrInvalidInput)
	}
	if b.Status == "" {
		b.Status = BatteryReady
	}
	if !validateBatteryStatus(b.Status) {
		return PitState{}, fmt.Errorf("%w: invalid battery status %q", ErrInvalidInput, b.Status)
	}

	now := time.Now().UTC()
	s.mu.Lock()
	// Enforce at most one battery marked on_robot at a time.
	if b.Status == BatteryOnRobot {
		for i := range s.state.Batteries {
			if s.state.Batteries[i].ID != b.ID && s.state.Batteries[i].Status == BatteryOnRobot {
				s.state.Batteries[i].Status = BatteryNeedsCharge
				s.state.Batteries[i].StateChangedAt = now
				s.state.Batteries[i].UpdatedAt = now
			}
		}
	}

	if b.ID == "" {
		b.ID = newID("bat")
		b.StateChangedAt = now
		b.UpdatedAt = now
		s.state.Batteries = append(s.state.Batteries, b)
	} else {
		found := false
		for i := range s.state.Batteries {
			if s.state.Batteries[i].ID == b.ID {
				prev := s.state.Batteries[i]
				if prev.Status != b.Status {
					b.StateChangedAt = now
				} else if b.StateChangedAt.IsZero() {
					b.StateChangedAt = prev.StateChangedAt
				}
				if b.Status != BatteryCharging {
					b.ChargerSlot = ""
				}
				b.UpdatedAt = now
				s.state.Batteries[i] = b
				found = true
				break
			}
		}
		if !found {
			s.mu.Unlock()
			return PitState{}, ErrNotFound
		}
	}

	sort.SliceStable(s.state.Batteries, func(i, j int) bool {
		return s.state.Batteries[i].Label < s.state.Batteries[j].Label
	})
	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err == nil {
		s.broadcast(snap)
	}
	return snap, err
}

// SwapBatteryOntoRobot installs batteryID onto the robot and moves the previous robot battery to needs_charge.
func (s *Store) SwapBatteryOntoRobot(batteryID, matchLabel string) (PitState, error) {
	now := time.Now().UTC()
	s.mu.Lock()
	targetIdx := -1
	for i := range s.state.Batteries {
		if s.state.Batteries[i].ID == batteryID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		s.mu.Unlock()
		return PitState{}, ErrNotFound
	}
	if s.state.Batteries[targetIdx].Status == BatteryRetired {
		s.mu.Unlock()
		return PitState{}, fmt.Errorf("%w: cannot install retired battery", ErrInvalidInput)
	}

	var replacedLabel string
	for i := range s.state.Batteries {
		if i != targetIdx && s.state.Batteries[i].Status == BatteryOnRobot {
			replacedLabel = s.state.Batteries[i].Label
			s.state.Batteries[i].Status = BatteryNeedsCharge
			s.state.Batteries[i].StateChangedAt = now
			s.state.Batteries[i].UpdatedAt = now
		}
	}

	t := &s.state.Batteries[targetIdx]
	if t.Status != BatteryOnRobot {
		t.Cycles++
	}
	t.Status = BatteryOnRobot
	t.ChargerSlot = ""
	if matchLabel != "" {
		t.LastMatch = matchLabel
	}
	t.StateChangedAt = now
	t.UpdatedAt = now

	swap := BatterySwap{
		ID:            newID("swp"),
		BatteryID:     t.ID,
		BatteryLabel:  t.Label,
		ReplacedLabel: replacedLabel,
		MatchLabel:    matchLabel,
		At:            now,
	}
	s.state.SwapHistory = append([]BatterySwap{swap}, s.state.SwapHistory...)
	if len(s.state.SwapHistory) > 50 {
		s.state.SwapHistory = s.state.SwapHistory[:50]
	}

	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err == nil {
		s.broadcast(snap)
	}
	return snap, err
}

// DeleteBattery removes a battery from the fleet.
func (s *Store) DeleteBattery(id string) (PitState, error) {
	s.mu.Lock()
	idx := -1
	for i := range s.state.Batteries {
		if s.state.Batteries[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return PitState{}, ErrNotFound
	}
	s.state.Batteries = append(s.state.Batteries[:idx], s.state.Batteries[idx+1:]...)
	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err == nil {
		s.broadcast(snap)
	}
	return snap, err
}

// --- Checklist Operations ---

// ToggleChecklistItem updates checked state for one checklist item.
func (s *Store) ToggleChecklistItem(id string, checked bool) (PitState, error) {
	now := time.Now().UTC()
	s.mu.Lock()
	found := false
	for i := range s.state.Checklist {
		if s.state.Checklist[i].ID == id {
			s.state.Checklist[i].Checked = checked
			if checked {
				s.state.Checklist[i].CheckedAt = &now
			} else {
				s.state.Checklist[i].CheckedAt = nil
			}
			found = true
			break
		}
	}
	if !found {
		s.mu.Unlock()
		return PitState{}, ErrNotFound
	}
	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err == nil {
		s.broadcast(snap)
	}
	return snap, err
}

// ResetChecklist archives the current turnaround progress (if any items checked) and resets for nextMatch.
func (s *Store) ResetChecklist(nextMatch string) (PitState, error) {
	now := time.Now().UTC()
	s.mu.Lock()
	checked := 0
	for _, it := range s.state.Checklist {
		if it.Checked {
			checked++
		}
	}
	if checked > 0 {
		label := s.state.TurnaroundMatch
		if label == "" {
			label = fmt.Sprintf("Turnaround %s", now.Format("15:04"))
		}
		rec := ChecklistRunRecord{
			ID:           newID("chk"),
			MatchLabel:   label,
			CompletedAt:  now,
			CheckedCount: checked,
			TotalCount:   len(s.state.Checklist),
		}
		s.state.ChecklistHistory = append([]ChecklistRunRecord{rec}, s.state.ChecklistHistory...)
		if len(s.state.ChecklistHistory) > 30 {
			s.state.ChecklistHistory = s.state.ChecklistHistory[:30]
		}
	}

	for i := range s.state.Checklist {
		s.state.Checklist[i].Checked = false
		s.state.Checklist[i].CheckedAt = nil
	}
	s.state.TurnaroundMatch = strings.TrimSpace(nextMatch)
	s.state.TurnaroundStarted = now

	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err == nil {
		s.broadcast(snap)
	}
	return snap, err
}

// ReplaceChecklistTemplate updates the checklist items list while preserving existing checked states by ID.
func (s *Store) ReplaceChecklistTemplate(items []ChecklistItem) (PitState, error) {
	s.mu.Lock()
	existing := make(map[string]ChecklistItem, len(s.state.Checklist))
	for _, it := range s.state.Checklist {
		existing[it.ID] = it
	}
	cleaned := make([]ChecklistItem, 0, len(items))
	for _, it := range items {
		title := strings.TrimSpace(it.Title)
		if title == "" {
			continue
		}
		cat := strings.TrimSpace(it.Category)
		if cat == "" {
			cat = "General"
		}
		id := strings.TrimSpace(it.ID)
		if id == "" {
			id = newID("ci")
		}
		prev, hasPrev := existing[id]
		item := ChecklistItem{
			ID:       id,
			Category: cat,
			Title:    title,
			AutoKey:  it.AutoKey,
			Checked:  it.Checked,
		}
		if hasPrev && it.Checked == prev.Checked {
			item.CheckedAt = prev.CheckedAt
		}
		cleaned = append(cleaned, item)
	}
	s.state.Checklist = cleaned
	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err == nil {
		s.broadcast(snap)
	}
	return snap, err
}

// --- Pit Issues Operations ---

// UpsertIssue creates or updates a pit maintenance issue.
func (s *Store) UpsertIssue(issue PitIssue) (PitState, error) {
	issue.Title = strings.TrimSpace(issue.Title)
	if issue.Title == "" {
		return PitState{}, fmt.Errorf("%w: issue title is required", ErrInvalidInput)
	}
	if issue.Category == "" {
		issue.Category = "mechanical"
	}
	if issue.Priority == "" {
		issue.Priority = PriorityNormal
	}
	if issue.Status == "" {
		issue.Status = IssueOpen
	}

	now := time.Now().UTC()
	s.mu.Lock()
	if issue.ID == "" {
		issue.ID = newID("iss")
		issue.CreatedAt = now
		issue.UpdatedAt = now
		if issue.Status == IssueFixed {
			issue.ResolvedAt = &now
		}
		s.state.Issues = append([]PitIssue{issue}, s.state.Issues...)
	} else {
		found := false
		for i := range s.state.Issues {
			if s.state.Issues[i].ID == issue.ID {
				prev := s.state.Issues[i]
				issue.CreatedAt = prev.CreatedAt
				issue.UpdatedAt = now
				if issue.Status == IssueFixed {
					if prev.ResolvedAt != nil {
						issue.ResolvedAt = prev.ResolvedAt
					} else {
						issue.ResolvedAt = &now
					}
				} else {
					issue.ResolvedAt = nil
				}
				s.state.Issues[i] = issue
				found = true
				break
			}
		}
		if !found {
			s.mu.Unlock()
			return PitState{}, ErrNotFound
		}
	}

	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err == nil {
		s.broadcast(snap)
	}
	return snap, err
}

// DeleteIssue removes a pit issue by ID.
func (s *Store) DeleteIssue(id string) (PitState, error) {
	s.mu.Lock()
	idx := -1
	for i := range s.state.Issues {
		if s.state.Issues[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return PitState{}, ErrNotFound
	}
	s.state.Issues = append(s.state.Issues[:idx], s.state.Issues[idx+1:]...)
	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err == nil {
		s.broadcast(snap)
	}
	return snap, err
}

func defaultPitState() PitState {
	now := time.Now().UTC()
	bats := make([]Battery, 0, 6)
	for i := 1; i <= 6; i++ {
		st := BatteryReady
		if i == 1 {
			st = BatteryOnRobot
		}
		bats = append(bats, Battery{
			ID:             fmt.Sprintf("bat-%02d", i),
			Label:          fmt.Sprintf("B%02d", i),
			Status:         st,
			StateChangedAt: now,
			UpdatedAt:      now,
		})
	}
	return PitState{
		SchemaVersion:     1,
		UpdatedAt:         now,
		TurnaroundStarted: now,
		Batteries:         bats,
		SwapHistory:       []BatterySwap{},
		Checklist:         defaultChecklist(),
		ChecklistHistory:  []ChecklistRunRecord{},
		Issues:            []PitIssue{},
		ScoutingSchema:    DefaultScoutingSchema(),
		ScoutingEntries:   []ScoutingEntry{},
	}
}

func defaultChecklist() []ChecklistItem {
	return []ChecklistItem{
		{ID: "ci-bat", Category: "Power & Comms", Title: "Install fresh Ready battery & secure strap"},
		{ID: "ci-anderson", Category: "Power & Comms", Title: "Check Anderson connector, main breaker & radio power"},
		{ID: "ci-eth", Category: "Power & Comms", Title: "Verify roboRIO, radio, and coprocessor Ethernet links"},
		{ID: "ci-bumpers", Category: "Mechanical", Title: "Verify bumper color matches next alliance & mounts tight"},
		{ID: "ci-swerve", Category: "Mechanical", Title: "Inspect swerve wheels, treads, and module fasteners"},
		{ID: "ci-mechs", Category: "Mechanical", Title: "Check belts, chains, intake, and climber hardware"},
		{ID: "ci-debris", Category: "Mechanical", Title: "Clear field debris & verify frame perimeter / weight"},
		{ID: "ci-footage", Category: "Software & Data", Title: "Sync Bromeliad match footage to Pit PC", AutoKey: "footage_synced"},
		{ID: "ci-logs", Category: "Software & Data", Title: "Pull roboRIO .wpilog / .hoot logs", AutoKey: "roborio_logs_synced"},
		{ID: "ci-auto", Category: "Software & Data", Title: "Confirm auto routine & alliance selection on Driver Station"},
	}
}

func cloneState(s PitState) PitState {
	out := s
	out.Batteries = append([]Battery(nil), s.Batteries...)
	out.SwapHistory = append([]BatterySwap(nil), s.SwapHistory...)
	out.Checklist = append([]ChecklistItem(nil), s.Checklist...)
	out.ChecklistHistory = append([]ChecklistRunRecord(nil), s.ChecklistHistory...)
	out.Issues = append([]PitIssue(nil), s.Issues...)
	out.ScoutingSchema = s.ScoutingSchema
	out.ScoutingSchema.Fields = append([]ScoutingField(nil), s.ScoutingSchema.Fields...)
	out.ScoutingEntries = make([]ScoutingEntry, len(s.ScoutingEntries))
	for i, e := range s.ScoutingEntries {
		cp := e
		if e.Values != nil {
			cp.Values = make(map[string]any, len(e.Values))
			for k, v := range e.Values {
				cp.Values[k] = v
			}
		}
		out.ScoutingEntries[i] = cp
	}
	return out
}

func newID(prefix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(b))
}
