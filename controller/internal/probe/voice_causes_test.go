package probe

import (
	"testing"
	"time"
)

var causeT0 = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

// heartbeatsFor builds a day of five-minute system reports for each agent,
// leaving out the given stretches.
func heartbeatsFor(gaps map[uint][2]time.Duration, agents ...uint) *agentHeartbeats {
	h := &agentHeartbeats{from: causeT0, to: causeT0.Add(24 * time.Hour), seen: make(map[uint]map[int64]bool)}
	for _, id := range agents {
		h.seen[id] = make(map[int64]bool)
		gap, hasGap := gaps[id]
		for t := time.Duration(0); t < 24*time.Hour; t += heartbeatBucket {
			if hasGap && t >= gap[0] && t < gap[1] {
				continue
			}
			h.seen[id][causeT0.Add(t).Unix()] = true
		}
	}
	return h
}

func ep(kind string, start, end time.Duration, peak float64) VoiceEpisode {
	return VoiceEpisode{Kind: kind, Start: causeT0.Add(start), End: causeT0.Add(end), Peak: peak, Severity: "warning"}
}

func TestOutageCauseFollowsAgentHeartbeats(t *testing.T) {
	gap := [2]time.Duration{2 * time.Hour, 3 * time.Hour}
	cases := []struct {
		name string
		hb   *agentHeartbeats
		want string
	}{
		{"reporter silent too", heartbeatsFor(map[uint][2]time.Duration{1: gap}, 1, 2), CauseAgentOffline},
		{"far end silent", heartbeatsFor(map[uint][2]time.Duration{2: gap}, 1, 2), CauseFarEndOffline},
		{"both agents reporting", heartbeatsFor(nil, 1, 2), CausePathDown},
		{"no system reports at all", nil, ""},
		{"far end has no system reports", heartbeatsFor(nil, 1), CausePathDown},
	}
	for _, c := range cases {
		d := &directionEpisodes{reporter: 1, farEnd: 2, episodes: []VoiceEpisode{ep(EpisodeOutage, gap[0], gap[1], 0)}}
		labelEpisodeCauses([]*directionEpisodes{d}, c.hb)
		if got := d.episodes[0].Cause; got != c.want {
			t.Errorf("%s: cause = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAgentWithSparseReportsIsNotCalledOffline(t *testing.T) {
	// An agent that reports once an hour has no report in most five-minute
	// buckets; a gap in its path must not be blamed on it.
	h := &agentHeartbeats{from: causeT0, to: causeT0.Add(24 * time.Hour), seen: map[uint]map[int64]bool{1: {}}}
	for t0 := time.Duration(0); t0 < 24*time.Hour; t0 += time.Hour {
		h.seen[1][causeT0.Add(t0).Unix()] = true
	}
	if got := h.state(1, causeT0.Add(2*time.Hour+10*time.Minute), causeT0.Add(2*time.Hour+40*time.Minute)); got != liveUnknown {
		t.Errorf("state = %d, want unknown", got)
	}
}

func TestDegradationCauseComparesDirections(t *testing.T) {
	loss := ep(EpisodeLoss, time.Hour, 2*time.Hour, 12)

	both := &directionEpisodes{episodes: []VoiceEpisode{loss}}
	both.other = &directionEpisodes{episodes: []VoiceEpisode{ep(EpisodeJitter, 90*time.Minute, 100*time.Minute, 60)}}
	one := &directionEpisodes{episodes: []VoiceEpisode{loss}}
	one.other = &directionEpisodes{episodes: []VoiceEpisode{ep(EpisodeLoss, 5*time.Hour, 6*time.Hour, 8)}}
	blind := &directionEpisodes{episodes: []VoiceEpisode{loss}}
	blind.other = &directionEpisodes{episodes: []VoiceEpisode{ep(EpisodeOutage, 30*time.Minute, 3*time.Hour, 0)}}
	alone := &directionEpisodes{episodes: []VoiceEpisode{loss}}

	labelEpisodeCauses([]*directionEpisodes{both, one, blind, alone}, nil)
	for _, c := range []struct {
		name string
		d    *directionEpisodes
		want string
	}{
		{"other direction degraded too", both, CauseBothDirections},
		{"other direction clean at that time", one, CauseOneDirection},
		{"other direction not reporting", blind, ""},
		{"no other direction", alone, ""},
	} {
		if got := c.d.episodes[0].Cause; got != c.want {
			t.Errorf("%s: cause = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTotalLossIsUnreachableOrFarEndOffline(t *testing.T) {
	gap := [2]time.Duration{time.Hour, 2 * time.Hour}
	d := &directionEpisodes{reporter: 1, farEnd: 2, episodes: []VoiceEpisode{ep(EpisodeLoss, gap[0], gap[1], 100)}}
	labelEpisodeCauses([]*directionEpisodes{d}, heartbeatsFor(nil, 1, 2))
	if d.episodes[0].Cause != CauseUnreachable {
		t.Errorf("far end up: cause = %q", d.episodes[0].Cause)
	}
	d.episodes[0].Cause = ""
	labelEpisodeCauses([]*directionEpisodes{d}, heartbeatsFor(map[uint][2]time.Duration{2: gap}, 1, 2))
	if d.episodes[0].Cause != CauseFarEndOffline {
		t.Errorf("far end silent: cause = %q", d.episodes[0].Cause)
	}
}

func TestIssueCarriesItsCause(t *testing.T) {
	e := ep(EpisodeOutage, time.Hour, 2*time.Hour, 0)
	e.Cause = CauseAgentOffline
	issues := episodeIssues([]VoiceEpisode{e}, 7, 3, VoicePathForward, "A → B", 288)
	if len(issues) != 1 {
		t.Fatalf("got %d issues", len(issues))
	}
	i := issues[0]
	if i.Cause != CauseAgentOffline || i.CauseLabel != "Reporting agent offline" || i.ProbeID != 7 || i.ReporterAgentID != 3 {
		t.Errorf("issue = cause %q label %q probe %d reporter %d", i.Cause, i.CauseLabel, i.ProbeID, i.ReporterAgentID)
	}
	if i.SuspectedCause != causeExplanation(CauseAgentOffline, EpisodeOutage) {
		t.Errorf("explanation not replaced: %q", i.SuspectedCause)
	}
}

func TestMergedGapsSayWhetherTheAgentWasUp(t *testing.T) {
	gapIssue := func(cause string, probe uint) VoiceQualityIssue {
		e := ep(EpisodeOutage, time.Hour, 2*time.Hour, 0)
		e.Cause = cause
		return episodeIssues([]VoiceEpisode{e}, probe, 3, VoicePathForward, "A → B", 288)[0]
	}
	for _, c := range []struct{ cause, want string }{
		{CauseAgentOffline, CauseAgentOffline},
		{CausePathDown, CauseProbesStopped},
		{"", CauseAgentLikelyOffline},
	} {
		merged := mergeReporterGaps(3, "A", []VoiceQualityIssue{gapIssue(c.cause, 1), gapIssue(c.cause, 2)}, 2)
		if len(merged) != 1 || merged[0].Cause != c.want || merged[0].CauseLabel == "" || merged[0].ReporterAgentID != 3 {
			t.Errorf("gaps with cause %q merged to %q (label %q)", c.cause, merged[0].Cause, merged[0].CauseLabel)
		}
	}
}

func TestSeveralPathsAtOnceIsTheAgentsSide(t *testing.T) {
	mk := func(start, end time.Duration, peak float64) *directionEpisodes {
		return &directionEpisodes{reporter: 1, measured: true, episodes: []VoiceEpisode{ep(EpisodeLoss, start, end, peak)}}
	}
	// Three destinations lose packets together, one of them completely.
	a, b, c := mk(time.Hour, 2*time.Hour, 100), mk(70*time.Minute, 2*time.Hour, 40), mk(time.Hour, 90*time.Minute, 25)
	labelEpisodeCauses([]*directionEpisodes{a, b, c}, nil)
	for n, d := range []*directionEpisodes{a, b, c} {
		if d.episodes[0].Cause != CauseAgentSide {
			t.Errorf("path %d: cause = %q", n, d.episodes[0].Cause)
		}
	}
	// One destination alone, with the other two clean, is that path.
	x, y, z := mk(time.Hour, 2*time.Hour, 100), mk(5*time.Hour, 6*time.Hour, 10), mk(9*time.Hour, 10*time.Hour, 10)
	labelEpisodeCauses([]*directionEpisodes{x, y, z}, nil)
	if x.episodes[0].Cause != CauseUnreachable {
		t.Errorf("lone path: cause = %q", x.episodes[0].Cause)
	}
	// Two paths are too few to blame the agent.
	p, q := mk(time.Hour, 2*time.Hour, 30), mk(time.Hour, 2*time.Hour, 30)
	labelEpisodeCauses([]*directionEpisodes{p, q}, nil)
	if p.episodes[0].Cause == CauseAgentSide {
		t.Error("two paths were blamed on the agent")
	}
}

func TestDominantCauseNeedsHalfTheTime(t *testing.T) {
	var eps []VoiceEpisode
	for i := 0; i < 10; i++ {
		eps = append(eps, ep(EpisodeLoss, time.Duration(i)*time.Hour, time.Duration(i)*time.Hour+30*time.Minute, 10))
	}
	eps[0].Cause = CauseUnreachable
	if got := dominantCause(eps); got != "" {
		t.Errorf("one labelled episode in ten gave cause %q", got)
	}
	for i := 0; i < 6; i++ {
		eps[i].Cause = CauseAgentSide
	}
	if got := dominantCause(eps); got != CauseAgentSide {
		t.Errorf("cause = %q", got)
	}
}

func TestLongDowntimeDoesNotHideThatAnAgentReportsRegularly(t *testing.T) {
	// Down for two of three days: most of the window has no reports, yet
	// while it was up it reported in every bucket.
	gap := [2]time.Duration{24 * time.Hour, 72 * time.Hour}
	h := &agentHeartbeats{from: causeT0, to: causeT0.Add(72 * time.Hour), seen: map[uint]map[int64]bool{1: {}}}
	for d := time.Duration(0); d < gap[0]; d += heartbeatBucket {
		h.seen[1][causeT0.Add(d).Unix()] = true
	}
	if got := h.state(1, causeT0.Add(30*time.Hour), causeT0.Add(40*time.Hour)); got != liveDown {
		t.Errorf("state = %d, want down", got)
	}
}
