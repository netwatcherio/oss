package probe

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Incident causes. A cause is only set when the data supports it; an
// incident with nothing to go on keeps an empty cause and its generic
// explanation.
const (
	// The reporting agent sent no system reports during the gap.
	CauseAgentOffline = "agent_offline"
	// Several of the agent's paths went quiet together and there are no
	// system reports to confirm or rule out that it was down.
	CauseAgentLikelyOffline = "agent_offline_likely"
	// The reporting agent was up; the agent at the far end sent nothing.
	CauseFarEndOffline = "far_end_offline"
	// The reporting agent was up and the far end was not known to be
	// down: only this path's results stopped.
	CausePathDown = "path_down"
	// The agent kept sending system reports while several of its paths
	// were quiet.
	CauseProbesStopped = "probes_stopped"
	// Every packet was lost for a stretch.
	CauseUnreachable = "unreachable"
	// Both directions of the path degraded at the same time.
	CauseBothDirections = "both_directions"
	// The other direction stayed clean throughout.
	CauseOneDirection = "one_direction"
	// Most of the agent's paths, to different destinations, degraded at
	// the same time.
	CauseAgentSide = "agent_side"
)

// CauseLabel is the short name of a cause, for a chip or a table cell.
func CauseLabel(cause string) string {
	switch cause {
	case CauseAgentOffline:
		return "Reporting agent offline"
	case CauseAgentLikelyOffline:
		return "Reporting agent likely offline"
	case CauseFarEndOffline:
		return "Far-end agent offline"
	case CausePathDown:
		return "Agent up, path quiet"
	case CauseProbesStopped:
		return "Agent up, probes quiet"
	case CauseUnreachable:
		return "Far end unreachable"
	case CauseBothDirections:
		return "Both directions at once"
	case CauseOneDirection:
		return "One direction only"
	case CauseAgentSide:
		return "Agent's own connection"
	}
	return ""
}

// causeExplanation says what the evidence was and what it points at.
// Empty for an unknown cause, which keeps the generic text.
func causeExplanation(cause, kind string) string {
	switch cause {
	case CauseAgentOffline:
		return "The reporting agent also sent no system reports during the gap, so the agent itself was offline or cut off from the controller. The path may have been fine."
	case CauseFarEndOffline:
		if kind == EpisodeOutage {
			return "The reporting agent kept sending system reports, so it was running. The agent at the far end sent nothing at all during the gap: the far end was offline."
		}
		return "Every packet was lost while the agent at the far end sent nothing at all: the far end was offline, not just hard to reach."
	case CausePathDown:
		return "The reporting agent kept sending system reports through the gap, so it was running and connected to the controller. Only this path's results stopped: the probe could not complete, or it was paused."
	case CauseUnreachable:
		return "At the worst every packet was lost: the far end was unreachable for that stretch, not merely degraded. The reporting agent kept running, so the break was on the path or at the target."
	case CauseBothDirections:
		return "Both directions degraded at the same times. That points at something they share: the link itself or a device both directions cross, rather than one site's upload."
	case CauseAgentSide:
		return "Most of this agent's paths degraded at the same times, to different destinations. What they share is the agent's own site: its internet connection, router or local network."
	case CauseOneDirection:
		return "Only this direction was affected; the other direction stayed clean through the same times. That points at the sending side's upload or a one-way route, not the whole link."
	}
	return ""
}

// heartbeatBucket is the granularity agent liveness is judged at.
const heartbeatBucket = 5 * time.Minute

// Liveness of an agent over a stretch of time, from its system reports.
const (
	liveUnknown = iota
	liveUp
	liveDown
)

// agentHeartbeats records in which five-minute buckets each agent sent a
// system report.
type agentHeartbeats struct {
	from, to time.Time
	seen     map[uint]map[int64]bool
}

// regular reports whether the agent, while it is up, sends a system
// report in nearly every bucket. Only then does a bucket without one mean
// anything. It is judged over the hours in which the agent reported at
// all, so the downtime being diagnosed does not count against it.
func (h *agentHeartbeats) regular(agentID uint) bool {
	if h == nil {
		return false
	}
	hours := make(map[int64]int)
	for b := range h.seen[agentID] {
		hours[b/3600]++
	}
	if len(hours) < 2 {
		return false
	}
	perHour := int(time.Hour / heartbeatBucket)
	return len(h.seen[agentID])*10 >= len(hours)*perHour*8
}

// state judges whether the agent was up between start and end. An agent
// is only called down when it normally reports at this granularity, so an
// agent with a slow or missing system probe reads as unknown, not down.
func (h *agentHeartbeats) state(agentID uint, start, end time.Time) int {
	if h == nil || agentID == 0 || len(h.seen[agentID]) == 0 {
		return liveUnknown
	}
	first := start.UTC().Truncate(heartbeatBucket)
	var buckets, present int
	for t := first; t.Before(end); t = t.Add(heartbeatBucket) {
		buckets++
		if h.seen[agentID][t.Unix()] {
			present++
		}
	}
	switch {
	case buckets == 0:
		return liveUnknown
	case present*2 >= buckets:
		return liveUp
	case present == 0 && h.regular(agentID):
		return liveDown
	case present*5 <= buckets && buckets >= 6 && h.regular(agentID):
		// A long gap with a stray report at its edge is still a gap.
		return liveDown
	}
	return liveUnknown
}

// fetchAgentHeartbeats reads when each agent sent system reports in the
// window. Best-effort: on any failure it returns nil and causes that need
// it stay unset.
func fetchAgentHeartbeats(ctx context.Context, db *gorm.DB, ch *sql.DB, agentIDs []uint, from, to time.Time) *agentHeartbeats {
	if db == nil || ch == nil || len(agentIDs) == 0 {
		return nil
	}
	// System reports are built in and stored under probe 0; an agent may
	// also have a SYSINFO probe of its own.
	probeIDs := []uint{0}
	var own []uint
	if err := db.WithContext(ctx).Table("probes").
		Where("type = ? AND agent_id IN ? AND deleted_at IS NULL", "SYSINFO", agentIDs).
		Pluck("id", &own).Error; err == nil {
		probeIDs = append(probeIDs, own...)
	}
	q := fmt.Sprintf(`
SELECT agent_id, toUnixTimestamp(toStartOfInterval(created_at, INTERVAL %d MINUTE)) AS b
FROM probe_data
WHERE type = 'SYSINFO'
  AND probe_id IN (%s)
  AND agent_id IN (%s)
  AND %s
GROUP BY agent_id, b
`, int(heartbeatBucket/time.Minute), agentIDInList(probeIDs), agentIDInList(agentIDs), voiceTimeFilter(from, to))
	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		log.WithError(err).Warn("[voice] agent heartbeat query failed")
		return nil
	}
	defer rows.Close()
	h := &agentHeartbeats{from: from.UTC(), to: to.UTC(), seen: make(map[uint]map[int64]bool)}
	for rows.Next() {
		var agentID, bucket uint64
		if err := rows.Scan(&agentID, &bucket); err != nil {
			continue
		}
		m := h.seen[uint(agentID)]
		if m == nil {
			m = make(map[int64]bool)
			h.seen[uint(agentID)] = m
		}
		m[int64(bucket)] = true
	}
	return h
}

// directionEpisodes is one direction's detected episodes, with what is
// needed to work out their cause.
type directionEpisodes struct {
	episodes []VoiceEpisode
	coverage float64
	reporter uint // agent that reports this direction
	farEnd   uint // agent at the other end, 0 when the target is not an agent
	// measured is false for a direction known only from traceroutes, which
	// show that it reported but not how well.
	measured bool
	other    *directionEpisodes
}

func overlaps(a, b VoiceEpisode) bool {
	return a.Start.Before(b.End) && b.Start.Before(a.End)
}

// labelEpisodeCauses sets the cause of each episode where the evidence
// supports one.
func labelEpisodeCauses(dirs []*directionEpisodes, hb *agentHeartbeats) {
	byReporter := make(map[uint][]*directionEpisodes)
	for _, d := range dirs {
		byReporter[d.reporter] = append(byReporter[d.reporter], d)
	}
	// sharedByAgent reports whether most of the reporter's paths were
	// degraded while this episode ran. It needs at least three paths: with
	// two, "most" is both, which a shared far end explains as well.
	sharedByAgent := func(d *directionEpisodes, e *VoiceEpisode) bool {
		var peers []*directionEpisodes
		for _, p := range byReporter[d.reporter] {
			if p.measured {
				peers = append(peers, p)
			}
		}
		if d.reporter == 0 || len(peers) < 3 {
			return false
		}
		hit := 1
		for _, p := range peers {
			if p == d {
				continue
			}
			for _, o := range p.episodes {
				if o.Kind != EpisodeOutage && overlaps(*e, o) {
					hit++
					break
				}
			}
		}
		return hit*3 >= len(peers)*2
	}
	for _, d := range dirs {
		for i := range d.episodes {
			e := &d.episodes[i]
			switch e.Kind {
			case EpisodeOutage:
				switch hb.state(d.reporter, e.Start, e.End) {
				case liveDown:
					e.Cause = CauseAgentOffline
				case liveUp:
					e.Cause = CausePathDown
					if hb.state(d.farEnd, e.Start, e.End) == liveDown {
						e.Cause = CauseFarEndOffline
					}
				}
			case EpisodeLoss, EpisodeJitter, EpisodeLatency:
				if sharedByAgent(d, e) {
					e.Cause = CauseAgentSide
					continue
				}
				if e.Kind == EpisodeLoss && e.Peak >= 99.5 {
					e.Cause = CauseUnreachable
					if hb.state(d.farEnd, e.Start, e.End) == liveDown {
						e.Cause = CauseFarEndOffline
					}
					continue
				}
				if d.other == nil {
					continue
				}
				e.Cause = CauseOneDirection
				for _, o := range d.other.episodes {
					if !overlaps(*e, o) {
						continue
					}
					if o.Kind == EpisodeOutage {
						// The other direction was not reporting, so it
						// cannot vouch for or against this one.
						e.Cause = ""
					} else {
						e.Cause = CauseBothDirections
					}
					break
				}
			}
		}
	}
}

// dominantCause is the cause behind at least half of the time in a set of
// episodes, or empty when no single cause accounts for that much.
func dominantCause(eps []VoiceEpisode) string {
	byCause := make(map[string]time.Duration)
	var best string
	var total time.Duration
	for _, e := range eps {
		total += e.Duration()
		if e.Cause == "" {
			continue
		}
		byCause[e.Cause] += e.Duration()
		if best == "" || byCause[e.Cause] > byCause[best] {
			best = e.Cause
		}
	}
	// One explained episode among twenty does not explain the incident.
	if best == "" || byCause[best]*2 < total {
		return ""
	}
	return best
}
