package web

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v2"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"netwatcher-controller/internal/agent"
	"netwatcher-controller/internal/probe"
	"netwatcher-controller/internal/share"
	"netwatcher-controller/internal/workspace"
)

// Every value that must stay private in these tests contains this marker.
const secretMark = "s3cr3t"

const (
	shareToken    = "share-token"
	secretURL     = "https://user:s3cr3t-pw@example.com/health?key=s3cr3t-query#s3cr3t-frag"
	publicURLWant = "https://example.com/health"
)

const secretHTTPPayload = `{
	"start_timestamp":"2026-01-01T00:00:00Z","stop_timestamp":"2026-01-01T00:00:01Z",
	"url":"` + secretURL + `","status_code":200,"status_text":"200 OK","total_ms":12.5,
	"headers":{"Set-Cookie":"sid=s3cr3t-cookie"},"content_match":true,"content_match_found":"s3cr3t-body",
	"unknown_field":"s3cr3t-unknown",
	"error":"request failed: Get \"` + secretURL + `\": context deadline exceeded"}`

func newShareTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	// A single connection keeps the in-memory database alive and shared.
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&agent.Agent{}, &probe.Probe{}, &probe.Target{}, &share.ShareLink{}, &workspace.Workspace{}, &workspace.Member{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func mustCreate(t *testing.T, db *gorm.DB, v any) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatal(err)
	}
}

// seedShare creates agent 1 (shared) and agent 2, with probes owned by agent 1
// and probes of agent 2 that target agent 1.
func seedShare(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, id := range []uint{1, 2} {
		mustCreate(t, db, &agent.Agent{ID: id, WorkspaceID: 1, Name: "agent"})
	}
	mustCreate(t, db, &share.ShareLink{Token: shareToken, WorkspaceID: 1, AgentID: 1, ExpiresAt: time.Now().Add(time.Hour)})
	mustCreate(t, db, &workspace.Workspace{ID: 1, Name: "ws", OwnerID: 1})
	mustCreate(t, db, &workspace.Member{WorkspaceID: 1, UserID: 1, Role: workspace.RoleOwner})

	shared := uint(1)
	host := func(s string) []probe.Target { return []probe.Target{{Target: s}} }
	toShared := func() []probe.Target { return []probe.Target{{AgentID: &shared}} }
	httpMeta := `{"method":"GET","url":"` + secretURL + `","expected_status":[200,204],"expected_content":"s3cr3t-content",
		"headers":{"Authorization":"Bearer s3cr3t-header"},"follow_redirects":true}`
	snmpMeta := `{"version":"3","community":"s3cr3t-community","user_name":"s3cr3t-user","auth_password":"s3cr3t-auth","privacy_password":"s3cr3t-priv"}`

	for _, p := range []probe.Probe{
		{ID: 10, AgentID: 1, Type: probe.TypeSNMP, Metadata: datatypes.JSON(snmpMeta), Targets: host("192.0.2.1:161")},
		{ID: 11, AgentID: 1, Type: probe.TypeHTTP, Metadata: datatypes.JSON(httpMeta), Targets: host(secretURL)},
		{ID: 12, AgentID: 1, Type: probe.TypeDNS, Metadata: datatypes.JSON(`{"dns_server":"1.1.1.1:53","record_type":"A","protocol":"udp","extra":"s3cr3t"}`), Targets: host("example.com")},
		{ID: 13, AgentID: 1, Type: probe.TypeTLS, Metadata: datatypes.JSON(`{"target":"user:s3cr3t@example.com/x?k=s3cr3t"}`), Targets: host("user:s3cr3t@example.com/x?k=s3cr3t")},
		// An allowed key must not carry a value of another shape.
		{ID: 14, AgentID: 1, Type: probe.TypeDNS, Metadata: datatypes.JSON(`{"dns_server":{"x":"s3cr3t"},"record_type":["s3cr3t"]}`), Targets: host("example.org")},
		{ID: 20, AgentID: 2, Type: probe.TypeAgent, Metadata: datatypes.JSON(`{"note":"s3cr3t","trafficsim":{"bidirectional":true,"key":"s3cr3t"}}`), Targets: toShared()},
		{ID: 21, AgentID: 2, Type: probe.TypeHTTP, Metadata: datatypes.JSON(httpMeta), Targets: toShared()},
		{ID: 22, AgentID: 2, Type: probe.TypeSNMP, Metadata: datatypes.JSON(snmpMeta), Targets: toShared()},
	} {
		p.WorkspaceID = 1
		p.Enabled = true
		p.IntervalSec = 60
		p.Labels = datatypes.JSON(`{"note":"s3cr3t-label"}`)
		mustCreate(t, db, &p)
	}
}

// seedProbeData stands in for ClickHouse: the read queries are plain SQL that
// SQLite also accepts.
func seedProbeData(t *testing.T, db *gorm.DB) *sql.DB {
	t.Helper()
	ch, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ch.Exec(`CREATE TABLE probe_data (created_at DATETIME, received_at DATETIME, type TEXT, probe_id INTEGER,
		agent_id INTEGER, probe_agent_id INTEGER, triggered INTEGER, triggered_reason TEXT, target TEXT,
		target_agent INTEGER, payload_raw TEXT)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	add := func(typ string, probeID, agentID int, target, payload string) {
		if _, err := ch.Exec(`INSERT INTO probe_data VALUES (?,?,?,?,?,?,1,?,?,0,?)`,
			now, now, typ, probeID, agentID, agentID, "failed: "+secretURL, target, payload); err != nil {
			t.Fatal(err)
		}
	}
	add("HTTP", 11, 1, secretURL, secretHTTPPayload)
	add("HTTP", 11, 1, "", secretHTTPPayload) // the dashboard falls back to the payload URL
	add("HTTP", 21, 2, secretURL, secretHTTPPayload)
	add("TLS", 13, 1, "user:s3cr3t@example.com/x?k=s3cr3t",
		`{"tls_version":"TLS 1.3","error":"invalid target: address user:s3cr3t@example.com/x?k=s3cr3t: missing port in address"}`)
	add("DNS", 12, 1, "example.com", `{"dns_server":"1.1.1.1:53","response_code":"NOERROR","raw_response":";; ANSWER","target":"example.com"}`)
	return ch
}

func getBody(t *testing.T, app *fiber.App, path string) string {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", path, nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: status %d: %s", path, resp.StatusCode, b)
	}
	return string(b)
}

func assertNoSecret(t *testing.T, body string) {
	t.Helper()
	for rest := body; ; {
		i := strings.Index(rest, secretMark)
		if i < 0 {
			return
		}
		t.Errorf("private value in public response: …%s…", rest[max(0, i-50):min(len(rest), i+30)])
		rest = rest[i+len(secretMark):]
	}
}

func TestShareAgentHidesProbeSecrets(t *testing.T) {
	db := newShareTestDB(t)
	seedShare(t, db)
	app := fiber.New()
	RegisterShareRoutes(app, db, nil)

	body := getBody(t, app, "/share/"+shareToken)
	assertNoSecret(t, body)

	type pub struct {
		ID       uint           `json:"id"`
		Enabled  bool           `json:"enabled"`
		Interval int            `json:"interval_sec"`
		Metadata map[string]any `json:"metadata"`
		Targets  []probe.Target `json:"targets"`
	}
	var got struct {
		Probes  []pub `json:"probes"`
		Reverse []struct {
			Probe         pub    `json:"probe"`
			OwnerName     string `json:"owner_agent_name"`
			Bidirectional bool   `json:"bidirectional"`
		} `json:"reverse_probes"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	byID := map[uint]pub{}
	for _, p := range got.Probes {
		byID[p.ID] = p
	}
	if len(byID) != 8 {
		t.Fatalf("got %d probes, want 8 (owned and reverse)", len(byID))
	}

	wantMeta := map[uint]string{
		10: `{}`,
		11: `{"expected_content":true,"expected_status":[200,204],"method":"GET","url":"` + publicURLWant + `"}`,
		12: `{"dns_server":"1.1.1.1:53","protocol":"udp","record_type":"A"}`,
		13: `{}`,
		14: `{}`,
		20: `{"trafficsim":{"bidirectional":true}}`,
		21: `{"expected_content":true,"expected_status":[200,204],"method":"GET","url":"` + publicURLWant + `"}`,
		22: `{}`,
	}
	for id, want := range wantMeta {
		m, _ := json.Marshal(byID[id].Metadata)
		if string(m) != want {
			t.Errorf("probe %d metadata = %s, want %s", id, m, want)
		}
	}
	for id, want := range map[uint]string{10: "192.0.2.1:161", 11: publicURLWant, 12: "example.com", 13: "example.com/x"} {
		p := byID[id]
		if len(p.Targets) != 1 || p.Targets[0].Target != want {
			t.Errorf("probe %d targets = %+v, want %q", id, p.Targets, want)
		}
		if !p.Enabled || p.Interval != 60 {
			t.Errorf("probe %d lost fields the shared pages use: %+v", id, p)
		}
	}
	if len(got.Reverse) != 1 || got.Reverse[0].Probe.ID != 20 || !got.Reverse[0].Bidirectional || got.Reverse[0].OwnerName != "Another agent" {
		t.Fatalf("reverse_probes = %+v", got.Reverse)
	}
	if ts := got.Reverse[0].Probe.Targets; len(ts) != 1 || ts[0].AgentID == nil || *ts[0].AgentID != 1 {
		t.Errorf("reverse probe targets = %+v", ts)
	}
}

func TestShareProbeDataHidesSecrets(t *testing.T) {
	db := newShareTestDB(t)
	seedShare(t, db)
	ch := seedProbeData(t, db)
	app := fiber.New()
	RegisterShareRoutes(app, db, ch)

	for path, want := range map[string]string{
		"/probe-data/11":           `"status_code":200`,
		"/probe-data/11?type=HTTP": publicURLWant,
		"/probe-data/21":           `"total_ms":12.5`, // reverse probe
		"/probe-data/13":           "invalid target: address example.com/x: missing port",
		"/probe-data/12":           `"raw_response":";; ANSWER"`,
		"/http":                    publicURLWant,
		"/dns":                     `"response_code":"NOERROR"`,
	} {
		t.Run(path, func(t *testing.T) {
			body := getBody(t, app, "/share/"+shareToken+path)
			assertNoSecret(t, body)
			if !strings.Contains(body, want) {
				t.Errorf("missing %s in %s", want, body)
			}
			if strings.Contains(body, `"headers"`) {
				t.Error("response headers are public")
			}
		})
	}
}

func TestShareBroadcastHidesSecrets(t *testing.T) {
	hub := &RawShareHub{conns: map[string]*RawShareConn{}, subscriptions: map[uint]map[uint]map[string]struct{}{}}
	conn := &RawShareConn{ID: "c", AgentID: 1, Send: make(chan []byte, 1)}
	hub.Register(conn)
	hub.Subscribe("c", 1, 0)

	data := ProbeDataBroadcast{ProbeID: 11, AgentID: 1, Type: "HTTP", Target: secretURL, Payload: json.RawMessage(secretHTTPPayload)}
	hub.BroadcastToShare(1, data)

	select {
	case msg := <-conn.Send:
		assertNoSecret(t, string(msg))
		if !strings.Contains(string(msg), `"status_code":200`) || !strings.Contains(string(msg), publicURLWant) {
			t.Errorf("unexpected message: %s", msg)
		}
	default:
		t.Fatal("no message sent")
	}
	// The same broadcast also goes to signed-in panels.
	if string(data.Payload) != secretHTTPPayload || data.Target != secretURL {
		t.Error("broadcast data was modified")
	}
}

func TestShareHidesHostAndNetworkResults(t *testing.T) {
	db := newShareTestDB(t)
	seedShare(t, db)
	ch := seedProbeData(t, db)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("userID", uint(1))
		return c.Next()
	})
	RegisterShareRoutes(app, db, ch)
	panelProbeData(app, db, ch)

	hub := &RawShareHub{conns: map[string]*RawShareConn{}, subscriptions: map[uint]map[uint]map[string]struct{}{}}
	conn := &RawShareConn{ID: "c", AgentID: 1, Send: make(chan []byte, 1)}
	hub.Register(conn)
	hub.Subscribe("c", 1, 0)

	const payload = `{"public_address":"198.51.100.7","local_address":"s3cr3t-lan","hostInfo":{"name":"s3cr3t-host"}}`
	for id, typ := range map[uint]probe.Type{40: probe.TypeNetInfo, 41: probe.TypeSysInfo, 42: probe.TypeSNMP} {
		mustCreate(t, db, &probe.Probe{ID: id, WorkspaceID: 1, AgentID: 1, Type: typ, Enabled: true})
		now := time.Now().UTC()
		if _, err := ch.Exec(`INSERT INTO probe_data VALUES (?,?,?,?,1,1,0,'','',0,?)`, now, now, string(typ), id, payload); err != nil {
			t.Fatal(err)
		}
		for _, query := range []string{"", "?type=" + string(typ), "?aggregate=60&type=" + string(typ)} {
			body := getBody(t, app, fmt.Sprintf("/share/%s/probe-data/%d%s", shareToken, id, query))
			assertNoSecret(t, body)
			if strings.Contains(body, `"payload"`) {
				t.Errorf("%s rows are public: %s", typ, body)
			}
		}
		if body := getBody(t, app, fmt.Sprintf("/workspaces/1/probe-data/probes/%d/data", id)); !strings.Contains(body, "s3cr3t-lan") {
			t.Errorf("signed-in %s data changed: %s", typ, body)
		}
		hub.BroadcastToShare(1, ProbeDataBroadcast{ProbeID: id, AgentID: 1, Type: string(typ), Payload: json.RawMessage(payload)})
		if len(conn.Send) != 0 {
			t.Errorf("%s was broadcast: %s", typ, <-conn.Send)
		}
	}

	// The agent header still shows the public address, which comes from NETINFO.
	body := getBody(t, app, "/share/"+shareToken)
	assertNoSecret(t, body)
	if !strings.Contains(body, `"public_ip":"198.51.100.7"`) {
		t.Error("public_ip is missing")
	}
}

func TestSignedInEndpointsKeepFullProbe(t *testing.T) {
	db := newShareTestDB(t)
	seedShare(t, db)
	ch := seedProbeData(t, db)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("userID", uint(1))
		return c.Next()
	})
	RegisterShareRoutes(app, db, ch)
	panelProbes(app, db, nil, nil)
	panelProbeData(app, db, ch)

	getBody(t, app, "/share/"+shareToken)
	for path, want := range map[string][]string{
		"/workspaces/1/agents/1/probes":           {"s3cr3t-community", "s3cr3t-auth", "s3cr3t-header", "s3cr3t-query"},
		"/workspaces/1/agents/1/probes/11":        {"s3cr3t-header", "s3cr3t-query"},
		"/workspaces/1/agents/1/probes/reverse":   {`"note":"s3cr3t"`},
		"/workspaces/1/probe-data/probes/11/data": {"s3cr3t-cookie", "s3cr3t-query"},
		"/workspaces/1/probe-data/agents/1/http":  {"s3cr3t-cookie", "s3cr3t-query"},
	} {
		body := getBody(t, app, path)
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("GET %s: missing %s", path, w)
			}
		}
	}
}

func TestPublicURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                                 "",
		"8.8.8.8":                          "8.8.8.8",
		"example.com:443":                  "example.com:443",
		"2001:db8::1":                      "2001:db8::1",
		"[2001:db8::1]:53":                 "[2001:db8::1]:53",
		"https://example.com":              "https://example.com",
		"https://[2001:db8::1]:8443/a":     "https://[2001:db8::1]:8443/a",
		"https://example.com/@team/app":    "https://example.com/@team/app",
		"https://u:p@example.com:8443/a/b": "https://example.com:8443/a/b",
		"https://u:p%40x@example.com/a":    "https://example.com/a",
		"https://u:p@x@example.com/a":      "https://example.com/a",
		"HTTPS://example.com/a?b=c#d":      "HTTPS://example.com/a",
		"https://example.com?b=u@h":        "https://example.com",
		"https://example.com/#d?b":         "https://example.com/",
		"u:p@example.com/a?b=c":            "example.com/a",
		"https://ftp://u:p@example.com/a":  "https://ftp://example.com/a",
		"https://u:p/x@example.com/a":      redactedURL,
		"https://u:p?x@example.com/a":      redactedURL,
	} {
		if got := publicURL(in); got != want {
			t.Errorf("publicURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPublicText(t *testing.T) {
	for in, want := range map[string]string{
		"dial tcp 192.0.2.1:443: i/o timeout": "dial tcp 192.0.2.1:443: i/o timeout",
		`Get "https://e.com/?a=\"x y": EOF`:   `Get "https://e.com/": EOF`,
		`Get "https://e.com/a b?k=v w": EOF`:  `Get "https://e.com/a b": EOF`,
		"redirect to https://e.com/cb?code=v": "redirect to https://e.com/cb",
		"lookup u:p@e.com: no such host":      "lookup e.com: no such host",
	} {
		if got := publicText(in); got != want {
			t.Errorf("publicText(%q) = %q, want %q", in, got, want)
		}
	}
}
