package probe

import (
	"context"
	"database/sql"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
)

func stubMatrixBuilder(t *testing.T, delay time.Duration) *int32 {
	t.Helper()
	var calls int32
	orig := buildMatrix
	buildMatrix = func(ctx context.Context, ch *sql.DB, pg *gorm.DB, ws uint, lookback int) (*ConnectivityMatrix, error) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(delay)
		return &ConnectivityMatrix{WorkspaceID: ws, GeneratedAt: time.Now()}, nil
	}
	t.Cleanup(func() {
		buildMatrix = orig
		matrixCacheMu.Lock()
		matrixCache = make(map[string]matrixCacheEntry)
		matrixCacheMu.Unlock()
	})
	return &calls
}

func TestMatrixCacheCollapsesConcurrentRequests(t *testing.T) {
	calls := stubMatrixBuilder(t, 100*time.Millisecond)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := GetWorkspaceConnectivityMatrixCached(context.Background(), nil, nil, 2, 15); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := atomic.LoadInt32(calls); got != 1 {
		t.Fatalf("builder ran %d times for 10 concurrent tabs, want 1", got)
	}
	// Within the TTL, a later request is served from cache.
	if _, err := GetWorkspaceConnectivityMatrixCached(context.Background(), nil, nil, 2, 15); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(calls); got != 1 {
		t.Fatalf("builder ran %d times, want cached result", got)
	}
	// A different lookback is a different matrix.
	if _, err := GetWorkspaceConnectivityMatrixCached(context.Background(), nil, nil, 2, 60); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(calls); got != 2 {
		t.Fatalf("builder ran %d times, want 2 after new lookback", got)
	}
}

func TestMatrixCacheCancelledCallerDoesNotFailBuild(t *testing.T) {
	calls := stubMatrixBuilder(t, 100*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := GetWorkspaceConnectivityMatrixCached(ctx, nil, nil, 3, 15); err == nil {
		t.Fatal("cancelled caller should get an error")
	}
	m, err := GetWorkspaceConnectivityMatrixCached(context.Background(), nil, nil, 3, 15)
	if err != nil || m.WorkspaceID != 3 {
		t.Fatalf("got %+v err=%v", m, err)
	}
	if got := atomic.LoadInt32(calls); got != 1 {
		t.Fatalf("builder ran %d times, want 1 shared build", got)
	}
}
