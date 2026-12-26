package probe

// Original row-scan rollups (pre-fc4cf7f), kept as a fallback for the
// ClickHouse-side aggregation in workspace_metrics.go. See withLegacyFallback.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

func getWorkspacePingMetricsLegacy(ctx context.Context, ch *sql.DB, agentIDs []uint, from time.Time) (map[string]pingStats, error) {
	if len(agentIDs) == 0 {
		return make(map[string]pingStats), nil
	}

	// Build agent ID IN clause
	agentIDStrs := make([]string, len(agentIDs))
	for i, id := range agentIDs {
		agentIDStrs[i] = fmt.Sprintf("%d", id)
	}
	agentIDList := strings.Join(agentIDStrs, ", ")

	// Fetch raw payloads and aggregate in Go
	q := fmt.Sprintf(`
SELECT 
    agent_id,
    target,
    target_agent,
    probe_agent_id,
    payload_raw
FROM probe_data
WHERE type = 'PING'
  AND agent_id IN (%s)
  AND created_at >= %s
ORDER BY created_at DESC
LIMIT 5000
`, agentIDList, chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// Aggregate in Go
	type pingAccum struct {
		totalLatency float64
		totalLoss    float64
		count        int
		targetAgent  uint
		probeAgents  map[uint]bool // Track all unique probe agent IDs
	}
	accum := make(map[string]*pingAccum)

	for rows.Next() {
		var agentID uint64
		var target string
		var targetAgent uint64
		var probeAgentID uint64
		var payloadRaw string

		if err := rows.Scan(&agentID, &target, &targetAgent, &probeAgentID, &payloadRaw); err != nil {
			continue
		}

		if payloadRaw == "" {
			continue
		}

		// Parse ping payload
		var payload struct {
			AvgRTT     int64   `json:"avg_rtt"`     // nanoseconds
			PacketLoss float64 `json:"packet_loss"` // percentage
		}
		if err := json.Unmarshal([]byte(payloadRaw), &payload); err != nil {
			continue
		}

		key := fmt.Sprintf("%d:%s", agentID, target)
		if accum[key] == nil {
			accum[key] = &pingAccum{
				targetAgent: uint(targetAgent),
				probeAgents: make(map[uint]bool),
			}
		}
		accum[key].totalLatency += float64(payload.AvgRTT) / 1000000.0 // ns to ms
		accum[key].totalLoss += payload.PacketLoss
		accum[key].count++
		// Track unique probe agent IDs
		if probeAgentID > 0 {
			accum[key].probeAgents[uint(probeAgentID)] = true
		}
	}

	results := make(map[string]pingStats)
	for key, a := range accum {
		if a.count > 0 {
			// Convert probe agents map to slice
			probeAgents := make([]uint, 0, len(a.probeAgents))
			for agentID := range a.probeAgents {
				probeAgents = append(probeAgents, agentID)
			}
			results[key] = pingStats{
				AvgLatency:  a.totalLatency / float64(a.count),
				PacketLoss:  a.totalLoss / float64(a.count),
				Count:       a.count,
				TargetAgent: a.targetAgent,
				ProbeAgents: probeAgents,
			}
		}
	}

	return results, rows.Err()
}

func getWorkspaceTrafficSimMetricsLegacy(ctx context.Context, ch *sql.DB, agentIDs []uint, from time.Time) (map[string]trafficStats, error) {
	if len(agentIDs) == 0 {
		return make(map[string]trafficStats), nil
	}

	// Build agent ID IN clause
	agentIDStrs := make([]string, len(agentIDs))
	for i, id := range agentIDs {
		agentIDStrs[i] = fmt.Sprintf("%d", id)
	}
	agentIDList := strings.Join(agentIDStrs, ", ")

	// Fetch raw payloads and aggregate in Go
	q := fmt.Sprintf(`
SELECT 
    agent_id,
    target,
    target_agent,
    probe_agent_id,
    payload_raw
FROM probe_data
WHERE type = 'TRAFFICSIM'
  AND agent_id IN (%s)
  AND created_at >= %s
ORDER BY created_at DESC
LIMIT 5000
`, agentIDList, chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// Aggregate in Go
	type trafficAccum struct {
		totalRTT    float64
		totalLoss   float64
		count       int
		targetAgent uint
		probeAgents map[uint]bool // Track all unique probe agent IDs
	}
	accum := make(map[string]*trafficAccum)

	for rows.Next() {
		var agentID uint64
		var target string
		var targetAgent uint64
		var probeAgentID uint64
		var payloadRaw string

		if err := rows.Scan(&agentID, &target, &targetAgent, &probeAgentID, &payloadRaw); err != nil {
			continue
		}

		if payloadRaw == "" {
			continue
		}

		// Parse trafficsim payload
		var payload struct {
			AverageRTT     float64 `json:"averageRTT"`     // milliseconds
			LossPercentage float64 `json:"lossPercentage"` // percentage
		}
		if err := json.Unmarshal([]byte(payloadRaw), &payload); err != nil {
			continue
		}

		key := fmt.Sprintf("%d:%s", agentID, target)
		if accum[key] == nil {
			accum[key] = &trafficAccum{
				targetAgent: uint(targetAgent),
				probeAgents: make(map[uint]bool),
			}
		}
		accum[key].totalRTT += payload.AverageRTT
		accum[key].totalLoss += payload.LossPercentage
		accum[key].count++
		// Track unique probe agent IDs
		if probeAgentID > 0 {
			accum[key].probeAgents[uint(probeAgentID)] = true
		}
	}

	results := make(map[string]trafficStats)
	for key, a := range accum {
		if a.count > 0 {
			// Convert probe agents map to slice
			probeAgents := make([]uint, 0, len(a.probeAgents))
			for agentID := range a.probeAgents {
				probeAgents = append(probeAgents, agentID)
			}
			results[key] = trafficStats{
				AvgRTT:      a.totalRTT / float64(a.count),
				PacketLoss:  a.totalLoss / float64(a.count),
				Count:       a.count,
				TargetAgent: a.targetAgent,
				ProbeAgents: probeAgents,
			}
		}
	}

	return results, rows.Err()
}

func getWorkspaceMTRMetricsLegacy(ctx context.Context, ch *sql.DB, agentIDs []uint, from time.Time) (map[string]mtrStats, error) {
	if len(agentIDs) == 0 {
		return make(map[string]mtrStats), nil
	}

	// Build agent ID IN clause
	agentIDStrs := make([]string, len(agentIDs))
	for i, id := range agentIDs {
		agentIDStrs[i] = fmt.Sprintf("%d", id)
	}
	agentIDList := strings.Join(agentIDStrs, ", ")

	q := fmt.Sprintf(`
SELECT 
    agent_id,
    target,
    target_agent,
    payload_raw,
    created_at
FROM probe_data
WHERE type = 'MTR'
  AND agent_id IN (%s)
  AND created_at >= %s
ORDER BY created_at DESC
LIMIT 500
`, agentIDList, chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		log.Printf("[ConnectivityMatrix] MTR query error: %v", err)
		return nil, err
	}
	defer rows.Close()

	// Aggregate per agent+target
	type mtrAccum struct {
		totalLatency float64
		totalLoss    float64
		totalJitter  float64
		count        int
		reached      int
		targetAgent  uint
		lastUpdated  time.Time
	}
	accum := make(map[string]*mtrAccum)

	for rows.Next() {
		var agentID uint64
		var target string
		var targetAgent uint64
		var payloadRaw string
		var createdAt time.Time

		if err := rows.Scan(&agentID, &target, &targetAgent, &payloadRaw, &createdAt); err != nil {
			continue
		}

		if payloadRaw == "" {
			continue
		}

		// Parse MTR payload
		var payload mtrPayload
		if err := json.Unmarshal([]byte(payloadRaw), &payload); err != nil {
			continue
		}

		// Use target from payload if empty
		if target == "" {
			target = payload.Report.Info.Target.Hostname
			if target == "" {
				target = payload.Report.Info.Target.IP
			}
		}
		if target == "" {
			continue
		}

		// Calculate metrics from last hop
		if len(payload.Report.Hops) == 0 {
			continue
		}
		// Destination stats only count when the trace arrived (see traceEndOf).
		end := traceEndOf(&payload)
		latency, loss, jitter := end.Latency, end.Loss, end.Jitter // StdDev as jitter approximation

		key := fmt.Sprintf("%d:%s", agentID, target)
		if accum[key] == nil {
			accum[key] = &mtrAccum{targetAgent: uint(targetAgent), lastUpdated: createdAt}
		}
		accum[key].totalLatency += latency
		accum[key].totalLoss += loss
		accum[key].totalJitter += jitter
		accum[key].count++
		if end.Reached {
			accum[key].reached++
		}
		if createdAt.After(accum[key].lastUpdated) {
			accum[key].lastUpdated = createdAt
		}
	}

	results := make(map[string]mtrStats)
	for key, a := range accum {
		if a.count > 0 {
			results[key] = mtrStats{
				AvgLatency:  sanitizeFloat(a.totalLatency / float64(a.reached)),
				PacketLoss:  effectiveTraceLoss(sanitizeFloat(a.totalLoss/float64(a.reached)), a.reached, a.count),
				Jitter:      sanitizeFloat(a.totalJitter / float64(a.reached)),
				Count:       a.count,
				Reached:     a.reached,
				TargetAgent: a.targetAgent,
				LastUpdated: a.lastUpdated,
			}
		}
	}

	return results, rows.Err()
}
