package nt4input

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/config"
	"github.com/FRC-2064/Bromeliad/internal/model"
	nt4 "github.com/levifitzpatrick1/go-nt4"
)

const controlTopic = "/FMSInfo/FMSControlData"

type ControlCallback func(knowledge model.ControlKnowledge, meta model.MatchMetadata)
type MetadataCallback func(meta model.MatchMetadata)
type CameraCallback func(topic string, rawStreams []string, announced bool, unannounced bool, invalidated bool)
type StatusCallback func(status nt4.Status)

// Adapter bridges go-nt4 NetworkTables client with Bromeliad state processing.
type Adapter struct {
	cfg        config.Config
	client     *nt4.Client
	fmsParser  *FMSParser
	onControl  ControlCallback
	onMetadata MetadataCallback
	onCamera   CameraCallback
	onStatus   StatusCallback
	publisher  *nt4.Publisher
	fmsSub     *nt4.Subscription
	camSub     *nt4.Subscription
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	mu         sync.Mutex
	closed     bool
}

// NewAdapter constructs an unstarted NT4 adapter.
func NewAdapter(cfg config.Config, onControl ControlCallback, onMetadata MetadataCallback, onCamera CameraCallback, onStatus StatusCallback) (*Adapter, error) {
	clientOpts := nt4.ClientOptions{
		ServerAddress:   cfg.NT.ServerAddress,
		Port:            cfg.NT.Port,
		ClientName:      cfg.NT.ClientName,
		CommandCapacity: cfg.NT.CommandCapacity,
		InboundCapacity: cfg.NT.InboundCapacity,
		DialTimeout:     cfg.NT.DialTimeout,
	}

	cli, err := nt4.NewClient(clientOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create NT4 client: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	return &Adapter{
		cfg:        cfg,
		client:     cli,
		fmsParser:  NewFMSParser(cfg.NT.NumericCompatibility),
		onControl:  onControl,
		onMetadata: onMetadata,
		onCamera:   onCamera,
		onStatus:   onStatus,
		ctx:        ctx,
		cancel:     cancel,
	}, nil
}

// Start registers subscriptions, publishers, and begins the NT client connection.
func (a *Adapter) Start() error {
	a.mu.Lock()
	defer a.mu.Unlock()

	// 1. Subscribe to FMSInfo
	subOpts := nt4.SubscriptionOptions{
		Prefix:         true,
		All:            true,
		Mode:           nt4.DeliveryAll,
		BufferCapacity: 256,
	}
	fmsSub, err := a.client.Subscribe([]string{"/FMSInfo"}, subOpts)
	if err != nil {
		return fmt.Errorf("subscribe /FMSInfo failed: %w", err)
	}
	a.fmsSub = fmsSub

	// 2. Subscribe to CameraPublisher
	camSub, err := a.client.Subscribe([]string{"/CameraPublisher"}, subOpts)
	if err != nil {
		return fmt.Errorf("subscribe /CameraPublisher failed: %w", err)
	}
	a.camSub = camSub

	// 3. Register status publisher
	statusTopic := fmt.Sprintf("%s/%s/Status", a.cfg.Observability.NTStatusPrefix, a.cfg.Instance.Name)
	pub, err := a.client.Publish(statusTopic, "string", map[string]any{}, nt4.PublisherOptions{})
	if err != nil {
		return fmt.Errorf("publish status topic failed: %w", err)
	}
	a.publisher = pub

	// 4. Start NT client
	if err := a.client.Start(a.ctx); err != nil {
		return fmt.Errorf("start NT client failed: %w", err)
	}

	// 5. Launch consumer routines
	a.wg.Add(3)
	go a.consumeSubscription(fmsSub.Events(), fmsSub.Err(), true)
	go a.consumeSubscription(camSub.Events(), camSub.Err(), false)
	go a.consumeStateChanges()

	return nil
}

func (a *Adapter) consumeSubscription(events <-chan nt4.Event, errs <-chan error, isFMS bool) {
	defer a.wg.Done()

	for {
		select {
		case <-a.ctx.Done():
			return
		case err, ok := <-errs:
			if !ok {
				errs = nil
				if events == nil {
					return
				}
				continue
			}
			if isFMS && err != nil && a.onControl != nil {
				a.onControl(model.ControlKnowledge{
					State:  model.ControlUnknown,
					Reason: fmt.Sprintf("subscription error: %v", err),
				}, model.MatchMetadata{})
				// A failed subscription can still have buffered control samples.
				return
			}
		case ev, ok := <-events:
			if !ok {
				events = nil
				if errs == nil {
					return
				}
				continue
			}
			a.handleEvent(ev, isFMS)
		}
	}
}

func (a *Adapter) handleEvent(ev nt4.Event, isFMS bool) {
	topic := ev.Topic.Name

	switch ev.Kind {
	case nt4.ValueReceived:
		if isFMS {
			if !a.fmsParser.ParseTopicUpdate(topic, ev.Sample.Value, ev.Epoch, ev.Sample.Timestamp) {
				return
			}
			if topic == controlTopic {
				if a.onControl != nil {
					a.onControl(model.ControlKnowledge{
						State:      model.ControlKnownCurrent,
						Reason:     "FMSControlData received",
						Epoch:      ev.Epoch,
						ReceivedAt: ev.ReceivedAt,
					}, a.fmsParser.CurrentMetadata())
				}
			} else if a.onMetadata != nil {
				a.onMetadata(a.fmsParser.CurrentMetadata())
			}
		} else {
			if strings.HasSuffix(topic, "/streams") && a.onCamera != nil {
				streams := extractStringSlice(ev.Sample.Value)
				a.onCamera(topic, streams, false, false, false)
			}
		}
	case nt4.Announced:
		if !isFMS && strings.HasSuffix(topic, "/streams") && a.onCamera != nil {
			a.onCamera(topic, nil, true, false, false)
		}
	case nt4.ServerUnannounced:
		if isFMS {
			if topic == controlTopic && a.onControl != nil {
				a.onControl(model.ControlKnowledge{
					State:  model.ControlUnknown,
					Reason: "server unannounced FMS topic",
					Epoch:  ev.Epoch,
				}, model.MatchMetadata{})
			}
		} else {
			if a.onCamera != nil {
				a.onCamera(topic, nil, false, true, false)
			}
		}
	case nt4.LocalInvalidated:
		if isFMS {
			if topic == controlTopic && a.onControl != nil {
				a.onControl(model.ControlKnowledge{
					State:  model.ControlUnknown,
					Reason: "transport local invalidated",
					Epoch:  ev.Epoch,
				}, model.MatchMetadata{})
			}
		} else {
			if a.onCamera != nil {
				a.onCamera(topic, nil, false, false, true)
			}
		}
	}
}

func (a *Adapter) consumeStateChanges() {
	defer a.wg.Done()
	changes := a.client.StateChanges()

	for {
		select {
		case <-a.ctx.Done():
			return
		case status, ok := <-changes:
			if !ok {
				return
			}
			if a.onStatus != nil {
				a.onStatus(status)
			}
			if status.State != nt4.StateOnlineReady && status.State != nt4.StateOnlineUnsynchronized {
				if a.onControl != nil {
					a.onControl(model.ControlKnowledge{
						State:      model.ControlUnknown,
						Reason:     fmt.Sprintf("NT connection offline (%v)", status.State),
						Epoch:      status.Epoch,
						ReceivedAt: time.Now(),
					}, model.MatchMetadata{})
				}
			}
		}
	}
}

// PublishStatus broadcasts a point-in-time ServiceStatus as JSON over NT.
func (a *Adapter) PublishStatus(status model.ServiceStatus) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.publisher == nil || a.closed {
		return nil
	}
	bytes, err := json.Marshal(status)
	if err != nil {
		return err
	}
	return a.publisher.Set(string(bytes))
}

// Close gracefully terminates subscriptions, adapter workers, and the NT client.
func (a *Adapter) Close() error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	a.closed = true
	a.cancel()
	a.mu.Unlock()

	// 1. Close subscriptions
	if a.fmsSub != nil {
		_ = a.fmsSub.Close()
	}
	if a.camSub != nil {
		_ = a.camSub.Close()
	}

	// 2. Wait for consumer loops to exit
	a.wg.Wait()

	// 3. Close NT client permanently
	if a.client != nil {
		_ = a.client.Close()
	}
	return nil
}

func extractStringSlice(val any) []string {
	switch v := val.(type) {
	case []string:
		return v
	case []any:
		res := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				res = append(res, s)
			}
		}
		return res
	default:
		return nil
	}
}
