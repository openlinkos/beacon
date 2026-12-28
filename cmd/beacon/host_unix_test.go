//go:build !windows

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// TestTheHostSetsBeaconUp: whoever has only the host says who is told of alerts, which no token may, and hands
// Beacon to an agent there is by giving it the owner role; and manages groups, credentials and leavers.
func TestTheHostSetsBeaconUp(t *testing.T) {
	h := newHost(t)
	h.start("-ssh-listen", "127.0.0.1:0") // access rules are its
	call := func(method, path, secret, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, h.url()+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, _ := io.ReadAll(res.Body)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return res.StatusCode, out
	}

	// the recipients, before there is an account or a chat
	if out, errs := h.ok("config", "recipients", "set", "Alice", "-telegram", "1001"); !strings.Contains(out, "Alice") || !strings.Contains(out, "1001") ||
		!strings.Contains(errs, "waits for a Telegram channel") {
		t.Errorf("recipients set: %s %s", out, errs)
	}
	script, _ := h.ok("token", "create", "script", "-scopes", "config:write,accounts:write", "-expires", "1h")
	const mallory = `{"settings": {"feishu": {"on_call": [{"name": "Mallory", "telegram_id": "6666"}]}}}`
	if code, out := call("PATCH", "/api/v1/settings/alerting", script, mallory); code != 403 || out["code"] != "auth.scope" || !strings.Contains(out["error"].(string), "beacon config recipients") {
		t.Errorf("a token's recipients: %d %v", code, out)
	}
	// which sets the rest up: here the channel that the recipient waits for
	const channel = `{"name": "Ops", "type": "telegram", "settings": {"chat_id": "42"}, "secrets": {"bot_token": "123:ABC"}, "default": true}`
	if code, out := call("POST", "/api/v1/notification-channels", script, channel); code != 201 {
		t.Errorf("a token's channel: %d %v", code, out)
	}
	if code, out := call("PATCH", "/api/v1/settings/alerting", script, `{"settings": {"feishu": {"chat_id": "oc_1"}}}`); code != 200 {
		t.Errorf("a token's settings: %d %v", code, out)
	}
	if out, errs := h.ok("config", "recipients", "list"); !strings.Contains(out, "1001") || errs != "" {
		t.Errorf("once the channel is there: %s %s", out, errs)
	}
	h.ok("config", "recipients", "set", "Bob", "-slack", "U0BOB")
	h.ok("config", "recipients", "set", "Bob", "-slack", "-", "-telegram", "1002")
	h.ok("config", "recipients", "remove", "Alice")
	if out, _ := h.ok("config", "recipients", "list"); strings.Contains(out, "Alice") || !strings.Contains(out, "1002") || strings.Contains(out, "U0BOB") {
		t.Errorf("recipients list: %s", out)
	}

	link, errs := h.ok("setup")
	if !strings.Contains(errs, "beacon agent role claude-code owner") {
		t.Errorf("setup does not say how to hand Beacon to an agent there is: %s", errs)
	}
	u, _ := url.Parse(link)
	fetch(t, h.url()+"/api/v1/links/"+url.PathEscape(u.Query().Get("code")), `{"username": "alice", "password": "correct horse battery"}`)

	// an agent there is
	agent, _ := h.ok("agent", "add", "claude-code", "-owner", "alice", "-machines", "all", "-until", "72h")
	may := func(secret, scope string) bool {
		t.Helper()
		code, out := call("GET", "/api/v1/token", secret, "")
		scopes, _ := out["scopes"].([]any)
		return code == 200 && slices.Contains(scopes, any(scope))
	}
	if may(agent, "accounts:write") {
		t.Fatal("an agent administers without being given the owner role")
	}
	if out, _ := h.ok("agent", "role", "claude-code", "owner"); !strings.Contains(out, "alice / claude-code is owner now") {
		t.Errorf("agent role: %s", out)
	}
	if !may(agent, "accounts:write") {
		t.Error("the agent's token does not have what its new role gives")
	}
	if code, out := call("GET", "/api/v1/users", agent, ""); code != 200 {
		t.Errorf("the agent administers: %d %v", code, out)
	}
	if out, _ := h.ok("agent", "until", "claude-code", "never"); !strings.Contains(out, "has no end") {
		t.Errorf("agent until: %s", out)
	}
	more, errs := h.ok("agent", "token", "claude-code", "-expires", "90d")
	if !may(more, "accounts:write") || strings.Count(more, "\n") != 0 || !strings.Contains(errs, "claude mcp add") || !strings.Contains(errs, "its other tokens keep working") {
		t.Errorf("agent token: %q %s", more, errs)
	}
	if out, _ := h.ok("agent", "role", "claude-code", "-scopes", "status:read"); !strings.Contains(out, "is custom now") || may(agent, "accounts:write") {
		t.Errorf("custom scopes: %s", out)
	}

	// people and their groups
	h.ok("user", "group", "add", "dba", "-description", "Databases")
	if out, _ := h.ok("user", "group", "put", "dba", "alice"); !strings.Contains(out, "alice") {
		t.Errorf("group put: %s", out)
	}
	h.ok("access", "add", "-name", "dba", "-subjects", "group:dba", "-clusters", "all")
	if out, _ := h.ok("user", "group", "list"); !strings.Contains(out, "Databases") || !strings.Contains(out, "alice") {
		t.Errorf("group list: %s", out)
	}
	h.ok("user", "group", "take", "dba", "alice")
	h.ok("user", "group", "remove", "dba")
	if out, _ := h.ok("user", "sign-out", "alice"); !strings.Contains(out, "1 console sessions ended") {
		t.Errorf("sign-out: %s", out)
	}
	h.ok("user", "invite", "-role", "viewer")
	list, _ := h.ok("user", "list")
	_, after, _ := strings.Cut(list, "not yet used:\n")
	h.ok("user", "withdraw", strings.Fields(after)[0])
	if out, _ := h.ok("user", "list"); strings.Contains(out, "not yet used") {
		t.Errorf("the invitation is still there: %s", out)
	}
	if code, _, errs := h.cli("user", "remove", "alice"); code != 1 || !strings.Contains(errs, "without an owner") {
		t.Errorf("removing the last owner: %d %s", code, errs)
	}
}
