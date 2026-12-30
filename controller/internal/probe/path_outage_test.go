package probe

import (
	"strings"
	"testing"
	"time"
)

func TestDetectOutage(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	ago := func(min int) time.Time { return now.Add(-time.Duration(min) * time.Minute) }

	// One result a minute for an hour, still reporting and answering.
	if o := detectOutage(reportWindow{First: ago(60), Last: ago(0), LastAnswered: ago(0)}, 61, now); o != nil {
		t.Fatalf("covered period reported an outage: %+v", o)
	}

	// The agent reported cleanly for 40 minutes, then went quiet.
	o := detectOutage(reportWindow{First: ago(60), Last: ago(20), LastAnswered: ago(20)}, 41, now)
	if o == nil || o.Kind != outageSilent || o.Minutes != 19 {
		t.Fatalf("silent path: got %+v", o)
	}

	// Results keep arriving but nothing has answered for 25 minutes.
	o = detectOutage(reportWindow{First: ago(60), Last: ago(0), LastAnswered: ago(26)}, 61, now)
	if o == nil || o.Kind != outageUnanswered || o.Minutes != 25 {
		t.Fatalf("unanswered path: got %+v", o)
	}

	// One or two lost results are not an outage.
	if o := detectOutage(reportWindow{First: ago(60), Last: ago(0), LastAnswered: ago(2)}, 61, now); o != nil {
		t.Fatalf("two lost results reported an outage: %+v", o)
	}
	// A late report is not one either.
	if o := detectOutage(reportWindow{First: ago(60), Last: ago(2), LastAnswered: ago(2)}, 59, now); o != nil {
		t.Fatalf("a late report reported an outage: %+v", o)
	}
	// A test that runs every 10 minutes is not silent after 15.
	if o := detectOutage(reportWindow{First: ago(55), Last: ago(15), LastAnswered: ago(15)}, 5, now); o != nil {
		t.Fatalf("slow test reported an outage: %+v", o)
	}
	// Nothing ever answered: plain total loss, scored as such elsewhere.
	if o := detectOutage(reportWindow{First: ago(60), Last: ago(0)}, 61, now); o != nil {
		t.Fatalf("total loss reported an outage: %+v", o)
	}
	// Too few results to tell.
	if o := detectOutage(reportWindow{First: ago(30), Last: ago(30)}, 1, now); o != nil {
		t.Fatalf("single result reported an outage: %+v", o)
	}
}

func TestApplyOutage(t *testing.T) {
	// 25% loss averaged over the period: "poor", not failing.
	base := computeHealthVector(ProbeMetrics{AvgLatency: 13, PacketLoss: 25, SampleCount: 60}, noRouteData)

	h := applyOutage(base, &PathOutage{Kind: outageUnanswered, Minutes: 25})
	if h.OverallHealth != 0 || h.Grade != "critical" {
		t.Fatalf("unanswered path should fail outright: %+v", h)
	}
	if !strings.Contains(h.Summary, "No replies for the last 25 minutes") {
		t.Fatalf("summary: %q", h.Summary)
	}

	clean := computeHealthVector(ProbeMetrics{AvgLatency: 17, PacketLoss: 0, SampleCount: 40}, noRouteData)
	h = applyOutage(clean, &PathOutage{Kind: outageSilent, Minutes: 47})
	if h.Grade != "unknown" {
		t.Fatalf("a path with no recent results must not keep its healthy grade: %+v", h)
	}
	if !strings.Contains(h.Summary, "No results for the last 47 minutes") {
		t.Fatalf("summary: %q", h.Summary)
	}

	if got := applyOutage(clean, nil); got.OverallHealth != clean.OverallHealth {
		t.Fatalf("no outage must leave the score alone")
	}
}

// One agent goes offline. The paths it tests go quiet and the paths toward it
// stop being answered; both belong to it, and its peers keep their scores.
func TestMeshOfflineAgentOwnsItsOutage(t *testing.T) {
	agents := meshFleet(3)
	for i := range agents {
		agents[i].LastSeenAt = time.Now()
	}
	agents[2].LastSeenAt = time.Now().Add(-time.Hour) // agent 3 is offline

	good := func(dst uint) trafficStats {
		return trafficStats{AvgRTT: 15, PacketLoss: 0, Count: 60, TargetAgent: dst}
	}
	traffic := map[string]trafficStats{
		"1:a2": good(2), "2:a1": good(1),
		// Toward the offline agent: a quarter of the period lost, all of it at the end.
		"1:a3": {AvgRTT: 13, PacketLoss: 25, Count: 60, TargetAgent: 3, Outage: &PathOutage{Kind: outageUnanswered, Minutes: 15}},
		"2:a3": {AvgRTT: 13, PacketLoss: 25, Count: 60, TargetAgent: 3, Outage: &PathOutage{Kind: outageUnanswered, Minutes: 15}},
		// From it: clean figures for the part of the period it reported.
		"3:a1": {AvgRTT: 17, PacketLoss: 0, Count: 45, TargetAgent: 1, Outage: &PathOutage{Kind: outageSilent, Minutes: 15}},
		"3:a2": {AvgRTT: 17, PacketLoss: 0, Count: 45, TargetAgent: 2, Outage: &PathOutage{Kind: outageSilent, Minutes: 15}},
	}
	mesh := buildHealthMesh(agents, map[string]pingStats{}, map[string]mtrStats{}, traffic)

	for _, l := range mesh.Links {
		touches3 := l.SourceAgentID == 3 || l.TargetAgentID == 3
		if !touches3 {
			if l.Health.OverallHealth < 90 {
				t.Errorf("%d→%d should be untouched, got %.0f", l.SourceAgentID, l.TargetAgentID, l.Health.OverallHealth)
			}
			continue
		}
		if l.Health.OverallHealth != 0 {
			t.Errorf("%d→%d should be failing, got %.0f (%s)", l.SourceAgentID, l.TargetAgentID, l.Health.OverallHealth, l.Health.Summary)
		}
		want := "destination"
		if l.SourceAgentID == 3 {
			want = "source"
		}
		if l.FaultAt != want {
			t.Errorf("%d→%d fault at %q, want %q", l.SourceAgentID, l.TargetAgentID, l.FaultAt, want)
		}
	}
	for _, n := range mesh.Nodes {
		if n.AgentID == 3 {
			if n.Health.OverallHealth != 0 {
				t.Errorf("offline agent scored %.0f", n.Health.OverallHealth)
			}
			continue
		}
		if n.Health.OverallHealth < 90 {
			t.Errorf("agent %d is pulled down by the offline agent: %.0f (%s)", n.AgentID, n.Health.OverallHealth, n.Health.Summary)
		}
	}
}

// A path toward an offline agent is that agent's outage, not its tester's.
func TestOfflineFarEndIsNotChargedToTheTester(t *testing.T) {
	agents := map[uint]agentInfo{
		1: {ID: 1, Name: "a1", LastSeenAt: time.Now()},
		2: {ID: 2, Name: "a2", LastSeenAt: time.Now().Add(-time.Hour)},
	}
	dead := applyOutage(computeHealthVector(ProbeMetrics{AvgLatency: 13, PacketLoss: 25, SampleCount: 60}, noRouteData),
		&PathOutage{Kind: outageUnanswered, Minutes: 15})
	e := chargeOfflineFarEnd(ProbeHealthEntry{Target: "a2", ProbeType: "TRAFFICSIM", Health: dead,
		Outage: &PathOutage{Kind: outageUnanswered, Minutes: 15}}, agents, 2)
	if !e.SharedFault || !strings.Contains(e.Health.Summary, "a2 is offline") {
		t.Fatalf("path to an offline agent should be charged to it: %+v", e)
	}
	good := ProbeHealthEntry{Target: "1.1.1.1", ProbeType: "PING",
		Health: computeHealthVector(ProbeMetrics{AvgLatency: 12, SampleCount: 60}, noRouteData)}
	h := scoreAgentPaths([]ProbeHealthEntry{e, good}, good.Health)
	if h.OverallHealth < 90 {
		t.Fatalf("tester pulled down by the offline agent: %.0f (%s)", h.OverallHealth, h.Summary)
	}

	// The far end is online, so the failure stays with the path.
	agents[2] = agentInfo{ID: 2, Name: "a2", LastSeenAt: time.Now()}
	e = chargeOfflineFarEnd(ProbeHealthEntry{Target: "a2", ProbeType: "TRAFFICSIM", Health: dead,
		Outage: &PathOutage{Kind: outageUnanswered, Minutes: 15}}, agents, 2)
	if e.SharedFault {
		t.Fatalf("an online far end must not absorb the failure")
	}
}

func TestTraceOutageWeighedAgainstOtherTests(t *testing.T) {
	agents := map[uint]agentInfo{1: {ID: 1, Name: "a1"}}
	stopped := mtrStats{AvgLatency: 20, PacketLoss: 33, Count: 12, Reached: 8, Outage: &PathOutage{Kind: outageUnanswered, Minutes: 20}}
	path := func(ping map[string]pingStats, mtr mtrStats) *pathRollup {
		t.Helper()
		p := rollupPaths(agents, nil, ping, map[string]mtrStats{"1:t": mtr}, nil)[pathKey{src: 1, dest: "t"}]
		if p == nil {
			t.Fatalf("no path was built")
		}
		return p
	}

	// Traceroute is the only test: traces that stopped arriving are an outage.
	p := path(nil, stopped)
	if p.Outage == nil {
		t.Fatalf("sole traceroute that stopped arriving should be an outage")
	}
	if h := p.settledHealth(); h.OverallHealth != 0 {
		t.Fatalf("stopped traceroute should fail, got %.0f (%s)", h.OverallHealth, h.Summary)
	}
	// Ping still gets through: the target only began ignoring traceroute.
	if p := path(map[string]pingStats{"1:t": {AvgLatency: 10, PacketLoss: 0, Count: 60}}, stopped); p.Outage != nil || p.Base != "PING" {
		t.Fatalf("ping gets through, so this is not an outage: base %s, %+v", p.Base, p.Outage)
	}
	// Ping stopped being answered too: it is one.
	if p := path(map[string]pingStats{"1:t": {PacketLoss: 30, Count: 60, Outage: &PathOutage{Kind: outageUnanswered, Minutes: 20}}}, stopped); p.Outage == nil {
		t.Fatalf("ping and traceroute both stopped: should be an outage")
	}
	// A traceroute that went quiet beside a ping that still reports is the
	// traceroute being removed, not the path failing.
	silent := mtrStats{Count: 8, Reached: 8, Outage: &PathOutage{Kind: outageSilent, Minutes: 30}}
	if p := path(map[string]pingStats{"1:t": {AvgLatency: 10, Count: 60}}, silent); p.Outage != nil {
		t.Fatalf("ping still reports, so the path is being measured: %+v", p.Outage)
	}
	// On its own, a traceroute that went quiet leaves the path unmeasured.
	if p := path(nil, silent); p.Outage == nil || p.Outage.Kind != outageSilent || p.settledHealth().Grade != "unknown" {
		t.Fatalf("silent sole traceroute: %+v", p.Outage)
	}
}

// Traceroute is the only test between two agents and the far one goes offline.
func TestMeshTracerouteOnlyOutage(t *testing.T) {
	agents := meshFleet(2)
	agents[0].LastSeenAt = time.Now()
	agents[1].LastSeenAt = time.Now().Add(-time.Hour)
	mtr := map[string]mtrStats{
		"1:a2": {AvgLatency: 20, PacketLoss: 30, Count: 12, Reached: 8, TargetAgent: 2,
			Outage: &PathOutage{Kind: outageUnanswered, Minutes: 20}},
	}
	mesh := buildHealthMesh(agents, map[string]pingStats{}, mtr, map[string]trafficStats{})
	if len(mesh.Links) != 1 {
		t.Fatalf("want 1 link, got %d", len(mesh.Links))
	}
	l := mesh.Links[0]
	if l.Health.OverallHealth != 0 || l.FaultAt != "destination" || !strings.Contains(l.Health.Summary, "a2 is offline") {
		t.Fatalf("link: score %.0f fault %q summary %q", l.Health.OverallHealth, l.FaultAt, l.Health.Summary)
	}
}
