package recorder

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
	"github.com/FRC-2064/Bromeliad/internal/storage"
)

type ReportCallback func(model.WorkerReport)

// Supervisor oversees the lifecycle of FFmpeg child processes for a single camera.
type Supervisor struct {
	cfg         config.MediaConfig
	clk         clock.Clock
	cameraID    model.CameraID
	safeDirName string
	store       *storage.Store
	onReport    ReportCallback
	desiredChan chan model.DesiredState
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	mu          sync.Mutex
	closed      bool
}

func NewSupervisor(
	cfg config.MediaConfig,
	clk clock.Clock,
	cameraID model.CameraID,
	safeDirName string,
	store *storage.Store,
	onReport ReportCallback,
) *Supervisor {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Supervisor{
		cfg:         cfg,
		clk:         clk,
		cameraID:    cameraID,
		safeDirName: safeDirName,
		store:       store,
		onReport:    onReport,
		desiredChan: make(chan model.DesiredState, 8),
		ctx:         ctx,
		cancel:      cancel,
	}
	s.wg.Add(1)
	go s.loop()
	return s
}

// ApplyDesired dispatches a new desired recording state to the supervisor mailbox.
func (s *Supervisor) ApplyDesired(d model.DesiredState) {
	select {
	case s.desiredChan <- d:
	default:
		// Drain oldest and replace with latest (replaceable mailbox pattern)
		select {
		case <-s.desiredChan:
		default:
		}
		s.desiredChan <- d
	}
}

func (s *Supervisor) loop() {
	defer s.wg.Done()

	var currentDesired model.DesiredState
	var childCancel context.CancelFunc
	var childDone chan struct{}
	var childProcess *os.Process
	var attemptID uint64
	backoff := 1 * time.Second

	for {
		select {
		case <-s.ctx.Done():
			if childCancel != nil {
				s.stopChild(childProcess, childCancel, childDone)
			}
			return
		case nextDesired := <-s.desiredChan:
			// Check if identical desired state
			if nextDesired.Record == currentDesired.Record &&
				nextDesired.Generation == currentDesired.Generation &&
				nextDesired.SelectedURL == currentDesired.SelectedURL &&
				nextDesired.SessionID == currentDesired.SessionID {
				continue
			}

			// If recording is desired to stop or target changed while running
			if childDone != nil {
				s.stopChild(childProcess, childCancel, childDone)
				childCancel = nil
				childDone = nil
				childProcess = nil
			}

			currentDesired = nextDesired
			backoff = 1 * time.Second

			if currentDesired.Record && currentDesired.SelectedURL != "" && currentDesired.SessionID != "" {
				attemptID++
				childCancel, childDone, childProcess = s.spawnAttempt(currentDesired, attemptID)
			}
		case <-childDone:
			// Child exited
			childCancel = nil
			childDone = nil
			childProcess = nil

			if currentDesired.Record {
				// Retry with bounded backoff
				timer := s.clk.NewTimer(backoff)
				select {
				case <-s.ctx.Done():
					timer.Stop()
					return
				case nextDesired := <-s.desiredChan:
					timer.Stop()
					currentDesired = nextDesired
					if currentDesired.Record && currentDesired.SelectedURL != "" && currentDesired.SessionID != "" {
						attemptID++
						childCancel, childDone, childProcess = s.spawnAttempt(currentDesired, attemptID)
					}
					continue
				case <-timer.C():
					backoff = min(backoff*2, s.cfg.MaxRetryBackoff)
					attemptID++
					childCancel, childDone, childProcess = s.spawnAttempt(currentDesired, attemptID)
				}
			}
		}
	}
}

func (s *Supervisor) spawnAttempt(
	d model.DesiredState,
	attemptID uint64,
) (context.CancelFunc, chan struct{}, *os.Process) {
	childCtx, childCancel := context.WithCancel(s.ctx)
	done := make(chan struct{})

	attemptDir, err := s.store.InitCameraAttempt(d.SessionID, s.safeDirName, attemptID)
	if err != nil {
		s.report(model.WorkerReport{
			Kind:       model.WorkerExited,
			Generation: d.Generation,
			SessionID:  d.SessionID,
			CameraID:   s.cameraID,
			AttemptID:  attemptID,
			At:         s.clk.Now(),
			Error:      err,
			ExitCode:   -1,
		})
		close(done)
		return childCancel, done, nil
	}

	args := BuildFFmpegArgs(d.SelectedURL, attemptDir, s.cfg.SegmentTargetDuration, s.cfg)
	cmd := exec.CommandContext(childCtx, s.cfg.FFmpegPath, args...)

	// Open log file for stderr
	logPath := filepath.Join(attemptDir, fmt.Sprintf("ffmpeg.%04d.log", attemptID))
	logFile, _ := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if logFile != nil {
		cmd.Stderr = logFile
	}

	s.report(model.WorkerReport{
		Kind:       model.WorkerStarted,
		Generation: d.Generation,
		SessionID:  d.SessionID,
		CameraID:   s.cameraID,
		AttemptID:  attemptID,
		At:         s.clk.Now(),
	})

	if err := cmd.Start(); err != nil {
		if logFile != nil {
			_ = logFile.Close()
		}
		s.report(model.WorkerReport{
			Kind:       model.WorkerExited,
			Generation: d.Generation,
			SessionID:  d.SessionID,
			CameraID:   s.cameraID,
			AttemptID:  attemptID,
			At:         s.clk.Now(),
			Error:      err,
			ExitCode:   -1,
		})
		close(done)
		return childCancel, done, nil
	}

	process := cmd.Process

	// Monitor worker in background
	go func() {
		defer close(done)
		defer func() {
			if logFile != nil {
				_ = logFile.Close()
			}
		}()

		// Progress poller
		pollTicker := s.clk.NewTicker(500 * time.Millisecond)
		defer pollTicker.Stop()

		var firstPacketSeen bool
		currentSeq := firstSegmentSequence

		commitRotated := func() {
			for {
				nextPartial := filepath.Join(attemptDir, fmt.Sprintf("%06d.partial.mkv", currentSeq+1))
				if _, err := os.Stat(nextPartial); err != nil {
					break
				}
				// Finalize currentSeq segment!
				partialFile := filepath.Join(attemptDir, fmt.Sprintf("%06d.partial.mkv", currentSeq))
				var segBytes int64
				if fi, err := os.Stat(partialFile); err == nil {
					segBytes = fi.Size()
				}
				now := s.clk.Now()
				sidecar := model.SegmentSidecar{
					SchemaVersion:     model.SchemaVersionManifest,
					SessionID:         d.SessionID,
					CameraID:          s.cameraID,
					DisplayName:       string(s.cameraID),
					AttemptID:         attemptID,
					Generation:        d.Generation,
					Sequence:          currentSeq,
					Profile:           d.Profile,
					SourceEndpoint:    d.SelectedURL,
					RelativeMediaFile: fmt.Sprintf("%06d.mkv", currentSeq),
					LocalStartTime:    now.Add(-s.cfg.SegmentTargetDuration),
					LocalEndTime:      now,
					Bytes:             segBytes,
					ClosedEvidence:    "next segment appeared",
				}
				_ = s.store.CommitSegment(d.SessionID, s.safeDirName, attemptID, currentSeq, sidecar)
				s.report(model.WorkerReport{
					Kind:       model.WorkerSegmentClosed,
					Generation: d.Generation,
					SessionID:  d.SessionID,
					CameraID:   s.cameraID,
					AttemptID:  attemptID,
					At:         now,
					Segment: &model.SegmentReport{
						Sequence:       currentSeq,
						RelativePath:   fmt.Sprintf("%06d.mkv", currentSeq),
						Bytes:          segBytes,
						Duration:       s.cfg.SegmentTargetDuration,
						ClosedEvidence: "next segment appeared",
					},
				})
				currentSeq++
			}
		}

		exitChan := make(chan error, 1)
		go func() {
			exitChan <- cmd.Wait()
		}()

		for {
			select {
			case <-pollTicker.C():
				// Check for segment files in attemptDir
				partialFile := filepath.Join(attemptDir, fmt.Sprintf("%06d.partial.mkv", currentSeq))
				if fi, err := os.Stat(partialFile); err == nil && fi.Size() > 0 {
					if !firstPacketSeen {
						firstPacketSeen = true
						s.report(model.WorkerReport{
							Kind:          model.WorkerFirstPacket,
							Generation:    d.Generation,
							SessionID:     d.SessionID,
							CameraID:      s.cameraID,
							AttemptID:     attemptID,
							At:            s.clk.Now(),
							ProgressBytes: fi.Size(),
						})
					} else {
						s.report(model.WorkerReport{
							Kind:          model.WorkerProgress,
							Generation:    d.Generation,
							SessionID:     d.SessionID,
							CameraID:      s.cameraID,
							AttemptID:     attemptID,
							At:            s.clk.Now(),
							ProgressBytes: fi.Size(),
						})
					}
				}

				// Check if next partial exists (meaning currentSeq finished rotating)
				commitRotated()
			case waitErr := <-exitChan:
				exitCode := 0
				if waitErr != nil {
					if exitError, ok := waitErr.(*exec.ExitError); ok {
						exitCode = exitError.ExitCode()
					} else {
						exitCode = -1
					}
				}

				// If FFmpeg wrote data and exited before the first poll tick, report first packet.
				if !firstPacketSeen {
					partialFile := filepath.Join(attemptDir, fmt.Sprintf("%06d.partial.mkv", currentSeq))
					if fi, err := os.Stat(partialFile); err == nil && fi.Size() > 0 {
						firstPacketSeen = true
						s.report(model.WorkerReport{
							Kind:          model.WorkerFirstPacket,
							Generation:    d.Generation,
							SessionID:     d.SessionID,
							CameraID:      s.cameraID,
							AttemptID:     attemptID,
							At:            s.clk.Now(),
							ProgressBytes: fi.Size(),
						})
					}
				}

				// Finalize any segments that rotated after the last poll tick.
				commitRotated()

				// If partial file exists on exit, commit it as final segment
				partialFile := filepath.Join(attemptDir, fmt.Sprintf("%06d.partial.mkv", currentSeq))
				if fi, err := os.Stat(partialFile); err == nil && fi.Size() > 0 {
					now := s.clk.Now()
					sidecar := model.SegmentSidecar{
						SchemaVersion:     model.SchemaVersionManifest,
						SessionID:         d.SessionID,
						CameraID:          s.cameraID,
						DisplayName:       string(s.cameraID),
						AttemptID:         attemptID,
						Generation:        d.Generation,
						Sequence:          currentSeq,
						Profile:           d.Profile,
						SourceEndpoint:    d.SelectedURL,
						RelativeMediaFile: fmt.Sprintf("%06d.mkv", currentSeq),
						LocalStartTime:    now,
						LocalEndTime:      now,
						Bytes:             fi.Size(),
						ExitReason:        fmt.Sprintf("exit code %d", exitCode),
						ClosedEvidence:    "process exited",
					}
					_ = s.store.CommitSegment(d.SessionID, s.safeDirName, attemptID, currentSeq, sidecar)
					s.report(model.WorkerReport{
						Kind:       model.WorkerSegmentClosed,
						Generation: d.Generation,
						SessionID:  d.SessionID,
						CameraID:   s.cameraID,
						AttemptID:  attemptID,
						At:         now,
						Segment: &model.SegmentReport{
							Sequence:       currentSeq,
							RelativePath:   fmt.Sprintf("%06d.mkv", currentSeq),
							Bytes:          fi.Size(),
							ClosedEvidence: "process exited",
						},
					})
				}

				s.report(model.WorkerReport{
					Kind:       model.WorkerExited,
					Generation: d.Generation,
					SessionID:  d.SessionID,
					CameraID:   s.cameraID,
					AttemptID:  attemptID,
					At:         s.clk.Now(),
					Error:      waitErr,
					ExitCode:   exitCode,
				})
				return
			}
		}
	}()

	return childCancel, done, process
}

func (s *Supervisor) stopChild(
	proc *os.Process,
	cancel context.CancelFunc,
	done chan struct{},
) {
	if proc == nil {
		cancel()
		return
	}

	// 1. Signal SIGINT for graceful shutdown
	_ = proc.Signal(syscall.SIGINT)

	// 2. Wait up to StopTimeout
	stopTimer := s.clk.NewTimer(s.cfg.StopTimeout)
	defer stopTimer.Stop()

	select {
	case <-done:
		return
	case <-stopTimer.C():
		// 3. Escalate to SIGKILL
		_ = proc.Kill()
		cancel()
		<-done
	}
}

func (s *Supervisor) report(r model.WorkerReport) {
	if s.onReport != nil {
		s.onReport(r)
	}
}

// Close permanently stops the supervisor and any running child process.
func (s *Supervisor) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.cancel()
	s.mu.Unlock()

	s.wg.Wait()
	return nil
}
