package probe

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

// fetchVoicePathMetrics fetches voice path metrics for a given probe
// from the TRAFFICSIM rows in `probe_data`. The agent reports each
// cycle's stats as a JSON payload (RTT/jitter in ms; MOS/RFactor only
// in VoIP mode, under capitalized "MOS"/"RFactor" keys — aggregated
// read-path rows use lowercase "mos"), so the rollup extracts fields
// server-side with JSONExtract.
//
// Bidirectional attribution: forward and reverse rows share the probe
// ID and differ only by agent_id — the client (probe owner) reports
// forward rows, the far-end server reports reverse rows under the
// client's probe ID. Callers pick the direction via `agentIDs`.
func fetchVoicePathMetrics(ctx context.Context, ch *sql.DB, agentIDs []uint, probeID uint, from, to time.Time) (*VoicePathMetrics, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}
	agentIDStrs := make([]string, len(agentIDs))
	for i, id := range agentIDs {
		agentIDStrs[i] = fmt.Sprintf("%d", id)
	}
	agentIDList := strings.Join(agentIDStrs, ", ")

	// The agent emits "outOfOrder" (raw cycles) while the aggregated
	// read path emits "outOfSequence" — extract both. Same for
	// "MOS"/"mos". Loss is recomputed from packet counters when
	// present so long windows aren't skewed by uneven cycle sizes.
	q := fmt.Sprintf(`
SELECT
    avg(JSONExtractFloat(payload_raw, 'averageRTT'))    as avg_rtt,
    avg(JSONExtractFloat(payload_raw, 'medianRTT'))     as median_rtt,
    avg(JSONExtractFloat(payload_raw, 'p95RTT'))        as p95_rtt,
    avg(JSONExtractFloat(payload_raw, 'jitterAvg'))     as jitter_avg,
    avg(JSONExtractFloat(payload_raw, 'jitterMedian'))  as jitter_median,
    avg(JSONExtractFloat(payload_raw, 'jitterP95'))     as jitter_p95,
    sum(JSONExtractUInt(payload_raw, 'lostPackets'))    as lost_packets,
    sum(JSONExtractUInt(payload_raw, 'totalPackets'))   as total_packets,
    avg(JSONExtractFloat(payload_raw, 'lossPercentage')) as loss_pct_avg,
    avg(greatest(
        JSONExtractFloat(payload_raw, 'outOfOrderPercent'),
        JSONExtractFloat(payload_raw, 'outOfSequencePercent'))) as out_of_seq_pct,
    avg(JSONExtractFloat(payload_raw, 'duplicatePercent')) as duplicate_pct,
    avgIf(
        greatest(JSONExtractFloat(payload_raw, 'MOS'), JSONExtractFloat(payload_raw, 'mos')),
        greatest(JSONExtractFloat(payload_raw, 'MOS'), JSONExtractFloat(payload_raw, 'mos')) > 0) as mos_score,
    count(*) as sample_count,
    max(JSONExtractUInt(payload_raw, 'maxConsecutiveLoss')) as max_consecutive_loss,
    sum(JSONExtractUInt(payload_raw, 'totalBursts'))    as total_bursts
FROM probe_data
WHERE type = 'TRAFFICSIM'
  AND agent_id IN (%s)
  AND probe_id = %d
  AND %s
`, agentIDList, probeID, voiceTimeFilter(from, to))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		logVoiceFetchErr("TRAFFICSIM", probeID, err)
		return nil, err
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, nil
	}

	var m VoicePathMetrics
	var avgRtt, medianRtt, p95Rtt, jitterAvg, jitterMedian, jitterP95, lossPctAvg, outOfSeqPct, duplicatePct float64
	var mosScore sql.NullFloat64
	var lostPackets, totalPackets uint64
	var sampleCount int
	var maxConsecutiveLoss, totalBursts uint64

	if err := rows.Scan(&avgRtt, &medianRtt, &p95Rtt, &jitterAvg, &jitterMedian, &jitterP95, &lostPackets, &totalPackets, &lossPctAvg, &outOfSeqPct, &duplicatePct, &mosScore, &sampleCount, &maxConsecutiveLoss, &totalBursts); err != nil {
		logVoiceFetchErr("TRAFFICSIM", probeID, err)
		return nil, err
	}
	if sampleCount == 0 {
		return nil, nil
	}

	// Convert RTT to one-way latency estimate (divide by 2)
	m.AvgLatency = avgRtt / 2
	m.MedianLatency = medianRtt / 2
	m.P95Latency = p95Rtt / 2
	m.JitterAvg = jitterAvg
	m.JitterMedian = jitterMedian
	m.JitterP95 = jitterP95
	if totalPackets > 0 {
		m.PacketLoss = float64(lostPackets) / float64(totalPackets) * 100.0
	} else {
		m.PacketLoss = lossPctAvg
	}
	m.OutOfSequence = outOfSeqPct
	m.Duplicates = duplicatePct
	if mosScore.Valid && mosScore.Float64 > 0 {
		m.MosScore = mosScore.Float64
	} else {
		// Non-VoIP-mode cycles don't carry MOS — derive it via the
		// E-model, same as the PING path does.
		m.MosScore = computeMos(m.AvgLatency, m.PacketLoss, m.JitterAvg)
	}
	m.SampleCount = sampleCount
	m.MaxConsecutiveLoss = int(maxConsecutiveLoss)
	m.TotalBursts = int(totalBursts)
	m.TotalPackets = int(totalPackets)
	m.LostPackets = int(lostPackets)
	m.MosContributors = mosContributingFactors(m.AvgLatency, m.P95Latency, m.JitterAvg, m.PacketLoss)
	m.CongestionLevel = congestionLevelFromMetrics(m.JitterAvg, m.PacketLoss, m.AvgLatency)

	return &m, nil
}

// fetchPingVoiceMetrics is the PING-derived voice quality path. When
// an agent has no TrafficSim data (no VoIP server enabled, or the
// AGENT probe didn't expand to a TRAFFICSIM child because the target
// doesn't run one), the engine falls back to computing MOS from the
// PING / RTT samples via the E-model.
//
// The numbers we have from each PING cycle are:
//
//	avg_rtt, std_dev_rtt (ns) → latency / jitter (ms)
//	packet_loss                → loss%
//
// Aggregation runs in ClickHouse over the whole window. This used to
// pull the newest 2000 raw payloads into Go, which (a) truncated a
// 7-day report to its last ~1-2 days and (b) made the 7-day baseline
// the very same rows as the current window, so baseline deltas were
// always ~0.
func fetchPingVoiceMetrics(ctx context.Context, ch *sql.DB, agentIDs []uint, probeID uint, from, to time.Time) (*VoicePathMetrics, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}

	q := fmt.Sprintf(`
SELECT
    avgIf(lat, lat > 0)                 AS avg_lat,
    quantileExactIf(0.95)(lat, lat > 0) AS p95_lat,
    quantileExactIf(0.5)(lat, lat > 0)  AS med_lat,
    avgIf(jit, jit > 0)                 AS avg_jit,
    quantileExactIf(0.5)(jit, jit > 0)  AS med_jit,
    quantileExactIf(0.95)(jit, jit > 0) AS p95_jit,
    avg(loss)                           AS avg_loss,
    count()                             AS cnt,
    sum(sent)                           AS total_sent,
    sum(greatest(sent - recv, 0))       AS total_lost,
    max(mcl)                            AS max_cons_loss,
    sum(bursts)                         AS total_bursts
FROM (
    SELECT
        JSONExtractFloat(payload_raw, 'avg_rtt') / 1000000     AS lat,
        JSONExtractFloat(payload_raw, 'std_dev_rtt') / 1000000 AS jit,
        JSONExtractFloat(payload_raw, 'packet_loss')           AS loss,
        JSONExtractInt(payload_raw, 'packets_sent')            AS sent,
        JSONExtractInt(payload_raw, 'packets_recv')            AS recv,
        JSONExtractUInt(payload_raw, 'max_consecutive_loss')   AS mcl,
        JSONExtractUInt(payload_raw, 'total_bursts')           AS bursts
    FROM probe_data
    WHERE type = 'PING'
      AND probe_id = %d
      AND agent_id IN (%s)
      AND %s
      AND payload_raw != ''
      AND isValidJSON(payload_raw)
)
`, probeID, agentIDInList(agentIDs), voiceTimeFilter(from, to))

	var avgLat, p95Lat, medLat, avgJit, medJit, p95Jit, avgLoss float64
	var count uint64
	var totalSent, totalLost int64
	var maxConsLoss, totalBursts uint64
	if err := ch.QueryRowContext(ctx, q).Scan(&avgLat, &p95Lat, &medLat, &avgJit, &medJit, &p95Jit, &avgLoss,
		&count, &totalSent, &totalLost, &maxConsLoss, &totalBursts); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		logVoiceFetchErr("PING", probeID, err)
		return nil, err
	}
	if count == 0 {
		return nil, nil
	}
	avgLat, p95Lat, medLat = sanitizeFloat(avgLat), sanitizeFloat(p95Lat), sanitizeFloat(medLat)
	avgJit, medJit, p95Jit = sanitizeFloat(avgJit), sanitizeFloat(medJit), sanitizeFloat(p95Jit)
	avgLoss = sanitizeFloat(avgLoss)

	// computeMos expects one-way latency; PING avg_rtt is round-trip.
	oneWayLat := avgLat / 2.0
	mos := computeMos(oneWayLat, avgLoss, avgJit)

	return &VoicePathMetrics{
		MosScore:           mos,
		AvgLatency:         oneWayLat,
		P95Latency:         p95Lat / 2.0,
		MedianLatency:      medLat / 2.0,
		JitterAvg:          avgJit,
		JitterMedian:       medJit,
		JitterP95:          p95Jit,
		PacketLoss:         avgLoss,
		SampleCount:        int(count),
		MosContributors:    mosContributingFactors(oneWayLat, p95Lat/2.0, avgJit, avgLoss),
		CongestionLevel:    congestionLevelFromMetrics(avgJit, avgLoss, oneWayLat),
		MaxConsecutiveLoss: int(maxConsLoss),
		TotalBursts:        int(totalBursts),
		TotalPackets:       int(totalSent),
		LostPackets:        int(totalLost),
		ProbeID:            probeID,
	}, nil
}

// mtrVoiceMaxSamples caps how many MTR traces feed one voice estimate.
const mtrVoiceMaxSamples = 2000

// fetchMtrVoiceMetrics derives voice-path metrics from MTR traces —
// the last-resort fallback when a probe has neither TRAFFICSIM nor
// PING data. AGENT probes always expand an MTR child (PING is
// opt-in, TRAFFICSIM needs a server on the target), so for a
// server-less target MTR is often the only per-cycle data in either
// direction.
//
// The final responding hop's avg/stddev/loss_pct approximate
// RTT / jitter / end-to-end loss; MOS comes from the E-model like
// the PING path. When the true target doesn't answer ICMP the last
// responding hop is an upstream router, so treat these numbers as
// path health rather than endpoint truth.
//
// Traces are sampled evenly across the window (one per time slice)
// rather than taking the newest N, so long windows stay representative.
// Only the hops array is shipped, not the whole payload.
func fetchMtrVoiceMetrics(ctx context.Context, ch *sql.DB, agentIDs []uint, probeID uint, from, to time.Time) (*VoicePathMetrics, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}

	end := to
	if end.IsZero() {
		end = time.Now().UTC()
	}
	sliceSec := int64(end.Sub(from).Seconds()) / mtrVoiceMaxSamples
	if sliceSec < 1 {
		sliceSec = 1
	}

	q := fmt.Sprintf(`
SELECT concat('{"report":{"hops":', JSONExtractRaw(payload_raw, 'report', 'hops'), '}}') AS hops
FROM probe_data
WHERE type = 'MTR'
  AND probe_id = %d
  AND agent_id IN (%s)
  AND %s
  AND payload_raw != ''
ORDER BY created_at DESC
LIMIT 1 BY intDiv(toUInt32(created_at), %d)
LIMIT %d
`, probeID, agentIDInList(agentIDs), voiceTimeFilter(from, to), sliceSec, mtrVoiceMaxSamples)

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		logVoiceFetchErr("MTR", probeID, err)
		return nil, err
	}
	defer rows.Close()

	var rtts, jitters []float64
	var totalLoss float64
	var count int

	for rows.Next() {
		var payloadRaw string
		if err := rows.Scan(&payloadRaw); err != nil || payloadRaw == "" {
			continue
		}
		rtt, jitter, loss, ok := mtrVoiceSample(payloadRaw)
		if !ok {
			continue
		}
		rtts = append(rtts, rtt)
		if jitter > 0 {
			jitters = append(jitters, jitter)
		}
		totalLoss += loss
		count++
	}
	if err := rows.Err(); err != nil {
		logVoiceFetchErr("MTR", probeID, err)
		return nil, err
	}

	if count == 0 {
		return nil, nil
	}

	avgRtt := avg(rtts)
	p95Rtt := percentile(rtts, 95)
	avgJit := avg(jitters)
	avgLoss := totalLoss / float64(count)

	// computeMos expects one-way latency; MTR hop avg is round-trip.
	oneWayLat := avgRtt / 2.0
	mos := computeMos(oneWayLat, avgLoss, avgJit)

	return &VoicePathMetrics{
		MosScore:        mos,
		AvgLatency:      oneWayLat,
		P95Latency:      p95Rtt / 2.0,
		MedianLatency:   median(rtts) / 2.0,
		JitterAvg:       avgJit,
		JitterMedian:    median(jitters),
		JitterP95:       percentile(jitters, 95),
		PacketLoss:      avgLoss,
		SampleCount:     count,
		MosContributors: mosContributingFactors(oneWayLat, p95Rtt/2.0, avgJit, avgLoss),
		CongestionLevel: congestionLevelFromMetrics(avgJit, avgLoss, oneWayLat),
		ProbeID:         probeID,
	}, nil
}

// mtrVoiceSample extracts one (rttMs, jitterMs, lossPct) sample from
// an MTR payload's final responding hop. Returns ok=false when the
// trace is empty, unparseable, or no hop responded.
func mtrVoiceSample(payloadRaw string) (rtt, jitter, loss float64, ok bool) {
	var payload mtrPayload
	if err := json.Unmarshal([]byte(payloadRaw), &payload); err != nil {
		return 0, 0, 0, false
	}
	hops := payload.Report.Hops
	for i := len(hops) - 1; i >= 0; i-- {
		h := hops[i]
		if len(h.Hosts) == 0 || h.Hosts[0].IP == "" || h.Hosts[0].IP == "*" {
			continue
		}
		rtt = parseFloat(h.Avg)
		if rtt <= 0 {
			continue // hop responded with no timing — keep walking back
		}
		return rtt, parseFloat(h.StdDev), parseFloat(h.LossPct), true
	}
	return 0, 0, 0, false
}

// fetchFallbackVoiceMetrics tries the non-TrafficSim sources in
// preference order: PING, then MTR. Used when a probe/target has no
// TRAFFICSIM data — per the data-source policy, AGENT/TrafficSim
// always wins and derived metrics only fill gaps.
func fetchFallbackVoiceMetrics(ctx context.Context, ch *sql.DB, agentIDs []uint, probeID uint, from, to time.Time) (*VoicePathMetrics, error) {
	metrics, err := fetchPingVoiceMetrics(ctx, ch, agentIDs, probeID, from, to)
	if err == nil && metrics != nil && metrics.SampleCount > 0 {
		return metrics, nil
	}
	return fetchMtrVoiceMetrics(ctx, ch, agentIDs, probeID, from, to)
}

// fetchVoiceMetricsWithFallback is the per-direction fetch used by the
// voice engine: TrafficSim first, then the PING/MTR-derived paths.
// Returns nil when no source has samples.
func fetchVoiceMetricsWithFallback(ctx context.Context, ch *sql.DB, agentIDs []uint, probeID uint, from, to time.Time) *VoicePathMetrics {
	m, err := fetchVoicePathMetrics(ctx, ch, agentIDs, probeID, from, to)
	if err == nil && m != nil && m.SampleCount > 0 {
		return m
	}
	m, err = fetchFallbackVoiceMetrics(ctx, ch, agentIDs, probeID, from, to)
	if err == nil && m != nil && m.SampleCount > 0 {
		return m
	}
	return nil
}

// fillVoiceBaselines fetches baseline metrics for any probe present in
// `current` but missing from `baselines`. Tries the TrafficSim rollup
// first, then the PING/MTR-derived paths, mirroring the fetch order
// used for the current-window metrics, so the baseline compares like
// with like. The baseline window is [baselineFrom, baselineTo) — it
// must end where the analysis window starts, or the comparison
// partially compares the window with itself.
//
// Fetches run concurrently (bounded); results are merged after.
func fillVoiceBaselines(ctx context.Context, ch *sql.DB, baselines map[uint]*VoicePathMetrics, current map[uint]*VoicePathMetrics, baselineFrom, baselineTo time.Time) {
	type job struct {
		probeID uint
		agentID uint
	}
	var jobs []job
	for probeID, m := range current {
		if m == nil {
			continue
		}
		if _, ok := baselines[probeID]; ok {
			continue
		}
		jobs = append(jobs, job{probeID, m.SourceAgentID})
	}
	results := make([]*VoicePathMetrics, len(jobs))
	runBounded(ctx, len(jobs), voiceFetchConcurrency, func(i int) {
		results[i] = fetchVoiceMetricsWithFallback(ctx, ch, []uint{jobs[i].agentID}, jobs[i].probeID, baselineFrom, baselineTo)
	})
	for i, j := range jobs {
		if results[i] != nil {
			baselines[j.probeID] = results[i]
		}
	}
}

// voiceTimeFilter renders the created_at window predicate. A zero `to`
// leaves the upper bound open.
func voiceTimeFilter(from, to time.Time) string {
	if to.IsZero() {
		return "created_at >= " + chQuoteTime(from)
	}
	return fmt.Sprintf("created_at >= %s AND created_at < %s", chQuoteTime(from), chQuoteTime(to))
}

// logVoiceFetchErr reports a failed voice-metrics fetch. The voice engine
// treats a failed fetch like "no data", so without this a ClickHouse error
// silently turns into an emptier report.
func logVoiceFetchErr(kind string, probeID uint, err error) {
	log.WithError(err).Warnf("[voice] %s metrics fetch failed (probe=%d)", kind, probeID)
}
