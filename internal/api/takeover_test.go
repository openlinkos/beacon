package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/testutil"
)

// cookieConsole resolves the console's session cookie as the console does, for tests of the API as the
// console calls it.
type cookieConsole struct{ s *Server }

func (c cookieConsole) APISession(r *http.Request) (ConsoleSession, bool) {
	cs, ok := c.s.ConsoleSessionOf(r)
	if !ok {
		return ConsoleSession{}, false
	}
	return ConsoleSession{Principal: cs.Principal.InConsoleSession(cs.ID), CSRF: cs.Session.CSRF, Expires: cs.Session.Expires}, true
}

func (cookieConsole) Language(*http.Request) i18n.Lang           { return i18n.EN }
func (cookieConsole) SetLanguage(http.ResponseWriter, i18n.Lang) {}

// Taking an alert over through REST: a person or an agent that may write alerts, from an agent or from a
// person, and only as they read it; not a token of its own.
func TestTakeOverAlert(t *testing.T) {
	t.Parallel()
	e, c, _, srv := signInEnv(t)
	srv.Console = cookieConsole{srv}
	agent := people(t, e) // bob / codex
	token := e.Token(t, "ci", "status:read", "alerts:write")
	alice, bob := &browser{c: c, agent: "Firefox/140"}, &browser{c: c, agent: "Safari/18"}
	for who, b := range map[string]*browser{"alice": alice, "bob": bob} {
		if code, out := b.do(http.MethodPost, "/api/v1/sign-in", `{"username": "`+who+`", "password": "correct horse battery"}`); code != 200 {
			t.Fatalf("%s signing in: %d %v", who, code, out)
		}
	}
	path := "/api/v1/alerts/" + testutil.GroupID()
	version := func(b *browser) string {
		t.Helper()
		code, out := b.do(http.MethodGet, path, "")
		alert, _ := out["alert"].(map[string]any)
		v, _ := alert["ack_version"].(string)
		if code != 200 || v == "" {
			t.Fatalf("reading the alert: %d %v", code, out)
		}
		return v
	}
	ackOf := func(out map[string]any) map[string]any { a, _ := out["ack"].(map[string]any); return a }

	if code, out := c.do(http.MethodPost, path+"/ack", agent, `{"note": "looking into it"}`); code != 200 || ackOf(out)["kind"] != "agent" {
		t.Fatalf("an agent's acknowledgement: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, path+"/ack", token, `{"takeover": true}`); code != 403 || out["code"] != "alert.takeover_denied" {
		t.Errorf("a token took the alert over: %d %v", code, out)
	}

	read := version(alice)
	stale := version(bob)
	code, out := alice.do(http.MethodPost, path+"/ack", `{"takeover": true, "expected_ack": "`+read+`", "note": "I have it from here"}`)
	if a := ackOf(out); code != 200 || a["by"] != "alice" || a["from"] != "bob / codex" || a["kind"] != "person" || a["via"] != "console" {
		t.Fatalf("a person taking over from an agent: %d %v", code, out)
	}
	if code, out := bob.do(http.MethodPost, path+"/ack", `{"takeover": true, "expected_ack": "`+stale+`"}`); code != 409 || out["code"] != "alert.ack_changed" {
		t.Fatalf("a takeover on a stale view: %d %v", code, out)
	}
	weak, err := e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: "reader", Owner: "bob", Preset: "readonly", TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if code, out := c.do(http.MethodPost, path+"/ack", weak.Secret, `{"takeover": true}`); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("an agent that may not write alerts: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, path+"/ack", agent, `{"takeover": true, "expected_ack": "`+stale+`"}`); code != 409 || out["code"] != "alert.ack_changed" {
		t.Errorf("an agent on a stale view: %d %v", code, out)
	}
	read = version(alice)
	code, out = c.do(http.MethodPost, path+"/ack", agent, `{"takeover": true, "expected_ack": "`+read+`"}`)
	if a := ackOf(out); code != 200 || a["by"] != "bob / codex" || a["kind"] != "agent" || a["from"] != "alice" || a["paused"] == nil {
		t.Fatalf("an agent takes over from a person, whose pause stays: %d %v", code, out)
	}
	if code, out := alice.do(http.MethodPost, path+"/ack", `{"takeover": true, "expected_ack": "`+version(alice)+`"}`); code != 200 || ackOf(out)["paused"] != nil || ackOf(out)["from"] != "bob / codex" {
		t.Fatalf("a person taking it back: %d %v", code, out)
	}
	code, out = bob.do(http.MethodPost, path+"/ack", `{"takeover": true, "expected_ack": "`+version(bob)+`", "note": "next shift"}`)
	if a := ackOf(out); code != 200 || a["by"] != "bob" || a["from"] != "alice" {
		t.Fatalf("a person taking over from another person: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, path+"/ack", token, `{"takeover": "yes"}`); code != 400 || out["code"] != "bad_input" {
		t.Fatalf("a malformed takeover: %d %v", code, out)
	}
}
