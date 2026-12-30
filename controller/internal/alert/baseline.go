package alert

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"
)

type BaselineStats struct {
	ProbeID    uint      `json:"probe_id"`
	Metric     Metric    `json:"metric"`
	WindowDays int       `json:"window_days"`
	Mean       float64   `json:"mean"`
	StdDev     float64   `json:"std_dev"`
	P50        float64   `json:"p50"`
	P90        float64   `json:"p90"`
	P95        float64   `json:"p95"`
	P99        float64   `json:"p99"`
	Min        float64   `json:"min"`
	Max        float64   `json:"max"`
	Count      int64     `json:"count"`
	ComputedAt time.Time `json:"computed_at"`
}

type probeTypeResult struct {
	Type string
}

func GetProbeType(ctx context.Context, db *sql.DB, probeID uint) (string, error) {
	var result probeTypeResult
	err := db.QueryRowContext(ctx, "SELECT type FROM probes WHERE id = $1", probeID).Scan(&result.Type)
	return result.Type, err
}

func chQuoteTime(t time.Time) string {
	return fmt.Sprintf("'%s'", t.UTC().Format("2006-01-02 15:04:05"))
}

func computePercentiles(vals []float64, percentiles []float64) map[float64]float64 {
	if len(vals) == 0 {
		return nil
	}
	sorted := make([]float64, len(vals))
	copy(sorted, vals)
	sort.Float64s(sorted)

	results := make(map[float64]float64)
	for _, p := range percentiles {
		idx := int(math.Ceil(p/100.0*float64(len(sorted)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(sorted) {
			idx = len(sorted) - 1
		}
		results[p] = sorted[idx]
	}
	return results
}

func computeStats(vals []float64) (mean, stdDev, min, max float64, count int64) {
	if len(vals) == 0 {
		return 0, 0, 0, 0, 0
	}
	var sum, sumSq float64
	min = vals[0]
	max = vals[0]
	for _, v := range vals {
		sum += v
		sumSq += v * v
		if v < min {
			min = v
		}
		if v > max {
			max = v
		}
	}
	count = int64(len(vals))
	mean = sum / float64(count)
	if count > 1 {
		variance := (sumSq / float64(count)) - (mean * mean)
		if variance < 0 {
			variance = 0
		}
		stdDev = math.Sqrt(variance)
	}
	return mean, stdDev, min, max, count
}

// GetProbeBaseline computes baseline statistics for a probe's metric over
// the window. An AGENT probe stores several result types under one probe ID,
// so pass the type when it is known; without it the type of an arbitrary
// stored row is used.
func GetProbeBaseline(ctx context.Context, ch *sql.DB, probeID uint, metric Metric, windowDays int, resultType ...string) (*BaselineStats, error) {
	if windowDays <= 0 {
		windowDays = 7
	}
	from := time.Now().UTC().Add(-time.Duration(windowDays) * 24 * time.Hour)

	var probeType string
	if len(resultType) > 0 {
		probeType = resultType[0]
	}
	if probeType == "" {
		row := ch.QueryRowContext(ctx, `SELECT type FROM probe_data WHERE probe_id = $1 LIMIT 1`, probeID)
		if err := row.Scan(&probeType); err != nil {
			return nil, fmt.Errorf("failed to determine probe type: %w", err)
		}
	}

	var vals []float64
	switch probeType {
	case "PING":
		vals = fetchStandardMetric(ctx, ch, probeID, "PING", metric, from)
	case "DNS":
		vals = fetchDnsMetric(ctx, ch, probeID, metric, from)
	case "HTTP":
		vals = fetchHttpMetric(ctx, ch, probeID, metric, from)
	case "TLS":
		vals = fetchTlsMetric(ctx, ch, probeID, metric, from)
	case "SNMP":
		vals = fetchSnmpMetric(ctx, ch, probeID, metric, from)
	case "TRAFFICSIM":
		vals = fetchStandardMetric(ctx, ch, probeID, "TRAFFICSIM", metric, from)
	case "MTR":
		vals = fetchMtrMetric(ctx, ch, probeID, metric, from)
	case "SYSINFO":
		vals = fetchSysinfoMetric(ctx, ch, probeID, metric, from)
	default:
		return nil, fmt.Errorf("unsupported probe type for baseline: %s", probeType)
	}

	mean, stdDev, min, max, count := computeStats(vals)
	pcts := computePercentiles(vals, []float64{50, 90, 95, 99})

	stats := &BaselineStats{
		ProbeID:    probeID,
		Metric:     metric,
		WindowDays: windowDays,
		Mean:       mean,
		StdDev:     stdDev,
		P50:        getOrZero(pcts, 50),
		P90:        getOrZero(pcts, 90),
		P95:        getOrZero(pcts, 95),
		P99:        getOrZero(pcts, 99),
		Min:        min,
		Max:        max,
		Count:      count,
		ComputedAt: time.Now().UTC(),
	}

	return stats, nil
}

func getOrZero(pcts map[float64]float64, p float64) float64 {
	if v, ok := pcts[p]; ok {
		return v
	}
	return 0
}

type dnsPayload struct {
	QueryTimeMs  float64 `json:"query_time_ms"`
	ResponseCode string  `json:"response_code"`
}

func fetchDnsMetric(ctx context.Context, ch *sql.DB, probeID uint, metric Metric, from time.Time) []float64 {
	q := fmt.Sprintf(`
		SELECT payload_raw
		FROM probe_data
		WHERE probe_id = %d
		  AND type = 'DNS'
		  AND created_at >= %s
		LIMIT 10000`, probeID, chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var vals []float64
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var p dnsPayload
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			continue
		}
		switch metric {
		case MetricDNSQueryTime:
			if p.QueryTimeMs > 0 {
				vals = append(vals, p.QueryTimeMs)
			}
		}
	}
	return vals
}

type httpPayload struct {
	DNSLookupMs    float64 `json:"dns_lookup_ms"`
	TCPConnectMs   float64 `json:"tcp_connect_ms"`
	TLSHandshakeMs float64 `json:"tls_handshake_ms"`
	FirstByteMs    float64 `json:"first_byte_ms"`
	TotalMs        float64 `json:"total_ms"`
	StatusCode     int     `json:"status_code"`
}

func fetchHttpMetric(ctx context.Context, ch *sql.DB, probeID uint, metric Metric, from time.Time) []float64 {
	q := fmt.Sprintf(`
		SELECT payload_raw
		FROM probe_data
		WHERE probe_id = %d
		  AND type = 'HTTP'
		  AND created_at >= %s
		LIMIT 10000`, probeID, chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var vals []float64
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var p httpPayload
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			continue
		}
		switch metric {
		case MetricHTTPTTFB:
			if p.FirstByteMs > 0 {
				vals = append(vals, p.FirstByteMs)
			}
		case MetricHTTPTotalMs:
			if p.TotalMs > 0 {
				vals = append(vals, p.TotalMs)
			}
		}
	}
	return vals
}

type tlsPayload struct {
	DaysUntilExpiry int  `json:"days_until_expiry"`
	IsExpired       bool `json:"is_expired"`
	IsExpiringSoon  bool `json:"is_expiring_soon"`
}

func fetchTlsMetric(ctx context.Context, ch *sql.DB, probeID uint, metric Metric, from time.Time) []float64 {
	q := fmt.Sprintf(`
		SELECT payload_raw
		FROM probe_data
		WHERE probe_id = %d
		  AND type = 'TLS'
		  AND created_at >= %s
		LIMIT 10000`, probeID, chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var vals []float64
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var p tlsPayload
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			continue
		}
		switch metric {
		case MetricTLSExpiryDays:
			vals = append(vals, float64(p.DaysUntilExpiry))
		}
	}
	return vals
}

type snmpPayload struct {
	QueryTimeMs float64 `json:"query_time_ms"`
	Error       string  `json:"error"`
}

func fetchSnmpMetric(ctx context.Context, ch *sql.DB, probeID uint, metric Metric, from time.Time) []float64 {
	q := fmt.Sprintf(`
		SELECT payload_raw
		FROM probe_data
		WHERE probe_id = %d
		  AND type = 'SNMP'
		  AND created_at >= %s
		LIMIT 10000`, probeID, chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var vals []float64
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var p snmpPayload
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			continue
		}
		switch metric {
		case MetricSNMPResponseMs:
			if p.QueryTimeMs > 0 && p.Error == "" {
				vals = append(vals, p.QueryTimeMs)
			}
		}
	}
	return vals
}

type trafficPayload struct {
	AverageRTT float64 `json:"averageRTT"`
}

type mtrHop struct {
	Avg string `json:"avg"`
}

type mtrReport struct {
	Hops []mtrHop `json:"hops"`
}

type mtrPayload struct {
	Report mtrReport `json:"report"`
}

func fetchMtrMetric(ctx context.Context, ch *sql.DB, probeID uint, metric Metric, from time.Time) []float64 {
	q := fmt.Sprintf(`
		SELECT payload_raw
		FROM probe_data
		WHERE probe_id = %d
		  AND type = 'MTR'
		  AND created_at >= %s
		LIMIT 5000`, probeID, chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var vals []float64
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var p mtrPayload
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			continue
		}
		if len(p.Report.Hops) == 0 {
			continue
		}
		lastHop := p.Report.Hops[len(p.Report.Hops)-1]
		latencyMs := parseMtrLatency(lastHop.Avg)
		if latencyMs > 0 {
			vals = append(vals, latencyMs)
		}
	}
	return vals
}

func parseMtrLatency(avg string) float64 {
	if avg == "" || avg == "*" {
		return 0
	}
	var val float64
	_, err := fmt.Sscanf(avg, "%fms", &val)
	if err != nil {
		_, err = fmt.Sscanf(avg, "%f", &val)
	}
	return val
}

type sysinfoPayload struct {
	CPUUsage float64 `json:"cpu_usage"`
}

func fetchSysinfoMetric(ctx context.Context, ch *sql.DB, probeID uint, metric Metric, from time.Time) []float64 {
	q := fmt.Sprintf(`
		SELECT payload_raw
		FROM probe_data
		WHERE probe_id = %d
		  AND type = 'SYSINFO'
		  AND created_at >= %s
		LIMIT 10000`, probeID, chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var vals []float64
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var p sysinfoPayload
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			continue
		}
		switch metric {
		case MetricCpuUsage:
			if p.CPUUsage > 0 {
				vals = append(vals, p.CPUUsage)
			}
		}
	}
	return vals
}

// fetchStandardMetric reads a PING or TRAFFICSIM metric with the same field
// mapping the live evaluation uses, so a baseline and the value compared
// against it are always the same quantity in the same unit.
func fetchStandardMetric(ctx context.Context, ch *sql.DB, probeID uint, probeType string, metric Metric, from time.Time) []float64 {
	q := fmt.Sprintf(`
		SELECT payload_raw
		FROM probe_data
		WHERE type = '%s'
		  AND probe_id = %d
		  AND created_at >= %s
		ORDER BY created_at DESC
		LIMIT 20000`, probeType, probeID, chQuoteTime(from))

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var vals []float64
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			continue
		}
		if v := standardMetricValue(payload, metric, probeType); v != nil {
			vals = append(vals, *v)
		}
	}
	return vals
}

// baselineMinSamples is how many results a baseline needs before a limit is
// derived from it. Below that the rule's fixed threshold applies.
const baselineMinSamples = 30

// baselineCacheTTL: a 7-day baseline does not move in fifteen minutes, and
// recomputing it for every result means reading thousands of rows a minute
// for each rule and probe.
const baselineCacheTTL = 15 * time.Minute

type baselineCacheKey struct {
	probe  uint
	kind   string
	metric Metric
	days   int
}

type baselineCacheEntry struct {
	stats *BaselineStats
	at    time.Time
}

var (
	baselineCacheMu sync.Mutex
	baselineCache   = map[baselineCacheKey]baselineCacheEntry{}
)

func cachedBaseline(ctx context.Context, ch *sql.DB, probeID uint, probeType string, metric Metric, days int) (*BaselineStats, error) {
	k := baselineCacheKey{probeID, probeType, metric, days}
	baselineCacheMu.Lock()
	e, ok := baselineCache[k]
	baselineCacheMu.Unlock()
	if ok && time.Since(e.at) < baselineCacheTTL {
		return e.stats, nil
	}
	stats, err := GetProbeBaseline(ctx, ch, probeID, metric, days, probeType)
	if err != nil {
		return nil, err
	}
	baselineCacheMu.Lock()
	if len(baselineCache) > 20000 {
		baselineCache = map[baselineCacheKey]baselineCacheEntry{}
	}
	baselineCache[k] = baselineCacheEntry{stats, time.Now()}
	baselineCacheMu.Unlock()
	return stats, nil
}

// effectiveThreshold returns the limit to compare a result against. For a
// static rule that is the rule's threshold. For a baseline rule it is derived
// from the probe's own history, and returned a second time as applied so the
// alert can record the limit that was actually used.
func effectiveThreshold(ctx context.Context, ch *sql.DB, rule *AlertRule, pctx ProbeContext) (threshold float64, applied *float64) {
	if rule.ThresholdType == "" || rule.ThresholdType == ThresholdTypeStatic || ch == nil {
		return rule.Threshold, nil
	}
	stats, err := cachedBaseline(ctx, ch, pctx.ProbeID, pctx.ProbeType, rule.Metric, rule.BaselineWindowDays)
	if err != nil || stats == nil || stats.Count < baselineMinSamples {
		return rule.Threshold, nil
	}
	t := ComputeDynamicThreshold(stats, rule)
	// A percentile of a flat history equals the history: p95 of "always 0%
	// loss" is 0, which any loss at all would exceed. Keep a margin.
	margin := baselineMargin(rule.Metric, stats.Mean)
	if rule.Operator == OperatorLT || rule.Operator == OperatorLTE {
		t = math.Min(t, stats.Mean-margin)
	} else {
		t = math.Max(t, stats.Mean+margin)
	}
	return t, &t
}

// baselineMargin is the least a result must differ from the baseline mean to
// count as abnormal. A very steady path has a standard deviation near zero,
// and without a floor a 0.3 ms wobble on a 10 ms path would be "3 sigma".
func baselineMargin(m Metric, mean float64) float64 {
	rel := 0.2 * math.Abs(mean)
	var abs float64
	switch m {
	case MetricPacketLoss, MetricEndHopLoss, MetricWorstHopLoss:
		abs = 1 // percentage points
	case MetricMOS:
		return math.Max(0.2, 0.05*math.Abs(mean))
	case MetricJitter:
		abs = 2 // ms
	default:
		abs = 5 // ms
	}
	return math.Max(rel, abs)
}

func ComputeDynamicThreshold(stats *BaselineStats, rule *AlertRule) float64 {
	switch rule.ThresholdType {
	case ThresholdTypeDynamicStddev:
		multiplier := rule.StddevMultiplier
		if rule.Severity == SeverityCritical && rule.StddevMultiplierCrit > 0 {
			multiplier = rule.StddevMultiplierCrit
		}
		if multiplier <= 0 {
			multiplier = 2
		}
		spread := math.Max(stats.StdDev*multiplier, baselineMargin(rule.Metric, stats.Mean))
		// "Below" rules (call quality) are abnormal on the low side.
		if rule.Operator == OperatorLT || rule.Operator == OperatorLTE {
			return stats.Mean - spread
		}
		return stats.Mean + spread

	case ThresholdTypeDynamicPercentile:
		percentile := rule.Percentile
		if percentile <= 0 {
			percentile = 95
		}
		switch percentile {
		case 50:
			return stats.P50
		case 90:
			return stats.P90
		case 95:
			return stats.P95
		case 99:
			return stats.P99
		default:
			return stats.P95
		}

	default:
		return rule.Threshold
	}
}
