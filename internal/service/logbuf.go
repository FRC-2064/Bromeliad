package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// LogEntry represents a single structured log message captured from the Bromeliad daemon.
type LogEntry struct {
	Seq     uint64            `json:"seq"`
	Time    time.Time         `json:"time"`
	Level   string            `json:"level"`
	Message string            `json:"message"`
	Attrs   map[string]string `json:"attrs,omitempty"`
}

// LogRingBuffer stores a bounded sliding window of recent slog entries and notifies subscribers.
type LogRingBuffer struct {
	mu      sync.RWMutex
	entries []LogEntry
	cap     int
	seq     uint64
	subs    map[uint64]chan LogEntry
	nextSub uint64
}

// NewLogRingBuffer creates a ring buffer retaining up to capacity entries.
func NewLogRingBuffer(capacity int) *LogRingBuffer {
	if capacity <= 0 {
		capacity = 500
	}
	return &LogRingBuffer{
		entries: make([]LogEntry, 0, capacity),
		cap:     capacity,
		subs:    make(map[uint64]chan LogEntry),
	}
}

// Append records a new log entry and broadcasts it non-blockingly to subscribers.
func (b *LogRingBuffer) Append(e LogEntry) {
	b.mu.Lock()
	b.seq++
	e.Seq = b.seq
	if len(b.entries) >= b.cap {
		copy(b.entries, b.entries[1:])
		b.entries[len(b.entries)-1] = e
	} else {
		b.entries = append(b.entries, e)
	}
	subs := make([]chan LogEntry, 0, len(b.subs))
	for _, ch := range b.subs {
		subs = append(subs, ch)
	}
	b.mu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// Snapshot returns a copy of buffered log entries in chronological order.
func (b *LogRingBuffer) Snapshot() []LogEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]LogEntry, len(b.entries))
	copy(out, b.entries)
	return out
}

// Clear empties the in-memory ring buffer.
func (b *LogRingBuffer) Clear() {
	b.mu.Lock()
	b.entries = b.entries[:0]
	b.mu.Unlock()
}

// Subscribe streams newly appended log entries until the returned cancel function is called.
func (b *LogRingBuffer) Subscribe() (<-chan LogEntry, func()) {
	b.mu.Lock()
	b.nextSub++
	id := b.nextSub
	ch := make(chan LogEntry, 64)
	b.subs[id] = ch
	b.mu.Unlock()

	return ch, func() {
		b.mu.Lock()
		if c, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(c)
		}
		b.mu.Unlock()
	}
}

// TeeLogHandler forwards slog records to both an underlying handler and a LogRingBuffer.
type TeeLogHandler struct {
	next   slog.Handler
	buf    *LogRingBuffer
	attrs  []slog.Attr
	groups []string
}

// NewTeeLogHandler wraps next so all emitted records are also captured in buf.
func NewTeeLogHandler(next slog.Handler, buf *LogRingBuffer) *TeeLogHandler {
	return &TeeLogHandler{next: next, buf: buf}
}

func (h *TeeLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *TeeLogHandler) Handle(ctx context.Context, r slog.Record) error {
	if h.buf != nil {
		attrs := make(map[string]string)
		prefix := ""
		if len(h.groups) > 0 {
			prefix = strings.Join(h.groups, ".") + "."
		}
		for _, a := range h.attrs {
			attrs[prefix+a.Key] = fmt.Sprint(a.Value.Any())
		}
		r.Attrs(func(a slog.Attr) bool {
			attrs[prefix+a.Key] = fmt.Sprint(a.Value.Any())
			return true
		})
		ts := r.Time
		if ts.IsZero() {
			ts = time.Now().UTC()
		}
		h.buf.Append(LogEntry{
			Time:    ts.UTC(),
			Level:   r.Level.String(),
			Message: r.Message,
			Attrs:   attrs,
		})
	}
	return h.next.Handle(ctx, r)
}

func (h *TeeLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	combined := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	combined = append(combined, h.attrs...)
	combined = append(combined, attrs...)
	return &TeeLogHandler{
		next:   h.next.WithAttrs(attrs),
		buf:    h.buf,
		attrs:  combined,
		groups: h.groups,
	}
}

func (h *TeeLogHandler) WithGroup(name string) slog.Handler {
	groups := make([]string, 0, len(h.groups)+1)
	groups = append(groups, h.groups...)
	groups = append(groups, name)
	return &TeeLogHandler{
		next:   h.next.WithGroup(name),
		buf:    h.buf,
		attrs:  h.attrs,
		groups: groups,
	}
}
