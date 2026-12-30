// internal/probe/connectivity_history.go
// Per-link status history for the connectivity matrix: a short strip of
// time buckets per cell so flapping links can be told apart from links that
// have been down the whole window.
package probe

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"
)

// HistoryBucket is one time slice of a matrix cell's history.
// S is empty when no samples landed in the bucket.
type HistoryBucket struct {
	S string  `json:"s"` // worst status in the bucket
	L float64 `json:"l"` // latency (ms) of the worst probe
	P float64 `json:"p"` // packet loss (%) of the worst probe
}

// historyRow is one aggregated (source, target, probe type, bucket) row.
type historyRow struct {
	AgentID     uint
	Target      string
	TargetAgent uint
	Type        string
	Bucket      int
	Latency     float64
	Loss        float64
	Count       int
}

// historyLayout picks bucket count and width for a lookback window:
// one-minute buckets for short windows, otherwise 24 evenly sized buckets.
func historyLayout(lookbackMinutes int) (buckets int, bucketSec int) {
	if lookbackMinutes <= 30 {
		return lookbackMinutes, 60
	}
	buckets = 24
	bucketSec = int(math.Ceil(float64(lookbackMinutes*60) / float64(buckets)))
	return buckets, bucketSec
}

// getConnectivityHistory aggregates PING and TrafficSim samples into time
// buckets inside ClickHouse. MTR is left out: its end-to-end metrics live deep
// in the hop list and runs are infrequent, so it adds little to a status strip.
func getConnectivityHistory(ctx context.Context, ch *sql.DB, agentIDs []uint, from time.Time, bucketSec int) ([]historyRow, error) {
	if len(agentIDs) == 0 || bucketSec <= 0 {
		return nil, nil
	}

	ids := make([]string, len(agentIDs))
	for i, id := range agentIDs {
		ids[i] = fmt.Sprintf("%d", id)
	}

	q := fmt.Sprintf(`
SELECT
    agent_id,
    target,
    max(target_agent) AS target_agent,
    type,
    toInt64(intDiv(toUnixTimestamp(created_at) - %d, %d)) AS bucket,
    avg(if(type = 'PING',
           JSONExtractInt(payload_raw, 'avg_rtt') / 1000000.0,
           JSONExtractFloat(payload_raw, 'averageRTT'))) AS latency,
    avg(if(type = 'PING',
           JSONExtractFloat(payload_raw, 'packet_loss'),
           JSONExtractFloat(payload_raw, 'lossPercentage'))) AS loss,
    count() AS n
FROM probe_data
WHERE type IN ('PING', 'TRAFFICSIM')
  AND agent_id IN (%s)
  AND created_at >= %s
  AND payload_raw != ''
GROUP BY agent_id, target, type, bucket
`, from.Unix(), bucketSec, strings.Join(ids, ", "), chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []historyRow
	for rows.Next() {
		var (
			agentID, targetAgent uint64
			target, typ          string
			bucket               int64
			latency, loss        float64
			n                    uint64
		)
		if err := rows.Scan(&agentID, &target, &targetAgent, &typ, &bucket, &latency, &loss, &n); err != nil {
			continue
		}
		out = append(out, historyRow{
			AgentID:     uint(agentID),
			Target:      target,
			TargetAgent: uint(targetAgent),
			Type:        typ,
			Bucket:      int(bucket),
			Latency:     latency,
			Loss:        loss,
			Count:       int(n),
		})
	}
	return out, rows.Err()
}

// applyHistory attaches a History strip to each matrix entry. Rows are mapped
// to entries with the same target resolution the matrix itself uses, and each
// bucket's status follows the same rules as the cell (scored on the base test,
// ICMP-filtered links read as "blocked").
func applyHistory(rows []historyRow, buckets int, agentByID map[uint]agentInfo, addrs map[string]uint, entries []ConnectivityMatrixEntry) {
	if buckets <= 0 {
		return
	}

	type acc struct {
		latSum, lossSum float64
		n               int
	}
	// entryKey -> bucket -> probe type -> accumulator
	grid := make(map[string][]map[string]*acc)

	for _, r := range rows {
		target := stripPort(r.Target)
		if target == "" {
			continue
		}
		if _, ok := agentByID[r.AgentID]; !ok {
			continue
		}
		b := r.Bucket
		if b < 0 {
			continue
		}
		if b >= buckets { // sample exactly at "now"
			b = buckets - 1
		}
		pk, ok := resolvePathKey(fmt.Sprintf("%d:%s", r.AgentID, r.Target), r.TargetAgent, agentByID, addrs)
		if !ok {
			continue
		}
		targetID := pk.dest
		if pk.agent > 0 {
			targetID = fmt.Sprintf("agent:%d", pk.agent)
		}
		key := fmt.Sprintf("%d:%s", r.AgentID, targetID)
		if grid[key] == nil {
			grid[key] = make([]map[string]*acc, buckets)
		}
		if grid[key][b] == nil {
			grid[key][b] = make(map[string]*acc)
		}
		a := grid[key][b][r.Type]
		if a == nil {
			a = &acc{}
			grid[key][b][r.Type] = a
		}
		// Weight by sample count so merged raw targets average correctly
		a.latSum += r.Latency * float64(r.Count)
		a.lossSum += r.Loss * float64(r.Count)
		a.n += r.Count
	}

	for i := range entries {
		e := &entries[i]
		perBucket := grid[fmt.Sprintf("%d:%s", e.SourceAgentID, e.TargetID)]
		if perBucket == nil {
			continue
		}
		hist := make([]HistoryBucket, buckets)
		for b, byType := range perBucket {
			if len(byType) == 0 {
				continue
			}
			// The bucket is read the way the cell is: on simulated traffic
			// when there is any, else on ping.
			var worst HistoryBucket
			for _, typ := range []string{"TRAFFICSIM", "PING"} {
				a := byType[typ]
				if a == nil || a.n == 0 {
					continue
				}
				lat := sanitizeFloat(a.latSum / float64(a.n))
				loss := sanitizeFloat(a.lossSum / float64(a.n))
				worst = HistoryBucket{S: calculateProbeStatus(lat, loss), L: lat, P: loss}
				break
			}
			if worst.S == "" {
				continue
			}
			// ICMP looks dead but UDP gets through: a filter, not an outage
			if p := byType["PING"]; worst.S == "healthy" && byType["TRAFFICSIM"] != nil && p != nil && p.n > 0 && p.lossSum/float64(p.n) >= totalLossPct {
				worst.S = "blocked"
			}
			hist[b] = worst
		}
		e.History = hist
	}
}
