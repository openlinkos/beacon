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

// TestVaultLockInTheConsole: signing in unlocks the vault in the browser, with a cookie of its own;
// locking it refuses secrets with vault.locked until the password unlocks it again; a browser without
// the cookie (one that restarted) finds it locked; and the person's preferences set the timeout.
func TestVaultLockInTheConsole(t *testing.T) {
	e := testutil.New(t)
	agent := people(t, e)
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
	c := client{t, srv}

	alice := &browser{c: c, agent: "Firefox/140"}
	if code, out := alice.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`); code != 200 || alice.vault == "" {
		t.Fatalf("signing in: %d %v, vault cookie %q", code, out, alice.vault)
	}
	code, out := alice.do("POST", "/api/v1/vault/items", `{"type": "login", "name": "Mail", "login": {"username": "alice", "password": "pw-mail-1"}}`)
	id, _ := out["id"].(string)
	if code != 201 || id == "" {
		t.Fatalf("an item: %d %v", code, out)
	}
	reveal := func(b *browser) (int, map[string]any) {
		return b.do("POST", "/api/v1/vault/items/"+id+"/reveal", `{"field": "password", "purpose": "copy"}`)
	}
	if code, out := reveal(alice); code != 200 {
		t.Fatalf("a reveal after signing in: %d %v", code, out)
	}
	code, out = alice.do("GET", "/api/v1/vault", "")
	lock, _ := out["lock"].(map[string]any)
	if code != 200 || lock["locked"] != false || lock["timeout"] != "15m" || lock["locks_at"] == nil {
		t.Fatalf("the status: %d %v", code, out)
	}
	if code, out := alice.do("POST", "/api/v1/vault/activity", ""); code != 200 || out["locked"] != false {
		t.Fatalf("activity: %d %v", code, out)
	}

	// a browser that restarted has the console's cookie but not the vault's
	restarted := &browser{c: c, agent: alice.agent, cookie: alice.cookie, csrf: alice.csrf}
	if code, out := reveal(restarted); code != 403 || out["code"] != "vault.locked" {
		t.Fatalf("a reveal without the vault's cookie: %d %v", code, out)
	}
	if code, out := restarted.do("GET", "/api/v1/vault", ""); code != 200 || out["lock"].(map[string]any)["locked"] != true {
		t.Fatalf("its status: %d %v", code, out)
	}

	// locking at once; the rest still works
	if code, out := alice.do("POST", "/api/v1/vault/lock", ""); code != 200 || out["locked"] != true || alice.vault != "" {
		t.Fatalf("locking: %d %v, cookie %q", code, out, alice.vault)
	}
	if code, out := reveal(alice); code != 403 || out["code"] != "vault.locked" {
		t.Fatalf("a reveal when locked: %d %v", code, out)
	}
	if code, out := alice.do("GET", "/api/v1/vault/items/"+id, ""); code != 200 || out["login"] == nil {
		t.Fatalf("an item without secrets when locked: %d %v", code, out)
	}
	if code, out := alice.do("POST", "/api/v1/vault/activity", ""); code != 200 || out["locked"] != true {
		t.Fatalf("activity never unlocks: %d %v", code, out)
	}

	// unlocking takes the password, under a sign-in's rules
	if code, out := alice.do("POST", "/api/v1/vault/unlock", `{"password": "wrong"}`); code != 403 || out["code"] != "auth.bad_password" || alice.vault != "" {
		t.Fatalf("a wrong password: %d %v", code, out)
	}
	if code, out := alice.do("POST", "/api/v1/vault/unlock", `{"password": "correct horse battery"}`); code != 200 || out["locked"] != false || alice.vault == "" {
		t.Fatalf("unlocking: %d %v", code, out)
	}
	if code, out := reveal(alice); code != 200 {
		t.Fatalf("a reveal after unlocking: %d %v", code, out)
	}

	// the preferences: the timeout, never "never"
	if code, out := alice.do("PATCH", "/api/v1/vault/preferences", `{"lock_timeout": "never"}`); code != 400 || out["code"] != "bad_input" {
		t.Fatalf("never: %d %v", code, out)
	}
	if code, out := alice.do("PATCH", "/api/v1/vault/preferences", `{"lock_timeout": "1h", "excluded_global_equivalent_domains": ["google"]}`); code != 200 || out["lock_timeout"] != "1h" {
		t.Fatalf("an hour: %d %v", code, out)
	}
	code, out = alice.do("GET", "/api/v1/vault/preferences", "")
	if global, _ := out["global_equivalent_domains"].([]any); code != 200 || len(global) == 0 || out["excluded_global_equivalent_domains"].([]any)[0] != "google" {
		t.Fatalf("the preferences: %d %v", code, out)
	}
	if code, out := alice.do("GET", "/api/v1/vault", ""); code != 200 || out["lock"].(map[string]any)["timeout"] != "1h" {
		t.Fatalf("the status after: %d %v", code, out)
	}

	// signing out drops the vault's cookie too
	if code, _ := alice.do("POST", "/api/v1/sign-out", ""); code != 200 || alice.vault != "" {
		t.Fatalf("signing out: %d, cookie %q", code, alice.vault)
	}

	// the lock is the console's: a token has none to unlock, and its status has no lock
	if code, out := c.do("POST", "/api/v1/vault/unlock", agent, `{"password": "correct horse battery"}`); code != 401 || out["code"] != "auth.required" {
		t.Fatalf("an agent unlocking: %d %v", code, out)
	}
}
