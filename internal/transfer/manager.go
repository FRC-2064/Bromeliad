package transfer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/riologs"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

// JobState describes the lifecycle of a Pit PC transfer or transcode job.
type JobState string

const (
	JobQueued    JobState = "queued"
	JobRunning   JobState = "running"
	JobCompleted JobState = "completed"
	JobFailed    JobState = "failed"
	JobCancelled JobState = "cancelled"
)

// JobKind identifies what kind of work a transfer job performs.
type JobKind string

const (
	JobKindSession   JobKind = "session"
	JobKindRoboRIO   JobKind = "roborio-logs"
	JobKindSyncAll   JobKind = "sync-all"
	JobKindTranscode JobKind = "transcode-mp4"
)

// Job represents a single transfer or MP4 conversion task tracked by the Pit PC UI.
type Job struct {
	ID          string     `json:"id"`
	Kind        JobKind    `json:"kind"`
	Title       string     `json:"title"`
	SessionID   string     `json:"session_id,omitempty"`
	State       JobState   `json:"state"`
	FilesDone   int        `json:"files_done"`
	FilesTotal  int        `json:"files_total"`
	BytesDone   int64      `json:"bytes_done"`
	BytesTotal  int64      `json:"bytes_total"`
	BytesPerSec int64      `json:"bytes_per_sec"`
	CurrentFile string     `json:"current_file,omitempty"`
	LocalPath   string     `json:"local_path,omitempty"`
	Error       string     `json:"error,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
}

type managedJob struct {
	job    Job
	cancel context.CancelFunc
	run    func(ctx context.Context) error
}

// Manager coordinates Pit PC footage transfers, roboRIO SFTP log collection, and optional MP4 transcoding.
type Manager struct {
	mu          sync.RWMutex
	cfg         config.PitConfig
	rio         riologs.Provider
	httpClient  *http.Client
	index       *indexStore
	jobs        map[string]*managedJob
	jobOrder    []string
	workChan    chan string
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	subMu       sync.Mutex
	subs        map[uint64]chan []Job
	nextSubID   uint64
	ffmpegAvail bool
}

// NewManager initializes a Pit PC transfer manager with bounded worker concurrency.
func NewManager(cfg config.PitConfig, rio riologs.Provider) *Manager {
	if rio == nil {
		rio = riologs.NewSFTPProvider()
	}
	_, ffmpegErr := exec.LookPath("ffmpeg")
	ctx, cancel := context.WithCancel(context.Background())

	m := &Manager{
		cfg: cfg,
		rio: rio,
		httpClient: &http.Client{
			Timeout: 0, // Streaming large video segments; governed by request context
		},
		index:       newIndexStore(cfg.DestDir),
		jobs:        make(map[string]*managedJob),
		workChan:    make(chan string, 128),
		ctx:         ctx,
		cancel:      cancel,
		subs:        make(map[uint64]chan []Job),
		ffmpegAvail: ffmpegErr == nil,
	}

	// 2 parallel workers saturate Ethernet without thrashing coprocessor storage.
	for range 2 {
		m.wg.Add(1)
		go m.worker()
	}
	return m
}

// Close cancels in-flight transfers and waits for worker goroutines to exit.
func (m *Manager) Close() {
	m.cancel()
	m.wg.Wait()
}

// UpdateConfig updates the active PitConfig and reloads the local destination index if DestDir changed.
func (m *Manager) UpdateConfig(cfg config.PitConfig) error {
	norm, err := config.NormalizePitConfig(cfg)
	if err != nil {
		return err
	}
	m.mu.Lock()
	destChanged := norm.DestDir != m.cfg.DestDir
	m.cfg = norm
	m.mu.Unlock()

	if destChanged {
		return m.index.reload(norm.DestDir)
	}
	return nil
}

// Config returns the current PitConfig snapshot.
func (m *Manager) Config() config.PitConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

// FFmpegAvailable reports whether ffmpeg is available on the Pit PC for MP4 conversion.
func (m *Manager) FFmpegAvailable() bool {
	return m.ffmpegAvail
}

// SyncState returns the local Pit PC sync index and disk headroom snapshot.
func (m *Manager) SyncState() SyncStateSnapshot {
	return m.index.snapshot(m.ffmpegAvail)
}

// ListJobs returns recent jobs sorted newest-first.
func (m *Manager) ListJobs() []Job {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Job, 0, len(m.jobOrder))
	for i := len(m.jobOrder) - 1; i >= 0; i-- {
		if mj, ok := m.jobs[m.jobOrder[i]]; ok {
			out = append(out, mj.job)
		}
	}
	return out
}

// Subscribe streams job queue snapshots whenever progress or job state changes.
func (m *Manager) Subscribe() (<-chan []Job, func()) {
	m.subMu.Lock()
	m.nextSubID++
	id := m.nextSubID
	ch := make(chan []Job, 16)
	m.subs[id] = ch
	m.subMu.Unlock()

	return ch, func() {
		m.subMu.Lock()
		if c, ok := m.subs[id]; ok {
			delete(m.subs, id)
			close(c)
		}
		m.subMu.Unlock()
	}
}

func (m *Manager) broadcast() {
	snap := m.ListJobs()
	m.subMu.Lock()
	subs := make([]chan []Job, 0, len(m.subs))
	for _, ch := range m.subs {
		subs = append(subs, ch)
	}
	m.subMu.Unlock()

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

func (m *Manager) enqueue(kind JobKind, title, sessionID string, fn func(ctx context.Context, id string) error) Job {
	id := newJobID()
	jobCtx, jobCancel := context.WithCancel(m.ctx)
	j := Job{
		ID:        id,
		Kind:      kind,
		Title:     title,
		SessionID: sessionID,
		State:     JobQueued,
		CreatedAt: time.Now().UTC(),
	}

	mj := &managedJob{
		job:    j,
		cancel: jobCancel,
		run: func(ctx context.Context) error {
			defer jobCancel()
			return fn(jobCtx, id)
		},
	}

	m.mu.Lock()
	m.jobs[id] = mj
	m.jobOrder = append(m.jobOrder, id)
	// Keep at most 100 historical jobs in memory
	if len(m.jobOrder) > 100 {
		evict := m.jobOrder[0]
		if old, ok := m.jobs[evict]; ok && (old.job.State == JobCompleted || old.job.State == JobFailed || old.job.State == JobCancelled) {
			delete(m.jobs, evict)
			m.jobOrder = m.jobOrder[1:]
		}
	}
	m.mu.Unlock()

	m.broadcast()
	m.workChan <- id
	return j
}

func (m *Manager) worker() {
	defer m.wg.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case id := <-m.workChan:
			m.runJob(id)
		}
	}
}

func (m *Manager) runJob(id string) {
	m.mu.Lock()
	mj, ok := m.jobs[id]
	if !ok || mj.job.State == JobCancelled {
		m.mu.Unlock()
		return
	}
	now := time.Now().UTC()
	mj.job.State = JobRunning
	mj.job.StartedAt = &now
	runFn := mj.run
	m.mu.Unlock()
	m.broadcast()

	err := runFn(m.ctx)

	end := time.Now().UTC()
	m.mu.Lock()
	if cur, ok := m.jobs[id]; ok {
		cur.job.EndedAt = &end
		cur.job.BytesPerSec = 0
		if errors.Is(err, context.Canceled) || cur.job.State == JobCancelled {
			cur.job.State = JobCancelled
			if cur.job.Error == "" {
				cur.job.Error = "cancelled"
			}
		} else if err != nil {
			cur.job.State = JobFailed
			cur.job.Error = err.Error()
		} else {
			cur.job.State = JobCompleted
			cur.job.CurrentFile = ""
		}
	}
	m.mu.Unlock()
	m.broadcast()
}

// CancelJob cancels a queued or running job by ID.
func (m *Manager) CancelJob(id string) bool {
	m.mu.Lock()
	mj, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return false
	}
	if mj.job.State == JobQueued || mj.job.State == JobRunning {
		mj.job.State = JobCancelled
		mj.job.Error = "cancelled by user"
		now := time.Now().UTC()
		mj.job.EndedAt = &now
		if mj.cancel != nil {
			mj.cancel()
		}
		m.mu.Unlock()
		m.broadcast()
		return true
	}
	m.mu.Unlock()
	return false
}

func (m *Manager) updateJob(id string, fn func(j *Job)) {
	m.mu.Lock()
	if mj, ok := m.jobs[id]; ok {
		fn(&mj.job)
	}
	m.mu.Unlock()
	m.broadcast()
}

// QueueSessionSync queues a Pit PC download of all footage segments and Bromeliad logs for one session.
func (m *Manager) QueueSessionSync(sessionID string) Job {
	return m.enqueue(JobKindSession, fmt.Sprintf("Sync session %s", sessionID), sessionID, func(ctx context.Context, jobID string) error {
		return m.syncSession(ctx, jobID, sessionID)
	})
}

// QueueRoboRIOLogSync queues SFTP transfers of specific roboRIO log paths (or all unsynced logs if empty).
func (m *Manager) QueueRoboRIOLogSync(remotePaths []string) Job {
	title := "Sync all roboRIO logs"
	if len(remotePaths) == 1 {
		title = fmt.Sprintf("Sync log %s", filepath.Base(remotePaths[0]))
	} else if len(remotePaths) > 1 {
		title = fmt.Sprintf("Sync %d roboRIO logs", len(remotePaths))
	}
	return m.enqueue(JobKindRoboRIO, title, "", func(ctx context.Context, jobID string) error {
		return m.syncRoboRIOLogs(ctx, jobID, remotePaths)
	})
}

// QueueSyncAll transfers all new finalized footage sessions and all new roboRIO logs in one job.
func (m *Manager) QueueSyncAll() Job {
	return m.enqueue(JobKindSyncAll, "Sync all new footage & robot logs", "", func(ctx context.Context, jobID string) error {
		cfg := m.Config()
		var errs []string

		// 1. Sync new footage sessions from coprocessor
		sessions, err := m.fetchCoprocessorSessions(ctx, cfg.CoprocessorURL)
		if err != nil {
			errs = append(errs, fmt.Sprintf("coprocessor: %v", err))
		} else {
			for _, sess := range sessions {
				if sess.Active {
					continue // Never transfer a still-recording session automatically
				}
				if err := m.syncSession(ctx, jobID, sess.SessionID); err != nil {
					if errors.Is(err, context.Canceled) {
						return err
					}
					errs = append(errs, fmt.Sprintf("session %s: %v", sess.SessionID, err))
				}
			}
		}

		// 2. Sync new roboRIO logs (best-effort if roboRIO is reachable)
		if err := m.syncRoboRIOLogs(ctx, jobID, nil); err != nil {
			if errors.Is(err, context.Canceled) {
				return err
			}
			errs = append(errs, fmt.Sprintf("roborio: %v", err))
		}

		if len(errs) > 0 {
			return errors.New(strings.Join(errs, "; "))
		}
		return nil
	})
}

// QueueTranscodeMP4 converts all synced .mkv files in a session to H.264 .mp4 on the Pit PC.
func (m *Manager) QueueTranscodeMP4(sessionID string) (Job, error) {
	if !m.ffmpegAvail {
		return Job{}, errors.New("ffmpeg is not installed on this Pit PC")
	}
	if _, ok := m.index.getSession(sessionID); !ok {
		return Job{}, fmt.Errorf("session %q must be synced to the Pit PC before MP4 conversion", sessionID)
	}
	job := m.enqueue(JobKindTranscode, fmt.Sprintf("Convert %s to MP4", sessionID), sessionID, func(ctx context.Context, jobID string) error {
		return m.transcodeSessionMP4(ctx, jobID, sessionID)
	})
	return job, nil
}

func (m *Manager) syncSession(ctx context.Context, jobID, sessionID string) error {
	cfg := m.Config()
	detail, err := m.fetchCoprocessorSessionDetail(ctx, cfg.CoprocessorURL, sessionID)
	if err != nil {
		return err
	}

	destSessionDir := sessionDestDir(cfg, detail.SessionSummary)
	if err := os.MkdirAll(destSessionDir, 0755); err != nil {
		return err
	}

	type fileTask struct {
		relPath  string
		destPath string
		bytes    int64
	}
	var tasks []fileTask

	// Footage segments
	for _, cam := range detail.CameraDetails {
		camFolder := sanitizeSegment(cam.DisplayName)
		if camFolder == "" {
			camFolder = sanitizeSegment(cam.SafeDirName)
		}
		for _, seg := range cam.Segments {
			name := fmt.Sprintf("a%04d_%s", seg.AttemptID, seg.FileName)
			destPath := filepath.Join(destSessionDir, "footage", camFolder, name)
			tasks = append(tasks, fileTask{
				relPath:  seg.RelativePath,
				destPath: destPath,
				bytes:    seg.Bytes,
			})
		}
	}

	// Session logs & manifest
	for _, lf := range detail.Logs {
		var destPath string
		if lf.RelativePath == "session.json" {
			destPath = filepath.Join(destSessionDir, "session.json")
		} else {
			destPath = filepath.Join(destSessionDir, "logs", "bromeliad", filepath.FromSlash(lf.RelativePath))
		}
		tasks = append(tasks, fileTask{
			relPath:  lf.RelativePath,
			destPath: destPath,
			bytes:    lf.Bytes,
		})
	}

	var totalBytes int64
	for _, t := range tasks {
		totalBytes += t.bytes
	}
	m.updateJob(jobID, func(j *Job) {
		if j.Kind == JobKindSession {
			j.Title = fmt.Sprintf("Sync %s", friendlySessionTitle(detail.SessionSummary))
			j.FilesTotal = len(tasks)
			j.BytesTotal = totalBytes
		} else {
			j.FilesTotal += len(tasks)
			j.BytesTotal += totalBytes
		}
		j.LocalPath = destSessionDir
	})

	for _, t := range tasks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if m.index.hasMatchingSessionFile(sessionID, t.relPath, t.bytes) {
			m.updateJob(jobID, func(j *Job) {
				j.FilesDone++
				j.BytesDone += t.bytes
			})
			continue
		}

		m.updateJob(jobID, func(j *Job) {
			j.CurrentFile = t.relPath
		})

		n, sum, err := m.downloadCoprocessorFile(ctx, jobID, cfg.CoprocessorURL, sessionID, t.relPath, t.destPath, cfg.VerifyChecksums)
		if err != nil {
			return err
		}
		if err := m.index.recordSessionFile(sessionID, detail.MatchLabel, destSessionDir, t.relPath, SyncedFileRecord{
			LocalPath: t.destPath,
			Bytes:     n,
			SHA256:    sum,
			SyncedAt:  time.Now().UTC(),
		}); err != nil {
			return err
		}
		m.updateJob(jobID, func(j *Job) {
			j.FilesDone++
		})
	}

	// Optionally trigger Pit PC MP4 conversion if enabled and ffmpeg is installed.
	if cfg.AutoTranscodeMP4 && m.ffmpegAvail {
		_, _ = m.QueueTranscodeMP4(sessionID)
	}
	return nil
}

func (m *Manager) syncRoboRIOLogs(ctx context.Context, jobID string, filterPaths []string) error {
	cfg := m.Config()
	target := riologs.Target{
		Host:     cfg.RoboRIOHost,
		Port:     cfg.RoboRIOPort,
		User:     cfg.RoboRIOUser,
		Password: cfg.RoboRIOPassword,
		LogPaths: cfg.RoboRIOLogPaths,
	}

	allLogs, err := m.rio.ListLogs(ctx, target)
	if err != nil {
		return err
	}

	var selected []riologs.RemoteLog
	if len(filterPaths) == 0 {
		selected = allLogs
	} else {
		want := make(map[string]struct{}, len(filterPaths))
		for _, p := range filterPaths {
			want[p] = struct{}{}
		}
		for _, l := range allLogs {
			if _, ok := want[l.Path]; ok {
				selected = append(selected, l)
			}
		}
	}

	var totalBytes int64
	for _, l := range selected {
		totalBytes += l.Bytes
	}
	logsRoot := filepath.Join(cfg.DestDir, "roborio-logs")
	m.updateJob(jobID, func(j *Job) {
		j.FilesTotal += len(selected)
		j.BytesTotal += totalBytes
		if j.LocalPath == "" {
			j.LocalPath = logsRoot
		}
	})

	for _, l := range selected {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if m.index.hasMatchingRoboRIOLog(l) {
			m.updateJob(jobID, func(j *Job) {
				j.FilesDone++
				j.BytesDone += l.Bytes
			})
			continue
		}

		m.updateJob(jobID, func(j *Job) {
			j.CurrentFile = l.Path
		})

		relSub := strings.TrimPrefix(l.Path, "/")
		destPath := filepath.Join(logsRoot, filepath.FromSlash(relSub))
		rc, _, err := m.rio.OpenLog(ctx, target, l.Path)
		if err != nil {
			return fmt.Errorf("open %s: %w", l.Path, err)
		}
		n, sum, writeErr := m.writeStreamAtomic(ctx, jobID, rc, destPath, cfg.VerifyChecksums)
		_ = rc.Close()
		if writeErr != nil {
			return fmt.Errorf("download %s: %w", l.Path, writeErr)
		}

		if err := m.index.recordRoboRIOLog(l.Path, SyncedFileRecord{
			LocalPath: destPath,
			Bytes:     n,
			ModTime:   l.ModTime,
			SHA256:    sum,
			SyncedAt:  time.Now().UTC(),
		}); err != nil {
			return err
		}

		m.updateJob(jobID, func(j *Job) {
			j.FilesDone++
		})
	}

	return nil
}

func (m *Manager) transcodeSessionMP4(ctx context.Context, jobID, sessionID string) error {
	sess, ok := m.index.getSession(sessionID)
	if !ok {
		return fmt.Errorf("session %q not found in local Pit PC index", sessionID)
	}

	var mkvs []string
	for rel, rec := range sess.Files {
		if strings.HasSuffix(strings.ToLower(rel), ".mkv") {
			if _, err := os.Stat(rec.LocalPath); err == nil {
				mkvs = append(mkvs, rec.LocalPath)
			}
		}
	}
	sort.Strings(mkvs)

	m.updateJob(jobID, func(j *Job) {
		j.FilesTotal = len(mkvs)
		j.LocalPath = filepath.Join(sess.LocalDir, "mp4")
	})

	for _, src := range mkvs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		camDir := filepath.Base(filepath.Dir(src))
		base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src)) + ".mp4"
		outDir := filepath.Join(sess.LocalDir, "mp4", camDir)
		if err := os.MkdirAll(outDir, 0755); err != nil {
			return err
		}
		outPath := filepath.Join(outDir, base)
		if fi, err := os.Stat(outPath); err == nil && fi.Size() > 0 {
			_ = m.index.recordSessionMP4(sessionID, outPath)
			m.updateJob(jobID, func(j *Job) {
				j.FilesDone++
			})
			continue
		}

		m.updateJob(jobID, func(j *Job) {
			j.CurrentFile = filepath.Join(camDir, base)
		})

		tmpOut := outPath + ".part.mp4"
		_ = os.Remove(tmpOut)
		cmd := exec.CommandContext(ctx, "ffmpeg",
			"-y",
			"-i", src,
			"-map", "0:v:0",
			"-an",
			"-c:v", "libx264",
			"-preset", "medium",
			"-crf", "20",
			"-pix_fmt", "yuv420p",
			"-movflags", "+faststart",
			tmpOut,
		)
		if output, err := cmd.CombinedOutput(); err != nil {
			_ = os.Remove(tmpOut)
			return fmt.Errorf("ffmpeg failed on %s: %w (%s)", filepath.Base(src), err, tailString(string(output), 300))
		}
		if err := os.Rename(tmpOut, outPath); err != nil {
			_ = os.Remove(tmpOut)
			return err
		}
		_ = m.index.recordSessionMP4(sessionID, outPath)
		m.updateJob(jobID, func(j *Job) {
			j.FilesDone++
		})
	}
	return nil
}

func (m *Manager) fetchCoprocessorSessions(ctx context.Context, baseURL string) ([]storage.SessionSummary, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/sessions", nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d listing sessions", resp.StatusCode)
	}
	var payload struct {
		Sessions []storage.SessionSummary `json:"sessions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	return payload.Sessions, nil
}

func (m *Manager) fetchCoprocessorSessionDetail(ctx context.Context, baseURL, sessionID string) (*storage.SessionDetail, error) {
	endpoint := fmt.Sprintf("%s/api/sessions/%s", baseURL, url.PathEscape(sessionID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d fetching session %s", resp.StatusCode, sessionID)
	}
	var detail storage.SessionDetail
	if err := json.NewDecoder(resp.Body).Decode(&detail); err != nil {
		return nil, err
	}
	return &detail, nil
}

func (m *Manager) downloadCoprocessorFile(
	ctx context.Context,
	jobID, baseURL, sessionID, relPath, destPath string,
	computeHash bool,
) (int64, string, error) {
	parts := strings.Split(relPath, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	endpoint := fmt.Sprintf("%s/api/sessions/%s/files/%s", baseURL, url.PathEscape(sessionID), strings.Join(parts, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, relPath)
	}
	return m.writeStreamAtomic(ctx, jobID, resp.Body, destPath, computeHash)
}

func (m *Manager) writeStreamAtomic(
	ctx context.Context,
	jobID string,
	src io.Reader,
	destPath string,
	computeHash bool,
) (int64, string, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return 0, "", err
	}
	tmpPath := destPath + ".part"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return 0, "", err
	}

	var hashWriter io.Writer = f
	hasher := sha256.New()
	if computeHash {
		hashWriter = io.MultiWriter(f, hasher)
	}

	buf := make([]byte, 256*1024)
	var written int64
	var sinceLast int64
	lastTick := time.Now()

	for {
		if ctx.Err() != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return written, "", ctx.Err()
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			wn, werr := hashWriter.Write(buf[:n])
			written += int64(wn)
			sinceLast += int64(wn)
			if werr != nil {
				_ = f.Close()
				_ = os.Remove(tmpPath)
				return written, "", werr
			}
			now := time.Now()
			if dt := now.Sub(lastTick); dt >= 200*time.Millisecond {
				delta := sinceLast
				rate := int64(float64(delta) / dt.Seconds())
				sinceLast = 0
				lastTick = now
				m.updateJob(jobID, func(j *Job) {
					j.BytesDone += delta
					j.BytesPerSec = rate
				})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return written, "", rerr
		}
	}

	if sinceLast > 0 {
		delta := sinceLast
		m.updateJob(jobID, func(j *Job) {
			j.BytesDone += delta
		})
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return written, "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return written, "", err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return written, "", err
	}

	sum := ""
	if computeHash {
		sum = hex.EncodeToString(hasher.Sum(nil))
	}
	return written, sum, nil
}

var unsafePathChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func sanitizeSegment(s string) string {
	s = strings.TrimSpace(s)
	s = unsafePathChars.ReplaceAllString(s, "_")
	s = strings.Trim(s, "._-")
	return s
}

func sessionDestDir(cfg config.PitConfig, s storage.SessionSummary) string {
	if cfg.FolderLayout == "session-id" {
		return filepath.Join(cfg.DestDir, "sessions", sanitizeSegment(s.SessionID))
	}
	eventDir := sanitizeSegment(s.EventName)
	if eventDir == "" {
		eventDir = "Practice"
	}
	folder := sanitizeSegment(s.SessionID)
	if s.MatchLabel != "" && s.MatchLabel != "Unidentified" {
		folder = fmt.Sprintf("%s_%s", sanitizeSegment(s.MatchLabel), sanitizeSegment(s.SessionID))
	}
	return filepath.Join(cfg.DestDir, eventDir, folder)
}

func friendlySessionTitle(s storage.SessionSummary) string {
	if s.MatchLabel != "" && s.MatchLabel != "Unidentified" {
		if s.EventName != "" {
			return fmt.Sprintf("%s · %s", s.EventName, strings.ReplaceAll(s.MatchLabel, "_", " "))
		}
		return strings.ReplaceAll(s.MatchLabel, "_", " ")
	}
	return s.SessionID
}

func newJobID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func tailString(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}
