package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/testutil"
)

func TestChannelRoutes(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	ch, err := channels.New(channels.Deps{Store: e.Store, Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Channels: ch}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	read := e.Token(t, "reader", "status:read")
	write := e.Token(t, "admin", "status:read", "config:write")

	body := `{"name": "Ops chat", "type": "telegram", "settings": {"chat_id": "-100123"}, "secrets": {"bot_token": "123:ABC"}}`
	if code, out := c.do("POST", "/api/v1/notification-channels", read, body); code != 403 {
		t.Errorf("a reader cannot add one: %d %v", code, out)
	}
	code, out := c.do("POST", "/api/v1/notification-channels", write, body)
	if code != 201 || out["id"] != "ops-chat" || out["secrets_set"].([]any)[0] != "bot_token" {
		t.Fatalf("create: %d %v", code, out)
	}
	code, raw := c.raw("GET", "/api/v1/notification-channels", read)
	if code != 200 || strings.Contains(raw, "123:ABC") || !strings.Contains(raw, `"telegram"`) {
		t.Fatalf("list: %d %s", code, raw)
	}
	if code, out := c.do("POST", "/api/v1/notification-channels", write, `{"name": "x", "type": "carrier-pigeon"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an unknown type: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/notification-channels/nope/test", write, ""); code != 404 || out["code"] != "channel.not_found" {
		t.Errorf("unknown channel: %d %v", code, out)
	}
	// a form, before it is saved: checked as a save, by whoever may change channels
	form := `{"type": "telegram", "settings": {"chat_id": "-100123"}}`
	if code, out := c.do("POST", "/api/v1/notification-channels/test", read, form); code != 403 {
		t.Errorf("a reader cannot test a form: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/notification-channels/test", write, form); code != 400 || out["code"] != "bad_input" || !strings.Contains(out["error"].(string), "bot_token") {
		t.Errorf("a form without its secret: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/notification-channels/test", write, `{"id": "nope", "type": "telegram"}`); code != 404 || out["code"] != "channel.not_found" {
		t.Errorf("the form of an unknown channel: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/notification-channels/test", write, `{"id": "ops-chat", "type": "slack"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a saved channel's form of another type: %d %v", code, out)
	}
	// message templates: kept with the channel, previewed before saving
	if code, out := c.do("PUT", "/api/v1/notification-channels/ops-chat", write, `{"name": "Ops chat", "settings": {"chat_id": "-100123"}, "title_template": "{status}: {monitor}"}`); code != 200 ||
		out["title_template"] != "{status}: {monitor}" {
		t.Errorf("a title template: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/notification-channels/ops-chat", write, `{"name": "Ops chat", "settings": {"chat_id": "-100123"}, "body_template": "{{range 9}}x{{end}}"}`); code != 400 ||
		out["code"] != "bad_input" || !strings.Contains(out["error"].(string), "range is not allowed") {
		t.Errorf("a template it may not use: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/notification-channels/preview", read, `{"title_template": "{monitor}"}`); code != 403 {
		t.Errorf("a reader cannot preview: %d %v", code, out)
	}
	code, out = c.do("POST", "/api/v1/notification-channels/preview", write, `{"title_template": "{status}: {monitor}", "body_template": "{reason}"}`)
	if code != 200 || out["firing"].(map[string]any)["title"] != "Firing: Shop" || out["resolved"].(map[string]any)["title"] != "Resolved: Shop" {
		t.Errorf("preview: %d %v", code, out)
	}
	// what it takes: kept, and shown with the time zone its hours are in
	limits := `{"name": "Ops chat", "settings": {"chat_id": "-100123"}, "severities": ["warning"], "hours": [{"weekdays": [1, 5], "start_time": "09:00", "end_time": "18:00"}]}`
	if code, out := c.do("PUT", "/api/v1/notification-channels/ops-chat", write, limits); code != 200 || jsonOf(out["severities"]) != `["warning"]` ||
		jsonOf(out["hours"]) != `[{"end_time":"18:00","start_time":"09:00","weekdays":[1,5]}]` {
		t.Errorf("limits: %d %v", code, out)
	}
	if _, out := c.do("GET", "/api/v1/notification-channels", read, ""); out["timezone"] != "UTC" {
		t.Errorf("the time zone: %v", out["timezone"])
	}
	if code, out := c.do("PUT", "/api/v1/notification-channels/ops-chat", write, strings.Replace(limits, "18:00", "6 pm", 1)); code != 400 || out["code"] != "bad_input" {
		t.Errorf("hours nobody can read: %d %v", code, out)
	}
	if code, _ := c.do("DELETE", "/api/v1/notification-channels/ops-chat", write, ""); code != 204 {
		t.Errorf("delete: %d", code)
	}
}

// TestLastChannelWarns: whoever takes the last channel for critical alerts away is told so in the answer,
// and the list says it while it is so.
func TestLastChannelWarns(t *testing.T) {
	t.Parallel()
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		d.Config.Escalation = map[string]config.Policy{"critical": {Channel: "none"}, "warning": {Channel: "none"}, "info": {Channel: "none"}}
	})
	ch, err := channels.New(channels.Deps{Store: e.Store, Bridge: e.Bridge, Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Channels: ch}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	write, read := e.Token(t, "writer", "config:write"), e.Token(t, "reader", "status:read")
	const path, warning = "/api/v1/notification-channels", "critical alerts reach nobody now; let a channel take them, or add a recipient"
	body := `{"name": "Ops", "type": "discord", "default": true, "secrets": {"webhook_url": "http://127.0.0.1:9/x"}}`
	unheard := func(want string) {
		t.Helper()
		if _, out := c.do("GET", path, read, ""); jsonOf(out["unheard"]) != want || out["needs_recipients"] != (want != "[]") {
			t.Errorf("unheard %v, needs_recipients %v; want %s", out["unheard"], out["needs_recipients"], want)
		}
	}
	unheard("[{}]")
	if code, out := c.do("POST", path, write, body); code != 201 || out["warning"] != nil || jsonOf(out["last_for"]) != `["default"]` {
		t.Fatalf("added: %d %v", code, out)
	}
	unheard("[]")
	if code, out := c.do("PUT", path+"/ops", write, `{"name": "Ops", "default": true, "disabled": true}`); code != 200 || out["warning"] != warning {
		t.Errorf("switched off: %d %v", code, out)
	}
	if code, out := c.do("PUT", path+"/ops", write, `{"name": "Ops", "default": true}`); code != 200 || out["warning"] != nil {
		t.Errorf("on again: %d %v", code, out)
	}
	if code, out := c.do("DELETE", path+"/ops", write, ""); code != 200 || out["warning"] != warning {
		t.Errorf("removed: %d %v", code, out)
	}
	unheard("[{}]")
}

// TestChannelTypesInStep keeps the description's kinds of channel those Beacon has, in the console's order.
func TestChannelTypesInStep(t *testing.T) {
	t.Parallel()
	var doc struct {
		Components struct {
			Schemas struct {
				NotificationChannel struct {
					Properties struct {
						Type struct {
							Enum []string `yaml:"enum"`
						} `yaml:"type"`
					} `yaml:"properties"`
				} `yaml:"NotificationChannel"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(openAPI, &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Components.Schemas.NotificationChannel.Properties.Type.Enum; !slices.Equal(got, channels.Types) {
		t.Errorf("openapi.yaml lists %v, channels.Types is %v", got, channels.Types)
	}
}
