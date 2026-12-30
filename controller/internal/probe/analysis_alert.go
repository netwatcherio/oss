package probe

import (
	"context"
	"fmt"
	"strings"

	"netwatcher-controller/internal/alert"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// EvaluateAnalysisIncidents evaluates AI analysis incidents against workspace alert rules
// and creates alerts for any matching rules. This bridges the analysis engine into the
// existing alert pipeline (panel, webhook, email notifications).
func EvaluateAnalysisIncidents(ctx context.Context, pg *gorm.DB, workspaceID uint, analysis *WorkspaceAnalysis) error {
	if analysis == nil {
		return nil
	}

	// Load workspace alert rules that use AI analysis metrics
	rules, err := alert.ListRulesByWorkspace(ctx, pg, workspaceID)
	if err != nil {
		return fmt.Errorf("loading alert rules: %w", err)
	}

	// Filter to only AI analysis metric rules
	var analysisRules []alert.AlertRule
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		if isAnalysisMetric(rule.Metric) {
			analysisRules = append(analysisRules, rule)
		}
	}

	if len(analysisRules) == 0 {
		return nil
	}

	for i := range analysisRules {
		rule := &analysisRules[i]
		var findings []alert.Finding
		for _, r := range evaluateAnalysisRule(rule, analysis) {
			if !r.triggered {
				continue
			}
			findings = append(findings, alert.Finding{
				Subject: r.subject,
				Value:   r.value,
				Message: r.message,
				Context: alert.AlertContext{AgentID: r.agentID, AgentName: r.agentName},
			})
		}
		// Every finding gets its own alert, and an alert resolves when the
		// analysis no longer reports it. Before, one open alert blocked the
		// rule for good: nothing ever resolved it.
		opened, resolved := alert.SyncFindings(ctx, pg, rule, findings, nil)
		if opened > 0 || resolved > 0 {
			log.Infof("[analysis_alert] rule '%s' (workspace %d): %d opened, %d resolved", rule.Name, workspaceID, opened, resolved)
		}
	}

	return nil
}

// isAnalysisMetric checks if a metric is an AI analysis type
func isAnalysisMetric(m alert.Metric) bool {
	switch m {
	case alert.MetricHealthScore,
		alert.MetricLatencyBaseline,
		alert.MetricLossBaseline,
		alert.MetricIPChange,
		alert.MetricISPChange,
		alert.MetricIncidentCount:
		return true
	}
	return false
}

type analysisEvalResult struct {
	triggered bool
	subject   string // what the finding is about; one open alert per subject
	value     float64
	message   string
	agentName string
	agentID   uint
}

func evaluateAnalysisRule(rule *alert.AlertRule, analysis *WorkspaceAnalysis) []analysisEvalResult {
	var results []analysisEvalResult

	switch rule.Metric {
	case alert.MetricHealthScore:
		value := analysis.OverallHealth.OverallHealth
		if alert.ShouldTrigger(rule.Operator, value, rule.Threshold) {
			results = append(results, analysisEvalResult{
				triggered: true,
				subject:   "workspace",
				value:     value,
				message:   fmt.Sprintf("Workspace health score is %.0f (limit %.0f)", value, rule.Threshold),
			})
		}

	case alert.MetricIncidentCount:
		// Informational findings (an address change, say) are not incidents
		// to count; only warnings and critical ones are.
		var counted []DetectedIncident
		for _, inc := range analysis.Incidents {
			if inc.Severity == "warning" || inc.Severity == "critical" {
				counted = append(counted, inc)
			}
		}
		count := float64(len(counted))
		if alert.ShouldTrigger(rule.Operator, count, rule.Threshold) {
			results = append(results, analysisEvalResult{
				triggered: true,
				subject:   "workspace",
				value:     count,
				message:   fmt.Sprintf("%d active incidents (%s)", int(count), countSeverities(counted)),
			})
		}

	case alert.MetricLatencyBaseline:
		for _, inc := range analysis.Incidents {
			if !strings.Contains(inc.ID, "latency_regression") {
				continue
			}
			results = append(results, analysisEvalResult{
				triggered: true,
				subject:   inc.ID,
				value:     1,
				message:   inc.Title + " — " + inc.SuggestedCause,
				agentName: firstOrEmpty(inc.AffectedAgents),
			})
		}

	case alert.MetricLossBaseline:
		for _, inc := range analysis.Incidents {
			if !strings.Contains(inc.ID, "loss_regression") {
				continue
			}
			results = append(results, analysisEvalResult{
				triggered: true,
				subject:   inc.ID,
				value:     1,
				message:   inc.Title + " — " + inc.SuggestedCause,
				agentName: firstOrEmpty(inc.AffectedAgents),
			})
		}

	case alert.MetricIPChange:
		for _, inc := range analysis.Incidents {
			if !strings.Contains(inc.ID, "ip_change") {
				continue
			}
			results = append(results, analysisEvalResult{
				triggered: true,
				subject:   inc.ID,
				value:     1,
				message:   inc.Title + " — " + strings.Join(inc.Evidence, "; "),
				agentName: firstOrEmpty(inc.AffectedAgents),
			})
		}

	case alert.MetricISPChange:
		for _, inc := range analysis.Incidents {
			if !strings.Contains(inc.ID, "isp_change") {
				continue
			}
			results = append(results, analysisEvalResult{
				triggered: true,
				subject:   inc.ID,
				value:     1,
				message:   inc.Title + " — " + inc.SuggestedCause,
				agentName: firstOrEmpty(inc.AffectedAgents),
			})
		}
	}

	return results
}

func countSeverities(incidents []DetectedIncident) string {
	critical, warning, info := 0, 0, 0
	for _, inc := range incidents {
		switch inc.Severity {
		case "critical":
			critical++
		case "warning":
			warning++
		default:
			info++
		}
	}
	parts := []string{}
	if critical > 0 {
		parts = append(parts, fmt.Sprintf("%d critical", critical))
	}
	if warning > 0 {
		parts = append(parts, fmt.Sprintf("%d warning", warning))
	}
	if info > 0 {
		parts = append(parts, fmt.Sprintf("%d info", info))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

func firstOrEmpty(s []string) string {
	if len(s) > 0 {
		return s[0]
	}
	return ""
}
