package mcpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/testutil"
)

func TestMonitorTools(t *testing.T) {
	e := testutil.New(t)
	cfg := configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN})
	if _, err := cfg.Put(context.Background(), configdb.Actor{Name: "test", Via: "cli"}, "locations", "edge-1",
		json.RawMessage(`{"name": "Los Angeles", "region": "overseas"}`), ""); err != nil {
		t.Fatal(err)
	}
	ev := monitor.New(monitor.Deps{Monitors: cfg.Monitors, Locations: func() map[string]string { return map[string]string{"edge-1": "overseas"} }})
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default(),
		WithMonitors(&monitors.Service{Config: cfg, Eval: ev, Bridge: e.Bridge})))
	defer srv.Close()

	read := connect(t, srv.URL, e.Token(t, "reader", "status:read"))
	in := map[string]any{"monitor": map[string]any{"name": "Shop", "type": "http", "target": "https://shop.example.com/", "retries": 1}}
	if res, text := call(t, read, "save_monitor", in); !res.IsError || !strings.Contains(text, "config:write") {
		t.Fatalf("a reader cannot save: %s", text)
	}
	write := connect(t, srv.URL, e.Token(t, "codex", "status:read", "config:write"))
	res, text := call(t, write, "save_monitor", in)
	if res.IsError || !strings.Contains(text, `"id":"shop"`) || !strings.Contains(text, `"via":"mcp"`) {
		t.Fatalf("save_monitor: %s", text)
	}
	cache := map[string]any{"monitor": map[string]any{"name": "Cache", "type": "redis", "target": "cache.example.com:6380",
		"redis": map[string]any{"tls": true, "username": "probe", "password_file": "cache"}}}
	if res, text := call(t, write, "save_monitor", cache); res.IsError || !strings.Contains(text, `"password_file":"cache"`) {
		t.Errorf("save_monitor of a redis monitor: %s", text)
	}
	if res, text := call(t, write, "delete_monitor", map[string]any{"id": "cache"}); res.IsError {
		t.Errorf("delete_monitor: %s", text)
	}
	health := map[string]any{"monitor": map[string]any{"name": "Orders", "type": "grpc", "target": "orders.example.com:50051",
		"grpc": map[string]any{"plaintext": true, "service": "shop.Orders"}}}
	if res, text := call(t, write, "save_monitor", health); res.IsError || !strings.Contains(text, `"plaintext":true`) {
		t.Errorf("save_monitor of a grpc monitor: %s", text)
	}
	container := map[string]any{"monitor": map[string]any{"name": "Web container", "type": "docker", "target": "web", "locations": []string{"edge-1"}}}
	if res, text := call(t, write, "save_monitor", container); res.IsError || !strings.Contains(text, `"type":"docker"`) {
		t.Errorf("save_monitor of a docker monitor: %s", text)
	}
	for _, id := range []string{"orders", "web-container"} {
		if res, text := call(t, write, "delete_monitor", map[string]any{"id": id}); res.IsError {
			t.Errorf("delete_monitor %s: %s", id, text)
		}
	}
	bad := map[string]any{"monitor": map[string]any{"id": "shop", "type": "http", "target": "nonsense"}}
	if res, text := call(t, write, "save_monitor", bad); !res.IsError || !strings.Contains(text, "config.invalid") {
		t.Errorf("an invalid change: %s", text)
	}
	if res, text := call(t, read, "list_monitors", map[string]any{"q": "shop"}); res.IsError || !strings.Contains(text, `"total":1`) || !strings.Contains(text, `"status":"unknown"`) ||
		!strings.Contains(text, `"maintenance":[]`) || !strings.Contains(text, `"firing":{"critical":1`) || !strings.Contains(text, `"ready":true`) {
		t.Errorf("list_monitors: %s", text)
	}
	if res, text := call(t, read, "get_monitor", map[string]any{"id": "shop"}); res.IsError || !strings.Contains(text, `"stats":{`) || !strings.Contains(text, `"name":"Los Angeles"`) {
		t.Errorf("get_monitor: %s", text)
	}
	if res, text := call(t, read, "get_monitor", map[string]any{"id": "nope"}); !res.IsError || !strings.Contains(text, "monitor.not_found") {
		t.Errorf("unknown monitor: %s", text)
	}
	ev.Observe([]monitor.Result{{Monitor: "shop", Location: "edge-1", At: time.Now(), OK: true}})
	if res, text := call(t, read, "clear_monitor_stats", map[string]any{"id": "shop"}); !res.IsError || !strings.Contains(text, "config:write") {
		t.Errorf("a reader cannot clear statistics: %s", text)
	}
	if res, text := call(t, write, "clear_monitor_stats", map[string]any{"id": "shop"}); res.IsError || !strings.Contains(text, `"checks_24h":0`) ||
		len(ev.Heartbeats("shop", "", 10)) != 0 {
		t.Errorf("clear_monitor_stats: %s", text)
	}
	if es := e.Store.AuditLog(1); len(es) != 1 || es[0].Action != "monitor_clear_stats" || es[0].Via != "mcp" {
		t.Errorf("audited: %+v", es)
	}
	if res, text := call(t, write, "delete_monitor", map[string]any{"id": "shop", "note": "closed"}); res.IsError || !strings.Contains(text, `"action":"delete"`) {
		t.Errorf("delete_monitor: %s", text)
	}
}
