package reports

import (
	"os"
	"strings"
	"testing"
	"time"

	"netwatcher-controller/internal/probe"

	"github.com/jung-kurt/gofpdf"
)

var incT0 = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

func at(d time.Duration) string { return incT0.Add(d).Format(time.RFC3339) }

func incident(id, kind string, probeID, reporter uint, start, end time.Duration) VoiceQualityIssueJSON {
	return VoiceQualityIssueJSON{
		ID: id, Category: kind, Severity: "warning", Title: "Office → Datacentre " + kind,
		ProbeID: probeID, ReporterAgentID: reporter,
		Episodes: []VoiceEpisodeJSON{{Kind: kind, Start: at(start), End: at(end), Severity: "warning"}},
	}
}

func alertRow(id uint, metric string, probeID, agentID uint, subject string, start, end time.Duration) VoiceReportAlertJSON {
	a := VoiceReportAlertJSON{ID: id, Metric: metric, ProbeID: probeID, AgentID: agentID, TriggeredAt: at(start), Status: "active", subjectKey: subject}
	if end > 0 {
		a.ResolvedAt, a.Status = at(end), "resolved"
	}
	return a
}

func TestIncidentMatchesAlertForItsDirection(t *testing.T) {
	issues := []VoiceQualityIssueJSON{
		incident("fwd", probe.EpisodeLoss, 7, 1, 2*time.Hour, 3*time.Hour),
		incident("rev", probe.EpisodeLoss, 7, 2, 2*time.Hour, 3*time.Hour),
	}
	alerts := []VoiceReportAlertJSON{
		// Fired a few minutes in, for the return direction only.
		alertRow(10, "packet_loss", 7, 1, "path:7:2", 2*time.Hour+4*time.Minute, 3*time.Hour+3*time.Minute),
	}
	unalerted := matchIncidentsToAlerts(issues, alerts, nil, incT0.Add(24*time.Hour))
	if len(issues[0].AlertIDs) != 0 || len(issues[1].AlertIDs) != 1 || issues[1].AlertIDs[0] != 10 {
		t.Fatalf("alert ids: fwd %v rev %v", issues[0].AlertIDs, issues[1].AlertIDs)
	}
	if unalerted != 1 || issues[0].AlertGap != AlertGapNoRule || !strings.Contains(issues[0].AlertHint, "Packet Loss") {
		t.Errorf("forward gap = %q hint %q (unalerted %d)", issues[0].AlertGap, issues[0].AlertHint, unalerted)
	}
	if alerts[0].IncidentID != "rev" {
		t.Errorf("alert linked to %q", alerts[0].IncidentID)
	}
}

func TestAlertMustBeTheRightKindAndTime(t *testing.T) {
	now := incT0.Add(24 * time.Hour)
	for _, c := range []struct {
		name  string
		alert VoiceReportAlertJSON
		match bool
	}{
		{"same probe, wrong kind of metric", alertRow(1, "jitter", 7, 1, "", 2*time.Hour, 3*time.Hour), false},
		{"hours before", alertRow(2, "packet_loss", 7, 1, "", 30*time.Minute, time.Hour), false},
		{"another probe", alertRow(3, "packet_loss", 8, 1, "", 2*time.Hour, 3*time.Hour), false},
		{"older alert with no direction", alertRow(4, "packet_loss", 7, 1, "", 2*time.Hour, 3*time.Hour), true},
		{"call quality alert at the same time", alertRow(5, "mos", 7, 1, "path:7:1", 2*time.Hour, 0), true},
		{"fired just after it ended", alertRow(6, "packet_loss", 7, 1, "path:7:1", 3*time.Hour+10*time.Minute, 0), true},
	} {
		issues := []VoiceQualityIssueJSON{incident("x", probe.EpisodeLoss, 7, 1, 2*time.Hour, 3*time.Hour)}
		matchIncidentsToAlerts(issues, []VoiceReportAlertJSON{c.alert}, nil, now)
		if got := len(issues[0].AlertIDs) == 1; got != c.match {
			t.Errorf("%s: matched = %v, want %v", c.name, got, c.match)
		}
	}
}

func TestSilentPathMatchesTheAgentAlert(t *testing.T) {
	now := incT0.Add(24 * time.Hour)
	path := []VoiceQualityIssueJSON{incident("gap", probe.EpisodeOutage, 7, 2, time.Hour, 2*time.Hour)}
	matchIncidentsToAlerts(path, []VoiceReportAlertJSON{alertRow(1, "path_silent", 0, 2, "agent:2", time.Hour+10*time.Minute, 2*time.Hour)}, nil, now)
	if len(path[0].AlertIDs) != 1 {
		t.Error("a silent path did not match the alert collapsed onto its agent")
	}
	whole := []VoiceQualityIssueJSON{incident("agent", probe.EpisodeOutage, 0, 2, time.Hour, 2*time.Hour)}
	matchIncidentsToAlerts(whole, []VoiceReportAlertJSON{
		alertRow(1, "offline", 0, 2, "agent:2", time.Hour+5*time.Minute, 2*time.Hour),
		alertRow(2, "path_silent", 9, 4, "path:9:2", time.Hour+10*time.Minute, 2*time.Hour),
		alertRow(3, "offline", 0, 5, "agent:5", time.Hour+5*time.Minute, 2*time.Hour),
	}, nil, now)
	if len(whole[0].AlertIDs) != 2 {
		t.Errorf("agent finding matched %v, want its offline alert and its path alert", whole[0].AlertIDs)
	}
}

func TestUnalertedIncidentSaysWhetherARuleExists(t *testing.T) {
	now := incT0.Add(24 * time.Hour)
	seven, eight := uint(7), uint(8)
	for _, c := range []struct {
		name  string
		rules []reportRule
		want  string
	}{
		{"no rules", nil, AlertGapNoRule},
		{"rule on another metric", []reportRule{{Metric: "jitter"}}, AlertGapNoRule},
		{"rule scoped to another probe", []reportRule{{Metric: "packet_loss", ProbeID: &eight}}, AlertGapNoRule},
		{"workspace-wide rule", []reportRule{{Metric: "packet_loss"}}, AlertGapDidNotFire},
		{"rule on this probe", []reportRule{{Metric: "mos", ProbeID: &seven}}, AlertGapDidNotFire},
	} {
		issues := []VoiceQualityIssueJSON{incident("x", probe.EpisodeLoss, 7, 1, time.Hour, 2*time.Hour)}
		if n := matchIncidentsToAlerts(issues, nil, c.rules, now); n != 1 || issues[0].AlertGap != c.want || issues[0].AlertHint == "" {
			t.Errorf("%s: gap = %q (unalerted %d)", c.name, issues[0].AlertGap, n)
		}
	}
	// Informational findings are not expected to alert anyone.
	info := []VoiceQualityIssueJSON{incident("x", probe.EpisodeLoss, 7, 1, time.Hour, 2*time.Hour)}
	info[0].Severity = "info"
	if n := matchIncidentsToAlerts(info, nil, nil, now); n != 0 || info[0].AlertGap != "" {
		t.Errorf("info incident counted as unalerted")
	}
}

func TestIncidentWording(t *testing.T) {
	one := incident("x", probe.EpisodeLoss, 7, 1, 2*time.Hour, 3*time.Hour+30*time.Minute)
	if got := incidentWhen(one, incT0.Add(24*time.Hour)); got != "Mar 1, 02:00 to Mar 1, 03:30 UTC (1 h 30 min)" {
		t.Errorf("when = %q", got)
	}
	one.Episodes = append(one.Episodes, VoiceEpisodeJSON{Kind: probe.EpisodeLoss, Start: at(5 * time.Hour), End: at(5*time.Hour + 20*time.Minute), Ongoing: true})
	if got := incidentWhen(one, incT0.Add(6*time.Hour)); got != "2 times between Mar 1, 02:00 to now UTC, 2 h 30 min in total" {
		t.Errorf("when = %q", got)
	}
	alerted := one
	alerted.AlertIDs = []uint{1}
	one.Ongoing = true
	if got := incidentHeadline([]VoiceQualityIssueJSON{one, alerted}); got != "2 incidents, 1 still happening. 1 raised no alert." {
		t.Errorf("headline = %q", got)
	}
	if got := incidentHeadline([]VoiceQualityIssueJSON{alerted}); got != "1 incident. Each one raised an alert." {
		t.Errorf("headline = %q", got)
	}
}

// TestRenderIncidentsPDF draws the section and checks it produces a PDF.
// Set REPORT_PDF_OUT to keep the file for a look.
func TestRenderIncidentsPDF(t *testing.T) {
	from, to := incT0, incT0.Add(7*24*time.Hour)
	gap := incident("gap", probe.EpisodeOutage, 7, 2, 30*time.Hour, 41*time.Hour)
	gap.Title = "Datacentre → Head Office stopped reporting 1 time, 11 h in total"
	gap.Severity, gap.Cause, gap.CauseLabel = "critical", probe.CauseAgentOffline, probe.CauseLabel(probe.CauseAgentOffline)
	gap.SuspectedCause = "The reporting agent also sent no system reports during the gap, so the agent itself was offline or cut off from the controller. The path may have been fine."
	gap.Recommendations = []string{"Check the reporting agent's host and its connection to the controller for these times."}
	gap.AlertIDs = []uint{4}

	loss := incident("loss", probe.EpisodeLoss, 7, 1, 60*time.Hour, 61*time.Hour)
	loss.Title = "Head Office → Datacentre lost packets 3 times, peaking at 18.4%"
	loss.Episodes = append(loss.Episodes,
		VoiceEpisodeJSON{Kind: probe.EpisodeLoss, Start: at(84 * time.Hour), End: at(85*time.Hour + 30*time.Minute), Severity: "warning"},
		VoiceEpisodeJSON{Kind: probe.EpisodeLoss, Start: at(108 * time.Hour), End: at(109 * time.Hour), Severity: "warning"})
	loss.Cause, loss.CauseLabel = probe.CauseOneDirection, probe.CauseLabel(probe.CauseOneDirection)
	loss.SuspectedCause = "Only this direction was affected; the other direction stayed clean through the same times."
	loss.Recommendations = []string{"Line the times up with the traceroute for this path to find the hop that dropped packets."}

	jit := incident("jit", probe.EpisodeJitter, 9, 1, 160*time.Hour, 168*time.Hour)
	jit.Title = "Head Office → Warehouse had high jitter 1 time, peaking at 64 ms"
	jit.Ongoing, jit.Episodes[0].Ongoing = true, true
	jit.SuspectedCause = "Packet timing became uneven for a stretch, typical of a congested or queueing link."

	issues := []VoiceQualityIssueJSON{jit, gap, loss}
	matchIncidentsToAlerts(issues, nil, []reportRule{{Metric: "jitter"}}, to)
	issues[1].AlertIDs, issues[1].AlertGap, issues[1].AlertHint = []uint{4}, "", ""

	for name, r := range map[string]reportIncidents{
		"incidents": {From: from, To: to, Incidents: issues},
		"none":      {From: from, To: to},
	} {
		pdf := gofpdf.New("P", "mm", "A4", "")
		pdf.SetMargins(pdfMargin, pdfMargin, pdfMargin)
		pdf.AddPage()
		renderIncidents(pdf, r)
		if err := pdf.Error(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if dir := os.Getenv("REPORT_PDF_OUT"); dir != "" {
			if err := pdf.OutputFileAndClose(dir + "/" + name + ".pdf"); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestSummaryIncidentRowAgreesWithTheSection(t *testing.T) {
	ep := []VoiceEpisodeJSON{{Kind: "outage"}}
	issues := []VoiceQualityIssueJSON{
		{Severity: "critical", Episodes: ep, Ongoing: true},
		{Severity: "warning", Episodes: ep},
		{Severity: "info", Episodes: ep}, // not listed as an incident
		{Severity: "critical"},           // a finding with no times
	}
	s := &WorkspaceSummary{IncidentCount: 3, PeriodIncidents: countPeriodIncidents(issues)}
	if got, want := s.PeriodIncidents.Total, len(incidentsOf(issues)); got != want {
		t.Fatalf("count = %d, section lists %d", got, want)
	}
	for _, c := range []struct {
		s    *WorkspaceSummary
		want [2]string
	}{
		{s, [2]string{"Incidents", "2 in this period, 1 still happening"}},
		{&WorkspaceSummary{PeriodIncidents: &periodIncidentCount{Total: 4}}, [2]string{"Incidents", "4 in this period"}},
		{&WorkspaceSummary{IncidentCount: 3, PeriodIncidents: &periodIncidentCount{}}, [2]string{"Incidents", "None in this period"}},
		{&WorkspaceSummary{IncidentCount: 3}, [2]string{"Open findings", "3 in the latest check"}},
	} {
		if got := incidentSummaryRow(c.s); got != c.want {
			t.Errorf("row = %q, want %q", got, c.want)
		}
	}
}
