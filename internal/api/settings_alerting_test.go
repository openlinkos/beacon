package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/testutil"
)

// The alerting section reads and changes the way alerts go to people, and says which of its secrets
// are set without ever showing them.
func TestAlertingSettingsSection(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	mgr, err := config.OpenManager(e.Store, bytes.Repeat([]byte{0x5a}, 32), config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Settings: mgr}).Register(mux)
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	c := client{t, hs}
	admin := e.Token(t, "admin", "status:read", "accounts:write", "config:write")

	code, out := c.do("PATCH", "/api/v1/settings/alerting", admin,
		`{"settings": {"ack_ttl": "2h"}, "secrets": {"bark_url": "https://bark.example.com/key"}}`)
	if code != 200 || out["settings"].(map[string]any)["ack_ttl"] != "2h" || out["configured_secrets"].(map[string]any)["bark"] != true {
		t.Fatalf("alerting: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/settings/alerting", admin, ""); code != 200 || strings.Contains(jsonOf(out), "bark.example.com") {
		t.Fatalf("a secret shown: %d %v", code, out)
	}
	code, out = c.do("PATCH", "/api/v1/settings/alerting", admin, `{"secrets": {"bark_url": ""}}`)
	if code != 200 || out["configured_secrets"].(map[string]any)["bark"] != false {
		t.Fatalf("clearing a secret: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/settings/alerting", admin, `{"settings": {"ssh": {"keep": "1h"}}}`); code != 400 || out["code"] != "settings.not_in_section" {
		t.Fatalf("another section's key: %d %v", code, out)
	}

	// the sign of life at healthchecks.io is the platform's: set in general, seen in both, never shown
	code, out = c.do("PATCH", "/api/v1/settings/general", admin, `{"secrets": {"healthchecks_bridge_url": "https://hc-ping.example.com/abc"}}`)
	if code != 200 || out["configured_secrets"].(map[string]any)["healthchecks"] != true || strings.Contains(jsonOf(out), "hc-ping") {
		t.Fatalf("healthchecks in general: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/settings/alerting", admin, ""); code != 200 || out["configured_secrets"].(map[string]any)["healthchecks"] != true {
		t.Fatalf("healthchecks in alerting: %d %v", code, out)
	}
}

// The webhook and Slack settings from before there were notification channels are refused by name, and the
// answer says where such a destination is now; none of the change is made, and no value is repeated.
func TestOlderSettingsAreRefused(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	mgr, err := config.OpenManager(e.Store, bytes.Repeat([]byte{0x5a}, 32), config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Settings: mgr}).Register(mux)
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	c := client{t, hs}
	admin := e.Token(t, "admin", "status:read", "accounts:write", "config:write")
	for _, tc := range []struct{ method, path, body, code, says string }{
		{"PATCH", "/alerting", `{"settings": {"ack_ttl": "2h"}, "secrets": {"slack_webhook_url": "https://hooks.slack.com/services/T0/B0/marker"}}`,
			"settings.not_in_section", "slack_webhook_url is a notification channel now: add one of type slack at /api/v1/notification-channels"},
		{"PATCH", "/alerting", `{"settings": {"ack_ttl": "2h", "notification_webhook": {"url": "marker"}}}`,
			"settings.not_in_section", "notification_webhook is a notification channel now: add one of type webhook at /api/v1/notification-channels"},
		{"PATCH", "/alerting", `{"settings": {"ack_ttl": "2h", "escalation": {"critical": {"channel": "slack"}, "warning": {"channel": "none"}}}}`,
			"settings.invalid", "escalation.critical.channel: slack is a notification channel now"},
		{"PUT", "", `{"secrets": {"bark_url": "https://bark.example.com/key", "notification_webhook_secret": "marker"}}`,
			"bad_input", "notification_webhook_secret is a notification channel now"},
		{"PUT", "", `{"settings": {"language": "en", "slack": {"url": "marker"}}}`, "bad_input", "slack is a notification channel now"},
	} {
		code, out := c.do(tc.method, "/api/v1/settings"+tc.path, admin, tc.body)
		if said, _ := out["error"].(string); code != 400 && code != 422 || out["code"] != tc.code || !strings.Contains(said, tc.says) || strings.Contains(said, "marker") {
			t.Errorf("%s %s: %d %v", tc.method, tc.body, code, out)
		}
	}
	if v := mgr.View(); v.Version != 1 || v.Configured.Bark || v.Settings.Language != "zh" {
		t.Errorf("a refused change was made: %+v", v)
	}
	// settings read from an earlier version and sent back have its two sections, which held nothing but secrets
	if code, out := c.do("PATCH", "/api/v1/settings/alerting", admin, `{"settings": {"ack_ttl": "2h", "notification_webhook": {}, "slack": {}}}`); code != 200 || mgr.View().Settings.AckTTL.D() != 2*time.Hour {
		t.Errorf("a section with the empty ones: %d %v", code, out)
	}
	_, view := c.do("GET", "/api/v1/settings", admin, "")
	settings, _ := view["settings"].(map[string]any)
	settings["slack"], settings["notification_webhook"], settings["ack_ttl"] = map[string]any{}, map[string]any{}, "3h"
	body, _ := json.Marshal(map[string]any{"settings": settings})
	if code, out := c.do("PUT", "/api/v1/settings", admin, string(body)); code != 200 || mgr.View().Settings.AckTTL.D() != 3*time.Hour {
		t.Errorf("the whole with the empty ones: %d %v", code, out)
	}
}

// A change of the settings that leaves critical alerts with nobody is made, and its answer says so.
func TestAlertingWarnsOfNobody(t *testing.T) {
	t.Parallel()
	var cfg *config.Config
	e := testutil.NewWith(t, func(d *bridge.Deps) { cfg = d.Config })
	key := bytes.Repeat([]byte{0x5a}, 32)
	mgr, err := config.OpenManager(e.Store, key, config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	mgr.OnChange(func(next *config.Config) { cfg.Escalation = next.Escalation })
	ch, err := channels.New(channels.Deps{Store: e.Store, Bridge: e.Bridge, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Settings: mgr, Channels: ch}).Register(mux)
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	c := client{t, hs}
	admin := e.Token(t, "admin", "accounts:write", "config:write")
	const nobody, warning = `{"settings": {"escalation": {"critical": {"channel": "none"}, "warning": {"channel": "none"}, "info": {"channel": "none"}}}}`,
		"critical alerts reach nobody now; let a channel take them, or add a recipient"
	if code, out := c.do("PATCH", "/api/v1/settings/alerting", admin, nobody); code != 200 || out["warning"] != warning {
		t.Errorf("the last recipient goes: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/settings/alerting", admin, nobody); code != 200 || out["warning"] != nil {
		t.Errorf("it was so before: %d %v", code, out)
	}
}

// What the notification rules send with is tested before it is saved, by whoever may save it, and the
// test keeps nothing.
func TestAlertingTest(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	key := bytes.Repeat([]byte{0x5a}, 32)
	mgr, err := config.OpenManager(e.Store, key, config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := channels.New(channels.Deps{Store: e.Store, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	bark := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"code":200}`))
	}))
	t.Cleanup(bark.Close)
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Settings: mgr, Channels: ch}).Register(mux)
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	c := client{t, hs}
	admin := e.Token(t, "admin", "status:read", "accounts:write", "config:write")
	form := `{"channel": "bark", "secrets": {"bark_url": "` + bark.URL + `/device-1"}}`
	for name, scope := range map[string]string{"config": "config:write", "accounts": "accounts:write"} {
		if code, out := c.do("POST", "/api/v1/settings/alerting/test", e.Token(t, name, scope), form); code != 403 || got != nil {
			t.Errorf("only %s: %d %v", scope, code, out)
		}
	}
	if code, out := c.do("POST", "/api/v1/settings/alerting/test", admin, form); code != 200 || out["ok"] != true || got["title"] != "Test from Beacon" || got["level"] != "active" {
		t.Fatalf("the test: %d %v %v", code, out, got)
	}
	if _, out := c.do("GET", "/api/v1/settings/alerting", admin, ""); out["configured_secrets"].(map[string]any)["bark"] != false {
		t.Error("the test kept the address")
	}
	if code, out := c.do("POST", "/api/v1/settings/alerting/test", admin, `{"channel": "bark"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("nothing to send to: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/settings/alerting/test", admin, `{"channel": "pushover", "settings": {"pushover": {"api": "http://127.0.0.1"}}}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an address to send Pushover's keys to: %d %v", code, out)
	}
	// Whom the Feishu app tells is not for a token to choose, in a test either.
	const app = `{"channel": "feishu_app", "settings": {"feishu": {"chat_id": ""%s}}, "secrets": {"feishu_app_id": "cli_1", "feishu_app_secret": "s"}}`
	if code, out := c.do("POST", "/api/v1/settings/alerting/test", admin, fmt.Sprintf(app, `, "on_call": [{"name": "Alice", "open_id": "ou_1"}]`)); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("recipients of a token's choice: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/settings/alerting/test", admin, fmt.Sprintf(app, "")); code != 400 || out["code"] != "bad_input" {
		t.Errorf("nobody to tell: %d %v", code, out)
	}
	for _, a := range e.Store.AuditLog(20) {
		if a.Action == "channel_test" {
			if a.Target != "bark" || a.Detail != "the form, unsaved: bark: Bark: ok" {
				t.Errorf("the log: %+v", a)
			}
			return
		}
	}
	t.Error("the test is not in the log")
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
