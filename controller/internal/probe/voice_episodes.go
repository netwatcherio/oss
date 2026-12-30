package probe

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

// Incident detection for the voice report.
//
// The window rollup in voice_fetch.go averages a whole report window into
// one number per direction, so an hour of 30% loss inside a 7-day window
// reads as 0.2% and a path that stopped reporting yesterday still shows
// last week's healthy average. This file walks the same window in time
// buckets and reports what happened inside it: when a direction went
// silent, and when loss, jitter or latency crossed the thresholds.

// voiceProbesForAgent lists the agent's enabled voice-relevant probes
// straight from the database.
//
// The report used to take the runtime list from ListForAgent, which
// expands AGENT probes for a live agent and drops any probe whose target
// has no recent public address. A report is historical: a target that is
// offline right now is the case the report most needs to show, so the
// probe list must not depend on the target being reachable.
//
// An AGENT probe is returned twice, as a TRAFFICSIM entry and as an MTR
// entry sharing its ID, mirroring how its results are stored: simulated
// traffic when the target runs a server, with PING and MTR as fallbacks.
func voiceProbesForAgent(ctx context.Context, db *gorm.DB, agentID uint) (trafficSim, derived []Probe, err error) {
	var rows []Probe
	if err := db.WithContext(ctx).
		Preload("Targets", "deleted_at IS NULL").
		Where("agent_id = ? AND enabled = ? AND deleted_at IS NULL", agentID, true).
		Order("id DESC").
		Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	for _, p := range rows {
		if p.ID == 0 {
			continue
		}
		switch p.Type {
		case TypeTrafficSim:
			if p.Server {
				continue // the listening side originates nothing
			}
			trafficSim = append(trafficSim, p)
		case TypePing, TypeMTR:
			derived = append(derived, p)
		case TypeAgent:
			for _, t := range p.Targets {
				if t.AgentID == nil || *t.AgentID == 0 || *t.AgentID == agentID {
					continue
				}
				ts, mtr := p, p
				ts.Type, mtr.Type = TypeTrafficSim, TypeMTR
				ts.Targets, mtr.Targets = []Target{t}, []Target{t}
				trafficSim = append(trafficSim, ts)
				derived = append(derived, mtr)
			}
		}
	}
	return trafficSim, derived, nil
}

// voiceSeriesPoint is one time bucket of one direction of one probe.
type voiceSeriesPoint struct {
	T         time.Time
	Samples   int
	LossPct   float64
	LatencyMs float64 // one-way estimate
	JitterMs  float64
	Mos       float64
}

// voiceSeriesKey identifies one direction: the probe and the agent that
// reported the rows.
type voiceSeriesKey struct {
	ProbeID  uint
	Reporter uint
}

// voiceDirectionSeries is the bucketed history of one direction.
type voiceDirectionSeries struct {
	Source string // TRAFFICSIM, PING or MTR: where the points came from
	Points []voiceSeriesPoint
}

// voiceEpisodeBucketMinutes picks the bucket size for a report window:
// fine enough to place an event, coarse enough to keep a 30-day report to
// a few hundred rows per direction.
func voiceEpisodeBucketMinutes(from, to time.Time) int {
	switch d := to.Sub(from); {
	case d <= 26*time.Hour:
		return 5
	case d <= 8*24*time.Hour:
		return 15
	default:
		return 60
	}
}

// fetchVoiceDirectionSeries reads the bucketed history for every direction
// of the given probes in one query. Each direction keeps the best source
// that has rows: simulated traffic, then PING, then MTR. MTR rows only
// say that the direction reported, they carry no per-bucket metrics here.
func fetchVoiceDirectionSeries(ctx context.Context, ch *sql.DB, probeIDs []uint, from, to time.Time, bucketMinutes int) map[voiceSeriesKey]*voiceDirectionSeries {
	out := make(map[voiceSeriesKey]*voiceDirectionSeries)
	if ch == nil || len(probeIDs) == 0 {
		return out
	}
	q := fmt.Sprintf(`
SELECT
    type,
    probe_id,
    agent_id,
    toStartOfInterval(created_at, INTERVAL %d MINUTE) AS bucket,
    count() AS n,
    sum(JSONExtractUInt(payload_raw, 'lostPackets'))  AS ts_lost,
    sum(JSONExtractUInt(payload_raw, 'totalPackets')) AS ts_total,
    avg(JSONExtractFloat(payload_raw, 'lossPercentage')) AS ts_loss,
    avgIf(JSONExtractFloat(payload_raw, 'averageRTT'), JSONExtractFloat(payload_raw, 'averageRTT') > 0 AND JSONExtractFloat(payload_raw, 'averageRTT') < %[4]d) AS ts_rtt,
    avgIf(JSONExtractFloat(payload_raw, 'jitterAvg'), JSONExtractFloat(payload_raw, 'jitterAvg') < %[4]d)      AS ts_jit,
    avg(JSONExtractFloat(payload_raw, 'packet_loss'))    AS p_loss,
    avgIf(JSONExtractFloat(payload_raw, 'avg_rtt'), JSONExtractFloat(payload_raw, 'avg_rtt') > 0 AND JSONExtractFloat(payload_raw, 'avg_rtt') < %[4]d * 1000000) / 1000000 AS p_rtt,
    avgIf(JSONExtractFloat(payload_raw, 'std_dev_rtt'), JSONExtractFloat(payload_raw, 'std_dev_rtt') < %[4]d * 1000000) / 1000000 AS p_jit
FROM probe_data
WHERE type IN ('TRAFFICSIM', 'PING', 'MTR')
  AND probe_id IN (%[2]s)
  AND %[3]s
GROUP BY type, probe_id, agent_id, bucket
ORDER BY bucket ASC
`, bucketMinutes, agentIDInList(probeIDs), voiceTimeFilter(from, to), voiceMaxPlausibleMs)

	rows, err := ch.QueryContext(ctx, q)
	if err != nil {
		log.WithError(err).Warn("[voice] incident series query failed")
		return out
	}
	defer rows.Close()

	rank := map[string]int{"TRAFFICSIM": 3, "PING": 2, "MTR": 1}
	for rows.Next() {
		var (
			kind              string
			probeID, reporter uint64
			bucket            time.Time
			n, tsLost, tsTot  uint64
			tsLoss, tsRtt     float64
			tsJit, pLoss      float64
			pRtt, pJit        float64
		)
		if err := rows.Scan(&kind, &probeID, &reporter, &bucket, &n, &tsLost, &tsTot, &tsLoss, &tsRtt, &tsJit, &pLoss, &pRtt, &pJit); err != nil {
			continue
		}
		key := voiceSeriesKey{ProbeID: uint(probeID), Reporter: uint(reporter)}
		s := out[key]
		switch {
		case s == nil:
			s = &voiceDirectionSeries{Source: kind}
			out[key] = s
		case rank[kind] > rank[s.Source]:
			s.Source, s.Points = kind, nil // a better source replaces the weaker one
		case rank[kind] < rank[s.Source]:
			continue
		}
		pt := voiceSeriesPoint{T: bucket.UTC(), Samples: int(n)}
		switch kind {
		case "TRAFFICSIM":
			pt.LossPct = sanitizeFloat(tsLoss)
			if tsTot > 0 {
				pt.LossPct = float64(tsLost) / float64(tsTot) * 100
			}
			pt.LatencyMs = sanitizeFloat(tsRtt) / 2
			pt.JitterMs = sanitizeFloat(tsJit)
		case "PING":
			pt.LossPct = sanitizeFloat(pLoss)
			pt.LatencyMs = sanitizeFloat(pRtt) / 2
			pt.JitterMs = sanitizeFloat(pJit)
		}
		if kind != "MTR" {
			pt.Mos = computeMos(pt.LatencyMs, pt.LossPct, pt.JitterMs)
		}
		s.Points = append(s.Points, pt)
	}
	if err := rows.Err(); err != nil {
		log.WithError(err).Warn("[voice] incident series read failed")
	}
	return out
}

// Episode kinds, also used as the issue category.
// voiceMaxPlausibleMs bounds a believable round-trip or jitter figure. A
// probe that slept mid-measurement (a suspended laptop, a paused VM) reports
// delays of tens of seconds; averaged in, one such sample turns a clean
// bucket into a "latency incident". A result with no replies reports 0, which
// is no measurement either. Both are left out of the average.
const voiceMaxPlausibleMs = 10000

const (
	EpisodeOutage  = "outage"
	EpisodeLoss    = "loss_episode"
	EpisodeJitter  = "jitter_episode"
	EpisodeLatency = "latency_episode"
)

// VoiceEpisode is one stretch of time in which a direction was silent or
// over a threshold.
type VoiceEpisode struct {
	Kind     string    `json:"kind"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Ongoing  bool      `json:"ongoing"`
	Peak     float64   `json:"peak,omitempty"`
	Avg      float64   `json:"avg,omitempty"`
	Buckets  int       `json:"buckets"`
	Severity string    `json:"severity"`
	// Cause is what the evidence says was behind it (see voice_causes.go).
	// Empty when nothing supports one.
	Cause string `json:"cause,omitempty"`
}

// Duration is how long the episode lasted.
func (e VoiceEpisode) Duration() time.Duration { return e.End.Sub(e.Start) }

// detectVoiceEpisodes finds the episodes in one direction's history.
//
// `to` is the end of the report window. A bucket still being filled is
// not judged, and silence only counts from the direction's first sample
// in the window, so a probe created mid-window is not reported as down
// before it existed.
func detectVoiceEpisodes(s *voiceDirectionSeries, to time.Time, bucketMinutes int, t VoiceThresholds) (episodes []VoiceEpisode, coveragePct float64) {
	if s == nil || len(s.Points) == 0 || bucketMinutes <= 0 {
		return nil, 0
	}
	bucket := time.Duration(bucketMinutes) * time.Minute
	first := s.Points[0].T
	// Last bucket that has fully elapsed.
	last := to.UTC().Truncate(bucket).Add(-bucket)
	if last.Before(first) {
		return nil, 100
	}
	n := int(last.Sub(first)/bucket) + 1
	dense := make([]*voiceSeriesPoint, n)
	for i := range s.Points {
		p := &s.Points[i]
		idx := int(p.T.Sub(first) / bucket)
		if idx >= 0 && idx < n {
			dense[idx] = p
		}
	}
	filled := 0
	for _, p := range dense {
		if p != nil {
			filled++
		}
	}
	coveragePct = float64(filled) / float64(n) * 100

	at := func(i int) time.Time { return first.Add(time.Duration(i) * bucket) }

	// Silence: a run of empty buckets. MTR reports every five minutes, so
	// at fine bucket sizes it needs a longer run before it means anything.
	minGap := 2
	if s.Source == "MTR" && bucketMinutes < 15 {
		minGap = 4
	}
	for i := 0; i < n; {
		if dense[i] != nil {
			i++
			continue
		}
		j := i
		for j < n && dense[j] == nil {
			j++
		}
		if j-i >= minGap {
			ep := VoiceEpisode{Kind: EpisodeOutage, Start: at(i), End: at(j), Buckets: j - i, Ongoing: j == n, Severity: "warning"}
			if ep.Ongoing {
				ep.End = to.UTC()
				ep.Severity = "critical"
			} else if ep.Duration() >= time.Hour {
				ep.Severity = "critical"
			}
			episodes = append(episodes, ep)
		}
		i = j
	}
	if s.Source == "MTR" {
		return episodes, coveragePct // MTR points carry no metrics
	}

	// Latency is judged against the direction's own normal, since a long
	// path is not a fault. The other two use the voice thresholds.
	var lats []float64
	for _, p := range dense {
		if p != nil && p.LatencyMs > 0 {
			lats = append(lats, p.LatencyMs)
		}
	}
	normalLat := median(lats)
	latLimit := normalLat * 1.5
	if normalLat+30 > latLimit {
		latLimit = normalLat + 30
	}

	type rule struct {
		kind       string
		value      func(*voiceSeriesPoint) float64
		warn, crit float64
		enabled    bool
	}
	rules := []rule{
		{EpisodeLoss, func(p *voiceSeriesPoint) float64 { return p.LossPct }, t.WarningLossPct, t.CriticalLossPct, t.WarningLossPct > 0},
		{EpisodeJitter, func(p *voiceSeriesPoint) float64 { return p.JitterMs }, t.WarningJitterMs, t.CriticalJitterMs, t.WarningJitterMs > 0},
		{EpisodeLatency, func(p *voiceSeriesPoint) float64 { return p.LatencyMs }, latLimit, 150, normalLat > 0 && len(lats) >= 6},
	}
	for _, r := range rules {
		if !r.enabled {
			continue
		}
		for i := 0; i < n; {
			if dense[i] == nil || r.value(dense[i]) < r.warn {
				i++
				continue
			}
			// Extend the run; one clean or empty bucket in the middle does
			// not split an episode.
			j, end := i, i
			var sum, peak float64
			cnt := 0
			for j < n {
				if dense[j] != nil && r.value(dense[j]) >= r.warn {
					v := r.value(dense[j])
					sum += v
					cnt++
					if v > peak {
						peak = v
					}
					end = j
					j++
					continue
				}
				if j+1 < n && dense[j+1] != nil && r.value(dense[j+1]) >= r.warn {
					j++
					continue
				}
				break
			}
			ep := VoiceEpisode{
				Kind: r.kind, Start: at(i), End: at(end + 1), Buckets: cnt,
				Peak: peak, Avg: sum / float64(cnt), Ongoing: end >= n-1,
			}
			switch {
			case r.crit > r.warn && peak >= r.crit && cnt >= 2:
				ep.Severity = "critical"
			case r.crit > r.warn && ep.Avg >= r.crit:
				ep.Severity = "critical"
			case cnt >= 2 || (r.crit > r.warn && peak >= r.crit):
				ep.Severity = "warning"
			default:
				ep.Severity = "info" // a single bucket just over the line
			}
			episodes = append(episodes, ep)
			i = end + 1
		}
	}
	sort.SliceStable(episodes, func(a, b int) bool { return episodes[a].Start.Before(episodes[b].Start) })
	return episodes, coveragePct
}

// episodeIssues rolls one direction's episodes up into report issues: one
// per kind, so a flapping path reads as "4 loss episodes" rather than
// four separate findings.
func episodeIssues(episodes []VoiceEpisode, probeID, reporterID uint, dir VoicePathDirection, pathLabel string, totalBuckets int) []VoiceQualityIssue {
	if len(episodes) == 0 {
		return nil
	}
	byKind := make(map[string][]VoiceEpisode)
	var order []string
	for _, e := range episodes {
		if _, ok := byKind[e.Kind]; !ok {
			order = append(order, e.Kind)
		}
		byKind[e.Kind] = append(byKind[e.Kind], e)
	}
	var out []VoiceQualityIssue
	for _, kind := range order {
		eps := byKind[kind]
		// A lone single-bucket blip is not worth a finding.
		if len(eps) == 1 && eps[0].Severity == "info" {
			continue
		}
		issue := VoiceQualityIssue{
			ID:              fmt.Sprintf("%s-%s-%d", kind, dir, probeID),
			Category:        kind,
			AffectedPath:    dir,
			TargetAgentName: pathLabel,
			FirstDetected:   eps[0].Start,
			LastDetected:    eps[len(eps)-1].End,
			TotalBuckets:    totalBuckets,
			Episodes:        eps,
			Severity:        "info",
			TimePattern:     "unknown",
			ProbeID:         probeID,
			ReporterAgentID: reporterID,
			Cause:           dominantCause(eps),
		}
		issue.CauseLabel = CauseLabel(issue.Cause)
		var total time.Duration
		var peak float64
		longest := eps[0]
		for _, e := range eps {
			total += e.Duration()
			issue.DurationBuckets += e.Buckets
			if e.Peak > peak {
				peak = e.Peak
			}
			if e.Duration() > longest.Duration() {
				longest = e
			}
			if severityOrder(e.Severity) > severityOrder(issue.Severity) {
				issue.Severity = e.Severity
			}
			if e.Ongoing {
				issue.Ongoing = true
			}
		}
		count := "1 time"
		if len(eps) > 1 {
			count = fmt.Sprintf("%d times", len(eps))
		}
		switch kind {
		case EpisodeOutage:
			if issue.Ongoing {
				cur := eps[len(eps)-1]
				issue.Title = fmt.Sprintf("%s has not reported for %s", pathLabel, humanDuration(cur.Duration()))
				if len(eps) > 1 {
					issue.Title += fmt.Sprintf(" (%d earlier gaps)", len(eps)-1)
				}
			} else {
				issue.Title = fmt.Sprintf("%s stopped reporting %s, %s in total", pathLabel, count, humanDuration(total))
			}
			issue.SuspectedCause = "No results arrived for this direction. The reporting agent was offline, lost its connection to the controller, or could not reach the far end."
			issue.Recommendations = []string{
				"Check whether the reporting agent was online during the gap.",
				"Compare with the other direction: if both went quiet together the far end or the link was down.",
			}
		case EpisodeLoss:
			issue.Title = fmt.Sprintf("%s lost packets %s, peaking at %.1f%%", pathLabel, count, peak)
			issue.SuspectedCause = "Loss came in distinct stretches rather than spread evenly, which points at congestion or a flapping link rather than a steady fault."
			if peak >= 99.5 {
				issue.SuspectedCause = "At the worst every packet was lost: the far end was unreachable for that stretch, not merely degraded. The agent kept running, so the break was on the path or at the target."
			}
			issue.Recommendations = []string{"Line the times up with the traceroute for this path to find the hop that dropped packets."}
		case EpisodeJitter:
			issue.Title = fmt.Sprintf("%s had high jitter %s, peaking at %.0f ms", pathLabel, count, peak)
			issue.SuspectedCause = "Packet timing became uneven for a stretch, typical of a congested or queueing link."
			issue.Recommendations = []string{"Check whether the times match busy hours on the link, and whether voice traffic is prioritised."}
		case EpisodeLatency:
			issue.Title = fmt.Sprintf("%s was slower than its normal %s, peaking at %.0f ms one way", pathLabel, count, peak)
			issue.SuspectedCause = "Delay rose well above this path's usual level, typical of a route change or congestion."
			issue.Recommendations = []string{"Compare the traceroute before and during the slow period for a changed route."}
		}
		if why := causeExplanation(issue.Cause, kind); why != "" {
			issue.SuspectedCause = why
		}
		switch issue.Cause {
		case CauseAgentOffline:
			issue.Recommendations = []string{"Check the reporting agent's host and its connection to the controller for these times. The path itself needs no attention unless other evidence says so."}
		case CauseFarEndOffline:
			issue.Recommendations = []string{"Check the far-end agent's host for these times: power, reboots, or its own internet connection."}
		case CauseAgentSide:
			issue.Recommendations = []string{"Look at this agent's site first: its internet connection, router and local network. The destinations are unlikely to all be at fault at once."}
		case CausePathDown:
			issue.Recommendations = []string{"The agent was running, so look past it: a firewall or routing change on the path, the target itself, or the probe being paused."}
		}
		for i, e := range eps {
			if i == 5 {
				issue.Evidence = append(issue.Evidence, fmt.Sprintf("and %d more", len(eps)-5))
				break
			}
			issue.Evidence = append(issue.Evidence, describeEpisode(e))
		}
		out = append(out, issue)
	}
	return out
}

func describeEpisode(e VoiceEpisode) string {
	when := fmt.Sprintf("%s to %s UTC", e.Start.UTC().Format("Jan 2 15:04"), e.End.UTC().Format("15:04"))
	if e.Start.UTC().YearDay() != e.End.UTC().YearDay() {
		when = fmt.Sprintf("%s to %s UTC", e.Start.UTC().Format("Jan 2 15:04"), e.End.UTC().Format("Jan 2 15:04"))
	}
	if e.Ongoing {
		when = fmt.Sprintf("since %s UTC, still going", e.Start.UTC().Format("Jan 2 15:04"))
	}
	dur := humanDuration(e.Duration())
	switch e.Kind {
	case EpisodeOutage:
		return fmt.Sprintf("%s (%s): no results", when, dur)
	case EpisodeLoss:
		return fmt.Sprintf("%s (%s): peak %.1f%% loss, average %.1f%%", when, dur, e.Peak, e.Avg)
	case EpisodeJitter:
		return fmt.Sprintf("%s (%s): peak %.0f ms jitter, average %.0f ms", when, dur, e.Peak, e.Avg)
	default:
		return fmt.Sprintf("%s (%s): peak %.0f ms one way, average %.0f ms", when, dur, e.Peak, e.Avg)
	}
}

// humanDuration renders a duration as "45 min", "5h 10m" or "2d 3h".
func humanDuration(d time.Duration) string {
	if d < time.Minute {
		return "under a minute"
	}
	mins := int(d.Minutes() + 0.5)
	switch {
	case mins < 60:
		return fmt.Sprintf("%d min", mins)
	case mins < 24*60:
		if mins%60 == 0 {
			return fmt.Sprintf("%dh", mins/60)
		}
		return fmt.Sprintf("%dh %dm", mins/60, mins%60)
	default:
		return fmt.Sprintf("%dd %dh", mins/(24*60), (mins%(24*60))/60)
	}
}

func severityOrder(s string) int {
	switch s {
	case "critical":
		return 3
	case "warning":
		return 2
	case "info":
		return 1
	}
	return 0
}

// seriesBuckets converts a direction's points into the chart buckets the
// report already knows how to draw.
func seriesBuckets(s *voiceDirectionSeries) []VoiceBucket {
	if s == nil || s.Source == "MTR" {
		return nil
	}
	out := make([]VoiceBucket, 0, len(s.Points))
	for _, p := range s.Points {
		out = append(out, VoiceBucket{
			Timestamp: p.T.Format("2006-01-02T15:04:05Z"),
			Forward:   p.Mos,
			Return:    p.Mos,
			LatencyMs: p.LatencyMs,
			JitterMs:  p.JitterMs,
			LossPct:   p.LossPct,
		})
	}
	return out
}

// applyVoiceIncidents attaches incident findings, per-direction coverage
// and the bucketed history to each pair, and returns every incident found
// so the agent-level summary can lead with them.
func applyVoiceIncidents(ctx context.Context, db *gorm.DB, ch *sql.DB, pairs []VoicePairSummary, from, to time.Time, t VoiceThresholds) []VoiceQualityIssue {
	if len(pairs) == 0 {
		return nil
	}
	end := to
	if end.IsZero() {
		end = time.Now().UTC()
	}
	bucketMin := voiceEpisodeBucketMinutes(from, end)
	seen := make(map[uint]bool)
	var ids []uint
	for _, p := range pairs {
		for _, m := range []*VoicePathMetrics{p.Forward, p.Reverse} {
			if m != nil && m.ProbeID != 0 && !seen[m.ProbeID] {
				seen[m.ProbeID] = true
				ids = append(ids, m.ProbeID)
			}
		}
	}
	series := fetchVoiceDirectionSeries(ctx, ch, ids, from, to, bucketMin)
	if len(series) == 0 {
		return nil
	}
	eff := EffectiveThresholds(t)
	totalBuckets := int(end.Sub(from) / (time.Duration(bucketMin) * time.Minute))

	// Detect every direction's episodes first, then work out their causes
	// together: a cause often rests on what the other direction or the
	// agents themselves were doing at the time.
	detected := make(map[*VoicePathMetrics]*directionEpisodes)
	var dirs []*directionEpisodes
	agentSet := make(map[uint]bool)
	for i := range pairs {
		p := &pairs[i]
		var fwd, rev *directionEpisodes
		for _, m := range []*VoicePathMetrics{p.Forward, p.Reverse} {
			if m == nil {
				continue
			}
			s := series[voiceSeriesKey{ProbeID: m.ProbeID, Reporter: m.SourceAgentID}]
			if s == nil {
				continue
			}
			eps, coverage := detectVoiceEpisodes(s, end, bucketMin, eff)
			d := &directionEpisodes{episodes: eps, coverage: coverage, reporter: m.SourceAgentID, farEnd: m.TargetAgentID, measured: s.Source != "MTR"}
			detected[m] = d
			dirs = append(dirs, d)
			if m == p.Forward {
				fwd = d
			} else {
				rev = d
			}
			for _, e := range eps {
				if e.Kind == EpisodeOutage || (e.Kind == EpisodeLoss && e.Peak >= 99.5) {
					agentSet[m.SourceAgentID] = true
					if m.TargetAgentID != 0 {
						agentSet[m.TargetAgentID] = true
					}
				}
			}
		}
		if fwd != nil && rev != nil {
			fwd.other, rev.other = rev, fwd
		}
	}
	var agentIDs []uint
	for id := range agentSet {
		agentIDs = append(agentIDs, id)
	}
	labelEpisodeCauses(dirs, fetchAgentHeartbeats(ctx, db, ch, agentIDs, from, end))

	var all []VoiceQualityIssue
	// Silences grouped by the agent that should have reported them: when
	// one agent goes quiet on several paths at once the cause is that
	// agent, and the summary should say so once.
	type reporterGaps struct {
		name   string
		issues []VoiceQualityIssue
	}
	gapsByReporter := make(map[uint]*reporterGaps)
	pathsByReporter := make(map[uint]int)
	var reporterOrder []uint
	for i := range pairs {
		p := &pairs[i]
		trends := &VoiceTrends{BucketMinutes: bucketMin}
		for _, d := range []struct {
			m   *VoicePathMetrics
			dir VoicePathDirection
		}{{p.Forward, VoicePathForward}, {p.Reverse, VoicePathReturn}} {
			if d.m == nil {
				continue
			}
			s := series[voiceSeriesKey{ProbeID: d.m.ProbeID, Reporter: d.m.SourceAgentID}]
			det := detected[d.m]
			if s == nil || det == nil {
				continue
			}
			pathsByReporter[d.m.SourceAgentID]++
			eps := det.episodes
			cov := det.coverage
			d.m.CoveragePct = &cov
			label := fmt.Sprintf("%s → %s", strings.TrimSpace(d.m.SourceAgentName), strings.TrimSpace(d.m.TargetAgentName))
			issues := episodeIssues(eps, d.m.ProbeID, d.m.SourceAgentID, d.dir, label, totalBuckets)
			p.Issues = append(p.Issues, issues...)
			for _, is := range issues {
				if is.Category != EpisodeOutage {
					all = append(all, is)
					continue
				}
				g := gapsByReporter[d.m.SourceAgentID]
				if g == nil {
					g = &reporterGaps{name: strings.TrimSpace(d.m.SourceAgentName)}
					gapsByReporter[d.m.SourceAgentID] = g
					reporterOrder = append(reporterOrder, d.m.SourceAgentID)
				}
				g.issues = append(g.issues, is)
			}
			if d.dir == VoicePathForward {
				trends.Forward = seriesBuckets(s)
			} else {
				trends.Return = seriesBuckets(s)
			}
		}
		if len(trends.Forward) > 0 || len(trends.Return) > 0 {
			trends.Combined = mergeBuckets(trends.Forward, trends.Return)
			for _, is := range p.Issues {
				for _, e := range is.Episodes {
					trends.IssueBuckets = append(trends.IssueBuckets, e.Start.Format("2006-01-02T15:04:05Z"))
				}
			}
			p.Trends = trends
		}
	}
	for _, id := range reporterOrder {
		g := gapsByReporter[id]
		all = append(all, mergeReporterGaps(id, g.name, g.issues, pathsByReporter[id])...)
	}
	sortIncidents(all)
	return all
}

// mergeReporterGaps folds the silences of one reporting agent across
// several paths into a single finding. One path's silence passes through
// unchanged.
func mergeReporterGaps(reporterID uint, name string, gaps []VoiceQualityIssue, totalPaths int) []VoiceQualityIssue {
	if len(gaps) < 2 {
		return gaps
	}
	merged := VoiceQualityIssue{
		ID:              fmt.Sprintf("%s-agent-%d", EpisodeOutage, reporterID),
		Category:        EpisodeOutage,
		AffectedPath:    gaps[0].AffectedPath,
		TargetAgentName: name,
		Severity:        "info",
		TimePattern:     "unknown",
		TotalBuckets:    gaps[0].TotalBuckets,
		ReporterAgentID: reporterID,
		Cause:           CauseAgentLikelyOffline,
		SuspectedCause:  "Several paths reported by the same agent went quiet, which points at that agent being offline or cut off from the controller rather than at any one path.",
		Recommendations: []string{"Check that agent's uptime and its connection to the controller for the times listed."},
	}
	// What the agent's own system reports say about those gaps.
	var confirmedDown, agentUp int
	for _, g := range gaps {
		switch g.Cause {
		case CauseAgentOffline:
			confirmedDown++
		case CausePathDown, CauseFarEndOffline:
			agentUp++
		}
	}
	switch {
	case confirmedDown > 0 && confirmedDown >= agentUp:
		merged.Cause = CauseAgentOffline
		merged.SuspectedCause = "Several paths reported by this agent went quiet together, and it sent no system reports in the same gaps: the agent was offline or cut off from the controller. The paths themselves may have been fine."
	case agentUp > 0:
		merged.Cause = CauseProbesStopped
		merged.SuspectedCause = "Several paths reported by this agent went quiet, yet it kept sending system reports, so it was running and connected. Its probes stopped producing results: they were paused, the agent was restarting them, or its network could reach the controller but not the targets."
		merged.Recommendations = []string{"Check the agent's log for the times listed, and whether its probes were edited or paused then."}
	}
	merged.CauseLabel = CauseLabel(merged.Cause)
	ongoing := 0
	var shortestOngoing, longestTotal time.Duration
	for _, g := range gaps {
		if merged.FirstDetected.IsZero() || g.FirstDetected.Before(merged.FirstDetected) {
			merged.FirstDetected = g.FirstDetected
		}
		if g.LastDetected.After(merged.LastDetected) {
			merged.LastDetected = g.LastDetected
		}
		if severityOrder(g.Severity) > severityOrder(merged.Severity) {
			merged.Severity = g.Severity
		}
		var total time.Duration
		for _, e := range g.Episodes {
			total += e.Duration()
		}
		// The path that was quiet longest stands in for the agent on the timeline.
		if total > longestTotal || merged.Episodes == nil {
			longestTotal = total
			merged.Episodes = g.Episodes
			merged.DurationBuckets = g.DurationBuckets
		}
		if g.Ongoing && len(g.Episodes) > 0 {
			ongoing++
			cur := g.Episodes[len(g.Episodes)-1].Duration()
			if shortestOngoing == 0 || cur < shortestOngoing {
				shortestOngoing = cur
			}
		}
		if len(merged.Evidence) < 6 {
			merged.Evidence = append(merged.Evidence, g.Title)
		}
	}
	if len(gaps) > 6 {
		merged.Evidence = append(merged.Evidence, fmt.Sprintf("and %d more paths", len(gaps)-6))
	}
	if totalPaths < len(gaps) {
		totalPaths = len(gaps)
	}
	switch {
	case ongoing == totalPaths:
		merged.Ongoing = true
		merged.Title = fmt.Sprintf("%s has not reported on any of its %d paths for %s", name, totalPaths, humanDuration(shortestOngoing))
	case ongoing > 0:
		merged.Ongoing = true
		merged.Title = fmt.Sprintf("%s is not reporting on %d of its %d paths", name, ongoing, totalPaths)
	default:
		merged.Title = fmt.Sprintf("%s stopped reporting on %d paths, for up to %s in total", name, len(gaps), humanDuration(longestTotal))
	}
	return []VoiceQualityIssue{merged}
}

// sortIncidents orders findings for display: ongoing first, then by
// severity, then most recent.
func sortIncidents(issues []VoiceQualityIssue) {
	sort.SliceStable(issues, func(a, b int) bool {
		if issues[a].Ongoing != issues[b].Ongoing {
			return issues[a].Ongoing
		}
		if sa, sb := severityOrder(issues[a].Severity), severityOrder(issues[b].Severity); sa != sb {
			return sa > sb
		}
		return issues[a].LastDetected.After(issues[b].LastDetected)
	})
}

// incidentRecommendation is the summary sentence when the window contains
// incidents. Empty when there are none worth leading with.
func incidentRecommendation(incidents []VoiceQualityIssue) string {
	var ongoing, past []string
	for _, i := range incidents {
		if i.Severity == "info" {
			continue
		}
		if i.Ongoing {
			ongoing = append(ongoing, i.Title)
		} else {
			past = append(past, i.Title)
		}
	}
	if len(ongoing) == 0 && len(past) == 0 {
		return ""
	}
	clip := func(list []string) string {
		if len(list) > 2 {
			return strings.Join(list[:2], "; ") + fmt.Sprintf("; and %d more", len(list)-2)
		}
		return strings.Join(list, "; ")
	}
	var parts []string
	if len(ongoing) > 0 {
		parts = append(parts, "Happening now: "+clip(ongoing)+".")
	}
	if len(past) > 0 {
		parts = append(parts, "Earlier in this window: "+clip(past)+".")
	}
	return strings.Join(parts, " ")
}
