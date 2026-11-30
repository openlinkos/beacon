package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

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

// fill sends a one-time link's form (setup, join, reset) with its own secret.
func (b *browser) fill(path string, fields url.Values) answer {
	b.e.t.Helper()
	page := b.get(path)
	m := formRe.FindStringSubmatch(page.body)
	if page.code != http.StatusOK || m == nil {
		b.e.t.Fatalf("%s: %d %s", path, page.code, page.body)
	}
	u, _ := url.Parse(path)
	form := url.Values{"code": {u.Query().Get("code")}, "form": {m[1]}}
	for k, v := range fields {
		form[k] = v
	}
	return b.do(http.MethodPost, u.Path, form)
}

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
	b := e.browser()
	if a := b.fill("/console/setup?code="+url.QueryEscape(code), url.Values{"username": {"alice"}, "display_name": {"Alice Zhang"}, "password": {password}, "again": {password}}); a.code != http.StatusSeeOther {
		e.t.Fatalf("setup: %d %s", a.code, a.body)
	}
	b.get("/console")
	return b
}

// aliceLink is the path of an invitation (user "") or a reset link alice makes, as the console's People
// page makes them.
func (e *env) aliceLink(role, user string) string {
	e.t.Helper()
	who := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	var l bridge.LinkView
	var err error
	if user == "" {
		l, err = e.b.Invite(context.Background(), who, role, "")
	} else {
		l, err = e.b.ResetLink(context.Background(), who, user)
	}
	if err != nil {
		e.t.Fatalf("link: %v", err)
	}
	u, _ := url.Parse(l.URL)
	return u.RequestURI()
}

// invite has alice invite someone with role, and that person join; it returns their browser.
func (e *env) invite(alice *browser, username, role string) *browser {
	e.t.Helper()
	l, err := e.b.Invite(context.Background(), bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}, role, "for "+username)
	if err != nil {
		e.t.Fatalf("invite: %v", err)
	}
	u, _ := url.Parse(l.URL)
	b := e.browser()
	if a := b.fill(u.RequestURI(), url.Values{"username": {username}, "password": {password}, "again": {password}}); a.code != http.StatusSeeOther {
		e.t.Fatalf("join as %s: %d %s", username, a.code, a.body)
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
	// a setup page with a wrong code says so, with no form
	if a := b.get("/console/setup?code=nope"); a.code != http.StatusOK || !strings.Contains(a.body, "This link does not work") || strings.Contains(a.body, `name="password"`) {
		t.Errorf("a wrong setup code: %d", a.code)
	}
	code, _, _ := e.st.CreateSetupLink()
	path := "/console/setup?code=" + url.QueryEscape(code)
	form := url.Values{"username": {"alice"}, "display_name": {"Alice <Zhang>"}, "password": {password}, "again": {password}}
	// without the form's own secret (from another site): refused
	if a := b.do(http.MethodPost, "/console/setup", url.Values{"code": {code}, "username": {"alice"}, "password": {password}, "again": {password}}); a.code != http.StatusForbidden {
		t.Errorf("setup without the form's secret: %d", a.code)
	}
	bad := url.Values{"username": {"alice"}, "password": {password}, "again": {"something else"}}
	if a := b.fill(path, bad); a.code != http.StatusBadRequest || !strings.Contains(a.body, "The passwords differ.") {
		t.Errorf("differing passwords: %d", a.code)
	}
	weak := url.Values{"username": {"alice"}, "password": {"password123"}, "again": {"password123"}}
	if a := b.fill(path, weak); a.code != http.StatusBadRequest || !strings.Contains(a.body, "one of the commonest") {
		t.Errorf("a common password: %d", a.code)
	}
	a := b.fill(path, form)
	if a.code != http.StatusSeeOther || a.header.Get("Location") != "/console" || b.cookies[sessionCookie] == nil {
		t.Fatalf("setup: %d %s", a.code, a.body)
	}
	home := b.get("/console")
	if !strings.Contains(home.body, "Alice &lt;Zhang&gt;") || !strings.Contains(home.body, "alice · Owner") {
		t.Errorf("signed in as the owner: %s", home.body)
	}
	if !e.bot.told("alice set Beacon up and is its first owner") || e.st.AuditLog(5)[1].Action != "setup" {
		t.Errorf("setup not echoed or audited: %v %+v", e.bot.sent, e.st.AuditLog(5))
	}
	// the setup link is spent
	if a := e.browser().get(path); !strings.Contains(a.body, "Beacon is set up already") || strings.Contains(a.body, `name="password"`) {
		t.Errorf("the setup link twice: %d", a.code)
	}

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

// TestAddressLockoutOnTheForms checks the address lock, which is separate from a username's: twenty
// failures from here, then the sign-in page and the setup, join and reset forms name that wait exactly.
func TestAddressLockoutOnTheForms(t *testing.T) {
	const fromHere = "Too many failed sign-ins from here; try again in 10 minutes."
	check := func(where string, a answer) {
		t.Helper()
		if a.code != http.StatusTooManyRequests || !strings.Contains(a.body, fromHere) || strings.Contains(a.body, "a few") {
			t.Errorf("%s: %d %s", where, a.code, a.body)
		}
	}

	// Setup, before any account. The link has to be a real one: once accounts exist the page says
	// Beacon is set up already, and that replaces whatever the lockout said.
	e := newEnv(t, i18n.EN)
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	path := "/console/setup?code=" + url.QueryEscape(code)
	b := e.browser()
	for range 20 {
		page := b.get(path)
		m := formRe.FindStringSubmatch(page.body)
		if m == nil {
			t.Fatalf("setup page: %s", page.body)
		}
		a := b.do(http.MethodPost, "/console/setup", url.Values{
			"code": {"nope"}, "form": {m[1]}, "username": {"carol"}, "password": {password}, "again": {password},
		})
		if a.code != http.StatusBadRequest {
			t.Fatalf("a wrong setup code: %d %s", a.code, a.body)
		}
	}
	check("setup", b.fill(path, url.Values{"username": {"carol"}, "password": {password}, "again": {password}}))
	if e.st.HasAccounts() {
		t.Fatal("the lockout let the setup link through")
	}

	e = newEnv(t, i18n.EN)
	alice := e.owner()
	_ = alice
	join := e.aliceLink("viewer", "")
	reset := e.aliceLink("", "alice")
	b = e.browser()
	for range 20 {
		if a := b.signIn("not-a-token", "/console"); a.code != http.StatusUnauthorized {
			t.Fatalf("a bad token before the lockout: %d %s", a.code, a.body)
		}
	}
	check("sign-in", b.signInAs("alice", password))
	check("join", b.fill(join, url.Values{"username": {"carol"}, "password": {password}, "again": {password}}))
	check("reset", b.fill(reset, url.Values{"password": {password}, "again": {password}}))
}

// TestOneTimeLinks checks what a setup, invitation or reset link survives — the page loading twice,
// a form that fails — and what spends it: one successful submission. A link that merely expired says
// so, not "used already".
func TestOneTimeLinks(t *testing.T) {
	e := newEnv(t, i18n.EN)

	// a setup link whose time is up says it expired
	old, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(31 * time.Minute)
	if a := e.browser().get("/console/setup?code=" + url.QueryEscape(old)); !strings.Contains(a.body, "This link has expired. Run beacon setup to make a new one.") || strings.Contains(a.body, "used already") || strings.Contains(a.body, "ask an owner") {
		t.Errorf("an expired setup link: %s", a.body)
	}
	e.now = e.now.Add(-31 * time.Minute)

	// a setup link survives two loads and forms that fail; the form that succeeds spends it
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	path := "/console/setup?code=" + url.QueryEscape(code)
	b := e.browser()
	if p1, p2 := b.get(path), b.get(path); p1.code != http.StatusOK || p2.code != http.StatusOK || !strings.Contains(p2.body, `name="password"`) {
		t.Fatalf("the setup page after two loads: %d %d %s", p1.code, p2.code, p2.body)
	}
	if a := b.fill(path, url.Values{"username": {"alice"}, "password": {password}, "again": {"differs"}}); a.code != http.StatusBadRequest {
		t.Fatalf("differing passwords: %d %s", a.code, a.body)
	}
	if a := b.fill(path, url.Values{"username": {"alice"}, "password": {"password123"}, "again": {"password123"}}); a.code != http.StatusBadRequest {
		t.Fatalf("a common password: %d %s", a.code, a.body)
	}
	if a := b.fill(path, url.Values{"username": {"bad name"}, "password": {password}, "again": {password}}); a.code != http.StatusBadRequest {
		t.Fatalf("a bad username: %d %s", a.code, a.body)
	}
	if p := b.get(path); !strings.Contains(p.body, `name="password"`) {
		t.Fatalf("the setup link spent by failures: %s", p.body)
	}
	if a := b.fill(path, url.Values{"username": {"alice"}, "display_name": {"Alice"}, "password": {password}, "again": {password}}); a.code != http.StatusSeeOther {
		t.Fatalf("setup: %d %s", a.code, a.body)
	}
	b.get("/console")

	// an invitation: two loads and a taken username leave it whole; one join spends it
	join := e.aliceLink("oncall", "")
	c := e.browser()
	if p1, p2 := c.get(join), c.get(join); p1.code != http.StatusOK || p2.code != http.StatusOK || !strings.Contains(p2.body, `name="password"`) {
		t.Fatalf("the join page after two loads: %d %d %s", p1.code, p2.code, p2.body)
	}
	if a := c.fill(join, url.Values{"username": {"alice"}, "password": {password}, "again": {password}}); a.code != http.StatusBadRequest {
		t.Fatalf("a taken username through an invitation: %d %s", a.code, a.body)
	}
	stale := e.aliceLink("viewer", "")
	e.now = e.now.Add(25 * time.Hour)
	if p := e.browser().get(stale); !strings.Contains(p.body, "This link has expired; ask an owner for a new one.") || strings.Contains(p.body, "used already") || strings.Contains(p.body, "beacon setup") {
		t.Errorf("an expired invitation: %s", p.body)
	}
	e.now = e.now.Add(-25 * time.Hour)
	if a := c.fill(join, url.Values{"username": {"bob"}, "password": {password}, "again": {password}}); a.code != http.StatusSeeOther {
		t.Fatalf("join: %d %s", a.code, a.body)
	}
	if p := e.browser().get(join); !strings.Contains(p.body, "used already, or it is wrong") {
		t.Errorf("the invitation after use: %s", p.body)
	}

	// a reset link: two loads and a common password leave it whole; one reset spends it
	reset := e.aliceLink("", "bob")
	d := e.browser()
	if p1, p2 := d.get(reset), d.get(reset); p1.code != http.StatusOK || p2.code != http.StatusOK || !strings.Contains(p2.body, `name="password"`) {
		t.Fatalf("the reset page after two loads: %d %d %s", p1.code, p2.code, p2.body)
	}
	if a := d.fill(reset, url.Values{"password": {"password123"}, "again": {"password123"}}); a.code != http.StatusBadRequest {
		t.Fatalf("a common password through a reset: %d %s", a.code, a.body)
	}
	stale = e.aliceLink("", "alice")
	e.now = e.now.Add(31 * time.Minute)
	if p := e.browser().get(stale); !strings.Contains(p.body, "This link has expired; ask an owner for a new one.") || strings.Contains(p.body, "used already") || strings.Contains(p.body, "beacon setup") {
		t.Errorf("an expired reset link: %s", p.body)
	}
	e.now = e.now.Add(-31 * time.Minute)
	if a := d.fill(reset, url.Values{"password": {"a whole new password"}, "again": {"a whole new password"}}); a.code != http.StatusSeeOther {
		t.Fatalf("reset: %d %s", a.code, a.body)
	}
	if p := e.browser().get(reset); !strings.Contains(p.body, "used already, or it is wrong") {
		t.Errorf("the reset link after use: %s", p.body)
	}
}

// TestExpiredLinkOutlivesANewerOne is the page after a link's time is up and a newer one has been made:
// the old one still says it expired. Forgetting it on the way used to say it was used.
func TestExpiredLinkOutlivesANewerOne(t *testing.T) {
	e := newEnv(t, i18n.EN)
	old, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(31 * time.Minute)
	fresh, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	a := e.browser().get("/console/setup?code=" + url.QueryEscape(old))
	if !strings.Contains(a.body, "This link has expired. Run beacon setup to make a new one.") || strings.Contains(a.body, "used already") || strings.Contains(a.body, "ask an owner") {
		t.Fatalf("an expired setup link after a newer one: %s", a.body)
	}
	if p := e.browser().get("/console/setup?code=" + url.QueryEscape(fresh)); !strings.Contains(p.body, `name="password"`) {
		t.Fatalf("the newer setup link: %s", p.body)
	}
}
