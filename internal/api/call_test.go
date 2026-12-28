package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// cameWith is a request that came with a bearer credential, as MCP's does.
func cameWith(token string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

func answered(t *testing.T, a Answer, err error) (int, map[string]any) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	_ = json.Unmarshal(a.Body, &out)
	return a.Status, out
}

// TestCallIsItsCallers: a call made inside Beacon does what its credential may, as the route decides it: a
// read-only agent administers nothing, and what is a person's alone stays theirs, whatever else the request
// it is made for brought along.
func TestCallIsItsCallers(t *testing.T) {
	t.Parallel()
	e, s, c := wholeServer(t)
	reader := agentOf(t, e, "reader", "alice", "readonly")
	root := agentOf(t, e, "root", "alice", store.PresetOwner)
	alice := browser{c: c}
	if code, out := alice.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`); code != 200 {
		t.Fatalf("signing in: %d %v", code, out)
	}
	for _, r := range []struct{ method, path, body string }{
		{"POST", "/api/v1/agents", `{"name": "mine", "owner": "alice", "preset": "owner"}`},
		{"PATCH", "/api/v1/agents/reader", `{"preset": "owner"}`},
		{"POST", "/api/v1/agents/root/tokens", `{}`},
		{"POST", "/api/v1/invitations", `{"role": "owner"}`},
		{"PATCH", "/api/v1/users/bob", `{"role": "owner"}`},
		{"POST", "/api/v1/access-rules", `{"name": "all", "users": ["alice"], "all_machines": true}`},
		{"PATCH", "/api/v1/settings/security", `{"settings": {"security": {"require_two_factor": false}}}`},
		{"POST", "/api/v1/notification-channels", `{"name": "Ops", "type": "webhook"}`},
		{"POST", "/api/v1/machines", `{"name": "web", "address": "192.0.2.1"}`},
	} {
		a, err := s.Call(t.Context(), Call{Method: r.method, Path: r.path, Body: []byte(r.body), From: cameWith(reader), Via: "mcp"})
		if code, out := answered(t, a, err); code != 403 || out["error"] == nil {
			t.Errorf("a reader's %s %s: %d %v", r.method, r.path, code, out)
		}
	}
	if as := e.Store.Agents("alice"); len(as) != 2 {
		t.Errorf("agents: %+v", as)
	}
	// The console's session on the same request counts for nothing here, whoever's it is.
	r := cameWith(root)
	r.Header.Set("Cookie", ConsoleCookie+"="+alice.cookie)
	r.Header.Set(CSRFHeader, alice.csrf)
	r.Header.Set("Upgrade", "websocket")
	for _, p := range []struct{ method, path string }{{"GET", "/api/v1/me/sessions"}, {"PUT", "/api/v1/me/password"}, {"POST", "/api/v1/connection-tokens"},
		{"GET", "/api/v1/machines/web/terminal"}, {"GET", "/api/v1/kubernetes/clusters/prod/proxy/version"}, {"GET", "/api/v1/vault/emergency-access"}} {
		a, err := s.Call(t.Context(), Call{Method: p.method, Path: p.path, Body: []byte("{}"), From: r, Via: "mcp"})
		if code, out := answered(t, a, err); code != 403 || out["code"] != "auth.person_required" {
			t.Errorf("%s %s: %d %v", p.method, p.path, code, out)
		}
	}
	r.Header.Del("Authorization")
	a, err := s.Call(t.Context(), Call{Method: "GET", Path: "/api/v1/me", From: r})
	if code, out := answered(t, a, err); code != 401 || out["code"] != "auth.required" {
		t.Errorf("a cookie without a credential: %d %v", code, out)
	}
	a, err = s.Call(t.Context(), Call{Method: "GET", Path: "/api/v1/me", From: cameWith("lbt_wrong")})
	if code, out := answered(t, a, err); code != 401 || out["code"] != "auth.invalid" {
		t.Errorf("a token that is none: %d %v", code, out)
	}
}

// TestCallIsRecorded: what a call does is recorded as the route records it, with the way it came, the agent
// run, the reason and the client's address.
func TestCallIsRecorded(t *testing.T) {
	t.Parallel()
	e, s, _ := wholeServer(t)
	root := agentOf(t, e, "root", "alice", store.PresetOwner)
	r := cameWith(root)
	r.RemoteAddr = "192.0.2.7:4711"
	// A context that carries somebody's console session or extension does not lend it to the call.
	ctx := context.WithValue(context.WithValue(t.Context(), sessionKey{}, ConsoleSession{CSRF: "csrf"}), deviceKey{}, true)
	made, err := s.callRequest(ctx, Call{Method: "GET", Path: "/api/v1/me", From: r})
	if err != nil {
		t.Fatal(err)
	}
	if _, session := sessionOf(made); session || fromDevice(made) {
		t.Error("the call has another request's session")
	}
	if got := s.clientAddress(made); got != "192.0.2.7" {
		t.Errorf("the client's address: %s", got)
	}
	proxied := cameWith(root)
	proxied.RemoteAddr = "198.51.100.1:4711" // the proxy Beacon trusts here
	proxied.Header.Set("X-Forwarded-For", "203.0.113.9")
	if made, err = s.callRequest(ctx, Call{Method: "GET", Path: "/api/v1/me", From: proxied}); err != nil || s.clientAddress(made) != "203.0.113.9" {
		t.Errorf("the client's address behind a proxy: %s %v", s.clientAddress(made), err)
	}
	a, err := s.Call(ctx, Call{Method: "POST", Path: "/api/v1/alerts/" + testutil.GroupID() + "/notes", Body: []byte(`{"text": "looking"}`), From: r, Via: "mcp", Run: "nightly-1", Reason: "the team moved"})
	if code, out := answered(t, a, err); code/100 != 2 {
		t.Fatalf("a note: %d %v", code, out)
	}
	entries, _, err := e.Store.AuditQuery(store.AuditFilter{Run: "nightly-1", Limit: 10})
	if err != nil || len(entries) != 1 {
		t.Fatalf("the record: %+v %v", entries, err)
	}
	if got := entries[0]; got.Actor != "alice / root" || got.Via != "mcp" || got.Reason != "the team moved" {
		t.Errorf("recorded: %+v", got)
	}
	a, err = s.Call(t.Context(), Call{Method: "POST", Path: "/api/v1/vault/collections", Body: []byte(`{"name": "Ops"}`), From: r, Via: "mcp"})
	if code, out := answered(t, a, err); code != 201 {
		t.Fatalf("a collection: %d %v", code, out)
	}
	entries, _, err = e.Store.AuditQuery(store.AuditFilter{Actor: "alice / root", Limit: 1})
	if err != nil || len(entries) != 1 || entries[0].Via != "mcp" {
		t.Errorf("the vault's record: %+v %v", entries, err)
	}
}

// TestReasonsAreRecorded: whatever an agent administers, with the run and the reason it gives, is on the
// operation log with both: people read there why it was done.
func TestReasonsAreRecorded(t *testing.T) {
	t.Parallel()
	e, s, _ := wholeServer(t)
	r := cameWith(agentOf(t, e, "root", "alice", store.PresetOwner))
	if err := e.Store.PutMachine(store.Machine{Name: "web-1", Address: "192.0.2.7:22", User: "ops"}); err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct{ method, path, body, action string }{
		{"POST", "groups", `{"name": "ops"}`, "group_create"},
		{"POST", "agents", `{"name": "helper", "preset": "readonly"}`, "agent_create"},
		{"PATCH", "agents/helper", `{"disabled": true}`, "agent_disable"},
		{"PATCH", "agents/helper", `{"disabled": false}`, "agent_enable"},
		{"DELETE", "agents/helper", "", "agent_delete"},
		{"PATCH", "machines/web-1", `{"note": "shop"}`, "machine_update"},
		{"POST", "machine-groups", `{"name": "Shop"}`, "machine_group_add"},
		{"POST", "access-rules", `{"name": "Shop", "subjects": [{"kind": "person", "name": "alice"}], "machines": {"names": ["web-1"]}}`, "access_rule_add"},
		{"POST", "databases", `{"name": "orders", "engine": "postgres", "address": "db.example.com:5432", "accounts": [{"name": "app"}]}`, "database_add"},
		{"POST", "monitors", `{"name": "Shop", "type": "http", "target": "https://shop.example.com"}`, "config_put"},
		{"POST", "notification-channels", `{"name": "Ops", "type": "ntfy", "settings": {"topic": "ops"}}`, "channel_add"},
		{"PATCH", "settings/general", `{"settings": {"public_url": "https://beacon.example.com"}}`, "settings.update"},
		{"POST", "vault/collections", `{"name": "Ops"}`, "vault.collection.create"},
	} {
		run, reason := fmt.Sprintf("setup-%d", i), "as asked: "+c.action
		a, err := s.Call(t.Context(), Call{Method: c.method, Path: "/api/v1/" + c.path, Body: []byte(c.body), From: r, Via: "mcp", Run: run, Reason: reason})
		if code, out := answered(t, a, err); code/100 != 2 {
			t.Errorf("%s: %d %v", c.action, code, out)
			continue
		}
		entries, _, err := e.Store.AuditQuery(store.AuditFilter{Run: run, Limit: 10})
		if err != nil || len(entries) == 0 {
			t.Errorf("%s is recorded without its run", c.action)
			continue
		}
		for _, got := range entries {
			if got.Reason != reason || got.Actor != "alice / root" || got.Via != "mcp" {
				t.Errorf("%s: %+v", c.action, got)
			}
		}
		if last := entries[len(entries)-1]; last.Action != c.action {
			t.Errorf("%s: recorded as %s", c.action, last.Action)
		}
	}
}

// TestCallAs: a call as an agent does what the agent may do, and no more, whatever the request beside it came
// with; nobody makes one as a person or as no one.
func TestCallAs(t *testing.T) {
	t.Parallel()
	e, s, _ := wholeServer(t)
	agentOf(t, e, "reader", "alice", "readonly")
	agentOf(t, e, "root", "alice", store.PresetOwner)
	do := func(as, method, path, body string) (int, map[string]any) {
		t.Helper()
		p, ok := e.Store.Principal(as)
		if !ok {
			t.Fatalf("no %s", as)
		}
		a, err := s.Call(t.Context(), Call{Method: method, Path: path, Body: []byte(body), As: &p, From: cameWith("lbt_someone-elses"), Via: "console"})
		return answered(t, a, err)
	}
	if code, out := do("agent:reader", "GET", "/api/v1/me", ""); code != 200 || out["name"] != "alice / reader" {
		t.Errorf("as the reader: %d %v", code, out)
	}
	if code, out := do("agent:reader", "POST", "/api/v1/monitors", "{}"); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("the reader adds a monitor: %d %v", code, out)
	}
	if code, out := do("agent:root", "POST", "/api/v1/groups", `{"name": "ops"}`); code != 201 {
		t.Errorf("as root: %d %v", code, out)
	}
	if code, out := do("agent:root", "GET", "/api/v1/me/sessions", ""); code != 403 || out["code"] != "auth.person_required" {
		t.Errorf("a person's own as root: %d %v", code, out)
	}
	alice, ok := e.Store.AccountPrincipal("alice")
	if !ok {
		t.Fatal("no alice")
	}
	for _, as := range []store.Principal{{}, alice, {User: "alice"}, {Subject: "x", Scopes: []string{"status:read"}}} {
		if _, err := s.Call(t.Context(), Call{Method: "GET", Path: "/api/v1/me", As: &as, From: cameWith("lbt_x")}); err == nil {
			t.Errorf("%+v acts", as)
		}
	}
}

// TestCallStaysOnTheAPI: a call reaches the API's routes and nothing else, and a refusal does not repeat
// the path.
func TestCallStaysOnTheAPI(t *testing.T) {
	t.Parallel()
	e, s, _ := wholeServer(t)
	root := agentOf(t, e, "root", "alice", store.PresetOwner)
	for _, path := range []string{"", "/", "/mcp", "/metrics", "/healthz", "/workspace/", "/k8s/prod/api", "/oauth/token", "api/v1/me", "/api/v1", "/api/v1/", "/api/v2/me",
		"/api/v1/../../metrics", "/api/v1/%2e%2e/%2E%2e/metrics", "/api/v1/machines/..%2f..%2fme", "/api/v1/machines/..\\me", "/api/v1/./me", "/api/v1//me", "/api/v1/me/",
		"//example.com/api/v1/me", "https://example.com/api/v1/me", "http:/api/v1/me", "/api/v1/me#x", "/api/v1/%zz", "/api/v1/me\r\nX-A: b",
		"/api/v1/targets", "/api/v1/modules", "/api/v1/import/prometheus", "/api/v1/query", "/api/v1/no-such-secret-path"} {
		a, err := s.Call(t.Context(), Call{Method: "GET", Path: path, From: cameWith(root)})
		if !errors.Is(err, ErrNoOperation) {
			t.Errorf("%q: %d %v", path, a.Status, err)
		} else if path != "" && path != "/" && strings.Contains(strings.TrimPrefix(err.Error(), ErrNoOperation.Error()+": a path starts with "+prefix), path) {
			t.Errorf("%q is in its refusal: %v", path, err)
		}
	}
	for _, method := range []string{"HEAD", "OPTIONS", "CONNECT", "TRACE", "get", "GET /api/v1/me", ""} {
		if _, err := s.Call(t.Context(), Call{Method: method, Path: "/api/v1/me", From: cameWith(root)}); !errors.Is(err, ErrNoOperation) {
			t.Errorf("the method %q: %v", method, err)
		}
	}
	if _, err := s.Call(t.Context(), Call{Method: "PUT", Path: "/api/v1/alerts", From: cameWith(root)}); !errors.Is(err, ErrNoOperation) || !strings.Contains(err.Error(), "takes GET") {
		t.Errorf("a method the path does not take: %v", err)
	}
	a, err := s.Call(t.Context(), Call{Method: "GET", Path: "/api/v1/overview?days=2", Query: map[string][]string{"days": {"7"}}, From: cameWith(root)})
	if code, _ := answered(t, a, err); code != 200 {
		t.Errorf("a query in the path and one beside it, which counts: %d %s", code, a.Body)
	}
}

// TestCallOutlivesAPanic: a handler that panics ends the call with an error that says no more, and an answer
// without end is not kept in memory.
func TestCallOutlivesAPanic(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	e, _, _ := wholeServer(t)
	s := &Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store, Now: time.Now}, Log: slog.New(slog.NewTextHandler(&log, nil))}
	s.innerOnce.Do(func() {
		s.innerMux = http.NewServeMux()
		s.innerMux.HandleFunc("GET /api/v1/panic", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("half"))
			panic("no")
		})
		s.innerMux.HandleFunc("GET /api/v1/endless", func(w http.ResponseWriter, _ *http.Request) {
			for {
				if _, err := w.Write(make([]byte, 1<<20)); err != nil {
					return
				}
			}
		})
	})
	a, err := s.Call(t.Context(), Call{Method: "GET", Path: "/api/v1/panic", From: cameWith("lbt_the-callers")})
	if code, out := answered(t, a, err); code != 500 || out["code"] != "upstream" {
		t.Errorf("a panic: %d %s", code, a.Body)
	}
	if !strings.Contains(log.String(), "panicked") || strings.Contains(log.String(), "the-callers") {
		t.Errorf("the log: %s", log.String())
	}
	if _, err := s.Call(t.Context(), Call{Method: "GET", Path: "/api/v1/endless"}); !errors.Is(err, ErrAnswerTooLarge) {
		t.Errorf("an answer without end: %v", err)
	}
}
