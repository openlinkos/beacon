package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// TestMain makes password hashing cheap for the tests: the parameters are recorded in each hash, so the
// code under test is the same.
func TestMain(m *testing.M) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	os.Exit(m.Run())
}

const password = "correct horse battery"

// signInAs signs in with a username and a password.
func (b *browser) signInAs(username, pw string) answer {
	b.e.t.Helper()
	page := b.get("/console/sign-in")
	m := formRe.FindStringSubmatch(page.body)
	if m == nil {
		b.e.t.Fatalf("sign-in page: %s", page.body)
	}
	return b.do(http.MethodPost, "/console/sign-in", url.Values{"username": {username}, "password": {pw}, "form": {m[1]}})
}

// owner sets Beacon up and returns alice's browser, signed in.
func (e *env) owner() *browser {
	e.t.Helper()
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.b.Join(context.Background(), code, "alice", "Alice Zhang", password); err != nil {
		e.t.Fatalf("setup: %v", err)
	}
	b := e.browser()
	if a := b.signInAs("alice", password); a.code != http.StatusSeeOther {
		e.t.Fatalf("sign in: %d %s", a.code, a.body)
	}
	b.get("/console")
	return b
}

// invite has alice invite someone with role, and that person join; it returns their browser.
func (e *env) invite(alice *browser, username, role string) *browser {
	e.t.Helper()
	l, err := e.b.Invite(context.Background(), bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}, role, "for "+username)
	if err != nil {
		e.t.Fatalf("invite: %v", err)
	}
	u, _ := url.Parse(l.URL)
	if _, err := e.b.Join(context.Background(), u.Query().Get("code"), username, "", password); err != nil {
		e.t.Fatalf("join as %s: %v", username, err)
	}
	b := e.browser()
	if a := b.signInAs(username, password); a.code != http.StatusSeeOther {
		e.t.Fatalf("sign in as %s: %d %s", username, a.code, a.body)
	}
	b.get("/console")
	alice.get("/console")
	return b
}

func TestSetupAndSignInWithPassword(t *testing.T) {
	e := newEnv(t, i18n.EN)
	b := e.browser()

	// nobody has an account: the sign-in page says where the setup link is, and offers the token form
	page := b.get("/console/sign-in")
	if !strings.Contains(page.body, "Nobody has an account yet") || !strings.Contains(page.body, `name="token"`) {
		t.Errorf("sign-in before setup: %s", page.body)
	}
	b = e.owner()

	// signing out and in again with the password
	b.post("/console/sign-out", nil)
	if a := b.signInAs("alice", "wrong password"); a.code != http.StatusUnauthorized || !strings.Contains(a.body, "Wrong username or password.") || b.cookies[sessionCookie] != nil {
		t.Errorf("a wrong password: %d", a.code)
	}
	if a := b.signInAs("nobody", password); a.code != http.StatusUnauthorized || !strings.Contains(a.body, "Wrong username or password.") {
		t.Errorf("an unknown user: %d", a.code)
	}
	if a := b.signInAs("Alice", password); a.code != http.StatusSeeOther {
		t.Errorf("signing in: %d %s", a.code, a.body)
	}
	c := b.cookies[sessionCookie]
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || strings.Contains(c.Value, password) {
		t.Fatalf("the session cookie: %+v", c)
	}
	if e.st.AuditLog(1)[0].Action != "console_sign_in" || e.st.AuditLog(1)[0].Actor != "alice" {
		t.Errorf("the sign-in is not audited as alice: %+v", e.st.AuditLog(1))
	}
	// the token form is still there, secondary
	if a := e.browser().get("/console/sign-in?with=token"); !strings.Contains(a.body, `name="token"`) {
		t.Error("no token form")
	}

	// a username's wrong passwords lock it for the address that made them: then even the right one waits
	m := e.browser()
	for range 10 {
		m.signInAs("alice", "not her password")
	}
	if a := m.signInAs("alice", password); a.code != http.StatusTooManyRequests || !strings.Contains(a.body, "Too many failed sign-ins; try again in 10 minutes.") || strings.Contains(a.body, "a few") || strings.Contains(a.body, "from here") {
		t.Errorf("after ten wrong passwords: %d %s", a.code, a.body)
	}
}
