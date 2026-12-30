package alert

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// A "path stopped reporting" rule cannot be checked when a result arrives,
// because the problem is that none does. It runs on the alert timer instead:
// for every direction of every probe that has reported recently, how long ago
// was its last result?
//
// Two things keep it from being noise:
//   - a direction counts only once it has reported, so a new probe or a
//     one-way probe's missing return path never fires;
//   - when the reporting agent is offline, or every one of its paths went
//     quiet together, that is one alert about the agent and not one per path.

// pathSilenceLookback is how far back the last result is looked for. A
// direction silent for longer than this drops out of the lookup; its open
// alert is then kept rather than resolved (see keep in EvaluatePathSilence).
const pathSilenceLookback = 24 * time.Hour

// pathSilenceIntervalFactor: a direction is not silent until it has missed
// this many of its own intervals, whatever the rule's threshold says. A
// traceroute that runs every five minutes is not late after ten.
const pathSilenceIntervalFactor = 3

// pathSilenceTypes are the probe types whose results arrive on a schedule and
// come from a path worth naming.
var pathSilenceTypes = []string{"PING", "TRAFFICSIM", "AGENT", "MTR", "DNS", "HTTP", "TLS"}

// silentPath is one direction of one probe and when it last reported.
type silentPath struct {
	ProbeID     uint
	ProbeType   string
	IntervalSec int
	OwnerID     uint   // agent the probe belongs to
	ReporterID  uint   // agent that sends this direction's results
	Target      string // what the owner probes: a host, or the target agent's name
	LastResult  time.Time
}

type silenceAgent struct {
	ID         uint
	Name       string
	LastSeenAt time.Time
}

// subject is the alert key for one direction.
func (p silentPath) subject() string {
	return fmt.Sprintf("path:%d:%d", p.ProbeID, p.ReporterID)
}

// label names the direction the way the rest of the product does.
func (p silentPath) label(agents map[uint]silenceAgent) string {
	owner := agentLabel(agents, p.OwnerID)
	if p.ReporterID == p.OwnerID {
		return owner + " → " + p.Target
	}
	return agentLabel(agents, p.ReporterID) + " → " + owner + " (return path)"
}

func agentLabel(agents map[uint]silenceAgent, id uint) string {
	if a, ok := agents[id]; ok && a.Name != "" {
		return a.Name
	}
	return fmt.Sprintf("Agent %d", id)
}

// silenceLimit is how long this direction may be quiet under the rule.
func silenceLimit(rule *AlertRule, p silentPath) time.Duration {
	limit := time.Duration(rule.Threshold * float64(time.Minute))
	if floor := time.Duration(p.IntervalSec*pathSilenceIntervalFactor) * time.Second; floor > limit {
		limit = floor
	}
	if limit < 2*time.Minute {
		limit = 2 * time.Minute
	}
	return limit
}

// ruleCoversPath applies the rule's optional probe and agent scope. An agent
// scope matches either end, so a rule on an agent also watches the return
// paths other agents report toward it.
func ruleCoversPath(rule *AlertRule, p silentPath) bool {
	if rule.ProbeID != nil && *rule.ProbeID != p.ProbeID {
		return false
	}
	if rule.AgentID != nil && *rule.AgentID != p.OwnerID && *rule.AgentID != p.ReporterID {
		return false
	}
	return true
}

// planPathSilence turns the last-result times into findings for one rule.
// It returns the findings and the subjects of every direction it looked at
// that is still reporting, which the caller uses to decide what may resolve.
func planPathSilence(rule *AlertRule, paths []silentPath, agents map[uint]silenceAgent, now time.Time) (findings []Finding, reporting map[string]bool) {
	reporting = map[string]bool{}
	silentBy := map[uint][]silentPath{}
	totalBy := map[uint]int{}

	for _, p := range paths {
		if !ruleCoversPath(rule, p) {
			continue
		}
		if _, ok := agents[p.ReporterID]; !ok {
			continue // reporter was deleted; nothing left to report
		}
		totalBy[p.ReporterID]++
		if now.Sub(p.LastResult) > silenceLimit(rule, p) {
			silentBy[p.ReporterID] = append(silentBy[p.ReporterID], p)
		} else {
			reporting[p.subject()] = true
			reporting[fmt.Sprintf("agent:%d", p.ReporterID)] = true
		}
	}

	reporters := make([]uint, 0, len(silentBy))
	for id := range silentBy {
		reporters = append(reporters, id)
	}
	sort.Slice(reporters, func(i, j int) bool { return reporters[i] < reporters[j] })

	for _, id := range reporters {
		silent := silentBy[id]
		sort.Slice(silent, func(i, j int) bool { return silent[i].LastResult.Before(silent[j].LastResult) })
		agent := agents[id]
		latest := silent[len(silent)-1].LastResult
		quiet := now.Sub(latest)

		// One alert about the agent when it is the agent that went away:
		// it has stopped checking in, or all of several paths went quiet.
		agentGone := !agent.LastSeenAt.IsZero() && now.Sub(agent.LastSeenAt) > time.Duration(rule.Threshold*float64(time.Minute))
		allQuiet := len(silent) == totalBy[id] && len(silent) > 1
		if agentGone || allQuiet {
			var msg string
			switch {
			case len(silent) == 1:
				msg = fmt.Sprintf("%s has not reported for %s.", silent[0].label(agents), spanText(quiet))
			case len(silent) == totalBy[id]:
				msg = fmt.Sprintf("%s has stopped reporting on all %d of its paths. Last result %s ago.", agent.Name, len(silent), spanText(quiet))
			default:
				msg = fmt.Sprintf("%s has stopped reporting on %d of its %d paths. Last result %s ago.", agent.Name, len(silent), totalBy[id], spanText(quiet))
			}
			if agentGone {
				msg += fmt.Sprintf(" The agent last checked in %s ago, so it is offline or cut off from the controller.", spanText(now.Sub(agent.LastSeenAt)))
			} else {
				msg += " The agent is still checking in, so its probes are failing to run or to send results."
			}
			findings = append(findings, Finding{
				Subject: fmt.Sprintf("agent:%d", id),
				Value:   quiet.Minutes(),
				Message: msg,
				Context: AlertContext{AgentID: id, AgentName: agent.Name, ProbeTarget: pathTargets(silent, agents)},
			})
			continue
		}

		for _, p := range silent {
			limit := silenceLimit(rule, p)
			limitMin := limit.Minutes()
			q := now.Sub(p.LastResult)
			msg := fmt.Sprintf("%s has not reported for %s (limit %s).", p.label(agents), spanText(q), spanText(limit))
			if p.ReporterID != p.OwnerID {
				msg += " The far end is still checking in, so the return stream is not arriving or not being sent."
			} else {
				msg += " The agent's other paths are still reporting."
			}
			findings = append(findings, Finding{
				Subject: p.subject(),
				Value:   q.Minutes(),
				Message: msg,
				Context: AlertContext{
					ProbeID:     p.ProbeID,
					ProbeType:   p.ProbeType,
					ProbeName:   p.ProbeType,
					ProbeTarget: p.Target,
					AgentID:     p.OwnerID,
					AgentName:   agentLabel(agents, p.OwnerID),
					Threshold:   &limitMin,
				},
			})
		}
	}
	return findings, reporting
}

// pathTargets lists what a silent agent was probing, shortened for the alert row.
func pathTargets(paths []silentPath, agents map[uint]silenceAgent) string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		t := p.Target
		if p.ReporterID != p.OwnerID {
			t = agentLabel(agents, p.OwnerID)
		}
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > 6 {
		out = append(out[:6], fmt.Sprintf("and %d more", len(out)-6))
	}
	return strings.Join(out, ", ")
}

// spanText words a duration for a message: "12 min", "3h 5m", "2d 4h".
func spanText(d time.Duration) string {
	m := int(d.Round(time.Minute).Minutes())
	switch {
	case m < 1:
		return "under a minute"
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m < 24*60:
		if m%60 == 0 {
			return fmt.Sprintf("%dh", m/60)
		}
		return fmt.Sprintf("%dh %dm", m/60, m%60)
	}
	h := m / 60
	if h%24 == 0 {
		return fmt.Sprintf("%dd", h/24)
	}
	return fmt.Sprintf("%dd %dh", h/24, h%24)
}

// EvaluatePathSilence checks every enabled "path stopped reporting" rule.
// Call it on a timer, about once a minute.
func EvaluatePathSilence(ctx context.Context, db *gorm.DB, ch *sql.DB) error {
	if ch == nil {
		return nil
	}
	var rules []AlertRule
	if err := db.WithContext(ctx).
		Where("enabled = true AND metric = ?", MetricPathSilent).
		Find(&rules).Error; err != nil {
		return fmt.Errorf("failed to fetch path-silence rules: %w", err)
	}
	if len(rules) == 0 {
		return nil
	}
	byWorkspace := map[uint][]AlertRule{}
	for _, r := range rules {
		byWorkspace[r.WorkspaceID] = append(byWorkspace[r.WorkspaceID], r)
	}

	now := time.Now()
	for wsID, wsRules := range byWorkspace {
		paths, agents, watched, err := loadSilentPaths(ctx, db, ch, wsID, now)
		if err != nil {
			log.Warnf("alert.EvaluatePathSilence: workspace %d: %v", wsID, err)
			continue
		}
		// Directions with a result inside the lookup are decided by the plan.
		seen := map[string]bool{}
		for _, p := range paths {
			seen[p.subject()] = true
			seen[fmt.Sprintf("agent:%d", p.ReporterID)] = true
		}
		for i := range wsRules {
			rule := &wsRules[i]
			findings, _ := planPathSilence(rule, paths, agents, now)

			// An open alert resolves only on evidence: the direction is
			// reporting again, or its probe or agent is gone. One that has
			// simply aged out of the lookup stays open.
			keep := map[string]bool{}
			var open []Alert
			db.WithContext(ctx).Where("alert_rule_id = ? AND status IN ?", rule.ID, openStatuses).Find(&open)
			for _, a := range open {
				if watched[a.SubjectKey] && !seen[a.SubjectKey] {
					keep[a.SubjectKey] = true
				}
			}
			SyncFindings(ctx, db, rule, findings, keep)
		}
	}
	return nil
}

// loadSilentPaths reads the workspace's scheduled probes and the last result
// each direction sent. watched holds the subject of every direction and agent
// that still exists and is still meant to report.
func loadSilentPaths(ctx context.Context, db *gorm.DB, ch *sql.DB, workspaceID uint, now time.Time) ([]silentPath, map[uint]silenceAgent, map[string]bool, error) {
	var agentRows []silenceAgent
	if err := db.WithContext(ctx).Table("agents").
		Select("id, name, last_seen_at").
		Where("workspace_id = ? AND deleted_at IS NULL", workspaceID).
		Find(&agentRows).Error; err != nil {
		return nil, nil, nil, err
	}
	agents := make(map[uint]silenceAgent, len(agentRows))
	for _, a := range agentRows {
		agents[a.ID] = a
	}

	type probeRow struct {
		ID          uint
		AgentID     uint
		Type        string
		IntervalSec int
	}
	var probes []probeRow
	if err := db.WithContext(ctx).Table("probes").
		Select("id, agent_id, type, interval_sec").
		Where("workspace_id = ? AND enabled = true AND deleted_at IS NULL AND type IN ?", workspaceID, pathSilenceTypes).
		Find(&probes).Error; err != nil {
		return nil, nil, nil, err
	}
	if len(probes) == 0 {
		return nil, agents, map[string]bool{}, nil
	}
	probeByID := make(map[uint]probeRow, len(probes))
	ids := make([]string, 0, len(probes))
	idList := make([]uint, 0, len(probes))
	for _, p := range probes {
		if _, ok := agents[p.AgentID]; !ok {
			continue
		}
		probeByID[p.ID] = p
		ids = append(ids, fmt.Sprintf("%d", p.ID))
		idList = append(idList, p.ID)
	}
	if len(ids) == 0 {
		return nil, agents, map[string]bool{}, nil
	}

	type targetRow struct {
		ProbeID uint
		Target  string
		AgentID *uint
	}
	var targets []targetRow
	if err := db.WithContext(ctx).Table("probe_targets").
		Select("probe_id, target, agent_id").
		Where("probe_id IN ? AND deleted_at IS NULL", idList).
		Find(&targets).Error; err != nil {
		return nil, nil, nil, err
	}
	targetOf := map[uint][]string{}
	for _, t := range targets {
		name := t.Target
		if t.AgentID != nil && *t.AgentID != 0 {
			name = agentLabel(agents, *t.AgentID)
		}
		if name != "" {
			targetOf[t.ProbeID] = append(targetOf[t.ProbeID], name)
		}
	}

	q := fmt.Sprintf(`
		SELECT probe_id, agent_id, max(created_at)
		FROM probe_data
		WHERE probe_id IN (%s)
		  AND type IN ('PING','TRAFFICSIM','MTR','DNS','HTTP','TLS')
		  AND created_at >= %s
		GROUP BY probe_id, agent_id`,
		strings.Join(ids, ","), chQuoteTime(now.Add(-pathSilenceLookback)))
	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()

	watched := map[string]bool{}
	for _, p := range probeByID {
		watched[fmt.Sprintf("agent:%d", p.AgentID)] = true
	}
	var paths []silentPath
	for rows.Next() {
		var probeID, reporter uint64
		var last time.Time
		if err := rows.Scan(&probeID, &reporter, &last); err != nil {
			continue
		}
		p, ok := probeByID[uint(probeID)]
		if !ok {
			continue
		}
		sp := silentPath{
			ProbeID:     p.ID,
			ProbeType:   p.Type,
			IntervalSec: p.IntervalSec,
			OwnerID:     p.AgentID,
			ReporterID:  uint(reporter),
			Target:      strings.Join(targetOf[p.ID], ", "),
			LastResult:  last,
		}
		paths = append(paths, sp)
		watched[sp.subject()] = true
		watched[fmt.Sprintf("agent:%d", sp.ReporterID)] = true
	}
	// A direction silent for longer than the lookback has no row above. Its
	// probe still exists, so any open alert for it is still watched.
	for _, p := range probeByID {
		watched[fmt.Sprintf("path:%d:%d", p.ID, p.AgentID)] = true
		for _, t := range targets {
			if t.ProbeID == p.ID && t.AgentID != nil && *t.AgentID != 0 {
				watched[fmt.Sprintf("path:%d:%d", p.ID, *t.AgentID)] = true
			}
		}
	}
	return paths, agents, watched, rows.Err()
}
