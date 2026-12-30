package api

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestTokensWithoutAnEndOverREST: expires never makes a token without an end, which the answers show by its lifetime
// and no expiry, never by a zero date; PATCH changes one to that and back, for a person after a recent sign-in.
func TestTokensWithoutAnEndOverREST(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	code, out := x.alice.do("POST", "/api/v1/agents", `{"name": "bot", "preset": "readonly", "expires": "never"}`)
	secret, _ := out["secret"].(string)
	tok, _ := out["token"].(map[string]any)
	if _, dated := tok["expires"]; code != 201 || secret == "" || dated || tok["lifetime"] != "never" {
		t.Fatalf("made: %d %v", code, tok)
	}
	if code, out = x.alice.do("POST", "/api/v1/agents/bot/tokens", `{"expires": "never"}`); code != 201 || out["token"].(map[string]any)["lifetime"] != "never" {
		t.Fatalf("another: %d %v", code, out)
	}
	listed := func() map[string]any {
		t.Helper()
		_, out := x.alice.do("GET", "/api/v1/tokens", "")
		for _, item := range out["tokens"].([]any) {
			if m := item.(map[string]any); m["name"] == "bot" {
				return m
			}
		}
		t.Fatalf("not listed: %v", out)
		return nil
	}
	if m := listed(); m["expires"] != nil || m["lifetime"] != "never" || m["expired"] != false {
		t.Errorf("in the list: %v", m)
	}
	if _, out = x.alice.do("GET", "/api/v1/agents/bot", ""); strings.Contains(fmt.Sprint(out), "0001-01-01") {
		t.Errorf("a zero date on the agent: %v", out)
	}
	if code, out = x.c.do("GET", "/api/v1/me", secret, ""); code != 200 || out["expires"] != nil || !strings.Contains(out["summary"].(string), "this token has no end") {
		t.Errorf("the token of itself: %d %v", code, out)
	}
	if code, out = x.c.do("GET", "/api/v1/token", secret, ""); code != 200 || out["expires"] != nil || out["lifetime"] != "never" {
		t.Errorf("GET /token: %d %v", code, out)
	}

	const path = "/api/v1/tokens/bot"
	if code, out = x.alice.do("PATCH", path, `{"expires": "90d"}`); code != 200 || out["lifetime"] != "90d" || out["expires"] == nil {
		t.Errorf("to 90 days: %d %v", code, out)
	}
	if code, out = x.alice.do("PATCH", path, `{"expires": "never"}`); code != 200 || out["lifetime"] != "never" || out["expires"] != nil || out["secret"] != nil {
		t.Errorf("and back: %d %v", code, out)
	}
	for _, bad := range []string{`{}`, `{"expires": ""}`, `{"expires": "0"}`, `{"expires": "-1ns"}`, `{"expires": "30m"}`, `{"expires": "900d"}`, `{"expires": "none"}`} {
		if code, out = x.alice.do("PATCH", path, bad); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", bad, code, out)
		}
	}
	if m := listed(); m["lifetime"] != "never" {
		t.Errorf("after what was refused: %v", m)
	}
	_, none := x.bob.do("PATCH", "/api/v1/tokens/none", `{"expires": "never"}`)
	if code, out = x.bob.do("PATCH", path, `{"expires": "never"}`); code != 404 || out["code"] != "token.not_found" || strings.ReplaceAll(out["error"].(string), `"bot"`, `"none"`) != none["error"] {
		t.Errorf("somebody else's: %d %v, and none: %v", code, out, none)
	}

	x.wait(time.Hour)
	for _, call := range [][3]string{{"PATCH", path, `{"expires": "never"}`}, {"POST", "/api/v1/agents/bot/tokens", `{"expires": "never"}`}, {"POST", "/api/v1/agents", `{"name": "late", "expires": "never"}`}} {
		if code, out = x.alice.do(call[0], call[1], call[2]); code != 403 || out["code"] != "auth.recent_sign_in" {
			t.Errorf("%s %s from an old session: %d %v", call[0], call[1], code, out)
		}
	}
	x.wait(3 * 366 * 24 * time.Hour)
	if code, out = x.c.do("GET", "/api/v1/me", secret, ""); code != 200 {
		t.Errorf("three years on: %d %v", code, out)
	}
}
