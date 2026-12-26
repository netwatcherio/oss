package probe

import (
	"fmt"
	"math"
)

// One scoring model for every path the controller grades.
//
// A score is built from what was actually measured, and says so:
//
//   - Parts that were not measured carry no weight. A path with no
//     traceroute is not credited with a perfect route-stability score.
//   - The weakest part limits the whole. Good latency cannot average away
//     heavy packet loss.
//   - No replies at all is the worst case, not a 0 ms latency.
//   - A traceroute that dead-ends is weighed against the other tests. If
//     ping or simulated traffic get through, the target is only ignoring
//     traceroute probes and the score is not touched. If nothing confirms
//     the target is reachable, the score is held down and marked uncertain.

// HealthFactor is one input to a score and what it cost.
type HealthFactor struct {
	Key    string  `json:"key"` // latency, packet_loss, call_quality, route_stability, reachability
	Label  string  `json:"label"`
	Score  float64 `json:"score"`  // 0-100
	Weight float64 `json:"weight"` // share of the score, 0-1 (0 when it only limits)
	Impact float64 `json:"impact"` // points this factor took off the score
	Detail string  `json:"detail"` // the measurement behind it, in words
}

const (
	// A score may sit at most this far above its weakest core part.
	weakestLinkHeadroom = 20.0
	// Loss at or above this means nothing is getting through.
	totalLossPct = 99.5
	// Ceiling when a traceroute never arrives and nothing else was measured:
	// the target may be down, or may only be ignoring the probes.
	unconfirmedReachCap = 40.0
	// Samples needed before a score is fully trusted.
	fullConfidenceSamples = 10

	weightLatency   = 0.30
	weightLoss      = 0.35
	weightStability = 0.15
	weightMos       = 0.20
)

// noRouteData is passed as route stability when no traceroute was analysed.
const noRouteData = -1.0

type healthInput struct {
	Metrics ProbeMetrics
	// Route stability 0-100, or noRouteData.
	RouteStability float64
	// Traceroute reachability, nil when there is no traceroute.
	Trace *traceReach
	// True when Metrics come from ping or simulated traffic, i.e. tests that
	// only succeed if the target itself answers.
	EndToEnd bool
	// Fill Factors (per-probe analysis). Rollups skip it to stay small.
	Explain bool
}

func scoreHealth(in healthInput) HealthVector {
	m := in.Metrics
	stabilityMeasured := in.RouteStability >= 0
	stability := 100.0
	if stabilityMeasured {
		stability = clampScore(in.RouteStability)
	}
	deadEnd := in.Trace.NeverReached()
	stoppedAt := ""
	if deadEnd {
		stoppedAt = "no hop on the path replied"
		if in.Trace.LastHop > 0 {
			stoppedAt = fmt.Sprintf("the last reply came from hop %d (%s)", in.Trace.LastHop, in.Trace.LastIP)
		}
	}

	// Nothing measured end to end.
	if m.SampleCount == 0 {
		if !deadEnd {
			return HealthVector{Grade: "unknown", RouteStability: stability, MosScore: 1.0,
				Summary: "No results in this period."}
		}
		h := HealthVector{
			RouteStability: stability, MosScore: 1.0,
			OverallHealth: unconfirmedReachCap, Grade: gradeFromScore(unconfirmedReachCap),
			Confidence: 0.4, LimitedBy: "reachability",
			Summary: fmt.Sprintf("Traceroute never reaches the target; %s. No ping or traffic test confirms whether it is down or only ignoring these probes.", stoppedAt),
		}
		if in.Explain {
			h.Factors = []HealthFactor{{Key: "reachability", Label: "Reachability", Score: 0, Impact: 100 - unconfirmedReachCap,
				Detail: fmt.Sprintf("0 of %d traceroutes arrived; %s", in.Trace.Traces, stoppedAt)}}
		}
		return h
	}

	confidence := math.Min(1, float64(m.SampleCount)/fullConfidenceSamples)
	if !in.EndToEnd {
		confidence *= 0.7 // traceroute alone is a weaker witness than ping or traffic
	}
	confidence = math.Round(confidence*100) / 100

	// Nothing is getting through. Latency was not measured, so it cannot help.
	if m.PacketLoss >= totalLossPct {
		h := HealthVector{
			PacketLossScore: 0, LatencyScore: 0, RouteStability: stability, MosScore: 1.0,
			OverallHealth: 0, Grade: gradeFromScore(0), Confidence: confidence, LimitedBy: "packet_loss",
			Summary: "No replies at all: the target is unreachable or is dropping these probes.",
		}
		if deadEnd {
			h.Summary = fmt.Sprintf("No replies at all, and traceroute stops on the way: %s.", stoppedAt)
		}
		if in.Explain {
			h.Factors = []HealthFactor{{Key: "packet_loss", Label: "Packet loss", Score: 0, Weight: 1, Impact: 100,
				Detail: fmt.Sprintf("%.0f%% of packets lost", m.PacketLoss)}}
			if deadEnd {
				h.Factors = append(h.Factors, HealthFactor{Key: "reachability", Label: "Reachability", Score: 0,
					Detail: fmt.Sprintf("0 of %d traceroutes arrived; %s", in.Trace.Traces, stoppedAt)})
			}
		}
		return h
	}

	latScore := scoreLatency(m.AvgLatency, m.P95Latency, m.JitterAvg)
	lossScore := scorePacketLoss(m.PacketLoss)
	mos := computeMos(m.AvgLatency, m.PacketLoss, m.JitterAvg)
	mosScore := clampScore((mos - 1.0) / 3.5 * 100)

	// Weighted mean over what was measured.
	wStab := 0.0
	if stabilityMeasured {
		wStab = weightStability
	}
	total := weightLatency + weightLoss + weightMos + wStab
	wLat, wLoss, wMos := weightLatency/total, weightLoss/total, weightMos/total
	wStab /= total
	weighted := latScore*wLat + lossScore*wLoss + mosScore*wMos + stability*wStab

	// The weakest core part limits the whole.
	overall := weighted
	limitedBy := ""
	weakest, weakestKey := latScore, "latency"
	if lossScore < weakest {
		weakest, weakestKey = lossScore, "packet_loss"
	}
	if limit := weakest + weakestLinkHeadroom; overall > limit {
		overall, limitedBy = limit, weakestKey
	}
	overall = clampScore(overall)

	h := HealthVector{
		LatencyScore:    clampScore(latScore),
		PacketLossScore: clampScore(lossScore),
		RouteStability:  stability,
		MosScore:        mos,
		OverallHealth:   overall,
		Grade:           gradeFromScore(overall),
		Confidence:      confidence,
		LimitedBy:       limitedBy,
	}

	reachNote := ""
	switch {
	case deadEnd && in.EndToEnd:
		reachNote = fmt.Sprintf("Traceroute does not reach the target (%s), but ping or traffic tests do, so the target is only ignoring traceroute probes. The score is not affected.", stoppedAt)
	case in.Trace != nil && in.Trace.Traces > 0 && in.Trace.Reached < in.Trace.Traces:
		reachNote = fmt.Sprintf("%d of %d traceroutes did not reach the target.", in.Trace.Traces-in.Trace.Reached, in.Trace.Traces)
	}
	h.Summary = healthSummary(h, m, reachNote)

	if in.Explain {
		capCost := math.Max(0, weighted-overall)
		factor := func(key, label string, score, weight float64, detail string) HealthFactor {
			f := HealthFactor{Key: key, Label: label, Score: clampScore(score), Weight: math.Round(weight*100) / 100,
				Impact: (100 - score) * weight, Detail: detail}
			if key == limitedBy {
				f.Impact += capCost
			}
			f.Impact = math.Round(f.Impact*10) / 10
			return f
		}
		h.Factors = []HealthFactor{
			factor("packet_loss", "Packet loss", lossScore, wLoss, fmt.Sprintf("%.2f%% of packets lost", m.PacketLoss)),
			factor("latency", "Latency and jitter", latScore, wLat, fmt.Sprintf("%.1f ms average, %.1f ms jitter", m.AvgLatency, m.JitterAvg)),
			factor("call_quality", "Call quality", mosScore, wMos, fmt.Sprintf("MOS %.2f, from delay, jitter and loss together", mos)),
		}
		if stabilityMeasured {
			h.Factors = append(h.Factors, factor("route_stability", "Route stability", stability, wStab,
				fmt.Sprintf("%.0f%% of traceroutes took the usual route", stability)))
		}
		if in.Trace != nil && in.Trace.Traces > 0 {
			detail := fmt.Sprintf("%d of %d traceroutes arrived", in.Trace.Reached, in.Trace.Traces)
			if deadEnd {
				detail += "; " + stoppedAt
			}
			score := in.Trace.ReachedPct()
			if deadEnd && in.EndToEnd {
				score = 100 // confirmed reachable another way
				detail += ". Ping or traffic tests get through, so this does not count against the score"
			}
			h.Factors = append(h.Factors, HealthFactor{Key: "reachability", Label: "Reachability", Score: clampScore(score), Detail: detail})
		}
	}
	return h
}

// healthSummary is the one sentence that says why a score is what it is.
func healthSummary(h HealthVector, m ProbeMetrics, reachNote string) string {
	var s string
	switch h.LimitedBy {
	case "packet_loss":
		s = fmt.Sprintf("Held down by packet loss (%.1f%%); the other measurements are better than this score suggests.", m.PacketLoss)
	case "latency":
		s = fmt.Sprintf("Held down by latency and jitter (%.0f ms average, %.0f ms jitter).", m.AvgLatency, m.JitterAvg)
	default:
		switch {
		case h.OverallHealth >= 90:
			s = "Latency, loss and jitter are all in the healthy range."
		case h.PacketLossScore <= h.LatencyScore:
			s = fmt.Sprintf("Packet loss (%.1f%%) is the main thing lowering this score.", m.PacketLoss)
		default:
			s = fmt.Sprintf("Latency and jitter (%.0f ms average, %.0f ms jitter) are the main things lowering this score.", m.AvgLatency, m.JitterAvg)
		}
	}
	if h.Confidence > 0 && h.Confidence < 0.5 {
		s += fmt.Sprintf(" Based on only %d samples, so treat it as provisional.", m.SampleCount)
	}
	if reachNote != "" {
		s += " " + reachNote
	}
	return s
}
