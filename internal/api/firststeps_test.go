package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestHideFirstSteps: a person hides the overview's first steps for good, on their account, and may
// show them again; GET /me says which; an agent has no such preference.
func TestHideFirstSteps(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	agent := people(t, e)
	p, _ := e.Store.AccountPrincipal("alice")
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Console: testConsole{p}}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	alice := browser{c: client{t, srv}, csrf: "csrf"}

	if code, out := alice.do("GET", "/api/v1/me", ""); code != 200 || out["getting_started_hidden"] != nil {
		t.Fatalf("shown at first: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/v1/me/preferences", `{"getting_started_hidden": true}`); code != 200 || out["getting_started_hidden"] != true {
		t.Fatalf("hide: %d %v", code, out)
	}
	if code, out := alice.do("GET", "/api/v1/me", ""); code != 200 || out["getting_started_hidden"] != true {
		t.Errorf("GET /me once hidden: %d %v", code, out)
	}
	if acc, _ := e.Store.Account("alice"); !acc.GettingStartedHidden || acc.Terminal != nil || acc.Language != "" {
		t.Errorf("the account: %+v", acc)
	}
	if code, out := alice.do("PUT", "/api/v1/me/preferences", `{"getting_started_hidden": false}`); code != 200 || out["getting_started_hidden"] != false {
		t.Errorf("show again: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/me/preferences", agent, `{"getting_started_hidden": true}`); code != 403 || out["code"] != "auth.person_required" {
		t.Errorf("an agent: %d %v", code, out)
	}
}
