package vault

import (
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestHoldsPersonal: an agent holds a person's own vault by a grant on it or on an item in it, while that
// grant lasts and the agent is the one it was given to; a grant on a collection, or on an item that moved
// into one, is no person's own.
func TestHoldsPersonal(t *testing.T) {
	e := newEnv(t)
	agent := func() store.Agent {
		a, ok := e.db.Agent("helper")
		if !ok {
			t.Fatal("no agent")
		}
		return a
	}
	add := func() store.Agent {
		t.Helper()
		a, err := e.db.CreateAgent(store.Agent{Name: "helper", Owner: "bob", Preset: "readonly", CreatedBy: "bob"})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	holds := func(what string, a store.Agent, want bool) {
		t.Helper()
		if got, err := e.v.HoldsPersonal(a); err != nil || got != want {
			t.Errorf("%s: %v %v, want %v", what, got, err, want)
		}
	}
	add()
	holds("no grant", agent(), false)
	coll, err := e.v.CreateCollection(e.ctx, e.alice, "console", CollectionInput{Name: s("Ops"), Members: &[]Member{{Kind: MemberPerson, Name: "bob", Permission: PermManage}}})
	if err != nil {
		t.Fatal(err)
	}
	e.give(e.bob, "helper", ModeRead, GrantInput{CollectionID: coll.ID})
	holds("a collection", agent(), false)

	mine := e.login(e.bob, "Bob's bank")
	g := e.give(e.bob, "helper", ModeUse, GrantInput{ItemID: mine.ID})
	holds("an item of bob's own", agent(), true)
	if err := e.v.RevokeGrant(e.ctx, e.bob, "console", g.ID); err != nil {
		t.Fatal(err)
	}
	holds("a revoked grant", agent(), false)

	e.give(e.bob, "helper", ModeRead, GrantInput{Personal: true, Until: e.clock().Add(2 * time.Hour)})
	holds("bob's vault", agent(), true)
	other := agent()
	other.Owner = "carol"
	holds("the name with another owner", other, false)
	old := agent()
	e.advance(time.Minute)
	if err := e.db.DeleteAgent("helper"); err != nil {
		t.Fatal(err)
	}
	holds("the agent made again under the name", add(), false)
	holds("the deleted agent", old, false) // its grants went with it

	e.give(e.bob, "helper", ModeRead, GrantInput{Personal: true, Until: e.clock().Add(2 * time.Hour)})
	holds("bob's vault, given anew", agent(), true)
	e.advance(3 * time.Hour)
	holds("a grant that has ended", agent(), false)

	var closed *Service
	if _, err := closed.HoldsPersonal(agent()); err == nil {
		t.Error("a vault that did not open says something")
	}
}
