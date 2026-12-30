package probe

import (
	"fmt"
	"testing"
	"time"
)

func meshTestAgents() []agentInfo {
	now := time.Now().UTC()
	return []agentInfo{
		{ID: 1, Name: "HQ", UpdatedAt: now, LastSeenAt: now},
		{ID: 2, Name: "Branch", UpdatedAt: now, LastSeenAt: now},
		{ID: 3, Name: "Fax Server", UpdatedAt: now, LastSeenAt: now},
	}
}

// TestBuildHealthMeshPairwiseLinks verifies that inter-agent metrics
// become directed links and that non-agent targets are excluded.
func TestBuildHealthMeshPairwiseLinks(t *testing.T) {
	ping := map[string]pingStats{
		"1:203.0.113.5":  {AvgLatency: 20, PacketLoss: 0, Count: 50, TargetAgent: 2},
		"2:198.51.100.7": {AvgLatency: 22, PacketLoss: 0.1, Count: 40, TargetAgent: 1},
		"1:8.8.8.8":      {AvgLatency: 15, PacketLoss: 0, Count: 60, TargetAgent: 0}, // internet target — no link
	}
	mtr := map[string]mtrStats{
		"2:203.0.113.9": {AvgLatency: 45, PacketLoss: 5, Jitter: 12, Count: 30, Reached: 30, TargetAgent: 3},
	}

	mesh := buildHealthMesh(meshTestAgents(), ping, mtr, map[string]trafficStats{})

	if len(mesh.Links) != 3 {
		t.Fatalf("expected 3 directed links (1→2, 2→1, 2→3), got %d", len(mesh.Links))
	}
	// Worst link first: 2→3 has 5%% loss.
	if mesh.Links[0].SourceAgentID != 2 || mesh.Links[0].TargetAgentID != 3 {
		t.Errorf("worst link should be 2→3, got %d→%d", mesh.Links[0].SourceAgentID, mesh.Links[0].TargetAgentID)
	}
	for _, l := range mesh.Links {
		if l.TargetAgentID == 0 {
			t.Errorf("internet target leaked into links: %+v", l)
		}
		if l.Health.Grade == "" || l.Health.Grade == "unknown" {
			t.Errorf("link %d→%d has no grade", l.SourceAgentID, l.TargetAgentID)
		}
	}
}

// TestBuildHealthMeshNodeRollup verifies node health includes links in
// BOTH directions — a target-only agent gets a real grade from the
// paths toward it.
func TestBuildHealthMeshNodeRollup(t *testing.T) {
	mtr := map[string]mtrStats{
		"1:203.0.113.9": {AvgLatency: 40, PacketLoss: 4, Jitter: 10, Count: 30, Reached: 30, TargetAgent: 3},
		"2:203.0.113.9": {AvgLatency: 42, PacketLoss: 6, Jitter: 14, Count: 30, Reached: 30, TargetAgent: 3},
	}

	mesh := buildHealthMesh(meshTestAgents(), map[string]pingStats{}, mtr, map[string]trafficStats{})

	var fax *AgentMeshNode
	for i := range mesh.Nodes {
		if mesh.Nodes[i].AgentID == 3 {
			fax = &mesh.Nodes[i]
		}
	}
	if fax == nil {
		t.Fatalf("fax server node missing")
	}
	if fax.LinkCount != 2 {
		t.Errorf("fax server link count = %d, want 2 (two inbound paths)", fax.LinkCount)
	}
	if fax.Health.Grade == "unknown" {
		t.Errorf("target-only agent should get a grade from inbound links, got unknown")
	}
	if mesh.OverallHealth.Grade == "unknown" {
		t.Errorf("overall health should be graded when links exist")
	}
}

// TestBuildHealthMeshTrafficSimPrimary verifies that when a pair has
// TRAFFICSIM data, the link's metrics and base score come from
// TRAFFICSIM — PING/MTR no longer dilute it via sample-weight blending.
func TestBuildHealthMeshTrafficSimPrimary(t *testing.T) {
	ping := map[string]pingStats{
		"1:203.0.113.5": {AvgLatency: 100, PacketLoss: 5, Count: 90, TargetAgent: 2},
	}
	traffic := map[string]trafficStats{
		"1:203.0.113.5": {AvgRTT: 10, PacketLoss: 0, Count: 10, TargetAgent: 2},
	}

	mesh := buildHealthMesh(meshTestAgents(), ping, map[string]mtrStats{}, traffic)

	if len(mesh.Links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(mesh.Links))
	}
	l := mesh.Links[0]
	if l.BaseSource != "TRAFFICSIM" {
		t.Errorf("base source = %q, want TRAFFICSIM", l.BaseSource)
	}
	if l.Metrics.AvgLatency != 10 || l.Metrics.PacketLoss != 0 {
		t.Errorf("link metrics = %+v, want trafficsim {10ms, 0%%}", l.Metrics)
	}
	// Sample count spans all probe types (ribbon width), metrics don't.
	if l.Metrics.SampleCount != 100 {
		t.Errorf("sample count = %d, want 100 (90 ping + 10 trafficsim)", l.Metrics.SampleCount)
	}
	if len(l.ProbeMetrics) != 2 {
		t.Fatalf("probe breakdown = %d entries, want 2 (PING + TRAFFICSIM)", len(l.ProbeMetrics))
	}
	for _, b := range l.ProbeMetrics {
		switch b.Type {
		case "PING":
			if b.Metrics.AvgLatency != 100 {
				t.Errorf("ping breakdown latency = %v, want 100", b.Metrics.AvgLatency)
			}
		case "TRAFFICSIM":
			if b.Metrics.AvgLatency != 10 {
				t.Errorf("trafficsim breakdown latency = %v, want 10", b.Metrics.AvgLatency)
			}
		}
	}
}

// TestBuildHealthMeshMtrPenaltyBounded verifies bad MTR readings apply
// a capped penalty on a clean TrafficSim base rather than entering the
// score directly.
func TestBuildHealthMeshMtrPenaltyBounded(t *testing.T) {
	traffic := map[string]trafficStats{
		"1:203.0.113.5": {AvgRTT: 5, PacketLoss: 0, Count: 50, TargetAgent: 2},
	}
	mtr := map[string]mtrStats{
		"1:203.0.113.5": {AvgLatency: 200, PacketLoss: 50, Jitter: 200, Count: 100, Reached: 100, TargetAgent: 2},
	}

	mesh := buildHealthMesh(meshTestAgents(), map[string]pingStats{}, mtr, traffic)

	if len(mesh.Links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(mesh.Links))
	}
	l := mesh.Links[0]
	if l.BaseSource != "TRAFFICSIM" {
		t.Errorf("base source = %q, want TRAFFICSIM", l.BaseSource)
	}
	if l.MtrPenalty != mtrMaxPenalty {
		t.Errorf("mtr penalty = %v, want capped at %v", l.MtrPenalty, mtrMaxPenalty)
	}
	// Clean trafficsim base scores ~99; capped penalty leaves ~84 (good).
	if l.Health.OverallHealth > 86 || l.Health.OverallHealth < 82 {
		t.Errorf("overall = %v, want ~84 (clean base minus 15pt cap)", l.Health.OverallHealth)
	}
	// Metrics stay trafficsim-based — MTR loss never blends in.
	if l.Metrics.PacketLoss != 0 {
		t.Errorf("link loss = %v%%, want 0 (trafficsim only)", l.Metrics.PacketLoss)
	}
}

// TestBuildHealthMeshMtrPenaltyLowConfidence verifies a couple of MTR
// runs barely move the score.
func TestBuildHealthMeshMtrPenaltyLowConfidence(t *testing.T) {
	traffic := map[string]trafficStats{
		"1:203.0.113.5": {AvgRTT: 5, PacketLoss: 0, Count: 50, TargetAgent: 2},
	}
	mtr := map[string]mtrStats{
		"1:203.0.113.5": {AvgLatency: 200, PacketLoss: 50, Jitter: 200, Count: 2, Reached: 2, TargetAgent: 2},
	}

	mesh := buildHealthMesh(meshTestAgents(), map[string]pingStats{}, mtr, traffic)

	l := mesh.Links[0]
	// 2/20 confidence → 15 * 0.1 = 1.5 points.
	if l.MtrPenalty < 1.4 || l.MtrPenalty > 1.6 {
		t.Errorf("mtr penalty = %v, want ~1.5 (low sample confidence)", l.MtrPenalty)
	}
	if l.Health.Grade != "excellent" {
		t.Errorf("grade = %q, want excellent (tiny penalty)", l.Health.Grade)
	}
}

// TestBuildHealthMeshPingFallback verifies PING becomes the base when
// no TRAFFICSIM data exists, with MTR still only influencing.
func TestBuildHealthMeshPingFallback(t *testing.T) {
	ping := map[string]pingStats{
		"1:203.0.113.5": {AvgLatency: 10, PacketLoss: 0, Count: 50, TargetAgent: 2},
	}
	mtr := map[string]mtrStats{
		"1:203.0.113.5": {AvgLatency: 100, PacketLoss: 8, Jitter: 60, Count: 40, Reached: 40, TargetAgent: 2},
	}

	mesh := buildHealthMesh(meshTestAgents(), ping, mtr, map[string]trafficStats{})

	l := mesh.Links[0]
	if l.BaseSource != "PING" {
		t.Errorf("base source = %q, want PING", l.BaseSource)
	}
	if l.Metrics.AvgLatency != 10 {
		t.Errorf("link latency = %v, want 10 (ping only)", l.Metrics.AvgLatency)
	}
	if l.MtrPenalty <= 0 || l.MtrPenalty > mtrMaxPenalty {
		t.Errorf("mtr penalty = %v, want within (0, %v]", l.MtrPenalty, mtrMaxPenalty)
	}
}

// TestBuildHealthMeshMtrSoleSignal verifies MTR-only pairs still score
// directly from MTR (it is the base when nothing better exists) and
// carry no self-penalty.
func TestBuildHealthMeshMtrSoleSignal(t *testing.T) {
	mtr := map[string]mtrStats{
		"1:203.0.113.9": {AvgLatency: 45, PacketLoss: 5, Jitter: 12, Count: 30, Reached: 30, TargetAgent: 3},
	}

	mesh := buildHealthMesh(meshTestAgents(), map[string]pingStats{}, mtr, map[string]trafficStats{})

	l := mesh.Links[0]
	if l.BaseSource != "MTR" {
		t.Errorf("base source = %q, want MTR", l.BaseSource)
	}
	if l.MtrPenalty != 0 {
		t.Errorf("mtr penalty = %v, want 0 when MTR is the base", l.MtrPenalty)
	}
	if l.Health.Grade == "" || l.Health.Grade == "unknown" {
		t.Errorf("MTR-only link should still be graded, got %q", l.Health.Grade)
	}
}

// TestBuildHealthMeshEmptyWorkspace verifies clean empty output.
func TestBuildHealthMeshEmptyWorkspace(t *testing.T) {
	mesh := buildHealthMesh(nil, map[string]pingStats{}, map[string]mtrStats{}, map[string]trafficStats{})
	if len(mesh.Nodes) != 0 || len(mesh.Links) != 0 {
		t.Errorf("expected empty mesh, got %d nodes %d links", len(mesh.Nodes), len(mesh.Links))
	}
	if mesh.OverallHealth.Grade != "unknown" {
		t.Errorf("empty mesh grade = %q, want unknown", mesh.OverallHealth.Grade)
	}
}

func meshFleet(n int) []agentInfo {
	out := make([]agentInfo, n)
	for i := range out {
		out[i] = agentInfo{ID: uint(i + 1), Name: fmt.Sprintf("a%d", i+1), LastSeenAt: time.Now()}
	}
	return out
}

// Agent 1 is a hub that nothing can reach. The fault is the hub's: the
// agents testing it keep the score their other paths earn.
func TestMeshFaultBelongsToTheFailingEnd(t *testing.T) {
	traffic := map[string]trafficStats{}
	for src := 2; src <= 5; src++ {
		traffic[fmt.Sprintf("%d:hub", src)] = trafficStats{AvgRTT: 0, PacketLoss: 100, Count: 50, TargetAgent: 1}
		traffic[fmt.Sprintf("%d:peer", src)] = trafficStats{AvgRTT: 12, PacketLoss: 0, Count: 50, TargetAgent: 6}
	}
	mesh := buildHealthMesh(meshFleet(6), map[string]pingStats{}, map[string]mtrStats{}, traffic)

	for _, l := range mesh.Links {
		want := ""
		if l.TargetAgentID == 1 {
			want = "destination"
		}
		if l.FaultAt != want {
			t.Errorf("%s to %s: fault_at = %q, want %q", l.SourceAgentName, l.TargetAgentName, l.FaultAt, want)
		}
	}
	if len(mesh.Faults) != 1 || mesh.Faults[0].AgentID != 1 || mesh.Faults[0].Failing != 4 || mesh.Faults[0].Total != 4 {
		t.Fatalf("faults = %+v, want agent 1 with 4 of 4", mesh.Faults)
	}
	for _, n := range mesh.Nodes {
		switch {
		case n.AgentID == 1:
			if n.Health.Grade != "critical" {
				t.Errorf("hub grade = %s, want critical", n.Health.Grade)
			}
		case n.Health.OverallHealth < 90:
			t.Errorf("%s = %.0f, want its healthy path's score", n.AgentName, n.Health.OverallHealth)
		}
	}
	if mesh.OverallHealth.LimitedBy != "agent_fault" || mesh.OverallHealth.OverallHealth > workspaceSharedFaultCap {
		t.Errorf("overall = %.0f limited by %q, want held at %v by agent_fault", mesh.OverallHealth.OverallHealth, mesh.OverallHealth.LimitedBy, workspaceSharedFaultCap)
	}
}

// A spoke with one path, and that path dead in both directions, is the odd
// one out: the hub's other paths work, so the hub is not marked down for it.
func TestMeshFaultOddOneOut(t *testing.T) {
	traffic := map[string]trafficStats{
		"2:hub": {AvgRTT: 10, PacketLoss: 0, Count: 50, TargetAgent: 1},
		"3:hub": {AvgRTT: 11, PacketLoss: 0, Count: 50, TargetAgent: 1},
		"4:hub": {AvgRTT: 0, PacketLoss: 100, Count: 50, TargetAgent: 1},
		"1:s4":  {AvgRTT: 0, PacketLoss: 100, Count: 50, TargetAgent: 4},
	}
	mesh := buildHealthMesh(meshFleet(4), map[string]pingStats{}, map[string]mtrStats{}, traffic)
	for _, l := range mesh.Links {
		if l.SourceAgentID == 4 && l.FaultAt != "source" {
			t.Errorf("4 to hub: fault_at = %q, want source", l.FaultAt)
		}
		if l.TargetAgentID == 4 && l.FaultAt != "destination" {
			t.Errorf("hub to 4: fault_at = %q, want destination", l.FaultAt)
		}
	}
	for _, n := range mesh.Nodes {
		if n.AgentID == 1 && (n.Health.OverallHealth < 90 || n.Health.LimitedBy != "") {
			t.Errorf("hub = %.0f limited by %q, want unaffected", n.Health.OverallHealth, n.Health.LimitedBy)
		}
		if n.AgentID == 1 && (n.OutCount != 1 || n.InCount != 3) {
			t.Errorf("hub out/in = %d/%d, want 1/3", n.OutCount, n.InCount)
		}
	}
}

// With only two agents either end could be at fault, so both carry it.
func TestMeshFaultNotGuessedBetweenTwo(t *testing.T) {
	traffic := map[string]trafficStats{"1:b": {AvgRTT: 0, PacketLoss: 100, Count: 50, TargetAgent: 2}}
	mesh := buildHealthMesh(meshFleet(2), map[string]pingStats{}, map[string]mtrStats{}, traffic)
	if mesh.Links[0].FaultAt != "" || len(mesh.Faults) != 0 {
		t.Errorf("fault_at = %q, faults = %v; want none", mesh.Links[0].FaultAt, mesh.Faults)
	}
	for _, n := range mesh.Nodes {
		if n.Health.Grade != "critical" {
			t.Errorf("%s grade = %s, want critical", n.AgentName, n.Health.Grade)
		}
	}
}

// One dead path among healthy ones holds the agent down instead of vanishing.
func TestMeshNodeLimitedByWorstPath(t *testing.T) {
	traffic := map[string]trafficStats{
		"1:b": {AvgRTT: 10, PacketLoss: 0, Count: 50, TargetAgent: 2},
		"1:c": {AvgRTT: 10, PacketLoss: 0, Count: 50, TargetAgent: 3},
		"1:d": {AvgRTT: 10, PacketLoss: 0, Count: 50, TargetAgent: 4},
		"1:e": {AvgRTT: 0, PacketLoss: 100, Count: 50, TargetAgent: 5},
		"2:e": {AvgRTT: 10, PacketLoss: 0, Count: 50, TargetAgent: 5},
		"3:e": {AvgRTT: 10, PacketLoss: 0, Count: 50, TargetAgent: 5},
	}
	mesh := buildHealthMesh(meshFleet(5), map[string]pingStats{}, map[string]mtrStats{}, traffic)
	for _, n := range mesh.Nodes {
		if n.AgentID == 1 && (n.Health.LimitedBy != "worst_path" || n.Health.OverallHealth != agentWorstPathHeadroom) {
			t.Errorf("agent 1 = %.0f limited by %q, want %v by worst_path", n.Health.OverallHealth, n.Health.LimitedBy, agentWorstPathHeadroom)
		}
	}
}

// A spoke with a bad last mile: dead toward the hub, lossy on the way back.
// The hub's other paths work, so the dead path is the spoke's alone.
func TestMeshFaultSpokeWithTroubledReturn(t *testing.T) {
	traffic := map[string]trafficStats{
		"2:hub": {AvgRTT: 10, PacketLoss: 0, Count: 50, TargetAgent: 1},
		"3:hub": {AvgRTT: 11, PacketLoss: 0, Count: 50, TargetAgent: 1},
		"4:hub": {AvgRTT: 0, PacketLoss: 100, Count: 50, TargetAgent: 1},
		"1:s4":  {AvgRTT: 30, PacketLoss: 12, Count: 50, TargetAgent: 4},
	}
	mesh := buildHealthMesh(meshFleet(4), map[string]pingStats{}, map[string]mtrStats{}, traffic)
	if len(mesh.Faults) != 1 || mesh.Faults[0].AgentID != 4 || mesh.Faults[0].OutFailing != 1 || mesh.Faults[0].OutTotal != 1 {
		t.Fatalf("faults = %+v, want agent 4 failing its one outbound path", mesh.Faults)
	}
	for _, n := range mesh.Nodes {
		if n.AgentID == 1 && n.Health.LimitedBy == "worst_path" && n.Health.OverallHealth <= agentWorstPathHeadroom {
			t.Errorf("hub = %.0f, held down by a path that is the spoke's fault", n.Health.OverallHealth)
		}
	}
}
