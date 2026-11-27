package probe

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

// matrixCacheTTL is how long a built connectivity matrix is reused. The panel
// refreshes every 30s from every open tab; each build scans a large share of
// probe_data in ClickHouse, so tabs share one build instead of each paying
// for it.
const matrixCacheTTL = 30 * time.Second

// matrixBuildTimeout bounds a shared build independently of any one request,
// so a client that disconnects doesn't fail the build for everyone waiting.
const matrixBuildTimeout = 60 * time.Second

type matrixCacheEntry struct {
	matrix *ConnectivityMatrix
	at     time.Time
}

// buildMatrix is the uncached builder; a variable so tests can stub it.
var buildMatrix = GetWorkspaceConnectivityMatrix

var (
	matrixCacheMu sync.Mutex
	matrixCache   = make(map[string]matrixCacheEntry)
	matrixFlight  singleflight.Group
)

// GetWorkspaceConnectivityMatrixCached returns the workspace's connectivity
// matrix, reusing a build younger than matrixCacheTTL and collapsing
// concurrent builds for the same workspace and lookback into one.
//
// The returned matrix is shared between callers and must not be modified.
func GetWorkspaceConnectivityMatrixCached(ctx context.Context, ch *sql.DB, pg *gorm.DB, workspaceID uint, lookbackMinutes int) (*ConnectivityMatrix, error) {
	key := fmt.Sprintf("%d:%d", workspaceID, lookbackMinutes)

	matrixCacheMu.Lock()
	if e, ok := matrixCache[key]; ok && time.Since(e.at) < matrixCacheTTL {
		matrixCacheMu.Unlock()
		return e.matrix, nil
	}
	matrixCacheMu.Unlock()

	ch2 := matrixFlight.DoChan(key, func() (interface{}, error) {
		buildCtx, cancel := context.WithTimeout(context.Background(), matrixBuildTimeout)
		defer cancel()
		m, err := buildMatrix(buildCtx, ch, pg, workspaceID, lookbackMinutes)
		if err != nil {
			return nil, err
		}
		matrixCacheMu.Lock()
		matrixCache[key] = matrixCacheEntry{matrix: m, at: time.Now()}
		// Drop expired entries so lookbacks no one uses any more don't linger.
		for k, e := range matrixCache {
			if time.Since(e.at) > 10*matrixCacheTTL {
				delete(matrixCache, k)
			}
		}
		matrixCacheMu.Unlock()
		return m, nil
	})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch2:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.(*ConnectivityMatrix), nil
	}
}
