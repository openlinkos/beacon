package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

func TestMonitorTools(t *testing.T) {
	t.Parallel()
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
	latest := func() (note string, entry store.AuditEntry) {
		t.Helper()
		changes, err := cfg.History(configdb.HistoryFilter{Limit: 1})
		if err != nil || len(changes) != 1 {
			t.Fatalf("the history: %v %v", changes, err)
		}
		return changes[0].Note, e.Store.AuditLog(1)[0]
	}
	// The reason is on record for the run, and is the note where none is given.
	if res, text := call(t, write, "save_monitor", map[string]any{"monitor": map[string]any{"id": "shop", "name": "Shop", "type": "http", "target": "https://shop.example.com/"}, "reason": "The shop moved", "run": "move-1"}); res.IsError {
		t.Errorf("save_monitor with a reason: %s", text)
	}
	if note, a := latest(); a.Action != "config_put" || a.Reason != "The shop moved" || a.Run != "move-1" || note != "The shop moved" {
		t.Errorf("the change: %q %+v", note, a)
	}
	if res, text := call(t, write, "save_monitor", map[string]any{"monitor": map[string]any{"id": "shop", "name": "Shop", "type": "http", "target": "https://shop.example.com/a"}, "reason": "The shop moved", "note": "New page"}); res.IsError {
		t.Errorf("save_monitor with a note: %s", text)
	}
	if note, a := latest(); a.Reason != "The shop moved" || note != "New page" {
		t.Errorf("the change with a note: %q %+v", note, a)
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
	for _, c := range []struct { // what is left out: when to warn, and how many pushes may be missed
		monitor map[string]any
		want    string
	}{
		{map[string]any{"id": "tmp", "type": "rdap", "target": "example.com", "interval": 3600}, `"cert_expiry_days":30`},
		{map[string]any{"id": "tmp", "type": "rdap", "target": "example.com", "interval": 3600, "cert_expiry_days": 0}, `"cert_expiry_days":0`},
		{map[string]any{"id": "tmp", "type": "http", "target": "https://example.com/"}, `"cert_expiry_days":14`},
		{map[string]any{"id": "tmp", "type": "push", "interval": 86400}, `"retries":0`},
	} {
		if res, text := call(t, write, "save_monitor", map[string]any{"monitor": c.monitor}); res.IsError || !strings.Contains(text, c.want) {
			t.Errorf("save_monitor of %v without %s: %s", c.monitor, c.want, text)
		}
		if res, text := call(t, write, "delete_monitor", map[string]any{"id": "tmp"}); res.IsError {
			t.Errorf("delete_monitor: %s", text)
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
	if res, text := call(t, write, "delete_monitor", map[string]any{"id": "shop", "note": "closed"}); res.IsError || !strings.Contains(text, `"action":"delete"`) {
		t.Errorf("delete_monitor: %s", text)
	}
}

// schedule_maintenance plans, changes with id at the version last seen, and ends with end.
func TestScheduleMaintenanceTool(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	cfg := configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN})
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default(), WithMonitors(&monitors.Service{Config: cfg, Bridge: e.Bridge})))
	defer srv.Close()
	c := connect(t, srv.URL, e.Token(t, "codex", "status:read", "maintenance:write"))
	res, text := call(t, c, "schedule_maintenance", map[string]any{"monitors": []string{"shop"}, "title": "Backup", "strategy": "manual"})
	ws := e.Bridge.MaintenanceWindows()
	if res.IsError || len(ws) != 1 {
		t.Fatalf("plan: %s", text)
	}
	change := map[string]any{"id": ws[0].ID, "if_version": 1, "monitors": []string{"shop", "api"}, "title": "Backups", "strategy": "weekly", "weekdays": []int{0}, "start_time": "02:00", "minutes": 30}
	if res, text := call(t, c, "schedule_maintenance", change); res.IsError || !strings.Contains(text, `"version":2`) || !strings.Contains(text, `"title":"Backups"`) || !strings.Contains(text, `"strategy":"weekly"`) {
		t.Errorf("change: %s", text)
	}
	if res, text := call(t, c, "schedule_maintenance", change); !res.IsError || !strings.Contains(text, "maintenance.changed") {
		t.Errorf("a lost update: %s", text)
	}
	person := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	own, err := e.Bridge.ScheduleMaintenance(context.Background(), person, bridge.MaintenanceInput{Services: []string{"shop"}, Title: "Upgrade", EndsAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if res, text := call(t, c, "schedule_maintenance", map[string]any{"id": own.ID, "monitors": []string{"shop"}, "title": "Upgrade", "strategy": "manual"}); !res.IsError || !strings.Contains(text, "maintenance.by_person") {
		t.Errorf("a person's: %s", text)
	}
	if res, text := call(t, c, "schedule_maintenance", map[string]any{"end": ws[0].ID, "id": ws[0].ID}); !res.IsError {
		t.Errorf("end and id at once: %s", text)
	}
	if res, text := call(t, c, "schedule_maintenance", map[string]any{"end": ws[0].ID}); res.IsError || !strings.Contains(text, `"ended":`) {
		t.Errorf("end: %s", text)
	}
}

// get_monitor lists a browser monitor's screenshots with where to read each, and with screenshot shows
// one as an image, so that an agent sees what the browser saw.
func TestMonitorScreenshotTool(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	cfg := configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN})
	for _, id := range []string{"edge-1", "edge-2"} {
		if _, err := cfg.Put(context.Background(), configdb.Actor{Name: "test", Via: "cli"}, "locations", id,
			json.RawMessage(`{"name": "Somewhere", "region": "overseas"}`), ""); err != nil {
			t.Fatal(err)
		}
	}
	ev := monitor.New(monitor.Deps{Monitors: cfg.Monitors, Locations: func() map[string]string { return map[string]string{"edge-1": "overseas", "edge-2": "overseas"} }})
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default(),
		WithMonitors(&monitors.Service{Config: cfg, Eval: ev, Bridge: e.Bridge})))
	defer srv.Close()
	write := connect(t, srv.URL, e.Token(t, "codex", "status:read", "config:write"))
	shop := map[string]any{"monitor": map[string]any{"id": "shop", "type": "browser", "target": "https://shop.example.com/", "regions": []string{"overseas"},
		"browser": map[string]any{"keyword": "Welcome", "viewport_width": 390, "viewport_height": 844}}}
	if res, text := call(t, write, "save_monitor", shop); res.IsError || !strings.Contains(text, `"type":"browser"`) {
		t.Fatalf("save_monitor of a browser monitor: %s", text)
	}
	older, newer := []byte{0xFF, 0xD8, 0xFF, 1}, []byte{0xFF, 0xD8, 0xFF, 2}
	now := time.Now().UTC()
	for _, s := range []store.Screenshot{
		{Monitor: "shop", Location: "edge-1", Kind: store.ScreenshotFailure, At: now.Add(-2 * time.Minute), Reason: "timeout", Data: older},
		{Monitor: "shop", Location: "edge-2", Kind: store.ScreenshotFailure, At: now.Add(-time.Minute), Reason: "body", Data: newer},
	} {
		if _, err := e.Store.PutScreenshot(s); err != nil {
			t.Fatal(err)
		}
	}
	read := connect(t, srv.URL, e.Token(t, "reader", "status:read"))
	res, text := call(t, read, "get_monitor", map[string]any{"id": "shop"})
	if res.IsError || !strings.Contains(text, `"url":"/api/v1/monitors/shop/screenshots/edge-2/failure"`) || len(res.Content) != 1 {
		t.Fatalf("get_monitor: %s", text)
	}
	image := func(res *mcp.CallToolResult) []byte {
		for _, c := range res.Content {
			if img, ok := c.(*mcp.ImageContent); ok && img.MIMEType == "image/jpeg" {
				return img.Data
			}
		}
		return nil
	}
	res, text = call(t, read, "get_monitor", map[string]any{"id": "shop", "screenshot": "failure"})
	if res.IsError || !bytes.Equal(image(res), newer) || !strings.Contains(text, `"screenshots":[`) {
		t.Fatalf("the newest failure: %v %s", res.IsError, text)
	}
	res, _ = call(t, read, "get_monitor", map[string]any{"id": "shop", "screenshot": "failure", "location": "edge-1"})
	if !bytes.Equal(image(res), older) {
		t.Fatal("edge-1's failure")
	}
	for args, want := range map[string]map[string]any{
		"screenshot.not_found": {"id": "shop", "screenshot": "success"},
		"failure or success":   {"id": "shop", "screenshot": "latest"},
		"give screenshot too":  {"id": "shop", "location": "edge-1"},
	} {
		if res, text := call(t, read, "get_monitor", want); !res.IsError || !strings.Contains(text, args) {
			t.Errorf("%v: %s", want, text)
		}
	}
}
