package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// TestDisableAgent: whoever manages an agent disables and enables it, on record; every credential of a
// disabled agent is refused with agent.disabled, never counted as a guess, and an agent that is disabled
// cannot enable itself, nor one that does not manage it.
func TestDisableAgent(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	codex := people(t, e)
	owner := e.Token(t, "owner-script", store.PeopleScopes...)
	cli := bridge.Actor{Name: "cli:root", Via: "cli"}
	// admin manages every agent, and holds no more than bob's
	admin, err := e.Bridge.CreateAgent(context.Background(), cli, bridge.AgentInput{Name: "admin", Owner: "alice", Preset: store.PresetCustom,
		Scopes: append(store.RoleScopes("oncall"), "accounts:write", "secrets:use"), Machines: store.AllAccess(), TTL: 24 * 3600e9})
	if err != nil {
		t.Fatal(err)
	}
	root, err := e.Bridge.CreateAgent(context.Background(), cli, bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess(), TTL: 24 * 3600e9})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/agents/codex"

	if code, out := c.do("PATCH", path, codex, `{"disabled": true}`); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("an agent that manages none: %d %v", code, out)
	}
	code, out := c.do("PATCH", path, admin.Secret, `{"disabled": true}`)
	if code != 200 || out["disabled"] != true {
		t.Fatalf("disabling: %d %v", code, out)
	}
	if !lockAudited(e.Store, "agent_disable", "codex") {
		t.Error("disabling is not in the operation log")
	}
	for range 3 * maxFails {
		if code, out := c.do("GET", "/api/v1/token", codex, ""); code != 403 || out["code"] != "agent.disabled" {
			t.Fatalf("a disabled agent's token: %d %v", code, out)
		}
	}
	for _, r := range [][2]string{{"PATCH", path}, {"POST", "/api/v1/tokens/codex/renew"}, {"GET", "/api/v1/alerts"}, {"GET", "/api/v1/timeline"}} {
		if code, out := c.do(r[0], r[1], codex, `{"disabled": false}`); code != 403 || out["code"] != "agent.disabled" {
			t.Errorf("%s %s with a disabled agent's token: %d %v", r[0], r[1], code, out)
		}
	}
	// a change that keeps it disabled says so still
	if code, out := c.do("PATCH", path, owner, `{"preset": "readonly"}`); code != 200 || out["disabled"] != true {
		t.Errorf("another change enables it: %d %v", code, out)
	}
	// enabling gives back every credential it has, which an agent without the owner role gives no other agent
	if code, out := c.do("PATCH", path, admin.Secret, `{"disabled": false}`); code != 403 || out["code"] != "auth.scope" {
		t.Fatalf("enabling by an agent that may give no credential: %d %v", code, out)
	}
	if code, out := c.do("PATCH", path, root.Secret, `{"preset": "oncall", "disabled": false}`); code != 200 || out["disabled"] != nil {
		t.Fatalf("enabling: %d %v", code, out)
	}
	if !lockAudited(e.Store, "agent_enable", "codex") || !lockAudited(e.Store, "agent_update", "codex", "readonly", "oncall") {
		t.Error("enabling, and what changed with it, are not both in the operation log")
	}
	if code, out := c.do("GET", "/api/v1/token", codex, ""); code != 200 {
		t.Errorf("enabled again: %d %v", code, out)
	}

	// nobody gives more than they hold
	if code, out := c.do("PATCH", "/api/v1/agents/root", admin.Secret, `{"disabled": true}`); code != 200 {
		t.Errorf("disabling one that may do more: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/agents/root", admin.Secret, `{"disabled": false}`); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("enabling one that may do more: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/agents", owner, `{"name": "new", "owner": "bob", "disabled": true}`); code != 400 || !strings.Contains(out["error"].(string), "disabled") {
		t.Errorf("a new agent that is disabled: %d %v", code, out)
	}
}

// TestEnablingAsksARecentSignIn: enabling an agent gives its tokens back, so a person's old session no more does
// it than it makes a token; disabling, which takes away, is done from any.
func TestEnablingAsksARecentSignIn(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	root := x.agent("root", "alice", store.PresetOwner)
	x.wait(time.Hour)
	if code, out := x.alice.do("PATCH", "/api/v1/agents/root", `{"disabled": true}`); code != 200 {
		t.Fatalf("disabling from an old session: %d %v", code, out)
	}
	for what, call := range map[string][3]string{
		"a token for it": {"POST", "/api/v1/agents/root/tokens", `{"expires": "24h"}`},
		"enabling it":    {"PATCH", "/api/v1/agents/root", `{"disabled": false}`},
	} {
		if code, out := x.alice.do(call[0], call[1], call[2]); code != 403 || out["code"] != "auth.recent_sign_in" {
			t.Errorf("%s from an old session: %d %v", what, code, out)
		}
	}
	if code, out := x.c.do("GET", "/api/v1/token", root, ""); code != 403 || out["code"] != "agent.disabled" {
		t.Errorf("its token: %d %v", code, out)
	}
	if code, out := x.alice.do("POST", "/api/v1/sign-in/confirm", `{"password": "correct horse battery"}`); code/100 != 2 {
		t.Fatalf("signing in again: %d %v", code, out)
	}
	if code, out := x.alice.do("PATCH", "/api/v1/agents/root", `{"disabled": false}`); code != 200 {
		t.Errorf("enabling after a recent sign-in: %d %v", code, out)
	}
}
