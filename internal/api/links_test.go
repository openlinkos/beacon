package api

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// TestOneTimeLinks: setting up, joining and resetting over REST. Each link says what it is for, signs
// the person in when used and is used up; one that does not work says why, and guessing codes counts
// against the address.
func TestOneTimeLinks(t *testing.T) {
	t.Parallel()
	e, c, pol, _ := signInEnv(t)
	anon := &browser{c: c}
	path := func(code string) string { return "/api/v1/links/" + url.PathEscape(code) }

	setupCode, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if code, out := anon.do("GET", path(setupCode), ""); code != 200 || out["kind"] != "setup" || out["role"] != "owner" {
		t.Fatalf("the setup link: %d %v", code, out)
	}
	other := &browser{c: c, headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}
	if code, out := other.do("POST", path(setupCode), `{"username": "alice", "password": "correct horse battery"}`); code != 403 || out["code"] != "auth.cross_origin" {
		t.Fatalf("from another site: %d %v", code, out)
	}
	if code, out := anon.do("POST", path(setupCode), `{"username": "alice", "password": "alice"}`); code != 400 || out["code"] != "password.weak" {
		t.Fatalf("a weak password: %d %v", code, out)
	}
	alice := &browser{c: c}
	if code, out := alice.do("POST", path(setupCode), `{"username": "Alice", "display_name": "Alice", "password": "correct horse battery"}`); code != 200 || out["status"] != "signed_in" || alice.cookie == "" {
		t.Fatalf("setting up: %d %v", code, out)
	}
	if code, out := alice.do("GET", "/api/v1/me/two-factor", ""); code != 200 || out["enabled"] != false {
		t.Fatalf("signed in after setup: %d %v", code, out)
	}
	if code, out := anon.do("GET", path(setupCode), ""); code != 404 || out["code"] != "link.not_found" {
		t.Fatalf("a used setup link: %d %v", code, out)
	}
	again, _, err := e.Store.CreateSetupLink()
	if err == nil {
		if code, out := anon.do("GET", path(again), ""); code != 409 || out["code"] != "setup.done" {
			t.Fatalf("a setup link once set up: %d %v", code, out)
		}
	}

	// an invitation
	owner := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	inv, err := e.Bridge.Invite(context.Background(), owner, "oncall", "welcome")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(inv.URL)
	invCode := u.Query().Get("code")
	if u.Path != "/workspace/join" || invCode == "" {
		t.Fatalf("the invitation's address: %s", inv.URL)
	}
	if code, out := anon.do("GET", path(invCode), ""); code != 200 || out["kind"] != "invite" || out["role"] != "oncall" || out["note"] != "welcome" || out["invited_by"] != "alice" {
		t.Fatalf("the invitation: %d %v", code, out)
	}
	if code, out := anon.do("POST", path(invCode), `{"username": "alice", "password": "bob's own password"}`); code != 409 || out["code"] != "user.exists" {
		t.Fatalf("a taken username: %d %v", code, out)
	}
	if code, out := anon.do("POST", path(invCode), `{"username": "Bad Name", "password": "bob's own password"}`); code != 400 || out["code"] != "user.bad_username" {
		t.Fatalf("a bad username: %d %v", code, out)
	}
	bob := &browser{c: c}
	if code, out := bob.do("POST", path(invCode), `{"username": "bob", "password": "bob's own password"}`); code != 200 || out["status"] != "signed_in" {
		t.Fatalf("joining: %d %v", code, out)
	}
	if a, ok := e.Store.Account("bob"); !ok || a.Role != "oncall" {
		t.Fatalf("bob: %+v", a)
	}

	// a reset, with the agents' tokens it may revoke; two-factor required: sign in next
	if _, err := e.Store.CreateAgent(store.Agent{Name: "codex", Owner: "bob", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.Store.CreateAgentToken("codex", 24*time.Hour, "bob")
	if err != nil {
		t.Fatal(err)
	}
	reset, err := e.Bridge.ResetLink(context.Background(), owner, "bob")
	if err != nil {
		t.Fatal(err)
	}
	u, _ = url.Parse(reset.URL)
	resetCode := u.Query().Get("code")
	code, out := anon.do("GET", path(resetCode), "")
	if tokens, _ := out["tokens"].([]any); code != 200 || out["kind"] != "reset" || out["user"] != "bob" || len(tokens) != 1 || tokens[0] != "codex" {
		t.Fatalf("the reset link: %d %v", code, out)
	}
	pol.RequireTwoFactor = true
	if code, out := anon.do("POST", path(resetCode), `{"password": "bob's brand new password", "revoke_tokens": true}`); code != 200 || out["status"] != "sign_in" || anon.cookie != "" {
		t.Fatalf("resetting with two-factor required: %d %v", code, out)
	}
	if _, ok := e.Store.Authenticate(secret); ok {
		t.Error("the agent's token outlives a reset that revokes it")
	}
	if _, err := e.Store.SignIn("bob", "bob's brand new password"); err != nil {
		t.Errorf("the new password: %v", err)
	}

	// guessing codes locks the address out
	for range maxFails {
		anon.do("GET", path("not-a-code"), "")
	}
	if code, out := anon.do("GET", path("not-a-code"), ""); code != 429 || out["code"] != "auth.too_many_failures" {
		t.Fatalf("after guessing: %d %v", code, out)
	}
}

// TestOneTimeLinkProblems: a link survives a failed attempt; an expired one says it expired even after a
// newer one was made; one whose maker may no longer make it says it was withdrawn.
func TestOneTimeLinkProblems(t *testing.T) {
	t.Parallel()
	e, c, _, _ := signInEnv(t)
	anon := &browser{c: c}
	path := func(code string) string { return "/api/v1/links/" + url.PathEscape(code) }
	now := time.Now()
	e.Store.SetClock(func() time.Time { return now })

	old, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(31 * time.Minute)
	fresh, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if code, out := anon.do("GET", path(old), ""); code != 410 || out["code"] != "link.expired" {
		t.Fatalf("an expired setup link after a newer one: %d %v", code, out)
	}
	if code, out := anon.do("POST", path(fresh), `{"username": "alice", "password": "password123"}`); code != 400 || out["code"] != "password.weak" {
		t.Fatalf("a common password: %d %v", code, out)
	}
	if code, out := anon.do("POST", path(fresh), `{"username": "alice", "password": "correct horse battery"}`); code != 200 || out["status"] != "signed_in" {
		t.Fatalf("the setup link after a failed attempt: %d %v", code, out)
	}

	e.Token(t, "admin", store.PeopleScopes...)
	inv, _, err := e.Store.CreateInvitation("viewer", "", store.LinkMaker{Name: "admin", Key: "token:admin"})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := anon.do("GET", path(inv), ""); code != 200 {
		t.Fatalf("the invitation: %d", code)
	}
	if _, err := e.Store.UpdateToken("admin", func(t *store.Token) error { t.Scopes = []string{"status:read"}; return nil }); err != nil {
		t.Fatal(err)
	}
	if code, out := anon.do("GET", path(inv), ""); code != 410 || out["code"] != "link.withdrawn" {
		t.Fatalf("an invitation whose maker lost accounts:write: %d %v", code, out)
	}
}
