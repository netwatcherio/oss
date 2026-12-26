package probe

import (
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
