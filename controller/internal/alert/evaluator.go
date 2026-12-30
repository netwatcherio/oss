package alert

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// ProbeContext provides contextual information about the probe being evaluated
type ProbeContext struct {
	ProbeID     uint
	ProbeType   string
	ProbeName   string
	ProbeTarget string
	AgentID     uint
	AgentName   string
	WorkspaceID uint
	// ReporterAgentID is the agent that reported this MTR row. For a
	// bidirectional AGENT probe both directions share a probe_id, so the
	// row's reporter distinguishes the forward path (reporter == AgentID,
	// the probe owner) from the reverse path (reporter == target agent).
	// Zero means "unknown" — callers that don't track the reporter fall back
	// to the old probe-only behaviour.
	ReporterAgentID uint
}

// EvaluationResult holds the result of rule evaluation
type EvaluationResult struct {
	Triggered     bool
	Value         float64
	Metric        string
	Message       string
	IsRouteChange bool
	// Threshold is the limit that was applied when it is not the rule's
	// stored one (a baseline-derived limit).
	Threshold *float64
}

// EvaluateProbeData checks probe data against alert rules and creates alerts if thresholds are exceeded
func EvaluateProbeData(ctx context.Context, db *gorm.DB, ch *sql.DB, pctx ProbeContext, payloadJSON []byte) error {
	// Get relevant alert rules for this probe
	var rules []AlertRule
	err := db.WithContext(ctx).
		Where("enabled = true AND workspace_id = ? AND (probe_id = ? OR probe_id IS NULL)", pctx.WorkspaceID, pctx.ProbeID).
		Find(&rules).Error
	if err != nil {
		return fmt.Errorf("failed to fetch alert rules: %w", err)
	}

	if len(rules) == 0 {
		return nil // No rules to evaluate
	}

	// Parse payload based on probe type
	var result *EvaluationResult
	for _, rule := range rules {
		// A rule scoped to an agent covers that agent's own probes and the
		// return paths other agents report toward it, and nothing else.
		if rule.AgentID != nil && *rule.AgentID != pctx.AgentID && *rule.AgentID != pctx.ReporterAgentID {
			continue
		}
		switch pctx.ProbeType {
		case "MTR":
			result = evaluateMtrRule(ctx, db, &rule, pctx, payloadJSON)
		case "SYSINFO":
			result = evaluateSysInfoRule(&rule, pctx, payloadJSON)
		case "DNS":
			result = evaluateDnsRule(&rule, pctx, payloadJSON)
		case "HTTP":
			result = evaluateHttpRule(ctx, db, ch, &rule, pctx, payloadJSON)
		case "TLS":
			result = evaluateTlsRule(&rule, pctx, payloadJSON)
		case "SNMP":
			result = evaluateSnmpRule(&rule, pctx, payloadJSON)
		default:
			result = evaluateStandardRule(ctx, db, ch, &rule, pctx, payloadJSON)
		}

		if result == nil {
			continue // Rule not applicable
		}

		// Check if rule is in maintenance window
		if isInMaintenanceWindow(ctx, db, &rule) {
			log.Debugf("Alert rule %d is in maintenance window, skipping", rule.ID)
			continue
		}

		// One bad sample is noise: require a run of them before firing, and
		// a run of clean ones before resolving. Each direction of a two-way
		// probe keeps its own run.
		if needed := streakNeeded(pctx.ProbeType, rule.Metric == MetricRouteChange); needed > 1 {
			ready := noteSample(streakKey{rule.ID, pctx.ProbeID, pctx.ReporterAgentID}, result.Triggered, needed)
			if !ready {
				continue
			}
			if !result.Triggered && otherReporterBreaching(rule.ID, pctx.ProbeID, pctx.ReporterAgentID) {
				continue // the other direction of this probe is still over the limit
			}
		}

		if result.Triggered {
			// Check cooldown - skip if we're in the quiet period after last alert
			if isInCooldown(ctx, db, &rule, pctx.ProbeID) {
				log.Debugf("Alert rule %d is in cooldown period, skipping", rule.ID)
				continue
			}

			// One open alert per rule and probe. A workspace-wide rule covers
			// many probes, and an open alert on one must not silence the rest.
			var existing Alert
			err := db.WithContext(ctx).
				Where("alert_rule_id = ? AND probe_id = ? AND status IN ?", rule.ID, pctx.ProbeID, openStatuses).
				First(&existing).Error

			if err == nil {
				// An open alert (active or acknowledged) already covers this
				continue
			}

			// Create new alert with context
			actx := &AlertContext{
				ProbeID:     pctx.ProbeID,
				ProbeType:   pctx.ProbeType,
				ProbeName:   pctx.ProbeName,
				ProbeTarget: pctx.ProbeTarget,
				AgentID:     pctx.AgentID,
				AgentName:   pctx.AgentName,
				Threshold:   result.Threshold,
			}

			alertInstance, err := CreateAlert(ctx, db, &rule, result.Value, result.Message, actx)
			if err != nil {
				log.Errorf("alert.EvaluateProbeData: failed to create alert: %v", err)
				continue
			}

			// Dispatch notifications
			go DispatchNotifications(context.WithoutCancel(ctx), db, &rule, alertInstance)

			log.Infof("Alert triggered: rule=%d, probe=%d (%s), metric=%s, value=%.2f",
				rule.ID, pctx.ProbeID, pctx.ProbeType, result.Metric, result.Value)
		} else {
			// Check if we should auto-resolve an active alert
			var activeAlert Alert
			err := db.WithContext(ctx).
				Where("alert_rule_id = ? AND probe_id = ? AND status IN ?", rule.ID, pctx.ProbeID, openStatuses).
				First(&activeAlert).Error

			if err == nil {
				// Has active alert but condition is no longer met - resolve it
				if err := ResolveAlert(ctx, db, activeAlert.ID); err != nil {
					log.Warnf("alert.EvaluateProbeData: failed to auto-resolve alert %d: %v", activeAlert.ID, err)
				} else {
					log.Infof("Alert auto-resolved: id=%d, rule=%d, probe=%d", activeAlert.ID, rule.ID, pctx.ProbeID)
				}
			}
		}
	}

	return nil
}

// evaluateStandardRule evaluates PING/TRAFFICSIM rules with optional compound conditions
func evaluateStandardRule(ctx context.Context, db *gorm.DB, ch *sql.DB, rule *AlertRule, pctx ProbeContext, payloadJSON []byte) *EvaluationResult {
	var payload map[string]any
	if err := json.Unmarshal(payloadJSON, &payload); err != nil {
		log.Warnf("alert.evaluateStandardRule: failed to parse payload: %v", err)
		return nil
	}

	value1 := standardMetricValue(payload, rule.Metric, pctx.ProbeType)
	if value1 == nil {
		return nil
	}

	threshold, applied := effectiveThreshold(ctx, ch, rule, pctx)

	direction := ""
	if pctx.ReporterAgentID != 0 && pctx.ReporterAgentID != pctx.AgentID {
		direction = " on the return path"
	}
	describe := func(m Metric, v, limit float64) string {
		return fmt.Sprintf("%s%s: %s (limit %s)", metricLabel(m), direction, formatMetric(m, v), formatMetric(m, limit))
	}

	cond1 := ShouldTrigger(rule.Operator, *value1, threshold)

	// A missing secondary condition, or one this result type cannot
	// supply, leaves the primary condition to decide.
	var value2 *float64
	if rule.Metric2 != nil && rule.Operator2 != nil && rule.Threshold2 != nil {
		value2 = standardMetricValue(payload, *rule.Metric2, pctx.ProbeType)
	}
	if value2 == nil {
		if cond1 {
			return &EvaluationResult{Triggered: true, Value: *value1, Metric: string(rule.Metric), Message: describe(rule.Metric, *value1, threshold), Threshold: applied}
		}
		return &EvaluationResult{Triggered: false}
	}
	cond2 := ShouldTrigger(*rule.Operator2, *value2, *rule.Threshold2)

	if rule.LogicalOp == LogicalOr {
		switch {
		case cond1:
			return &EvaluationResult{Triggered: true, Value: *value1, Metric: string(rule.Metric), Message: describe(rule.Metric, *value1, threshold), Threshold: applied}
		case cond2:
			return &EvaluationResult{Triggered: true, Value: *value2, Metric: string(*rule.Metric2), Message: describe(*rule.Metric2, *value2, *rule.Threshold2)}
		}
		return &EvaluationResult{Triggered: false}
	}
	if cond1 && cond2 {
		return &EvaluationResult{
			Triggered: true,
			Value:     *value1,
			Metric:    string(rule.Metric),
			Message:   describe(rule.Metric, *value1, threshold) + "; " + describe(*rule.Metric2, *value2, *rule.Threshold2),
		}
	}
	return &EvaluationResult{Triggered: false}
}

// evaluateMtrRule evaluates MTR-specific alert rules
func evaluateMtrRule(ctx context.Context, db *gorm.DB, rule *AlertRule, pctx ProbeContext, payloadJSON []byte) *EvaluationResult {
	// Check if this rule uses MTR metrics
	if !isMtrMetric(rule.Metric) {
		// Standard metrics on MTR data - not supported yet
		return nil
	}

	mtr, err := ParseMtrPayload(payloadJSON)
	if err != nil {
		log.Warnf("alert.evaluateMtrRule: failed to parse MTR payload: %v", err)
		return nil
	}

	metrics := ExtractMtrMetrics(mtr)

	// Handle route_change metric specially
	if rule.Metric == MetricRouteChange {
		return evaluateRouteChange(ctx, db, pctx, mtr)
	}

	// Get metric value
	value := GetMtrMetricValue(metrics, rule.Metric)
	if value == nil {
		return nil
	}

	triggered := ShouldTrigger(rule.Operator, *value, rule.Threshold)

	if triggered {
		return &EvaluationResult{
			Triggered: true,
			Value:     *value,
			Metric:    string(rule.Metric),
			Message:   MtrAlertMessage(metrics, rule.Metric, *value, rule.Threshold),
		}
	}

	return &EvaluationResult{Triggered: false}
}

// evaluateRouteChange checks if the route has changed from baseline.
// Only the FORWARD direction of a probe is checked — for bidirectional
// AGENT probes both directions share a probe_id, so a reverse row would
// otherwise be compared against (and overwrite) the forward baseline.
func evaluateRouteChange(ctx context.Context, db *gorm.DB, pctx ProbeContext, mtr *MtrPayload) *EvaluationResult {
	// Skip reverse-direction rows. ReporterAgentID == 0 means the caller
	// didn't tell us who reported the row, in which case we fall back to
	// the old probe-only behaviour for compatibility.
	if pctx.ReporterAgentID != 0 && pctx.ReporterAgentID != pctx.AgentID {
		// Not applicable, rather than "unchanged": a clean verdict here
		// would resolve the alert the forward direction raised.
		return nil
	}

	currentFP := GetRouteFingerprint(mtr)
	currentPath := GetRoutePathString(mtr)

	// Get baseline
	baseline, err := GetRouteBaseline(ctx, db, pctx.ProbeID)
	if err != nil {
		// No baseline exists - create one from current route
		hopCount := len(mtr.Report.Hops)
		if setErr := SetRouteBaseline(ctx, db, pctx.ProbeID, currentFP, currentPath, hopCount); setErr != nil {
			log.Warnf("alert.evaluateRouteChange: failed to set initial baseline: %v", setErr)
		} else {
			log.Infof("Route baseline created for probe %d: %s", pctx.ProbeID, currentPath)
		}
		return &EvaluationResult{Triggered: false}
	}

	// Compare routes
	if CompareRoutes(baseline.Fingerprint, currentFP) {
		// A route that changed and then stayed changed is the route now.
		// Adopt it, so the alert resolves and the next change is caught.
		if routeSettled(pctx.ProbeID, currentFP, time.Now()) {
			if err := SetRouteBaseline(ctx, db, pctx.ProbeID, currentFP, currentPath, len(mtr.Report.Hops)); err == nil {
				log.Infof("Route baseline for probe %d moved to the route held for %s: %s", pctx.ProbeID, routeSettleAfter, currentPath)
				return &EvaluationResult{Triggered: false}
			}
		}
		return &EvaluationResult{
			Triggered:     true,
			Value:         1, // Binary: 1 = changed
			Metric:        string(MetricRouteChange),
			Message:       fmt.Sprintf("Route changed from baseline. New path: %s", currentPath),
			IsRouteChange: true,
		}
	}

	forgetRouteCandidate(pctx.ProbeID)
	return &EvaluationResult{Triggered: false}
}

// routeSettleAfter is how long a changed route must hold, unbroken, before
// it replaces the baseline.
const routeSettleAfter = 6 * time.Hour

type routeCandidate struct {
	fingerprint string
	since       time.Time
}

var (
	routeCandidatesMu sync.Mutex
	routeCandidates   = map[uint]routeCandidate{}
)

// routeSettled records the non-baseline route a probe is on and reports
// whether it has been on that same route for routeSettleAfter.
func routeSettled(probeID uint, fingerprint string, now time.Time) bool {
	routeCandidatesMu.Lock()
	defer routeCandidatesMu.Unlock()
	c, ok := routeCandidates[probeID]
	if !ok || c.fingerprint != fingerprint {
		routeCandidates[probeID] = routeCandidate{fingerprint, now}
		return false
	}
	if now.Sub(c.since) >= routeSettleAfter {
		delete(routeCandidates, probeID)
		return true
	}
	return false
}

func forgetRouteCandidate(probeID uint) {
	routeCandidatesMu.Lock()
	delete(routeCandidates, probeID)
	routeCandidatesMu.Unlock()
}

// isMtrMetric checks if a metric is MTR-specific
func isMtrMetric(m Metric) bool {
	switch m {
	case MetricEndHopLoss, MetricEndHopLatency, MetricRouteChange, MetricWorstHopLoss:
		return true
	default:
		return false
	}
}

// standardMetricValue reads a rule metric out of a PING or TRAFFICSIM
// result, in the units the rule threshold uses (percent, milliseconds,
// MOS points). Returns nil when the result type does not carry the metric.
//
// The keys are the ones agents actually send: PING reports snake_case
// fields with round-trip times in nanoseconds, simulated traffic reports
// camelCase fields in milliseconds. The older camelCase names are still
// accepted.
func standardMetricValue(payload map[string]any, metric Metric, probeType string) *float64 {
	num := func(keys ...string) (float64, bool) {
		for _, k := range keys {
			if v, ok := payload[k].(float64); ok {
				return v, true
			}
		}
		return 0, false
	}
	ptr := func(v float64, ok bool) *float64 {
		if !ok {
			return nil
		}
		return &v
	}
	nsToMs := func(v float64, ok bool) (float64, bool) { return v / 1e6, ok }

	switch probeType {
	case "PING":
		switch metric {
		case MetricPacketLoss:
			return ptr(num("packet_loss", "packetLoss"))
		case MetricLatency:
			if v, ok := num("avg_rtt"); ok {
				return ptr(nsToMs(v, ok))
			}
			return ptr(num("latency", "avgLatency"))
		case MetricJitter:
			if v, ok := num("std_dev_rtt"); ok {
				return ptr(nsToMs(v, ok))
			}
			return ptr(num("jitter"))
		}
	case "TRAFFICSIM":
		switch metric {
		case MetricPacketLoss:
			return ptr(num("lossPercentage", "packetLoss"))
		case MetricLatency:
			return ptr(num("averageRTT"))
		case MetricJitter:
			return ptr(num("jitterAvg", "jitter"))
		case MetricMOS:
			// Only voice-mode cycles carry a score; 0 means "not measured".
			if v, ok := num("mos", "MOS"); ok && v > 0 {
				return &v
			}
		}
	}
	return nil
}

// metricLabel and formatMetric make alert messages readable.
func metricLabel(m Metric) string {
	switch m {
	case MetricPacketLoss:
		return "Packet loss"
	case MetricLatency:
		return "Round-trip time"
	case MetricJitter:
		return "Jitter"
	case MetricMOS:
		return "Call quality (MOS)"
	}
	return string(m)
}

func formatMetric(m Metric, v float64) string {
	switch m {
	case MetricPacketLoss:
		return fmt.Sprintf("%.1f%%", v)
	case MetricLatency, MetricJitter:
		return fmt.Sprintf("%.1f ms", v)
	case MetricMOS:
		return fmt.Sprintf("%.2f", v)
	}
	return fmt.Sprintf("%.2f", v)
}

// isInCooldown checks if the rule is in its quiet period after firing
// Returns true if the last alert for this rule was within the cooldown window
func isInCooldown(ctx context.Context, db *gorm.DB, rule *AlertRule, probeID uint) bool {
	if rule.CooldownMinutes <= 0 {
		return false // No cooldown configured
	}

	cooldownCutoff := time.Now().Add(-time.Duration(rule.CooldownMinutes) * time.Minute)

	var recentAlert Alert
	err := db.WithContext(ctx).
		Where("alert_rule_id = ? AND probe_id = ? AND triggered_at > ?", rule.ID, probeID, cooldownCutoff).
		Order("triggered_at DESC").
		First(&recentAlert).Error

	return err == nil // If we found an alert within the cooldown window, we're in cooldown
}

// isInMaintenanceWindow checks if the rule's maintenance window is currently active
func isInMaintenanceWindow(ctx context.Context, db *gorm.DB, rule *AlertRule) bool {
	if rule.MaintenanceWindowID == nil {
		return false // No maintenance window configured
	}

	var mw MaintenanceWindow
	err := db.WithContext(ctx).First(&mw, *rule.MaintenanceWindowID).Error
	if err != nil {
		return false // Window not found, proceed with evaluation
	}

	return mw.IsCurrentlyActive()
}

// ShouldTrigger checks if the value meets the threshold condition
func ShouldTrigger(op Operator, value, threshold float64) bool {
	switch op {
	case OperatorGT:
		return value > threshold
	case OperatorGTE:
		return value >= threshold
	case OperatorLT:
		return value < threshold
	case OperatorLTE:
		return value <= threshold
	case OperatorEQ:
		return value == threshold
	default:
		return false
	}
}
