package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/testutil"
)

func TestChannelRoutes(t *testing.T) {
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
	if code, _ := c.do("DELETE", "/api/v1/notification-channels/ops-chat", write, ""); code != 204 {
		t.Errorf("delete: %d", code)
	}
}

// TestChannelTypesInStep keeps the description's kinds of channel those Beacon has, in the console's order.
func TestChannelTypesInStep(t *testing.T) {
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
	if err := yaml.Unmarshal(OpenAPI(), &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Components.Schemas.NotificationChannel.Properties.Type.Enum; !slices.Equal(got, channels.Types) {
		t.Errorf("openapi.yaml lists %v, channels.Types is %v", got, channels.Types)
	}
}
