package webui

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/riologs"
	"github.com/FRC-2064/Bromeliad/internal/service"
	"github.com/FRC-2064/Bromeliad/internal/transfer"
)

type stubRIO struct {
	logs    map[string][]byte
	deleted []string
}

func (s *stubRIO) Check(_ context.Context, _ riologs.Target) error { return nil }

func (s *stubRIO) ListLogs(_ context.Context, _ riologs.Target) ([]riologs.RemoteLog, error) {
	out := make([]riologs.RemoteLog, 0, len(s.logs))
	for p, b := range s.logs {
		cat, textable := riologs.ClassifyLog(p)
		out = append(out, riologs.RemoteLog{
			Path:     p,
			FileName: filepath.Base(p),
			RootDir:  "/u/logs",
			Category: cat,
			Bytes:    int64(len(b)),
			ModTime:  time.Now().UTC(),
			Textable: textable,
		})
	}
	return out, nil
}

func (s *stubRIO) OpenLog(_ context.Context, _ riologs.Target, remotePath string) (io.ReadCloser, int64, error) {
	b, ok := s.logs[remotePath]
	if !ok {
		return nil, 0, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), nil
}

func (s *stubRIO) DeleteLogs(_ context.Context, _ riologs.Target, paths []string) (riologs.CleanupResult, error) {
	var res riologs.CleanupResult
	for _, p := range paths {
		if b, ok := s.logs[p]; ok {
			res.FreedBytes += int64(len(b))
			delete(s.logs, p)
			res.Deleted = append(res.Deleted, p)
			s.deleted = append(s.deleted, p)
		}
	}
	return res, nil
}

func TestCoprocessorAndPitServerIntegration(t *testing.T) {
	recRoot := t.TempDir()
	cfg, err := config.NormalizeConfig(config.Config{
		Instance: config.InstanceConfig{Name: "test-coproc"},
		NT:       config.NTConfig{ServerAddress: "127.0.0.1", Port: 5810},
		Storage:  config.StorageConfig{RecordingRoot: recRoot, ReserveBytes: 1024},
	})
	if err != nil {
		t.Fatal(err)
	}

	svc, err := service.NewService(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	// Seed a realistic finalized session on disk
	sessID := "20260314_160000_beefcafe"
	started := time.Date(2026, 3, 14, 16, 0, 0, 0, time.UTC)
	ended := started.Add(150 * time.Second)
	if err := svc.Store().InitSession(sessID, model.SessionManifest{
		SchemaVersion: model.SchemaVersionManifest,
		SessionID:     sessID,
		Mode:          model.ModeAuto,
		StartedAt:     started,
		Metadata: model.MatchMetadata{
			EventName:   "2026necmp",
			MatchNumber: 42,
			MatchType:   model.MatchTypeQualification,
		},
	}); err != nil {
		t.Fatal(err)
	}
	attDir, err := svc.Store().InitCameraAttempt(sessID, "Intake_1111", 1)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(attDir, "000001.partial.mkv"), []byte("mkv-bytes-hello"), 0644)
	_ = os.WriteFile(filepath.Join(attDir, "ffmpeg.0001.log"), []byte("ffmpeg frame=10\n"), 0644)
	_ = svc.Store().CommitSegment(sessID, "Intake_1111", 1, 1, model.SegmentSidecar{
		SchemaVersion:     model.SchemaVersionManifest,
		SessionID:         sessID,
		CameraID:          "/CameraPublisher/Intake/streams",
		DisplayName:       "/CameraPublisher/Intake/streams",
		Sequence:          1,
		RelativeMediaFile: "000001.mkv",
		Bytes:             15,
		Frames:            10,
	})
	_ = svc.Store().FinalizeSession(sessID, model.SessionManifest{
		SessionID: sessID,
		EndedAt:   &ended,
	})

	rio := &stubRIO{
		logs: map[string][]byte{
			"/u/logs/FRC_2026_Q42.wpilog":      []byte("wpilog-bytes"),
			"/home/lvuser/FRC_UserProgram.log": []byte("Robot boot OK\n"),
		},
	}

	logBuf := service.NewLogRingBuffer(50)
	logBuf.Append(service.LogEntry{Time: time.Now().UTC(), Level: "INFO", Message: "ready"})

	coprocSrv := NewCoprocessorServer(svc, logBuf, rio, "v2.0.0-test")
	coprocHTTP := httptest.NewServer(coprocSrv.Handler())
	defer coprocHTTP.Close()

	// 1. Test streaming .tar archive download
	resp, err := http.Get(coprocHTTP.URL + "/api/sessions/" + sessID + "/archive.tar")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("archive.tar status = %d", resp.StatusCode)
	}
	tr := tar.NewReader(resp.Body)
	var archivedNames []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		archivedNames = append(archivedNames, hdr.Name)
	}
	if len(archivedNames) < 3 {
		t.Fatalf("expected >= 3 files in archive.tar, got %v", archivedNames)
	}

	// 2. Stand up Pit server pointing at coprocHTTP + stubRIO
	pitDest := t.TempDir()
	pitCfg, err := config.NormalizePitConfig(config.PitConfig{
		TeamNumber:     2064,
		CoprocessorURL: coprocHTTP.URL,
		RoboRIOHost:    "10.20.64.2",
		DestDir:        pitDest,
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr := transfer.NewManager(pitCfg, rio)
	defer mgr.Close()

	pitSrv := NewPitServer(filepath.Join(t.TempDir(), "pit.json"), pitCfg, mgr, rio, "v2.0.0-test")
	pitHTTP := httptest.NewServer(pitSrv.Handler())
	defer pitHTTP.Close()

	// Trigger sync-all via Pit API
	postResp, err := http.Post(pitHTTP.URL+"/api/pit/transfers", "application/json", strings.NewReader(`{"kind":"sync-all"}`))
	if err != nil {
		t.Fatal(err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusAccepted {
		t.Fatalf("sync-all status = %d, want 202", postResp.StatusCode)
	}

	// Wait for transfer completion
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		jobs := mgr.ListJobs()
		if len(jobs) > 0 && jobs[0].State == transfer.JobCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if jobs := mgr.ListJobs(); len(jobs) == 0 || jobs[0].State != transfer.JobCompleted {
		t.Fatalf("sync-all did not complete: %+v", jobs)
	}

	// 3. Test roboRIO log cleanup endpoint
	cleanResp, err := http.Post(
		pitHTTP.URL+"/api/roborio/logs/cleanup",
		"application/json",
		strings.NewReader(`{"paths":["/u/logs/FRC_2026_Q42.wpilog","/home/lvuser/FRC_UserProgram.log"]}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanResp.Body.Close()
	if cleanResp.StatusCode != http.StatusOK {
		t.Fatalf("roborio cleanup status = %d", cleanResp.StatusCode)
	}
	var cleanPayload riologs.CleanupResult
	if err := json.NewDecoder(cleanResp.Body).Decode(&cleanPayload); err != nil {
		t.Fatal(err)
	}
	if len(cleanPayload.Deleted) != 2 {
		t.Fatalf("expected 2 deleted roboRIO logs, got %d", len(cleanPayload.Deleted))
	}

	// 4. Test session bulk cleanup via Pit proxy -> Coprocessor
	sessCleanResp, err := http.Post(
		pitHTTP.URL+"/api/sessions/cleanup",
		"application/json",
		strings.NewReader(`{"session_ids":["`+sessID+`"]}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer sessCleanResp.Body.Close()
	if sessCleanResp.StatusCode != http.StatusOK {
		t.Fatalf("sessions cleanup status = %d", sessCleanResp.StatusCode)
	}
	remaining, _ := svc.Store().ListSessions("")
	if len(remaining) != 0 {
		t.Fatalf("expected 0 sessions remaining on coprocessor after cleanup, got %d", len(remaining))
	}

	// 5. Test Pit Dashboard ops APIs (batteries swap, checklist toggle/reset, issues)
	swapResp, err := http.Post(pitHTTP.URL+"/api/pit/batteries/bat-02/swap", "application/json", strings.NewReader(`{"match_label":"Qualification 42"}`))
	if err != nil {
		t.Fatal(err)
	}
	swapResp.Body.Close()
	if swapResp.StatusCode != http.StatusOK {
		t.Fatalf("battery swap status = %d, want 200", swapResp.StatusCode)
	}

	chkResp, err := http.Post(pitHTTP.URL+"/api/pit/checklist/toggle", "application/json", strings.NewReader(`{"id":"ci-bat","checked":true}`))
	if err != nil {
		t.Fatal(err)
	}
	chkResp.Body.Close()
	if chkResp.StatusCode != http.StatusOK {
		t.Fatalf("checklist toggle status = %d, want 200", chkResp.StatusCode)
	}

	issResp, err := http.Post(pitHTTP.URL+"/api/pit/issues", "application/json", strings.NewReader(`{"title":"Tighten shooter hood","category":"mechanical","priority":"high","match_tag":"Q42"}`))
	if err != nil {
		t.Fatal(err)
	}
	issResp.Body.Close()
	if issResp.StatusCode != http.StatusOK {
		t.Fatalf("issue create status = %d, want 200", issResp.StatusCode)
	}

	// 6. Test Stand-to-Pit QR bundle ingest, dedupe, setup bundle, and CSV export
	ingestPayload := `{"source":"qr","bundle":{"v":1,"kind":"bundle","event_key":"2026necmp","scout_name":"Sam","issues":[{"id":"iss-qr-1","title":"Loose climber hook","category":"mechanical","priority":"high","match_tag":"Q42"}],"matches":[{"id":"sc-qr-1","match_label":"Qualification 42","match_number":42,"team_number":2064,"alliance":"red","station":1,"values":{"auto_scored":2,"teleop_scored":9,"endgame":"Deep"}}]}}`
	ingResp, err := http.Post(pitHTTP.URL+"/api/pit/ingest", "application/json", strings.NewReader(ingestPayload))
	if err != nil {
		t.Fatal(err)
	}
	defer ingResp.Body.Close()
	if ingResp.StatusCode != http.StatusOK {
		t.Fatalf("ingest status = %d, want 200", ingResp.StatusCode)
	}
	csvResp, err := http.Get(pitHTTP.URL + "/api/pit/scouting/export.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer csvResp.Body.Close()
	csvBody, _ := io.ReadAll(csvResp.Body)
	if csvResp.StatusCode != http.StatusOK || !strings.Contains(string(csvBody), "sc-qr-1") {
		t.Fatalf("expected CSV export with sc-qr-1, status=%d body=%s", csvResp.StatusCode, string(csvBody))
	}
	setupResp, err := http.Get(pitHTTP.URL + "/api/pit/setup-bundle")
	if err != nil {
		t.Fatal(err)
	}
	setupResp.Body.Close()
	if setupResp.StatusCode != http.StatusOK {
		t.Fatalf("setup-bundle status = %d, want 200", setupResp.StatusCode)
	}
}
