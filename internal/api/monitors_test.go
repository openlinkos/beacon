package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/testutil"
)

func setupMonitors(t *testing.T) (*testutil.Env, client, *monitor.Evaluator) {
	t.Helper()
	e := testutil.New(t)
	cfg := configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN})
	if _, err := cfg.Put(context.Background(), configdb.Actor{Name: "test", Via: "cli"}, "locations", "edge-1",
		json.RawMessage(`{"name": "Los Angeles", "region": "overseas"}`), ""); err != nil {
		t.Fatal(err)
	}
	ev := monitor.New(monitor.Deps{Monitors: cfg.Monitors, Locations: func() map[string]string { return map[string]string{"edge-1": "overseas"} },
		Store: e.Store})
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Config: cfg,
		Monitors: &monitors.Service{Config: cfg, Eval: ev, Bridge: e.Bridge}}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return e, client{t, srv}, ev
}

func TestMonitorRoutes(t *testing.T) {
	t.Parallel()
	e, c, ev := setupMonitors(t)
	read := e.Token(t, "reader", "status:read")
	write := e.Token(t, "claude-code", "status:read", "config:write")

	if code, out := c.do("POST", "/api/v1/monitors", read, `{"name": "Web", "type": "http", "target": "https://example.com/"}`); code != 403 || out["code"] != "auth.scope" {
		t.Fatalf("a reader cannot add one: %d %v", code, out)
	}
	code, out := c.do("POST", "/api/v1/monitors?note=new+site", write, `{"name": "Example Web", "type": "http", "target": "https://example.com/",
		"interval": 30, "retries": 1, "tags": [{"name": "prod", "value": "eu"}], "http": {"keyword": "Welcome"}}`)
	if code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	m := out["monitor"].(map[string]any)
	if m["id"] != "example-web" || m["timeout"] != float64(20) || m["state"].(map[string]any)["status"] != "unknown" {
		t.Fatalf("created: %v", m)
	}
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"id": "example-web", "type": "http", "target": "https://example.com/"}`); code != 409 || out["code"] != "config.conflict" {
		t.Errorf("an id in use: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"type": "http", "target": "ftp://example.com/"}`); code != 422 || out["code"] != "config.invalid" ||
		!strings.Contains(out["error"].(string), "target") {
		t.Errorf("a bad target: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"type": "http", "target": "https://example.com/", "colour": "red"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an unknown field: %d %v", code, out)
	}
	// a database monitor: its settings, a password only as a file name
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"id": "orders-db", "type": "postgres", "target": "db.example.com",
		"postgres": {"tls": true, "username": "probe", "database": "orders", "password_file": "orders-db", "query": "SELECT 1", "expected": "1"}}`); code != 201 ||
		out["monitor"].(map[string]any)["postgres"].(map[string]any)["expected"] != "1" {
		t.Errorf("postgres: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/monitors/orders-db", write, ""); code != 200 {
		t.Errorf("delete: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"type": "mysql", "target": "db.example.com", "mysql": {"username": "probe", "password_file": "/etc/mysql/pw"}}`); code != 422 ||
		!strings.Contains(out["error"].(string), "secrets directory") {
		t.Errorf("a password path: %d %v", code, out)
	}
	// gRPC health with metadata; a container on a location's own host
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"id": "orders-grpc", "type": "grpc", "target": "orders.example.com:443",
		"grpc": {"service": "shop.Orders", "metadata": {"x-tenant": "blue"}}}`); code != 201 ||
		out["monitor"].(map[string]any)["grpc"].(map[string]any)["metadata"].(map[string]any)["x-tenant"] != "blue" {
		t.Errorf("grpc: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"id": "web-container", "type": "docker", "target": "web", "locations": ["edge-1"]}`); code != 201 {
		t.Errorf("docker: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"type": "docker", "target": "web"}`); code != 422 ||
		!strings.Contains(out["error"].(string), "locations") {
		t.Errorf("a docker monitor everywhere: %d %v", code, out)
	}
	for _, id := range []string{"orders-grpc", "web-container"} {
		if code, out := c.do("DELETE", "/api/v1/monitors/"+id, write, ""); code != 200 {
			t.Errorf("delete %s: %d %v", id, code, out)
		}
	}
	// a push monitor gets its token once
	code, out = c.do("POST", "/api/v1/monitors", write, `{"id": "backup", "type": "push", "interval": 3600}`)
	tok, _ := out["push_token"].(map[string]any)
	if code != 201 || tok == nil || !strings.HasPrefix(tok["secret"].(string), "lbt_") || out["monitor"].(map[string]any)["push_path"] != "/api/v1/push/{token}" {
		t.Fatalf("push monitor: %d %v", code, out)
	}

	// results arrive; the list, the detail, the checks and the figures show them
	now := time.Now()
	ev.Observe([]monitor.Result{{Monitor: "example-web", Location: "edge-1", At: now.Add(-time.Minute), OK: true, Latency: 80 * time.Millisecond},
		{Monitor: "example-web", Location: "edge-1", At: now, OK: false, Reason: "keyword"}})
	code, out = c.do("GET", "/api/v1/monitors?beats=10", read, "")
	if code != 200 || out["total"] != float64(2) || out["counts"].(map[string]any)["pending"] != float64(1) {
		t.Fatalf("list: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/monitors?status=pending&tag=prod:eu&q=example", read, ""); code != 200 || len(out["monitors"].([]any)) != 1 {
		t.Errorf("filters: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/monitors?status=sideways", read, ""); code != 400 {
		t.Errorf("a bad status: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/monitors/example-web", read, "")
	if code != 200 || len(out["location_results"].([]any)) != 1 || out["location_results"].([]any)[0].(map[string]any)["name"] != "Los Angeles" ||
		len(out["state"].(map[string]any)["beats"].([]any)) != 2 {
		t.Fatalf("detail: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/monitors/example-web/heartbeats?limit=1", read, ""); code != 200 ||
		out["heartbeats"].([]any)[0].(map[string]any)["reason"] != "keyword" {
		t.Errorf("heartbeats: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/monitors/example-web/stats?range=1h", read, ""); code != 200 ||
		out["response_time"].(map[string]any)["source"] != "beacon" || out["stats"].(map[string]any)["checks_24h"] != float64(2) {
		t.Errorf("stats: %d %v", code, out)
	}
	if code, _ := c.do("GET", "/api/v1/monitors/example-web/stats?range=2y", read, ""); code != 400 {
		t.Errorf("a bad range: %d", code)
	}
	if code, out := c.do("GET", "/api/v1/monitors/example-web/events", read, ""); code != 200 || len(out["events"].([]any)) != 1 {
		t.Errorf("events: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/monitors/events", read, ""); code != 200 || out["events"].([]any)[0].(map[string]any)["monitor"] != "example-web" {
		t.Errorf("recent events: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/monitors/nothing", read, ""); code != 404 || out["code"] != "monitor.not_found" {
		t.Errorf("not found: %d %v", code, out)
	}
	// clearing the statistics: config:write, recorded, and the state stays
	if code, out := c.do("DELETE", "/api/v1/monitors/example-web/stats", read, ""); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("a reader cannot clear statistics: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/monitors/nothing/stats", write, ""); code != 404 || out["code"] != "monitor.not_found" {
		t.Errorf("clear a monitor that is not there: %d %v", code, out)
	}
	code, out = c.do("DELETE", "/api/v1/monitors/example-web/stats", write, "")
	if code != 200 || out["state"].(map[string]any)["status"] != "pending" || out["stats"].(map[string]any)["checks_24h"] != float64(0) ||
		len(out["events"].([]any)) != 0 || out["state"].(map[string]any)["beats"] != nil {
		t.Errorf("clear statistics: %d %v", code, out)
	}
	if es := e.Store.AuditLog(5); len(es) == 0 || es[0].Action != "monitor_clear_stats" || es[0].Target != "example-web" || es[0].Actor != "claude-code" {
		t.Errorf("audited: %+v", es)
	}
	ev.Observe([]monitor.Result{{Monitor: "example-web", Location: "edge-1", At: now.Add(time.Second), OK: false, Reason: "keyword"}})

	// changes
	if code, out := c.do("PATCH", "/api/v1/monitors/example-web", write, `{"interval": 60, "http": {"keyword_absent": true}}`); code != 200 ||
		out["monitor"].(map[string]any)["interval"] != float64(60) || out["monitor"].(map[string]any)["http"].(map[string]any)["keyword"] != "Welcome" {
		t.Errorf("patch: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/monitors/example-web", write, `{"id": "renamed"}`); code != 400 {
		t.Errorf("an id cannot change: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/monitors/example-web?if_version=1", write, `{"type": "http", "target": "https://example.com/"}`); code != 409 {
		t.Errorf("a stale version: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/monitors/example-web/pause", write, ""); code != 200 || out["paused"] != true ||
		out["state"].(map[string]any)["status"] != "paused" {
		t.Errorf("pause: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/monitors/example-web/resume", write, ""); code != 200 || out["paused"] != nil {
		t.Errorf("resume: %d %v", code, out)
	}
	code, out = c.do("POST", "/api/v1/monitors/example-web/clone", write, "")
	if code != 201 || out["monitor"].(map[string]any)["id"] != "example-web-copy" || out["monitor"].(map[string]any)["paused"] != true {
		t.Fatalf("clone: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/monitors/bulk", write, `{"action": "delete", "ids": ["example-web-copy"]}`); code != 200 || out["action"] != "delete" {
		t.Errorf("bulk delete: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/monitors/backup/push-token", write, ""); code != 200 || !strings.HasPrefix(out["push_path"].(string), "/api/v1/push/lbt_") {
		t.Errorf("rotate push token: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/tags", read, ""); code != 200 || out["tags"].([]any)[0].(map[string]any)["monitors"] != float64(1) {
		t.Errorf("tags: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/tags/prod", write, `{"name": "production", "color": "#112233"}`); code != 200 {
		t.Errorf("rename a tag: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/monitors/backup", write, ""); code != 200 {
		t.Errorf("delete: %d %v", code, out)
	}
	if e.Bridge.HasPushToken("backup") {
		t.Error("a removed push monitor's token is revoked")
	}
	if code, out := c.do("POST", "/api/v1/probe-now", e.Token(t, "prober", "alerts:write"), `{"service": "example-web"}`); code != 503 || out["code"] != "probe.unavailable" {
		t.Errorf("probe now without probes to ask: %d %v", code, out)
	}
}

// A healing rule's services are chosen from the monitors, by name, and what alerts name besides.
func TestRuleServices(t *testing.T) {
	t.Parallel()
	e, c, _ := setupMonitors(t)
	admin := e.Token(t, "admin", "status:read", "accounts:write", "config:write")
	if code, out := c.do("POST", "/api/v1/monitors", admin, `{"id": "pay", "name": "Payments", "type": "http", "target": "https://example.com/"}`); code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	code, out := c.do("GET", "/api/v1/healing-rules", admin, "")
	list, _ := out["services"].([]any)
	if code != 200 || len(list) == 0 || list[0].(map[string]any)["service"] != "pay" || list[0].(map[string]any)["name"] != "Payments" {
		t.Fatalf("services: %d %v", code, out)
	}
	for _, s := range list[1:] {
		if s := s.(map[string]any); s["service"] == "pay" || s["service"] == "" || s["name"] != nil {
			t.Errorf("a service only alerts name: %v", s)
		}
	}
}
