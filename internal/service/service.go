package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/clock"
	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/controller"
	"github.com/FRC-2064/Bromeliad/internal/discovery"
	"github.com/FRC-2064/Bromeliad/internal/model"
	nt4input "github.com/FRC-2064/Bromeliad/internal/ntinput"
	"github.com/FRC-2064/Bromeliad/internal/recorder"
	"github.com/FRC-2064/Bromeliad/internal/storage"
	nt4 "github.com/levifitzpatrick1/go-nt4"
)

// Service encapsulates the complete Bromeliad recording appliance runtime.
type Service struct {
	cfg          config.Config
	clk          clock.Clock
	reducer      *controller.Reducer
	store        *storage.Store
	registry     *discovery.Registry
	adapter      *nt4input.Adapter
	supervisors  map[model.CameraID]*recorder.Supervisor
	eventsChan   chan func()
	ctx          context.Context
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	mu           sync.Mutex
	closed       bool
	started      bool
	shutdownErr  error
	shuttingDown bool // owned by the event loop
	statusSubMu  sync.Mutex
	statusSubs   map[uint64]chan model.ServiceStatus
	nextStatusID uint64
	lastStatus   model.ServiceStatus
}

// NewService instantiates all components and connects their event routing.
func NewService(cfg config.Config, clk clock.Clock) (*Service, error) {
	if clk == nil {
		clk = clock.NewSystemClock()
	}

	norm, err := config.NormalizeConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	store, err := storage.NewStore(norm.Storage, norm.Instance.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to open storage: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	svc := &Service{
		cfg:         norm,
		clk:         clk,
		reducer:     controller.NewReducer(norm, clk, ""),
		store:       store,
		registry:    discovery.NewRegistry(norm.Cameras, norm.NT.TeamNumber),
		supervisors: make(map[model.CameraID]*recorder.Supervisor),
		eventsChan:  make(chan func(), 256),
		ctx:         ctx,
		cancel:      cancel,
		statusSubs:  make(map[uint64]chan model.ServiceStatus),
	}
	svc.lastStatus = svc.reducer.Status()

	adapter, err := nt4input.NewAdapter(
		norm,
		func(knowledge model.ControlKnowledge, meta model.MatchMetadata) {
			svc.submit(func() {
				svc.applyEffects(svc.reducer.HandleControl(knowledge, meta))
			})
		},
		func(meta model.MatchMetadata) {
			svc.submit(func() {
				svc.applyEffects(svc.reducer.HandleMetadata(meta))
			})
		},
		func(topic string, rawStreams []string, announced, unannounced, invalidated bool) {
			svc.submit(func() {
				camID, _, _, err := discovery.ExtractCameraIdentity(topic)
				if err != nil {
					return
				}
				if unannounced {
					_, changed := svc.registry.RemoveCamera(camID)
					if changed {
						svc.applyEffects(svc.reducer.HandleCameraRemoval(camID))
					}
					return
				}
				if invalidated {
					// Local disconnect invalidation: keep existing endpoints unverified
					return
				}
				svc.handleCameraStreams(camID, rawStreams)
			})
		},
		func(status nt4.Status) {
			// Telemetry status updates
		},
	)
	if err != nil {
		_ = store.Close()
		cancel()
		return nil, fmt.Errorf("failed to initialize NT adapter: %w", err)
	}
	svc.adapter = adapter

	return svc, nil
}

func (s *Service) handleCameraStreams(camID model.CameraID, rawStreams []string) {
	set, changed := s.registry.UpdateStreams(camID, rawStreams)
	if changed {
		s.applyEffects(s.reducer.HandleCameraDiscovery(set))
	}
}

func (s *Service) submit(f func()) {
	select {
	case s.eventsChan <- f:
	case <-s.ctx.Done():
	}
}

// Start begins background NT connections, supervisor loops, and ticker monitoring.
func (s *Service) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.started {
		return fmt.Errorf("service already started or closed")
	}

	// Scan and log any past interrupted sessions
	if interrupted, err := s.store.ScanInterrupted(""); err == nil && len(interrupted) > 0 {
		// Found interrupted sessions; non-destructive inspection
	}

	// Start NT adapter
	if err := s.adapter.Start(); err != nil {
		return fmt.Errorf("failed to start NT adapter: %w", err)
	}

	// Register statically configured cameras using the same path as dynamic discovery
	for _, sc := range s.cfg.Cameras.StaticSources {
		s.handleCameraStreams(sc.ID, []string{sc.URL})
	}

	s.startEventLoop()
	s.wg.Add(1)
	go s.tickerLoop()

	return nil
}

func (s *Service) startEventLoop() {
	s.started = true
	s.wg.Add(1)
	go s.eventLoop()
}

func (s *Service) eventLoop() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case fn := <-s.eventsChan:
			if fn != nil {
				fn()
			}
		}
	}
}

func (s *Service) tickerLoop() {
	defer s.wg.Done()

	tickTimer := s.clk.NewTicker(250 * time.Millisecond)
	defer tickTimer.Stop()

	diskTimer := s.clk.NewTicker(5 * time.Second)
	defer diskTimer.Stop()

	statusTimer := s.clk.NewTicker(s.cfg.Observability.StatusPublishInterval)
	defer statusTimer.Stop()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tickTimer.C():
			s.submit(func() {
				s.applyEffects(s.reducer.HandleTick(s.clk.Now()))
			})
		case <-diskTimer.C():
			s.submit(func() {
				s.applyEffects(s.reducer.HandleDiskStatus(s.store.CheckDisk()))
			})
		case <-statusTimer.C():
			s.submit(func() {
				st := s.reducer.Status()
				_ = s.adapter.PublishStatus(st)
				s.broadcastStatus(st)
			})
		}
	}
}

func (s *Service) applyEffects(effects []controller.Effect) error {
	var writeErr error
	for _, eff := range effects {
		switch eff.Kind {
		case controller.EffectStartSession:
			if writeErr != nil {
				continue
			}
			manifest := model.SessionManifest{
				SchemaVersion:    model.SchemaVersionManifest,
				ApplicationBuild: "bromeliad-v2",
				SessionID:        eff.SessionID,
				Mode:             s.cfg.Recording.Mode,
				Trigger:          s.cfg.Recording.Trigger,
				OutagePolicy:     s.cfg.Recording.OnControlUnknown,
				State:            model.SessionActive,
				StartedAt:        s.clk.Now().UTC(),
				Metadata:         eff.MatchMeta,
				Cameras:          make(map[model.CameraID]model.CameraManifest),
			}
			if err := s.store.InitSession(eff.SessionID, manifest); err != nil {
				writeErr = fmt.Errorf("initialize session %s: %w", eff.SessionID, err)
			}
		case controller.EffectFinalizeSession:
			now := s.clk.Now().UTC()
			manifest := model.SessionManifest{
				SchemaVersion:    model.SchemaVersionManifest,
				ApplicationBuild: "bromeliad-v2",
				SessionID:        eff.SessionID,
				Finalized:        true,
				StopReason:       eff.StopReason,
				ErrorCount:       eff.ErrorCount,
				EndedAt:          &now,
				Metadata:         eff.MatchMeta,
			}
			if err := s.store.FinalizeSession(eff.SessionID, manifest); err != nil {
				writeErr = fmt.Errorf("finalize session %s: %w", eff.SessionID, err)
			}
		case controller.EffectApplyCameraDesired:
			d := eff.DesiredState
			// Never start a worker without a manifest. Still deliver stops
			// when writing the final manifest failed.
			if writeErr != nil && d.Record {
				continue
			}
			sup, exists := s.supervisors[d.CameraID]
			if !exists {
				_, displayName, safeDir, err := discovery.ExtractCameraIdentity(string(d.CameraID))
				if err != nil {
					displayName = string(d.CameraID)
					safeDir = discovery.SafeDirectoryName(displayName, string(d.CameraID))
				}
				sup = recorder.NewSupervisor(
					s.cfg.Media,
					s.clk,
					d.CameraID,
					safeDir,
					s.store,
					func(rep model.WorkerReport) {
						s.submit(func() {
							s.applyEffects(s.reducer.HandleWorkerReport(rep))
						})
					},
				)
				s.supervisors[d.CameraID] = sup
			}
			sup.ApplyDesired(d)
		case controller.EffectNotifyStatus:
			if writeErr != nil {
				continue
			}
			_ = s.adapter.PublishStatus(eff.Status)
			s.broadcastStatus(eff.Status)
			if s.shuttingDown && eff.Status.CurrentSessionID == "" {
				s.cancel()
			}
		}
	}
	if writeErr != nil {
		s.reducer.HandleSessionWriteFailure(writeErr)
		st := s.reducer.Status()
		_ = s.adapter.PublishStatus(st)
		s.broadcastStatus(st)
		if s.shuttingDown {
			s.shutdownErr = writeErr
			s.cancel()
		}
	}
	return writeErr
}

// Status returns a thread-safe point-in-time status snapshot.
func (s *Service) Status() model.ServiceStatus {
	s.statusSubMu.Lock()
	st := s.lastStatus
	s.statusSubMu.Unlock()
	return st
}

// Store returns the underlying recording storage store.
func (s *Service) Store() *storage.Store {
	return s.store
}

// Config returns the effective normalized service configuration.
func (s *Service) Config() config.Config {
	return s.cfg
}

// SetMode overrides the operating mode (auto, force, off) on the service event loop.
func (s *Service) SetMode(mode model.Mode) (model.ServiceStatus, error) {
	switch mode {
	case model.ModeAuto, model.ModeForce, model.ModeOff:
	default:
		return model.ServiceStatus{}, fmt.Errorf("invalid recording mode %q", mode)
	}
	done := make(chan model.ServiceStatus, 1)
	var writeErr error
	s.submit(func() {
		if s.shuttingDown {
			close(done)
			return
		}
		writeErr = s.applyEffects(s.reducer.HandleModeOverride(mode))
		st := s.reducer.Status()
		s.broadcastStatus(st)
		done <- st
	})
	select {
	case st, ok := <-done:
		if !ok {
			return s.Status(), fmt.Errorf("service shutting down")
		}
		return st, writeErr
	case <-time.After(3 * time.Second):
		return s.Status(), fmt.Errorf("timed out updating recording mode")
	case <-s.ctx.Done():
		return s.Status(), fmt.Errorf("service shutting down")
	}
}

// SubscribeStatus registers a channel that receives live ServiceStatus snapshots.
func (s *Service) SubscribeStatus() (<-chan model.ServiceStatus, func()) {
	s.statusSubMu.Lock()
	s.nextStatusID++
	id := s.nextStatusID
	ch := make(chan model.ServiceStatus, 16)
	s.statusSubs[id] = ch
	s.statusSubMu.Unlock()

	return ch, func() {
		s.statusSubMu.Lock()
		if c, ok := s.statusSubs[id]; ok {
			delete(s.statusSubs, id)
			close(c)
		}
		s.statusSubMu.Unlock()
	}
}

func (s *Service) broadcastStatus(st model.ServiceStatus) {
	s.statusSubMu.Lock()
	s.lastStatus = st
	// Keep nonblocking sends synchronized with subscriber cancellation and close.
	defer s.statusSubMu.Unlock()
	for _, ch := range s.statusSubs {
		select {
		case ch <- st:
		default:
			// Drop oldest stale snapshot if subscriber is slow
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- st:
			default:
			}
		}
	}
}

// Close gracefully stops recording, supervises process exits, commits manifests, and closes NT.
func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	started := s.started
	s.mu.Unlock()

	// Keep processing worker reports until the final manifest has been written.
	// Cancelling a supervisor first would kill FFmpeg during its graceful stop.
	if started {
		s.submit(func() {
			s.shuttingDown = true
			s.applyEffects(s.reducer.HandleShutdown())
		})
	} else {
		s.cancel()
	}
	s.wg.Wait()

	for _, sup := range s.supervisors {
		_ = sup.Close()
	}

	if s.adapter != nil {
		_ = s.adapter.Close()
	}

	if s.store != nil {
		_ = s.store.Close()
	}

	return s.shutdownErr
}
