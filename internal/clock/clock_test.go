package clock

import (
	"testing"
	"time"
)

func TestMockClockTimers(t *testing.T) {
	start := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	clk := NewMockClock(start)

	timer := clk.NewTimer(5 * time.Second)

	// Advance 2 seconds - should not fire
	clk.Advance(2 * time.Second)
	select {
	case <-timer.C():
		t.Fatal("timer fired prematurely")
	default:
	}

	// Advance 3 seconds - should fire
	clk.Advance(3 * time.Second)
	select {
	case firedAt := <-timer.C():
		expected := start.Add(5 * time.Second)
		if !firedAt.Equal(expected) {
			t.Fatalf("expected firedAt %v, got %v", expected, firedAt)
		}
	default:
		t.Fatal("timer did not fire at deadline")
	}
}

func TestMockClockTickers(t *testing.T) {
	start := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	clk := NewMockClock(start)

	ticker := clk.NewTicker(1 * time.Second)

	// Advance 2.5 seconds - should queue ticks
	clk.Advance(2500 * time.Millisecond)

	select {
	case <-ticker.C():
		// first tick
	default:
		t.Fatal("expected first tick")
	}

	ticker.Stop()
	clk.Advance(5 * time.Second)
	select {
	case <-ticker.C():
		// channel might have had buffered tick, drain
	default:
	}

	// After stop and drain, no more
	select {
	case <-ticker.C():
		t.Fatal("ticker ticked after stop")
	default:
	}
}
