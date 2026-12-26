package mcpserver

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestDisabledAgentOnMCP: a disabled agent is refused with 403 and agent.disabled, not with the 401 at which
// its client would have someone sign in again; enabled, it works again.
func TestDisabledAgentOnMCP(t *testing.T) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := testutil.New(t)
	code, _, _ := e.Store.CreateSetupLink()
	if _, err := e.Bridge.Join(context.Background(), code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	made, err := e.Bridge.CreateAgent(context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"},
		bridge.AgentInput{Name: "codex", Owner: "alice", Preset: "oncall", Machines: store.AllAccess(), TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default()))
	defer srv.Close()
	if res, text := call(t, connect(t, srv.URL, made.Secret), "whoami", nil); res.IsError {
		t.Fatalf("before: %s", text)
	}
	set := func(off bool) {
		t.Helper()
		if _, err := e.Store.UpdateAgent("codex", func(a *store.Agent) error { a.Disabled = off; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	set(true)
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_alerts"}}`))
	req.Header.Set("Authorization", "Bearer "+made.Secret)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"agent.disabled"`) || resp.Header.Get("WWW-Authenticate") != "" || strings.Contains(string(b), "invalid token") {
		t.Errorf("a disabled agent: %d %q %s", resp.StatusCode, resp.Header.Get("WWW-Authenticate"), b)
	}
	set(false)
	if res, text := call(t, connect(t, srv.URL, made.Secret), "whoami", nil); res.IsError {
		t.Errorf("enabled again: %s", text)
	}
}
