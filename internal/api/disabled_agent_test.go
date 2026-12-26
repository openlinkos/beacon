package api

import (
	"context"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// TestDisableAgent: whoever manages an agent disables and enables it, on record; every credential of a
// disabled agent is refused with agent.disabled, never counted as a guess, and an agent that is disabled
// cannot enable itself, nor one that does not manage it.
func TestDisableAgent(t *testing.T) {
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
	if code, out := c.do("PATCH", path, admin.Secret, `{"preset": "oncall", "disabled": false}`); code != 200 || out["disabled"] != nil {
		t.Fatalf("enabling: %d %v", code, out)
	}
	if !lockAudited(e.Store, "agent_enable", "codex") || !lockAudited(e.Store, "agent_update", "codex", "readonly", "oncall") {
		t.Error("enabling, and what changed with it, are not both in the operation log")
	}
	if code, out := c.do("GET", "/api/v1/token", codex, ""); code != 200 {
		t.Errorf("enabled again: %d %v", code, out)
	}

	// enabling gives back what the agent may do: nobody gives more than they hold
	if _, err := e.Bridge.CreateAgent(context.Background(), cli, bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess()}); err != nil {
		t.Fatal(err)
	}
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
