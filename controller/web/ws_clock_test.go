package web

import (
	"testing"
	"time"
)

func TestClampFutureCreatedAt(t *testing.T) {
	recv := time.Date(2026, 11, 27, 16, 27, 45, 0, time.UTC)

	// Agent clock an hour ahead: use the receive time.
	if got := clampFutureCreatedAt(recv.Add(time.Hour), recv, 96); !got.Equal(recv) {
		t.Fatalf("future timestamp not clamped: %v", got)
	}
	// Small skew is left alone.
	if got := clampFutureCreatedAt(recv.Add(30*time.Second), recv, 96); !got.Equal(recv.Add(30 * time.Second)) {
		t.Fatalf("small skew changed: %v", got)
	}
	// Late delivery (backlog/retry queue) keeps the measurement time.
	if got := clampFutureCreatedAt(recv.Add(-80*time.Minute), recv, 96); !got.Equal(recv.Add(-80 * time.Minute)) {
		t.Fatalf("late delivery changed: %v", got)
	}
}
