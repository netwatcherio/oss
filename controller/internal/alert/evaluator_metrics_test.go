package alert

import (
	"context"
	"encoding/json"
	"testing"
)

func metricFrom(t *testing.T, raw string, m Metric, probeType string) *float64 {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatal(err)
	}
	return standardMetricValue(payload, m, probeType)
}

// The payloads below are the shapes agents send. Before this was fixed the
// evaluator looked for keys neither of them contains, so loss and jitter
// rules read 0 and never fired.
const pingResult = `{"packets_recv":27,"packets_sent":30,"packet_loss":10,"addr":"1.1.1.1","min_rtt":14496667,"max_rtt":155382459,"avg_rtt":39560123,"std_dev_rtt":36570711}`
const trafficResult = `{"lostPackets":900,"lossPercentage":30,"totalPackets":3000,"averageRTT":19.4,"jitterAvg":0.9,"mos":4.3}`

func TestStandardMetricValue_Ping(t *testing.T) {
	if v := metricFrom(t, pingResult, MetricPacketLoss, "PING"); v == nil || *v != 10 {
		t.Fatalf("loss = %v, want 10", v)
	}
	if v := metricFrom(t, pingResult, MetricLatency, "PING"); v == nil || *v < 39.5 || *v > 39.6 {
		t.Fatalf("latency = %v, want about 39.56 ms", v)
	}
	if v := metricFrom(t, pingResult, MetricJitter, "PING"); v == nil || *v < 36.5 || *v > 36.6 {
		t.Fatalf("jitter = %v, want about 36.57 ms", v)
	}
	if v := metricFrom(t, pingResult, MetricMOS, "PING"); v != nil {
		t.Fatalf("ping carries no MOS, got %v", *v)
	}
}

func TestStandardMetricValue_TrafficSim(t *testing.T) {
	for m, want := range map[Metric]float64{MetricPacketLoss: 30, MetricLatency: 19.4, MetricJitter: 0.9, MetricMOS: 4.3} {
		if v := metricFrom(t, trafficResult, m, "TRAFFICSIM"); v == nil || *v != want {
			t.Errorf("%s = %v, want %v", m, v, want)
		}
	}
	// A cycle outside voice mode has no score: the rule must not see 0.
	if v := metricFrom(t, `{"lossPercentage":0,"mos":0}`, MetricMOS, "TRAFFICSIM"); v != nil {
		t.Fatalf("unmeasured MOS read as %v", *v)
	}
}

func TestStandardMetricValue_LegacyKeysAndMisses(t *testing.T) {
	if v := metricFrom(t, `{"packetLoss":7}`, MetricPacketLoss, "PING"); v == nil || *v != 7 {
		t.Fatalf("legacy key not read: %v", v)
	}
	if v := metricFrom(t, `{"addr":"x"}`, MetricPacketLoss, "PING"); v != nil {
		t.Fatalf("missing metric read as %v", *v)
	}
	if v := metricFrom(t, pingResult, MetricPacketLoss, "DNS"); v != nil {
		t.Fatalf("unsupported type read as %v", *v)
	}
}

func TestEvaluateStandardRule_FiresOnRealPayload(t *testing.T) {
	rule := &AlertRule{Metric: MetricPacketLoss, Operator: OperatorGT, Threshold: 5, ThresholdType: ThresholdTypeStatic}
	res := evaluateStandardRule(context.Background(), nil, nil, rule, ProbeContext{ProbeType: "TRAFFICSIM", AgentID: 1, ReporterAgentID: 2}, []byte(trafficResult))
	if res == nil || !res.Triggered || res.Value != 30 {
		t.Fatalf("result = %+v", res)
	}
	if want := "Packet loss on the return path: 30.0% (limit 5.0%)"; res.Message != want {
		t.Fatalf("message = %q, want %q", res.Message, want)
	}
	ok := evaluateStandardRule(context.Background(), nil, nil, rule, ProbeContext{ProbeType: "PING"}, []byte(`{"packet_loss":0}`))
	if ok == nil || ok.Triggered {
		t.Fatalf("clean result = %+v", ok)
	}
}

func TestNoteSample_NeedsARun(t *testing.T) {
	k := streakKey{rule: 990001, probe: 1, reporter: 1}
	if noteSample(k, true, standardRuleStreak) || noteSample(k, true, standardRuleStreak) {
		t.Fatal("fired before the run was long enough")
	}
	if !noteSample(k, true, standardRuleStreak) {
		t.Fatal("did not fire on the third breach in a row")
	}
	// One clean sample breaks the run and does not resolve yet.
	if noteSample(k, false, standardRuleStreak) {
		t.Fatal("resolved on a single clean sample")
	}
	if noteSample(k, true, standardRuleStreak) {
		t.Fatal("a broken run must start again")
	}
	noteSample(k, false, standardRuleStreak)
	noteSample(k, false, standardRuleStreak)
	if !noteSample(k, false, standardRuleStreak) {
		t.Fatal("did not resolve after three clean samples")
	}
}

func TestDirectionSubject(t *testing.T) {
	fwd := ProbeContext{ProbeID: 5, AgentID: 1, ReporterAgentID: 1}
	rev := ProbeContext{ProbeID: 5, AgentID: 1, ReporterAgentID: 2}
	unknown := ProbeContext{ProbeID: 5, AgentID: 1}
	if got := directionSubject(fwd); got != "path:5:1" {
		t.Errorf("forward = %q", got)
	}
	if got := directionSubject(rev); got != "path:5:2" {
		t.Errorf("return = %q", got)
	}
	// A caller that does not know the reporter means the owner's direction.
	if got := directionSubject(unknown); got != "path:5:1" {
		t.Errorf("unknown reporter = %q", got)
	}
	if isReturnPath(fwd) || isReturnPath(unknown) || !isReturnPath(rev) {
		t.Error("isReturnPath misjudged a direction")
	}
}
