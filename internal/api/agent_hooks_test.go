package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// Agent hooks are set in the alerting section with their secrets, merged hook by hook and never shown,
// and a saved hook can be tried with a signed test call.
func TestAgentHooksInAlertingSection(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	mgr, err := config.OpenManager(e.Store, bytes.Repeat([]byte{0x5a}, 32), config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	mgr.OnChange(func(cfg *config.Config) { e.Bridge.UpdateConfig(bridge.RuntimeDeps{Config: cfg}) })
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Settings: mgr}).Register(mux)
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	c := client{t, hs}
	admin := e.Token(t, "admin", "status:read", "accounts:write", "config:write")
	agent := people(t, e)

	const secret = "0123456789abcdefghijklmnopqrstuv"
	var mu sync.Mutex
	var got []string // what the receiver saw: event and whether the signature held
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var p bridge.HookPayload
		_ = json.Unmarshal(body, &p)
		mu.Lock()
		got = append(got, p.Event+" "+r.Header.Get("X-Beacon-Event")+" "+p.Hook+" "+
			map[bool]string{true: "signed", false: "unsigned"}[r.Header.Get("X-Beacon-Signature") == notify.SignWebhook(secret, body)])
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(receiver.Close)
	hook := func(url string) string {
		return `{"name": "oncall", "kind": "webhook", "url": "` + url + `", "severities": ["critical"], "service": "^drill$", "resolved": true}`
	}
	patch := func(body string) (int, map[string]any) {
		t.Helper()
		return c.do("PATCH", "/api/v1/settings/alerting", admin, body)
	}

	if code, out := patch(`{"settings": {"agents": [` + hook(receiver.URL) + `]}, "secrets": {"agent_secrets": {"oncall": {"secret": "short"}}}}`); code != 422 ||
		out["code"] != "settings.invalid" || !strings.Contains(out["error"].(string), "agents.oncall.secret") {
		t.Fatalf("a short secret: %d %v", code, out)
	}
	if code, out := patch(`{"settings": {"agents": [` + hook(receiver.URL) + `]}, "secrets": {"agent_secrets": {"other": {"secret": "` + secret + `"}}}}`); code != 422 ||
		out["code"] != "settings.invalid" || !strings.Contains(out["error"].(string), "agents has no hook other") {
		t.Fatalf("a secret for no hook: %d %v", code, out)
	}
	if code, out := patch(`{"settings": {"agents": [` + hook(receiver.URL) + `]}, "secrets": {"agent_secrets": {"oncall": {"signing_secret": "x"}}}}`); code != 400 || out["code"] != "bad_input" {
		t.Fatalf("an unknown field: %d %v", code, out)
	}
	code, out := patch(`{"settings": {"agents": [` + hook(receiver.URL) + `]}, "secrets": {"agent_secrets": {"oncall": {"secret": "` + secret + `"}}}}`)
	if code != 200 || strings.Contains(jsonOf(out), secret) || jsonOf(out["configured_agent_secrets"]) != `{"oncall":{"has_secret":true}}` {
		t.Fatalf("adding a hook with its secret: %d %v", code, out)
	}
	// another field changes; the secret stays
	code, out = patch(`{"settings": {"agents": [` + strings.Replace(hook(receiver.URL), `"^drill$"`, `"^shop$"`, 1) + `]}}`)
	if agents, _ := out["settings"].(map[string]any)["agents"].([]any); code != 200 || len(agents) != 1 ||
		agents[0].(map[string]any)["service"] != "^shop$" || jsonOf(out["configured_agent_secrets"]) != `{"oncall":{"has_secret":true}}` {
		t.Fatalf("changing a hook keeps its secret: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/settings/alerting", admin, ""); code != 200 || strings.Contains(jsonOf(out), secret) {
		t.Fatalf("a hook's secret shown: %d %v", code, out)
	}

	code, out = c.do("POST", "/api/v1/agent-hooks/oncall/test", admin, "")
	if code != 200 || out["ok"] != true || out["status"] != float64(200) || out["delivery"] == "" {
		t.Fatalf("testing the hook: %d %v", code, out)
	}
	mu.Lock()
	seen := strings.Join(got, ",")
	mu.Unlock()
	if seen != "test test oncall signed" {
		t.Fatalf("the receiver saw %q", seen)
	}
	if code, out := c.do("POST", "/api/v1/agent-hooks/nobody/test", admin, ""); code != 404 || out["code"] != "agent_hook.not_found" {
		t.Fatalf("testing no hook: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/agent-hooks/oncall/test", agent, ""); code != 403 || out["code"] != "auth.scope" {
		t.Fatalf("an agent testing a hook: %d %v", code, out)
	}
	if entries, _, _ := e.Store.AuditQuery(store.AuditFilter{Action: "agent_hook_test"}); len(entries) != 1 || entries[0].Target != "oncall" || entries[0].Detail != "ok 200" {
		t.Fatalf("the test's audit: %+v", entries)
	}

	// Removing the hook drops its secret: adding it back needs one again.
	if code, out := patch(`{"settings": {"agents": []}}`); code != 200 || out["configured_agent_secrets"] != nil {
		t.Fatalf("removing the hook: %d %v", code, out)
	}
	if code, out := patch(`{"settings": {"agents": [` + hook(receiver.URL) + `]}}`); code != 422 || !strings.Contains(out["error"].(string), "signing secret or custom headers are required") {
		t.Fatalf("a hook back without its secret: %d %v", code, out)
	}
}
