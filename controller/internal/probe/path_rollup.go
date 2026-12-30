package probe

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// One path, one score.
//
// A path is everything one agent measures toward one far end: another agent,
// or a destination outside the workspace. Ping, traceroute and simulated
// traffic toward the same far end are tests of the same path, not three paths.
// The health summary, the health mesh and the connectivity matrix all read
// their paths from here, so the same path cannot be healthy in one view and
// critical in another.
//
// How the tests are weighed:
//
//   - Simulated traffic is the base when it exists, then ping. Both only
//     succeed when the far end itself answers.
//   - Traceroute is the base only when it is the sole test. Beside another
//     test it can take a bounded number of points off (mtrInfluencePenalty),
//     because loss reported by the last hop is often the far end rationing
//     its replies while real traffic gets through.
//   - A traceroute that never arrives while the base test gets through says
//     the far end ignores traceroute probes. It costs nothing.

// pathKey identifies one directed path.
type pathKey struct {
	src uint
	// agent is the far end when it is a workspace agent, else 0.
	agent uint
	// dest is an outside destination as the probe names it: the hostname when
	// the probe targets a hostname, the address when it targets an address.
	// Empty when the far end is an agent.
	dest string
}

// pathTest is one probe type's results on a path.
type pathTest struct {
	Type        string
	Metrics     ProbeMetrics
	Outage      *PathOutage
	Traces      int // traceroute only
	Reached     int // traceroute only
	LastUpdated time.Time

	latencySum, lossSum, jitterSum float64
	keys                           int
}

// pathRollup is a scored path.
type pathRollup struct {
	Key   pathKey
	Tests map[string]*pathTest
	// Base is the test the score is built on.
	Base string
	// Health is the score over the period, before Outage is applied.
	Health HealthVector
	// Metrics are the base test's, with SampleCount across every test.
	Metrics    ProbeMetrics
	MtrPenalty float64
	// Outage is how the base test's results end, when they end in an outage.
	Outage *PathOutage
	// DeadEnd is how many traceroutes were tried when none of them arrived.
	DeadEnd int
}

// agentAddressIndex maps the addresses agents are known by to their IDs: the
// override an admin set, then the public address the agent last reported.
// Probes that name an agent's address without naming the agent are matched
// through it, so they read as a path to that agent, not to a bare address.
func agentAddressIndex(agentByID map[uint]agentInfo, netInfo map[uint]*netInfoPayload) map[string]uint {
	idx := make(map[string]uint)
	ids := make([]uint, 0, len(agentByID))
	for id := range agentByID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if ip := agentByID[id].PublicIPOverride; ip != "" {
			if _, taken := idx[ip]; !taken {
				idx[ip] = id
			}
		}
	}
	// A reported address shared by several agents (one office behind one
	// NAT) names none of them in particular, so it is left unresolved.
	reported := make(map[string][]uint)
	for _, id := range ids {
		if ni := netInfo[id]; ni != nil && ni.PublicAddress != "" {
			reported[ni.PublicAddress] = append(reported[ni.PublicAddress], id)
		}
	}
	for ip, owners := range reported {
		if _, taken := idx[ip]; !taken && len(owners) == 1 {
			idx[ip] = owners[0]
		}
	}
	return idx
}

// resolvePathKey turns a metric key ("<srcAgentID>:<target>") into a path.
func resolvePathKey(key string, targetAgent uint, agentByID map[uint]agentInfo, addrs map[string]uint) (pathKey, bool) {
	i := strings.IndexByte(key, ':')
	if i <= 0 {
		return pathKey{}, false
	}
	var srcID uint64
	if _, err := fmt.Sscanf(key[:i], "%d", &srcID); err != nil {
		return pathKey{}, false
	}
	src := uint(srcID)
	if _, ok := agentByID[src]; !ok {
		return pathKey{}, false
	}
	target := stripPort(key[i+1:])
	if targetAgent > 0 {
		if _, ok := agentByID[targetAgent]; ok {
			return pathKey{src: src, agent: targetAgent}, targetAgent != src
		}
	}
	if id, ok := addrs[target]; ok {
		return pathKey{src: src, agent: id}, id != src
	}
	if target == "" {
		return pathKey{}, false
	}
	return pathKey{src: src, dest: target}, true
}

// rollupPaths groups the workspace's metric rollups into scored paths.
func rollupPaths(
	agentByID map[uint]agentInfo,
	addrs map[string]uint,
	pingMetrics map[string]pingStats,
	mtrMetrics map[string]mtrStats,
	trafficMetrics map[string]trafficStats,
) map[pathKey]*pathRollup {
	paths := make(map[pathKey]*pathRollup)
	add := func(key string, targetAgent uint, probeType string, latency, loss, jitter float64, samples int, outage *PathOutage) *pathTest {
		if samples <= 0 {
			return nil
		}
		pk, ok := resolvePathKey(key, targetAgent, agentByID, addrs)
		if !ok {
			return nil
		}
		p := paths[pk]
		if p == nil {
			p = &pathRollup{Key: pk, Tests: make(map[string]*pathTest)}
			paths[pk] = p
		}
		t := p.Tests[probeType]
		if t == nil {
			t = &pathTest{Type: probeType}
			p.Tests[probeType] = t
		}
		w := float64(samples)
		t.latencySum += latency * w
		t.lossSum += loss * w
		t.jitterSum += jitter * w
		t.Metrics.SampleCount += samples
		// Several addresses for one far end: it is in an outage only when
		// every one of them is.
		if t.keys == 0 {
			t.Outage = outage
		} else if outage == nil || t.Outage == nil {
			t.Outage = nil
		} else if outage.Minutes < t.Outage.Minutes {
			t.Outage = outage
		}
		t.keys++
		return t
	}

	for key, s := range pingMetrics {
		add(key, s.TargetAgent, "PING", s.AvgLatency, s.PacketLoss, 0, s.Count, s.Outage)
	}
	for key, s := range trafficMetrics {
		add(key, s.TargetAgent, "TRAFFICSIM", s.AvgRTT, s.PacketLoss, 0, s.Count, s.Outage)
	}
	for key, s := range mtrMetrics {
		if t := add(key, s.TargetAgent, "MTR", s.AvgLatency, s.PacketLoss, s.Jitter, s.Count, s.Outage); t != nil {
			t.Traces += s.Count
			t.Reached += s.Reached
			if s.LastUpdated.After(t.LastUpdated) {
				t.LastUpdated = s.LastUpdated
			}
		}
	}

	for _, p := range paths {
		for _, t := range p.Tests {
			n := float64(t.Metrics.SampleCount)
			t.Metrics.AvgLatency = t.latencySum / n
			t.Metrics.PacketLoss = t.lossSum / n
			t.Metrics.JitterAvg = t.jitterSum / n
		}
		p.score()
	}
	return paths
}

// score fills in the path's base test, score and outage.
func (p *pathRollup) score() {
	for _, candidate := range []string{"TRAFFICSIM", "PING", "MTR"} {
		if p.Tests[candidate] != nil {
			p.Base = candidate
			break
		}
	}
	if p.Base == "" {
		p.Health = HealthVector{Grade: "unknown", RouteStability: 100, MosScore: 1.0, Summary: "No results in this period."}
		return
	}
	base := p.Tests[p.Base]
	m := base.Metrics
	if mtr := p.Tests["MTR"]; mtr != nil && mtr.Traces > 0 && mtr.Reached == 0 {
		p.DeadEnd = mtr.Traces
	}

	var h HealthVector
	if p.Base == "MTR" {
		// Traceroute is the only witness, so whether it arrived matters.
		in := healthInput{Metrics: m, RouteStability: noRouteData, Trace: &traceReach{Traces: base.Traces, Reached: base.Reached}}
		if p.DeadEnd > 0 {
			in.Metrics = ProbeMetrics{}
		}
		h = scoreHealth(in)
	} else {
		h = computeHealthVector(m, noRouteData)
		// A traceroute that dead-ends while the base test gets through only
		// shows the far end ignoring traceroute probes: no penalty.
		if mtr := p.Tests["MTR"]; mtr != nil && p.DeadEnd == 0 {
			p.MtrPenalty = mtrInfluencePenalty(mtr.Metrics)
		}
		if p.MtrPenalty > 0 {
			h.OverallHealth = clampScore(h.OverallHealth - p.MtrPenalty)
			h.Grade = gradeFromScore(h.OverallHealth)
		}
	}
	p.Health = h
	p.Outage = base.Outage

	total := 0
	for _, t := range p.Tests {
		total += t.Metrics.SampleCount
	}
	m.SampleCount = total
	p.Metrics = m
}

// testTypes lists the path's probe types in a stable order.
func (p *pathRollup) testTypes() []string {
	types := make([]string, 0, len(p.Tests))
	for t := range p.Tests {
		types = append(types, t)
	}
	sort.Strings(types)
	return types
}

// traceNote says what a traceroute beside the base test adds, when anything.
func (p *pathRollup) traceNote() string {
	mtr := p.Tests["MTR"]
	if mtr == nil || p.Base == "MTR" {
		return ""
	}
	switch {
	case p.DeadEnd > 0:
		return "Traceroute does not reach it, but the other tests do: it is only ignoring traceroute probes."
	case p.MtrPenalty > 0:
		return fmt.Sprintf("Traceroute reports %.0f%% loss at the last hop while %s gets through, so it takes only %.1f points off.",
			mtr.Metrics.PacketLoss, testWord(p.Base), p.MtrPenalty)
	}
	return ""
}

func testWord(probeType string) string {
	switch probeType {
	case "TRAFFICSIM":
		return "simulated traffic"
	case "PING":
		return "ping"
	case "MTR":
		return "traceroute"
	}
	return strings.ToLower(probeType)
}

// destName is what to call the far end of a path: the agent's name, or the
// destination as the probe names it.
func (k pathKey) destName(agentByID map[uint]agentInfo) string {
	if k.agent > 0 {
		if a, ok := agentByID[k.agent]; ok && a.Name != "" {
			return a.Name
		}
		return fmt.Sprintf("agent %d", k.agent)
	}
	return k.dest
}

// sortedPaths returns the paths in a stable order: by source, then far end.
func sortedPaths(paths map[pathKey]*pathRollup) []*pathRollup {
	out := make([]*pathRollup, 0, len(paths))
	for _, p := range paths {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Key, out[j].Key
		if a.src != b.src {
			return a.src < b.src
		}
		if a.agent != b.agent {
			return a.agent < b.agent
		}
		return a.dest < b.dest
	})
	return out
}

// Statuses the matrix, the agent cards and the globe show. They are the same
// bands as the grades: a path under troubledPathScore needs attention, and one
// under failingPathScore is failing.
const troubledPathScore = 55.0

// statusFromHealth maps a score to the three-way status.
func statusFromHealth(h HealthVector) string {
	switch {
	case h.Grade == "unknown" || h.Grade == "":
		return "unknown"
	case h.OverallHealth < failingPathScore:
		return "critical"
	case h.OverallHealth < troubledPathScore:
		return "degraded"
	}
	return "healthy"
}
