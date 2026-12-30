package alert

import (
	"strings"
	"testing"
	"time"
)

func notifyFixture() (*AlertRule, *Alert) {
	probe, agent := uint(12), uint(7)
	rule := &AlertRule{ID: 3, Name: "Sustained loss", NotifyResolved: true}
	a := &Alert{
		ID: 40, WorkspaceID: 2, ProbeID: &probe, AgentID: &agent,
		AgentName: "Office", ProbeTarget: "Datacentre", ProbeType: "AGENT",
		Metric: MetricPacketLoss, Value: 30, Threshold: 5, Severity: SeverityCritical,
		Status: StatusActive, Message: "Packet loss on the return path: 30.0% (limit 5.0%)",
		TriggeredAt: time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC),
	}
	return rule, a
}

func TestPayloadMarksTheEvent(t *testing.T) {
	rule, a := notifyFixture()
	p := buildPayload(rule, a, EventTriggered)
	if p.Event != "triggered" || p.Status != "active" || p.ResolvedAt != nil || p.DurationSeconds != 0 {
		t.Errorf("triggered payload = %+v", p)
	}
	if p.RuleName != "Sustained loss" {
		t.Errorf("rule name = %q", p.RuleName)
	}

	at := a.TriggeredAt.Add(42 * time.Minute)
	a.ResolvedAt = &at
	p = buildPayload(rule, a, EventResolved)
	if p.Event != "resolved" || p.Status != "resolved" || p.ResolvedAt == nil || p.DurationSeconds != 42*60 {
		t.Errorf("resolved payload = %+v", p)
	}
}

func TestPanelLinksUseThePublicAddress(t *testing.T) {
	_, a := notifyFixture()
	old := panelBaseURL
	defer func() { panelBaseURL = old }()

	SetPanelBaseURL(func() string { return "https://panel.example.test/" })
	if got := buildPanelURL(a); got != "https://panel.example.test/workspaces/2/agents/7/probes/12" {
		t.Errorf("probe link = %q", got)
	}
	a.ProbeID = nil
	if got := buildPanelURL(a); got != "https://panel.example.test/workspaces/2/agents/7" {
		t.Errorf("agent link = %q", got)
	}
}

func TestAlertEmailSaysWhatAndWhere(t *testing.T) {
	rule, a := notifyFixture()
	e := buildAlertEmailContent(rule, a, EventTriggered)
	if e.Subject != "[Critical] Sustained loss: Office → Datacentre" {
		t.Errorf("subject = %q", e.Subject)
	}
	for _, want := range []string{"Packet loss on the return path: 30.0%", "Agent: Office", "Target: Datacentre", "Started: Jan 2, 10:00 UTC"} {
		if !strings.Contains(e.Body, want) {
			t.Errorf("body is missing %q:\n%s", want, e.Body)
		}
	}
}

func TestResolvedEmailSaysHowLongItLasted(t *testing.T) {
	rule, a := notifyFixture()
	at := a.TriggeredAt.Add(95 * time.Minute)
	a.ResolvedAt = &at
	e := buildAlertEmailContent(rule, a, EventResolved)
	if e.Subject != "[Resolved] Sustained loss: Office → Datacentre" {
		t.Errorf("subject = %q", e.Subject)
	}
	for _, want := range []string{"Cleared: Jan 2, 11:35 UTC", "Lasted: 1h 35m"} {
		if !strings.Contains(e.Body, want) {
			t.Errorf("body is missing %q:\n%s", want, e.Body)
		}
	}
}

func TestAlertEmailEscapesWhatItQuotes(t *testing.T) {
	rule, a := notifyFixture()
	rule.Name = `<script>alert(1)</script>`
	a.ProbeTarget = `"><img src=x onerror=1>`
	e := buildAlertEmailContent(rule, a, EventTriggered)
	if strings.Contains(e.BodyHTML, "<script>") || strings.Contains(e.BodyHTML, "<img src=x") {
		t.Error("rule name or target reached the HTML body unescaped")
	}
}

func TestWebhookURLValidation(t *testing.T) {
	for _, ok := range []string{"", "  ", "https://hooks.example.test/x", "http://10.0.0.5:9000/alert"} {
		if err := validateWebhookURL(ok); err != nil {
			t.Errorf("%q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"hooks.example.test/x", "ftp://example.test", "javascript:alert(1)", "https://"} {
		if err := validateWebhookURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestScopeIDTreatsZeroAsNone(t *testing.T) {
	zero, seven := uint(0), uint(7)
	if scopeID(nil) != nil || scopeID(&zero) != nil {
		t.Error("nil and 0 must both mean no scope")
	}
	if got := scopeID(&seven); got == nil || *got != 7 {
		t.Error("a real ID must be kept")
	}
}
