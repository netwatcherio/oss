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

// voiceFetchConcurrency bounds parallel ClickHouse queries issued by a
// single voice-quality computation. Each query is small (one probe, one
// window), so a handful in flight hides round-trip latency without
// flooding the server.
const voiceFetchConcurrency = 6

// runBounded calls fn(i) for i in [0, n) with at most `limit` calls in
// flight, and returns once all have finished. Calls are skipped once ctx
// is cancelled. fn must only write to its own index of any shared slice.
func runBounded(ctx context.Context, n, limit int, fn func(i int)) {
	if n == 0 {
		return
	}
	if limit <= 0 || limit > n {
		limit = n
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer func() {
				<-sem
				wg.Done()
			}()
			fn(i)
		}(i)
	}
	wg.Wait()
}

// sharedCache is a small TTL cache with singleflight de-duplication.
// Concurrent callers for the same key share one build; a finished build
// is reused until it is older than ttl. Values are shared between
// callers and must be treated as read-only.
type sharedCache[T any] struct {
	ttl     time.Duration
	timeout time.Duration
	mu      sync.Mutex
	entries map[string]sharedCacheEntry[T]
	flight  singleflight.Group
}

type sharedCacheEntry[T any] struct {
	val T
	at  time.Time
}

func newSharedCache[T any](ttl, buildTimeout time.Duration) *sharedCache[T] {
	return &sharedCache[T]{ttl: ttl, timeout: buildTimeout, entries: make(map[string]sharedCacheEntry[T])}
}

// get returns a cached value for key or builds one. The build runs on its
// own context (bounded by the cache's build timeout) so one caller
// disconnecting doesn't fail the build for everyone else waiting on it.
func (c *sharedCache[T]) get(ctx context.Context, key string, build func(ctx context.Context) (T, error)) (T, error) {
	var zero T
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && time.Since(e.at) < c.ttl {
		c.mu.Unlock()
		return e.val, nil
	}
	c.mu.Unlock()

	resCh := c.flight.DoChan(key, func() (v interface{}, err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("build panicked: %v", r)
			}
		}()
		buildCtx, cancel := context.WithTimeout(context.Background(), c.timeout)
		defer cancel()
		val, err := build(buildCtx)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		c.entries[key] = sharedCacheEntry[T]{val: val, at: time.Now()}
		for k, e := range c.entries {
			if time.Since(e.at) > 10*c.ttl {
				delete(c.entries, k)
			}
		}
		c.mu.Unlock()
		return val, nil
	})

	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case res := <-resCh:
		if res.Err != nil {
			return zero, res.Err
		}
		return res.Val.(T), nil
	}
}

// workspaceAnalysisCache shares ComputeWorkspaceAnalysis results across
// the panel's analysis view, the health mesh and report generation. A
// workspace voice report used to recompute the full workspace analysis
// once per agent; with the cache it is computed once per report.
var workspaceAnalysisCache = newSharedCache[*WorkspaceAnalysis](30*time.Second, 2*time.Minute)

// ComputeWorkspaceAnalysisCached is ComputeWorkspaceAnalysis with a 30s
// shared cache keyed by workspace and lookback. The result is shared and
// must not be modified.
func ComputeWorkspaceAnalysisCached(ctx context.Context, ch *sql.DB, pg *gorm.DB, workspaceID uint, lookbackMinutes int) (*WorkspaceAnalysis, error) {
	key := fmt.Sprintf("%d:%d", workspaceID, lookbackMinutes)
	return workspaceAnalysisCache.get(ctx, key, func(bctx context.Context) (*WorkspaceAnalysis, error) {
		return ComputeWorkspaceAnalysis(bctx, ch, pg, workspaceID, lookbackMinutes)
	})
}

// workspaceMeshCache does the same for the health mesh, which the panel
// polls from every open tab.
var workspaceMeshCache = newSharedCache[*WorkspaceHealthMesh](30*time.Second, 2*time.Minute)

// ComputeWorkspaceHealthMeshCached is ComputeWorkspaceHealthMesh with a
// 30s shared cache. The result is shared and must not be modified.
func ComputeWorkspaceHealthMeshCached(ctx context.Context, ch *sql.DB, pg *gorm.DB, workspaceID uint, lookbackMinutes int) (*WorkspaceHealthMesh, error) {
	key := fmt.Sprintf("%d:%d", workspaceID, lookbackMinutes)
	return workspaceMeshCache.get(ctx, key, func(bctx context.Context) (*WorkspaceHealthMesh, error) {
		return ComputeWorkspaceHealthMesh(bctx, ch, pg, workspaceID, lookbackMinutes)
	})
}

// agentVoiceConcurrency bounds how many agents a workspace-wide voice
// report computes at once. Each agent already fans out up to
// voiceFetchConcurrency queries.
const agentVoiceConcurrency = 3

// AgentVoiceResult is one agent's outcome from ComputeAgentsVoiceQuality.
type AgentVoiceResult struct {
	AgentID uint
	Summary *VoiceQualitySummary
	Err     error
}

// ComputeAgentsVoiceQuality runs ComputeAgentVoiceQuality for several
// agents concurrently and returns results in the order of agentIDs.
func ComputeAgentsVoiceQuality(ctx context.Context, db *gorm.DB, ch *sql.DB, agentIDs []uint, from, to time.Time) []AgentVoiceResult {
	out := make([]AgentVoiceResult, len(agentIDs))
	runBounded(ctx, len(agentIDs), agentVoiceConcurrency, func(i int) {
		vq, err := ComputeAgentVoiceQuality(ctx, db, ch, agentIDs[i], from, to)
		out[i] = AgentVoiceResult{AgentID: agentIDs[i], Summary: vq, Err: err}
	})
	for i := range out {
		if out[i].AgentID == 0 && out[i].Err == nil && out[i].Summary == nil {
			// Skipped because ctx was cancelled before it started.
			out[i] = AgentVoiceResult{AgentID: agentIDs[i], Err: ctx.Err()}
		}
	}
	return out
}
