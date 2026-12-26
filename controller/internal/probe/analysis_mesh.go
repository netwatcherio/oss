package probe

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ── Agent Health Mesh ───────────────────────────────────────────────────────
//
// Pairwise agent↔agent health for the workspace, computed from every
// probe running between two agents (PING, MTR, TRAFFICSIM — both
// directions). Link health is based on TRAFFICSIM when available
// (falling back to PING, then MTR as sole signal); MTR never enters the
// base score directly — it applies a bounded penalty instead, so noisy
// last-hop loss readings influence rather than dominate health. Each
// directed link carries its own health vector so asymmetric paths
// render asymmetric ribbons; node health follows the same
// all-probes-both-directions policy the voice report and the per-agent
// analysis use. The output shape feeds a chord diagram directly: nodes
// are the arc segments, links are the ribbons.

// AgentMeshNode is one agent (one chord arc).
type AgentMeshNode struct {
	AgentID   uint         `json:"agent_id"`
	AgentName string       `json:"agent_name"`
	Location  string       `json:"location,omitempty"`
	IsOnline  bool         `json:"is_online"`
	Health    HealthVector `json:"health"`
	LinkCount int          `json:"link_count"`
}

// MeshProbeBreakdown is one probe type's contribution to a mesh link.
type MeshProbeBreakdown struct {
	Type    string       `json:"type"` // PING, MTR, or TRAFFICSIM
	Metrics ProbeMetrics `json:"metrics"`
}

// AgentMeshLink is one directed agent→agent path (one chord ribbon).
type AgentMeshLink struct {
	SourceAgentID   uint                 `json:"source_agent_id"`
	SourceAgentName string               `json:"source_agent_name"`
	TargetAgentID   uint                 `json:"target_agent_id"`
	TargetAgentName string               `json:"target_agent_name"`
	Health          HealthVector         `json:"health"`
	Metrics         ProbeMetrics         `json:"metrics"`
	ProbeTypes      []string             `json:"probe_types"`
	BaseSource      string               `json:"base_source"`   // probe type the health score is based on
	MtrPenalty      float64              `json:"mtr_penalty"`   // points subtracted due to MTR path quality (0-15)
	ProbeMetrics    []MeshProbeBreakdown `json:"probe_metrics"` // per-probe-type metric breakdown
}

// WorkspaceHealthMesh is the full chord-diagram payload.
type WorkspaceHealthMesh struct {
	WorkspaceID   uint            `json:"workspace_id"`
	Nodes         []AgentMeshNode `json:"nodes"`
	Links         []AgentMeshLink `json:"links"`
	OverallHealth HealthVector    `json:"overall_health"`
	GeneratedAt   time.Time       `json:"generated_at"`
}

// ComputeWorkspaceHealthMesh fetches the workspace's inter-agent
// metrics and builds the pairwise health mesh.
func ComputeWorkspaceHealthMesh(ctx context.Context, ch *sql.DB, pg *gorm.DB, workspaceID uint, lookbackMinutes int) (*WorkspaceHealthMesh, error) {
	if lookbackMinutes <= 0 {
		lookbackMinutes = 60
	}
	from := time.Now().UTC().Add(-time.Duration(lookbackMinutes) * time.Minute)

	agents, err := getWorkspaceAgents(ctx, pg, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("get agents: %w", err)
	}

	agentIDs := make([]uint, len(agents))
	for i, a := range agents {
		agentIDs[i] = a.ID
	}

	var (
		pingMetrics    map[string]pingStats
		mtrMetrics     map[string]mtrStats
		trafficMetrics map[string]trafficStats
	)
	fetches := []func(){
		func() { pingMetrics, _ = getWorkspacePingMetrics(ctx, ch, agentIDs, from) },
		func() { mtrMetrics, _ = getWorkspaceMTRMetrics(ctx, ch, pg, agentIDs, from) },
		func() { trafficMetrics, _ = getWorkspaceTrafficSimMetrics(ctx, ch, agentIDs, from) },
	}
	runBounded(ctx, len(fetches), len(fetches), func(i int) { fetches[i]() })

	mesh := buildHealthMesh(agents, pingMetrics, mtrMetrics, trafficMetrics)
	mesh.WorkspaceID = workspaceID
	return mesh, nil
}

// meshPairKey identifies one directed agent→agent path.
type meshPairKey struct {
	src uint
	dst uint
}

// meshTypeAccum accumulates sample-weighted metrics for one probe type
// within one pair. Metrics are never blended across probe types — each
// type keeps its own fidelity.
type meshTypeAccum struct {
	latencySum float64 // Σ latency × samples
	lossSum    float64
	jitterSum  float64
	samples    int
}

// meshPairAccum holds the per-probe-type buckets for one pair.
type meshPairAccum struct {
	byType map[string]*meshTypeAccum
}

func (a *meshTypeAccum) metrics() ProbeMetrics {
	return ProbeMetrics{
		AvgLatency:  a.latencySum / float64(a.samples),
		PacketLoss:  a.lossSum / float64(a.samples),
		JitterAvg:   a.jitterSum / float64(a.samples),
		SampleCount: a.samples,
	}
}

// MTR influence tuning. MTR loss/jitter never enters the base score
// directly — it applies a bounded penalty on top of the TrafficSim (or
// PING fallback) base, scaled by how many MTR samples back it up.
const (
	mtrMaxPenalty      = 15.0 // hard cap on points MTR can subtract
	mtrPenaltyScale    = 0.15 // pressure → points
	mtrFullConfidenceN = 20   // samples needed for full-strength influence
	mtrLossWeight      = 0.7  // loss dominates the pressure signal
	mtrJitterWeight    = 0.3
)

// mtrInfluencePenalty converts MTR path-quality metrics into a bounded
// score penalty (0–mtrMaxPenalty). A few MTR runs barely move the score;
// sustained bad MTR readings subtract up to the cap. Never negative.
func mtrInfluencePenalty(m ProbeMetrics) float64 {
	if m.SampleCount <= 0 {
		return 0
	}
	pressure := (100-scorePacketLoss(m.PacketLoss))*mtrLossWeight +
		(100-jitterToScore(m.JitterAvg))*mtrJitterWeight
	confidence := math.Min(1, float64(m.SampleCount)/mtrFullConfidenceN)
	penalty := pressure * mtrPenaltyScale * confidence
	if penalty > mtrMaxPenalty {
		penalty = mtrMaxPenalty
	}
	if penalty < 0 {
		penalty = 0
	}
	return math.Round(penalty*10) / 10
}

// buildHealthMesh is the pure aggregation step — separated from the
// ClickHouse fetching so it can be unit-tested on plain metric maps.
// Metric map keys are "<srcAgentID>:<target>"; only entries whose
// TargetAgent is another workspace agent become links.
func buildHealthMesh(
	agents []agentInfo,
	pingMetrics map[string]pingStats,
	mtrMetrics map[string]mtrStats,
	trafficMetrics map[string]trafficStats,
) *WorkspaceHealthMesh {
	agentByID := make(map[uint]agentInfo, len(agents))
	for _, a := range agents {
		agentByID[a.ID] = a
	}

	pairs := make(map[meshPairKey]*meshPairAccum)
	accumulate := func(key string, targetAgent uint, probeType string, latency, loss, jitter float64, samples int) {
		if samples <= 0 {
			return
		}
		i := strings.IndexByte(key, ':')
		if i <= 0 {
			return
		}
		var srcID uint64
		if _, err := fmt.Sscanf(key[:i], "%d", &srcID); err != nil {
			return
		}
		src := uint(srcID)
		if _, ok := agentByID[src]; !ok {
			return
		}
		if _, ok := agentByID[targetAgent]; !ok || targetAgent == 0 || targetAgent == src {
			return
		}
		pk := meshPairKey{src: src, dst: targetAgent}
		acc, ok := pairs[pk]
		if !ok {
			acc = &meshPairAccum{byType: make(map[string]*meshTypeAccum)}
			pairs[pk] = acc
		}
		ta, ok := acc.byType[probeType]
		if !ok {
			ta = &meshTypeAccum{}
			acc.byType[probeType] = ta
		}
		w := float64(samples)
		ta.latencySum += latency * w
		ta.lossSum += loss * w
		ta.jitterSum += jitter * w
		ta.samples += samples
	}

	for key, s := range pingMetrics {
		accumulate(key, s.TargetAgent, "PING", s.AvgLatency, s.PacketLoss, 0, s.Count)
	}
	// Pairs whose traceroutes never arrived, with how many were tried.
	deadEndTraces := make(map[meshPairKey]int)
	for key, s := range mtrMetrics {
		accumulate(key, s.TargetAgent, "MTR", s.AvgLatency, s.PacketLoss, s.Jitter, s.Count)
		if s.Count > 0 && s.Reached == 0 {
			var srcID uint64
			if i := strings.IndexByte(key, ':'); i > 0 {
				fmt.Sscanf(key[:i], "%d", &srcID)
			}
			deadEndTraces[meshPairKey{src: uint(srcID), dst: s.TargetAgent}] += s.Count
		}
	}
	for key, s := range trafficMetrics {
		accumulate(key, s.TargetAgent, "TRAFFICSIM", s.AvgRTT, s.PacketLoss, 0, s.Count)
	}

	// Links: one per directed pair, worst health first so the chord
	// renderer can paint problem ribbons on top.
	links := make([]AgentMeshLink, 0, len(pairs))
	// Node rollup: sample-weighted health across every link touching
	// the agent, in either direction — the path toward an agent is as
	// much its health as the paths it originates.
	nodeScoreSum := make(map[uint]float64)
	nodeWeight := make(map[uint]float64)
	nodeLinks := make(map[uint]int)

	for pk, acc := range pairs {
		// Base source priority: TRAFFICSIM is the highest-fidelity signal
		// (real UDP flow with loss/jitter), PING is the fallback base,
		// MTR is only the base when it's the sole signal — otherwise it
		// influences the score via a bounded penalty below.
		baseSource := ""
		for _, candidate := range []string{"TRAFFICSIM", "PING", "MTR"} {
			if _, ok := acc.byType[candidate]; ok {
				baseSource = candidate
				break
			}
		}
		if baseSource == "" {
			continue
		}

		m := acc.byType[baseSource].metrics()
		deadEnd := deadEndTraces[pk]
		var h HealthVector
		if baseSource == "MTR" {
			// Traceroute is the only witness, so whether it arrived matters.
			in := healthInput{Metrics: m, RouteStability: noRouteData}
			if deadEnd > 0 {
				in.Metrics = ProbeMetrics{}
				in.Trace = &traceReach{Traces: deadEnd}
			}
			h = scoreHealth(in)
		} else {
			h = computeHealthVector(m, noRouteData)
		}

		// MTR influence: bounded penalty on top of the base score when
		// MTR isn't itself the base. Keeps noisy last-hop MTR loss out
		// of the score while still letting sustained path problems show.
		var penalty float64
		// A traceroute that dead-ends while the base test gets through only
		// shows the target ignoring traceroute probes: no penalty.
		if baseSource != "MTR" && deadEnd == 0 {
			if mtr, ok := acc.byType["MTR"]; ok {
				penalty = mtrInfluencePenalty(mtr.metrics())
			}
		}
		if penalty > 0 {
			h.OverallHealth = clampScore(h.OverallHealth - penalty)
			h.Grade = gradeFromScore(h.OverallHealth)
		}

		types := make([]string, 0, len(acc.byType))
		breakdown := make([]MeshProbeBreakdown, 0, len(acc.byType))
		totalSamples := 0
		for t, ta := range acc.byType {
			types = append(types, t)
			breakdown = append(breakdown, MeshProbeBreakdown{Type: t, Metrics: ta.metrics()})
			totalSamples += ta.samples
		}
		sort.Strings(types)
		sort.Slice(breakdown, func(i, j int) bool { return breakdown[i].Type < breakdown[j].Type })
		// Total samples across every probe type on this path — used for
		// ribbon width and node weighting.
		m.SampleCount = totalSamples

		links = append(links, AgentMeshLink{
			SourceAgentID:   pk.src,
			SourceAgentName: agentByID[pk.src].Name,
			TargetAgentID:   pk.dst,
			TargetAgentName: agentByID[pk.dst].Name,
			Health:          h,
			Metrics:         m,
			ProbeTypes:      types,
			BaseSource:      baseSource,
			MtrPenalty:      penalty,
			ProbeMetrics:    breakdown,
		})

		w := float64(totalSamples)
		for _, id := range []uint{pk.src, pk.dst} {
			nodeScoreSum[id] += h.OverallHealth * w
			nodeWeight[id] += w
			nodeLinks[id]++
		}
	}

	sort.Slice(links, func(i, j int) bool {
		if links[i].Health.OverallHealth != links[j].Health.OverallHealth {
			return links[i].Health.OverallHealth < links[j].Health.OverallHealth
		}
		if links[i].SourceAgentID != links[j].SourceAgentID {
			return links[i].SourceAgentID < links[j].SourceAgentID
		}
		return links[i].TargetAgentID < links[j].TargetAgentID
	})

	nodes := make([]AgentMeshNode, 0, len(agents))
	var overallSum, overallWeight float64
	for _, a := range agents {
		n := AgentMeshNode{
			AgentID:   a.ID,
			AgentName: a.Name,
			Location:  a.Location,
			IsOnline:  time.Since(a.LastSeenAt) < time.Minute,
			LinkCount: nodeLinks[a.ID],
		}
		if w := nodeWeight[a.ID]; w > 0 {
			score := clampScore(nodeScoreSum[a.ID] / w)
			n.Health = HealthVector{
				OverallHealth:  score,
				Grade:          gradeFromScore(score),
				RouteStability: 100,
				MosScore:       1.0,
			}
			overallSum += score
			overallWeight++
		} else {
			n.Health = HealthVector{Grade: "unknown", RouteStability: 100, MosScore: 1.0}
		}
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].AgentID < nodes[j].AgentID })

	overall := HealthVector{Grade: "unknown", RouteStability: 100, MosScore: 1.0}
	if overallWeight > 0 {
		score := clampScore(overallSum / overallWeight)
		overall = HealthVector{
			OverallHealth:  score,
			Grade:          gradeFromScore(score),
			RouteStability: 100,
			MosScore:       1.0,
		}
	}

	return &WorkspaceHealthMesh{
		Nodes:         nodes,
		Links:         links,
		OverallHealth: overall,
		GeneratedAt:   time.Now().UTC(),
	}
}
