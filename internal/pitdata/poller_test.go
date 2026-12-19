package pitdata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/FRC-2064/Bromeliad/internal/config"
)

func TestPollerCombinesTBANexusStatboticsAndCachesOffline(t *testing.T) {
	tbaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/event/2026cthar/simple":
			_, _ = w.Write([]byte(`{"name":"NE District Hartford Event"}`))
		case "/team/frc2064/event/2026cthar/status":
			_, _ = w.Write([]byte(`{"qual":{"num_teams":38,"ranking":{"rank":4,"record":{"wins":6,"losses":2,"ties":0},"sort_orders":[2.35]}}}`))
		case "/team/frc2064/event/2026cthar/matches/simple":
			_, _ = w.Write([]byte(`[
				{"key":"2026cthar_qm12","comp_level":"qm","set_number":1,"match_number":12,"time":1773500000,"actual_time":1773500100,"winning_alliance":"red","alliances":{"red":{"score":112,"team_keys":["frc2064","frc195","frc177"]},"blue":{"score":98,"team_keys":["frc230","frc1071","frc1991"]}}},
				{"key":"2026cthar_qm24","comp_level":"qm","set_number":1,"match_number":24,"time":1773510000,"predicted_time":1773510300,"actual_time":0,"winning_alliance":"","alliances":{"red":{"score":-1,"team_keys":["frc177","frc230","frc558"]},"blue":{"score":-1,"team_keys":["frc2064","frc195","frc125"]}}}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer tbaSrv.Close()

	nexusSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"eventKey":"2026cthar",
			"nowQueuing":"Qualification 24",
			"matches":[
				{"label":"Qualification 24","status":"Now queuing","redTeams":["177","230","558"],"blueTeams":["2064","195","125"],"times":{"estimatedQueueTime":1773510000000,"estimatedStartTime":1773510600000}}
			],
			"announcements":[{"id":"a1","announcement":"Lunch break ends at 1:00 PM","postedTime":1773509000000}],
			"partsRequests":[{"id":"p1","parts":"10-32 locknuts","requestedByTeam":"177","postedTime":1773509100000}]
		}`))
	}))
	defer nexusSrv.Close()

	sbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/team_event/2064/2026cthar":
			_, _ = w.Write([]byte(`{"event_name":"Hartford","epa":{"total_points":{"mean":61.4}}}`))
		case "/matches":
			_, _ = w.Write([]byte(`[
				{"key":"2026cthar_qm24","comp_level":"qm","set_number":1,"match_number":24,"status":"Upcoming","alliances":{"red":{"team_keys":[177,230,558]},"blue":{"team_keys":[2064,195,125]}},"pred":{"red_win_prob":0.38,"red_score":95.2,"blue_score":108.5}}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer sbSrv.Close()

	destDir := t.TempDir()
	cfg, _ := config.NormalizePitConfig(config.PitConfig{
		TeamNumber:       2064,
		EventKey:         "2026cthar",
		TBAApiKey:        "test-tba",
		NexusApiKey:      "test-nexus",
		EnableStatbotics: true,
		DestDir:          destDir,
	})

	poller := NewPoller(cfg, &Endpoints{
		TBABase:        tbaSrv.URL,
		NexusBase:      nexusSrv.URL,
		StatboticsBase: sbSrv.URL,
	})
	defer poller.Close()

	snap := poller.RefreshNow(context.Background())
	if snap.EventName != "NE District Hartford Event" {
		t.Errorf("EventName = %q", snap.EventName)
	}
	if snap.Rank != 4 || snap.Wins != 6 || snap.TeamEPA != 61.4 {
		t.Errorf("unexpected standings/EPA: rank=%d wins=%d epa=%v", snap.Rank, snap.Wins, snap.TeamEPA)
	}
	if snap.NowQueuing != "Qualification 24" {
		t.Errorf("NowQueuing = %q", snap.NowQueuing)
	}
	if snap.NextMatch == nil || snap.NextMatch.ShortLabel != "Q24" || snap.NextMatch.QueueStatus != "Now queuing" {
		t.Fatalf("unexpected NextMatch: %+v", snap.NextMatch)
	}
	if snap.NextMatch.RedWinProb == nil || *snap.NextMatch.RedWinProb != 0.38 {
		t.Errorf("expected Statbotics red_win_prob 0.38, got %v", snap.NextMatch.RedWinProb)
	}
	if len(snap.Announcements) != 1 || len(snap.PartsRequests) != 1 {
		t.Errorf("expected 1 announcement and 1 parts request, got %d/%d", len(snap.Announcements), len(snap.PartsRequests))
	}

	// Simulate offline restart: new Poller pointing at unreachable endpoints must load cached snapshot!
	offlinePoller := NewPoller(cfg, &Endpoints{
		TBABase:        "http://127.0.0.1:1",
		NexusBase:      "http://127.0.0.1:1",
		StatboticsBase: "http://127.0.0.1:1",
	})
	defer offlinePoller.Close()
	cached := offlinePoller.Snapshot()
	if !cached.FromCache || cached.EventName != "NE District Hartford Event" || len(cached.Matches) != 2 {
		t.Fatalf("expected offline cached snapshot with 2 matches, got %+v", cached)
	}
}
