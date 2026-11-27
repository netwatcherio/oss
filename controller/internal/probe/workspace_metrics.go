// internal/probe/workspace_metrics.go
// Workspace-wide per-(agent, target) metric rollups shared by the health
// analysis, health mesh, connectivity matrix and network map.
//
// These used to pull raw payload_raw rows into Go with
// `ORDER BY created_at DESC LIMIT 500/5000` and json.Unmarshal each one.
// That was slow (every byte of every payload shipped over the wire and
// parsed twice) and silently wrong: the row cap was workspace-wide, so on
// a busy workspace a "60 minute" or "7 day" window really covered only the
// newest few minutes, and the 7-day baseline was the same rows as the
// current window. The rollups now run in ClickHouse with GROUP BY over the
// whole window, which is both faster and exact.
package probe

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

// agentIDInList renders agent IDs as a ClickHouse IN-list body.
func agentIDInList(agentIDs []uint) string {
	parts := make([]string, len(agentIDs))
	for i, id := range agentIDs {
		parts[i] = strconv.FormatUint(uint64(id), 10)
	}
	return strings.Join(parts, ", ")
}

// parseUintCSV parses the comma-joined id list produced by
// probeAgentsCSVExpr. Scanning a CSV string avoids depending on the
// driver's Array scanning through database/sql.
func parseUintCSV(s string) []uint {
	if s == "" {
		return []uint{}
	}
	parts := strings.Split(s, ",")
	out := make([]uint, 0, len(parts))
	for _, p := range parts {
		if v, err := strconv.ParseUint(p, 10, 64); err == nil && v > 0 {
			out = append(out, uint(v))
		}
	}
	return out
}

// probeAgentsCSVExpr collects the distinct probe owners that contributed
// to a group, as a comma-joined string.
const probeAgentsCSVExpr = `arrayStringConcat(arrayMap(x -> toString(x), groupUniqArrayIf(probe_agent_id, probe_agent_id > 0)), ',')`

func getWorkspacePingMetrics(ctx context.Context, ch *sql.DB, agentIDs []uint, from time.Time) (map[string]pingStats, error) {
	const kind = "PING"
	results := make(map[string]pingStats)
	if len(agentIDs) == 0 {
		return results, nil
	}

	// avg_rtt is nanoseconds; packet_loss is a percentage.
	q := fmt.Sprintf(`
SELECT
    agent_id,
    target,
    argMax(target_agent, created_at)                         AS target_agent,
    %s                                                       AS probe_agents,
    avg(JSONExtractFloat(payload_raw, 'avg_rtt')) / 1000000  AS avg_latency,
    avg(JSONExtractFloat(payload_raw, 'packet_loss'))        AS packet_loss,
    count()                                                  AS cnt
FROM probe_data
WHERE type = 'PING'
  AND agent_id IN (%s)
  AND created_at >= %s
  AND payload_raw != ''
  AND isValidJSON(payload_raw)
GROUP BY agent_id, target
`, probeAgentsCSVExpr, agentIDInList(agentIDs), chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		logMetricsErr(kind, "query", agentIDs, err)
		return nil, err
	}
	defer rows.Close()
	var scanErrs int
	var firstScanErr error

	for rows.Next() {
		var agentID, targetAgent, cnt uint64
		var target, probeAgents string
		var lat, loss float64
		if err := rows.Scan(&agentID, &target, &targetAgent, &probeAgents, &lat, &loss, &cnt); err != nil {
			if scanErrs == 0 {
				firstScanErr = err
			}
			scanErrs++
			continue
		}
		if cnt == 0 {
			continue
		}
		results[fmt.Sprintf("%d:%s", agentID, target)] = pingStats{
			AvgLatency:  sanitizeFloat(lat),
			PacketLoss:  sanitizeFloat(loss),
			Count:       int(cnt),
			TargetAgent: uint(targetAgent),
			ProbeAgents: parseUintCSV(probeAgents),
		}
	}
	if scanErrs > 0 {
		logMetricsErr(kind, fmt.Sprintf("scan (%d rows skipped)", scanErrs), agentIDs, firstScanErr)
	}
	if err := rows.Err(); err != nil {
		logMetricsErr(kind, "read", agentIDs, err)
		return results, err
	}
	return results, nil
}

func getWorkspaceTrafficSimMetrics(ctx context.Context, ch *sql.DB, agentIDs []uint, from time.Time) (map[string]trafficStats, error) {
	const kind = "TRAFFICSIM"
	results := make(map[string]trafficStats)
	if len(agentIDs) == 0 {
		return results, nil
	}

	// averageRTT is milliseconds; lossPercentage is a percentage.
	q := fmt.Sprintf(`
SELECT
    agent_id,
    target,
    argMax(target_agent, created_at)                    AS target_agent,
    %s                                                  AS probe_agents,
    avg(JSONExtractFloat(payload_raw, 'averageRTT'))    AS avg_rtt,
    avg(JSONExtractFloat(payload_raw, 'lossPercentage')) AS packet_loss,
    count()                                             AS cnt
FROM probe_data
WHERE type = 'TRAFFICSIM'
  AND agent_id IN (%s)
  AND created_at >= %s
  AND payload_raw != ''
  AND isValidJSON(payload_raw)
GROUP BY agent_id, target
`, probeAgentsCSVExpr, agentIDInList(agentIDs), chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		logMetricsErr(kind, "query", agentIDs, err)
		return nil, err
	}
	defer rows.Close()
	var scanErrs int
	var firstScanErr error

	for rows.Next() {
		var agentID, targetAgent, cnt uint64
		var target, probeAgents string
		var rtt, loss float64
		if err := rows.Scan(&agentID, &target, &targetAgent, &probeAgents, &rtt, &loss, &cnt); err != nil {
			if scanErrs == 0 {
				firstScanErr = err
			}
			scanErrs++
			continue
		}
		if cnt == 0 {
			continue
		}
		results[fmt.Sprintf("%d:%s", agentID, target)] = trafficStats{
			AvgRTT:      sanitizeFloat(rtt),
			PacketLoss:  sanitizeFloat(loss),
			Count:       int(cnt),
			TargetAgent: uint(targetAgent),
			ProbeAgents: parseUintCSV(probeAgents),
		}
	}
	if scanErrs > 0 {
		logMetricsErr(kind, fmt.Sprintf("scan (%d rows skipped)", scanErrs), agentIDs, firstScanErr)
	}
	if err := rows.Err(); err != nil {
		logMetricsErr(kind, "read", agentIDs, err)
		return results, err
	}
	return results, nil
}

// mtrHopNumExpr reads a numeric field from the last MTR hop. The agent
// encodes hop stats as strings ("12.3"), but tolerate bare numbers too.
func mtrHopNumExpr(field string) string {
	return fmt.Sprintf(`toFloat64OrZero(trim(BOTH '"' FROM JSONExtractRaw(payload_raw, 'report', 'hops', -1, '%s')))`, field)
}

// getWorkspaceMTRMetrics aggregates the final hop of each MTR trace per
// (agent, target). The pg handle is unused but kept for call-site
// compatibility.
func getWorkspaceMTRMetrics(ctx context.Context, ch *sql.DB, pg interface{}, agentIDs []uint, from time.Time) (map[string]mtrStats, error) {
	const kind = "MTR"
	_ = pg
	results := make(map[string]mtrStats)
	if len(agentIDs) == 0 {
		return results, nil
	}

	// Rows with an empty target fall back to the trace's own target
	// (hostname, then IP), matching the previous Go-side behaviour.
	q := fmt.Sprintf(`
SELECT
    agent_id,
    tgt,
    argMax(target_agent, created_at) AS target_agent,
    avg(%s)                          AS avg_latency,
    avg(%s)                          AS packet_loss,
    avg(%s)                          AS jitter,
    count()                          AS cnt,
    max(created_at)                  AS last_updated
FROM (
    SELECT
        agent_id,
        target_agent,
        created_at,
        payload_raw,
        if(target != '', target,
           if(JSONExtractString(payload_raw, 'report', 'info', 'target', 'hostname') != '',
              JSONExtractString(payload_raw, 'report', 'info', 'target', 'hostname'),
              JSONExtractString(payload_raw, 'report', 'info', 'target', 'ip'))) AS tgt
    FROM probe_data
    WHERE type = 'MTR'
      AND agent_id IN (%s)
      AND created_at >= %s
      AND payload_raw != ''
      AND isValidJSON(payload_raw)
      AND JSONLength(payload_raw, 'report', 'hops') > 0
)
WHERE tgt != ''
GROUP BY agent_id, tgt
`, mtrHopNumExpr("avg"), mtrHopNumExpr("loss_pct"), mtrHopNumExpr("stddev"),
		agentIDInList(agentIDs), chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		logMetricsErr(kind, "query", agentIDs, err)
		return nil, err
	}
	defer rows.Close()
	var scanErrs int
	var firstScanErr error

	for rows.Next() {
		var agentID, targetAgent, cnt uint64
		var target string
		var lat, loss, jitter float64
		var last time.Time
		if err := rows.Scan(&agentID, &target, &targetAgent, &lat, &loss, &jitter, &cnt, &last); err != nil {
			if scanErrs == 0 {
				firstScanErr = err
			}
			scanErrs++
			continue
		}
		if cnt == 0 {
			continue
		}
		results[fmt.Sprintf("%d:%s", agentID, target)] = mtrStats{
			AvgLatency:  sanitizeFloat(lat),
			PacketLoss:  sanitizeFloat(loss),
			Jitter:      sanitizeFloat(jitter),
			Count:       int(cnt),
			TargetAgent: uint(targetAgent),
			LastUpdated: last,
		}
	}
	if scanErrs > 0 {
		logMetricsErr(kind, fmt.Sprintf("scan (%d rows skipped)", scanErrs), agentIDs, firstScanErr)
	}
	if err := rows.Err(); err != nil {
		logMetricsErr(kind, "read", agentIDs, err)
		return results, err
	}
	return results, nil
}

// logMetricsErr reports a failed workspace rollup. Callers (matrix, mesh,
// analysis) degrade to empty data on error, so without this a ClickHouse
// failure shows up only as a mysteriously empty view.
func logMetricsErr(kind, stage string, agentIDs []uint, err error) {
	log.WithError(err).Warnf("[workspace-metrics] %s rollup %s failed (agents=%d)", kind, stage, len(agentIDs))
}
