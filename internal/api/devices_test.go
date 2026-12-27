package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// deviceEnv serves the whole API with a vault, alice (an owner) and bob (on call); authNow and vaultNow
// move the clocks of the sign-in checks and of the vault by the durations they point at.
type deviceEnv struct {
	e        *testutil.Env
	c        client
	v        *vault.Service
	authNow  *time.Duration
	vaultNow *time.Duration
}

func newDeviceEnv(t *testing.T) deviceEnv {
	t.Helper()
	e := testutil.New(t)
	people(t, e)
	var authShift, vaultShift time.Duration
	v, err := vault.Open(bytes.Repeat([]byte{7}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir(),
		Now: func() time.Time { return time.Now().Add(vaultShift) }})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store, Now: func() time.Time { return time.Now().Add(authShift) }}, Log: slog.Default(), Vault: v}
	mux := http.NewServeMux()
	s.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return deviceEnv{e: e, c: client{t, srv}, v: v, authNow: &authShift, vaultNow: &vaultShift}
}

func pkcePair() (verifier, challenge string) {
	verifier = base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte("v"), 32))
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

// connect signs alice's browser in and connects an extension, answering its credential.
func (d deviceEnv) connect(t *testing.T, alice *browser) string {
	t.Helper()
	if alice.cookie == "" {
		if code, out := alice.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`); code != 200 {
			t.Fatalf("signing in: %d %v", code, out)
		}
	}
	verifier, challenge := pkcePair()
	code, out := alice.do("POST", "/api/v1/devices/authorise", `{"challenge": "`+challenge+`", "name": "Chrome on macOS"}`)
	if code != 200 || out["code"] == nil {
		t.Fatalf("approving: %d %v", code, out)
	}
	code, out = d.c.do("POST", "/api/v1/devices/token", "", `{"code": "`+out["code"].(string)+`", "code_verifier": "`+verifier+`"}`)
	token, _ := out["token"].(string)
	if code != 200 || !strings.HasPrefix(token, store.DevicePrefix) {
		t.Fatalf("exchanging: %d %v", code, out)
	}
	return token
}

func TestDeviceConnect(t *testing.T) {
	t.Parallel()
	d := newDeviceEnv(t)
	alice := &browser{c: d.c, agent: "Firefox/140"}
	if code, _ := alice.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`); code != 200 {
		t.Fatal("signing in")
	}
	verifier, challenge := pkcePair()
	body := `{"challenge": "` + challenge + `", "name": "Chrome on macOS"}`

	// approving needs the console session, its CSRF secret, Beacon's own pages and a recent sign-in
	if code, out := d.c.do("POST", "/api/v1/devices/authorise", "", body); code != 401 {
		t.Fatalf("without a session: %d %v", code, out)
	}
	csrf := alice.csrf
	alice.csrf = ""
	if code, out := alice.do("POST", "/api/v1/devices/authorise", body); code != 403 || out["code"] != "auth.csrf" {
		t.Fatalf("without the CSRF secret: %d %v", code, out)
	}
	alice.csrf = csrf
	other := &browser{c: d.c, cookie: alice.cookie, csrf: alice.csrf, headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}
	if code, out := other.do("POST", "/api/v1/devices/authorise", body); code != 403 || out["code"] != "auth.cross_origin" {
		t.Fatalf("from another site: %d %v", code, out)
	}
	if code, out := alice.do("POST", "/api/v1/devices/authorise", `{"challenge": "short", "name": "x"}`); code != 400 || out["code"] != "bad_input" {
		t.Fatalf("a bad challenge: %d %v", code, out)
	}
	*d.authNow = time.Hour
	if code, out := alice.do("POST", "/api/v1/devices/authorise", body); code != 403 || out["code"] != "auth.recent_sign_in" {
		t.Fatalf("an old sign-in: %d %v", code, out)
	}
	*d.authNow = 0

	// the code works once, with the verifier
	_, out := alice.do("POST", "/api/v1/devices/authorise", body)
	approval := out["code"].(string)
	wrong, _ := pkcePair()
	if code, out := d.c.do("POST", "/api/v1/devices/token", "", `{"code": "`+approval+`", "code_verifier": "`+wrong+`x"}`); code != 400 || out["code"] != "device.code_invalid" {
		t.Fatalf("a wrong verifier: %d %v", code, out)
	}
	if code, out := d.c.do("POST", "/api/v1/devices/token", "", `{"code": "`+approval+`", "code_verifier": "`+verifier+`"}`); code != 400 || out["code"] != "device.code_invalid" {
		t.Fatalf("a code tried with a wrong verifier still works: %d %v", code, out)
	}
	_, out = alice.do("POST", "/api/v1/devices/authorise", body)
	approval = out["code"].(string)
	code, out := d.c.do("POST", "/api/v1/devices/token", "", `{"code": "`+approval+`", "code_verifier": "`+verifier+`"}`)
	token, _ := out["token"].(string)
	if code != 200 || !strings.HasPrefix(token, store.DevicePrefix) || out["user"].(map[string]any)["username"] != "alice" {
		t.Fatalf("exchanging: %d %v", code, out)
	}
	if code, out := d.c.do("GET", "/api/v1/devices/current", token, ""); code != 200 || out["device"].(map[string]any)["name"] != "Chrome on macOS" {
		t.Fatalf("the device: %d %v", code, out)
	}
	// a code used again revokes what it bought
	if code, _ := d.c.do("POST", "/api/v1/devices/token", "", `{"code": "`+approval+`", "code_verifier": "`+verifier+`"}`); code != 400 {
		t.Fatalf("a code used twice: %d", code)
	}
	if code, out := d.c.do("GET", "/api/v1/devices/current", token, ""); code != 401 || out["code"] != "auth.invalid" {
		t.Fatalf("the credential of a replayed code: %d %v", code, out)
	}

	// connected: in the sign-in log, the audit log, the sessions and the devices
	token = d.connect(t, alice)
	ins, _, _ := d.e.Store.SignIns(store.SignInFilter{Username: "alice", Kind: store.SignInExtension})
	if len(ins) == 0 || ins[0].Result != store.SignInSuccess || ins[0].Method != store.MethodApproval || ins[0].Detail != "Chrome on macOS" {
		t.Fatalf("the sign-in log: %+v", ins)
	}
	entries, _, _ := d.e.Store.AuditQuery(store.AuditFilter{Action: "extension_connect"})
	if len(entries) == 0 || entries[0].Actor != "alice" || entries[0].Via != "extension" || strings.Contains(entries[0].Detail, token) {
		t.Fatalf("the audit log: %+v", entries)
	}
	code, out = alice.do("GET", "/api/v1/me/sessions", "")
	kinds := map[string]int{}
	for _, s := range out["sessions"].([]any) {
		kinds[s.(map[string]any)["kind"].(string)]++
	}
	if code != 200 || kinds["console"] != 1 || kinds["extension"] != 1 {
		t.Fatalf("the sessions: %d %v", code, out)
	}
	code, out = alice.do("GET", "/api/v1/devices", "")
	devices, _ := out["devices"].([]any)
	if code != 200 || len(devices) != 1 {
		t.Fatalf("the devices: %d %v", code, out)
	}
	id := devices[0].(map[string]any)["id"].(string)
	if code, _ := alice.do("DELETE", "/api/v1/devices/"+id, ""); code != 204 {
		t.Fatalf("disconnecting from the console: %d", code)
	}
	if code, _ := d.c.do("GET", "/api/v1/vault/items", token, ""); code != 401 {
		t.Fatalf("a disconnected extension: %d", code)
	}

	// the extension disconnects itself
	token = d.connect(t, alice)
	if code, _ := d.c.do("DELETE", "/api/v1/devices/current", token, ""); code != 204 {
		t.Fatalf("disconnecting itself: %d", code)
	}
	if code, _ := d.c.do("GET", "/api/v1/devices/current", token, ""); code != 401 {
		t.Fatalf("after disconnecting itself: %d", code)
	}
	if code, out := d.c.do("DELETE", "/api/v1/devices/current", d.e.Token(t, "script", "status:read"), ""); code != 404 || out["code"] != "device.not_found" {
		t.Fatalf("a token disconnecting a current device: %d %v", code, out)
	}
}

// TestDeviceReachesOnlyTheVault: a device credential reaches the vault's logins and nothing else, never
// as an agent, a token or the console.
func TestDeviceReachesOnlyTheVault(t *testing.T) {
	t.Parallel()
	d := newDeviceEnv(t)
	alice := &browser{c: d.c, agent: "Firefox/140"}
	token := d.connect(t, alice)

	public := map[string]bool{"GET /api/v1/i18n": true, vaultPublicRoute: true, vaultPublicFileRoute: true}
	param := regexp.MustCompile(`\{[a-z_]+(\.\.\.)?\}`)
	refused := 0
	for _, route := range Routes {
		method, path, _ := strings.Cut(route, " ")
		if public[route] || deviceRoutes[route] {
			continue
		}
		req, _ := http.NewRequest(method, d.c.srv.URL+param.ReplaceAllString(path, "x"), strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := d.c.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out struct{ Code string }
		_ = json.NewDecoder(res.Body).Decode(&out)
		_ = res.Body.Close()
		switch {
		case res.StatusCode == 403 && out.Code == "auth.device_scope": // a bearer route
			refused++
		case res.StatusCode == 401 && out.Code == "auth.required": // a route for the console's session only
		case res.StatusCode == 404 && out.Code == "": // not served by this test's server
		default:
			t.Errorf("%s with a device credential: %d %s", route, res.StatusCode, out.Code)
		}
	}
	if refused < 100 {
		t.Errorf("only %d routes refused the device credential; is the test reaching them?", refused)
	}

	// never a token, an agent or a console session elsewhere
	if _, ok := d.e.Store.Authenticate(token); ok {
		t.Error("the device credential authenticates as a token (MCP, the pages)")
	}
	if _, err := d.e.Store.ConsoleSessionByID(token); err == nil {
		t.Error("the device credential opens the console")
	}
	cookie := &browser{c: d.c, cookie: token}
	if code, _ := cookie.do("GET", "/api/v1/me/sessions", ""); code != 401 {
		t.Errorf("the device credential as the console's cookie: %d", code)
	}
	if code, out := d.c.do("GET", "/api/v1/me", token, ""); code != 403 || out["code"] != "auth.device_scope" {
		t.Errorf("who the device is: %d %v", code, out)
	}

	// a new password ends it; so does disabling the account
	if code, out := alice.do("PUT", "/api/v1/me/password", `{"current_password": "correct horse battery", "new_password": "a brand new password"}`); code != 200 {
		t.Fatalf("changing the password: %d %v", code, out)
	}
	if code, _ := d.c.do("GET", "/api/v1/vault/items", token, ""); code != 401 {
		t.Errorf("the device credential survives a new password: %d", code)
	}
	secret, _, err := d.e.Store.CreateDeviceSession(mustAccount(t, d.e.Store, "bob"), "Edge", store.SessionInfo{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.e.Store.UpdateAccount("bob", func(a *store.Account) error { a.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if code, _ := d.c.do("GET", "/api/v1/vault/items", secret, ""); code != 401 {
		t.Errorf("a disabled person's device credential: %d", code)
	}
}

func mustAccount(t *testing.T, s *store.Store, name string) store.Account {
	t.Helper()
	a, ok := s.Account(name)
	if !ok {
		t.Fatalf("no account %s", name)
	}
	return a
}

func TestDeviceVault(t *testing.T) {
	t.Parallel()
	d := newDeviceEnv(t)
	alice := &browser{c: d.c, agent: "Firefox/140"}
	token := d.connect(t, alice)

	acc := mustAccount(t, d.e.Store, "alice")
	sid, _, _ := d.e.Store.CreateAccountSession(acc, time.Hour, store.SessionInfo{})
	p, _ := d.e.Store.AccountPrincipal("alice")
	p = p.InConsoleSession(sid)
	add := func(in string) string {
		t.Helper()
		var item vault.ItemInput
		if err := json.Unmarshal([]byte(in), &item); err != nil {
			t.Fatal(err)
		}
		it, err := d.v.CreateItem(t.Context(), p, "api", item)
		if err != nil {
			t.Fatal(err)
		}
		return it.ID
	}
	example := add(`{"type": "login", "name": "Example", "login": {"username": "alice", "password": "pw-example-1", "totp": "JBSWY3DPEHPK3PXP",
		"uris": [{"uri": "https://example.com"}]}, "fields": [{"name": "pin", "type": "hidden", "value": "4321"},
		{"name": "id=j_pass", "type": "linked", "value": "password"}], "notes": "private notes"}`)
	add(`{"type": "login", "name": "Exact", "login": {"username": "a", "password": "pw-exact-22", "uris": [{"uri": "https://example.com/login", "match": "exact"}]}}`)
	bank := add(`{"type": "login", "name": "Bank", "reprompt": true, "login": {"username": "alice", "password": "pw-bank-333", "uris": [{"uri": "https://bank.example.org"}]}}`)
	note := add(`{"type": "note", "name": "Note", "notes": "a note about example.com"}`)

	names := func(path string) []string {
		t.Helper()
		code, out := d.c.do("GET", path, token, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", path, code, out)
		}
		var got []string
		for _, it := range out["items"].([]any) {
			got = append(got, it.(map[string]any)["name"].(string))
		}
		return got
	}
	if got := strings.Join(names("/api/v1/vault/items"), ","); got != "Bank,Exact,Example" {
		t.Errorf("all the device lists: %s", got)
	}
	if got := strings.Join(names("/api/v1/vault/items?type=note"), ","); got != "Bank,Exact,Example" {
		t.Errorf("the device asked for notes: %s", got)
	}
	if got := strings.Join(names("/api/v1/vault/items?uri=https%3A%2F%2Fwww.example.com%2Flogin"), ","); got != "Example" {
		t.Errorf("for www.example.com: %s", got)
	}
	if got := strings.Join(names("/api/v1/vault/items?uri=https%3A%2F%2Fexample.com%2Flogin"), ","); got != "Exact,Example" {
		t.Errorf("for example.com/login: %s", got)
	}
	if code, out := d.c.do("GET", "/api/v1/vault/items?uri=%00", token, ""); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a bad page address: %d %v", code, out)
	}

	// a password to fill: only the password, with the linked fields that say where it goes, recorded with
	// via extension
	code, out := d.c.do("POST", "/api/v1/vault/items/"+example+"/reveal", token, `{"field": "password", "purpose": "fill"}`)
	login, _ := out["login"].(map[string]any)
	fields, _ := out["fields"].([]any)
	if code != 200 || login["password"] != "pw-example-1" || login["username"] != "alice" || login["totp"] != nil || out["totp"] != nil ||
		len(fields) != 1 || fmt.Sprint(fields[0]) != "map[name:id=j_pass type:linked value:password]" || out["notes"] != nil || out["password_history"] != nil {
		t.Fatalf("filling: %d %v", code, out)
	}
	entries, _, _ := d.e.Store.AuditQuery(store.AuditFilter{Target: example})
	if len(entries) == 0 || entries[0].Action != "vault.item.fill" || entries[0].Via != "extension" || entries[0].Detail != "password" {
		t.Fatalf("the reveal's record: %+v", entries)
	}
	code, out = d.c.do("POST", "/api/v1/vault/items/"+example+"/reveal", token, `{"field": "totp", "purpose": "copy"}`)
	login, _ = out["login"].(map[string]any)
	if totp, _ := out["totp"].(map[string]any); code != 200 || totp["code"] == nil || login["password"] != nil || login["totp"] != nil || out["fields"] != nil {
		t.Fatalf("a TOTP code: %d %v", code, out)
	}
	for _, body := range []string{`{"field": "password", "purpose": "view"}`, `{"field": "notes", "purpose": "copy"}`, `{}`} {
		if code, out := d.c.do("POST", "/api/v1/vault/items/"+example+"/reveal", token, body); code != 400 || out["code"] != "bad_input" {
			t.Errorf("revealing %s: %d %v", body, code, out)
		}
	}
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+note+"/reveal", token, `{"field": "password", "purpose": "copy"}`); code != 403 || out["code"] != "vault.denied" {
		t.Errorf("revealing a note: %d %v", code, out)
	}

	// a reprompt item asks for the password every time
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+bank+"/reveal", token, `{"field": "password", "purpose": "fill"}`); code != 403 || out["code"] != "vault.password_wrong" {
		t.Errorf("a reprompt item without the password: %d %v", code, out)
	}
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+bank+"/reveal", token, `{"field": "password", "purpose": "fill", "password": "correct horse battery"}`); code != 200 {
		t.Errorf("a reprompt item with the password: %d %v", code, out)
	}

	// outside the recent sign-in window, the password again
	*d.vaultNow = time.Hour
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+example+"/reveal", token, `{"field": "password", "purpose": "copy"}`); code != 403 || out["code"] != "vault.reauth_required" {
		t.Fatalf("an old connection: %d %v", code, out)
	}
	if code, out := d.c.do("POST", "/api/v1/vault/verify", token, `{"password": "wrong"}`); code != 403 || out["code"] != "vault.password_wrong" {
		t.Fatalf("a wrong password: %d %v", code, out)
	}
	if code, out := d.c.do("POST", "/api/v1/vault/verify", token, `{"password": "correct horse battery"}`); code != 200 {
		t.Fatalf("the password again: %d %v", code, out)
	}
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+example+"/reveal", token, `{"field": "password", "purpose": "copy"}`); code != 200 {
		t.Fatalf("after the password again: %d %v", code, out)
	}
	// a console session's re-entered password does not count for the device, nor the other way round
	if until := d.v.VerifiedUntil(p); !until.IsZero() {
		t.Errorf("the device's password counted for the console: %v", until)
	}
}
