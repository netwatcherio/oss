package probe

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func rollupFleet() map[uint]agentInfo {
	now := time.Now()
	return map[uint]agentInfo{
		1: {ID: 1, Name: "head office", LastSeenAt: now},
		2: {ID: 2, Name: "branch", LastSeenAt: now, PublicIPOverride: "203.0.113.20"},
		3: {ID: 3, Name: "warehouse", LastSeenAt: now},
	}
}

func fleetList(m map[uint]agentInfo) []agentInfo {
	out := make([]agentInfo, 0, len(m))
	for _, id := range []uint{1, 2, 3} {
		out = append(out, m[id])
	}
	return out
}

// The case that made the views disagree: simulated traffic between two agents
// loses nothing, while the traceroute beside it reports heavy loss at its last
// hop. That is one healthy path, and every view must say so.
func TestOnePathOneScoreAcrossViews(t *testing.T) {
	agents := rollupFleet()
	traffic := map[string]trafficStats{"1:203.0.113.20:5000": {AvgRTT: 17, PacketLoss: 0, Count: 39, TargetAgent: 2}}
	mtr := map[string]mtrStats{"1:203.0.113.20": {AvgLatency: 21, PacketLoss: 80, Count: 4, Reached: 4, TargetAgent: 2}}

	paths := rollupPaths(agents, agentAddressIndex(agents, nil), nil, mtr, traffic)
	if len(paths) != 1 {
		t.Fatalf("traffic and traceroute to one agent are one path, got %d", len(paths))
	}
	p := paths[pathKey{src: 1, agent: 2}]
	if p == nil || p.Base != "TRAFFICSIM" {
		t.Fatalf("path should be scored on simulated traffic: %+v", p)
	}
	if p.Health.OverallHealth < 90 {
		t.Fatalf("a path that loses no traffic must not be pulled down by last-hop traceroute loss: %.1f", p.Health.OverallHealth)
	}
	if p.MtrPenalty <= 0 || p.MtrPenalty > mtrMaxPenalty {
		t.Fatalf("traceroute loss should cost a bounded amount, got %.1f", p.MtrPenalty)
	}

	// Health summary: the same score, for the agent that tests and the one tested.
	out := summaryEntry(p, agents, false)
	in := summaryEntry(p, agents, true)
	if out.Health.OverallHealth != p.Health.OverallHealth || in.Health.OverallHealth != p.Health.OverallHealth {
		t.Fatalf("summary entries disagree with the path: out %.1f, in %.1f, path %.1f", out.Health.OverallHealth, in.Health.OverallHealth, p.Health.OverallHealth)
	}
	if out.Target != "branch" || in.Target != "from head office" {
		t.Fatalf("paths are named for agents, not addresses: out %q, in %q", out.Target, in.Target)
	}
	if !strings.Contains(out.Health.Summary, "Traceroute reports 80% loss at the last hop") {
		t.Fatalf("the summary should say what the traceroute saw and why it barely counts: %q", out.Health.Summary)
	}

	// Mesh: the same score on the link.
	mesh := buildHealthMesh(fleetList(agents), nil, mtr, traffic)
	if len(mesh.Links) != 1 || mesh.Links[0].Health.OverallHealth != p.Health.OverallHealth {
		t.Fatalf("mesh link disagrees with the path: %+v", mesh.Links)
	}

	// Matrix: a healthy cell carrying the same score, with the traceroute
	// shown as reading worse but not deciding it.
	_, cells := buildMatrixEntries(paths, agents)
	cell := cells["1:agent:2"]
	if cell == nil {
		t.Fatalf("no matrix cell for the path: %v", cells)
	}
	if cell.WorstStatus != "healthy" || cell.Score != p.Health.OverallHealth || cell.TargetName != "branch" {
		t.Fatalf("matrix cell disagrees with the path: status %q, score %.1f, name %q", cell.WorstStatus, cell.Score, cell.TargetName)
	}
	if cell.BestLatency != 17 || cell.WorstLoss != 0 {
		t.Fatalf("the cell's figures are the base test's: %.1f ms, %.1f%%", cell.BestLatency, cell.WorstLoss)
	}

	// And no incident is raised for it.
	summaries := []AgentHealthSummary{{AgentID: 1, AgentName: "head office", IsOnline: true}, {AgentID: 2, AgentName: "branch", IsOnline: true}}
	for _, inc := range detectIncidents(summaries, sortedPaths(paths), agents, 60) {
		if strings.Contains(inc.Title, "egradation") {
			t.Fatalf("a healthy path raised an incident: %s", inc.Title)
		}
	}
}

// A far end is named the way the probe names it: an agent by its name, a
// hostname as the hostname, and an address only when the probe targets one.
func TestPathNaming(t *testing.T) {
	agents := rollupFleet()
	netInfo := map[uint]*netInfoPayload{3: {PublicAddress: "198.51.100.30"}}
	ping := map[string]pingStats{
		"1:example.com":   {AvgLatency: 12, Count: 30},
		"1:9.9.9.9":       {AvgLatency: 9, Count: 30},
		"1:203.0.113.20":  {AvgLatency: 20, Count: 30},                 // an agent's override address, no agent named
		"1:198.51.100.30": {AvgLatency: 25, Count: 30},                 // an agent's reported address, no agent named
		"2:10.0.0.9":      {AvgLatency: 30, Count: 30, TargetAgent: 3}, // names the agent outright
	}
	paths := rollupPaths(agents, agentAddressIndex(agents, netInfo), ping, nil, nil)

	want := map[pathKey]string{
		{src: 1, dest: "example.com"}: "example.com",
		{src: 1, dest: "9.9.9.9"}:     "9.9.9.9",
		{src: 1, agent: 2}:            "branch",
		{src: 1, agent: 3}:            "warehouse",
		{src: 2, agent: 3}:            "warehouse",
	}
	if len(paths) != len(want) {
		t.Fatalf("got %d paths, want %d", len(paths), len(want))
	}
	for k, name := range want {
		p := paths[k]
		if p == nil {
			t.Fatalf("missing path %+v", k)
		}
		if got := k.destName(agents); got != name {
			t.Errorf("path %+v is called %q, want %q", k, got, name)
		}
	}

	_, cells := buildMatrixEntries(paths, agents)
	for id, c := range cells {
		if c.TargetType == "agent" && strings.ContainsAny(c.TargetName, "0123456789") {
			t.Errorf("cell %s shows an address for an agent: %q", id, c.TargetName)
		}
	}
}

// Trouble only one test type can see does not become an incident, and trouble
// that is real names the agent it is toward.
func TestIncidentsFollowPathScores(t *testing.T) {
	agents := rollupFleet()
	summaries := []AgentHealthSummary{
		{AgentID: 1, AgentName: "head office", IsOnline: true},
		{AgentID: 2, AgentName: "branch", IsOnline: true},
		{AgentID: 3, AgentName: "warehouse", IsOnline: true},
	}
	traffic := map[string]trafficStats{
		"1:10.0.0.3:5000": {AvgRTT: 40, PacketLoss: 30, Count: 40, TargetAgent: 3},
		"2:10.0.0.3:5000": {AvgRTT: 45, PacketLoss: 28, Count: 40, TargetAgent: 3},
	}
	paths := sortedPaths(rollupPaths(agents, nil, nil, nil, traffic))
	var shared *DetectedIncident
	for _, inc := range detectIncidents(summaries, paths, agents, 60) {
		inc := inc
		if strings.HasPrefix(inc.Title, "Shared degradation") {
			shared = &inc
		}
	}
	if shared == nil {
		t.Fatalf("two agents losing a third of their traffic to one agent is a shared incident")
	}
	if shared.Title != "Shared degradation to warehouse" || shared.AffectedTargets[0] != "warehouse" {
		t.Fatalf("incident should name the agent: %q %v", shared.Title, shared.AffectedTargets)
	}
	for _, line := range shared.Evidence {
		if strings.Contains(line, "10.0.0.3") {
			t.Fatalf("incident evidence shows the address: %q", line)
		}
	}
}

// Statuses come from the same score as the grades.
func TestStatusBands(t *testing.T) {
	cases := []struct {
		loss float64
		want string
	}{{0, "healthy"}, {2, "healthy"}, {10, "degraded"}, {40, "critical"}, {100, "critical"}}
	for _, c := range cases {
		if got := calculateProbeStatus(20, c.loss); got != c.want {
			t.Errorf("%.0f%% loss reads %q, want %q", c.loss, got, c.want)
		}
	}
	if got := calculateProbeStatus(450, 0); got != "degraded" {
		t.Errorf("450 ms reads %q, want degraded", got)
	}
}

// A workspace where the only thing wrong is traceroute loss at the last hop:
// the health summary and the mesh must both call it healthy, agent by agent.
func TestSummaryAndMeshAgreeOnAgents(t *testing.T) {
	agents := rollupFleet()
	list := fleetList(agents)
	traffic := map[string]trafficStats{}
	mtr := map[string]mtrStats{}
	addr := map[uint]string{1: "10.0.0.1", 2: "10.0.0.2", 3: "10.0.0.3"}
	for _, src := range []uint{1, 2, 3} {
		for _, dst := range []uint{1, 2, 3} {
			if src == dst {
				continue
			}
			traffic[fmt.Sprintf("%d:%s:5000", src, addr[dst])] = trafficStats{AvgRTT: 18, PacketLoss: 0, Count: 40, TargetAgent: dst}
			mtr[fmt.Sprintf("%d:%s", src, addr[dst])] = mtrStats{AvgLatency: 22, PacketLoss: 80, Count: 4, Reached: 4, TargetAgent: dst}
		}
	}

	paths := sortedPaths(rollupPaths(agents, agentAddressIndex(agents, nil), nil, mtr, traffic))
	summaries, faults, scores, _ := summarizeAgents(list, agents, paths, nil)
	workspace := scoreWorkspace(summaries, faults)
	mesh := buildHealthMesh(list, nil, mtr, traffic)

	if len(faults) != 0 {
		t.Fatalf("last-hop traceroute loss must not be a shared fault: %+v", faults)
	}
	if len(scores) != 3 || workspace.Grade != "excellent" || mesh.OverallHealth.Grade != "excellent" {
		t.Fatalf("both views should read excellent: summary %.1f (%s), mesh %.1f (%s)",
			workspace.OverallHealth, workspace.Grade, mesh.OverallHealth.OverallHealth, mesh.OverallHealth.Grade)
	}
	if workspace.OverallHealth != mesh.OverallHealth.OverallHealth {
		t.Fatalf("same paths, different workspace scores: summary %.1f, mesh %.1f", workspace.OverallHealth, mesh.OverallHealth.OverallHealth)
	}
	byID := map[uint]float64{}
	for _, n := range mesh.Nodes {
		byID[n.AgentID] = n.Health.OverallHealth
	}
	for _, s := range summaries {
		if s.Health.OverallHealth != byID[s.AgentID] {
			t.Errorf("%s scores %.1f in the summary and %.1f in the mesh", s.AgentName, s.Health.OverallHealth, byID[s.AgentID])
		}
		for _, e := range s.WorstProbes {
			if strings.Contains(e.Target, "10.0.0.") {
				t.Errorf("%s lists a path by address: %q", s.AgentName, e.Target)
			}
		}
	}
}

// Two hubs still traceroute an agent that has gone offline and get the odd
// reply from the router in front of it. That is the offline agent's trouble in
// both views: the hubs keep their scores, and neither workspace score reads as
// a fault among the agents that are up.
func TestOfflineAgentIsScoredTheSameInSummaryAndMesh(t *testing.T) {
	agents := rollupFleet()
	gone := agents[3]
	gone.LastSeenAt = time.Now().Add(-time.Hour)
	agents[3] = gone
	list := fleetList(agents)

	traffic := map[string]trafficStats{
		"1:10.0.0.2:5000": {AvgRTT: 18, Count: 40, TargetAgent: 2},
		"2:10.0.0.1:5000": {AvgRTT: 18, Count: 40, TargetAgent: 1},
	}
	mtr := map[string]mtrStats{
		"1:10.0.0.3": {AvgLatency: 22, PacketLoss: 75, Count: 4, Reached: 4, TargetAgent: 3},
		"2:10.0.0.3": {AvgLatency: 22, PacketLoss: 80, Count: 4, Reached: 4, TargetAgent: 3},
	}

	paths := sortedPaths(rollupPaths(agents, agentAddressIndex(agents, nil), nil, mtr, traffic))
	summaries, faults, _, _ := summarizeAgents(list, agents, paths, nil)
	workspace := scoreWorkspace(summaries, faults)
	mesh := buildHealthMesh(list, nil, mtr, traffic)

	for _, h := range []HealthVector{workspace, mesh.OverallHealth} {
		if h.OverallHealth != workspaceTroubledCap || h.LimitedBy != "offline" {
			t.Errorf("want %.0f held by an offline agent, got %.0f limited by %q (%s)", workspaceTroubledCap, h.OverallHealth, h.LimitedBy, h.Summary)
		}
	}
	node := map[uint]HealthVector{}
	for _, n := range mesh.Nodes {
		node[n.AgentID] = n.Health
	}
	for _, s := range summaries {
		if s.Health.OverallHealth != node[s.AgentID].OverallHealth || s.Health.Grade != node[s.AgentID].Grade {
			t.Errorf("%s: summary %.1f (%s), mesh %.1f (%s)", s.AgentName, s.Health.OverallHealth, s.Health.Grade,
				node[s.AgentID].OverallHealth, node[s.AgentID].Grade)
		}
		if s.AgentID != 3 && s.Health.OverallHealth < 90 {
			t.Errorf("%s is pulled down by the offline agent: %.0f (%s)", s.AgentName, s.Health.OverallHealth, s.Health.Summary)
		}
	}
}
