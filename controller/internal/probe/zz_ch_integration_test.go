package probe

// TEMPORARY integration check against a live ClickHouse (NW_CH_IT=host:port).

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
)

func TestCHIntegrationWorkspaceMetrics(t *testing.T) {
	addr := os.Getenv("NW_CH_IT")
	if addr == "" {
		t.Skip("NW_CH_IT not set")
	}
	ch := clickhouse.OpenDB(&clickhouse.Options{Addr: []string{addr}, Settings: clickhouse.Settings{"max_execution_time": 60}})
	ctx := context.Background()
	ch.ExecContext(ctx, "DROP TABLE IF EXISTS probe_data")
	if err := MigrateCH(ctx, ch, 90); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Now().UTC()
	ins := func(at time.Time, typ string, probe, agent uint, target string, targetAgent uint, payload string) {
		_, err := ch.ExecContext(ctx, fmt.Sprintf(`INSERT INTO probe_data (created_at, type, probe_id, probe_agent_id, agent_id, triggered, triggered_reason, target, target_agent, payload_raw) VALUES (%s, '%s', %d, %d, %d, false, '', '%s', %d, '%s')`,
			chQuoteTime(at), typ, probe, agent, agent, target, targetAgent, payload))
		if err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	for i := 0; i < 5; i++ {
		at := now.Add(-time.Duration(i) * time.Minute)
		ins(at, "PING", 1, 1, "10.0.0.2", 2, `{"avg_rtt":20000000,"std_dev_rtt":1000000,"packet_loss":1,"packets_sent":10,"packets_recv":9}`)
		ins(at, "TRAFFICSIM", 2, 1, "10.0.0.2:5000", 2, `{"averageRTT":12.5,"lossPercentage":0.5}`)
		ins(at, "MTR", 3, 1, "10.0.0.2", 2, `{"report":{"info":{"target":{"ip":"10.0.0.2","hostname":""}},"hops":[{"hosts":[{"ip":"1.1.1.1"}],"avg":"5.0","loss_pct":"0.0","stddev":"0.5"},{"hosts":[{"ip":"10.0.0.2"}],"avg":"25.0","loss_pct":"1.0","stddev":"2.0"}]}}`)
	}
	ins(now, "NETINFO", 4, 1, "", 0, `{"public_address":"203.0.113.1","geo":{"latitude":51.5,"longitude":-0.1,"city":"London","country":"GB"}}`)

	from := now.Add(-time.Hour)
	ping, err := getWorkspacePingMetrics(ctx, ch, []uint{1, 2}, from)
	t.Logf("ping=%+v err=%v", ping, err)
	ts, err := getWorkspaceTrafficSimMetrics(ctx, ch, []uint{1, 2}, from)
	t.Logf("trafficsim=%+v err=%v", ts, err)
	mtr, err := getWorkspaceMTRMetrics(ctx, ch, nil, []uint{1, 2}, from)
	t.Logf("mtr=%+v err=%v", mtr, err)
	ni := getLatestNetInfoForAgents(ctx, ch, []uint{1}, from)
	t.Logf("netinfo=%v", ni[1] != nil && ni[1].Geo != nil)
	pv, err := fetchPingVoiceMetrics(ctx, ch, []uint{1}, 1, from, now.Add(time.Minute))
	t.Logf("pingvoice=%+v err=%v", pv, err)
	mv, err := fetchMtrVoiceMetrics(ctx, ch, []uint{1}, 3, from, now.Add(time.Minute))
	t.Logf("mtrvoice=%+v err=%v", mv, err)
}

func TestCHIntegrationLogsErrors(t *testing.T) {
	addr := os.Getenv("NW_CH_IT")
	if addr == "" {
		t.Skip("NW_CH_IT not set")
	}
	ch := clickhouse.OpenDB(&clickhouse.Options{Addr: []string{addr}})
	ctx := context.Background()
	ch.ExecContext(ctx, "RENAME TABLE probe_data TO probe_data_hidden")
	defer ch.ExecContext(ctx, "RENAME TABLE probe_data_hidden TO probe_data")
	_, err := getWorkspacePingMetrics(ctx, ch, []uint{1}, time.Now().Add(-time.Hour))
	t.Logf("err=%v", err)
	_, err = fetchPingVoiceMetrics(ctx, ch, []uint{1}, 1, time.Now().Add(-time.Hour), time.Time{})
	t.Logf("err=%v", err)
}
