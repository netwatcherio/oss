package probe

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// netInfoMissRetry is how long a "no NETINFO at all" result is remembered
// before ClickHouse is asked again.
const netInfoMissRetry = 5 * time.Minute

// A cached report older than netInfoRecheckAge is looked up again in
// ClickHouse, at most once per netInfoRecheckEvery per agent.
const (
	netInfoRecheckAge   = 10 * time.Minute
	netInfoRecheckEvery = time.Minute
)

// errNoNetInfo means the agent has never reported NETINFO.
var errNoNetInfo = errors.New("no netinfo payload found")

// netInfoEntry is the part of an agent's latest NETINFO that probe expansion
// needs: its public address and when the agent measured it.
type netInfoEntry struct {
	found     bool
	publicIP  string
	geo       *GeoInfo  // nil if the agent reported no location
	createdAt time.Time // agent-side timestamp of the NETINFO report
	checkedAt time.Time // when ClickHouse was last asked (a miss, or a re-check of an old report)
}

// netInfoCache holds each agent's latest NETINFO in memory.
//
// Probe expansion used to run one ClickHouse query per AGENT probe on every
// probe_get. A TrafficSim server with dozens of clients spent minutes per
// request, which blocked that agent's websocket read loop and built an
// ever-growing backlog of its posts. The cache is filled on NETINFO ingest
// and, for agents not seen since startup, from one ClickHouse lookup.
var netInfoCache = struct {
	sync.RWMutex
	m map[uint]netInfoEntry
}{m: make(map[uint]netInfoEntry)}

// rememberNetInfo records a NETINFO report, keeping only the newest one.
func rememberNetInfo(agentID uint, publicIP string, geo *GeoInfo, createdAt time.Time) {
	if agentID == 0 {
		return
	}
	netInfoCache.Lock()
	defer netInfoCache.Unlock()
	if cur, ok := netInfoCache.m[agentID]; ok && cur.found && cur.createdAt.After(createdAt) {
		return
	}
	var g *GeoInfo
	if geo != nil {
		cp := *geo
		g = &cp
	}
	netInfoCache.m[agentID] = netInfoEntry{found: true, publicIP: publicIP, geo: g, createdAt: createdAt, checkedAt: netInfoCache.m[agentID].checkedAt}
}

func cachedNetInfo(agentID uint) (netInfoEntry, bool) {
	netInfoCache.RLock()
	defer netInfoCache.RUnlock()
	e, ok := netInfoCache.m[agentID]
	return e, ok
}

// markNetInfoChecked records that an old cached report was just re-checked.
func markNetInfoChecked(agentID uint) {
	netInfoCache.Lock()
	defer netInfoCache.Unlock()
	if cur, ok := netInfoCache.m[agentID]; ok && cur.found {
		cur.checkedAt = time.Now()
		netInfoCache.m[agentID] = cur
	}
}

func rememberNetInfoMiss(agentID uint) {
	netInfoCache.Lock()
	defer netInfoCache.Unlock()
	if cur, ok := netInfoCache.m[agentID]; ok && cur.found {
		return // a report arrived meanwhile
	}
	netInfoCache.m[agentID] = netInfoEntry{checkedAt: time.Now()}
}

// latestNetInfo returns the agent's latest NETINFO public address, from the
// cache when possible.
func latestNetInfo(ctx context.Context, ch *sql.DB, agentID uint) (netInfoEntry, error) {
	stale, haveStale := netInfoEntry{}, false
	if e, ok := cachedNetInfo(agentID); ok {
		if e.found {
			if time.Since(e.createdAt) < netInfoRecheckAge || time.Since(e.checkedAt) < netInfoRecheckEvery {
				return e, nil
			}
			// The cached report is old. Ingest refreshes the cache only on
			// the controller instance the agent is connected to, so another
			// instance would otherwise keep serving its first lookup forever
			// and eventually reject it as too stale.
			stale, haveStale = e, true
		} else if time.Since(e.checkedAt) < netInfoMissRetry {
			return e, fmt.Errorf("%w for agent %d", errNoNetInfo, agentID)
		}
	}

	rec, err := GetLatestNetInfoForAgent(ctx, ch, uint64(agentID), nil)
	if haveStale {
		markNetInfoChecked(agentID)
	}
	if err != nil {
		if haveStale {
			return stale, nil
		}
		return netInfoEntry{}, err
	}
	if rec == nil || rec.Payload == nil {
		if haveStale {
			return stale, nil
		}
		rememberNetInfoMiss(agentID)
		return netInfoEntry{}, fmt.Errorf("%w for agent %d", errNoNetInfo, agentID)
	}
	if rec.AgentID != agentID {
		return netInfoEntry{}, fmt.Errorf("agent mismatch: requested %d, got %d", agentID, rec.AgentID)
	}

	var p netInfoPayload
	if err := json.Unmarshal(rec.Payload, &p); err != nil {
		if haveStale {
			return stale, nil
		}
		return netInfoEntry{}, err
	}
	rememberNetInfo(agentID, p.PublicAddress, p.Geo, rec.CreatedAt)
	e, _ := cachedNetInfo(agentID)
	return e, nil
}

// netInfoForAgents returns the latest NETINFO (address and location) reported
// since `since` for each agent. Agents in the in-memory cache are answered
// from it; only agents not seen since controller startup hit ClickHouse.
func netInfoForAgents(ctx context.Context, ch *sql.DB, agentIDs []uint, since time.Time) map[uint]*netInfoPayload {
	out := make(map[uint]*netInfoPayload, len(agentIDs))
	var missing []uint
	for _, id := range agentIDs {
		e, ok := cachedNetInfo(id)
		switch {
		case ok && e.found && !e.createdAt.Before(since):
			out[id] = &netInfoPayload{PublicAddress: e.publicIP, Geo: e.geo, Timestamp: e.createdAt}
		case ok && e.found:
			// Known, but older than the window: same answer ClickHouse would give.
		default:
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 && ch != nil {
		for id, p := range getLatestNetInfoForAgents(ctx, ch, missing, since) {
			out[id] = p
			if !p.Timestamp.IsZero() {
				rememberNetInfo(id, p.PublicAddress, p.Geo, p.Timestamp)
			}
		}
	}
	return out
}
