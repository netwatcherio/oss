package probe

import (
	"context"
	"testing"
	"time"
)

func TestNetInfoCacheKeepsNewest(t *testing.T) {
	const id = 987654
	now := time.Now()
	rememberNetInfo(id, "1.1.1.1", nil, now)
	rememberNetInfo(id, "2.2.2.2", nil, now.Add(-time.Hour)) // older report arriving late
	e, ok := cachedNetInfo(id)
	if !ok || e.publicIP != "1.1.1.1" {
		t.Fatalf("got %+v, want newest 1.1.1.1", e)
	}
	rememberNetInfo(id, "3.3.3.3", nil, now.Add(time.Minute))
	if e, _ := cachedNetInfo(id); e.publicIP != "3.3.3.3" {
		t.Fatalf("got %+v, want 3.3.3.3", e)
	}
}

// A cached entry must be served without touching ClickHouse (nil db).
func TestLatestNetInfoServedFromCache(t *testing.T) {
	const id = 987655
	rememberNetInfo(id, "4.4.4.4", nil, time.Now())
	e, err := latestNetInfo(context.Background(), nil, id)
	if err != nil || e.publicIP != "4.4.4.4" {
		t.Fatalf("got %+v err=%v", e, err)
	}
}

func TestNetInfoMissIsRemembered(t *testing.T) {
	const id = 987656
	rememberNetInfoMiss(id)
	if _, err := latestNetInfo(context.Background(), nil, id); err == nil {
		t.Fatal("expected a no-netinfo error from the remembered miss")
	}
	// A report arriving later replaces the miss.
	rememberNetInfo(id, "5.5.5.5", nil, time.Now())
	if e, err := latestNetInfo(context.Background(), nil, id); err != nil || e.publicIP != "5.5.5.5" {
		t.Fatalf("got %+v err=%v", e, err)
	}
}
