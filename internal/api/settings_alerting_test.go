package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/testutil"
)

// The alerting section reads and changes the way alerts go to people, and says which of its secrets
// are set without ever showing them; an older notification setting can be cleared from it.
func TestAlertingSettingsSection(t *testing.T) {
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
		`{"settings": {"ack_ttl": "2h"}, "secrets": {"slack_webhook_url": "https://hooks.slack.com/services/T0/B0/x"}}`)
	if code != 200 || out["settings"].(map[string]any)["ack_ttl"] != "2h" || out["configured_secrets"].(map[string]any)["slack_webhook"] != true {
		t.Fatalf("alerting: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/settings/alerting", admin, ""); code != 200 || strings.Contains(jsonOf(out), "hooks.slack.com") {
		t.Fatalf("a secret shown: %d %v", code, out)
	}
	code, out = c.do("PATCH", "/api/v1/settings/alerting", admin, `{"secrets": {"slack_webhook_url": ""}}`)
	if code != 200 || out["configured_secrets"].(map[string]any)["slack_webhook"] != false {
		t.Fatalf("clearing the older Slack setting: %d %v", code, out)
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

// A change of the settings that leaves critical alerts with nobody is made, and its answer says so.
func TestAlertingWarnsOfNobody(t *testing.T) {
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
