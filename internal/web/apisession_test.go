package web

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// apiEnv serves the REST API beside the console, taking the console's sessions, as cmd/beacon wires
// them, and signs in two people: an owner and a viewer.
type apiEnv struct {
	*env
	owner, viewer string // their session ids
}

func newAPIEnv(t *testing.T) *apiEnv {
	t.Helper()
	e := newEnv(t, i18n.EN)
	(&api.Server{Bridge: e.b, Auth: e.srv.Auth, Log: slog.Default(), Console: e.srv}).Register(e.mux)
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := e.st.Join(code, "olivia", "Olivia", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	code, _, err = e.st.CreateInvitation("viewer", "", store.LinkMaker{Name: "olivia", Key: "user:olivia"})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := e.st.Join(code, "victor", "", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	ae := &apiEnv{env: e}
	for who, a := range map[*string]store.Account{&ae.owner: owner, &ae.viewer: viewer} {
		id, _, err := e.st.CreateAccountSession(a, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		*who = id
	}
	return ae
}

// call sends a request to the API with the session cookie (none when session is ""), the headers given
// as name, value pairs, and a JSON body when body is not "".
func (e *apiEnv) call(method, path, session, body string, headers ...string) (int, map[string]any) {
	e.t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "https://beacon.example.com"+path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if session != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: session})
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (e *apiEnv) csrf(session string) string {
	cs, err := e.st.ConsoleSessionByID(session)
	if err != nil {
		e.t.Fatal(err)
	}
	return cs.CSRF
}

func TestAPITakesConsoleSession(t *testing.T) {
	e := newAPIEnv(t)
	ack := "/api/v1/alerts/" + e.id + "/ack"

	if code, out := e.call("GET", "/api/v1/alerts", e.viewer, "", "Sec-Fetch-Site", "same-origin"); code != http.StatusOK || out["alerts"] == nil {
		t.Fatalf("a signed-in person reads with the cookie: %d %v", code, out)
	}
	if code, out := e.call("GET", "/api/v1/alerts", "", ""); code != http.StatusUnauthorized || out["code"] != "auth.required" {
		t.Errorf("without the cookie or a token: %d %v", code, out)
	}
	if code, out := e.call("GET", "/api/v1/alerts", "not-a-session", ""); code != http.StatusUnauthorized || out["code"] != "auth.required" {
		t.Errorf("a cookie naming no session: %d %v", code, out)
	}

	// Writes carry the session's CSRF secret.
	for name, headers := range map[string][]string{"none": nil, "wrong": {"X-CSRF-Token", "not-the-secret"}, "another session's": {"X-CSRF-Token", e.csrf(e.viewer)}} {
		if code, out := e.call("POST", ack, e.owner, "", headers...); code != http.StatusForbidden || out["code"] != "auth.csrf" {
			t.Errorf("%s CSRF secret: %d %v", name, code, out)
		}
	}
	if code, out := e.call("POST", ack, e.owner, "", "X-CSRF-Token", e.csrf(e.owner)); code != http.StatusOK {
		t.Fatalf("with the CSRF secret: %d %v", code, out)
	}
	if !audited(e.st, "olivia", "ack") {
		t.Error("the acknowledgement is not audited as the person")
	}
	entries, _, _ := e.st.AuditQuery(store.AuditFilter{Actor: "olivia", Action: "ack", Limit: 1})
	if len(entries) == 0 || entries[0].Via != "console" {
		t.Errorf("the console's writes are audited via the console: %+v", entries)
	}

	// Never from another origin, not even to read.
	for name, headers := range map[string][]string{
		"cross-site":     {"Sec-Fetch-Site", "cross-site"},
		"same-site":      {"Sec-Fetch-Site", "same-site"},
		"another origin": {"Origin", "https://evil.example.com"},
	} {
		if code, out := e.call("GET", "/api/v1/alerts", e.viewer, "", headers...); code != http.StatusForbidden || out["code"] != "auth.cross_origin" {
			t.Errorf("%s read: %d %v", name, code, out)
		}
		h := append([]string{"X-CSRF-Token", e.csrf(e.owner)}, headers...)
		if code, out := e.call("POST", ack, e.owner, "", h...); code != http.StatusForbidden || out["code"] != "auth.cross_origin" {
			t.Errorf("%s write: %d %v", name, code, out)
		}
	}
	if code, out := e.call("GET", "/api/v1/alerts", e.viewer, "", "Origin", "https://beacon.example.com"); code != http.StatusOK {
		t.Errorf("from Beacon's own origin: %d %v", code, out)
	}
}

func TestAPISessionReadsTheRoleAfresh(t *testing.T) {
	e := newAPIEnv(t)
	ack := "/api/v1/alerts/" + e.id + "/ack"
	if code, out := e.call("POST", ack, e.viewer, "", "X-CSRF-Token", e.csrf(e.viewer)); code != http.StatusForbidden || out["code"] != "auth.scope" {
		t.Fatalf("a viewer acknowledging: %d %v", code, out)
	}
	if _, err := e.st.UpdateAccount("victor", func(a *store.Account) error { a.Role = "oncall"; return nil }); err != nil {
		t.Fatal(err)
	}
	if code, out := e.call("POST", ack, e.viewer, "", "X-CSRF-Token", e.csrf(e.viewer)); code != http.StatusOK {
		t.Fatalf("once on call: %d %v", code, out)
	}
	if _, err := e.st.UpdateAccount("victor", func(a *store.Account) error { a.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if code, out := e.call("GET", "/api/v1/alerts", e.viewer, ""); code != http.StatusUnauthorized {
		t.Errorf("a disabled person's session: %d %v", code, out)
	}
}

func TestAPIBearerBesideCookie(t *testing.T) {
	e := newAPIEnv(t)
	reader := e.token("reader", "status:read")
	if code, out := e.call("GET", "/api/v1/alerts", "", "", "Authorization", "Bearer "+reader); code != http.StatusOK {
		t.Fatalf("a bearer token: %d %v", code, out)
	}
	// A bearer token, when there is one, is what counts: not the owner's session beside it, and it
	// needs no CSRF secret, being no cookie.
	if code, out := e.call("POST", "/api/v1/alerts/"+e.id+"/ack", e.owner, "", "Authorization", "Bearer "+reader); code != http.StatusForbidden || out["code"] != "auth.scope" {
		t.Errorf("a read token beside an owner's cookie: %d %v", code, out)
	}
	if code, out := e.call("GET", "/api/v1/alerts", e.owner, "", "Authorization", "Bearer lbt_wrong"); code != http.StatusUnauthorized || out["code"] != "auth.invalid" {
		t.Errorf("a wrong token beside a cookie: %d %v", code, out)
	}
}
