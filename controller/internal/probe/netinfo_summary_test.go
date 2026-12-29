package probe

import "testing"

func TestSummariseNetInfo(t *testing.T) {
	got := summariseNetInfo(map[uint]*netInfoPayload{
		1: {PublicAddress: "203.0.113.7", InternetProvider: "Legacy ISP"},
		2: {PublicAddress: "203.0.113.8", InternetProvider: "Legacy ISP", Geo: &GeoInfo{ISP: "Geo ISP"}},
		3: nil,
	})
	if len(got) != 2 {
		t.Fatalf("want 2 summaries, got %d", len(got))
	}
	if got[1].InternetProvider != "Legacy ISP" || got[1].PublicAddress != "203.0.113.7" {
		t.Errorf("agent 1: %+v", got[1])
	}
	// The newer geo field wins over the legacy one.
	if got[2].InternetProvider != "Geo ISP" {
		t.Errorf("agent 2: %+v", got[2])
	}
}
