package probe

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunBoundedRespectsLimit(t *testing.T) {
	var inFlight, peak int32
	out := make([]int, 20)
	runBounded(context.Background(), len(out), 3, func(i int) {
		n := atomic.AddInt32(&inFlight, 1)
		for {
			p := atomic.LoadInt32(&peak)
			if n <= p || atomic.CompareAndSwapInt32(&peak, p, n) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		out[i] = i * 2
		atomic.AddInt32(&inFlight, -1)
	})
	if peak > 3 {
		t.Fatalf("peak concurrency %d > 3", peak)
	}
	for i, v := range out {
		if v != i*2 {
			t.Fatalf("out[%d] = %d", i, v)
		}
	}
}

func TestSharedCacheReusesAndDedups(t *testing.T) {
	c := newSharedCache[int](time.Minute, time.Second)
	var builds int32
	build := func(ctx context.Context) (int, error) {
		atomic.AddInt32(&builds, 1)
		time.Sleep(10 * time.Millisecond)
		return 42, nil
	}
	done := make(chan int, 5)
	for i := 0; i < 5; i++ {
		go func() {
			v, _ := c.get(context.Background(), "k", build)
			done <- v
		}()
	}
	for i := 0; i < 5; i++ {
		if v := <-done; v != 42 {
			t.Fatalf("got %d", v)
		}
	}
	if v, _ := c.get(context.Background(), "k", build); v != 42 {
		t.Fatalf("cached get = %d", v)
	}
	if builds != 1 {
		t.Fatalf("builds = %d, want 1", builds)
	}
}

func TestSharedCacheDoesNotCacheErrors(t *testing.T) {
	c := newSharedCache[int](time.Minute, time.Second)
	if _, err := c.get(context.Background(), "k", func(context.Context) (int, error) { return 0, errors.New("boom") }); err == nil {
		t.Fatal("expected error")
	}
	if v, err := c.get(context.Background(), "k", func(context.Context) (int, error) { return 7, nil }); err != nil || v != 7 {
		t.Fatalf("got %d, %v", v, err)
	}
}

func TestParseUintCSV(t *testing.T) {
	got := parseUintCSV("3,0,x,12")
	if len(got) != 2 || got[0] != 3 || got[1] != 12 {
		t.Fatalf("got %v", got)
	}
	if len(parseUintCSV("")) != 0 {
		t.Fatal("empty input should yield empty slice")
	}
}

func TestVoiceTimeFilter(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := voiceTimeFilter(from, time.Time{}); got != "created_at >= '2026-01-01 00:00:00'" {
		t.Fatalf("open: %s", got)
	}
	to := from.Add(time.Hour)
	if got := voiceTimeFilter(from, to); got != "created_at >= '2026-01-01 00:00:00' AND created_at < '2026-01-01 01:00:00'" {
		t.Fatalf("bounded: %s", got)
	}
}

func TestWithLegacyFallback(t *testing.T) {
	ok := func(n int) func() (map[string]int, error) {
		return func() (map[string]int, error) {
			m := map[string]int{}
			for i := 0; i < n; i++ {
				m[string(rune('a'+i))] = i
			}
			return m, nil
		}
	}
	fail := func() (map[string]int, error) { return nil, errors.New("boom") }
	ids := []uint{1}

	if m, err := withLegacyFallback("T", ids, ok(2), ok(5)); err != nil || len(m) != 2 {
		t.Fatalf("aggregated result should win: %v %v", m, err)
	}
	if m, err := withLegacyFallback("T", ids, ok(0), ok(3)); err != nil || len(m) != 3 {
		t.Fatalf("empty aggregated should fall back: %v %v", m, err)
	}
	if m, err := withLegacyFallback("T", ids, fail, ok(3)); err != nil || len(m) != 3 {
		t.Fatalf("failed aggregated should fall back: %v %v", m, err)
	}
	if _, err := withLegacyFallback("T", ids, fail, fail); err == nil {
		t.Fatal("both failing should return an error")
	}
	if m, err := withLegacyFallback("T", ids, ok(0), ok(0)); err != nil || len(m) != 0 {
		t.Fatalf("both empty is no data, not an error: %v %v", m, err)
	}
}
