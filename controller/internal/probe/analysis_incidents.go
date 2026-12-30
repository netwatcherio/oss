package probe

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// ── Cross-Agent Correlation & Incident Detection ──

// detectIncidents correlates path scores across agents to tell a far end that
// several agents have trouble reaching from trouble only one agent sees.
//
// It reads the same scored paths as the health summary, the mesh and the
// matrix, so an incident is never raised for a path those views call healthy:
// loss reported only by a traceroute's last hop, while ping or simulated
// traffic get through, is not an incident.
func detectIncidents(
	agents []AgentHealthSummary,
	paths []*pathRollup,
	agentByID map[uint]agentInfo,
	lookbackMinutes int,
) []DetectedIncident {
	var incidents []DetectedIncident

	// Confidence scaling: number of affected agents / total agents in workspace
	totalAgents := len(agents)
	confScale := func(affected int) float64 {
		if totalAgents == 0 {
			return 0.3
		}
		return math.Min(1.0, float64(affected)/float64(totalAgents)*1.5+0.2)
	}

	// 1. Group the troubled paths by far end.
	type farEnd struct {
		id, name      string
		testers       map[uint]bool
		agentNames    []string
		probeTypes    map[string]bool
		latencyValues []float64
		lossValues    []float64
		failing       bool
	}
	ends := make(map[string]*farEnd)
	var order []string
	for _, p := range paths {
		h := p.settledHealth()
		status := statusFromHealth(h)
		if status == "unknown" {
			continue
		}
		id := p.Key.dest
		if p.Key.agent > 0 {
			id = fmt.Sprintf("agent_%d", p.Key.agent)
		}
		fe := ends[id]
		if fe == nil {
			fe = &farEnd{id: id, name: p.Key.destName(agentByID), testers: map[uint]bool{}, probeTypes: map[string]bool{}}
			ends[id] = fe
			order = append(order, id)
		}
		fe.testers[p.Key.src] = true
		if status == "healthy" {
			continue
		}
		fe.agentNames = append(fe.agentNames, agentByID[p.Key.src].Name)
		fe.probeTypes[p.Base] = true
		fe.latencyValues = append(fe.latencyValues, p.Metrics.AvgLatency)
		fe.lossValues = append(fe.lossValues, p.Metrics.PacketLoss)
		if status == "critical" {
			fe.failing = true
		}
	}
	sort.Strings(order)

	solo := make(map[string][]*farEnd)
	var soloOrder []string
	for _, id := range order {
		fe := ends[id]
		uniqueAgents := uniqueStrings(fe.agentNames)
		if len(uniqueAgents) == 0 {
			continue
		}
		avgLat := avg(fe.latencyValues)
		avgLoss := avg(fe.lossValues)
		severity := "warning"
		if fe.failing {
			severity = "critical"
		}
		var probeTypeList []string
		for pt := range fe.probeTypes {
			probeTypeList = append(probeTypeList, testWord(pt))
		}
		sort.Strings(probeTypeList)
		matchedCriteria := fmt.Sprintf("path score under %.0f (avg_loss: %.1f%%, avg_lat: %.1fms)", troubledPathScore, avgLoss, avgLat)

		if len(uniqueAgents) >= 2 {
			// Several agents have trouble reaching the same far end.
			cause := suggestCause(avgLat, avgLoss, len(uniqueAgents), len(agents), fe.probeTypes)
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("shared_target_%s", sanitizeKey(fe.id)),
				Title:           fmt.Sprintf("Shared degradation to %s", fe.name),
				Severity:        severity,
				Scope:           "infrastructure",
				SuggestedCause:  cause,
				AffectedAgents:  uniqueAgents,
				AffectedTargets: []string{fe.name},
				Evidence: []string{
					fmt.Sprintf("%d of the %d agents testing it are affected: %s", len(uniqueAgents), len(fe.testers), strings.Join(uniqueAgents, ", ")),
					fmt.Sprintf("Average latency %.1f ms, average loss %.1f%%", avgLat, avgLoss),
					fmt.Sprintf("Measured with %s", strings.Join(probeTypeList, ", ")),
				},
				Recommendations: suggestRemediation(cause, severity),
				Confidence:      confScale(len(uniqueAgents)),
				LookbackMinutes: lookbackMinutes,
				MatchedCriteria: matchedCriteria,
			})
			continue
		}

		// Only one agent has trouble on this path. Held back until every far
		// end is read: an agent with trouble on several paths is one incident.
		solo[uniqueAgents[0]] = append(solo[uniqueAgents[0]], fe)
		if len(solo[uniqueAgents[0]]) == 1 {
			soloOrder = append(soloOrder, uniqueAgents[0])
		}
	}

	for _, agentName := range soloOrder {
		group := solo[agentName]
		var lat, loss []float64
		var targets, types []string
		severity := "warning"
		for _, fe := range group {
			lat = append(lat, fe.latencyValues...)
			loss = append(loss, fe.lossValues...)
			targets = append(targets, fe.name)
			for pt := range fe.probeTypes {
				types = append(types, testWord(pt))
			}
			if fe.failing {
				severity = "critical"
			}
		}
		types = uniqueStrings(types)
		sort.Strings(types)
		avgLat, avgLoss := avg(lat), avg(loss)
		matchedCriteria := fmt.Sprintf("path score under %.0f (avg_loss: %.1f%%, avg_lat: %.1fms)", troubledPathScore, avgLoss, avgLat)
		figures := fmt.Sprintf("Average latency %.1f ms, average loss %.1f%%", avgLat, avgLoss)
		measured := fmt.Sprintf("Measured with %s", strings.Join(types, ", "))

		if len(group) > 1 {
			// Trouble on several of its paths points at the agent's own end.
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("agent_paths_%s", sanitizeKey(agentName)),
				Title:           fmt.Sprintf("Degradation from %s to %d destinations", agentName, len(group)),
				Severity:        severity,
				Scope:           "agent-specific",
				SuggestedCause:  fmt.Sprintf("Likely local to %s: several of its paths are in trouble at once, which points at its own connection", agentName),
				AffectedAgents:  []string{agentName},
				AffectedTargets: targets,
				Evidence: []string{
					fmt.Sprintf("%s has trouble reaching %s", agentName, strings.Join(targets, ", ")),
					figures,
					measured,
				},
				Recommendations: []string{
					fmt.Sprintf("Check the local network at %s for interface errors or congestion", agentName),
					"Check the agent's internet connection and its provider's status",
					"Open one of the paths' traceroutes to see which hop the trouble starts at",
				},
				Confidence:      0.6,
				LookbackMinutes: lookbackMinutes,
				MatchedCriteria: matchedCriteria,
			})
			continue
		}

		fe := group[0]
		only := fmt.Sprintf("%s is the only agent testing %s, so the far end cannot be ruled out", agentName, fe.name)
		cause := fmt.Sprintf("Either end could be at fault: nothing else tests %s to compare with", fe.name)
		if len(fe.testers) > 1 {
			only = fmt.Sprintf("Only %s is affected: the other %d testing %s get through", agentName, len(fe.testers)-1, fe.name)
			cause = fmt.Sprintf("Likely local to %s: its own connection, or the route it takes to %s", agentName, fe.name)
		}
		incidents = append(incidents, DetectedIncident{
			ID:              fmt.Sprintf("agent_target_%s_%s", sanitizeKey(agentName), sanitizeKey(fe.id)),
			Title:           fmt.Sprintf("Degradation from %s to %s", agentName, fe.name),
			Severity:        severity,
			Scope:           "agent-specific",
			SuggestedCause:  cause,
			AffectedAgents:  []string{agentName},
			AffectedTargets: []string{fe.name},
			Evidence:        []string{only, figures, measured},
			Recommendations: []string{
				fmt.Sprintf("Check the local network at %s for interface errors or congestion", agentName),
				"Open the path's traceroute to see which hop the trouble starts at",
				"Compare with the other destinations this agent tests",
			},
			Confidence:      0.4,
			LookbackMinutes: lookbackMinutes,
			MatchedCriteria: matchedCriteria,
		})
	}

	// 2. Agent-level correlation: detect agents offline or fully degraded
	for _, agent := range agents {
		if !agent.IsOnline {
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("agent_offline_%d", agent.AgentID),
				Title:           fmt.Sprintf("%s is offline", agent.AgentName),
				Severity:        "critical",
				Scope:           "agent-specific",
				SuggestedCause:  "Agent has not reported in — possible host outage, network partition, or agent service failure",
				AffectedAgents:  []string{agent.AgentName},
				AffectedTargets: []string{},
				Evidence:        []string{"Agent has not sent a heartbeat within the expected interval"},
				Recommendations: []string{
					fmt.Sprintf("Check if the host running %s is reachable", agent.AgentName),
					"Verify the agent service is running (systemctl status netwatcher-agent)",
					"Check host resources (disk, memory, CPU)",
				},
				Confidence: 0.95,
			})
		} else if agent.Health.Grade == "critical" || agent.Health.Grade == "poor" {
			var worstTargets []string
			for _, p := range agent.WorstProbes {
				worstTargets = append(worstTargets, p.Target)
			}
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("agent_degraded_%d", agent.AgentID),
				Title:           fmt.Sprintf("%s health degraded (grade: %s)", agent.AgentName, agent.Health.Grade),
				Severity:        agent.Health.Grade,
				Scope:           "agent-specific",
				SuggestedCause:  fmt.Sprintf("All %d probes from %s show degradation — likely a local network issue or upstream provider problem at this location", agent.ProbeCount, agent.AgentName),
				AffectedAgents:  []string{agent.AgentName},
				AffectedTargets: worstTargets,
				Evidence: []string{
					fmt.Sprintf("Overall health: %.0f/100 (%s)", agent.Health.OverallHealth, agent.Health.Grade),
					fmt.Sprintf("MOS: %.2f", agent.Health.MosScore),
					fmt.Sprintf("%d probes monitored", agent.ProbeCount),
				},
				Recommendations: []string{
					"Check local network connectivity at this agent's location",
					"Review ISP status/outage pages for the agent's provider",
					"Compare latency trends to identify when degradation started",
				},
				Confidence: 0.75,
			})
		}
	}

	// 3. Infrastructure-wide detection: majority of agents degraded
	degradedCount := 0
	for _, agent := range agents {
		if !agent.IsOnline || agent.Health.Grade == "critical" || agent.Health.Grade == "poor" {
			degradedCount++
		}
	}
	if len(agents) > 1 && degradedCount >= len(agents)/2+1 {
		incidents = append(incidents, DetectedIncident{
			ID:              "infrastructure_wide",
			Title:           "Majority of agents reporting issues",
			Severity:        "critical",
			Scope:           "infrastructure",
			SuggestedCause:  fmt.Sprintf("%d of %d agents showing degradation or offline — possible upstream provider issue, DNS resolution problem, or widespread network event", degradedCount, len(agents)),
			AffectedAgents:  []string{},
			AffectedTargets: []string{},
			Evidence:        []string{fmt.Sprintf("%d/%d agents degraded or offline", degradedCount, len(agents))},
			Recommendations: []string{
				"Check shared infrastructure (DNS, upstream ISP, core routing)",
				"Review if a recent change (firewall rule, route update) could explain this",
				"Check external status pages (cloudflare, aws, etc.) for regional issues",
			},
			Confidence: confScale(degradedCount),
		})
	}

	return incidents
}

// suggestCause generates a human-readable root cause hypothesis
func suggestCause(avgLatency, avgLoss float64, affectedAgents, totalAgents int, probeTypes map[string]bool) string {
	parts := []string{}

	if affectedAgents >= totalAgents && totalAgents > 1 {
		parts = append(parts, "All agents are affected — likely an issue with the target destination or a shared upstream transit provider")
	} else if affectedAgents > 1 {
		parts = append(parts, fmt.Sprintf("%d of %d agents affected — possible shared peering point, transit provider, or regional network issue", affectedAgents, totalAgents))
	}

	// Detect ICMP rate limiting patterns (loss with low latency often indicates ICMP limiting)
	if probeTypes["PING"] || probeTypes["MTR"] {
		if avgLoss > 1 && avgLatency < 50 {
			parts = append(parts, "ICMP rate limiting detected (ping/MTR loss with low latency) — firewall or ISP may be throttling ICMP")
		}
	}

	if avgLoss > 10 {
		parts = append(parts, "High packet loss suggests network congestion, overloaded links, or an active outage along the path")
	} else if avgLoss > 3 {
		parts = append(parts, "Moderate packet loss may indicate congestion during peak hours or a degraded link")
	}

	if avgLatency > 300 {
		parts = append(parts, "Very high latency suggests route changes, satellite links, or severe congestion")
	} else if avgLatency > 150 {
		parts = append(parts, "Elevated latency may indicate suboptimal routing or congestion at peering points")
	}

	if len(parts) == 0 {
		return "Degradation detected — further investigation of MTR traces recommended to identify the specific hop or segment"
	}
	return strings.Join(parts, ". ")
}

// suggestRemediation returns actionable steps based on the cause
func suggestRemediation(cause, severity string) []string {
	steps := []string{
		"Review MTR traceroutes from affected agents to identify the degraded hop",
	}
	if strings.Contains(cause, "transit provider") || strings.Contains(cause, "peering") {
		steps = append(steps, "Contact the upstream provider if the degraded hop is in their network")
		steps = append(steps, "Check looking glass tools (e.g., bgp.tools, stat.ripe.net) for route changes")
	}
	if strings.Contains(cause, "congestion") {
		steps = append(steps, "Check if the issue correlates with time-of-day traffic patterns")
	}
	if severity == "critical" {
		steps = append(steps, "Escalate if the issue persists beyond 15 minutes and impacts production services")
	}
	return steps
}

// buildStatusSummary generates the high-level workspace status
func buildStatusSummary(health HealthVector, agents []AgentHealthSummary, incidents []DetectedIncident) StatusSummary {
	offlineCount := 0
	degradedCount := 0
	for _, a := range agents {
		if !a.IsOnline {
			offlineCount++
		} else if a.Health.Grade == "critical" || a.Health.Grade == "poor" {
			degradedCount++
		}
	}

	criticalIncidents := 0
	for _, inc := range incidents {
		if inc.Severity == "critical" {
			criticalIncidents++
		}
	}

	total := len(agents)
	activeIssues := len(incidents)

	switch {
	case total == 0:
		return StatusSummary{Status: "unknown", Message: "No agents configured", ActiveIssues: 0}
	case offlineCount == total:
		return StatusSummary{Status: "outage", Message: "All agents are offline — no monitoring data available", ActiveIssues: activeIssues}
	case criticalIncidents > 0:
		return StatusSummary{
			Status:       "degraded",
			Message:      fmt.Sprintf("%d critical issue(s) detected across your infrastructure", criticalIncidents),
			ActiveIssues: activeIssues,
		}
	case degradedCount > 0 || offlineCount > 0:
		msg := ""
		if offlineCount > 0 && degradedCount > 0 {
			msg = fmt.Sprintf("%d agent(s) offline, %d showing degraded performance", offlineCount, degradedCount)
		} else if offlineCount > 0 {
			msg = fmt.Sprintf("%d agent(s) offline", offlineCount)
		} else {
			msg = fmt.Sprintf("%d agent(s) showing degraded performance", degradedCount)
		}
		return StatusSummary{Status: "degraded", Message: msg, ActiveIssues: activeIssues}
	case health.Grade == "excellent" || health.Grade == "good":
		return StatusSummary{
			Status:       "healthy",
			Message:      fmt.Sprintf("All %d agents healthy — no issues detected", total),
			ActiveIssues: activeIssues,
		}
	default:
		return StatusSummary{
			Status:       "healthy",
			Message:      fmt.Sprintf("%d agents online, overall health: %s", total-offlineCount, health.Grade),
			ActiveIssues: activeIssues,
		}
	}
}

// ── Incident Detection Helpers ──

func extractTarget(key string) string {
	if idx := strings.Index(key, ":"); idx >= 0 {
		return key[idx+1:]
	}
	return key
}

func resolveAgentName(key string, agentByID map[uint]agentInfo) string {
	if idx := strings.Index(key, ":"); idx >= 0 {
		idStr := key[:idx]
		var id uint
		if _, err := fmt.Sscanf(idStr, "%d", &id); err == nil {
			if a, ok := agentByID[id]; ok {
				return a.Name
			}
		}
		return idStr
	}
	return key
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// metricTargetName names the far end of a metric key ("<srcAgentID>:<target>"):
// the agent's name when it is an agent, else the destination as the probe
// names it.
func metricTargetName(key string, targetAgent uint, agentByID map[uint]agentInfo, addrs map[string]uint) string {
	if pk, ok := resolvePathKey(key, targetAgent, agentByID, addrs); ok {
		return pk.destName(agentByID)
	}
	return stripPort(extractTarget(key))
}

func sanitizeKey(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '_'
	}, s)
}

// sanitizeFloat is defined in network_map.go (same package)

// ── Temporal Change Detection ──

func detectTemporalChanges(
	currentPing map[string]pingStats, baselinePing map[string]pingStats,
	currentTraffic map[string]trafficStats, baselineTraffic map[string]trafficStats,
	netInfoChanges []netInfoChange,
	sysInfoMetrics map[string]sysInfoStats,
	agentByID map[uint]agentInfo,
	addrs map[string]uint,
) []DetectedIncident {
	var incidents []DetectedIncident

	// 1. Latency/loss regression detection (PING)
	for key, current := range currentPing {
		baseline, exists := baselinePing[key]
		if !exists || baseline.Count < 3 {
			continue
		}
		agentName := resolveAgentName(key, agentByID)
		target := metricTargetName(key, current.TargetAgent, agentByID, addrs)

		// Latency increased by >2x baseline
		if baseline.AvgLatency > 5 && current.AvgLatency > baseline.AvgLatency*2 {
			severity := "warning"
			if current.AvgLatency > baseline.AvgLatency*3 {
				severity = "critical"
			}
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("latency_regression_%s", sanitizeKey(key)),
				Title:           fmt.Sprintf("Latency regression to %s from %s", target, agentName),
				Severity:        severity,
				Scope:           "target-specific",
				SuggestedCause:  fmt.Sprintf("Latency increased from %.1fms (baseline) to %.1fms (now) — possible route change or congestion", baseline.AvgLatency, current.AvgLatency),
				AffectedAgents:  []string{agentName},
				AffectedTargets: []string{target},
				Evidence: []string{
					fmt.Sprintf("Baseline (7-day avg): %.1fms", baseline.AvgLatency),
					fmt.Sprintf("Current: %.1fms (%.0f%% increase)", current.AvgLatency, ((current.AvgLatency-baseline.AvgLatency)/baseline.AvgLatency)*100),
				},
				Recommendations: []string{
					"Compare MTR traces to identify if the routing path has changed",
					"Check if the increase correlates with specific times of day",
				},
			})
		}

		// Loss increased significantly from baseline
		if current.PacketLoss > 1 && baseline.PacketLoss < 0.5 {
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("loss_regression_%s", sanitizeKey(key)),
				Title:           fmt.Sprintf("New packet loss to %s from %s", target, agentName),
				Severity:        "warning",
				Scope:           "target-specific",
				SuggestedCause:  fmt.Sprintf("Packet loss appeared: %.1f%% now vs %.1f%% baseline — possible link degradation", current.PacketLoss, baseline.PacketLoss),
				AffectedAgents:  []string{agentName},
				AffectedTargets: []string{target},
				Evidence: []string{
					fmt.Sprintf("Baseline (7-day avg): %.1f%% loss", baseline.PacketLoss),
					fmt.Sprintf("Current: %.1f%% loss", current.PacketLoss),
				},
				Recommendations: []string{
					"Review MTR for the degraded hops",
					"Check if the target or intermediate network is under maintenance",
				},
			})
		}
	}

	// 2. SysInfo capacity warnings
	for agentKey, si := range sysInfoMetrics {
		var id uint
		if _, err := fmt.Sscanf(agentKey, "%d", &id); err != nil {
			continue
		}
		agentName := agentKey
		if a, ok := agentByID[id]; ok {
			agentName = a.Name
		}

		if si.MemUsagePct > 90 {
			severity := "warning"
			if si.MemUsagePct > 95 {
				severity = "critical"
			}
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("memory_high_%s", agentKey),
				Title:           fmt.Sprintf("High memory usage on %s", agentName),
				Severity:        severity,
				Scope:           "agent-specific",
				SuggestedCause:  fmt.Sprintf("Memory at %.1f%% — the host may be running low on resources, which can affect probe accuracy", si.MemUsagePct),
				AffectedAgents:  []string{agentName},
				AffectedTargets: []string{"host-resources"},
				Evidence: []string{
					fmt.Sprintf("Memory: %.1f%% used (%s / %s)",
						si.MemUsagePct,
						formatBytes(si.MemUsedBytes),
						formatBytes(si.MemTotalBytes)),
				},
				Recommendations: []string{
					"Check for runaway processes consuming memory",
					"Consider increasing host memory allocation",
				},
			})
		}

		if si.CPUUsagePct > 85 {
			severity := "warning"
			if si.CPUUsagePct > 95 {
				severity = "critical"
			}
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("cpu_high_%s", agentKey),
				Title:           fmt.Sprintf("High CPU usage on %s", agentName),
				Severity:        severity,
				Scope:           "agent-specific",
				SuggestedCause:  fmt.Sprintf("CPU at %.1f%% — high CPU can cause probe timing inaccuracies", si.CPUUsagePct),
				AffectedAgents:  []string{agentName},
				AffectedTargets: []string{"host-resources"},
				Evidence:        []string{fmt.Sprintf("CPU usage: %.1f%%", si.CPUUsagePct)},
				Recommendations: []string{
					"Check for CPU-intensive processes",
					"Verify probe scheduling isn't overlapping",
				},
			})
		}
	}

	// 4. NetInfo changes (IP/ISP changes)
	for _, change := range netInfoChanges {
		agentName := fmt.Sprintf("Agent %d", change.AgentID)
		if a, ok := agentByID[change.AgentID]; ok {
			agentName = a.Name
		}

		switch change.Field {
		case "public_ip":
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("ip_change_%d", change.AgentID),
				Title:           fmt.Sprintf("Public IP changed on %s", agentName),
				Severity:        "info",
				Scope:           "agent-specific",
				SuggestedCause:  "Public IP address changed — this may indicate a DHCP renewal, failover event, or ISP change",
				AffectedAgents:  []string{agentName},
				AffectedTargets: []string{},
				Evidence: []string{
					fmt.Sprintf("Previous: %s", change.OldValue),
					fmt.Sprintf("Current: %s", change.NewValue),
				},
				Recommendations: []string{
					"Verify if this was an expected change (DHCP, failover)",
					"Check if monitoring targets are still reachable from the new IP",
				},
			})
		case "isp":
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("isp_change_%d", change.AgentID),
				Title:           fmt.Sprintf("ISP changed on %s", agentName),
				Severity:        "warning",
				Scope:           "agent-specific",
				SuggestedCause:  fmt.Sprintf("ISP changed from %s to %s — this may indicate a WAN failover or circuit switch", change.OldValue, change.NewValue),
				AffectedAgents:  []string{agentName},
				AffectedTargets: []string{},
				Evidence: []string{
					fmt.Sprintf("Previous ISP: %s", change.OldValue),
					fmt.Sprintf("Current ISP: %s", change.NewValue),
				},
				Recommendations: []string{
					"Verify if this was a planned failover",
					"Check if latency/loss metrics changed with the ISP switch",
					"Review SD-WAN or dual-WAN configuration if applicable",
				},
			})
		}
	}

	return incidents
}

// ── Speedtest Bandwidth Regression Detection ──

func detectSpeedtestIncidents(ctx context.Context, ch *sql.DB, agentIDs []uint, from, baselineFrom time.Time, agentByID map[uint]agentInfo) []DetectedIncident {
	if len(agentIDs) == 0 {
		return nil
	}

	current, err := getWorkspaceSpeedtestMetrics(ctx, ch, agentIDs, from)
	if err != nil || len(current) == 0 {
		return nil
	}

	baseline, _ := getWorkspaceSpeedtestMetrics(ctx, ch, agentIDs, baselineFrom)
	if len(baseline) == 0 {
		return nil
	}

	var incidents []DetectedIncident
	for key, curr := range current {
		base, exists := baseline[key]
		if !exists || base.Count < 3 || curr.Count < 3 {
			continue
		}

		agentName := resolveAgentName(key, agentByID)
		target := extractTarget(key)

		// Download regression: >50% drop when baseline was >10 Mbps
		if base.AvgDownload > 10 && curr.AvgDownload < base.AvgDownload*0.5 {
			severity := "warning"
			if curr.AvgDownload < base.AvgDownload*0.25 {
				severity = "critical"
			}
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("speedtest_dl_regression_%s", sanitizeKey(key)),
				Title:           fmt.Sprintf("Bandwidth regression detected for %s (%s)", agentName, stripPort(target)),
				Severity:        severity,
				Scope:           "agent-specific",
				SuggestedCause:  fmt.Sprintf("Download speed dropped from %.1f Mbps to %.1f Mbps — possible ISP throttling, link degradation, or network congestion", base.AvgDownload, curr.AvgDownload),
				AffectedAgents:  []string{agentName},
				AffectedTargets: []string{stripPort(target)},
				Evidence: []string{
					fmt.Sprintf("Baseline download: %.1f Mbps (from %d tests)", base.AvgDownload, base.Count),
					fmt.Sprintf("Current download: %.1f Mbps (from %d tests)", curr.AvgDownload, curr.Count),
					fmt.Sprintf("Latency: %.1fms, JitterAvg: %.1fms", curr.AvgLatency, curr.AvgJitterAvg),
				},
				Recommendations: []string{
					"Run a manual speed test to confirm results",
					"Check for ISP SLA violations or data caps",
					"Review interface error counts on the agent's host",
				},
				Confidence: 0.75,
			})
		}

		// Upload regression
		if base.AvgUpload > 10 && curr.AvgUpload < base.AvgUpload*0.5 {
			severity := "warning"
			if curr.AvgUpload < base.AvgUpload*0.25 {
				severity = "critical"
			}
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("speedtest_ul_regression_%s", sanitizeKey(key)),
				Title:           fmt.Sprintf("Upload bandwidth regression for %s (%s)", agentName, stripPort(target)),
				Severity:        severity,
				Scope:           "agent-specific",
				SuggestedCause:  fmt.Sprintf("Upload speed dropped from %.1f Mbps to %.1f Mbps — possible upstream congestion or ISP shaping", base.AvgUpload, curr.AvgUpload),
				AffectedAgents:  []string{agentName},
				AffectedTargets: []string{stripPort(target)},
				Evidence: []string{
					fmt.Sprintf("Baseline upload: %.1f Mbps", base.AvgUpload),
					fmt.Sprintf("Current upload: %.1f Mbps", curr.AvgUpload),
				},
				Recommendations: []string{
					"Check for upstream ISP issues or contention ratio",
					"Verify QoS settings haven't changed",
				},
				Confidence: 0.70,
			})
		}
	}

	return incidents
}

// ── DNS Pattern Detection ──

func detectDNSIncidents(ctx context.Context, ch *sql.DB, agentIDs []uint, from time.Time, agentByID map[uint]agentInfo) []DetectedIncident {
	if len(agentIDs) == 0 {
		return nil
	}

	agentIDStrs := make([]string, len(agentIDs))
	for i, id := range agentIDs {
		agentIDStrs[i] = fmt.Sprintf("%d", id)
	}

	q := fmt.Sprintf(`
SELECT agent_id, target, payload_raw
FROM probe_data
WHERE type = 'DNS'
  AND agent_id IN (%s)
  AND created_at >= %s
ORDER BY created_at DESC
LIMIT 1000
`, strings.Join(agentIDStrs, ", "), chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer rows.Close()

	type dnsAccum struct {
		queryTimes []float64
		nxdomain   int
		total      int
		servfail   int
		respondIPs map[string]int
	}
	acc := make(map[string]*dnsAccum)

	for rows.Next() {
		var agentID uint64
		var target, payloadRaw string
		if err := rows.Scan(&agentID, &target, &payloadRaw); err != nil || payloadRaw == "" {
			continue
		}
		var p DNSPayload
		if err := json.Unmarshal([]byte(payloadRaw), &p); err != nil {
			continue
		}
		key := fmt.Sprintf("%d:%s", agentID, target)
		if acc[key] == nil {
			acc[key] = &dnsAccum{respondIPs: make(map[string]int)}
		}
		a := acc[key]
		a.total++
		a.queryTimes = append(a.queryTimes, p.QueryTimeMs)
		switch p.ResponseCode {
		case "NXDOMAIN":
			a.nxdomain++
		case "SERVFAIL":
			a.servfail++
		}
		if len(p.Answers) > 0 {
			a.respondIPs[p.Answers[0].Value]++
		}
	}

	var incidents []DetectedIncident
	for key, a := range acc {
		if a.total < 5 {
			continue
		}

		agentName := resolveAgentName(key, agentByID)
		target := extractTarget(key)
		nxPct := float64(a.nxdomain) / float64(a.total) * 100
		sfPct := float64(a.servfail) / float64(a.total) * 100

		// NXDOMAIN storm detection: >30% NXDOMAIN rate
		if nxPct > 30 {
			severity := "warning"
			if nxPct > 60 {
				severity = "critical"
			}
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("dns_nxdomain_storm_%s", sanitizeKey(key)),
				Title:           fmt.Sprintf("DNS NXDOMAIN storm from %s to %s", agentName, stripPort(target)),
				Severity:        severity,
				SuggestedCause:  fmt.Sprintf("%.1f%% of queries returned NXDOMAIN — possible domain expiry, misconfiguration, or DNS cache poisoning attack", nxPct),
				AffectedAgents:  []string{agentName},
				AffectedTargets: []string{stripPort(target)},
				Evidence: []string{
					fmt.Sprintf("%d/%d queries NXDOMAIN (%.1f%%)", a.nxdomain, a.total, nxPct),
					fmt.Sprintf("Target: %s", target),
				},
				Recommendations: []string{
					"Verify the domain is still registered and DNS records are correct",
					"Check if the target DNS server is experiencing issues",
					"Review firewall logs for anomalous DNS query patterns",
				},
				Confidence: math.Min(0.95, 0.3+nxPct/100),
			})
		}

		// SERVFAIL storm: >20% SERVFAIL rate
		if sfPct > 20 && nxPct < 30 {
			severity := "warning"
			if sfPct > 50 {
				severity = "critical"
			}
			incidents = append(incidents, DetectedIncident{
				ID:              fmt.Sprintf("dns_servfail_%s", sanitizeKey(key)),
				Title:           fmt.Sprintf("DNS SERVFAIL errors from %s to %s", agentName, stripPort(target)),
				Severity:        severity,
				SuggestedCause:  fmt.Sprintf("%.1f%% of queries returned SERVFAIL — possible DNS server overload or recursive resolver failure", sfPct),
				AffectedAgents:  []string{agentName},
				AffectedTargets: []string{stripPort(target)},
				Evidence: []string{
					fmt.Sprintf("%d/%d queries SERVFAIL (%.1f%%)", a.servfail, a.total, sfPct),
					fmt.Sprintf("Target: %s", target),
				},
				Recommendations: []string{
					"Check DNS server status and resource usage",
					"Verify upstream DNS server is reachable",
					"Review DNSSEC validation failures if applicable",
				},
				Confidence: 0.75,
			})
		}

		// High query time (possible DNS amplification)
		if len(a.queryTimes) > 5 {
			avgQT := avg(a.queryTimes)
			if avgQT > 500 {
				severity := "warning"
				if avgQT > 2000 {
					severity = "critical"
				}
				incidents = append(incidents, DetectedIncident{
					ID:              fmt.Sprintf("dns_high_latency_%s", sanitizeKey(key)),
					Title:           fmt.Sprintf("High DNS latency from %s to %s", agentName, stripPort(target)),
					Severity:        severity,
					SuggestedCause:  fmt.Sprintf("Average DNS query time: %.1fms — possible DNS server overload, network path issue, or amplification attack pattern", avgQT),
					AffectedAgents:  []string{agentName},
					AffectedTargets: []string{stripPort(target)},
					Evidence: []string{
						fmt.Sprintf("Average query time: %.1fms across %d queries", avgQT, len(a.queryTimes)),
					},
					Recommendations: []string{
						"Check if the DNS server is under load or experiencing DoS",
						"Review upstream DNS provider status",
						"Consider switching to a faster DNS resolver (e.g., 1.1.1.1, 8.8.8.8)",
					},
					Confidence: 0.65,
				})
			}
		}
	}

	return incidents
}

func formatBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
