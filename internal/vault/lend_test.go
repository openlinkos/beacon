package vault

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

var edge = Place{Machine: "edge-1", Session: "20261130-120000-abcd", For: "a command"}

func TestLend(t *testing.T) {
	e := newEnv(t)
	ops := e.collection("Ops")
	it, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Database"), CollectionIDs: &[]string{ops.ID},
		Content: Content{Login: &Login{Username: s("app"), Password: s("Correct-Horse-9"), TOTP: s("JBSWY3DPEHPK3PXP")},
			Fields: []Field{{Name: "replica", Type: FieldHidden, Value: s("Replica-Pass-1")}, {Name: "region", Type: FieldText, Value: s("eu")}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.SetPassword(e.ctx, e.alice, "console", it.ID, "Correct-Horse-10", 0); err != nil {
		t.Fatal(err)
	}
	want1 := []SecretField{{Item: it.ID}}

	// without a grant, with one that ended or was revoked, and once its owner lost the item: nothing, and no record
	nothing := func(why string) {
		t.Helper()
		before := len(e.entriesOf(it.ID))
		if err := e.v.MayLend(e.agent, want1); err == nil {
			t.Errorf("%s: may", why)
		}
		got, masks, err := e.v.Lend(e.ctx, e.agent, "mcp", edge, want1)
		if err == nil || got != nil || masks != nil {
			t.Errorf("%s: lent %v", why, err)
		}
		if n := len(e.entriesOf(it.ID)); n != before {
			t.Errorf("%s: recorded as a use", why)
		}
	}
	nothing("no grant")
	g := e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID, Until: e.clock().Add(time.Hour)})
	if err := e.v.MayLend(e.agent, want1); err != nil {
		t.Fatal(err)
	}

	got, masks, err := e.v.Lend(WithRun(e.ctx, "g1/d1", "dump it"), e.agent, "mcp", edge,
		[]SecretField{{Item: it.ID}, {Item: it.ID, Field: "username"}, {Item: it.ID, Field: "totp"}, {Item: it.ID, Field: "replica"}, {Item: it.ID, Field: "region"}})
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != (Lent{it.ID, "Database", "password", "Correct-Horse-10"}) || got[1].Value != "app" || len(got[2].Value) != 6 ||
		got[3] != (Lent{it.ID, "Database", "replica", "Replica-Pass-1"}) || got[4].Value != "eu" {
		t.Fatalf("lent: %+v", got)
	}
	m := mask.New(masks...)
	if out := m.String("app eu Correct-Horse-10 Correct-Horse-9 Replica-Pass-1 JBSWY3DPEHPK3PXP " + got[2].Value); out !=
		"app eu [secret:Database] [secret:Database, earlier] [secret:Database] [secret:Database] [secret:Database]" {
		t.Errorf("masked: %s", out)
	}
	es := e.entriesOf(it.ID)
	last := es[len(es)-1]
	if last.Action != "vault.item.use" || last.Machine != "edge-1" || last.Session != edge.Session || last.Run != "g1/d1" || last.Reason != "dump it" ||
		last.Detail != "password, username, totp, replica, region for a command on edge-1" {
		t.Errorf("the record: %+v", last)
	}
	for what, f := range map[string]SecretField{"no such field": {it.ID, "pin"}, "no such item": {strings.Repeat("0", 32), ""}} {
		if err := e.v.MayLend(e.agent, []SecretField{f}); err == nil {
			t.Errorf("%s: may", what)
		}
	}
	if err := e.v.MayLend(e.agent, []SecretField{{it.ID, "pin"}}); !strings.Contains(err.Error(), "password, username, totp, replica, region") {
		t.Errorf("the fields it has: %v", err)
	}
	if err := e.v.MayLend(e.agent, nil); !errors.Is(err, ErrInput) {
		t.Errorf("no secrets: %v", err)
	}

	// the use grant never reads
	if _, err := e.v.Reveal(e.ctx, e.agent, "api", it.ID, RevealInput{Reason: "vault run"}); !errors.Is(err, ErrUseOnly) {
		t.Errorf("a reveal by a use grant: %v", err)
	}
	if _, err := e.v.ItemTOTP(e.ctx, e.agent, "api", it.ID, ""); !errors.Is(err, ErrUseOnly) {
		t.Errorf("its TOTP by a use grant: %v", err)
	}

	// whoever still holds the agent as it was: the vault asks for it again
	agentIs := func(change func(*store.Agent)) {
		t.Helper()
		if _, err := e.db.UpdateAgent("duty-agent", func(a *store.Agent) error { change(a); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	agentIs(func(a *store.Agent) { a.Disabled = true })
	nothing("a disabled agent")
	agentIs(func(a *store.Agent) { a.Disabled, a.Ends = false, e.clock().Add(time.Minute) })
	if err := e.v.MayLend(e.agent, want1); err != nil {
		t.Errorf("enabled again: %v", err)
	}
	e.advance(2 * time.Minute)
	nothing("an agent past its end")
	agentIs(func(a *store.Agent) { a.Ends = time.Time{} })

	e.advance(2 * time.Hour)
	nothing("a grant that ended")
	g = e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID, Until: e.clock().Add(time.Hour)})
	if err := e.v.RevokeGrant(e.ctx, e.alice, "console", g.ID); err != nil {
		t.Fatal(err)
	}
	nothing("a revoked grant")
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID, Until: e.clock().Add(time.Hour)})
	if _, err := e.v.Trash(e.ctx, e.alice, "console", it.ID); err != nil {
		t.Fatal(err)
	}
	nothing("an item in the trash")
	if _, err := e.v.Restore(e.ctx, e.alice, "console", it.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.v.MayLend(e.agent, want1); err != nil {
		t.Fatal(err)
	}
	for _, to := range [][2]string{{"bob", "owner"}, {"alice", "operator"}} { // in this order: Beacon keeps an owner
		if _, err := e.db.UpdateAccount(to[0], func(a *store.Account) error { a.Role = to[1]; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	nothing("an owner who lost the item")
}

// TestLendOfOnesOwn: what the bastion's records say of an item in someone's own vault names nothing.
func TestLendOfOnesOwn(t *testing.T) {
	e := newEnv(t)
	it, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeSSHKey, Name: s("Quokka"), GenerateKey: true,
		Content: Content{Fields: []Field{{Name: "quokka pin", Type: FieldHidden, Value: s("12345678")}}}})
	if err != nil {
		t.Fatal(err)
	}
	got, masks, err := e.v.Lend(e.ctx, e.bob, "console", edge, []SecretField{{Item: it.ID}, {Item: it.ID, Field: "quokka pin"}})
	if err != nil || !strings.Contains(got[0].Value, "PRIVATE KEY") || got[1].Value != "12345678" {
		t.Fatalf("lent: %v", err)
	}
	for _, l := range got {
		if strings.Contains(strings.ToLower(l.Name+l.Field), "quokka") {
			t.Errorf("the records say %q %q", l.Name, l.Field)
		}
	}
	for _, m := range masks {
		if m.Label != "[secret:"+it.ID[:8]+"]" {
			t.Errorf("the label %q", m.Label)
		}
	}
	es := e.entriesOf(it.ID)
	if last := es[len(es)-1]; last.Vault != store.VaultPersonal || e.v.MayRead(e.alice, es[len(es)-1:])[0] {
		t.Errorf("the entry is not its owner's alone: %+v", last)
	}

	// their password each time: a command has no place for it
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{Revision: it.Revision, Reprompt: b(true)}); err != nil {
		t.Fatal(err)
	}
	if err := e.v.MayLend(e.bob, []SecretField{{Item: it.ID}}); !errors.Is(err, ErrInput) {
		t.Errorf("an item that asks for the password: %v", err)
	}
	// a value too short to be found in an output is not given out
	short, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeCard, Name: s("Card"), Content: Content{Card: &Card{Code: s("123")}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.v.MayLend(e.bob, []SecretField{{Item: short.ID, Field: "code"}}); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "shorter") {
		t.Errorf("a value of three digits: %v", err)
	}
}
