package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// agentsAndVault serves the API with a vault to alice, an owner, and bob, who are signed in, on a clock that
// the test moves.
func agentsAndVault(t *testing.T) (*testutil.Env, client, map[string]*browser, func(time.Duration)) {
	t.Helper()
	e, _, gate := bastionSetup(t)
	people(t, e)
	var shift time.Duration
	now := func() time.Time { return time.Now().Add(shift) }
	e.Store.SetClock(now)
	v, err := vault.Open(bytes.Repeat([]byte{7}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir(), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	e.Bridge.SetVault(v.MayRead)
	e.Bridge.SetPersonal(v.HoldsPersonal)
	gate.LinkTelnetLogins(v)
	gate.LinkDatabaseLogins(v)
	s := &Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store, Now: now}, Log: slog.Default(), Vault: v}
	s.Console = cookieConsole{s}
	mux := http.NewServeMux()
	s.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	as := map[string]*browser{"alice": {c: c}, "bob": {c: c}}
	for name, b := range as {
		if code, out := b.do("POST", "/api/v1/sign-in", `{"username": "`+name+`", "password": "correct horse battery"}`); code != 200 {
			t.Fatalf("signing in: %d %v", code, out)
		}
	}
	return e, c, as, func(d time.Duration) { shift += d }
}

func newPublicKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

// TestNobodyElseEquipsAnAgentOfAPersonalVault: an agent that its person let into their own vault opens what
// not even an owner may, so nobody but that person gives it a token or an SSH key while the access lasts: not
// an owner, nor an agent that administers, nor whoever claims a token.
func TestNobodyElseEquipsAnAgentOfAPersonalVault(t *testing.T) {
	t.Parallel()
	e, c, as, _ := agentsAndVault(t)
	alice, bob := as["alice"], as["bob"]
	made := func(b *browser, path, body string) map[string]any {
		t.Helper()
		code, out := b.do("POST", path, body)
		if code != 201 {
			t.Fatalf("%s: %d %v", path, code, out)
		}
		return out
	}
	made(bob, "/api/v1/agents", `{"name": "helper", "preset": "readonly", "machine_access": "named"}`)
	mine := made(bob, "/api/v1/vault/items", `{"type": "login", "name": "Bob's bank", "login": {"username": "bob", "password": "Bobs-Pass-44"}}`)
	admin, _ := made(alice, "/api/v1/agents", `{"name": "steward", "preset": "owner", "machine_access": "all", "expires": "2h"}`)["secret"].(string)
	const tokens, keys = "/api/v1/agents/helper/tokens", "/api/v1/agents/helper/ssh-keys"
	key := func() string { return `{"key": "` + newPublicKey(t) + `"}` }
	if code, out := alice.do("POST", tokens, `{"expires": "1h"}`); code != 201 {
		t.Fatalf("an owner, while the agent opens nobody's own vault: %d %v", code, out)
	}
	if err := e.Store.RevokeToken("helper"); err != nil {
		t.Fatal(err)
	}

	until := time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)
	grant := made(bob, "/api/v1/vault/grants", `{"agent": "helper", "item_id": "`+mine["id"].(string)+`", "mode": "read", "until": "`+until+`"}`)
	script := e.Token(t, "script", "status:read", "sessions:read", "secrets:use")
	refused := func(what string, code int, out map[string]any) {
		t.Helper()
		text, _ := out["error"].(string)
		if code != 403 || out["code"] != "auth.scope" || out["secret"] != nil || !strings.Contains(text, "personal vault of bob") {
			t.Errorf("%s: %d %v", what, code, out)
		}
	}
	for _, by := range []struct {
		who string
		do  func(method, path, body string) (int, map[string]any)
	}{
		{"an owner", alice.do},
		{"her agent", func(method, path, body string) (int, map[string]any) { return c.do(method, path, admin, body) }},
	} {
		code, out := by.do("POST", tokens, `{"expires": "1h"}`)
		refused(by.who+" issues a token", code, out)
		code, out = by.do("POST", keys, key())
		refused(by.who+" adds an SSH key", code, out)
		code, out = by.do("POST", "/api/v1/tokens/script/claim", `{"owner": "bob", "agent": "helper"}`)
		refused(by.who+" claims a token as it", code, out)
	}
	if p, ok := e.Store.Authenticate(script); !ok || p.Agent != "" || len(e.Store.AgentTokens("helper")) != 0 {
		t.Errorf("a refused change was made: %+v, %d tokens", p, len(e.Store.AgentTokens("helper")))
	}

	// bob himself does, and beacon on the host; and what the agent has, it renews
	if code, out := bob.do("POST", keys, key()); code != 201 {
		t.Errorf("bob adds a key: %d %v", code, out)
	}
	own := made(bob, tokens, `{"expires": "48h"}`)["secret"].(string)
	if code, out := c.do("POST", "/api/v1/vault/items/"+mine["id"].(string)+"/reveal", own, `{"reason": "a payment"}`); code != 200 {
		t.Errorf("the agent reads what it was given: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/tokens/helper/renew", own, ""); code != 200 {
		t.Errorf("the agent renews its token: %d %v", code, out)
	}
	if _, err := e.Bridge.NewAgentToken(context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"}, "helper", time.Hour); err != nil {
		t.Errorf("beacon on the host: %v", err)
	}
	if code, out := bob.do("DELETE", "/api/v1/vault/grants/"+grant["id"].(string), ""); code >= 300 {
		t.Fatalf("ending the access: %d %v", code, out)
	}
	if code, out := alice.do("POST", tokens, `{"expires": "1h"}`); code != 201 {
		t.Errorf("an owner, once the access ended: %d %v", code, out)
	}
}

// TestAnAgentsWayInTakesARecentSignIn: a session left open does what its person does without their password,
// and no more. An agent with the owner role exports every collection with its token, so a person who gives an
// agent a token or an SSH key, the owner preset or a scope it did not have signed in recently, or enters their
// password again. An agent's credential is its proof, and what gives an agent nothing new asks for nothing.
func TestAnAgentsWayInTakesARecentSignIn(t *testing.T) {
	t.Parallel()
	e, c, as, later := agentsAndVault(t)
	alice, bob := as["alice"], as["bob"]
	made := func(b *browser, path, body string) map[string]any {
		t.Helper()
		code, out := b.do("POST", path, body)
		if code != 201 {
			t.Fatalf("%s: %d %v", path, code, out)
		}
		return out
	}
	ops := made(alice, "/api/v1/vault/collections", `{"name": "Ops"}`)["id"].(string)
	made(alice, "/api/v1/vault/items", `{"type": "login", "name": "Root", "collection_ids": ["`+ops+`"], "login": {"username": "root", "password": "Hunter-22-x"}}`)
	steward, _ := made(alice, "/api/v1/agents", `{"name": "steward", "preset": "owner", "machine_access": "all", "expires": "30d"}`)["secret"].(string)
	made(alice, "/api/v1/agents", `{"name": "clerk", "preset": "custom", "scopes": ["status:read", "sessions:read"], "machine_access": "named"}`)
	made(bob, "/api/v1/agents", `{"name": "bobs", "preset": "readonly", "machine_access": "named"}`)
	e.Token(t, "script", "status:read", "sessions:read")

	key := func() string { return `{"key": "` + newPublicKey(t) + `"}` }
	type change struct {
		what, method, path, body string
		by                       *browser
		ok                       int
	}
	changes := []change{
		{"an agent with a token", "POST", "/api/v1/agents", `{"name": "mallory", "preset": "readonly", "machine_access": "named", "expires": "1h"}`, alice, 201},
		{"an agent with the owner preset", "POST", "/api/v1/agents", `{"name": "root", "preset": "owner", "machine_access": "all"}`, alice, 201},
		{"a token for her agent", "POST", "/api/v1/agents/steward/tokens", `{"expires": "1h"}`, alice, 201},
		{"a token for somebody's agent", "POST", "/api/v1/agents/bobs/tokens", `{"expires": "1h"}`, alice, 201},
		{"a token for his own agent", "POST", "/api/v1/agents/bobs/tokens", `{"expires": "1h"}`, bob, 201},
		{"an SSH key", "POST", "/api/v1/agents/clerk/ssh-keys", key(), alice, 201},
		{"a claimed token", "POST", "/api/v1/tokens/script/claim", `{"owner": "alice", "agent": "clerk"}`, alice, 200},
		{"a scope it did not have", "PATCH", "/api/v1/agents/clerk", `{"preset": "custom", "scopes": ["status:read", "sessions:read", "config:write"]}`, alice, 200},
		{"custom scopes beyond the preset", "PATCH", "/api/v1/agents/bobs", `{"preset": "custom", "scopes": ["status:read", "alerts:write"]}`, bob, 200},
		{"the owner preset", "PATCH", "/api/v1/agents/clerk", `{"preset": "owner"}`, alice, 200},
	}
	later(time.Hour)
	entries := len(e.Store.AuditLog(1000))
	for _, x := range changes {
		if code, out := x.by.do(x.method, x.path, x.body); code != 403 || out["code"] != "auth.recent_sign_in" || out["secret"] != nil {
			t.Errorf("%s, an hour after the sign-in: %d %v", x.what, code, out)
		}
	}
	if n := len(e.Store.AuditLog(1000)); n != entries {
		t.Errorf("%d entries for what was refused", n-entries)
	}
	for _, x := range []change{
		{"an agent that has no way in", "POST", "/api/v1/agents", `{"name": "quiet", "preset": "readonly", "machine_access": "named"}`, bob, 201},
		{"fewer scopes", "PATCH", "/api/v1/agents/clerk", `{"preset": "custom", "scopes": ["status:read"]}`, alice, 200},
		{"a person's own SSH key", "POST", "/api/v1/ssh-keys", key(), alice, 201},
	} {
		if code, out := x.by.do(x.method, x.path, x.body); code != x.ok {
			t.Errorf("%s, an hour after the sign-in: %d %v", x.what, code, out)
		}
	}
	if code, out := c.do("POST", "/api/v1/agents/clerk/tokens", steward, `{"expires": "1h"}`); code != 201 {
		t.Errorf("an agent that administers: %d %v", code, out)
	}

	for _, b := range []*browser{alice, bob} {
		if code, out := b.do("POST", "/api/v1/sign-in/confirm", `{"password": "correct horse battery"}`); code != 200 {
			t.Fatalf("entering the password again: %d %v", code, out)
		}
	}
	for _, x := range changes {
		if code, out := x.by.do(x.method, x.path, x.body); code != x.ok {
			t.Errorf("%s, with the password entered again: %d %v", x.what, code, out)
		}
	}
}
