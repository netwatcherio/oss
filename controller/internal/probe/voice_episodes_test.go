package probe

import (
	"strings"
	"testing"
	"time"
)

// series builds a direction history with one point per bucket, skipping
// the bucket indexes in `skip` and applying `mod` to the rest.
func episodeSeries(start time.Time, n, bucketMin int, skip map[int]bool, mod func(i int, p *voiceSeriesPoint)) *voiceDirectionSeries {
	s := &voiceDirectionSeries{Source: "TRAFFICSIM"}
	for i := 0; i < n; i++ {
		if skip[i] {
			continue
		}
		p := voiceSeriesPoint{T: start.Add(time.Duration(i*bucketMin) * time.Minute), Samples: 5, LatencyMs: 10, JitterMs: 1}
		if mod != nil {
			mod(i, &p)
		}
		s.Points = append(s.Points, p)
	}
	return s
}

func rangeSet(from, to int) map[int]bool {
	m := make(map[int]bool)
	for i := from; i < to; i++ {
		m[i] = true
	}
	return m
}

func findEpisode(eps []VoiceEpisode, kind string) *VoiceEpisode {
	for i := range eps {
		if eps[i].Kind == kind {
			return &eps[i]
		}
	}
	return nil
}

func TestDetectVoiceEpisodes_CleanSeriesHasNone(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := episodeSeries(start, 48, 5, nil, nil)
	eps, cov := detectVoiceEpisodes(s, start.Add(48*5*time.Minute), 5, VoiceDefaultThresholds)
	if len(eps) != 0 {
		t.Fatalf("clean series produced episodes: %+v", eps)
	}
	if cov < 99.9 {
		t.Fatalf("coverage = %.1f, want 100", cov)
	}
}

// A direction that reported, then went quiet until the end of the window,
// is an ongoing outage ending at the window end.
func TestDetectVoiceEpisodes_TrailingSilenceIsOngoing(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(48 * 5 * time.Minute)
	s := episodeSeries(start, 48, 5, rangeSet(36, 48), nil)
	eps, cov := detectVoiceEpisodes(s, end, 5, VoiceDefaultThresholds)
	out := findEpisode(eps, EpisodeOutage)
	if out == nil || !out.Ongoing || out.Severity != "critical" {
		t.Fatalf("want an ongoing critical outage, got %+v", eps)
	}
	if !out.Start.Equal(start.Add(36*5*time.Minute)) || !out.End.Equal(end) {
		t.Fatalf("outage spans %s to %s", out.Start, out.End)
	}
	if cov > 80 || cov < 70 {
		t.Fatalf("coverage = %.1f, want about 75", cov)
	}
}

// A gap in the middle is a past outage; a single missed bucket is not one;
// silence before the first result is not counted at all.
func TestDetectVoiceEpisodes_MidGapAndNoise(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	skip := rangeSet(10, 16) // 30 minutes
	skip[30] = true          // one missed bucket
	s := episodeSeries(start, 48, 5, skip, nil)
	// Drop the first 5 points: the direction "starts" late.
	s.Points = s.Points[5:]
	eps, _ := detectVoiceEpisodes(s, start.Add(48*5*time.Minute), 5, VoiceDefaultThresholds)
	if len(eps) != 1 {
		t.Fatalf("want exactly one episode, got %+v", eps)
	}
	if eps[0].Kind != EpisodeOutage || eps[0].Ongoing || eps[0].Duration() != 30*time.Minute {
		t.Fatalf("unexpected episode %+v", eps[0])
	}
}

// An hour of heavy loss inside a clean day must be found even though the
// window average would be far below the threshold.
func TestDetectVoiceEpisodes_LossEpisodeSurvivesAveraging(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	n := 288 // 24h of 5-minute buckets
	s := episodeSeries(start, n, 5, nil, func(i int, p *voiceSeriesPoint) {
		if i >= 100 && i < 112 {
			p.LossPct = 30
		}
	})
	eps, _ := detectVoiceEpisodes(s, start.Add(time.Duration(n)*5*time.Minute), 5, VoiceDefaultThresholds)
	loss := findEpisode(eps, EpisodeLoss)
	if loss == nil {
		t.Fatalf("loss episode not found in %+v", eps)
	}
	if loss.Duration() != time.Hour || loss.Peak != 30 || loss.Severity != "critical" || loss.Ongoing {
		t.Fatalf("unexpected loss episode %+v", *loss)
	}
}

// One clean bucket in the middle does not split an episode in two.
func TestDetectVoiceEpisodes_BridgesOneCleanBucket(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := episodeSeries(start, 48, 5, nil, func(i int, p *voiceSeriesPoint) {
		if i >= 10 && i < 20 && i != 14 {
			p.JitterMs = VoiceDefaultThresholds.CriticalJitterMs + 5
		}
	})
	eps, _ := detectVoiceEpisodes(s, start.Add(48*5*time.Minute), 5, VoiceDefaultThresholds)
	count := 0
	for _, e := range eps {
		if e.Kind == EpisodeJitter {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("want one jitter episode, got %d: %+v", count, eps)
	}
}

// A long but steady path is not a latency fault; a jump above its own
// normal is.
func TestDetectVoiceEpisodes_LatencyIsRelativeToNormal(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	steady := episodeSeries(start, 48, 5, nil, func(i int, p *voiceSeriesPoint) { p.LatencyMs = 120 })
	if eps, _ := detectVoiceEpisodes(steady, start.Add(48*5*time.Minute), 5, VoiceDefaultThresholds); findEpisode(eps, EpisodeLatency) != nil {
		t.Fatalf("steady 120 ms path flagged: %+v", eps)
	}
	jump := episodeSeries(start, 48, 5, nil, func(i int, p *voiceSeriesPoint) {
		p.LatencyMs = 20
		if i >= 20 && i < 26 {
			p.LatencyMs = 90
		}
	})
	eps, _ := detectVoiceEpisodes(jump, start.Add(48*5*time.Minute), 5, VoiceDefaultThresholds)
	if e := findEpisode(eps, EpisodeLatency); e == nil || e.Duration() != 30*time.Minute {
		t.Fatalf("latency jump not found: %+v", eps)
	}
}

func TestEpisodeIssues_RollUpPerKind(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	eps := []VoiceEpisode{
		{Kind: EpisodeLoss, Start: start, End: start.Add(30 * time.Minute), Peak: 12, Avg: 8, Buckets: 6, Severity: "warning"},
		{Kind: EpisodeLoss, Start: start.Add(5 * time.Hour), End: start.Add(6 * time.Hour), Peak: 30, Avg: 25, Buckets: 12, Severity: "critical"},
		{Kind: EpisodeOutage, Start: start.Add(20 * time.Hour), End: start.Add(24 * time.Hour), Buckets: 48, Severity: "critical", Ongoing: true},
		{Kind: EpisodeJitter, Start: start.Add(2 * time.Hour), End: start.Add(2*time.Hour + 5*time.Minute), Peak: 35, Avg: 35, Buckets: 1, Severity: "info"},
	}
	issues := episodeIssues(eps, 7, 0, VoicePathReturn, "B → A", 288)
	if len(issues) != 2 {
		t.Fatalf("want loss + outage (lone blip dropped), got %d: %+v", len(issues), issues)
	}
	loss := issues[0]
	if loss.Category != EpisodeLoss || loss.Severity != "critical" || loss.Ongoing || len(loss.Episodes) != 2 {
		t.Fatalf("unexpected loss issue %+v", loss)
	}
	if !strings.Contains(loss.Title, "2 times") || !strings.Contains(loss.Title, "30.0%") {
		t.Fatalf("loss title = %q", loss.Title)
	}
	out := issues[1]
	if !out.Ongoing || !strings.Contains(out.Title, "has not reported for 4h") {
		t.Fatalf("outage title = %q ongoing=%v", out.Title, out.Ongoing)
	}
}

func TestMergeReporterGaps(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	gap := func(title string, ongoing bool, d time.Duration) VoiceQualityIssue {
		return VoiceQualityIssue{
			Category: EpisodeOutage, Title: title, Severity: "critical", Ongoing: ongoing,
			FirstDetected: start, LastDetected: start.Add(d),
			Episodes: []VoiceEpisode{{Kind: EpisodeOutage, Start: start, End: start.Add(d), Ongoing: ongoing}},
		}
	}
	// One path: passed through untouched.
	one := []VoiceQualityIssue{gap("a", true, time.Hour)}
	if got := mergeReporterGaps(1, "Site A", one, 1); len(got) != 1 || got[0].Title != "a" {
		t.Fatalf("single gap changed: %+v", got)
	}
	// Every path quiet: one finding naming the agent.
	all := mergeReporterGaps(1, "Site A", []VoiceQualityIssue{gap("a", true, 2*time.Hour), gap("b", true, time.Hour)}, 2)
	if len(all) != 1 || !all[0].Ongoing || !strings.Contains(all[0].Title, "any of its 2 paths for 1h") {
		t.Fatalf("merged = %+v", all)
	}
	// Some paths still reporting: say how many are not.
	some := mergeReporterGaps(1, "Site A", []VoiceQualityIssue{gap("a", true, time.Hour), gap("b", true, time.Hour)}, 3)
	if !strings.Contains(some[0].Title, "2 of its 3 paths") {
		t.Fatalf("title = %q", some[0].Title)
	}
	// All in the past.
	past := mergeReporterGaps(1, "Site A", []VoiceQualityIssue{gap("a", false, time.Hour), gap("b", false, 3*time.Hour)}, 2)
	if past[0].Ongoing || !strings.Contains(past[0].Title, "up to 3h") {
		t.Fatalf("title = %q", past[0].Title)
	}
}

func TestIncidentRecommendation(t *testing.T) {
	if got := incidentRecommendation(nil); got != "" {
		t.Fatalf("no incidents should give no sentence, got %q", got)
	}
	got := incidentRecommendation([]VoiceQualityIssue{
		{Title: "X has not reported for 2h", Ongoing: true, Severity: "critical"},
		{Title: "Y lost packets 1 time", Severity: "warning"},
		{Title: "ignored blip", Severity: "info"},
	})
	if !strings.HasPrefix(got, "Happening now: X has not reported for 2h.") || !strings.Contains(got, "Earlier in this window: Y lost packets 1 time.") || strings.Contains(got, "ignored") {
		t.Fatalf("sentence = %q", got)
	}
}

func TestVoiceEpisodeBucketMinutes(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		d    time.Duration
		want int
	}{{time.Hour, 5}, {24 * time.Hour, 5}, {7 * 24 * time.Hour, 15}, {30 * 24 * time.Hour, 60}} {
		if got := voiceEpisodeBucketMinutes(now.Add(-c.d), now); got != c.want {
			t.Errorf("window %s: bucket %d, want %d", c.d, got, c.want)
		}
	}
}

func TestHumanDuration(t *testing.T) {
	for _, c := range []struct {
		d    time.Duration
		want string
	}{{30 * time.Second, "under a minute"}, {45 * time.Minute, "45 min"}, {5 * time.Hour, "5h"}, {5*time.Hour + 10*time.Minute, "5h 10m"}, {51 * time.Hour, "2d 3h"}} {
		if got := humanDuration(c.d); got != c.want {
			t.Errorf("%s: got %q, want %q", c.d, got, c.want)
		}
	}
}
