package probe

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"netwatcher-controller/internal/agent"
	"netwatcher-controller/internal/alert"
)

// Payloads as current agents send them.
const (
	snmpOK = `{"start_timestamp":"2026-01-01T00:00:00Z","stop_timestamp":"2026-01-01T00:00:00.0125Z","query_time_ms":12.5,
		"version":"2c","target":"192.0.2.1:161","profile":"custom","results":[
		{"oid":".1.3.6.1.2.1.1.5.0","value":"switch-1","type":"string","name":".0"},
		{"oid":".1.3.6.1.2.1.31.1.1.1.6.1","value":18446744073709551615,"type":"counter64","name":".1"},
		{"oid":".1.3.6.1.2.1.2.1.0","value":-3,"type":"integer","name":".0"},
		{"oid":".1.3.6.1.4.1.1.0","value":null,"type":"unknown","name":".0"}]}`
	snmpFailed = `{"start_timestamp":"2026-01-01T00:00:00Z","stop_timestamp":"2026-01-01T00:00:20Z","query_time_ms":20000,
		"version":"3","target":"192.0.2.1:161","profile":"system","results":[],"error":"get failed: request timeout (after 3 retries)"}`
)

func snmpTestDB(t *testing.T) (*gorm.DB, *sql.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1) // keeps the in-memory database alive and shared
	t.Cleanup(func() { raw.Close() })
	if err := db.AutoMigrate(&Probe{}, &Target{}, &alert.AlertRule{}, &alert.Alert{}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE agents (id INTEGER, workspace_id INTEGER, name TEXT)`,
		`INSERT INTO agents VALUES (1, 1, 'agent')`,
		// Stands in for ClickHouse: the insert is plain SQL.
		`CREATE TABLE probe_data (created_at DATETIME, received_at DATETIME, type TEXT, probe_id INTEGER, probe_agent_id INTEGER,
			agent_id INTEGER, triggered INTEGER, triggered_reason TEXT, target TEXT, target_agent INTEGER, payload_raw TEXT)`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	p := Probe{ID: 5, WorkspaceID: 1, AgentID: 1, Type: TypeSNMP, Enabled: true, Metadata: datatypes.JSON(`{}`), Labels: datatypes.JSON(`{}`),
		Targets: []Target{{Target: "192.0.2.1"}}}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	return db, raw
}

// registerSNMP installs the handler for one test and restores the registry after.
func registerSNMP(t *testing.T, ch *sql.DB, pg *gorm.DB) {
	t.Helper()
	prev := Default
	Default = NewRegistry()
	t.Cleanup(func() { Default = prev })
	InitWorkers(ch, pg)
}

func TestSNMPResultsAreStoredAsSent(t *testing.T) {
	pg, ch := snmpTestDB(t)
	registerSNMP(t, ch, pg)

	for name, payload := range map[string]string{"values": snmpOK, "failed query": snmpFailed} {
		t.Run(name, func(t *testing.T) {
			if _, err := ch.Exec(`DELETE FROM probe_data`); err != nil {
				t.Fatal(err)
			}
			err := Dispatch(context.Background(), ProbeData{ProbeID: 5, AgentID: 1, ProbeAgentID: 1, Type: TypeSNMP,
				Target: "192.0.2.1", Payload: json.RawMessage(payload)})
			if err != nil {
				t.Fatal(err)
			}
			var typ, target, stored string
			if err := ch.QueryRow(`SELECT type, target, payload_raw FROM probe_data WHERE probe_id = 5`).Scan(&typ, &target, &stored); err != nil {
				t.Fatal(err)
			}
			if typ != "SNMP" || target != "192.0.2.1" {
				t.Errorf("stored type %q, target %q", typ, target)
			}
			if got, want := exactJSON(t, stored), exactJSON(t, payload); !reflect.DeepEqual(got, want) {
				t.Errorf("stored payload differs:\n got %v\nwant %v", got, want)
			}
		})
	}
}

// exactJSON decodes without rounding numbers.
func exactJSON(t *testing.T, s string) any {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &fields); err != nil {
		t.Fatal(err)
	}
	var results []map[string]json.RawMessage
	if err := json.Unmarshal(fields["results"], &results); err != nil {
		t.Fatal(err)
	}
	flat := []string{}
	for _, r := range results {
		flat = append(flat, string(r["oid"])+"="+string(r["value"])+" "+string(r["type"])+" "+string(r["name"]))
	}
	out := map[string]string{}
	for k, v := range fields {
		if k != "results" {
			out[k] = string(v)
		}
	}
	return []any{out, flat}
}

func TestSNMPResponseTimeAlert(t *testing.T) {
	pg, ch := snmpTestDB(t)
	registerSNMP(t, ch, pg)
	rule := alert.AlertRule{WorkspaceID: 1, Name: "slow", Metric: alert.MetricSNMPResponseMs, Operator: alert.OperatorGT,
		Threshold: 1000, ThresholdType: alert.ThresholdTypeStatic, Severity: alert.SeverityWarning, Enabled: true}
	if err := pg.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}

	send := func(payload string) {
		t.Helper()
		if err := Dispatch(context.Background(), ProbeData{ProbeID: 5, AgentID: 1, Type: TypeSNMP, Payload: json.RawMessage(payload)}); err != nil {
			t.Fatal(err)
		}
	}
	active := func() (n int64) {
		pg.Model(&alert.Alert{}).Where("status = ?", alert.StatusActive).Count(&n)
		return n
	}

	send(snmpOK)
	if n := active(); n != 0 {
		t.Fatalf("%d alerts after a fast reply, want 0", n)
	}
	send(snmpFailed)
	if n := active(); n != 1 {
		t.Fatalf("%d alerts after a 20 s timeout, want 1", n)
	}
	send(snmpOK)
	if n := active(); n != 0 {
		t.Fatalf("%d alerts after recovery, want 0", n)
	}
}

func TestSNMPAgentMetadata(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"text":       {`{"version":"3","user_name":"u","oids":"1.3.6.1, .1.3.6.2,\n1.3.6.3 ,"}`, `{"version":"3","user_name":"u","oids":["1.3.6.1",".1.3.6.2","1.3.6.3"]}`},
		"blank text": {`{"version":"2c","community":"c","oids":" , "}`, `{"version":"2c","community":"c"}`},
		"list":       {`{"oids": ["1.3.6.1"], "version": "1"}`, ""},
		"null":       {`{"oids": null}`, ""},
		"missing":    {`{"version": "2c",  "profile": "system"}`, ""},
		"empty":      {`{}`, ""},
		"not JSON":   {`oops`, ""},
		"no value":   {``, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := string(snmpAgentMetadata(datatypes.JSON(tc.in)))
			if tc.want == "" { // unchanged, byte for byte
				if got != tc.in {
					t.Errorf("changed %q to %q", tc.in, got)
				}
				return
			}
			var g, w any
			if err := json.Unmarshal([]byte(got), &g); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.want), &w); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(g, w) {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestAgentsGetSNMPOIDsAsList(t *testing.T) {
	pg, ch := snmpTestDB(t)
	if err := pg.AutoMigrate(&agent.Agent{}); err != nil {
		t.Fatal(err)
	}
	const saved = `{"version":"2c","community":"c","profile":"custom","oids":"1.3.6.1.2.1.1.5.0, 1.3.6.1.2.1.1.3.0"}`
	const httpMeta = `{"url":"https://example.com","oids":"left, alone"}`
	pg.Model(&Probe{}).Where("id = 5").Update("metadata", datatypes.JSON(saved))
	other := Probe{ID: 6, WorkspaceID: 1, AgentID: 1, Type: TypeHTTP, Enabled: true, Metadata: datatypes.JSON(httpMeta), Labels: datatypes.JSON(`{}`),
		Targets: []Target{{Target: "https://example.com"}}}
	if err := pg.Create(&other).Error; err != nil {
		t.Fatal(err)
	}

	probes, err := ListForAgent(context.Background(), pg, ch, 1)
	if err != nil {
		t.Fatal(err)
	}
	sent := map[uint]string{}
	for _, p := range probes {
		sent[p.ID] = string(p.Metadata)
	}
	var meta struct {
		Community string   `json:"community"`
		OIDs      []string `json:"oids"`
	}
	if err := json.Unmarshal([]byte(sent[5]), &meta); err != nil {
		t.Fatalf("agent can't read %s: %v", sent[5], err)
	}
	if meta.Community != "c" || !reflect.DeepEqual(meta.OIDs, []string{"1.3.6.1.2.1.1.5.0", "1.3.6.1.2.1.1.3.0"}) {
		t.Errorf("sent %+v", meta)
	}
	if sent[6] != httpMeta {
		t.Errorf("HTTP settings changed to %s", sent[6])
	}

	var stored Probe
	pg.First(&stored, 5)
	if string(stored.Metadata) != saved {
		t.Errorf("stored settings changed to %s", stored.Metadata)
	}
}
