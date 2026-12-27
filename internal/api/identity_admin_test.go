package api

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// adminAgents are the tokens of four agents that reach every machine: with the owner preset, with every
// scope but not that preset, without accounts:write, and with the owner preset for a person who is no owner
// any more.
func adminAgents(t *testing.T, e *testutil.Env) (owner, custom, without, fallen string) {
	t.Helper()
	ctx := context.Background()
	cli := bridge.Actor{Name: "cli:root", Via: "cli"}
	inv, err := e.Bridge.Invite(ctx, cli, "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(inv.URL)
	if _, err := e.Bridge.Join(ctx, u.Query().Get("code"), "carol", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	agent := func(name, person, preset string, scopes ...string) string {
		out, err := e.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: name, Owner: person, Preset: preset, Scopes: scopes, Machines: store.AllAccess(), TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return out.Secret
	}
	owner, custom = agent("root", "alice", store.PresetOwner), agent("clerk", "alice", store.PresetCustom, store.PeopleScopes...)
	without, fallen = agent("worker", "alice", "operator"), agent("fallen", "carol", store.PresetOwner)
	role := "operator"
	if _, err := e.Bridge.UpdateUser(ctx, cli, "carol", bridge.UserChange{Role: &role}); err != nil {
		t.Fatal(err)
	}
	return owner, custom, without, fallen
}

// TestIdentityRoutesByPermission: the routes that manage people, agents, groups, tokens and share links
// answer an agent that holds accounts:write as they answer an owner, and refuse one that does not, or whose
// person's role no longer gives it.
func TestIdentityRoutesByPermission(t *testing.T) {
	t.Parallel()
	e, c, _ := lockSetup(t)
	owner, custom, without, fallen := adminAgents(t, e)
	e.Token(t, "old-token", "status:read", "machines:ssh")

	for _, r := range []struct {
		route, body string
		want        int
		takeOver    bool // takes an agent that administers, which custom does not
	}{
		{"GET /api/v1/users", "", 200, false},
		{"GET /api/v1/users/alice", "", 200, false},
		{"GET /api/v1/users/bob/sessions", "", 200, false},
		{"DELETE /api/v1/users/bob/sessions", "", 200, false},
		{"GET /api/v1/invitations", "", 200, false},
		{"POST /api/v1/invitations", `{"role": "operator"}`, 201, false},
		{"DELETE /api/v1/invitations/none", "", 404, false},
		{"PATCH /api/v1/users/bob", `{"role": "operator", "display_name": "Bob"}`, 200, false},
		{"POST /api/v1/users/bob/reset", "", 201, true},
		{"DELETE /api/v1/users/bob/reset", "", 200, false},
		{"DELETE /api/v1/users/bob/two-factor", "", 409, true},
		{"PATCH /api/v1/users/bob", `{"email": "bob@example.com"}`, 200, true},
		{"GET /api/v1/sign-ins", "", 200, false},
		{"GET /api/v1/sign-ins?format=csv", "", 200, false},
		{"GET /api/v1/agents?owner=bob", "", 200, false},
		{"GET /api/v1/agents/codex", "", 200, false},
		{"POST /api/v1/agents", `{"name": "bobs", "owner": "bob", "preset": "oncall", "machine_access": "all"}`, 201, false},
		{"PATCH /api/v1/agents/codex", `{"preset": "readonly"}`, 200, false},
		{"POST /api/v1/agents/codex/tokens", `{"expires": "1h"}`, 201, true},
		{"DELETE /api/v1/agents/bobs", "", 200, false},
		{"POST /api/v1/tokens/old-token/claim", `{"owner": "bob", "agent": "claimed"}`, 200, false},
		{"POST /api/v1/groups", `{"name": "team", "members": ["bob"]}`, 201, false},
		{"PATCH /api/v1/groups/team", `{"description": "On the relays"}`, 200, false},
		{"POST /api/v1/groups/team/members", `{"usernames": ["alice"]}`, 200, true},
		{"DELETE /api/v1/groups/team/members/bob", "", 200, false},
		{"DELETE /api/v1/groups/team", "", 200, false},
		{"POST /api/v1/share-links/alert/none", "", 404, false},
		{"POST /api/v1/share-links/alert/none/revoke", "", 404, false},
		{"POST /api/v1/enrolments", `{"kind": "heartbeat", "subject": "nightly-backup"}`, 201, false},
	} {
		method, path, _ := strings.Cut(r.route, " ")
		refused := []string{without, fallen}
		if r.takeOver {
			refused = append(refused, custom)
		}
		for i, token := range refused {
			if code, out := c.do(method, path, token, r.body); code != http.StatusForbidden || out["code"] != "auth.scope" {
				t.Errorf("%s, refused agent %d: %d %v", r.route, i, code, out)
			}
		}
		if code, out := c.do(method, path, owner, r.body); code != r.want {
			t.Errorf("%s: %d %v", r.route, code, out)
		}
	}
	// recorded as the agent's, with its person
	for _, action := range []string{"user_invite", "user_role", "user_reset_link", "agent_create", "agent_token", "group_create", "enroll"} {
		if !slices.ContainsFunc(e.Store.AuditLog(1000), func(a store.AuditEntry) bool {
			return a.Action == action && a.Actor == "alice / root" && a.Via == "api"
		}) {
			t.Errorf("no %s of alice / root in the operation log", action)
		}
	}
	// GET /me says that it manages people
	if code, out := c.do("GET", "/api/v1/me", owner, ""); code != 200 || out["admin"] != true || out["preset"] != "owner" || out["role"] != "owner" {
		t.Errorf("GET /me: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/me", fallen, ""); code != 200 || out["admin"] != false {
		t.Errorf("GET /me for an agent of someone who is no owner: %d %v", code, out)
	}
}

// TestPersonsOwnRoutes: what is a person's own answers an agent and a token with one code and one text,
// however much they may do.
func TestPersonsOwnRoutes(t *testing.T) {
	t.Parallel()
	e, c, _ := lockSetup(t)
	owner, _, _, _ := adminAgents(t, e)
	script := e.Token(t, "script", store.PeopleScopes...)
	for _, r := range []struct{ route, body string }{
		{"PATCH /api/v1/me", `{"display_name": "Alice"}`},
		{"PUT /api/v1/me/password", `{"current": "correct horse battery", "password": "another fine password"}`},
		{"PUT /api/v1/me/preferences", `{"language": "zh"}`},
		{"POST /api/v1/me/email/verify", ""},
		{"POST /api/v1/me/two-factor", `{"password": "correct horse battery"}`},
		{"POST /api/v1/me/two-factor/recovery-codes", `{"password": "correct horse battery"}`},
		{"GET /api/v1/me/passkeys", ""},
		{"GET /api/v1/me/sessions", ""},
		{"DELETE /api/v1/me/sessions", ""},
		{"GET /api/v1/me/remembered-devices", ""},
	} {
		method, path, _ := strings.Cut(r.route, " ")
		for _, token := range []string{owner, script} {
			if code, out := c.do(method, path, token, r.body); code != http.StatusForbidden || out["code"] != "auth.person_required" || out["error"] != store.ErrPersonOnly.Error() {
				t.Errorf("%s: %d %v", r.route, code, out)
			}
		}
	}
	// a credential that does not work is still only that
	if code, out := c.do("GET", "/api/v1/me/sessions", "lbt_wrong", ""); code != http.StatusUnauthorized || out["code"] != "auth.invalid" {
		t.Errorf("a wrong token: %d %v", code, out)
	}
}
