package probe

// Whether a traceroute actually arrived.
//
// The agent traces up to 30 hops. When the target (or something in front of
// it) never answers, the report is a "dead end": the last hops that replied,
// then silence all the way to hop 30. The final entry of such a report is a
// hop nobody answered from (0 ms, 100% loss), so it must not be read as the
// destination. Everything that scores a traceroute goes through traceEndOf
// so the rule is the same everywhere.

// traceEnd describes where one traceroute stopped.
type traceEnd struct {
	Reached bool // the final hop answered, i.e. the trace arrived
	Hops    int  // hops in the report (30 for a dead end)
	// Last hop that answered: its 1-based position and address. 0 / "" when
	// nothing on the path answered at all.
	LastHop int
	LastIP  string
	// Stats of the destination hop. Only meaningful when Reached.
	Latency float64
	Loss    float64
	Jitter  float64
}

// hopAnswered reports whether a hop in an MTR report has a real responder.
func hopAnswered(ip string) bool {
	return ip != "" && ip != "*" && ip != "???"
}

func traceEndOf(p *mtrPayload) traceEnd {
	hops := p.Report.Hops
	end := traceEnd{Hops: len(hops)}
	for i := len(hops) - 1; i >= 0; i-- {
		if len(hops[i].Hosts) > 0 && hopAnswered(hops[i].Hosts[0].IP) {
			end.LastHop = i + 1
			end.LastIP = hops[i].Hosts[0].IP
			break
		}
	}
	if end.Hops > 0 && end.LastHop == end.Hops {
		last := hops[end.Hops-1]
		end.Reached = true
		end.Latency = parseFloat(last.Avg)
		end.Loss = parseFloat(last.LossPct)
		end.Jitter = parseFloat(last.StdDev)
	}
	return end
}

// traceReach summarises a set of traceroutes to one target.
type traceReach struct {
	Traces  int
	Reached int
	// Where the dead-end traces most often stopped.
	LastHop int
	LastIP  string
}

// NeverReached is true when there are traces and none of them arrived.
func (r *traceReach) NeverReached() bool { return r != nil && r.Traces > 0 && r.Reached == 0 }

// ReachedPct is the share of traces that arrived, 0-100.
func (r *traceReach) ReachedPct() float64 {
	if r == nil || r.Traces == 0 {
		return 100
	}
	return float64(r.Reached) / float64(r.Traces) * 100
}

// effectiveTraceLoss is the loss a traceroute-only view should report: the
// destination's own loss on the traces that arrived, with each trace that
// never arrived counted as a total loss.
func effectiveTraceLoss(avgLossWhenReached float64, reached, traces int) float64 {
	if traces <= 0 {
		return 0
	}
	if reached <= 0 {
		return 100
	}
	return (avgLossWhenReached*float64(reached) + 100*float64(traces-reached)) / float64(traces)
}
