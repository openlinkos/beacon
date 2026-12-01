package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// TestMain makes password hashing cheap for the tests: the parameters are recorded in each hash, so the
// code under test is the same.
func TestMain(m *testing.M) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	os.Exit(m.Run())
}

const password = "correct horse battery"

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
	return e.signedInAs("alice")
}

// invite has alice invite someone with role, and that person join; it returns their browser.
func (e *env) invite(username, role string) *browser {
	e.t.Helper()
	l, err := e.b.Invite(context.Background(), bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}, role, "for "+username)
	if err != nil {
		e.t.Fatalf("invite: %v", err)
	}
	u, _ := url.Parse(l.URL)
	if _, err := e.b.Join(context.Background(), u.Query().Get("code"), username, "", password); err != nil {
		e.t.Fatalf("join as %s: %v", username, err)
	}
	return e.signedInAs(username)
}

// signedInAs is the browser of a person signed in to the console: its session's cookie.
func (e *env) signedInAs(username string) *browser {
	e.t.Helper()
	a, ok := e.st.Account(username)
	if !ok {
		e.t.Fatalf("no account %s", username)
	}
	id, cs, err := e.st.CreateAccountSession(a, time.Hour, store.SessionInfo{})
	if err != nil {
		e.t.Fatal(err)
	}
	b := e.browser()
	b.cookies[sessionCookie] = &http.Cookie{Name: sessionCookie, Value: id}
	b.csrf = cs.CSRF
	return b
}
