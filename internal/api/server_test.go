package api

import (
	"archive/tar"
	"bufio"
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
	"github.com/FRC-2064/Bromeliad/internal/service"
)

func TestRecorderAPI(t *testing.T) {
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
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}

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
	if err := os.WriteFile(filepath.Join(attDir, "000001.partial.mkv"), []byte("mkv-bytes-hello"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "ffmpeg.0001.log"), []byte("ffmpeg frame=10\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store().CommitSegment(sessID, "Intake_1111", 1, 1, model.SegmentSidecar{
		SchemaVersion:     model.SchemaVersionManifest,
		SessionID:         sessID,
		CameraID:          "/CameraPublisher/Intake/streams",
		DisplayName:       "/CameraPublisher/Intake/streams",
		Sequence:          1,
		RelativeMediaFile: "000001.mkv",
		Bytes:             15,
		Frames:            10,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store().FinalizeSession(sessID, model.SessionManifest{
		SessionID: sessID,
		EndedAt:   &ended,
	}); err != nil {
		t.Fatal(err)
	}

	logBuf := service.NewLogRingBuffer(50)
	logBuf.Append(service.LogEntry{Time: time.Now().UTC(), Level: "INFO", Message: "ready"})

	handler := NewHandler(svc, logBuf, "v2.0.0-test")
	coprocHTTP := httptest.NewServer(handler)
	defer coprocHTTP.Close()

	// Test streaming .tar archive download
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

	request := func(method, target, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, target, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	for _, route := range []string{"/", "/display", "/api/pit/config", "/api/pit/transfers", "/api/roborio/logs"} {
		request("GET", route, "", 404)
	}
	request("POST", "/api/test-connections", "", 404)

	base := "/api/sessions/" + sessID
	for path, fields := range map[string][]string{
		"/api/info":           {`"mode":"coprocessor"`, `"instance_name":"test-coproc"`},
		"/api/status":         {`"coprocessor_reachable":true`, `"service":{`},
		"/api/sessions":       {`"reachable":true`, `"sessions":[{`, sessID},
		base:                  {`"camera_details":[{`, `"relative_path":"cameras/Intake_1111/0001/000001.mkv"`},
		"/api/logs/bromeliad": {`"logs":[{`, "ffmpeg.0001.log"},
		"/api/logs/service":   {`"entries":[{`, `"message":"ready"`},
	} {
		got := request("GET", path, "", 200)
		for _, field := range fields {
			if !strings.Contains(got, field) {
				t.Fatalf("%s missing %s: %s", path, field, got)
			}
		}
	}
	if got := request("GET", base+"/files/cameras/Intake_1111/0001/000001.mkv", "", 200); got != "mkv-bytes-hello" {
		t.Fatalf("unexpected video content %q", got)
	}
	transfer := func(tag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", base+"/files/cameras/Intake_1111/0001/000001.mkv", nil)
		req.Header.Set("X-Kapok-Transfer", "1")
		if tag != "" {
			req.Header.Set("If-Range", tag)
			req.Header.Set("Range", "bytes=10-")
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	full := transfer("")
	tag := full.Header().Get("ETag")
	if full.Code != 200 || !strings.HasPrefix(tag, `"sha256-`) {
		t.Fatalf("missing strong validator: %v", full)
	}
	if tail := transfer(tag); tail.Code != 206 || tail.Body.String() != "hello" || tail.Header().Get("Content-Range") != "bytes 10-14/15" {
		t.Fatalf("bad resume: %v", tail)
	}
	if stale := transfer(`"stale"`); stale.Code != 200 || stale.Body.String() != "mkv-bytes-hello" {
		t.Fatalf("bad fallback: %v", stale)
	}
	request("DELETE", "/api/logs/service", "", 200)
	if len(logBuf.Snapshot()) != 0 {
		t.Fatal("service logs not cleared")
	}

	client := coprocHTTP.Client()
	client.Timeout = 5 * time.Second
	events, err := client.Get(coprocHTTP.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer events.Body.Close()
	scanner := bufio.NewScanner(events.Body)
	if !scanner.Scan() || scanner.Text() != "event: status" || !scanner.Scan() || !strings.Contains(scanner.Text(), `"service":{`) {
		t.Fatalf("missing initial status event: %q (%v)", scanner.Text(), scanner.Err())
	}
	events.Body.Close()

	request("POST", "/api/mode", `{"mode":"invalid"}`, 400)
	var state struct {
		Mode    model.Mode          `json:"mode"`
		Service model.ServiceStatus `json:"service"`
	}
	response := request("POST", "/api/mode", `{"mode":"force"}`, 200)
	if err := json.Unmarshal([]byte(response), &state); err != nil || state.Mode != model.ModeForce || state.Service.CurrentSessionID == "" {
		t.Fatalf("mode override did not open a session: %s (%v)", response, err)
	}

	// A bulk cleanup request may include stale IDs or an active session.
	// Only the explicitly selected, completed recording may be removed.
	active := state.Service.CurrentSessionID
	activeReq := httptest.NewRequest("GET", "/api/sessions/"+active+"/files/session.json", nil)
	activeReq.Header.Set("X-Kapok-Transfer", "1")
	activeRes := httptest.NewRecorder()
	handler.ServeHTTP(activeRes, activeReq)
	if activeRes.Code != http.StatusConflict {
		t.Fatalf("active sync returned %d", activeRes.Code)
	}
	request("DELETE", "/api/sessions/"+active, "", 409)
	cleanup := request("POST", "/api/logs/bromeliad/cleanup", `{"items":[{"session_id":"`+sessID+`","relative_path":"cameras/Intake_1111/0001/ffmpeg.0001.log"}]}`, 200)
	if !strings.Contains(cleanup, `"deleted":["`+sessID+`/cameras/Intake_1111/0001/ffmpeg.0001.log"]`) {
		t.Fatalf("log cleanup: %s", cleanup)
	}
	cleanup = request("POST", "/api/sessions/cleanup", `{"session_ids":["`+active+`","`+sessID+`"]}`, 200)
	if !strings.Contains(cleanup, `"deleted":["`+sessID+`"]`) || !strings.Contains(cleanup, `"failed":[{"session_id":"`+active+`"`) {
		t.Fatalf("batch cleanup: %s", cleanup)
	}
	request("GET", base, "", 404)
	request("GET", "/api/sessions/"+active, "", 200)
	request("POST", "/api/mode", `{"mode":"off"}`, 200)
	request("DELETE", "/api/sessions/"+active, "", 200)
}
