package probe

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// tracePayload builds an MTR report: `answering` hops that reply, then
// silent hops up to `total` (the shape the agent sends for a dead end).
func tracePayload(t *testing.T, answering, total int, destLoss string) *mtrPayload {
	t.Helper()
	var hops []string
	for i := 1; i <= total; i++ {
		if i <= answering {
			loss := "0.00"
			if i == total {
				loss = destLoss
			}
			hops = append(hops, fmt.Sprintf(`{"ttl":%d,"hosts":[{"ip":"10.0.0.%d"}],"loss_pct":"%s","avg":"%d.5","stddev":"1.2"}`, i, i, loss, i*4))
		} else {
			hops = append(hops, fmt.Sprintf(`{"ttl":%d,"hosts":[],"loss_pct":"100.00","avg":"0.00","stddev":"0.00"}`, i))
		}
	}
	var p mtrPayload
	if err := json.Unmarshal([]byte(`{"report":{"info":{"target":{"ip":"8.8.8.8"}},"hops":[`+strings.Join(hops, ",")+`]}}`), &p); err != nil {
		t.Fatal(err)
	}
	return &p
}

func TestTraceEndOf(t *testing.T) {
	arrived := traceEndOf(tracePayload(t, 6, 6, "2.00"))
	if !arrived.Reached || arrived.LastHop != 6 || arrived.Loss != 2 || arrived.Latency != 24.5 {
		t.Errorf("arrived trace = %+v", arrived)
	}

	// 30 hops, only the first answers: the last entry is not the destination.
	dead := traceEndOf(tracePayload(t, 1, 30, ""))
	if dead.Reached || dead.Hops != 30 || dead.LastHop != 1 || dead.LastIP != "10.0.0.1" {
		t.Errorf("dead end = %+v", dead)
	}
	if dead.Latency != 0 || dead.Loss != 0 {
		t.Errorf("a dead end has no destination stats, got latency=%v loss=%v", dead.Latency, dead.Loss)
	}

	silent := traceEndOf(tracePayload(t, 0, 30, ""))
	if silent.Reached || silent.LastHop != 0 {
		t.Errorf("fully silent trace = %+v", silent)
	}
}

func TestEffectiveTraceLoss(t *testing.T) {
	for _, c := range []struct {
		loss            float64
		reached, traces int
		want            float64
	}{
		{0, 10, 10, 0},
		{2, 10, 10, 2},
		{0, 0, 10, 100}, // never arrives
		{0, 9, 10, 10},  // one dead end in ten
		{10, 5, 10, 55}, // half arrive, losing 10% when they do
		{0, 0, 0, 0},
	} {
		if got := effectiveTraceLoss(c.loss, c.reached, c.traces); got != c.want {
			t.Errorf("effectiveTraceLoss(%v, %d, %d) = %v, want %v", c.loss, c.reached, c.traces, got, c.want)
		}
	}
}

func TestScoreHealth(t *testing.T) {
	good := ProbeMetrics{AvgLatency: 20, P95Latency: 30, JitterAvg: 2, PacketLoss: 0, SampleCount: 50}

	t.Run("healthy path", func(t *testing.T) {
		h := computeHealthVector(good, noRouteData)
		if h.Grade != "excellent" || h.LimitedBy != "" || h.Confidence != 1 {
			t.Errorf("got %+v", h)
		}
	})

	t.Run("no replies is critical, not a 0 ms latency", func(t *testing.T) {
		h := computeHealthVector(ProbeMetrics{PacketLoss: 100, SampleCount: 50}, noRouteData)
		if h.OverallHealth != 0 || h.Grade != "critical" || h.LatencyScore != 0 {
			t.Errorf("got %+v", h)
		}
	})

	t.Run("no data is unknown, not excellent", func(t *testing.T) {
		if h := computeHealthVector(ProbeMetrics{}, noRouteData); h.Grade != "unknown" {
			t.Errorf("got %+v", h)
		}
	})

	t.Run("heavy loss cannot be averaged away by good latency", func(t *testing.T) {
		m := good
		m.PacketLoss = 10
		h := computeHealthVector(m, noRouteData)
		if h.LimitedBy != "packet_loss" || h.Grade != "poor" {
			t.Errorf("10%% loss with good latency: got %s %.1f limited_by=%q", h.Grade, h.OverallHealth, h.LimitedBy)
		}
		if h.OverallHealth != h.PacketLossScore+weakestLinkHeadroom {
			t.Errorf("score %.1f should sit %v above the loss score %.1f", h.OverallHealth, weakestLinkHeadroom, h.PacketLossScore)
		}
	})

	t.Run("an unmeasured route is not credited as perfectly stable", func(t *testing.T) {
		m := ProbeMetrics{AvgLatency: 120, P95Latency: 160, JitterAvg: 12, PacketLoss: 2, SampleCount: 50}
		without := computeHealthVector(m, noRouteData)
		with := computeHealthVector(m, 100)
		if without.OverallHealth >= with.OverallHealth {
			t.Errorf("unmeasured route (%.1f) should not score as high as a measured stable one (%.1f)", without.OverallHealth, with.OverallHealth)
		}
	})

	t.Run("dead-end traceroute, target reachable by ping: no effect", func(t *testing.T) {
		base := computeHealthVector(good, noRouteData)
		h := scoreHealth(healthInput{Metrics: good, RouteStability: noRouteData, EndToEnd: true, Explain: true,
			Trace: &traceReach{Traces: 20, Reached: 0, LastHop: 1, LastIP: "10.0.0.1"}})
		if h.OverallHealth != base.OverallHealth || h.Grade != "excellent" {
			t.Errorf("score moved: %.1f vs %.1f", h.OverallHealth, base.OverallHealth)
		}
		if !strings.Contains(h.Summary, "only ignoring traceroute probes") {
			t.Errorf("summary should explain the dead end: %q", h.Summary)
		}
		var reach *HealthFactor
		for i := range h.Factors {
			if h.Factors[i].Key == "reachability" {
				reach = &h.Factors[i]
			}
		}
		if reach == nil || reach.Score != 100 || reach.Impact != 0 {
			t.Errorf("reachability factor = %+v", reach)
		}
	})

	t.Run("dead-end traceroute and nothing else: held down and uncertain", func(t *testing.T) {
		h := scoreHealth(healthInput{RouteStability: noRouteData, Trace: &traceReach{Traces: 20, LastHop: 4, LastIP: "10.0.0.4"}})
		if h.OverallHealth != unconfirmedReachCap || h.Grade != "poor" || h.LimitedBy != "reachability" || h.Confidence >= 0.5 {
			t.Errorf("got %+v", h)
		}
		if !strings.Contains(h.Summary, "hop 4 (10.0.0.4)") {
			t.Errorf("summary should say where it stopped: %q", h.Summary)
		}
	})

	t.Run("dead-end traceroute and ping failing: critical, says where", func(t *testing.T) {
		h := scoreHealth(healthInput{Metrics: ProbeMetrics{PacketLoss: 100, SampleCount: 30}, RouteStability: noRouteData, EndToEnd: true,
			Trace: &traceReach{Traces: 20, LastHop: 4, LastIP: "10.0.0.4"}})
		if h.Grade != "critical" || !strings.Contains(h.Summary, "hop 4") {
			t.Errorf("got %+v", h)
		}
	})

	t.Run("few samples lower confidence, not the score", func(t *testing.T) {
		m := good
		m.SampleCount = 2
		h := computeHealthVector(m, noRouteData)
		if h.Confidence != 0.2 || h.Grade != "excellent" || !strings.Contains(h.Summary, "provisional") {
			t.Errorf("got %+v", h)
		}
	})

	t.Run("factors account for the points lost", func(t *testing.T) {
		m := ProbeMetrics{AvgLatency: 90, P95Latency: 140, JitterAvg: 8, PacketLoss: 6, SampleCount: 50}
		h := scoreHealth(healthInput{Metrics: m, RouteStability: 80, EndToEnd: true, Explain: true})
		var lost float64
		for _, f := range h.Factors {
			lost += f.Impact
		}
		if diff := (100 - h.OverallHealth) - lost; diff > 0.5 || diff < -0.5 {
			t.Errorf("factors explain %.1f points, score lost %.1f", lost, 100-h.OverallHealth)
		}
	})
}

func TestReachabilitySignal(t *testing.T) {
	deadEnd := func() *MtrPathAnalysis {
		return &MtrPathAnalysis{TraceCount: 12, DeadEndTraces: 12, LastReplyHop: 3, LastReplyIP: "10.0.0.3", Reachable: "yes"}
	}
	cases := []struct {
		name      string
		metrics   ProbeMetrics
		endToEnd  bool
		severity  string
		reachable string
	}{
		{"ping gets through", ProbeMetrics{PacketLoss: 0.2, SampleCount: 40}, true, "info", "ignores_traceroute"},
		{"ping fails too", ProbeMetrics{PacketLoss: 100, SampleCount: 40}, true, "critical", "no"},
		{"traceroute only", ProbeMetrics{}, false, "warning", "unconfirmed"},
	}
	for _, c := range cases {
		path := deadEnd()
		sig := reachabilitySignal(path, c.metrics, c.endToEnd)
		if sig == nil || sig.Severity != c.severity || path.Reachable != c.reachable || sig.HopNumber != 3 {
			t.Errorf("%s: signal=%+v reachable=%q", c.name, sig, path.Reachable)
		}
	}
	if sig := reachabilitySignal(&MtrPathAnalysis{TraceCount: 12, ReachedTraces: 12}, ProbeMetrics{}, false); sig != nil {
		t.Errorf("no signal expected when every trace arrives, got %+v", sig)
	}
	partial := &MtrPathAnalysis{TraceCount: 10, ReachedTraces: 7, DeadEndTraces: 3, ReachedPct: 70, Reachable: "yes"}
	if sig := reachabilitySignal(partial, ProbeMetrics{}, false); sig == nil || sig.Severity != "warning" || partial.Reachable != "yes" {
		t.Errorf("partial dead ends: %+v", sig)
	}
}

func TestMatrixDeadEndTraceroute(t *testing.T) {
	agents := map[uint]agentInfo{1: {ID: 1, Name: "a1"}}
	cell := func(ping map[string]pingStats, mtr mtrStats) *ConnectivityMatrixEntry {
		t.Helper()
		paths := rollupPaths(agents, nil, ping, map[string]mtrStats{"1:8.8.8.8": mtr}, nil)
		_, entries := buildMatrixEntries(paths, agents)
		e := entries["1:8.8.8.8"]
		if e == nil {
			t.Fatalf("no cell was built")
		}
		return e
	}
	mtrOf := func(e *ConnectivityMatrixEntry) ProbeStatusSummary {
		for _, ps := range e.ProbeStatus {
			if ps.Type == "MTR" {
				return ps
			}
		}
		return ProbeStatusSummary{}
	}
	dead := mtrStats{PacketLoss: 100, Count: 6}
	healthyPing := map[string]pingStats{"1:8.8.8.8": {AvgLatency: 12, Count: 60}}

	confirmed := cell(healthyPing, dead)
	if mtrOf(confirmed).Status != "blocked" || confirmed.WorstStatus != "healthy" {
		t.Errorf("ping healthy + dead-end MTR: mtr=%q worst=%q", mtrOf(confirmed).Status, confirmed.WorstStatus)
	}

	alone := cell(nil, dead)
	if alone.WorstStatus != "degraded" || mtrOf(alone).Note == "" {
		t.Errorf("dead-end MTR alone is unconfirmed, and should say so: worst=%q %+v", alone.WorstStatus, mtrOf(alone))
	}

	bothDown := cell(map[string]pingStats{"1:8.8.8.8": {PacketLoss: 100, Count: 60}}, dead)
	if bothDown.WorstStatus != "critical" {
		t.Errorf("ping failing too: the cell must be critical, got %q", bothDown.WorstStatus)
	}

	// Loss at the traceroute's last hop while ping gets through: the cell is
	// healthy, and the traceroute says why it does not decide it.
	lossy := cell(healthyPing, mtrStats{AvgLatency: 14, PacketLoss: 80, Count: 4, Reached: 4})
	if lossy.WorstStatus != "healthy" || mtrOf(lossy).Status != "critical" || mtrOf(lossy).Note == "" {
		t.Errorf("last-hop loss beside a clean ping: worst=%q mtr=%+v", lossy.WorstStatus, mtrOf(lossy))
	}
}

func TestMeshDeadEndTraceroute(t *testing.T) {
	deadMtr := map[string]mtrStats{"1:203.0.113.5": {PacketLoss: 100, Count: 30, Reached: 0, TargetAgent: 2}}

	// Traffic gets through: the dead-end traceroute costs nothing.
	traffic := map[string]trafficStats{"1:203.0.113.5": {AvgRTT: 8, PacketLoss: 0, Count: 60, TargetAgent: 2}}
	mesh := buildHealthMesh(meshTestAgents(), map[string]pingStats{}, deadMtr, traffic)
	if len(mesh.Links) != 1 || mesh.Links[0].MtrPenalty != 0 || mesh.Links[0].Health.Grade != "excellent" {
		t.Fatalf("traffic healthy + dead-end MTR: %+v", mesh.Links)
	}

	// Traceroute is the only test: held down, not 0 ms / excellent.
	mesh = buildHealthMesh(meshTestAgents(), map[string]pingStats{}, deadMtr, map[string]trafficStats{})
	if len(mesh.Links) != 1 || mesh.Links[0].Health.OverallHealth != unconfirmedReachCap || mesh.Links[0].Health.LimitedBy != "reachability" {
		t.Fatalf("dead-end MTR alone: %+v", mesh.Links[0].Health)
	}
}

func TestScoreWorkspace(t *testing.T) {
	agent := func(name string, score float64, online bool) AgentHealthSummary {
		return AgentHealthSummary{AgentName: name, IsOnline: online, ProbeCount: 1,
			Health: HealthVector{OverallHealth: score, Grade: gradeFromScore(score)}}
	}
	unknown := AgentHealthSummary{AgentName: "new", IsOnline: true, Health: HealthVector{Grade: "unknown"}}

	t.Run("an agent with nothing measured is left out, not counted as 0", func(t *testing.T) {
		h := scoreWorkspace([]AgentHealthSummary{agent("a", 96, true), agent("b", 94, true), unknown}, nil)
		if h.OverallHealth != 95 || h.Grade != "excellent" || !strings.Contains(h.Summary, "1 with no results yet") {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("agents that are not reporting are counted beside the score, not averaged in", func(t *testing.T) {
		agents := []AgentHealthSummary{agent("edge-7", 0, false), agent("edge-8", 0, false)}
		for i := 0; i < 18; i++ {
			agents = append(agents, agent("ok", 100, true))
		}
		h := scoreWorkspace(agents, nil)
		if h.OverallHealth != workspaceTroubledCap || h.Grade != "good" || h.LimitedBy != "offline" {
			t.Fatalf("%+v", h)
		}
		if !strings.Contains(h.Summary, "All 18 reporting agents") || !strings.Contains(h.Summary, "2 of 20 agents are not reporting") {
			t.Fatalf("summary: %s", h.Summary)
		}
		if h.Confidence != 0.9 {
			t.Fatalf("confidence = %v, want 0.9", h.Confidence)
		}
	})
	t.Run("a destination failing for most agents limits the workspace", func(t *testing.T) {
		agents := []AgentHealthSummary{agent("a", 96, true), agent("b", 94, true), agent("c", 92, true)}
		faults := []SharedFault{{Target: "hub", ProbeType: "TRAFFICSIM", Role: "destination", Failing: 3, Total: 3}}
		h := scoreWorkspace(agents, faults)
		if h.OverallHealth != workspaceSharedFaultCap || h.Grade != "poor" || h.LimitedBy != "shared_destination" {
			t.Fatalf("%+v", h)
		}
		if !strings.Contains(h.Summary, "hub is failing for 3 of the 3 agents") {
			t.Fatalf("summary: %s", h.Summary)
		}
	})
	t.Run("nothing measured anywhere is unknown", func(t *testing.T) {
		if h := scoreWorkspace([]AgentHealthSummary{unknown}, nil); h.Grade != "unknown" {
			t.Fatalf("%+v", h)
		}
		if h := scoreWorkspace([]AgentHealthSummary{agent("x", 0, false)}, nil); h.Grade != "unknown" || h.Summary != "No agent is reporting." {
			t.Fatalf("%+v", h)
		}
	})
}

func pathEntry(target, probeType string, score float64) ProbeHealthEntry {
	return ProbeHealthEntry{Target: target, ProbeType: probeType,
		Health: HealthVector{OverallHealth: score, Grade: gradeFromScore(score), Summary: "Nothing gets through."}}
}

// One dead path among healthy ones must read as one dead path, not as
// moderate loss everywhere, and a far end failing for everyone must not be
// blamed on each agent that tests it.
func TestAgentPathRollup(t *testing.T) {
	t.Run("a dead path limits the agent instead of dragging the average to the floor", func(t *testing.T) {
		entries := []ProbeHealthEntry{pathEntry("a", "PING", 96), pathEntry("b", "PING", 94), pathEntry("c", "PING", 98), pathEntry("d", "PING", 92), pathEntry("dead", "TRAFFICSIM", 0)}
		h := scoreAgentPaths(entries, HealthVector{PacketLossScore: 0})
		if h.OverallHealth != agentWorstPathHeadroom || h.LimitedBy != "worst_path" || !strings.Contains(h.Summary, "dead") {
			t.Fatalf("%+v", h)
		}
	})
	t.Run("a far end failing for most agents is left out of each agent", func(t *testing.T) {
		var drafts []agentDraft
		for id := uint(1); id <= 4; id++ {
			hub := 0.0
			if id == 4 {
				hub = 90 // one agent still gets through
			}
			drafts = append(drafts, agentDraft{agent: agentInfo{ID: id, Name: fmt.Sprintf("site-%d", id)}, online: true,
				entries: []ProbeHealthEntry{pathEntry("hub", "TRAFFICSIM", hub), pathEntry("dns", "PING", 95)}})
		}
		faults := markSharedFaults(drafts)
		if len(faults) != 1 || faults[0].Target != "hub" || faults[0].Failing != 3 || faults[0].Total != 4 || faults[0].Role != "destination" {
			t.Fatalf("faults: %+v", faults)
		}
		h := scoreAgentPaths(drafts[0].entries, HealthVector{})
		if h.OverallHealth != 95 || h.Grade != "excellent" || !strings.Contains(h.Summary, "1 path is left out") {
			t.Fatalf("failing agent: %+v", h)
		}
		if drafts[3].entries[0].SharedFault {
			t.Fatal("the agent that gets through must keep its path")
		}
	})
	t.Run("two agents are too few to call a failure shared", func(t *testing.T) {
		drafts := []agentDraft{
			{agent: agentInfo{ID: 1, Name: "a"}, entries: []ProbeHealthEntry{pathEntry("hub", "PING", 0)}},
			{agent: agentInfo{ID: 2, Name: "b"}, entries: []ProbeHealthEntry{pathEntry("hub", "PING", 0)}},
		}
		if faults := markSharedFaults(drafts); len(faults) != 0 {
			t.Fatalf("faults: %+v", faults)
		}
	})
	t.Run("an agent whose every path is a shared fault has nothing of its own to score", func(t *testing.T) {
		e := pathEntry("hub", "PING", 0)
		e.SharedFault = true
		if h := scoreAgentPaths([]ProbeHealthEntry{e}, HealthVector{}); h.Grade != "unknown" {
			t.Fatalf("%+v", h)
		}
	})
}
