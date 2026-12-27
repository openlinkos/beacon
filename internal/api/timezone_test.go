package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openlinkos/beacon/internal/config"
)

// TestMeTimezone: GET /me tells a person which time zone Beacon's messages and status pages use, as the
// settings have it now, so that the console can say that its own times are in another.
func TestMeTimezone(t *testing.T) {
	t.Parallel()
	e, _ := setup(t)
	agent := people(t, e)
	mgr, err := config.OpenManager(e.Store, bytes.Repeat([]byte{0x5a}, 32), config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := e.Store.AccountPrincipal("alice")
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Settings: mgr, Console: testConsole{p}}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	alice := browser{c: c, csrf: "csrf"}

	cfg, _ := mgr.Current()
	if code, out := alice.do("GET", "/api/v1/me", ""); code != 200 || cfg.Timezone == "" || out["timezone"] != cfg.Timezone {
		t.Fatalf("a new Beacon's, %s: %d %v", cfg.Timezone, code, out)
	}
	admin := e.Token(t, "admin", "status:read", "accounts:write", "config:write")
	if code, out := c.do("PATCH", "/api/v1/settings/general", admin, `{"settings": {"timezone": "Europe/London"}}`); code != 200 {
		t.Fatalf("change it: %d %v", code, out)
	}
	if code, out := alice.do("GET", "/api/v1/me", ""); code != 200 || out["timezone"] != "Europe/London" {
		t.Errorf("once changed: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/me", agent, ""); code != 200 || out["timezone"] != nil {
		t.Errorf("an agent has no use for it: %d %v", code, out)
	}
}
