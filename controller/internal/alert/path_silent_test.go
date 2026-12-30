package alert

import (
	"strings"
	"testing"
	"time"
)

func silenceFixture(now time.Time) (map[uint]silenceAgent, *AlertRule) {
	agents := map[uint]silenceAgent{
		1: {ID: 1, Name: "Office", LastSeenAt: now.Add(-20 * time.Second)},
		2: {ID: 2, Name: "Datacentre", LastSeenAt: now.Add(-30 * time.Second)},
	}
	return agents, &AlertRule{ID: 9, Metric: MetricPathSilent, Operator: OperatorGT, Threshold: 10}
}

func TestPathSilenceFiresPerPathWhileAgentIsUp(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	agents, rule := silenceFixture(now)
	paths := []silentPath{
		{ProbeID: 5, ProbeType: "AGENT", IntervalSec: 60, OwnerID: 1, ReporterID: 1, Target: "Datacentre", LastResult: now.Add(-time.Minute)},
		{ProbeID: 5, ProbeType: "AGENT", IntervalSec: 60, OwnerID: 1, ReporterID: 2, Target: "Datacentre", LastResult: now.Add(-45 * time.Minute)},
		{ProbeID: 6, ProbeType: "PING", IntervalSec: 60, OwnerID: 2, ReporterID: 2, Target: "192.0.2.1", LastResult: now.Add(-time.Minute)},
	}
	findings, reporting := planPathSilence(rule, paths, agents, now)
	if len(findings) != 1 {
		t.Fatalf("want 1 finding, got %d: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.Subject != "path:5:2" {
		t.Errorf("subject = %q", f.Subject)
	}
	if !strings.Contains(f.Message, "Datacentre → Office (return path) has not reported for 45 min (limit 10 min)") {
		t.Errorf("message = %q", f.Message)
	}
	if f.Context.ProbeID != 5 || f.Context.AgentID != 1 {
		t.Errorf("context = %+v", f.Context)
	}
	if !reporting["path:5:1"] || reporting["path:5:2"] {
		t.Errorf("reporting = %v", reporting)
	}
}

func TestPathSilenceCollapsesToOneAlertWhenAgentIsOffline(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	agents, rule := silenceFixture(now)
	a := agents[2]
	a.LastSeenAt = now.Add(-40 * time.Minute)
	agents[2] = a
	var paths []silentPath
	for i := uint(0); i < 4; i++ {
		paths = append(paths, silentPath{ProbeID: 10 + i, ProbeType: "PING", IntervalSec: 60, OwnerID: 2, ReporterID: 2, Target: "host", LastResult: now.Add(-41 * time.Minute)})
	}
	findings, _ := planPathSilence(rule, paths, agents, now)
	if len(findings) != 1 {
		t.Fatalf("want 1 finding for the agent, got %d", len(findings))
	}
	if findings[0].Subject != "agent:2" {
		t.Errorf("subject = %q", findings[0].Subject)
	}
	msg := findings[0].Message
	if !strings.Contains(msg, "Datacentre has stopped reporting on all 4 of its paths") || !strings.Contains(msg, "last checked in 40 min ago") {
		t.Errorf("message = %q", msg)
	}
}

func TestPathSilenceAllPathsQuietButAgentCheckingIn(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	agents, rule := silenceFixture(now)
	paths := []silentPath{
		{ProbeID: 1, ProbeType: "PING", IntervalSec: 60, OwnerID: 1, ReporterID: 1, Target: "a", LastResult: now.Add(-30 * time.Minute)},
		{ProbeID: 2, ProbeType: "PING", IntervalSec: 60, OwnerID: 1, ReporterID: 1, Target: "b", LastResult: now.Add(-31 * time.Minute)},
	}
	findings, _ := planPathSilence(rule, paths, agents, now)
	if len(findings) != 1 || findings[0].Subject != "agent:1" {
		t.Fatalf("findings = %+v", findings)
	}
	if !strings.Contains(findings[0].Message, "still checking in") {
		t.Errorf("message = %q", findings[0].Message)
	}
}

func TestPathSilenceRespectsProbeIntervalAndScope(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	agents, rule := silenceFixture(now)
	// A traceroute every 10 minutes is not late at 15 under a 10-minute rule.
	slow := silentPath{ProbeID: 3, ProbeType: "MTR", IntervalSec: 600, OwnerID: 1, ReporterID: 1, Target: "x", LastResult: now.Add(-15 * time.Minute)}
	other := silentPath{ProbeID: 4, ProbeType: "PING", IntervalSec: 60, OwnerID: 1, ReporterID: 1, Target: "y", LastResult: now.Add(-time.Minute)}
	if f, _ := planPathSilence(rule, []silentPath{slow, other}, agents, now); len(f) != 0 {
		t.Errorf("slow probe fired early: %+v", f)
	}
	slow.LastResult = now.Add(-31 * time.Minute)
	if f, _ := planPathSilence(rule, []silentPath{slow, other}, agents, now); len(f) != 1 || f[0].Subject != "path:3:1" {
		t.Errorf("slow probe did not fire after three intervals: %+v", f)
	}

	// Scoped to another probe or another agent: not this rule's business.
	pid := uint(4)
	rule.ProbeID = &pid
	if f, _ := planPathSilence(rule, []silentPath{slow, other}, agents, now); len(f) != 0 {
		t.Errorf("probe scope ignored: %+v", f)
	}
	rule.ProbeID = nil
	aid := uint(2)
	rule.AgentID = &aid
	if f, _ := planPathSilence(rule, []silentPath{slow, other}, agents, now); len(f) != 0 {
		t.Errorf("agent scope ignored: %+v", f)
	}
}

func TestPathSilenceIgnoresDeletedReporter(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	agents, rule := silenceFixture(now)
	p := silentPath{ProbeID: 5, ProbeType: "AGENT", IntervalSec: 60, OwnerID: 1, ReporterID: 77, Target: "gone", LastResult: now.Add(-5 * time.Hour)}
	if f, _ := planPathSilence(rule, []silentPath{p}, agents, now); len(f) != 0 {
		t.Errorf("deleted reporter fired: %+v", f)
	}
}

func TestSpanText(t *testing.T) {
	for d, want := range map[time.Duration]string{
		20 * time.Second:            "under a minute",
		12 * time.Minute:            "12 min",
		3 * time.Hour:               "3h",
		3*time.Hour + 5*time.Minute: "3h 5m",
		48 * time.Hour:              "2d",
		52 * time.Hour:              "2d 4h",
	} {
		if got := spanText(d); got != want {
			t.Errorf("spanText(%v) = %q, want %q", d, got, want)
		}
	}
}
