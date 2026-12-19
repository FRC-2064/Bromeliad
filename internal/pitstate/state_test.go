package pitstate

import (
	"testing"
)

func TestStoreBatteriesChecklistAndIssuesPersistence(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)

	// Default starter fleet has 6 batteries with B01 on robot
	snap := st.Snapshot()
	if len(snap.Batteries) != 6 {
		t.Fatalf("expected 6 starter batteries, got %d", len(snap.Batteries))
	}
	if snap.Batteries[0].Status != BatteryOnRobot {
		t.Fatalf("expected B01 on_robot, got %s", snap.Batteries[0].Status)
	}

	// Swap B02 onto robot -> B01 must move to needs_charge and swap history recorded
	snap, err := st.SwapBatteryOntoRobot("bat-02", "Qualification 14")
	if err != nil {
		t.Fatalf("SwapBatteryOntoRobot failed: %v", err)
	}
	var b1, b2 Battery
	for _, b := range snap.Batteries {
		if b.ID == "bat-01" {
			b1 = b
		}
		if b.ID == "bat-02" {
			b2 = b
		}
	}
	if b1.Status != BatteryNeedsCharge {
		t.Errorf("B01 status = %s, want needs_charge", b1.Status)
	}
	if b2.Status != BatteryOnRobot || b2.Cycles != 1 || b2.LastMatch != "Qualification 14" {
		t.Errorf("unexpected B02 after swap: %+v", b2)
	}
	if len(snap.SwapHistory) != 1 || snap.SwapHistory[0].ReplacedLabel != "B01" {
		t.Errorf("unexpected SwapHistory: %+v", snap.SwapHistory)
	}

	// Checklist toggle & turnaround reset
	snap, err = st.ToggleChecklistItem("ci-bat", true)
	if err != nil {
		t.Fatalf("ToggleChecklistItem failed: %v", err)
	}
	snap, err = st.ResetChecklist("Qualification 15")
	if err != nil {
		t.Fatalf("ResetChecklist failed: %v", err)
	}
	if len(snap.ChecklistHistory) != 1 || snap.ChecklistHistory[0].CheckedCount != 1 {
		t.Errorf("expected 1 archived checklist run with 1 checked, got %+v", snap.ChecklistHistory)
	}
	if snap.TurnaroundMatch != "Qualification 15" {
		t.Errorf("TurnaroundMatch = %q, want Qualification 15", snap.TurnaroundMatch)
	}
	for _, ci := range snap.Checklist {
		if ci.Checked {
			t.Errorf("expected checklist item %s unchecked after reset", ci.ID)
		}
	}

	// Issues CRUD
	snap, err = st.UpsertIssue(PitIssue{
		Title:    "Right front swerve clicking",
		Category: "mechanical",
		Priority: PriorityHigh,
		MatchTag: "Q14",
	})
	if err != nil {
		t.Fatalf("UpsertIssue failed: %v", err)
	}
	if len(snap.Issues) != 1 {
		t.Fatalf("expected 1 issue, got %d", len(snap.Issues))
	}
	issue := snap.Issues[0]
	issue.Status = IssueFixed
	snap, err = st.UpsertIssue(issue)
	if err != nil {
		t.Fatalf("resolve issue failed: %v", err)
	}
	if snap.Issues[0].ResolvedAt == nil {
		t.Errorf("expected ResolvedAt populated when marked fixed")
	}

	// Reload from disk in a brand-new Store instance -> state must survive restart
	reloaded := NewStore(dir)
	rs := reloaded.Snapshot()
	if len(rs.SwapHistory) != 1 || len(rs.ChecklistHistory) != 1 || len(rs.Issues) != 1 {
		t.Fatalf("reloaded state lost data: swaps=%d chk=%d issues=%d",
			len(rs.SwapHistory), len(rs.ChecklistHistory), len(rs.Issues))
	}
}

func TestScoutingIngestDedupeAndCSVExport(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)

	bundle := IngestBundle{
		Version:   1,
		Kind:      "bundle",
		EventKey:  "2026cthar",
		ScoutName: "Jordan",
		Issues: []PitIssue{
			{ID: "iss-stand-1", Title: "Intake belt skipping", Category: "mechanical", Priority: PriorityHigh, MatchTag: "Q14"},
		},
		Matches: []ScoutingEntry{
			{
				ID:          "sc-q14-195",
				MatchLabel:  "Qualification 14",
				CompLevel:   "qm",
				MatchNumber: 14,
				TeamNumber:  195,
				Alliance:    "blue",
				Station:     1,
				Values: map[string]any{
					"auto_leave":    true,
					"auto_scored":   3,
					"teleop_scored": 12,
					"endgame":       "Deep",
					"defense":       4,
					"notes":         "Fast ground intake",
				},
			},
		},
	}

	res1, err := st.IngestBundle(bundle, "qr")
	if err != nil {
		t.Fatalf("IngestBundle failed: %v", err)
	}
	if res1.IssuesAdded != 1 || res1.MatchesAdded != 1 || res1.IssuesDuplicate != 0 || res1.MatchesDuplicate != 0 {
		t.Fatalf("unexpected first ingest result: %+v", res1)
	}

	// Re-scanning the exact same QR code must deduplicate cleanly
	res2, err := st.IngestBundle(bundle, "qr")
	if err != nil {
		t.Fatalf("second IngestBundle failed: %v", err)
	}
	if res2.IssuesAdded != 0 || res2.MatchesAdded != 0 || res2.IssuesDuplicate != 1 || res2.MatchesDuplicate != 1 {
		t.Fatalf("expected full dedupe on second scan, got: %+v", res2)
	}

	csvBytes, err := st.ExportScoutingCSV()
	if err != nil {
		t.Fatalf("ExportScoutingCSV failed: %v", err)
	}
	csvStr := string(csvBytes)
	if len(csvStr) == 0 || !bytesContains(csvBytes, []byte("sc-q14-195")) || !bytesContains(csvBytes, []byte("Fast ground intake")) {
		t.Fatalf("CSV missing expected row data: %s", csvStr)
	}
}

func bytesContains(haystack, needle []byte) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		match := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
