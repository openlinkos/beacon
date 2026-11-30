package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// TestResetSaysWhatEndsAndOffersTheTokens: the reset link's page and the page it opens say which sign-ins
// a new password ends and name the agents' tokens it leaves working, which the person may revoke with
// it. Pending reset links are listed on the People page and withdrawn there.
func TestResetSaysWhatEndsAndOffersTheTokens(t *testing.T) {
	e := newEnv(t, i18n.EN)
	alice := e.owner()
	e.invite(alice, "bob", "oncall")
	if _, err := e.st.CreateAgent(store.Agent{Name: "codex", Owner: "bob", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.st.CreateAgentToken("codex", 24*time.Hour, "bob")
	if err != nil {
		t.Fatal(err)
	}

	reset := e.aliceLink("", "bob")

	b := e.browser()
	page := b.get(reset)
	if !strings.Contains(page.body, "Every console sign-in of this account ends, and so does every OAuth sign-in of its agents.") ||
		!strings.Contains(page.body, "keep working unless you revoke them: codex.") || !strings.Contains(page.body, `name="revoke_tokens"`) {
		t.Fatalf("the reset page: %s", page.body)
	}
	if a := b.fill(reset, url.Values{"password": {"bob's brand new password"}, "again": {"bob's brand new password"}, "revoke_tokens": {"1"}}); a.code != http.StatusSeeOther {
		t.Fatalf("reset: %d %s", a.code, a.body)
	}
	if _, ok := e.st.Authenticate(secret); ok {
		t.Error("the agent's token outlives a reset that revokes it")
	}

	// withdrawn: it stops at once
	reset = e.aliceLink("", "bob")
	if _, err := e.b.WithdrawResetLinks(context.Background(), bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}, "bob"); err != nil {
		t.Fatal(err)
	}
	if p := e.browser().get(reset); !strings.Contains(p.body, "used already, or it is wrong") {
		t.Errorf("a withdrawn reset link: %s", p.body)
	}
	if !e.bot.told("alice withdrew a password reset link for bob via the console") {
		t.Errorf("chat: %v", e.bot.sent)
	}
}

// TestLinkOfAMakerWhoMayNoLonger: a link whose maker could no longer make it says so when opened.
func TestLinkOfAMakerWhoMayNoLonger(t *testing.T) {
	e := newEnv(t, i18n.EN)
	e.owner()
	e.token("admin", store.PeopleScopes...)
	code, _, err := e.st.CreateInvitation("viewer", "", store.LinkMaker{Name: "admin", Key: "token:admin"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/console/join?code=" + url.QueryEscape(code)
	if p := e.browser().get(path); !strings.Contains(p.body, `name="password"`) {
		t.Fatalf("the invitation before: %s", p.body)
	}
	if _, err := e.st.UpdateToken("admin", func(t *store.Token) error { t.Scopes = []string{"status:read"}; return nil }); err != nil {
		t.Fatal(err)
	}
	p := e.browser().get(path)
	if !strings.Contains(p.body, "This link no longer works: whoever made it may no longer make such a link.") || strings.Contains(p.body, `name="password"`) {
		t.Errorf("the invitation after its maker lost accounts:write: %s", p.body)
	}
}
