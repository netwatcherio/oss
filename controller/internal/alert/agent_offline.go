package alert

import (
	"context"
	"fmt"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// AgentContext provides contextual information about the agent being evaluated
type AgentContext struct {
	AgentID     uint
	AgentName   string
	WorkspaceID uint
	LastSeenAt  time.Time
}

// EvaluateAgentOffline checks if agents are offline and creates alerts if needed.
// This should be called periodically (e.g., every minute) to check agent health.
func EvaluateAgentOffline(ctx context.Context, db *gorm.DB) error {
	// Get all enabled alert rules that use the offline metric
	var rules []AlertRule
	err := db.WithContext(ctx).
		Where("enabled = true AND metric = ?", MetricOffline).
		Find(&rules).Error
	if err != nil {
		return fmt.Errorf("failed to fetch offline alert rules: %w", err)
	}

	if len(rules) == 0 {
		return nil // No offline rules configured
	}

	// Group rules by workspace
	rulesByWorkspace := make(map[uint][]AlertRule)
	for _, rule := range rules {
		rulesByWorkspace[rule.WorkspaceID] = append(rulesByWorkspace[rule.WorkspaceID], rule)
	}

	now := time.Now()

	// Process each workspace
	for workspaceID, wsRules := range rulesByWorkspace {
		// Get all agents in this workspace
		type agentRow struct {
			ID         uint
			Name       string
			LastSeenAt time.Time
		}
		var agents []agentRow
		err := db.WithContext(ctx).
			Table("agents").
			Select("id, name, last_seen_at").
			Where("workspace_id = ? AND deleted_at IS NULL", workspaceID).
			Find(&agents).Error
		if err != nil {
			log.Warnf("alert.EvaluateAgentOffline: failed to fetch agents for workspace %d: %v", workspaceID, err)
			continue
		}

		for i := range wsRules {
			rule := &wsRules[i]
			var findings []Finding
			for _, agent := range agents {
				if rule.AgentID != nil && *rule.AgentID != agent.ID {
					continue
				}
				// An agent that has never checked in is not installed yet,
				// not offline; alerting on it buries the real ones.
				if agent.LastSeenAt.IsZero() {
					continue
				}
				minutes := now.Sub(agent.LastSeenAt).Minutes()
				if !ShouldTrigger(rule.Operator, minutes, rule.Threshold) {
					continue
				}
				findings = append(findings, Finding{
					Subject: fmt.Sprintf("agent:%d", agent.ID),
					Value:   minutes,
					Message: fmt.Sprintf("%s has not checked in for %s (limit %s).", agent.Name, spanText(time.Duration(minutes*float64(time.Minute))), spanText(time.Duration(rule.Threshold*float64(time.Minute)))),
					Context: AlertContext{AgentID: agent.ID, AgentName: agent.Name},
				})
			}
			adoptLegacyAgentSubjects(ctx, db, rule.ID)
			SyncFindings(ctx, db, rule, findings, nil)
		}
	}

	return nil
}

// adoptLegacyAgentSubjects gives offline alerts opened before alerts carried
// a subject the key they would have now, so they resolve when the agent
// returns instead of being closed and reopened.
func adoptLegacyAgentSubjects(ctx context.Context, db *gorm.DB, ruleID uint) {
	db.WithContext(ctx).Exec(
		`UPDATE alerts SET subject_key = 'agent:' || agent_id
		 WHERE alert_rule_id = ? AND status IN ? AND (subject_key = '' OR subject_key IS NULL) AND agent_id IS NOT NULL`,
		ruleID, openStatuses)
}
