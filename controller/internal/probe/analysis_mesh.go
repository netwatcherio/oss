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
	// Paths this agent tests, and paths other agents test toward it.
	OutCount int `json:"out_count"`
	InCount  int `json:"in_count"`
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
	// FaultAt is "source" or "destination" when the path is failing because
	// of that end: the other end's remaining paths are fine. Such a path
	// counts against that end only.
	FaultAt string `json:"fault_at,omitempty"`
	// Outage is set when the path's results end in an outage.
	Outage *PathOutage `json:"outage,omitempty"`
}

// MeshFault is an agent whose paths fail while its peers' other paths work.
type MeshFault struct {
	AgentID   uint   `json:"agent_id"`
	AgentName string `json:"agent_name"`
	// Failing is how many of the paths touching the agent are failing
	// because of it, out of Total paths that touch it.
	Failing int `json:"failing"`
	Total   int `json:"total"`
	// The same, split by direction: paths that test the agent, and paths it tests.
	InFailing  int `json:"in_failing"`
	InTotal    int `json:"in_total"`
	OutFailing int `json:"out_failing"`
	OutTotal   int `json:"out_total"`
}

// WorkspaceHealthMesh is the full chord-diagram payload.
type WorkspaceHealthMesh struct {
	WorkspaceID   uint            `json:"workspace_id"`
	Nodes         []AgentMeshNode `json:"nodes"`
	Links         []AgentMeshLink `json:"links"`
	Faults        []MeshFault     `json:"faults"`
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

	// How each pair's results end, per probe type.
	outages := make(map[meshPairKey]map[string]*PathOutage)
	noteOutage := func(key string, targetAgent uint, probeType string, o *PathOutage) {
		if o == nil {
			return
		}
		var srcID uint64
		if i := strings.IndexByte(key, ':'); i > 0 {
			fmt.Sscanf(key[:i], "%d", &srcID)
		}
		pk := meshPairKey{src: uint(srcID), dst: targetAgent}
		if outages[pk] == nil {
			outages[pk] = make(map[string]*PathOutage)
		}
		outages[pk][probeType] = o
	}
	online := func(id uint) bool { return time.Since(agentByID[id].LastSeenAt) < time.Minute }

	for key, s := range pingMetrics {
		accumulate(key, s.TargetAgent, "PING", s.AvgLatency, s.PacketLoss, 0, s.Count)
		noteOutage(key, s.TargetAgent, "PING", s.Outage)
	}
	// Pairs whose traceroutes never arrived, with how many were tried.
	deadEndTraces := make(map[meshPairKey]int)
	for key, s := range mtrMetrics {
		accumulate(key, s.TargetAgent, "MTR", s.AvgLatency, s.PacketLoss, s.Jitter, s.Count)
		// Only read when traceroute is the pair's sole test, so there is no
		// other test to weigh it against.
		noteOutage(key, s.TargetAgent, "MTR", s.Outage)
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
		noteOutage(key, s.TargetAgent, "TRAFFICSIM", s.Outage)
	}

	// Links: one per directed pair, worst health first so the chord
	// renderer can paint problem ribbons on top.
	links := make([]AgentMeshLink, 0, len(pairs))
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

		// How the period ends outranks its average: a path that stopped
		// answering, or whose agent stopped reporting, is not working now.
		outage := outages[pk][baseSource]
		faultAt := ""
		if outage != nil {
			switch outage.Kind {
			case outageUnanswered:
				h = applyOutage(h, outage)
				if !online(pk.dst) {
					// The far end is an agent that is itself offline.
					faultAt = "destination"
					h.Summary = fmt.Sprintf("No replies for the last %s: %s is offline.", minutesPhrase(outage.Minutes), agentByID[pk.dst].Name)
				}
			case outageSilent:
				if !online(pk.src) {
					// Its last figures describe a time that has passed.
					h = HealthVector{
						RouteStability: 100, MosScore: 1.0, OverallHealth: 0, Grade: gradeFromScore(0), LimitedBy: "outage",
						Summary: fmt.Sprintf("No results for the last %s: %s is offline, so it is not testing this path.", minutesPhrase(outage.Minutes), agentByID[pk.src].Name),
					}
					faultAt = "source"
				} else {
					// The agent is up but this test went quiet, most likely
					// because it was removed. Keep the score, and say so.
					h.Summary = strings.TrimSpace(h.Summary + fmt.Sprintf(" No results for the last %s, so this describes the path before then.", minutesPhrase(outage.Minutes)))
				}
			}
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
			FaultAt:         faultAt,
			Outage:          outage,
		})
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

	faults := attributeMeshFaults(links)

	nodes := make([]AgentMeshNode, 0, len(agents))
	var scores []float64
	troubledNodes := 0
	for _, a := range agents {
		n := AgentMeshNode{
			AgentID:   a.ID,
			AgentName: a.Name,
			Location:  a.Location,
			IsOnline:  time.Since(a.LastSeenAt) < time.Minute,
		}
		for i := range links {
			if links[i].SourceAgentID == a.ID {
				n.OutCount++
			}
			if links[i].TargetAgentID == a.ID {
				n.InCount++
			}
		}
		n.LinkCount = n.OutCount + n.InCount
		n.Health = scoreMeshNode(a.ID, links)
		if n.Health.Grade != "unknown" {
			scores = append(scores, n.Health.OverallHealth)
			if n.Health.OverallHealth < 55 {
				troubledNodes++
			}
		}
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].AgentID < nodes[j].AgentID })

	return &WorkspaceHealthMesh{
		Nodes:         nodes,
		Links:         links,
		Faults:        faults,
		OverallHealth: scoreMesh(scores, troubledNodes, links, faults),
		GeneratedAt:   time.Now().UTC(),
	}
}

// attributeMeshFaults decides which end a failing path belongs to, so that one
// broken agent does not pull down every peer that can see it. links must be
// final: FaultAt is set in place.
//
// A path is failing under failingPathScore. It belongs to one end when:
//   - at least three agents test toward that agent and two thirds of them
//     fail (destination), or that agent tests at least three and fails to
//     reach two thirds (source); or
//   - most of that agent's other paths are in trouble too, while most of the
//     other end's remaining paths work.
//
// Anything else is left unattributed and counts against both ends.
func attributeMeshFaults(links []AgentMeshLink) []MeshFault {
	failing := func(l *AgentMeshLink) bool { return l.Health.OverallHealth < failingPathScore }

	type tally struct{ in, inFail, out, outFail int }
	t := map[uint]*tally{}
	get := func(id uint) *tally {
		if t[id] == nil {
			t[id] = &tally{}
		}
		return t[id]
	}
	for i := range links {
		l := &links[i]
		get(l.SourceAgentID).out++
		get(l.TargetAgentID).in++
		if failing(l) {
			get(l.SourceAgentID).outFail++
			get(l.TargetAgentID).inFail++
		}
	}
	most := func(fail, total int) bool { return total >= sharedFaultMinAgents && fail*3 >= total*2 }

	// First the broad failures, where direction says which end it is.
	for i := range links {
		l := &links[i]
		// An end known to be offline is already charged with the path.
		if !failing(l) || l.FaultAt != "" {
			continue
		}
		src, dst := get(l.SourceAgentID), get(l.TargetAgentID)
		dstBad := most(dst.inFail, dst.in)
		srcBad := most(src.outFail, src.out)
		switch {
		case dstBad && !srcBad:
			l.FaultAt = "destination"
		case srcBad && !dstBad:
			l.FaultAt = "source"
		}
	}

	// Then the odd one out: an agent whose other paths are mostly in trouble,
	// facing a peer whose other paths mostly work. Paths already charged to
	// their far end say nothing about the near one and are not counted.
	type rest struct{ n, bad int }
	// role limits the count to paths the agent sources ("out") or receives
	// ("in"); "" counts both.
	others := func(id uint, skip int, role string) rest {
		var r rest
		for i := range links {
			l := &links[i]
			isSrc, isDst := l.SourceAgentID == id, l.TargetAgentID == id
			if i == skip || (!isSrc && !isDst) || (role == "out" && !isSrc) || (role == "in" && !isDst) {
				continue
			}
			if (isSrc && l.FaultAt == "destination") || (isDst && l.FaultAt == "source") {
				continue
			}
			r.n++
			if l.Health.OverallHealth < 55 {
				r.bad++
			}
		}
		return r
	}
	// The sound end is judged on paths in the same direction as this one
	// when it has enough of them: an agent can send well and receive badly.
	soundSide := func(id uint, skip int, role string) rest {
		if r := others(id, skip, role); r.n >= 2 {
			return r
		}
		return others(id, skip, "")
	}
	struggling := func(r rest) bool { return r.n == 0 || r.bad*3 >= r.n*2 }
	sound := func(r rest) bool { return r.n >= 2 && r.bad*3 <= r.n }
	decided := make([]string, len(links))
	for i := range links {
		l := &links[i]
		if !failing(l) || l.FaultAt != "" {
			continue
		}
		src, dst := get(l.SourceAgentID), get(l.TargetAgentID)
		if most(dst.inFail, dst.in) || most(src.outFail, src.out) {
			continue // both ends fail broadly: no one end to blame
		}
		switch {
		case struggling(others(l.TargetAgentID, i, "")) && sound(soundSide(l.SourceAgentID, i, "out")):
			decided[i] = "destination"
		case struggling(others(l.SourceAgentID, i, "")) && sound(soundSide(l.TargetAgentID, i, "in")):
			decided[i] = "source"
		}
	}
	for i, d := range decided {
		if d != "" {
			links[i].FaultAt = d
		}
	}

	names := map[uint]string{}
	inFail, outFail := map[uint]int{}, map[uint]int{}
	for i := range links {
		l := &links[i]
		names[l.SourceAgentID], names[l.TargetAgentID] = l.SourceAgentName, l.TargetAgentName
		switch l.FaultAt {
		case "destination":
			inFail[l.TargetAgentID]++
		case "source":
			outFail[l.SourceAgentID]++
		}
	}
	faults := make([]MeshFault, 0, len(inFail)+len(outFail))
	for id, x := range t {
		if inFail[id]+outFail[id] == 0 {
			continue
		}
		faults = append(faults, MeshFault{
			AgentID: id, AgentName: names[id],
			Failing: inFail[id] + outFail[id], Total: x.in + x.out,
			InFailing: inFail[id], InTotal: x.in, OutFailing: outFail[id], OutTotal: x.out,
		})
	}
	sort.Slice(faults, func(i, j int) bool {
		if faults[i].Failing != faults[j].Failing {
			return faults[i].Failing > faults[j].Failing
		}
		return faults[i].AgentID < faults[j].AgentID
	})
	return faults
}

// scoreMeshNode scores an agent from the paths that touch it, in either
// direction: the average of their scores, limited by the worst, as the
// workspace analysis does. A path that fails because of the other end is
// left out.
func scoreMeshNode(id uint, links []AgentMeshLink) HealthVector {
	var scores []float64
	var worst *AgentMeshLink
	skipped, troubled, touching := 0, 0, 0
	for i := range links {
		l := &links[i]
		isSrc, isDst := l.SourceAgentID == id, l.TargetAgentID == id
		if !isSrc && !isDst {
			continue
		}
		touching++
		if (isSrc && l.FaultAt == "destination") || (isDst && l.FaultAt == "source") {
			skipped++
			continue
		}
		scores = append(scores, l.Health.OverallHealth)
		if l.Health.OverallHealth < 55 {
			troubled++
		}
		if worst == nil || l.Health.OverallHealth < worst.Health.OverallHealth {
			worst = l
		}
	}
	h := HealthVector{Grade: "unknown", RouteStability: 100, MosScore: 1.0}
	if len(scores) == 0 {
		if touching > 0 {
			h.Summary = "Every path it shares is failing because of the other end, so there is nothing of its own to score."
		}
		return h
	}
	h.OverallHealth = clampScore(avg(scores))
	worstName := fmt.Sprintf("%s to %s", worst.SourceAgentName, worst.TargetAgentName)
	switch {
	case troubled == 0 && len(scores) == 1:
		h.Summary = "Its one path is fair or better."
	case troubled == 0:
		h.Summary = fmt.Sprintf("All %d of its paths are fair or better.", len(scores))
	default:
		h.Summary = fmt.Sprintf("%d of %d paths need attention; the worst is %s (%.0f/100).", troubled, len(scores), worstName, worst.Health.OverallHealth)
	}
	if h.OverallHealth > worst.Health.OverallHealth+agentWorstPathHeadroom {
		h.OverallHealth = clampScore(worst.Health.OverallHealth + agentWorstPathHeadroom)
		h.LimitedBy = "worst_path"
		h.Summary = fmt.Sprintf("Held down by its worst path, %s (%.0f/100).", worstName, worst.Health.OverallHealth)
	}
	h.Grade = gradeFromScore(h.OverallHealth)
	if skipped > 0 {
		noun := "paths are"
		if skipped == 1 {
			noun = "path is"
		}
		h.Summary += fmt.Sprintf(" %d %s left out because the other end is at fault.", skipped, noun)
	}
	return h
}

// scoreMesh is the mesh-wide score: the average of the scored agents, held
// down while any agent needs attention and further while one is at fault for
// most of its paths.
func scoreMesh(scores []float64, troubledNodes int, links []AgentMeshLink, faults []MeshFault) HealthVector {
	h := HealthVector{Grade: "unknown", RouteStability: 100, MosScore: 1.0, Summary: "No agent in this workspace tests another agent yet."}
	if len(scores) == 0 {
		if len(links) > 0 {
			h.Summary = "No path between agents has enough data to score."
		}
		return h
	}
	troubledLinks := 0
	for i := range links {
		if links[i].Health.OverallHealth < 55 {
			troubledLinks++
		}
	}
	h.OverallHealth = clampScore(avg(scores))
	switch {
	case troubledLinks == 0:
		h.Summary = fmt.Sprintf("All %d paths between agents are fair or better.", len(links))
	case troubledLinks == 1:
		h.Summary = fmt.Sprintf("1 of %d paths between agents needs attention.", len(links))
	default:
		h.Summary = fmt.Sprintf("%d of %d paths between agents need attention.", troubledLinks, len(links))
	}
	if troubledNodes > 0 && h.OverallHealth > workspaceTroubledCap {
		h.OverallHealth = workspaceTroubledCap
		h.LimitedBy = "worst_agent"
	}
	if len(faults) > 0 {
		f := faults[0]
		h.Summary += fmt.Sprintf(" %s is at fault for %d of the %d paths it shares.", f.AgentName, f.Failing, f.Total)
		switch {
		case len(faults) == 2:
			h.Summary += fmt.Sprintf(" So is %s.", faults[1].AgentName)
		case len(faults) > 2:
			h.Summary += fmt.Sprintf(" So are %d other agents.", len(faults)-1)
		}
		if h.OverallHealth > workspaceSharedFaultCap {
			h.OverallHealth = workspaceSharedFaultCap
			h.LimitedBy = "agent_fault"
		}
	}
	h.Grade = gradeFromScore(h.OverallHealth)
	return h
}
