package bridge_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestWhoGivesMachineAccess: only a person or the command line gives access to all machines; a person
// names a critical machine they reach for their agent as any other, with no end unless they give one;
// a machine named keeps its end, unless the command line says @never.
func TestWhoGivesMachineAccess(t *testing.T) {
	e := testutil.New(t)
	ctx := context.Background()
	cli := bridge.Actor{Name: "cli:root", Via: "cli"}
	code, _, _ := e.Store.CreateSetupLink()
	if _, err := e.Bridge.Join(ctx, code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	inv, _ := e.Bridge.Invite(ctx, cli, "operator", "")
	u, _ := url.Parse(inv.URL)
	if _, err := e.Bridge.Join(ctx, u.Query().Get("code"), "bob", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	for _, m := range []store.Machine{{Name: "box", Address: "box.example.com:22", User: "beacon"}, {Name: "ca", Address: "ca.example.com:22", User: "beacon", Critical: true}} {
		if err := e.Store.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	alice, _ := e.Store.AccountPrincipal("alice")
	bob, _ := e.Store.AccountPrincipal("bob")
	owner, operator := bridge.ActorOf(alice, "console"), bridge.ActorOf(bob, "console")
	admin := e.Token(t, "admin", append(store.RoleScopes("operator"), "accounts:write")...)
	ap, _ := e.Store.Authenticate(admin)
	script := bridge.ActorOf(ap, "api")

	// a token, even an administrator's with access to all machines, gives no agent all machines
	if _, err := e.Bridge.CreateAgent(ctx, script, bridge.AgentInput{Name: "wide", Owner: "bob", Preset: "operator", Machines: store.AllAccess()}); !errors.Is(err, bridge.ErrForbidden) || !strings.Contains(err.Error(), "only a person") {
		t.Errorf("a token gives all machines: %v", err)
	}
	if _, err := e.Bridge.CreateAgent(ctx, script, bridge.AgentInput{Name: "narrow", Owner: "bob", Preset: "operator", Machines: store.NamedAccess("box")}); err != nil {
		t.Errorf("a token names a machine it reaches: %v", err)
	}
	// a person names a critical machine they reach for their agent, as any other, with no end of its own
	out, err := e.Bridge.CreateAgent(ctx, operator, bridge.AgentInput{Name: "bobs", Preset: "operator", Machines: store.NamedAccess("ca")})
	if err != nil {
		t.Fatalf("an operator names a critical machine he reaches: %v", err)
	}
	if !out.Agent.Until["ca"].IsZero() {
		t.Errorf("a critical machine named takes an end: %v", out.Agent.Until["ca"])
	}
	if _, err := e.Bridge.CreateAgent(ctx, operator, bridge.AgentInput{Name: "bobs-all", Preset: "operator", Machines: store.AllAccess()}); err != nil {
		t.Errorf("an operator gives all machines: %v", err)
	}
	// an end given is kept by a change that keeps the machine, unless the command line says never
	end := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Second)
	ending := store.MachineAccess{Access: store.AccessNamed, Machines: []string{"ca"}, MachineUntil: map[string]time.Time{"ca": end}}
	if _, err := e.Bridge.UpdateAgent(ctx, cli, "bobs", bridge.AgentUpdate{Machines: &ending}); err != nil {
		t.Fatal(err)
	}
	kept := store.NamedAccess("ca", "box")
	if _, err := e.Bridge.UpdateAgent(ctx, cli, "bobs", bridge.AgentUpdate{Machines: &kept}); err != nil {
		t.Fatal(err)
	}
	if a, _ := e.Store.Agent("bobs"); !a.Until("ca").Equal(end) {
		t.Errorf("the end kept: %v", a.Until("ca"))
	}
	if _, err := e.Bridge.UpdateAgent(ctx, cli, "bobs", bridge.AgentUpdate{Machines: &kept, Forever: []string{"ca"}}); err != nil {
		t.Fatal(err)
	}
	if a, _ := e.Store.Agent("bobs"); !a.Until("ca").IsZero() {
		t.Errorf("the command line gives no end: %v", a.Until("ca"))
	}
	// a token names only machines it reaches
	if _, err := e.Bridge.CreateAgent(ctx, script, bridge.AgentInput{Name: "narrow-ca", Owner: "bob", Preset: "operator", Machines: store.NamedAccess("nope")}); err == nil {
		t.Error("a machine that is not enrolled")
	}
	_ = owner
}
