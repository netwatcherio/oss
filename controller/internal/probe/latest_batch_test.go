package probe

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestClampLatestWindow(t *testing.T) {
	if got := ClampLatestWindow(0); got != latestBatchDefaultWindow {
		t.Errorf("zero: got %v", got)
	}
	if got := ClampLatestWindow(2 * time.Hour); got != 2*time.Hour {
		t.Errorf("in range: got %v", got)
	}
	if got := ClampLatestWindow(400 * 24 * time.Hour); got != latestBatchMaxWindow {
		t.Errorf("too long: got %v", got)
	}
}

func TestLatestByProbesRejectsBadInput(t *testing.T) {
	ctx, from := context.Background(), time.Now()
	// Nothing to look up: no query, no error.
	if rows, err := LatestByProbes(ctx, nil, nil, []string{"PING"}, from); err != nil || len(rows) != 0 {
		t.Errorf("no probes: rows=%v err=%v", rows, err)
	}
	if rows, err := LatestByProbes(ctx, nil, []uint{1}, nil, from); err != nil || len(rows) != 0 {
		t.Errorf("no types: rows=%v err=%v", rows, err)
	}
	// A type is inlined into the query, so anything unknown is refused.
	if _, err := LatestByProbes(ctx, nil, []uint{1}, []string{"PING') OR 1=1 --"}, from); !errors.Is(err, ErrBadInput) {
		t.Errorf("bad type: err=%v", err)
	}
	if _, err := LatestByProbes(ctx, nil, make([]uint, latestBatchMaxProbes+1), []string{"PING"}, from); !errors.Is(err, ErrBadInput) {
		t.Errorf("too many probes: err=%v", err)
	}
}
