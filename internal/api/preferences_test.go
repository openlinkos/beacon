package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestTerminalPreferences: a person keeps how the console's terminal looks on their account, beside their
// language; GET /me gives it back; what the console does not offer is refused, and an agent has no
// preferences.
func TestTerminalPreferences(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	agent := people(t, e)
	p, _ := e.Store.AccountPrincipal("alice")
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Console: testConsole{p}}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	alice := browser{c: client{t, srv}, csrf: "csrf"}

	if code, out := alice.do("GET", "/api/v1/me", ""); code != 200 || out["terminal"] == nil || len(out["terminal"].(map[string]any)) != 0 {
		t.Fatalf("no preferences yet: %d %v", code, out)
	}
	code, out := alice.do("PUT", "/api/v1/me/preferences", `{"terminal": {"font_size": 16, "font_family": "fira-code", "theme": "solarized-dark", "copy_on_select": true}}`)
	if term, _ := out["terminal"].(map[string]any); code != 200 || term["font_size"] != float64(16) || term["theme"] != "solarized-dark" || term["copy_on_select"] != true {
		t.Fatalf("keep: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/v1/me/preferences", `{"language": "zh"}`); code != 200 || out["language"] != "zh" ||
		out["terminal"].(map[string]any)["font_family"] != "fira-code" {
		t.Errorf("the language alone leaves the terminal: %d %v", code, out)
	}
	if code, out := alice.do("GET", "/api/v1/me", ""); code != 200 || out["terminal"].(map[string]any)["font_size"] != float64(16) {
		t.Errorf("GET /me: %d %v", code, out)
	}
	if acc, _ := e.Store.Account("alice"); acc.Terminal == nil || *acc.Terminal != (store.TerminalPrefs{FontSize: 16, FontFamily: "fira-code", Theme: "solarized-dark", CopyOnSelect: true}) || acc.Language != "zh" {
		t.Errorf("the account: %+v", acc)
	}
	for _, bad := range []string{`{}`, `{"terminal": {"font_size": 40}}`, `{"terminal": {"font_size": 9}}`, `{"terminal": {"font_family": "Comic Sans"}}`,
		`{"terminal": {"theme": "neon"}}`, `{"terminal": {"colour": "red"}}`} {
		if code, out := alice.do("PUT", "/api/v1/me/preferences", bad); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", bad, code, out)
		}
	}
	if code, out := alice.do("PUT", "/api/v1/me/preferences", `{"terminal": {}}`); code != 200 || len(out["terminal"].(map[string]any)) != 0 {
		t.Errorf("back to Beacon's own: %d %v", code, out)
	}
	if acc, _ := e.Store.Account("alice"); acc.Terminal != nil {
		t.Errorf("the account keeps %+v", acc.Terminal)
	}
	if code, out := c.do("PUT", "/api/v1/me/preferences", agent, `{"terminal": {"font_size": 12}}`); code != 403 || out["code"] != "auth.person_required" {
		t.Errorf("an agent: %d %v", code, out)
	}
	entries, _, _ := e.Store.AuditQuery(store.AuditFilter{Action: "preferences", Limit: 10})
	var details []string
	for _, a := range entries {
		details = append(details, a.Detail)
	}
	if len(details) != 3 || details[2] != "terminal font size 16, font fira-code, theme solarized-dark, copy on select" || details[1] != "language zh" ||
		!strings.HasPrefix(details[0], "terminal font size default") {
		t.Errorf("the audit log: %q", details)
	}
}
