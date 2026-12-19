package pitstate

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ScoutingFieldType enumerates supported generic schema field controls.
type ScoutingFieldType string

const (
	FieldCounter ScoutingFieldType = "counter"
	FieldToggle  ScoutingFieldType = "toggle"
	FieldRating  ScoutingFieldType = "rating" // 1..5
	FieldSelect  ScoutingFieldType = "select"
	FieldText    ScoutingFieldType = "text"
)

// ScoutingField defines a single configurable scouting metric in a section.
type ScoutingField struct {
	Key     string            `json:"key"`
	Label   string            `json:"label"`
	Section string            `json:"section"` // "Auto", "Teleop", "Endgame", "Notes"
	Type    ScoutingFieldType `json:"type"`
	Options []string          `json:"options,omitempty"` // For FieldSelect
	Points  float64           `json:"points,omitempty"`  // Optional point weight for summary scoring
	Min     int               `json:"min,omitempty"`
	Max     int               `json:"max,omitempty"`
}

// ScoutingSchema defines the year/game-agnostic scouting form configuration.
type ScoutingSchema struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Version int             `json:"version"`
	Fields  []ScoutingField `json:"fields"`
}

// ScoutingEntry is one scouted robot-match observation ingested via QR or Pit Wi-Fi.
type ScoutingEntry struct {
	ID          string         `json:"id"`
	EventKey    string         `json:"event_key,omitempty"`
	MatchLabel  string         `json:"match_label"`
	CompLevel   string         `json:"comp_level,omitempty"` // "pm", "qm", "sf", "f"
	MatchNumber int            `json:"match_number"`
	TeamNumber  int            `json:"team_number"`
	Alliance    string         `json:"alliance,omitempty"` // "red" | "blue"
	Station     int            `json:"station,omitempty"`  // 1..3
	ScoutName   string         `json:"scout_name,omitempty"`
	SchemaID    string         `json:"schema_id,omitempty"`
	Values      map[string]any `json:"values"`
	CreatedAt   time.Time      `json:"created_at"`
	IngestedAt  time.Time      `json:"ingested_at"`
	Source      string         `json:"source,omitempty"` // "qr" | "lan" | "manual"
}

// IngestBundle is the payload sent from a scout phone (via QR or direct LAN upload) to the Pit PC.
type IngestBundle struct {
	Version   int             `json:"v"`
	Kind      string          `json:"kind"` // "bundle"
	EventKey  string          `json:"event_key,omitempty"`
	ScoutName string          `json:"scout_name,omitempty"`
	Issues    []PitIssue      `json:"issues,omitempty"`
	Matches   []ScoutingEntry `json:"matches,omitempty"`
}

// IngestResult summarizes how many new vs duplicate tickets and scouting entries were merged.
type IngestResult struct {
	IssuesAdded      int      `json:"issues_added"`
	IssuesDuplicate  int      `json:"issues_duplicate"`
	MatchesAdded     int      `json:"matches_added"`
	MatchesDuplicate int      `json:"matches_duplicate"`
	State            PitState `json:"state"`
}

// DefaultScoutingSchema returns a clean, year-agnostic FRC match scouting template.
func DefaultScoutingSchema() ScoutingSchema {
	return ScoutingSchema{
		ID:      "frc-generic-v1",
		Name:    "FRC Generic Match Scouting",
		Version: 1,
		Fields: []ScoutingField{
			{Key: "auto_leave", Label: "Left starting zone", Section: "Auto", Type: FieldToggle, Points: 3},
			{Key: "auto_scored", Label: "Auto scored", Section: "Auto", Type: FieldCounter, Points: 5, Min: 0, Max: 30},
			{Key: "auto_missed", Label: "Auto missed", Section: "Auto", Type: FieldCounter, Min: 0, Max: 30},
			{Key: "teleop_scored", Label: "Teleop scored", Section: "Teleop", Type: FieldCounter, Points: 3, Min: 0, Max: 60},
			{Key: "teleop_missed", Label: "Teleop missed", Section: "Teleop", Type: FieldCounter, Min: 0, Max: 60},
			{Key: "teleop_amp_coop", Label: "Bonus / assisted cycles", Section: "Teleop", Type: FieldCounter, Points: 2, Min: 0, Max: 30},
			{Key: "endgame", Label: "Endgame result", Section: "Endgame", Type: FieldSelect, Options: []string{"None", "Parked", "Shallow", "Deep"}},
			{Key: "defense", Label: "Defense effectiveness", Section: "Qualities", Type: FieldRating},
			{Key: "driver_skill", Label: "Driver skill", Section: "Qualities", Type: FieldRating},
			{Key: "broke", Label: "Broke / disabled", Section: "Qualities", Type: FieldToggle},
			{Key: "notes", Label: "Match notes", Section: "Qualities", Type: FieldText},
		},
	}
}

// UpdateScoutingSchema replaces the active scouting schema and broadcasts to all connected pit screens.
func (s *Store) UpdateScoutingSchema(schema ScoutingSchema) (PitState, error) {
	schema.Name = strings.TrimSpace(schema.Name)
	if schema.Name == "" {
		return PitState{}, fmt.Errorf("%w: schema name is required", ErrInvalidInput)
	}
	if len(schema.Fields) == 0 {
		return PitState{}, fmt.Errorf("%w: schema must include at least one field", ErrInvalidInput)
	}
	seenKeys := make(map[string]struct{}, len(schema.Fields))
	cleaned := make([]ScoutingField, 0, len(schema.Fields))
	for _, f := range schema.Fields {
		f.Key = strings.TrimSpace(f.Key)
		f.Label = strings.TrimSpace(f.Label)
		f.Section = strings.TrimSpace(f.Section)
		if f.Key == "" || f.Label == "" {
			continue
		}
		if _, dup := seenKeys[f.Key]; dup {
			continue
		}
		seenKeys[f.Key] = struct{}{}
		if f.Section == "" {
			f.Section = "General"
		}
		if f.Type == "" {
			f.Type = FieldCounter
		}
		cleaned = append(cleaned, f)
	}
	if len(cleaned) == 0 {
		return PitState{}, fmt.Errorf("%w: schema has no valid fields", ErrInvalidInput)
	}
	if schema.ID == "" {
		schema.ID = newID("sch")
	}
	if schema.Version <= 0 {
		schema.Version = 1
	}
	schema.Fields = cleaned

	s.mu.Lock()
	s.state.ScoutingSchema = schema
	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err == nil {
		s.broadcast(snap)
	}
	return snap, err
}

// IngestBundle idempotently merges stand-logged pit fix tickets and match scouting entries into PitState.
func (s *Store) IngestBundle(bundle IngestBundle, source string) (IngestResult, error) {
	if source == "" {
		source = "qr"
	}
	now := time.Now().UTC()

	s.mu.Lock()
	existingIssues := make(map[string]struct{}, len(s.state.Issues))
	for _, iss := range s.state.Issues {
		existingIssues[iss.ID] = struct{}{}
	}
	existingMatches := make(map[string]struct{}, len(s.state.ScoutingEntries))
	for _, sc := range s.state.ScoutingEntries {
		existingMatches[sc.ID] = struct{}{}
	}

	var res IngestResult

	for _, iss := range bundle.Issues {
		iss.Title = strings.TrimSpace(iss.Title)
		if iss.Title == "" {
			continue
		}
		if iss.ID == "" {
			iss.ID = newID("iss")
		}
		if _, dup := existingIssues[iss.ID]; dup {
			res.IssuesDuplicate++
			continue
		}
		if iss.Category == "" {
			iss.Category = "mechanical"
		}
		if iss.Priority == "" {
			iss.Priority = PriorityNormal
		}
		if iss.Status == "" {
			iss.Status = IssueOpen
		}
		if iss.CreatedAt.IsZero() {
			iss.CreatedAt = now
		}
		iss.UpdatedAt = now
		existingIssues[iss.ID] = struct{}{}
		s.state.Issues = append([]PitIssue{iss}, s.state.Issues...)
		res.IssuesAdded++
	}

	for _, sc := range bundle.Matches {
		if sc.TeamNumber <= 0 {
			continue
		}
		if sc.ID == "" {
			sc.ID = newID("sc")
		}
		if _, dup := existingMatches[sc.ID]; dup {
			res.MatchesDuplicate++
			continue
		}
		if sc.EventKey == "" {
			sc.EventKey = bundle.EventKey
		}
		if sc.ScoutName == "" {
			sc.ScoutName = bundle.ScoutName
		}
		if sc.MatchLabel == "" && sc.MatchNumber > 0 {
			sc.MatchLabel = fmt.Sprintf("Match %d", sc.MatchNumber)
		}
		if sc.Values == nil {
			sc.Values = map[string]any{}
		}
		if sc.CreatedAt.IsZero() {
			sc.CreatedAt = now
		}
		sc.IngestedAt = now
		sc.Source = source
		existingMatches[sc.ID] = struct{}{}
		s.state.ScoutingEntries = append([]ScoutingEntry{sc}, s.state.ScoutingEntries...)
		res.MatchesAdded++
	}

	sort.SliceStable(s.state.ScoutingEntries, func(i, j int) bool {
		if s.state.ScoutingEntries[i].MatchNumber != s.state.ScoutingEntries[j].MatchNumber {
			return s.state.ScoutingEntries[i].MatchNumber > s.state.ScoutingEntries[j].MatchNumber
		}
		return s.state.ScoutingEntries[i].IngestedAt.After(s.state.ScoutingEntries[j].IngestedAt)
	})

	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err != nil {
		return res, err
	}
	s.broadcast(snap)
	res.State = snap
	return res, nil
}

// DeleteScoutingEntry deletes a single scouting record by ID.
func (s *Store) DeleteScoutingEntry(id string) (PitState, error) {
	s.mu.Lock()
	idx := -1
	for i := range s.state.ScoutingEntries {
		if s.state.ScoutingEntries[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return PitState{}, ErrNotFound
	}
	s.state.ScoutingEntries = append(s.state.ScoutingEntries[:idx], s.state.ScoutingEntries[idx+1:]...)
	snap, err := s.saveAndBroadcastLocked()
	s.mu.Unlock()
	if err == nil {
		s.broadcast(snap)
	}
	return snap, err
}

// ExportScoutingCSV generates a clean spreadsheet-ready CSV of all ingested scouting records.
func (s *Store) ExportScoutingCSV() ([]byte, error) {
	snap := s.Snapshot()
	fields := snap.ScoutingSchema.Fields

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	header := []string{
		"id",
		"event_key",
		"match_label",
		"match_number",
		"team_number",
		"alliance",
		"station",
		"scout_name",
		"source",
		"created_at",
	}
	for _, f := range fields {
		header = append(header, f.Key)
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	for _, e := range snap.ScoutingEntries {
		row := []string{
			e.ID,
			e.EventKey,
			e.MatchLabel,
			strconv.Itoa(e.MatchNumber),
			strconv.Itoa(e.TeamNumber),
			e.Alliance,
			strconv.Itoa(e.Station),
			e.ScoutName,
			e.Source,
			e.CreatedAt.UTC().Format(time.RFC3339),
		}
		for _, f := range fields {
			val, ok := e.Values[f.Key]
			if !ok || val == nil {
				row = append(row, "")
			} else {
				row = append(row, fmt.Sprint(val))
			}
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}
