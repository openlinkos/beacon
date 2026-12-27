package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// TestRoleOrPreset: an agent's role is sent as role or as preset, its earlier name, and answered as both; two that
// differ are refused.
func TestRoleOrPreset(t *testing.T) {
	t.Parallel()
	e, _, c := wholeServer(t)
	token := agentOf(t, e, "root", "alice", store.PresetOwner)
	for i, x := range []struct {
		body, want string
	}{
		{`"role": "operator"`, "operator"}, {`"preset": "operator"`, "operator"}, {`"role": "readonly", "preset": "readonly"`, "readonly"},
	} {
		code, out := c.do("POST", "/api/v1/agents", token, fmt.Sprintf(`{"name": "r%d", "owner": "alice", "machine_access": "named", "machines": [], %s}`, i, x.body))
		a, _ := out["agent"].(map[string]any)
		if code != 201 || a["role"] != x.want || a["preset"] != x.want {
			t.Errorf("%s: %d %v", x.body, code, out)
		}
	}
	if code, out := c.do("POST", "/api/v1/agents", token, `{"name": "both", "owner": "alice", "role": "operator", "preset": "readonly"}`); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "two names of the same thing") {
		t.Errorf("two roles: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/agents/r0", token, `{"role": "readonly"}`); code != 200 || out["role"] != "readonly" || out["preset"] != "readonly" {
		t.Errorf("a change: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/agents/r0", token, `{"role": "operator", "preset": "readonly"}`); code != 400 {
		t.Errorf("a change with two roles: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/agents/r0", token, ""); code != 200 || out["role"] != "readonly" || out["preset"] != "readonly" {
		t.Errorf("read: %d %v", code, out)
	}
}

// TestMeInOneLine: whoami's summary says the caller's role, whom it acts for, what it may use and until when.
func TestMeInOneLine(t *testing.T) {
	t.Parallel()
	e, s, _ := wholeServer(t)
	for _, name := range []string{"web-1", "web-2", "web-3", "web-4", "web-5", "web-6"} {
		if err := e.Store.PutMachine(store.Machine{Name: name, Address: "192.0.2.7:22", User: "ops"}); err != nil {
			t.Fatal(err)
		}
	}
	secret := agentOf(t, e, "helper", "alice", "operator")
	line := func(secret string) string {
		t.Helper()
		p, ok := e.Store.Authenticate(secret)
		if !ok {
			t.Fatal("the token is refused")
		}
		return s.MeOf(p, i18n.ZH).Summary
	}
	set := func(m store.MachineAccess) {
		t.Helper()
		if _, err := e.Bridge.UpdateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, "helper", bridge.AgentUpdate{Machines: &m}); err != nil {
			t.Fatal(err)
		}
	}
	has := func(what, got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", what, got, w)
			}
		}
	}
	has("all", line(secret), "operator role, for alice (owner); all machines, clusters and databases, including those added later; this token works until 20")
	set(store.AllMachines())
	has("all machines", line(secret), "(owner); all machines; this")
	set(store.NamedAccess("web-1", "web-2"))
	has("two", line(secret), "; machines web-1, web-2; ")
	set(store.NamedAccess("web-1", "web-2", "web-3", "web-4", "web-5", "web-6"))
	has("six", line(secret), "; 6 machines; ")
	set(store.NamedAccess())
	has("none", line(secret), "; no machine, cluster or database; ")
	has("a token", line(e.Token(t, "ci", "alerts:raise")), "a token of its own (alerts:raise); no machine")
	has("the auditor", line(agentOf(t, e, "reader", "alice", store.PresetAuditor)), "auditor role, for alice (owner); reads every record; ")
	alice, _ := e.Store.AccountPrincipal("alice")
	if got := s.MeOf(alice, i18n.EN).Summary; got != "owner role; all machines, clusters and databases, including those added later" {
		t.Errorf("a person: %q", got)
	}
}
