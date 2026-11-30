package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/testutil"
)

// The alerting section reads and changes the way to the people on call, and says which of its secrets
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
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
