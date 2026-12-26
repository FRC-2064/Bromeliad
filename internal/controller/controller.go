package controller

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
)

type EffectKind uint8

const (
	EffectStartSession EffectKind = iota
	EffectFinalizeSession
	EffectApplyCameraDesired
	EffectNotifyStatus
)

// Effect represents an action for an outer effect runner to execute.
type Effect struct {
	Kind         EffectKind
	SessionID    string
	MatchMeta    model.MatchMetadata
	StopReason   string
	ErrorCount   uint64
	DesiredState model.DesiredState
	Status       model.ServiceStatus
}

type cameraRecord struct {
	stopPending      bool
	candidateSet     model.CameraCandidateSet
	state            model.CameraState
	health           model.CaptureHealth
	generation       uint64
	attemptID        uint64
	capturedProgress bool // has reported progress in current session
	lastProgressAt   time.Time
	totalSegments    uint64
	totalBytes       int64
	totalFrames      int64
	lastError        string
}

// Reducer is a deterministic state machine managing sessions and cameras.
type Reducer struct {
	pendingFinalize  Effect
	cfg              config.Config
	clk              clock.Clock
	bootID           string
	sequence         uint64
	mode             model.Mode
	control          model.ControlKnowledge
	meta             model.MatchMetadata
	disk             model.DiskStatus
	sessionState     model.SessionState
	sessionID        string
	sessionStartTime time.Time
	generation       uint64
	lingerActive     bool
	lingerExpired    bool
	lingerDeadline   time.Time
	unknownActive    bool
	unknownExpired   bool
	unknownDeadline  time.Time
	cameras          map[model.CameraID]*cameraRecord
	desiredRecording bool
	desiredReason    string
	droppedEvents    uint64
	errorCount       uint64
	sessionErrors    uint64
	storageError     string
}

// NewReducer instantiates a fresh Reducer.
func NewReducer(cfg config.Config, clk clock.Clock, bootID string) *Reducer {
	if bootID == "" {
		bootID = newRandomID(8)
	}
	return &Reducer{
		cfg:          cfg,
		clk:          clk,
		bootID:       bootID,
		mode:         cfg.Recording.Mode,
		control:      model.ControlKnowledge{State: model.ControlUnknown, Reason: "initial startup"},
		disk:         model.DiskStatus{Mounted: true, Writable: true, ReserveSufficient: true},
		sessionState: model.SessionIdle,
		cameras:      make(map[model.CameraID]*cameraRecord),
	}
}

func newRandomID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (r *Reducer) evaluateTrigger() bool {
	if !r.meta.ControlValid {
		return false
	}
	switch r.cfg.Recording.Trigger {
	case model.TriggerFMSAttachedOrEnabled:
		return (r.meta.RawControlData & (model.ControlFMSAttached | model.ControlEnabled)) != 0
	case model.TriggerFMSAttached:
		return (r.meta.RawControlData & model.ControlFMSAttached) != 0
	case model.TriggerEnabled:
		return (r.meta.RawControlData & model.ControlEnabled) != 0
	default:
		return (r.meta.RawControlData & (model.ControlFMSAttached | model.ControlEnabled)) != 0
	}
}

// HandleControl records control knowledge and the last valid control sample.
func (r *Reducer) HandleControl(knowledge model.ControlKnowledge, meta model.MatchMetadata) []Effect {
	r.control = knowledge
	if meta.ControlValid {
		r.meta = meta
	}
	return r.reconcile("control update")
}

// HandleMetadata updates match labels without changing the control sample or triggering recording.
func (r *Reducer) HandleMetadata(meta model.MatchMetadata) []Effect {
	r.meta.EventName = meta.EventName
	r.meta.MatchNumber = meta.MatchNumber
	r.meta.ReplayNumber = meta.ReplayNumber
	r.meta.MatchType = meta.MatchType
	r.meta.StationNumber = meta.StationNumber
	r.meta.IsRedAlliance = meta.IsRedAlliance
	r.meta.AllianceValid = meta.AllianceValid
	return []Effect{r.notifyEffect()}
}

// HandleCameraDiscovery registers or updates a camera candidate endpoint set.
func (r *Reducer) HandleCameraDiscovery(set model.CameraCandidateSet) []Effect {
	cam, exists := r.cameras[set.CameraID]
	if !exists {
		if len(r.cameras) >= r.cfg.Cameras.MaxAdmitted {
			r.droppedEvents++
			return nil
		}
		cam = &cameraRecord{
			candidateSet: set,
			state:        model.CameraIdle,
			health:       model.CapturePendingFirstPacket,
		}
		r.cameras[set.CameraID] = cam
	} else {
		cam.candidateSet = set
		if set.Valid && cam.state == model.CameraUnavailable {
			cam.state = model.CameraIdle
		}
	}
	return r.reconcile("camera discovery")
}

// HandleCameraRemoval handles an authoritative server unannounce or camera deletion.
func (r *Reducer) HandleCameraRemoval(id model.CameraID) []Effect {
	cam, exists := r.cameras[id]
	if !exists {
		return nil
	}
	cam.candidateSet.Valid = false
	return r.reconcile("camera removal")
}

// HandleWorkerReport handles asynchronous progress, segment closures, and exits from supervisors.
func (r *Reducer) HandleWorkerReport(rep model.WorkerReport) []Effect {
	cam, exists := r.cameras[rep.CameraID]
	if !exists {
		return nil
	}
	// Generation fencing: ignore late reports from superseded generations
	if cam.generation == 0 || rep.Generation != cam.generation || (rep.SessionID != "" && rep.SessionID != r.sessionID) {
		return nil
	}

	// Count flushed bytes and commit results during a stop, but never
	// restart a worker until its supervisor confirms that all writes finished.
	if cam.stopPending {
		switch rep.Kind {
		case model.WorkerFirstPacket, model.WorkerProgress:
			if rep.ProgressBytes > 0 {
				cam.totalBytes += rep.ProgressBytes
			}
			if rep.ProgressFrames > 0 {
				cam.totalFrames += rep.ProgressFrames
			}
			return nil
		case model.WorkerStopped, model.WorkerSegmentClosed, model.WorkerSegmentFailed:
		default:
			return nil
		}
	}
	now := r.clk.Now()
	switch rep.Kind {
	case model.WorkerStarted:
		cam.state = model.CameraStarting
		cam.health = model.CapturePendingFirstPacket
	case model.WorkerFirstPacket, model.WorkerProgress:
		if rep.Kind == model.WorkerProgress && rep.ProgressBytes <= 0 && rep.ProgressFrames <= 0 {
			return nil
		}
		cam.state = model.CameraRecording
		if cam.health != model.CaptureFailed {
			cam.health = model.CaptureProgressing
		}
		cam.capturedProgress = true
		cam.lastProgressAt = now
		cam.totalBytes += rep.ProgressBytes
		cam.totalFrames += rep.ProgressFrames
	case model.WorkerSegmentFailed:
		cam.health = model.CaptureFailed
		if rep.Error != nil {
			cam.lastError = rep.Error.Error()
		}
		r.errorCount++
		if rep.SessionID == r.sessionID {
			r.sessionErrors++
		}
	case model.WorkerSegmentClosed:
		if cam.health == model.CaptureFailed && cam.state == model.CameraRecording {
			cam.health = model.CaptureProgressing
		}
		// Segment.Bytes includes all the byte deltas already counted above.
		cam.totalSegments++
		if rep.Segment != nil {
			cam.totalFrames += rep.Segment.Frames
		}
	case model.WorkerStopped:
		if !cam.stopPending || rep.SessionID != r.sessionID {
			return nil
		}
		cam.stopPending = false
		cam.state = model.CameraIdle
	case model.WorkerExited:
		if rep.Error != nil {
			// A nonzero FFmpeg exit can follow a failed final commit.
			if cam.health != model.CaptureFailed || cam.state == model.CameraStarting {
				cam.lastError = rep.Error.Error()
			}
			r.errorCount++
		}
		cam.health = model.CaptureFailed
		if r.desiredRecording && cam.candidateSet.Valid {
			cam.state = model.CameraBackoff
		} else {
			cam.state = model.CameraIdle
		}
	}

	return r.reconcile("worker report")
}

// HandleDiskStatus updates storage health and trips safety stops if reserves fail.
func (r *Reducer) HandleDiskStatus(status model.DiskStatus) []Effect {
	r.disk = status
	return r.reconcile("disk status")
}

// HandleModeOverride changes the operating mode (auto, force, off).
func (r *Reducer) HandleModeOverride(mode model.Mode) []Effect {
	r.mode = mode
	return r.reconcile("mode override")
}

// HandleTick evaluates watchdog timeouts and deadlines.
func (r *Reducer) HandleTick(now time.Time) []Effect {
	// 1. Evaluate camera health watchdogs
	for _, cam := range r.cameras {
		if cam.state == model.CameraRecording && cam.health == model.CaptureProgressing {
			if !cam.lastProgressAt.IsZero() && now.Sub(cam.lastProgressAt) > r.cfg.Media.WatchdogTimeout {
				cam.health = model.CaptureStalled
			}
		}
	}

	return r.reconcile("tick")
}

// HandleShutdown forces terminal closure of all capture and sessions.
func (r *Reducer) HandleShutdown() []Effect {
	r.mode = model.ModeOff
	r.desiredRecording = false
	r.desiredReason = "service shutdown"
	return r.reconcile("shutdown")
}

// HandleSessionWriteFailure invalidates the optimistic transition. A failed
// start must not be finalized or leave cameras waiting for a worker exit.
func (r *Reducer) HandleSessionWriteFailure(err error) {
	if r.sessionState == model.SessionActive {
		for _, cam := range r.cameras {
			if cam.state == model.CameraStarting {
				cam.state = model.CameraIdle
			}
		}
	}
	r.errorCount++
	r.storageError = err.Error()
	r.disk.Writable = false
	r.desiredRecording = false
	r.desiredReason = r.storageError
	r.sessionState = model.SessionBlocked
	r.sessionID = ""
}

func (r *Reducer) updateRecordingIntent(now time.Time) {
	switch r.mode {
	case model.ModeOff:
		r.desiredRecording = false
		r.desiredReason = "mode is off"
		r.lingerActive = false
		r.lingerExpired = false
		r.unknownActive = false
		r.unknownExpired = false
	case model.ModeForce:
		r.desiredRecording = true
		r.desiredReason = "force mode"
		r.lingerActive = false
		r.lingerExpired = false
		r.unknownActive = false
		r.unknownExpired = false
	case model.ModeAuto:
		switch r.control.State {
		case model.ControlKnownCurrent:
			r.unknownActive = false
			r.unknownExpired = false
			if r.evaluateTrigger() {
				r.desiredRecording = true
				r.desiredReason = "FMS trigger active"
				r.lingerActive = false
				r.lingerExpired = false
			} else {
				// Trigger is false
				if r.sessionState == model.SessionActive {
					if !r.lingerActive && !r.lingerExpired {
						r.lingerActive = true
						r.lingerDeadline = now.Add(r.cfg.Recording.LingerDuration)
						r.desiredRecording = true
						r.desiredReason = fmt.Sprintf("linger active until %s", r.lingerDeadline.Format(time.RFC3339))
					} else if r.lingerActive {
						if !now.Before(r.lingerDeadline) {
							r.lingerActive = false
							r.lingerExpired = true
							r.desiredRecording = false
							r.desiredReason = "linger expired"
						} else {
							r.desiredRecording = true
							r.desiredReason = fmt.Sprintf("linger active until %s", r.lingerDeadline.Format(time.RFC3339))
						}
					} else {
						// lingerExpired
						r.desiredRecording = false
						r.desiredReason = "trigger inactive after linger"
					}
				} else {
					r.desiredRecording = false
					r.desiredReason = "trigger inactive"
				}
			}
		case model.ControlUnknown, model.ControlUnverified:
			if r.sessionState == model.SessionActive {
				// Handle outage policy
				if r.cfg.Recording.OnControlUnknown == model.OutageStopAfter {
					if !r.unknownActive && !r.unknownExpired {
						r.unknownActive = true
						r.unknownDeadline = now.Add(r.cfg.Recording.ControlUnknownGrace)
						r.desiredRecording = true
						r.desiredReason = "outage grace active"
					} else if r.unknownActive {
						if !now.Before(r.unknownDeadline) {
							r.unknownActive = false
							r.unknownExpired = true
							r.desiredRecording = false
							r.desiredReason = "control unknown grace expired"
						} else {
							r.desiredRecording = true
							r.desiredReason = "outage grace active"
						}
					} else {
						r.desiredRecording = false
						r.desiredReason = "control unknown grace expired"
					}
				} else {
					// continue-existing
					r.desiredRecording = true
					r.desiredReason = "continuing existing capture during outage"
				}
			} else {
				// Idle: never start a new session from unknown control
				r.desiredRecording = false
				r.desiredReason = "control unknown while idle"
			}
		}
	}
}

func (r *Reducer) reconcile(triggerEvent string) []Effect {
	var effects []Effect
	now := r.clk.Now()
	blocked := !r.disk.ReserveSufficient || !r.disk.Mounted || !r.disk.Writable
	if blocked {
		r.desiredRecording = false
		r.desiredReason = "storage safety stop (reserve or mount failure)"
	} else {
		r.updateRecordingIntent(now)
	}

	if r.sessionState == model.SessionActive && !r.desiredRecording {
		reason := r.desiredReason
		if blocked {
			reason = "storage safety stop"
		}
		r.sessionState = model.SessionClosing
		r.pendingFinalize = Effect{
			Kind:       EffectFinalizeSession,
			SessionID:  r.sessionID,
			MatchMeta:  r.meta.Clone(),
			StopReason: reason,
		}
		r.lingerActive = false
		r.unknownActive = false
		effects = append(effects, r.reconcileCameras()...)
	}

	if r.sessionState == model.SessionClosing {
		for _, cam := range r.cameras {
			if cam.stopPending {
				return append(effects, r.notifyEffect())
			}
		}
		r.pendingFinalize.ErrorCount = r.sessionErrors
		effects = append(effects, r.pendingFinalize)
		r.pendingFinalize = Effect{}
		r.sessionState = model.SessionIdle
		r.sessionID = ""
	}

	// Intent can change while cameras drain. Apply it only after finalization.
	if r.storageError != "" && !r.desiredRecording {
		r.sessionState = model.SessionBlocked
		r.desiredReason = r.storageError
	} else if blocked {
		r.sessionState = model.SessionBlocked
	} else if r.sessionState == model.SessionBlocked {
		r.sessionState = model.SessionIdle
	}
	if r.desiredRecording && r.sessionState == model.SessionIdle {
		r.sessionErrors = 0
		r.storageError = ""
		r.sessionState = model.SessionActive
		r.sessionStartTime = now
		r.sessionID = fmt.Sprintf("%s_%s", now.UTC().Format("20060102_150405"), newRandomID(4))
		r.generation++
		// Reset continuity progress for new session
		for _, cam := range r.cameras {
			cam.capturedProgress = false
		}
		effects = append(effects, Effect{
			Kind:      EffectStartSession,
			SessionID: r.sessionID,
			MatchMeta: r.meta.Clone(),
		})
	}

	effects = append(effects, r.reconcileCameras()...)
	return append(effects, r.notifyEffect())
}

func (r *Reducer) reconcileCameras() []Effect {
	var effects []Effect

	for id, cam := range r.cameras {
		shouldRecord := r.desiredRecording && cam.candidateSet.Valid

		// In an outage, only continuity set may keep capturing
		if r.control.State != model.ControlKnownCurrent && r.mode == model.ModeAuto {
			if !cam.capturedProgress {
				shouldRecord = false
			}
		}

		if shouldRecord {
			switch cam.state {
			case model.CameraIdle, model.CameraBackoff:
				// Rediscovery can precede the old worker's exit. Fence its
				// reports even when restarting within the same session.
				if cam.state != model.CameraBackoff {
					cam.generation = max(r.generation, cam.generation+1)
				}
				cam.attemptID++
				cam.state = model.CameraStarting
				cam.health = model.CapturePendingFirstPacket
				effects = append(effects, Effect{
					Kind: EffectApplyCameraDesired,
					DesiredState: model.DesiredState{
						Generation:       cam.generation,
						SessionID:        r.sessionID,
						CameraID:         id,
						EndpointRevision: cam.candidateSet.Revision,
						SelectedURL:      cam.candidateSet.Selected.ParsedURL,
						Record:           true,
						Profile:          r.cfg.Media.Profile,
					},
				})
			}
		} else {
			switch cam.state {
			case model.CameraStarting, model.CameraRecording, model.CameraBackoff:
				cam.stopPending = true
				cam.state = model.CameraStopping
				effects = append(effects, Effect{
					Kind: EffectApplyCameraDesired,
					DesiredState: model.DesiredState{
						Generation: cam.generation,
						SessionID:  r.sessionID,
						CameraID:   id,
						Record:     false,
					},
				})
			case model.CameraIdle:
				if !cam.candidateSet.Valid {
					cam.state = model.CameraUnavailable
				}
			}
		}
	}

	return effects
}

// Status returns a point-in-time snapshot of the service telemetry.
func (r *Reducer) Status() model.ServiceStatus {
	r.sequence++
	now := r.clk.Now()

	// Public recording is true iff at least one camera is actively progressing
	isRecording := false
	activeCount := 0
	camStatuses := make(map[model.CameraID]model.CameraStatus, len(r.cameras))

	for id, cam := range r.cameras {
		if cam.state == model.CameraRecording {
			activeCount++
			if cam.health == model.CaptureProgressing {
				isRecording = true
			}
		}
		camStatuses[id] = model.CameraStatus{
			CameraID:       id,
			DisplayName:    string(id),
			State:          cam.state,
			Health:         cam.health,
			SelectedURL:    cam.candidateSet.Selected.ParsedURL,
			AttemptID:      cam.attemptID,
			TotalSegments:  cam.totalSegments,
			TotalBytes:     cam.totalBytes,
			LastProgressAt: cam.lastProgressAt,
			LastError:      cam.lastError,
		}
	}

	return model.ServiceStatus{
		SchemaVersion:    2,
		BootID:           r.bootID,
		Sequence:         r.sequence,
		InstanceName:     r.cfg.Instance.Name,
		Timestamp:        now,
		Mode:             r.mode,
		Control:          r.control,
		DesiredRecording: r.desiredRecording,
		DesiredReason:    r.desiredReason,
		SessionState:     r.sessionState,
		CurrentSessionID: r.sessionID,
		ActiveCameras:    activeCount,
		Recording:        isRecording,
		Disk:             r.disk,
		Cameras:          camStatuses,
		Metadata:         r.meta.Clone(),
		DroppedEvents:    r.droppedEvents,
		ErrorCount:       r.errorCount,
	}
}

func (r *Reducer) notifyEffect() Effect {
	return Effect{
		Kind:   EffectNotifyStatus,
		Status: r.Status(),
	}
}
