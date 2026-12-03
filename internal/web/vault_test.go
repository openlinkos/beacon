package web

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/vault"
)

// The console's session reaches the vault through the REST API as the person it is, with the session
// the vault rechecks: a person of any role keeps a personal vault there.
func TestConsoleSessionReachesTheVault(t *testing.T) {
	e := newAPIEnv(t)
	v, err := vault.Open(bytes.Repeat([]byte{3}, 32), vault.Deps{Store: e.st, AnchorDir: t.TempDir(), Now: func() time.Time { return e.now }})
	if err != nil {
		t.Fatal(err)
	}
	e.mux = http.NewServeMux()
	e.srv.Register(e.mux)
	(&api.Server{Bridge: e.b, Auth: e.srv.Auth, Log: slog.Default(), Console: e.srv, Vault: v}).Register(e.mux)
	csrf := e.csrf(e.viewer)
	code, out := e.call("POST", "/api/v1/vault/items", e.viewer, `{"type":"login","name":"Mail","login":{"password":"pw-0123456"}}`,
		"X-CSRF-Token", csrf, "Sec-Fetch-Site", "same-origin")
	if code != http.StatusCreated || out["owner"] != "victor" {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	// a session made without signing in has the vault locked: secrets wait for the password
	code, out = e.call("POST", "/api/v1/vault/items/"+id+"/reveal", e.viewer, `{"field":"password","purpose":"copy"}`,
		"X-CSRF-Token", csrf, "Sec-Fetch-Site", "same-origin")
	if code != http.StatusForbidden || out["code"] != "vault.locked" {
		t.Fatalf("reveal while locked: %d %v", code, out)
	}
	req := httptest.NewRequest("POST", "https://beacon.example.com/api/v1/vault/unlock", strings.NewReader(`{"password":"correct horse battery"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: e.viewer})
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	var key string
	for _, c := range rec.Result().Cookies() {
		if c.Name == api.VaultCookie {
			key = c.Value
		}
	}
	if rec.Code != http.StatusOK || key == "" {
		t.Fatalf("unlocking: %d %s", rec.Code, rec.Body)
	}
	code, out = e.call("POST", "/api/v1/vault/items/"+id+"/reveal", "", `{"field":"password","purpose":"copy"}`,
		"X-CSRF-Token", csrf, "Sec-Fetch-Site", "same-origin", "Cookie", sessionCookie+"="+e.viewer+"; "+api.VaultCookie+"="+key)
	if code != http.StatusOK || out["login"].(map[string]any)["password"] != "pw-0123456" {
		t.Fatalf("reveal: %d %v", code, out)
	}
	if code, out = e.call("GET", "/api/v1/vault/items/"+id, e.owner, "", "Sec-Fetch-Site", "same-origin"); code != http.StatusNotFound {
		t.Fatalf("an owner sees another's personal vault: %d %v", code, out)
	}
	if code, out = e.call("GET", "/api/v1/vault", e.viewer, "", "Sec-Fetch-Site", "same-origin"); code != http.StatusOK || out["verified_until"] == nil {
		t.Fatalf("status: %d %v", code, out)
	}
}
