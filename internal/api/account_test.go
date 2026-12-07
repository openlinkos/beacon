package api

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/totp"
)

// browser is a person's browser against the API: the session cookie and its CSRF secret, as the console
// sends them (the test server is plain HTTP, where a client would not send a Secure cookie).
type browser struct {
	c        client
	cookie   string
	vault    string // the vault's unlock in this browser (VaultCookie)
	remember string // this browser remembered for the second step (RememberCookie)
	csrf     string
	agent    string
	headers  map[string]string
}

// unlockedIn is p, in a console session, with the vault unlocked in its browser, as signing in leaves it.
func unlockedIn(t *testing.T, st *store.Store, p store.Principal) store.Principal {
	t.Helper()
	key, err := st.UnlockVault(p, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return p.WithVaultKey(key)
}

func (b *browser) do(method, path, body string) (int, map[string]any) {
	b.c.t.Helper()
	req, _ := http.NewRequest(method, b.c.srv.URL+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.cookie != "" {
		req.Header.Set("Cookie", ConsoleCookie+"="+b.cookie)
	}
	if b.vault != "" {
		req.Header.Add("Cookie", VaultCookie+"="+b.vault)
	}
	if b.remember != "" {
		req.Header.Add("Cookie", RememberCookie+"="+b.remember)
	}
	if b.csrf != "" && method != http.MethodGet {
		req.Header.Set(CSRFHeader, b.csrf)
	}
	req.Header.Set("User-Agent", b.agent)
	for k, v := range b.headers {
		req.Header.Set(k, v)
	}
	resp, err := b.c.srv.Client().Do(req)
	if err != nil {
		b.c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	for _, ck := range resp.Cookies() {
		if ck.Name == ConsoleCookie {
			if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteStrictMode || ck.Path != "/" {
				b.c.t.Errorf("the session cookie: %+v", ck)
			}
			b.cookie = ck.Value
		}
		if ck.Name == VaultCookie {
			if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteStrictMode || ck.Path != "/" || !ck.Expires.IsZero() || ck.MaxAge > 0 {
				b.c.t.Errorf("the vault's cookie: %+v", ck)
			}
			b.vault = ck.Value
		}
		if ck.Name == RememberCookie {
			if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || ck.Value != "" && ck.MaxAge < 29*24*3600 {
				b.c.t.Errorf("the remembered device's cookie: %+v", ck)
			}
			b.remember = ck.Value
		}
	}
	if csrf, ok := out["csrf"].(string); ok {
		b.csrf = csrf
	}
	return resp.StatusCode, out
}

func twoFactorKey(t *testing.T) cipher.AEAD {
	t.Helper()
	blk, err := aes.NewCipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	a, err := cipher.NewGCM(blk)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// signInEnv serves the API with a policy the test may change.
func signInEnv(t *testing.T) (*testutil.Env, client, *SignInPolicy, *Server) {
	t.Helper()
	e := testutil.New(t)
	e.Store.SetTwoFactorKey(twoFactorKey(t))
	pol := DefaultPolicy
	srv := &Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store, Policy: func() SignInPolicy { return pol }}, Log: slog.Default()}
	mux := http.NewServeMux()
	srv.Register(mux)
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	return e, client{t, hs}, &pol, srv
}

func codeFor(t *testing.T, secret string, step int64) string {
	t.Helper()
	b, err := totp.Decode(secret)
	if err != nil {
		t.Fatal(err)
	}
	return totp.New(b, "", "").At(step)
}

func nowStep() int64 { return time.Now().Unix() / 30 }

// TestSignInSaysWhenSetupIsDue: until Beacon has an account, GET /sign-in says so, without a credential,
// so that the sign-in page points at beacon setup rather than asking for a password nobody has.
func TestSignInSaysWhenSetupIsDue(t *testing.T) {
	e, c, _, _ := signInEnv(t)
	anyone := &browser{c: c}
	if code, out := anyone.do("GET", "/api/v1/sign-in", ""); code != 200 || out["setup_required"] != true {
		t.Fatalf("before the first account: %d %v", code, out)
	}
	people(t, e)
	if code, out := anyone.do("GET", "/api/v1/sign-in", ""); code != 200 || out["setup_required"] != false {
		t.Fatalf("once there is an account: %d %v", code, out)
	}
}

func TestSignInWithTwoFactor(t *testing.T) {
	e, c, pol, _ := signInEnv(t)
	people(t, e)
	alice := &browser{c: c, agent: "Firefox/140"}

	if code, out := alice.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "wrong password here"}`); code != 401 || out["code"] != "auth.bad_credentials" {
		t.Fatalf("a wrong password: %d %v", code, out)
	}
	if code, out := alice.do("POST", "/api/v1/sign-in", `{"username": "nobody", "password": "wrong password here"}`); code != 401 || out["code"] != "auth.bad_credentials" {
		t.Fatalf("an unknown username: %d %v", code, out)
	}
	other := &browser{c: c, headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}
	if code, out := other.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`); code != 403 || out["code"] != "auth.cross_origin" {
		t.Fatalf("from another site: %d %v", code, out)
	}
	code, out := alice.do("POST", "/api/v1/sign-in", `{"username": "Alice", "password": "correct horse battery", "next": "//evil.example.com"}`)
	if code != 200 || out["status"] != "signed_in" || alice.cookie == "" || alice.csrf == "" || out["next"] != nil {
		t.Fatalf("signing in: %d %v", code, out)
	}
	if u, _ := out["user"].(map[string]any); u["username"] != "alice" || u["two_factor"] != false {
		t.Fatalf("the user: %v", out["user"])
	}

	// changes need the session's CSRF secret
	csrf := alice.csrf
	alice.csrf = ""
	if code, out := alice.do("POST", "/api/v1/me/two-factor", `{"password": "correct horse battery"}`); code != 403 || out["code"] != "auth.csrf" {
		t.Fatalf("without the CSRF secret: %d %v", code, out)
	}
	alice.csrf = csrf
	if code, out := alice.do("POST", "/api/v1/me/two-factor", `{"password": "wrong"}`); code != 403 || out["code"] != "auth.bad_password" {
		t.Fatalf("setting up with a wrong password: %d %v", code, out)
	}
	code, out = alice.do("POST", "/api/v1/me/two-factor", `{"password": "correct horse battery"}`)
	secret, _ := out["secret"].(string)
	if code != 200 || secret == "" || !strings.HasPrefix(out["otpauth_uri"].(string), "otpauth://totp/Beacon:alice?") {
		t.Fatalf("setting up: %d %v", code, out)
	}
	if code, out := alice.do("POST", "/api/v1/me/two-factor/confirm", `{"code": "000000"}`); code != 400 || out["code"] != "auth.bad_code" {
		t.Fatalf("confirming with a wrong code: %d %v", code, out)
	}
	step := nowStep()
	code, out = alice.do("POST", "/api/v1/me/two-factor/confirm", `{"code": "`+codeFor(t, secret, step)+`"}`)
	codes, _ := out["recovery_codes"].([]any)
	if code != 200 || len(codes) != store.RecoveryCodes {
		t.Fatalf("confirming: %d %v", code, out)
	}
	if code, out := alice.do("GET", "/api/v1/me/two-factor", ""); code != 200 || out["enabled"] != true || out["recovery_codes_left"] != float64(10) {
		t.Fatalf("status: %d %v", code, out)
	}
	if !hasEntry(e.Store.AuditLog(10), "alice", "two_factor_enable", "alice") {
		t.Errorf("audit: %+v", e.Store.AuditLog(10))
	}

	// a second browser now needs a code
	phone := &browser{c: c, agent: "Safari/18"}
	code, out = phone.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`)
	challenge, _ := out["challenge"].(string)
	if code != 200 || out["status"] != "two_factor" || challenge == "" || phone.cookie != "" {
		t.Fatalf("the first step: %d %v", code, out)
	}
	if code, out := phone.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+challenge+`", "code": "`+codeFor(t, secret, step)+`"}`); code != 401 || out["code"] != "auth.bad_code" {
		t.Fatalf("a used code: %d %v", code, out)
	}
	code, out = phone.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+challenge+`", "code": "`+codeFor(t, secret, step+1)+`"}`)
	if code != 200 || out["status"] != "signed_in" || phone.cookie == "" {
		t.Fatalf("the second step: %d %v", code, out)
	}
	if code, out := phone.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+challenge+`", "code": "123456"}`); code != 401 || out["code"] != "auth.challenge_expired" {
		t.Fatalf("a used challenge: %d %v", code, out)
	}
	// a recovery code signs in once
	tablet := &browser{c: c, agent: "Chrome/150"}
	_, out = tablet.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`)
	challenge, _ = out["challenge"].(string)
	if code, out := tablet.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+challenge+`", "code": "`+codes[0].(string)+`"}`); code != 200 {
		t.Fatalf("a recovery code: %d %v", code, out)
	}

	// sessions: three, one current; end one, then the others
	code, out = alice.do("GET", "/api/v1/me/sessions", "")
	list, _ := out["sessions"].([]any)
	if code != 200 || len(list) != 3 {
		t.Fatalf("sessions: %d %v", code, out)
	}
	var phoneID string
	for _, it := range list {
		s := it.(map[string]any)
		if s["user_agent"] == "Safari/18" {
			phoneID = s["id"].(string)
			if s["method"] != "totp" || s["current"] != false {
				t.Errorf("the phone's session: %v", s)
			}
		}
		if s["user_agent"] == "Firefox/140" && s["current"] != true {
			t.Errorf("the current session: %v", s)
		}
	}
	if code, _ := alice.do("DELETE", "/api/v1/me/sessions/"+phoneID, ""); code != 200 {
		t.Fatalf("ending the phone's session: %d", code)
	}
	if code, _ := phone.do("GET", "/api/v1/me/sessions", ""); code != 401 {
		t.Errorf("the ended session still works: %d", code)
	}
	if code, out := alice.do("DELETE", "/api/v1/me/sessions", ""); code != 200 || out["ended"] != float64(1) {
		t.Fatalf("signing out elsewhere: %d %v", code, out)
	}
	if code, _ := tablet.do("GET", "/api/v1/me/sessions", ""); code != 401 {
		t.Errorf("the tablet is still signed in: %d", code)
	}

	// turning it off takes the password and a code, and is refused while the owner requires it
	pol.RequireTwoFactor = true
	if code, out := alice.do("DELETE", "/api/v1/me/two-factor", `{"password": "correct horse battery", "code": "`+codes[1].(string)+`"}`); code != 409 || out["code"] != "two_factor.required" {
		t.Fatalf("turning off while required: %d %v", code, out)
	}
	pol.RequireTwoFactor = false
	if code, out := alice.do("DELETE", "/api/v1/me/two-factor", `{"password": "correct horse battery", "code": "000000"}`); code != 401 || out["code"] != "auth.bad_code" {
		t.Fatalf("turning off with a wrong code: %d %v", code, out)
	}
	if code, out := alice.do("DELETE", "/api/v1/me/two-factor", `{"password": "correct horse battery", "code": "`+codes[1].(string)+`"}`); code != 200 {
		t.Fatalf("turning off: %d %v", code, out)
	}

	// the sign-in log has every attempt
	log, _, _ := e.Store.SignIns(store.SignInFilter{Username: "alice", Limit: 100})
	results := map[string]int{}
	for _, l := range log {
		results[l.Result+"/"+l.Method]++
	}
	if results["wrong_password/password"] < 2 || results["success/password"] != 1 || results["success/totp"] != 1 || results["success/recovery_code"] != 1 || results["wrong_code/totp"] < 2 {
		t.Fatalf("the sign-in log: %v", results)
	}

	if code, out := alice.do("POST", "/api/v1/sign-out", ""); code != 200 || out["ok"] != true {
		t.Fatalf("signing out: %d %v", code, out)
	}
	if code, _ := alice.do("GET", "/api/v1/me/sessions", ""); code != 401 {
		t.Errorf("signed out, still in: %d", code)
	}
}

func TestSignInSetsUpTwoFactorWhenRequired(t *testing.T) {
	e, c, pol, srv := signInEnv(t)
	people(t, e)
	pol.RequireTwoFactor = true
	pol.Issuer = "Beacon (status.example.com)"
	bob := &browser{c: c}
	code, out := bob.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery", "next": "/oauth/authorize?client_id=x"}`)
	secret, _ := out["secret"].(string)
	if code != 200 || out["status"] != "two_factor_setup" || secret == "" || !strings.Contains(out["otpauth_uri"].(string), "status.example.com") || bob.cookie != "" {
		t.Fatalf("the first step: %d %v", code, out)
	}
	if a, _ := e.Store.Account("bob"); a.TwoFactorEnabled() {
		t.Fatal("on before the first code")
	}
	code, out = bob.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+out["challenge"].(string)+`", "code": "`+codeFor(t, secret, nowStep())+`", "next": "/oauth/authorize?client_id=x"}`)
	if code != 200 || out["status"] != "signed_in" || len(out["recovery_codes"].([]any)) != 10 || out["next"] != "/oauth/authorize?client_id=x" {
		t.Fatalf("setting up at sign-in: %d %v", code, out)
	}
	recovery := out["recovery_codes"].([]any)
	if a, _ := e.Store.Account("bob"); !a.TwoFactorEnabled() {
		t.Fatal("not on after setting up")
	}
	if log, _, _ := e.Store.SignIns(store.SignInFilter{Username: "bob", Result: store.SignInSuccess}); len(log) != 1 || log[0].Kind != store.SignInOAuth {
		t.Fatalf("the log: %+v", log)
	}

	// a recent sign-in: a fresh session is recent, and a confirmation renews it
	session := func() store.Principal {
		t.Helper()
		cs, err := e.Store.ConsoleSessionByID(bob.cookie)
		if err != nil {
			t.Fatal(err)
		}
		p, _ := e.Store.AccountPrincipal(cs.User)
		return p.InConsoleSession(bob.cookie)
	}
	if !srv.Auth.Recent(session(), 0) {
		t.Fatal("a fresh sign-in is not recent")
	}
	pol.RecentSignIn = time.Nanosecond
	if srv.Auth.Recent(session(), 0) {
		t.Fatal("an old sign-in is recent")
	}
	if code, out := bob.do("POST", "/api/v1/sign-in/confirm", `{"password": "correct horse battery", "code": "000000"}`); code != 401 || out["code"] != "auth.bad_code" {
		t.Fatalf("confirming with a wrong code: %d %v", code, out)
	}
	pol.RecentSignIn = time.Minute
	if code, out := bob.do("POST", "/api/v1/sign-in/confirm", `{"password": "correct horse battery", "code": "`+codeFor(t, secret, nowStep()+1)+`"}`); code != 200 || out["until"] == nil {
		t.Fatalf("confirming: %d %v", code, out)
	}
	if !srv.Auth.Recent(session(), 0) {
		t.Fatal("confirmed, not recent")
	}

	// changing the password ends the other sessions and keeps this one
	other := &browser{c: c}
	_, out = other.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`)
	ch, _ := out["challenge"].(string)
	if code, out := other.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+ch+`", "code": "`+recovery[0].(string)+`"}`); code != 200 {
		t.Fatalf("the other browser: %d %v", code, out)
	}
	if code, out := bob.do("PUT", "/api/v1/me/password", `{"current_password": "correct horse battery", "new_password": "1234567890"}`); code != 400 || out["code"] != "password.weak" {
		t.Fatalf("a weak password: %d %v", code, out)
	}
	if code, out := bob.do("PUT", "/api/v1/me/password", `{"current_password": "correct horse battery", "new_password": "a much better passphrase"}`); code != 200 {
		t.Fatalf("changing the password: %d %v", code, out)
	}
	if code, _ := other.do("GET", "/api/v1/me/sessions", ""); code != 401 {
		t.Errorf("the other session survived the new password: %d", code)
	}
	if code, out := bob.do("PATCH", "/api/v1/me", `{"display_name": "Bob B."}`); code != 200 || out["display_name"] != "Bob B." {
		t.Fatalf("the display name: %d %v", code, out)
	}
}

func TestPeopleAdministration(t *testing.T) {
	e, c, _, _ := signInEnv(t)
	agent := people(t, e)
	owner := e.Token(t, "owner-script", store.PeopleScopes...)
	if _, err := e.Store.BeginTwoFactor("bob", "Beacon"); err != nil {
		t.Fatal(err)
	}
	setup, _ := e.Store.BeginTwoFactor("bob", "Beacon")
	if _, err := e.Store.ConfirmTwoFactor("bob", setup.Key.Code(time.Now()), nil); err != nil {
		t.Fatal(err)
	}
	bob, _ := e.Store.Account("bob")
	if _, _, err := e.Store.CreateAccountSession(bob, time.Hour, store.SessionInfo{UserAgent: "Firefox"}); err != nil {
		t.Fatal(err)
	}

	if code, out := c.do("GET", "/api/v1/users/bob", owner, ""); code != 200 || out["two_factor"] != true {
		t.Fatalf("bob: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/users/bob/sessions", owner, ""); code != 200 || len(out["sessions"].([]any)) != 1 {
		t.Fatalf("bob's sessions: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/users/bob/two-factor", agent, ""); code != 403 {
		t.Fatalf("an agent resets two-factor sign-in: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/users/bob/two-factor", owner, ""); code != 200 {
		t.Fatalf("resetting two-factor sign-in: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/users/bob/two-factor", owner, ""); code != 409 || out["code"] != "two_factor.off" {
		t.Fatalf("resetting twice: %d %v", code, out)
	}
	if a, _ := e.Store.Account("bob"); a.TwoFactorEnabled() || len(e.Store.AccountSessions("bob")) != 0 {
		t.Fatal("the reset left the second factor or the sessions")
	}
	if !hasEntry(e.Store.AuditLog(10), "owner-script", "two_factor_reset", "bob") {
		t.Errorf("audit: %+v", e.Store.AuditLog(10))
	}
	if code, out := c.do("DELETE", "/api/v1/users/bob/sessions", owner, ""); code != 200 || out["ended"] != float64(0) {
		t.Fatalf("signing bob out: %d %v", code, out)
	}

	// invitations are a resource of their own
	code, out := c.do("POST", "/api/v1/invitations", owner, `{"role": "viewer", "note": "carol"}`)
	if code != 201 || !strings.Contains(out["url"].(string), "/workspace/join?code=") {
		t.Fatalf("invite: %d %v", code, out)
	}
	id := out["id"].(string)
	if code, out := c.do("GET", "/api/v1/invitations", owner, ""); code != 200 || len(out["invitations"].([]any)) != 1 || strings.Contains(jsonText(out), "code=") {
		t.Fatalf("invitations: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/invitations/"+id, owner, ""); code != 200 || out["kind"] != "invite" {
		t.Fatalf("withdraw: %d %v", code, out)
	}
	if code, _ := c.do("POST", "/api/v1/users/bob/reset", owner, ""); code != 201 {
		t.Fatalf("reset link: %d", code)
	}
	if code, out := c.do("DELETE", "/api/v1/users/bob/reset", owner, ""); code != 200 || out["withdrawn"] != float64(1) {
		t.Fatalf("withdrawing bob's reset link: %d %v", code, out)
	}

	// tokens: an administrator sees them all, an agent its own
	code, out = c.do("GET", "/api/v1/tokens", owner, "")
	if code != 200 || len(out["tokens"].([]any)) < 2 {
		t.Fatalf("tokens for an administrator: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/tokens", agent, "")
	mine, _ := out["tokens"].([]any)
	if code != 200 || len(mine) != 1 || mine[0].(map[string]any)["agent"] != "codex" || mine[0].(map[string]any)["current"] != true {
		t.Fatalf("tokens for the agent: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/tokens/owner-script/renew", agent, ""); code != 403 || out["code"] != "token.not_yours" {
		t.Fatalf("renewing another token: %d %v", code, out)
	}

	// an agent's SSH keys: its owner registers one for it (an OAuth client cannot itself)
	bobSession := bridge.Actor{Name: "bob", Via: "console", Key: "user:bob"}
	if _, err := e.Bridge.AddSSHKey(context.Background(), bobSession, "codex", pubKey(t), "laptop"); err != nil {
		t.Fatal(err)
	}
	if code, out := c.do("GET", "/api/v1/agents/codex/ssh-keys", owner, ""); code != 200 || len(out["keys"].([]any)) != 1 {
		t.Fatalf("the agent's keys: %d %v", code, out)
	}

	// the sign-in log: an administrator reads everyone's; agents none
	_ = e.Store.RecordSignIn(store.SignIn{Username: "bob", Kind: store.SignInConsole, Method: store.MethodPassword, Result: store.SignInWrongPassword})
	if code, out := c.do("GET", "/api/v1/sign-ins?username=bob", owner, ""); code != 200 || out["total"] != float64(1) {
		t.Fatalf("the sign-in log: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/sign-ins?limit=0", owner, ""); code != 400 {
		t.Fatalf("a bad limit: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/sign-ins", agent, ""); code != 403 {
		t.Fatalf("an agent reads the sign-in log: %d %v", code, out)
	}
	person := bridge.Actor{Name: "bob", Via: "console", Key: "user:bob"}
	if got, _, err := e.Bridge.SignIns(person, store.SignInFilter{Username: "alice"}); err != nil || len(got) != 1 || got[0].Username != "bob" {
		t.Fatalf("a person reads their own only: %v %+v", err, got)
	}

	// removing a person takes their agents with them; nobody removes the last owner
	if code, out := c.do("DELETE", "/api/v1/users/bob", owner, ""); code != 200 || len(out["agents"].([]any)) != 1 {
		t.Fatalf("removing bob: %d %v", code, out)
	}
	if code, _ := c.do("GET", "/api/v1/alerts", agent, ""); code != 401 {
		t.Errorf("a removed person's agent still works: %d", code)
	}
	if code, out := c.do("DELETE", "/api/v1/users/bob", owner, ""); code != 404 {
		t.Fatalf("removing bob twice: %d %v", code, out)
	}
	if _, err := e.Bridge.DeleteUser(context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"}, "alice"); err == nil {
		t.Fatal("the last owner was removed")
	}
}

func TestSettingsSections(t *testing.T) {
	e := testutil.New(t)
	mgr, err := config.OpenManager(e.Store, bytes.Repeat([]byte{0x5a}, 32), config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Settings: mgr}).Register(mux)
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	c := client{t, hs}
	admin := e.Token(t, "admin", "status:read", "accounts:write", "config:write")

	code, out := c.do("GET", "/api/v1/settings/security", admin, "")
	sec, _ := out["settings"].(map[string]any)["security"].(map[string]any)
	if code != 200 || sec["require_two_factor"] != false || sec["session_lifetime"] != "12h" {
		t.Fatalf("security: %d %v", code, out)
	}
	version := out["version"].(float64)
	if code, out := c.do("GET", "/api/v1/settings/nothing", admin, ""); code != 404 || out["code"] != "settings.no_section" {
		t.Fatalf("an unknown section: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/settings/security", admin, `{"settings": {"ssh": {"keep": "1h"}}}`); code != 400 || out["code"] != "settings.not_in_section" {
		t.Fatalf("another section's key: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/settings/security", admin, `{"settings": {"security": {"session_lifetime": "5m"}}}`); code != 422 || out["code"] != "settings.invalid" {
		t.Fatalf("a session lifetime too short: %d %v", code, out)
	}
	code, out = c.do("PATCH", "/api/v1/settings/security", admin, `{"if_version": `+jsonNumber(version)+`, "settings": {"security": {"require_two_factor": true}}}`)
	sec, _ = out["settings"].(map[string]any)["security"].(map[string]any)
	if code != 200 || sec["require_two_factor"] != true || sec["session_lifetime"] != "12h" {
		t.Fatalf("requiring two-factor sign-in: %d %v", code, out)
	}
	if cfg, _ := mgr.Current(); !PolicyOf(cfg).RequireTwoFactor || PolicyOf(cfg).Issuer != "Beacon (beacon.example.com)" {
		t.Fatalf("the policy: %+v", PolicyOf(cfg))
	}
	if code, out := c.do("PATCH", "/api/v1/settings/security", admin, `{"if_version": `+jsonNumber(version)+`, "settings": {"security": {"require_two_factor": false}}}`); code != 409 {
		t.Fatalf("a stale version: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/settings/general", admin, ""); code != 200 || out["settings"].(map[string]any)["public_url"] != "https://beacon.example.com" {
		t.Fatalf("general: %d %v", code, out)
	}
}

func jsonNumber(f float64) string { b, _ := json.Marshal(f); return string(b) }
