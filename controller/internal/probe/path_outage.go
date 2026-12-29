package probe

import (
	"fmt"
	"math"
	"time"
)

// A rollup averages a whole period, so a path that worked for forty minutes
// and has been dead for twenty reads as "some loss". Worse, a path whose
// agent stopped reporting keeps the clean figures it had before it went
// quiet. PathOutage records how the period ends, so the score can describe
// the path as it is now.

// PathOutage is the state a path's results end in.
type PathOutage struct {
	// "silent": results stopped arriving; the agent running the test is
	// offline or the test was removed. "unanswered": results still arrive
	// but every packet in them was lost; the far end stopped responding.
	Kind string `json:"kind"`
	// When it began.
	Since time.Time `json:"since"`
	// How long it has lasted, in whole minutes.
	Minutes int `json:"minutes"`
}

const (
	outageSilent     = "silent"
	outageUnanswered = "unanswered"
	// An outage is at least this long, and at least three results in a row.
	outageMinDuration   = 3 * time.Minute
	outageMissedResults = 3
)

// reportWindow is when a path's results were taken within the period.
type reportWindow struct {
	First time.Time // earliest result
	Last  time.Time // latest result
	// Latest result that got any reply. Zero when none did.
	LastAnswered time.Time
}

// detectOutage reads how a period ends from the times of its results. count
// is how many results the window holds. It returns nil when the path is
// still reporting and answering, when nothing ever answered (plain total
// loss, scored as such), and when there are too few results to tell.
func detectOutage(w reportWindow, count int, now time.Time) *PathOutage {
	if count < 2 || w.Last.IsZero() || w.First.IsZero() || !w.Last.After(w.First) {
		return nil
	}
	spacing := w.Last.Sub(w.First) / time.Duration(count-1)
	limit := spacing * outageMissedResults
	if limit < outageMinDuration {
		limit = outageMinDuration
	}
	if quiet := now.Sub(w.Last); quiet > limit {
		since := w.Last.Add(spacing)
		return &PathOutage{Kind: outageSilent, Since: since, Minutes: wholeMinutes(now.Sub(since))}
	}
	if w.LastAnswered.IsZero() {
		return nil
	}
	if w.Last.Sub(w.LastAnswered) >= limit {
		since := w.LastAnswered.Add(spacing)
		return &PathOutage{Kind: outageUnanswered, Since: since, Minutes: wholeMinutes(now.Sub(since))}
	}
	return nil
}

func wholeMinutes(d time.Duration) int {
	return int(math.Max(1, math.Round(d.Minutes())))
}

func minutesPhrase(n int) string {
	switch {
	case n == 1:
		return "1 minute"
	case n < 90:
		return fmt.Sprintf("%d minutes", n)
	case n < 48*60:
		return fmt.Sprintf("%d hours", int(math.Round(float64(n)/60)))
	default:
		return fmt.Sprintf("%d days", int(math.Round(float64(n)/1440)))
	}
}

// applyOutage rewrites a path's score for the state its results end in.
//
// A far end that stopped answering is a failing path now, whatever the
// average over the period says. A path with no recent results is unknown:
// its last figures describe a time that has passed, so they are not allowed
// to count as healthy.
func applyOutage(h HealthVector, o *PathOutage) HealthVector {
	if o == nil {
		return h
	}
	earlier := h.Summary
	switch o.Kind {
	case outageUnanswered:
		out := HealthVector{
			RouteStability: h.RouteStability, MosScore: 1.0,
			OverallHealth: 0, Grade: gradeFromScore(0),
			Confidence: h.Confidence, LimitedBy: "outage",
			Summary: fmt.Sprintf("No replies for the last %s: the far end is down or unreachable.", minutesPhrase(o.Minutes)),
		}
		if h.Grade != "unknown" && h.Grade != "" && h.OverallHealth > 0 {
			out.Summary += fmt.Sprintf(" Averaged over the whole period it scored %.0f, which hides the outage.", h.OverallHealth)
		}
		return out
	case outageSilent:
		out := HealthVector{
			Grade: "unknown", RouteStability: 100, MosScore: 1.0, LimitedBy: "no_data",
			Summary: fmt.Sprintf("No results for the last %s: the agent running this test stopped reporting, so the state of the path is not known.", minutesPhrase(o.Minutes)),
		}
		if earlier != "" && h.Grade != "unknown" && h.Grade != "" {
			out.Summary += fmt.Sprintf(" Before that it scored %.0f.", h.OverallHealth)
		}
		return out
	}
	return h
}
