package probe

import "testing"

func TestHistoryLayout(t *testing.T) {
	cases := []struct {
		lookback, buckets, sec int
	}{
		{15, 15, 60},
		{30, 30, 60},
		{60, 24, 150},
		{1440, 24, 3600},
	}
	for _, c := range cases {
		b, s := historyLayout(c.lookback)
		if b != c.buckets || s != c.sec {
			t.Errorf("historyLayout(%d) = (%d, %d), want (%d, %d)", c.lookback, b, s, c.buckets, c.sec)
		}
	}
}

func TestApplyHistory(t *testing.T) {
	agents := map[uint]agentInfo{
		1: {ID: 1, Name: "nyc"},
		2: {ID: 2, Name: "lon", PublicIPOverride: "203.0.113.2"},
	}
	entries := []ConnectivityMatrixEntry{
		{SourceAgentID: 1, TargetID: "agent:2"},
		{SourceAgentID: 1, TargetID: "8.8.8.8"},
		{SourceAgentID: 2, TargetID: "1.1.1.1"},
	}
	rows := []historyRow{
		// agent:2 via target_agent, healthy in bucket 0
		{AgentID: 1, Target: "203.0.113.2:5000", TargetAgent: 2, Type: "PING", Bucket: 0, Latency: 20, Loss: 0, Count: 2},
		// same link resolved via public IP fallback; ICMP dead but UDP fine -> blocked
		{AgentID: 1, Target: "203.0.113.2", Type: "PING", Bucket: 1, Latency: 0, Loss: 100, Count: 1},
		{AgentID: 1, Target: "203.0.113.2", Type: "TRAFFICSIM", Bucket: 1, Latency: 30, Loss: 0, Count: 1},
		// destination: degraded latency; bucket index past the end is clamped to the last bucket
		{AgentID: 1, Target: "8.8.8.8", Type: "PING", Bucket: 3, Latency: 450, Loss: 0, Count: 1},
		// two raw rows in one bucket merge by sample weight: (10*3 + 50*1)/4 = 20ms
		{AgentID: 1, Target: "8.8.8.8", Type: "PING", Bucket: 0, Latency: 10, Loss: 0, Count: 3},
		{AgentID: 1, Target: "8.8.8.8:53", Type: "PING", Bucket: 0, Latency: 50, Loss: 0, Count: 1},
		// unknown source agent is ignored
		{AgentID: 99, Target: "1.1.1.1", Type: "PING", Bucket: 0, Latency: 5, Count: 1},
	}

	applyHistory(rows, 3, agents, agentAddressIndex(agents, nil), entries)

	a2a := entries[0].History
	if len(a2a) != 3 {
		t.Fatalf("agent link history len = %d, want 3", len(a2a))
	}
	if a2a[0].S != "healthy" || a2a[1].S != "blocked" || a2a[2].S != "" {
		t.Errorf("agent link statuses = %q %q %q, want healthy blocked \"\"", a2a[0].S, a2a[1].S, a2a[2].S)
	}

	dest := entries[1].History
	if dest[0].S != "healthy" || dest[0].L != 20 {
		t.Errorf("dest bucket 0 = %+v, want healthy at 20ms", dest[0])
	}
	if dest[2].S != "degraded" {
		t.Errorf("dest clamped bucket = %+v, want degraded", dest[2])
	}

	if entries[2].History != nil {
		t.Errorf("entry with no rows should have nil history, got %+v", entries[2].History)
	}
}

func TestAgentGeoFromNetInfo(t *testing.T) {
	if agentGeoFromNetInfo(nil) != nil {
		t.Error("nil payload should give nil geo")
	}
	zero := &netInfoPayload{Geo: &GeoInfo{City: "Nowhere"}}
	if agentGeoFromNetInfo(zero) != nil {
		t.Error("(0,0) coordinates should be treated as unknown")
	}
	bad := &netInfoPayload{Geo: &GeoInfo{Latitude: 120, Longitude: 10}}
	if agentGeoFromNetInfo(bad) != nil {
		t.Error("out-of-range latitude should be rejected")
	}
	legacy := &netInfoPayload{Lat: "40.7128", Long: "-74.0060"}
	legacy.NormalizeFromLegacy()
	g := agentGeoFromNetInfo(legacy)
	if g == nil || g.Lat != 40.7128 || g.Lon != -74.006 {
		t.Errorf("legacy lat/long not used: %+v", g)
	}
}
