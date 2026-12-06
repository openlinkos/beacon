package vault

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestPermissionsJoin: a person's permission on an item is what their collections give together, the
// strongest of them; each permission gives what the one before it gives, and more, so nobody edits
// what they cannot see.
func TestPermissionsJoin(t *testing.T) {
	for _, c := range []struct {
		perms []string
		want  string
	}{
		{[]string{PermViewWithoutSecrets}, PermViewWithoutSecrets},
		{[]string{PermViewWithoutSecrets, PermView}, PermView},
		{[]string{PermView, PermEdit}, PermEdit},
		{[]string{PermViewWithoutSecrets, PermEdit, PermManage}, PermManage},
	} {
		a := accessNone
		for _, p := range c.perms {
			a |= accessOf(p)
		}
		if got := permName(a); got != c.want {
			t.Errorf("%v = %s, want %s", c.perms, got, c.want)
		}
	}
	for i := 1; i < len(Permissions); i++ {
		weaker, stronger := accessOf(Permissions[i-1]), accessOf(Permissions[i])
		if weaker == accessNone || weaker&stronger != weaker || weaker == stronger {
			t.Errorf("%s does not give all of %s and more: %b %b", Permissions[i], Permissions[i-1], stronger, weaker)
		}
	}
	if a := accessOf(PermEdit); !a.canSecrets() || !a.canEdit() || a.canManage() {
		t.Errorf("edit: %b", a)
	}
	if accessOf(legacyEditExceptSecrets) != accessNone || accessOf("anything else") != accessNone {
		t.Error("a permission Beacon does not have gives something")
	}
}

// TestMigrateEditExceptSecrets: the members who had edit_except_secrets, from an earlier build, have
// view_without_secrets once the vault opens: never more of the secrets than they had, and no longer
// edit. The change is a signed commit, audited for each collection, and opening again changes nothing.
// An agent's read grant, given while its owner could see the secrets, reads no more.
func TestMigrateEditExceptSecrets(t *testing.T) {
	e := newEnv(t)
	ops := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit},
		Member{Kind: MemberPerson, Name: "carol", Permission: PermView})
	db := e.login(e.alice, "Database", ops.ID)

	if _, err := e.db.CreateAgent(store.Agent{Name: "bob-agent", Owner: "bob", Preset: store.PresetCustom, Scopes: []string{UseScope}, CreatedBy: "bob"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.db.CreateAgentToken("bob-agent", time.Hour, "bob")
	if err != nil {
		t.Fatal(err)
	}
	agent, ok := e.db.Authenticate(secret)
	if !ok {
		t.Fatal("bob's agent")
	}
	e.fresh(e.alice)
	if _, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "bob-agent", ItemID: db.ID, Mode: ModeRead, Until: e.clock().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}

	// an earlier build's row: bob had edit_except_secrets in Ops
	if err := e.v.write(e.ctx, nil, func(st *state, _ who) error {
		c := *st.colls[ops.ID]
		c.Members = slices.Clone(c.Members)
		for i := range c.Members {
			if c.Members[i].Name == "bob" {
				c.Members[i].Permission = legacyEditExceptSecrets
			}
		}
		return st.save(collectionKey+c.ID, &c)
	}); err != nil {
		t.Fatal(err)
	}

	e.v = e.open() // migrates
	c, err := e.v.Collection(e.alice, ops.ID)
	if err != nil {
		t.Fatal(err)
	}
	perms := map[string]string{}
	for _, m := range c.Members {
		perms[m.Name] = m.Permission
	}
	if perms["bob"] != PermViewWithoutSecrets || perms["carol"] != PermView || c.Revision != ops.Revision+1 {
		t.Fatalf("after the migration: %+v (revision %d, was %d)", c.Members, c.Revision, ops.Revision)
	}
	migrated := func() int {
		t.Helper()
		n := 0
		for _, a := range e.actions(ops.ID) {
			if strings.Contains(a, "vault.migrate") {
				n++
			}
		}
		return n
	}
	if n := migrated(); n != 1 || !hasAction(e.actions(ops.ID), "beacon vault.migrate collection") ||
		!hasAction(e.actions(ops.ID), "edit_except_secrets became view_without_secrets for person bob") {
		t.Fatalf("the record: %v", e.actions(ops.ID))
	}

	got, err := e.v.Get(e.bob, db.ID)
	if err != nil || got.Permission != PermViewWithoutSecrets || got.Login.Password != nil || got.Login.TOTP != nil {
		t.Fatalf("bob's view: %+v %v", got, err)
	}
	_, err = e.v.Reveal(e.ctx, e.bob, "console", db.ID, RevealInput{Purpose: "view", Field: "password"})
	want(t, err, ErrDenied, "a reveal by bob")
	_, err = e.v.UpdateItem(e.ctx, e.bob, "console", db.ID, ItemInput{Revision: got.Revision, Name: s("Primary database")})
	want(t, err, ErrDenied, "an edit by bob")

	listed, err := e.v.List(agent, Filter{})
	if err != nil || len(listed) != 1 || listed[0].Grant == nil || listed[0].Grant.Mode != ModeUse {
		t.Fatalf("the agent's items: %+v %v", listed, err)
	}
	_, err = e.v.Reveal(e.ctx, agent, "mcp", db.ID, RevealInput{Reason: "rotating the database"})
	want(t, err, ErrUseOnly, "a read by bob's agent")

	e.v = e.open()
	if c2, err := e.v.Collection(e.alice, ops.ID); err != nil || c2.Revision != c.Revision {
		t.Fatalf("opening again changed the collection: %+v %v", c2, err)
	}
	if n := migrated(); n != 1 {
		t.Errorf("opening again migrated again: %d records", n)
	}
}
