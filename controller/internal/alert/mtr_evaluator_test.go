package alert

import (
	"strings"
	"testing"
)

func mtrOf(hops ...MtrHop) *MtrPayload {
	p := &MtrPayload{}
	p.Report.Hops = hops
	return p
}

func answered(ip, loss, avg string) MtrHop {
	return MtrHop{Hosts: []MtrHost{{IP: ip}}, LossPct: loss, Avg: avg}
}

var silent = MtrHop{LossPct: "100.00", Avg: "0.00"}

func TestExtractMtrMetricsReached(t *testing.T) {
	// A router in the middle that never answers is not measured loss.
	m := ExtractMtrMetrics(mtrOf(answered("10.0.0.1", "0.00", "1.20"), silent, answered("8.8.8.8", "2.00", "21.50")))
	if !m.Reached || m.EndHopLoss != 2 || m.EndHopLatency != 21.5 {
		t.Fatalf("destination: %+v", m)
	}
	if m.WorstHopLoss != 2 || m.WorstHopIndex != 2 {
		t.Fatalf("a silent hop must not be the worst hop: %+v", m)
	}
	if v := GetMtrMetricValue(m, MetricEndHopLatency); v == nil || *v != 21.5 {
		t.Fatalf("latency value: %v", v)
	}
}

func TestExtractMtrMetricsDeadEnd(t *testing.T) {
	hops := []MtrHop{answered("10.0.0.1", "0.00", "1.20"), answered("203.0.113.9", "0.00", "14.90")}
	for len(hops) < 30 {
		hops = append(hops, silent)
	}
	m := ExtractMtrMetrics(mtrOf(hops...))
	if m.Reached || m.EndHopLoss != 100 || m.LastReplyHop != 2 || m.LastReplyIP != "203.0.113.9" {
		t.Fatalf("dead end: %+v", m)
	}
	if m.WorstHopLoss != 0 {
		t.Fatalf("28 silent hops must not read as a 100%% worst hop: %+v", m)
	}
	// No destination latency was measured, so a latency rule has nothing to
	// compare: a "below 5 ms" rule must not fire on the padding's 0 ms.
	if v := GetMtrMetricValue(m, MetricEndHopLatency); v != nil {
		t.Fatalf("latency of a dead end should be absent, got %v", *v)
	}
	msg := MtrAlertMessage(m, MetricEndHopLoss, 100, 50)
	if !strings.Contains(msg, "did not reach the destination") || !strings.Contains(msg, "hop 2 (203.0.113.9)") {
		t.Fatalf("message: %s", msg)
	}
	if got := MtrAlertMessage(m, MetricWorstHopLoss, 60, 50); !strings.HasPrefix(got, "MTR worst_hop_loss exceeded") {
		t.Fatalf("other metrics keep their wording: %s", got)
	}
}
