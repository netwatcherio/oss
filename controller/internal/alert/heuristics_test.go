package alert

import (
	"math"
	"testing"
	"time"
)

func TestMemoryUsageIgnoresPageCache(t *testing.T) {
	// 16 GB host, 13 GB "used" of which most is cache: 13.6 GB is available.
	m := ExtractSysInfoMetrics(&SysInfoPayload{MemoryInfo: HostMemoryInfo{
		TotalBytes: 16_000, UsedBytes: 13_000, AvailableBytes: 13_600,
	}})
	if math.Abs(m.MemoryUsage-15) > 0.01 {
		t.Errorf("memory usage = %.1f, want 15.0", m.MemoryUsage)
	}
	// Agents that do not send "available" fall back to used/total.
	m = ExtractSysInfoMetrics(&SysInfoPayload{MemoryInfo: HostMemoryInfo{TotalBytes: 16_000, UsedBytes: 8_000}})
	if m.MemoryUsage != 50 {
		t.Errorf("fallback memory usage = %.1f, want 50", m.MemoryUsage)
	}
}

func TestCPUUsageIsMeasuredBetweenResults(t *testing.T) {
	const probe = 424242
	first := CPUTimes{User: 1000, System: 500, Idle: 98_500}
	if _, ok := cpuUsageSinceLast(probe, first); ok {
		t.Fatal("first result must have no usage: there is nothing to compare with")
	}
	// 100 more ticks, 90 of them busy: 90%, not the 2.4% average since boot.
	second := CPUTimes{User: 1060, System: 530, Idle: 98_510}
	usage, ok := cpuUsageSinceLast(probe, second)
	if !ok || math.Abs(usage-90) > 0.01 {
		t.Fatalf("usage = %.2f ok=%v, want 90", usage, ok)
	}
	// A second rule evaluating the same result gets the same answer.
	if again, ok := cpuUsageSinceLast(probe, second); !ok || again != usage {
		t.Errorf("repeat = %.2f ok=%v", again, ok)
	}
	// Counters going backwards means a reboot: no value, start again.
	if _, ok := cpuUsageSinceLast(probe, CPUTimes{User: 5, Idle: 50}); ok {
		t.Error("reboot must not produce a usage figure")
	}
}

func TestDynamicThresholdKeepsAMargin(t *testing.T) {
	steady := &BaselineStats{Mean: 10, StdDev: 0.1, P95: 10.2, Count: 5000}
	rule := &AlertRule{Metric: MetricLatency, Operator: OperatorGT, ThresholdType: ThresholdTypeDynamicStddev, StddevMultiplier: 2}
	// 2 sigma would be 10.2 ms: a 0.3 ms wobble would alert. The floor is 5 ms.
	if got := ComputeDynamicThreshold(steady, rule); got != 15 {
		t.Errorf("stddev threshold = %.2f, want 15", got)
	}
	noisy := &BaselineStats{Mean: 40, StdDev: 12, Count: 5000}
	if got := ComputeDynamicThreshold(noisy, rule); got != 64 {
		t.Errorf("noisy threshold = %.2f, want 64", got)
	}
	// Call quality is abnormal on the low side.
	mos := &AlertRule{Metric: MetricMOS, Operator: OperatorLT, ThresholdType: ThresholdTypeDynamicStddev, StddevMultiplier: 2}
	if got := ComputeDynamicThreshold(&BaselineStats{Mean: 4.3, StdDev: 0.01}, mos); math.Abs(got-4.085) > 0.001 {
		t.Errorf("mos threshold = %.3f, want 4.085", got)
	}
}

func TestBaselineMargin(t *testing.T) {
	if got := baselineMargin(MetricPacketLoss, 0); got != 1 {
		t.Errorf("loss margin on a clean path = %.2f, want 1 point", got)
	}
	if got := baselineMargin(MetricLatency, 200); got != 40 {
		t.Errorf("latency margin at 200 ms = %.2f, want 40", got)
	}
}

func TestRouteSettlesAfterHoldingUnbroken(t *testing.T) {
	const probe = 515151
	t0 := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if routeSettled(probe, "b", t0) {
		t.Fatal("a route just seen has not settled")
	}
	if routeSettled(probe, "b", t0.Add(5*time.Hour)) {
		t.Fatal("settled too early")
	}
	// Flapping to another route restarts the clock.
	if routeSettled(probe, "c", t0.Add(5*time.Hour+time.Minute)) {
		t.Fatal("a different route cannot be settled")
	}
	if routeSettled(probe, "c", t0.Add(10*time.Hour)) {
		t.Fatal("clock was not restarted by the flap")
	}
	if !routeSettled(probe, "c", t0.Add(11*time.Hour+2*time.Minute)) {
		t.Fatal("route held six hours and did not settle")
	}
}

func TestStreakNeeded(t *testing.T) {
	cases := []struct {
		kind  string
		route bool
		want  int
	}{
		{"PING", false, 3}, {"TRAFFICSIM", false, 3}, {"SYSINFO", false, 3},
		{"MTR", false, 2}, {"DNS", false, 2}, {"HTTP", false, 2},
		{"MTR", true, 1}, {"TLS", false, 1}, {"SNMP", false, 1},
	}
	for _, c := range cases {
		if got := streakNeeded(c.kind, c.route); got != c.want {
			t.Errorf("streakNeeded(%s, %v) = %d, want %d", c.kind, c.route, got, c.want)
		}
	}
}

func TestFailedHTTPRequestTripsAnyHTTPRule(t *testing.T) {
	rule := &AlertRule{Metric: MetricHTTPStatus, Operator: OperatorGTE, Threshold: 400}
	payload := []byte(`{"status_code":0,"error":"dial tcp: connection refused"}`)
	res := evaluateHttpRule(nil, nil, nil, rule, ProbeContext{ProbeType: "HTTP"}, payload)
	if res == nil || !res.Triggered {
		t.Fatalf("a request that got no response must trip the rule: %+v", res)
	}
	if res.Message != "HTTP request failed: dial tcp: connection refused" {
		t.Errorf("message = %q", res.Message)
	}
	ok := []byte(`{"status_code":200,"first_byte_ms":40,"total_ms":50}`)
	if res := evaluateHttpRule(nil, nil, nil, rule, ProbeContext{ProbeType: "HTTP"}, ok); res == nil || res.Triggered {
		t.Errorf("a 200 must not trip a >= 400 rule: %+v", res)
	}
}
