package reports

import (
	"context"
	"fmt"
	"strings"
	"time"

	"netwatcher-controller/internal/probe"

	"gorm.io/gorm"
)

// alertSlack is how far outside an incident's episodes an alert may start
// and still belong to it. Rules wait for a run of bad results before they
// fire and for a run of clean ones before they clear, so an alert trails
// the incident it is about by a few minutes at each end.
const alertSlack = 15 * time.Minute

// Why an incident has no alert.
const (
	// No enabled rule watches for this kind of problem on this path.
	AlertGapNoRule = "no_rule"
	// A rule covers it and still nothing fired.
	AlertGapDidNotFire = "rule_did_not_fire"
)

// incidentRuleMetrics are the alert metrics that describe each kind of
// incident. The first is the one to suggest when no rule exists.
var incidentRuleMetrics = map[string][]string{
	probe.EpisodeOutage:  {"path_silent", "offline"},
	probe.EpisodeLoss:    {"packet_loss", "loss_baseline", "mos"},
	probe.EpisodeJitter:  {"jitter", "mos"},
	probe.EpisodeLatency: {"latency", "latency_baseline", "mos"},
}

var ruleMetricNames = map[string]string{
	"path_silent": "Path Stopped Reporting",
	"packet_loss": "Packet Loss",
	"jitter":      "Jitter",
	"latency":     "Latency",
}

// reportRule is the part of an alert rule that decides whether it covers
// an incident.
type reportRule struct {
	Metric  string
	ProbeID *uint
	AgentID *uint
}

// alertScope says whose alerts a report covers.
type alertScope struct {
	WorkspaceID uint // whole workspace when AgentID is 0
	AgentID     uint
	ProbeID     uint
}

func fetchReportRules(ctx context.Context, db *gorm.DB, workspaceID uint) []reportRule {
	if db == nil || workspaceID == 0 {
		return nil
	}
	var rules []reportRule
	db.WithContext(ctx).Table("alert_rules").
		Select("metric, probe_id, agent_id").
		Where("workspace_id = ? AND enabled = true AND deleted_at IS NULL", workspaceID).
		Scan(&rules)
	return rules
}

func parseReportTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// alertCoversIncident reports whether the alert is about the same thing as
// the incident: the right kind of metric, on the same path or agent.
func alertCoversIncident(a *VoiceReportAlertJSON, i *VoiceQualityIssueJSON) bool {
	ok := false
	for _, m := range incidentRuleMetrics[i.Category] {
		if m == a.Metric {
			ok = true
			break
		}
	}
	if !ok {
		return false
	}
	if i.ProbeID == 0 {
		// A finding about a whole agent: its offline alert, or a silence
		// alert on the agent or any of its paths.
		if i.ReporterAgentID == 0 {
			return false
		}
		return a.AgentID == i.ReporterAgentID ||
			a.subjectKey == fmt.Sprintf("agent:%d", i.ReporterAgentID) ||
			strings.HasSuffix(a.subjectKey, fmt.Sprintf(":%d", i.ReporterAgentID))
	}
	if a.ProbeID == i.ProbeID {
		// Alerts raised per direction must be for this direction. Older
		// alerts carry no direction and count for either.
		if strings.HasPrefix(a.subjectKey, "path:") && i.ReporterAgentID != 0 {
			return a.subjectKey == fmt.Sprintf("path:%d:%d", i.ProbeID, i.ReporterAgentID)
		}
		return true
	}
	// A silent path whose agent was down is reported as one alert about
	// the agent.
	if i.Category == probe.EpisodeOutage && i.ReporterAgentID != 0 {
		return a.Metric == "offline" && a.AgentID == i.ReporterAgentID ||
			a.subjectKey == fmt.Sprintf("agent:%d", i.ReporterAgentID)
	}
	return false
}

func alertOverlapsIncident(a *VoiceReportAlertJSON, i *VoiceQualityIssueJSON, now time.Time) bool {
	start := parseReportTime(a.TriggeredAt)
	if start.IsZero() {
		return false
	}
	end := now
	if a.ResolvedAt != "" {
		end = parseReportTime(a.ResolvedAt)
	}
	for _, e := range i.Episodes {
		es, ee := parseReportTime(e.Start).Add(-alertSlack), parseReportTime(e.End).Add(alertSlack)
		if e.Ongoing {
			ee = now.Add(alertSlack)
		}
		if start.Before(ee) && es.Before(end) {
			return true
		}
	}
	return false
}

func ruleCoversIncident(r reportRule, i *VoiceQualityIssueJSON) bool {
	ok := false
	for _, m := range incidentRuleMetrics[i.Category] {
		if m == r.Metric {
			ok = true
			break
		}
	}
	if !ok {
		return false
	}
	if r.ProbeID != nil && *r.ProbeID != i.ProbeID {
		return false
	}
	// An agent-scoped rule covers the probes the agent runs and the return
	// direction of probes run toward it; the reporter is the side known
	// here, so a rule scoped to the other end is given the benefit.
	return true
}

// matchIncidentsToAlerts links each incident to the alerts raised for it,
// and says for the ones nobody was alerted about whether a rule could
// have caught them. It returns how many warning or critical incidents
// raised no alert.
func matchIncidentsToAlerts(issues []VoiceQualityIssueJSON, alerts []VoiceReportAlertJSON, rules []reportRule, now time.Time) (unalerted int) {
	for n := range issues {
		i := &issues[n]
		if len(i.Episodes) == 0 {
			continue
		}
		for m := range alerts {
			a := &alerts[m]
			if !alertCoversIncident(a, i) || !alertOverlapsIncident(a, i, now) {
				continue
			}
			i.AlertIDs = append(i.AlertIDs, a.ID)
			if a.IncidentID == "" {
				a.IncidentID = i.ID
				a.IncidentTitle = i.Title
			}
		}
		if len(i.AlertIDs) > 0 || i.Severity == "info" {
			continue
		}
		unalerted++
		i.AlertGap = AlertGapNoRule
		for _, r := range rules {
			if ruleCoversIncident(r, i) {
				i.AlertGap = AlertGapDidNotFire
				break
			}
		}
		metrics := incidentRuleMetrics[i.Category]
		if len(metrics) == 0 {
			continue
		}
		name := ruleMetricNames[metrics[0]]
		if i.AlertGap == AlertGapNoRule {
			i.AlertHint = fmt.Sprintf("No alert was raised: no enabled rule watches for this. A \"%s\" rule would report it next time.", name)
		} else {
			i.AlertHint = "No alert was raised although a rule covers this. Its threshold may be too loose for what happened here, or the rule was added or enabled afterwards."
		}
	}
	return unalerted
}

// attachAlerts loads the alerts and rules for a report and lines them up
// with its incidents.
func attachAlerts(ctx context.Context, db *gorm.DB, out *VoiceReportDataJSON, scope alertScope, from, to time.Time) {
	out.Alerts = fetchReportAlerts(ctx, db, scope, from, to)
	rules := fetchReportRules(ctx, db, scope.WorkspaceID)
	now := time.Now().UTC()
	if !to.IsZero() && to.Before(now) {
		now = to.UTC()
	}
	out.Summary.UnalertedCount = matchIncidentsToAlerts(out.Issues, out.Alerts, rules, now)
}
