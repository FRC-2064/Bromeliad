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
	cfg         config.Config
	clk         clock.Clock
	reducer     *controller.Reducer
	store       *storage.Store
	registry    *discovery.Registry
	adapter     *nt4input.Adapter
	supervisors map[model.CameraID]*recorder.Supervisor
	eventsChan  chan func()
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	mu          sync.Mutex
	closed      bool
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
	}

	adapter, err := nt4input.NewAdapter(
		norm,
		func(knowledge model.ControlKnowledge, meta model.MatchMetadata) {
			svc.submit(func() {
				svc.applyEffects(svc.reducer.HandleControl(knowledge, meta))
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
				set, changed := svc.registry.UpdateStreams(camID, rawStreams)
				if changed {
					svc.applyEffects(svc.reducer.HandleCameraDiscovery(set))
				}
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

	// Add any statically configured cameras
	for _, sc := range norm.Cameras.StaticSources {
		set, _ := svc.registry.UpdateStreams(sc.ID, []string{sc.URL})
		svc.reducer.HandleCameraDiscovery(set)
	}

	return svc, nil
}

func (s *Service) submit(f func()) {
	select {
	case s.eventsChan <- f:
	case <-s.ctx.Done():
	}
}

// Start begins background NT connections, supervisor loops, and ticker monitoring.
func (s *Service) Start() error {
	// Scan and log any past interrupted sessions
	if interrupted, err := s.store.ScanInterrupted(""); err == nil && len(interrupted) > 0 {
		// Found interrupted sessions; non-destructive inspection
	}

	// Start NT adapter
	if err := s.adapter.Start(); err != nil {
		return fmt.Errorf("failed to start NT adapter: %w", err)
	}

	s.wg.Add(1)
	go s.eventLoop()

	s.wg.Add(1)
	go s.tickerLoop()

	return nil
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
				_ = s.adapter.PublishStatus(s.reducer.Status())
			})
		}
	}
}

func (s *Service) applyEffects(effects []controller.Effect) {
	for _, eff := range effects {
		switch eff.Kind {
		case controller.EffectStartSession:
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
			_ = s.store.InitSession(eff.SessionID, manifest)
		case controller.EffectFinalizeSession:
			now := s.clk.Now().UTC()
			manifest := model.SessionManifest{
				SchemaVersion:    model.SchemaVersionManifest,
				ApplicationBuild: "bromeliad-v2",
				SessionID:        eff.SessionID,
				Finalized:        true,
				StopReason:       eff.StopReason,
				EndedAt:          &now,
				Metadata:         eff.MatchMeta,
			}
			_ = s.store.FinalizeSession(eff.SessionID, manifest)
		case controller.EffectApplyCameraDesired:
			d := eff.DesiredState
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
			_ = s.adapter.PublishStatus(eff.Status)
		}
	}
}

// Status returns a point-in-time status snapshot.
func (s *Service) Status() model.ServiceStatus {
	return s.reducer.Status()
}

// Close gracefully stops recording, supervises process exits, commits manifests, and closes NT.
func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	// 1. Tell reducer to shutdown
	var shutdownEffects []controller.Effect
	doneShutdown := make(chan struct{})
	s.submit(func() {
		shutdownEffects = s.reducer.HandleShutdown()
		s.applyEffects(shutdownEffects)
		close(doneShutdown)
	})
	select {
	case <-doneShutdown:
	case <-time.After(2 * time.Second):
	}

	// 2. Stop camera supervisors
	for _, sup := range s.supervisors {
		_ = sup.Close()
	}

	// 3. Cancel service context and wait for event routines
	s.cancel()
	s.wg.Wait()

	// 4. Close NT adapter
	if s.adapter != nil {
		_ = s.adapter.Close()
	}

	// 5. Close storage lock
	if s.store != nil {
		_ = s.store.Close()
	}

	return nil
}
