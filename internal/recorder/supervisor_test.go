package recorder

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

func makeSyntheticJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	c := color.RGBA{R: 32, G: 128, B: 224, A: 255}
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 75}); err != nil {
		t.Fatalf("encode synthetic jpeg: %v", err)
	}
	return buf.Bytes()
}

func startSyntheticMJPEGServer(t *testing.T, frameInterval time.Duration, maxFrames int) *httptest.Server {
	t.Helper()
	frame := makeSyntheticJPEG(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		w.WriteHeader(http.StatusOK)

		flusher, _ := w.(http.Flusher)
		ticker := time.NewTicker(frameInterval)
		defer ticker.Stop()

		for sent := 0; maxFrames <= 0 || sent < maxFrames; sent++ {
			if _, err := fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(frame)); err != nil {
				return
			}
			if _, err := w.Write(frame); err != nil {
				return
			}
			if _, err := w.Write([]byte("\r\n")); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

type reportCollector struct {
	mu      sync.Mutex
	reports []model.WorkerReport
	notify  chan struct{}
}

func newReportCollector() *reportCollector {
	return &reportCollector{
		notify: make(chan struct{}, 1),
	}
}

func (c *reportCollector) handle(rep model.WorkerReport) {
	c.mu.Lock()
	c.reports = append(c.reports, rep)
	c.mu.Unlock()

	select {
	case c.notify <- struct{}{}:
	default:
	}
}

func (c *reportCollector) snapshot() []model.WorkerReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]model.WorkerReport, len(c.reports))
	copy(out, c.reports)
	return out
}

func (c *reportCollector) waitFor(timeout time.Duration, pred func([]model.WorkerReport) bool) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if pred(c.snapshot()) {
			return true
		}
		select {
		case <-c.notify:
		case <-deadline.C:
			return pred(c.snapshot())
		}
	}
}

func readSidecar(t *testing.T, path string) model.SegmentSidecar {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read sidecar %s: %v", path, err)
	}
	var sc model.SegmentSidecar
	if err := json.Unmarshal(data, &sc); err != nil {
		t.Fatalf("unmarshal sidecar %s: %v", path, err)
	}
	return sc
}

func assertMatroskaFile(t *testing.T, path string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("expected committed %s: %v", path, err)
	}
	if fi.Size() <= 4 {
		t.Fatalf("expected %s to be non-empty Matroska file, got %d bytes", path, fi.Size())
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	var magic [4]byte
	if _, err := f.Read(magic[:]); err != nil {
		t.Fatalf("read header of %s: %v", path, err)
	}
	// Matroska / EBML header magic bytes.
	if magic != [4]byte{0x1a, 0x45, 0xdf, 0xa3} {
		t.Errorf("%s header = %x, want EBML magic 1a45dfa3", path, magic)
	}
	return fi
}

func assertNoPartialFiles(t *testing.T, attemptDir string) {
	t.Helper()
	entries, err := os.ReadDir(attemptDir)
	if err != nil {
		t.Fatalf("read attempt dir %s: %v", attemptDir, err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".mkv" && len(e.Name()) > len(".partial.mkv") &&
			e.Name()[len(e.Name())-len(".partial.mkv"):] == ".partial.mkv" {
			t.Errorf("unexpected leftover partial segment file: %s", e.Name())
		}
		if len(e.Name()) >= 6 && e.Name()[:6] == "000000" {
			t.Errorf("unexpected zero-indexed segment artifact: %s", e.Name())
		}
	}
}

func TestSupervisorShortSessionCommitsFirstSegment(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}

	root := t.TempDir()
	store, err := storage.NewStore(config.StorageConfig{
		RecordingRoot: root,
		ReserveBytes:  1024,
	}, "test-recorder")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	sessionID := "20261225_180000_short"
	if err := store.InitSession(sessionID, model.SessionManifest{
		SchemaVersion: model.SchemaVersionManifest,
		SessionID:     sessionID,
		State:         model.SessionActive,
		StartedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatalf("InitSession: %v", err)
	}

	// Stream ~1.2s of synthetic MJPEG frames (24 frames @ 50ms) and close cleanly.
	srv := startSyntheticMJPEGServer(t, 50*time.Millisecond, 24)

	collector := newReportCollector()
	mediaCfg := config.MediaConfig{
		Profile:               "http-mjpeg-copy-matroska",
		FFmpegPath:            ffmpegPath,
		SegmentTargetDuration: 300 * time.Second,
		ConnectTimeout:        5 * time.Second,
		StopTimeout:           3 * time.Second,
		MaxRetryBackoff:       5 * time.Second,
	}

	sup := NewSupervisor(
		mediaCfg,
		clock.NewSystemClock(),
		model.CameraID("/CameraPublisher/Front/streams"),
		"Front_1234",
		store,
		collector.handle,
	)
	t.Cleanup(func() { _ = sup.Close() })

	sup.ApplyDesired(model.DesiredState{
		Generation:  1,
		Record:      true,
		SessionID:   sessionID,
		SelectedURL: srv.URL,
		Profile:     mediaCfg.Profile,
	})

	// Wait until the short synthetic stream finishes and FFmpeg exits.
	if !collector.waitFor(10*time.Second, func(reps []model.WorkerReport) bool {
		for _, r := range reps {
			if r.Kind == model.WorkerExited {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("timed out waiting for WorkerExited; reports=%+v", collector.snapshot())
	}

	// Stop desired recording before cleanup so the supervisor does not spawn a retry.
	sup.ApplyDesired(model.DesiredState{
		Generation: 2,
		Record:     false,
		SessionID:  sessionID,
	})
	_ = sup.Close()

	reports := collector.snapshot()
	var sawFirstPacket bool
	var closedSeq1 *model.SegmentReport
	for _, r := range reports {
		switch r.Kind {
		case model.WorkerFirstPacket:
			if r.ProgressBytes > 0 {
				sawFirstPacket = true
			}
		case model.WorkerSegmentClosed:
			if r.Segment != nil && r.Segment.Sequence == 1 {
				seg := *r.Segment
				closedSeq1 = &seg
			}
		}
	}

	attemptDir := filepath.Join(root, "sessions", sessionID, "cameras", "Front_1234", "0001")
	if !sawFirstPacket {
		entries, _ := os.ReadDir(attemptDir)
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("expected WorkerFirstPacket with ProgressBytes > 0; files=%v reports=%+v", names, reports)
	}
	if closedSeq1 == nil {
		t.Errorf("expected WorkerSegmentClosed for sequence 1; reports=%+v", reports)
	} else if closedSeq1.RelativePath != "000001.mkv" {
		t.Errorf("closed segment relative path = %q, want %q", closedSeq1.RelativePath, "000001.mkv")
	}

	mkvPath := filepath.Join(attemptDir, "000001.mkv")
	fi := assertMatroskaFile(t, mkvPath)

	sidecar := readSidecar(t, filepath.Join(attemptDir, "000001.segment.json"))
	if sidecar.Sequence != 1 {
		t.Errorf("sidecar.Sequence = %d, want 1", sidecar.Sequence)
	}
	if sidecar.RelativeMediaFile != "000001.mkv" {
		t.Errorf("sidecar.RelativeMediaFile = %q, want %q", sidecar.RelativeMediaFile, "000001.mkv")
	}
	if sidecar.Bytes != fi.Size() {
		t.Errorf("sidecar.Bytes = %d, want %d", sidecar.Bytes, fi.Size())
	}

	assertNoPartialFiles(t, attemptDir)

	detail, err := store.GetSession(sessionID, "")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if detail.TotalSegments != 1 {
		t.Fatalf("SessionDetail.TotalSegments = %d, want 1", detail.TotalSegments)
	}
	if len(detail.CameraDetails) != 1 || len(detail.CameraDetails[0].Segments) != 1 {
		t.Fatalf("unexpected camera details: %+v", detail.CameraDetails)
	}
	seg := detail.CameraDetails[0].Segments[0]
	if seg.Sequence != 1 || seg.Partial || seg.Sidecar == nil {
		t.Errorf("unexpected indexed segment: %+v", seg)
	}
}

func TestSupervisorRotatesToSecondSegment(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}

	root := t.TempDir()
	store, err := storage.NewStore(config.StorageConfig{
		RecordingRoot: root,
		ReserveBytes:  1024,
	}, "test-recorder")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	sessionID := "20261225_180500_rotate"
	if err := store.InitSession(sessionID, model.SessionManifest{
		SchemaVersion: model.SchemaVersionManifest,
		SessionID:     sessionID,
		State:         model.SessionActive,
		StartedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatalf("InitSession: %v", err)
	}

	// Continuous synthetic MJPEG stream at ~20 fps.
	srv := startSyntheticMJPEGServer(t, 50*time.Millisecond, 0)

	collector := newReportCollector()
	mediaCfg := config.MediaConfig{
		Profile:               "http-mjpeg-copy-matroska",
		FFmpegPath:            ffmpegPath,
		SegmentTargetDuration: 1 * time.Second,
		ConnectTimeout:        5 * time.Second,
		StopTimeout:           3 * time.Second,
		MaxRetryBackoff:       5 * time.Second,
	}

	sup := NewSupervisor(
		mediaCfg,
		clock.NewSystemClock(),
		model.CameraID("/CameraPublisher/Intake/streams"),
		"Intake_5678",
		store,
		collector.handle,
	)
	t.Cleanup(func() { _ = sup.Close() })

	sup.ApplyDesired(model.DesiredState{
		Generation:  1,
		Record:      true,
		SessionID:   sessionID,
		SelectedURL: srv.URL,
		Profile:     mediaCfg.Profile,
	})

	// Wait for first segment to close due to rotation to segment 2.
	if !collector.waitFor(10*time.Second, func(reps []model.WorkerReport) bool {
		for _, r := range reps {
			if r.Kind == model.WorkerSegmentClosed && r.Segment != nil && r.Segment.Sequence == 1 {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("timed out waiting for segment 1 rotation; reports=%+v", collector.snapshot())
	}

	// Wait until progress is reported after segment 1 closed (showing segment 2 active).
	attemptDir := filepath.Join(root, "sessions", sessionID, "cameras", "Intake_5678", "0001")
	if !collector.waitFor(5*time.Second, func(reps []model.WorkerReport) bool {
		closed1 := false
		for _, r := range reps {
			if r.Kind == model.WorkerSegmentClosed && r.Segment != nil && r.Segment.Sequence == 1 {
				closed1 = true
				continue
			}
			if closed1 && r.Kind == model.WorkerProgress && r.ProgressBytes > 0 {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("timed out waiting for progress on segment 2; reports=%+v", collector.snapshot())
	}

	// Gracefully stop recording.
	sup.ApplyDesired(model.DesiredState{
		Generation: 2,
		Record:     false,
		SessionID:  sessionID,
	})

	if !collector.waitFor(10*time.Second, func(reps []model.WorkerReport) bool {
		for _, r := range reps {
			if r.Kind == model.WorkerExited {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("timed out waiting for WorkerExited after stop; reports=%+v", collector.snapshot())
	}
	_ = sup.Close()

	reports := collector.snapshot()
	firstPacketIdx := -1
	seq1ClosedIdx := -1
	closedBySeq := make(map[uint64]model.SegmentReport)
	for i, r := range reports {
		switch r.Kind {
		case model.WorkerFirstPacket:
			if r.ProgressBytes > 0 && firstPacketIdx == -1 {
				firstPacketIdx = i
			}
		case model.WorkerSegmentClosed:
			if r.Segment != nil {
				closedBySeq[r.Segment.Sequence] = *r.Segment
				if r.Segment.Sequence == 1 && seq1ClosedIdx == -1 {
					seq1ClosedIdx = i
				}
			}
		}
	}

	if firstPacketIdx == -1 {
		t.Errorf("expected WorkerFirstPacket during multi-segment session; reports=%+v", reports)
	} else if seq1ClosedIdx != -1 && firstPacketIdx > seq1ClosedIdx {
		t.Errorf("WorkerFirstPacket (idx %d) arrived after segment 1 closed (idx %d)", firstPacketIdx, seq1ClosedIdx)
	}

	seg1, ok1 := closedBySeq[1]
	if !ok1 {
		t.Fatalf("missing WorkerSegmentClosed for sequence 1; closed=%+v", closedBySeq)
	}
	if seg1.ClosedEvidence != "next segment appeared" {
		t.Errorf("segment 1 ClosedEvidence = %q, want %q", seg1.ClosedEvidence, "next segment appeared")
	}

	if _, ok2 := closedBySeq[2]; !ok2 {
		t.Fatalf("missing WorkerSegmentClosed for sequence 2; closed=%+v", closedBySeq)
	}

	for _, seq := range []uint64{1, 2} {
		mkvName := fmt.Sprintf("%06d.mkv", seq)
		mkvPath := filepath.Join(attemptDir, mkvName)
		assertMatroskaFile(t, mkvPath)

		sidecarPath := filepath.Join(attemptDir, fmt.Sprintf("%06d.segment.json", seq))
		sc := readSidecar(t, sidecarPath)
		if sc.Sequence != seq {
			t.Errorf("sidecar %s Sequence = %d, want %d", sidecarPath, sc.Sequence, seq)
		}
		if sc.RelativeMediaFile != mkvName {
			t.Errorf("sidecar %s RelativeMediaFile = %q, want %q", sidecarPath, sc.RelativeMediaFile, mkvName)
		}
		if sc.Bytes <= 0 {
			t.Errorf("sidecar %s Bytes = %d, want > 0", sidecarPath, sc.Bytes)
		}
	}

	assertNoPartialFiles(t, attemptDir)
}
