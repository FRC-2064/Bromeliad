package clock

import (
	"sync"
	"time"
)

// Clock provides an abstraction over real or simulated time.
type Clock interface {
	Now() time.Time
	Since(t time.Time) time.Duration
	Until(t time.Time) time.Duration
	After(d time.Duration) <-chan time.Time
	NewTimer(d time.Duration) Timer
	NewTicker(d time.Duration) Ticker
}

// Timer models a cancellable timer event.
type Timer interface {
	C() <-chan time.Time
	Stop() bool
	Reset(d time.Duration) bool
}

// Ticker models a recurring periodic channel.
type Ticker interface {
	C() <-chan time.Time
	Stop()
	Reset(d time.Duration)
}

// SystemClock implements Clock backed by the standard library time package.
type SystemClock struct{}

func NewSystemClock() SystemClock {
	return SystemClock{}
}

func (SystemClock) Now() time.Time                         { return time.Now() }
func (SystemClock) Since(t time.Time) time.Duration        { return time.Since(t) }
func (SystemClock) Until(t time.Time) time.Duration        { return time.Until(t) }
func (SystemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }
func (SystemClock) NewTimer(d time.Duration) Timer         { return &systemTimer{t: time.NewTimer(d)} }
func (SystemClock) NewTicker(d time.Duration) Ticker       { return &systemTicker{t: time.NewTicker(d)} }

type systemTimer struct {
	t *time.Timer
}

func (s *systemTimer) C() <-chan time.Time        { return s.t.C }
func (s *systemTimer) Stop() bool                 { return s.t.Stop() }
func (s *systemTimer) Reset(d time.Duration) bool { return s.t.Reset(d) }

type systemTicker struct {
	t *time.Ticker
}

func (s *systemTicker) C() <-chan time.Time   { return s.t.C }
func (s *systemTicker) Stop()                 { s.t.Stop() }
func (s *systemTicker) Reset(d time.Duration) { s.t.Reset(d) }

// MockClock provides a deterministic, thread-safe Clock implementation for tests.
type MockClock struct {
	mu      sync.Mutex
	now     time.Time
	timers  []*mockTimer
	tickers []*mockTicker
}

func NewMockClock(start time.Time) *MockClock {
	return &MockClock{now: start}
}

func (m *MockClock) Now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now
}

func (m *MockClock) Since(t time.Time) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now.Sub(t)
}

func (m *MockClock) Until(t time.Time) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return t.Sub(m.now)
}

func (m *MockClock) After(d time.Duration) <-chan time.Time {
	return m.NewTimer(d).C()
}

func (m *MockClock) NewTimer(d time.Duration) Timer {
	m.mu.Lock()
	defer m.mu.Unlock()
	mt := &mockTimer{
		clock:    m,
		deadline: m.now.Add(d),
		c:        make(chan time.Time, 1),
		active:   true,
	}
	m.timers = append(m.timers, mt)
	return mt
}

func (m *MockClock) NewTicker(d time.Duration) Ticker {
	m.mu.Lock()
	defer m.mu.Unlock()
	mt := &mockTicker{
		clock:    m,
		interval: d,
		next:     m.now.Add(d),
		c:        make(chan time.Time, 1),
		active:   true,
	}
	m.tickers = append(m.tickers, mt)
	return mt
}

// Advance moves simulated time forward and fires any matured timers or tickers.
func (m *MockClock) Advance(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = m.now.Add(d)

	for _, t := range m.timers {
		if t.active && !m.now.Before(t.deadline) {
			t.active = false
			select {
			case t.c <- t.deadline:
			default:
			}
		}
	}

	for _, t := range m.tickers {
		if t.active && t.interval > 0 {
			for !m.now.Before(t.next) {
				fireAt := t.next
				t.next = t.next.Add(t.interval)
				select {
				case t.c <- fireAt:
				default:
				}
			}
		}
	}
}

type mockTimer struct {
	clock    *MockClock
	deadline time.Time
	c        chan time.Time
	active   bool
}

func (t *mockTimer) C() <-chan time.Time { return t.c }

func (t *mockTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	wasActive := t.active
	t.active = false
	return wasActive
}

func (t *mockTimer) Reset(d time.Duration) bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	wasActive := t.active
	t.active = true
	t.deadline = t.clock.now.Add(d)
	return wasActive
}

type mockTicker struct {
	clock    *MockClock
	interval time.Duration
	next     time.Time
	c        chan time.Time
	active   bool
}

func (t *mockTicker) C() <-chan time.Time { return t.c }

func (t *mockTicker) Stop() {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	t.active = false
}

func (t *mockTicker) Reset(d time.Duration) {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	t.interval = d
	t.next = t.clock.now.Add(d)
	t.active = true
}
