package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/riologs"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

type fakeRIOProvider struct {
	logs      []riologs.RemoteLog
	contents  map[string][]byte
	openCount atomic.Int32
}

func (f *fakeRIOProvider) Check(_ context.Context, _ riologs.Target) error { return nil }

func (f *fakeRIOProvider) ListLogs(_ context.Context, _ riologs.Target) ([]riologs.RemoteLog, error) {
	return f.logs, nil
}

func (f *fakeRIOProvider) OpenLog(_ context.Context, _ riologs.Target, remotePath string) (io.ReadCloser, int64, error) {
	f.openCount.Add(1)
	b := f.contents[remotePath]
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), nil
}

func (f *fakeRIOProvider) DeleteLogs(_ context.Context, _ riologs.Target, paths []string) (riologs.CleanupResult, error) {
	return riologs.CleanupResult{Deleted: paths}, nil
}

func TestManagerSyncAllAndDedupe(t *testing.T) {
	// Prepare a fake coprocessor HTTP server serving 1 finalized session
	sessID := "20260314_153000_1234abcd"
	videoBytes := []byte("fake-mkv-payload-0123456789")
	logBytes := []byte("ffmpeg log output\n")
	manifestBytes := []byte(`{"session_id":"20260314_153000_1234abcd"}`)

	var fileDownloads atomic.Int32

	detail := storage.SessionDetail{
		SessionSummary: storage.SessionSummary{
			SessionID:     sessID,
			MatchLabel:    "Qualification_12",
			EventName:     "2026cthar",
			MatchNumber:   12,
			MatchType:     model.MatchTypeQualification,
			Finalized:     true,
			CameraCount:   1,
			TotalSegments: 1,
			TotalBytes:    int64(len(videoBytes)),
		},
		CameraDetails: []storage.CameraDetail{
			{
				CameraSummary: storage.CameraSummary{
					CameraID:    "/CameraPublisher/Front/streams",
					DisplayName: "Front",
					SafeDirName: "Front_1111",
				},
				Segments: []storage.SegmentFile{
					{
						AttemptID:    1,
						Sequence:     1,
						RelativePath: "cameras/Front_1111/0001/000001.mkv",
						FileName:     "000001.mkv",
						Bytes:        int64(len(videoBytes)),
					},
				},
			},
		},
		Logs: []storage.SessionFile{
			{
				RelativePath: "session.json",
				FileName:     "session.json",
				Kind:         "manifest",
				Bytes:        int64(len(manifestBytes)),
			},
			{
				RelativePath: "cameras/Front_1111/0001/ffmpeg.0001.log",
				FileName:     "ffmpeg.0001.log",
				Kind:         "ffmpeg-log",
				Bytes:        int64(len(logBytes)),
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"sessions": []storage.SessionSummary{detail.SessionSummary}})
		case r.URL.Path == "/api/sessions/"+sessID:
			_ = json.NewEncoder(w).Encode(detail)
		case strings.HasPrefix(r.URL.Path, "/api/sessions/"+sessID+"/files/"):
			fileDownloads.Add(1)
			rel := strings.TrimPrefix(r.URL.Path, "/api/sessions/"+sessID+"/files/")
			switch rel {
			case "cameras/Front_1111/0001/000001.mkv":
				_, _ = w.Write(videoBytes)
			case "cameras/Front_1111/0001/ffmpeg.0001.log":
				_, _ = w.Write(logBytes)
			case "session.json":
				_, _ = w.Write(manifestBytes)
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rioContent := []byte("WPILOG-BINARY-DATA")
	fakeRIO := &fakeRIOProvider{
		logs: []riologs.RemoteLog{
			{
				Path:     "/u/logs/FRC_2026_Q12.wpilog",
				FileName: "FRC_2026_Q12.wpilog",
				RootDir:  "/u/logs",
				Category: "wpilog",
				Bytes:    int64(len(rioContent)),
				ModTime:  time.Now().UTC(),
			},
		},
		contents: map[string][]byte{
			"/u/logs/FRC_2026_Q12.wpilog": rioContent,
		},
	}

	destDir := t.TempDir()
	cfg, err := config.NormalizePitConfig(config.PitConfig{
		CoprocessorURL:  srv.URL,
		RoboRIOHost:     "10.20.64.2",
		DestDir:         destDir,
		FolderLayout:    "event-match",
		VerifyChecksums: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(cfg, fakeRIO)
	defer mgr.Close()

	waitDone := func(id string) Job {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			for _, j := range mgr.ListJobs() {
				if j.ID == id && (j.State == JobCompleted || j.State == JobFailed || j.State == JobCancelled) {
					return j
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("job %s timed out", id)
		return Job{}
	}

	// First sync: downloads all 3 session files + 1 roboRIO log
	j1 := mgr.QueueSyncAll()
	res1 := waitDone(j1.ID)
	if res1.State != JobCompleted {
		t.Fatalf("first sync failed: state=%s err=%s", res1.State, res1.Error)
	}
	if fileDownloads.Load() != 3 {
		t.Errorf("expected 3 session file downloads, got %d", fileDownloads.Load())
	}
	if fakeRIO.openCount.Load() != 1 {
		t.Errorf("expected 1 roboRIO log download, got %d", fakeRIO.openCount.Load())
	}

	// Verify organized files exist on Pit PC disk
	state := mgr.SyncState()
	sessRec, ok := state.Sessions[sessID]
	if !ok {
		t.Fatalf("session %s missing from PitIndex", sessID)
	}
	expectedVideo := filepath.Join(sessRec.LocalDir, "footage", "Front", "a0001_000001.mkv")
	gotVideo, err := os.ReadFile(expectedVideo)
	if err != nil || !bytes.Equal(gotVideo, videoBytes) {
		t.Fatalf("expected synced video at %s, err=%v", expectedVideo, err)
	}
	rioRec, ok := state.RoboRIOLogs["/u/logs/FRC_2026_Q12.wpilog"]
	if !ok {
		t.Fatalf("roboRIO log missing from PitIndex")
	}
	if gotLog, err := os.ReadFile(rioRec.LocalPath); err != nil || !bytes.Equal(gotLog, rioContent) {
		t.Fatalf("expected synced roboRIO log at %s, err=%v", rioRec.LocalPath, err)
	}

	// Second sync: dedupe must skip all already-transferred files (0 new downloads!)
	j2 := mgr.QueueSyncAll()
	res2 := waitDone(j2.ID)
	if res2.State != JobCompleted {
		t.Fatalf("second sync failed: state=%s err=%s", res2.State, res2.Error)
	}
	if fileDownloads.Load() != 3 {
		t.Errorf("expected dedupe (still 3 downloads), got %d", fileDownloads.Load())
	}
	if fakeRIO.openCount.Load() != 1 {
		t.Errorf("expected roboRIO log dedupe (still 1 open), got %d", fakeRIO.openCount.Load())
	}
}
