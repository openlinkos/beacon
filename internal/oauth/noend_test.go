package oauth_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// TestConsentWithoutAnEnd: the consent page offers no end after its days and never chooses it by itself. Such a
// sign-in goes on past 90 days for as long as its client refreshes it, while one for 90 days does not, and ends with
// whatever else ends it: on the agent's page, with the agent, at the agent's own end and with its owner's account.
func TestConsentWithoutAnEnd(t *testing.T) {
	b := start(t)
	st, ctx := b.env.Store, context.Background()
	host := bridge.Actor{Name: "cli:root", Via: "cli"}
	const redirect = "http://127.0.0.1:41000/callback"
	verifier := strings.Repeat("v", 50)
	type session struct{ agent, client, access, refresh string }
	browsers := map[string]*browser{"alice": b.browser(), "bob": b.browser()}
	for name, br := range browsers {
		br.signIn(name)
	}
	allow := func(person, agent, duration string) *session {
		t.Helper()
		_, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "Fixture", "grant_types": ["authorization_code", "refresh_token"]}`)
		s := &session{agent: agent, client: reg["client_id"].(string)}
		ask := "/oauth/authorize?" + authorizeQuery(s.client, redirect, "s", challenge(verifier), "oncall offline_access").Encode()
		to, page := browsers[person].consent(ask, url.Values{"agent": {agent}, "duration": {duration}})
		if m := regexp.MustCompile(`name="duration" value="(\d)" checked>`).FindAllStringSubmatch(page, -1); len(m) != 1 || m[0][1] != "1" {
			t.Errorf("the page chose %v, not 30 days", m)
		}
		if !strings.Contains(page, `name="duration" value="3"><span>No end</span>`) || strings.Contains(page, `name="duration" value="4"`) {
			t.Error("the page does not offer no end last")
		}
		code, tok := token(t, b, url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "redirect_uri": {redirect}, "client_id": {s.client}, "code_verifier": {verifier}})
		if code != http.StatusOK {
			t.Fatalf("signing in as %s: %d %v", agent, code, tok)
		}
		s.access, s.refresh = tok["access_token"].(string), tok["refresh_token"].(string)
		return s
	}
	refresh := func(s *session) bool {
		t.Helper()
		code, tok := token(t, b, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.refresh}, "client_id": {s.client}})
		if code != http.StatusOK {
			return false
		}
		s.access, s.refresh = tok["access_token"].(string), tok["refresh_token"].(string)
		return true
	}
	now := time.Now()
	st.SetClock(func() time.Time { return now })

	dated := allow("alice", "dated", "2")
	revoked, disabled, removed, ending := allow("alice", "revoked", "3"), allow("alice", "disabled", "3"), allow("alice", "removed", "3"), allow("alice", "ending", "3")
	hers := allow("bob", "bobs", "3")
	endless := []*session{revoked, disabled, removed, ending, hers}
	if !slices.ContainsFunc(st.AuditLog(100), func(e store.AuditEntry) bool {
		return e.Action == "oauth_allow" && e.Target == "revoked" && strings.HasSuffix(e.Detail, " without an end")
	}) {
		t.Error("the record does not say that it has no end")
	}
	if !slices.ContainsFunc(b.env.Bot.Texts, func(s string) bool { return strings.HasSuffix(s, "as agent revoked (User), no end") }) {
		t.Errorf("the chat: %q", b.env.Bot.Texts)
	}

	now = now.Add(91 * 24 * time.Hour)
	if refresh(dated) {
		t.Error("a sign-in for 90 days goes on after them")
	}
	for range 2 { // and again a year later
		for _, s := range endless {
			if _, ok := st.Authenticate(s.access); ok {
				t.Errorf("an access token of %s lasts for months", s.agent)
			}
			if !refresh(s) {
				t.Fatalf("the sign-in of %s without an end has ended", s.agent)
			}
			if p, ok := st.Authenticate(s.access); !ok || p.Agent != s.agent || p.Expires.After(now.Add(store.AccessTTL)) || p.Expires.IsZero() {
				t.Errorf("the new access token of %s: %+v %v", s.agent, p, ok)
			}
		}
		now = now.Add(365 * 24 * time.Hour)
	}
	view, err := b.env.Bridge.Agent(host, "revoked")
	if err != nil || len(view.Grants) != 1 || !view.Grants[0].Expires.IsZero() {
		t.Errorf("on the agent's page: %+v %v", view.Grants, err)
	}
	for _, s := range endless {
		if !refresh(s) {
			t.Fatalf("refreshing %s", s.agent)
		}
	}

	// each way it ends
	if err := b.env.Bridge.RevokeGrant(ctx, host, view.Grants[0].ID); err != nil {
		t.Fatal(err)
	}
	off := true
	if _, err := b.env.Bridge.UpdateAgent(ctx, host, "disabled", bridge.AgentUpdate{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	if err := b.env.Bridge.DeleteAgent(ctx, host, "removed"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateAgent("ending", func(a *store.Agent) error { a.Ends = now.Add(time.Hour / 2); return nil }); err != nil {
		t.Fatal(err)
	}
	if p, ok := st.Authenticate(ending.access); !ok || !p.Expires.Equal(now.Add(time.Hour/2)) {
		t.Errorf("before the agent's end: %+v %v", p, ok)
	}
	// its owner's role gives less: the agent holds no more than that, by the sign-in it has
	if p, ok := st.Authenticate(hers.access); !ok || !p.Has("alerts:write") {
		t.Fatalf("bob's agent: %+v %v", p, ok)
	}
	role := "viewer"
	if _, err := b.env.Bridge.UpdateUser(ctx, host, "bob", bridge.UserChange{Role: &role}); err != nil {
		t.Fatal(err)
	}
	if p, ok := st.Authenticate(hers.access); !ok || p.Has("alerts:write") {
		t.Errorf("after bob's role was taken: %+v %v", p, ok)
	}
	if _, err := b.env.Bridge.UpdateUser(ctx, host, "bob", bridge.UserChange{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour / 2)
	for _, s := range endless {
		if _, ok := st.Authenticate(s.access); ok {
			t.Errorf("%s: the access token still works", s.agent)
		}
		if refresh(s) {
			t.Errorf("%s: the sign-in is still refreshed", s.agent)
		}
	}
}

// TestMCPTakesATokenWithoutAnEnd: a client that sends such a token is answered, and not sent to sign in through the
// browser, which the 401 of a request without a working token does.
func TestMCPTakesATokenWithoutAnEnd(t *testing.T) {
	b := start(t)
	ctx, host := context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"}
	made, err := b.env.Bridge.CreateAgent(ctx, host, bridge.AgentInput{Name: "bot", Owner: "alice", Preset: "readonly", TTL: store.NoEnd})
	if err != nil || !made.Token.Expires.IsZero() {
		t.Fatalf("made: %+v %v", made.Token, err)
	}
	ask := func() (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, b.url+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"whoami"}}`))
		req.Header.Set("Authorization", "Bearer "+made.Secret)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode, res.Header.Get("WWW-Authenticate")
	}
	if code, sent := ask(); code != http.StatusOK || sent != "" {
		t.Errorf("with the token: %d %q", code, sent)
	}
	if err := b.env.Bridge.DeleteToken(ctx, host, made.Token.Name); err != nil {
		t.Fatal(err)
	}
	if code, sent := ask(); code != http.StatusUnauthorized || !strings.Contains(sent, "resource_metadata=") {
		t.Errorf("with a revoked one: %d %q", code, sent)
	}
}
