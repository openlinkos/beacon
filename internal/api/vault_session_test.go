package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// TestVaultOpenWhileSignedIn: the console's session opens the vault, with no unlock of its own; signing
// out ends it; and the preferences hold the domain rules, with no lock timeout.
func TestVaultOpenWhileSignedIn(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	people(t, e)
	v, err := vault.Open(bytes.Repeat([]byte{7}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Vault: v}
	s.Console = cookieConsole{s}
	mux := http.NewServeMux()
	s.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	alice := &browser{c: client{t, srv}, agent: "Firefox/140"}
	if code, out := alice.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`); code != 200 {
		t.Fatalf("signing in: %d %v", code, out)
	}
	code, out := alice.do("POST", "/api/v1/vault/items", `{"type": "login", "name": "Mail", "login": {"username": "alice", "password": "pw-mail-1"}}`)
	id, _ := out["id"].(string)
	if code != 201 || id == "" {
		t.Fatalf("an item: %d %v", code, out)
	}
	reveal := func(b *browser) (int, map[string]any) {
		return b.do("POST", "/api/v1/vault/items/"+id+"/reveal", `{"field": "password", "purpose": "copy"}`)
	}
	// a browser that restarted has the session's cookie only
	restarted := &browser{c: alice.c, agent: alice.agent, cookie: alice.cookie, csrf: alice.csrf}
	for _, b := range []*browser{alice, restarted} {
		if code, out := reveal(b); code != 200 {
			t.Fatalf("a reveal: %d %v", code, out)
		}
	}
	if code, out := alice.do("GET", "/api/v1/vault", ""); code != 200 || out["lock"] != nil {
		t.Fatalf("the status: %d %v", code, out)
	}

	if code, out := alice.do("PATCH", "/api/v1/vault/preferences", `{"lock_timeout": "1h"}`); code != 400 {
		t.Fatalf("a lock timeout: %d %v", code, out)
	}
	if code, out := alice.do("PATCH", "/api/v1/vault/preferences", `{"excluded_global_equivalent_domains": ["google"]}`); code != 200 {
		t.Fatalf("a domain rule: %d %v", code, out)
	}
	code, out = alice.do("GET", "/api/v1/vault/preferences", "")
	if global, _ := out["global_equivalent_domains"].([]any); code != 200 || len(global) == 0 || out["excluded_global_equivalent_domains"].([]any)[0] != "google" {
		t.Fatalf("the preferences: %d %v", code, out)
	}

	gone := &browser{c: alice.c, agent: alice.agent, cookie: alice.cookie, csrf: alice.csrf}
	if code, _ := alice.do("POST", "/api/v1/sign-out", ""); code != 200 {
		t.Fatal("signing out:", code)
	}
	if code, out := reveal(gone); code != 401 {
		t.Fatalf("a reveal after signing out: %d %v", code, out)
	}
}
