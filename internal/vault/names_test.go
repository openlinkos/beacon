package vault

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

// lived gives bob everything the vault keeps under a person's name and an agent's, and returns what a later
// bob must not have.
type lived struct {
	own, trashed, archived, shared, viaGroup Item
	text, file                               Send
	bobs, group                              CollectionView
	contact, contactOf                       EmergencyAccess
}

func (e *env) live() lived {
	t := e.t
	t.Helper()
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var l lived
	l.own, l.trashed, l.archived = e.login(e.bob, "Bob's bank"), e.login(e.bob, "Bob's old one"), e.login(e.bob, "Bob's archived one")
	e.attach(e.bob, l.own.ID, "deed.txt", []byte("the deed"))
	_, err := e.v.Trash(e.ctx, e.bob, "console", l.trashed.ID)
	ok(err)
	_, err = e.v.UpdateItem(e.ctx, e.bob, "console", l.archived.ID, ItemInput{Archived: b(true)})
	ok(err)

	l.bobs = e.collection("Payments", Member{Kind: MemberPerson, Name: "bob", Permission: PermManage}) // its only manager
	l.shared = e.login(e.bob, "Gateway", l.bobs.ID)
	_, err = e.db.CreateUserGroup(store.UserGroup{Name: "sre", Members: []string{"bob"}}, "alice", nil)
	ok(err)
	l.group = e.collection("Servers", Member{Kind: MemberGroup, Name: "sre", Permission: PermView})
	l.viaGroup = e.login(e.alice, "Root", l.group.ID)

	f, err := e.v.CreateFolder(e.ctx, e.bob, "console", "Family")
	ok(err)
	_, err = e.v.UpdateItem(e.ctx, e.bob, "console", l.shared.ID, ItemInput{FolderID: &f.ID, Favourite: b(true)})
	ok(err)
	_, err = e.v.SetPreferences(e.ctx, e.bob, "console", PreferencesInput{Excluded: &[]string{"google"}})
	ok(err)

	_, meta, blob := sealedFile(t, "plan.pdf", []byte("the plan"))
	l.file, err = e.v.CreateSend(e.ctx, e.bob, "console", meta)
	ok(err)
	_, err = e.v.UploadSendFile(e.ctx, e.bob, "console", l.file.ID, int64(len(blob)), bytes.NewReader(blob))
	ok(err)
	_, meta, _ = sealedFile(t, "x", nil)
	l.text, err = e.v.CreateSend(e.ctx, e.bob, "console", SendInput{Ciphertext: meta.Ciphertext, IV: meta.IV})
	ok(err)

	l.contact = e.contact(EmergencyView, 1) // carol, for bob's vault
	l.contactOf, err = e.v.InviteEmergencyContact(e.ctx, e.carol, "console", EmergencyInput{Grantee: "bob"})
	ok(err)

	_, err = e.db.CreateAgent(store.Agent{Name: "helper", Owner: "bob", Preset: store.PresetCustom, Scopes: []string{"status:read", UseScope}, CreatedBy: "bob"})
	ok(err)
	_, err = e.v.CreateGrant(e.ctx, e.bob, "console", GrantInput{Agent: "helper", CollectionID: l.bobs.ID, Mode: ModeRead, Until: e.clock().Add(30 * day)})
	ok(err)
	return l
}

// leave removes bob as an earlier version did: his account and his agent went, and nothing of the vault's.
func (e *env) leave() {
	e.t.Helper()
	err := e.db.Storage().Update(func(tx kv.Tx) error {
		for _, k := range [][2]string{{"accounts", "bob"}, {"agents", "helper"}} {
			if err := tx.Delete([]byte(k[0]), []byte(k[1])); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.db.UpdateUserGroup("sre", "alice", func(g *store.UserGroup) error { g.Members = nil; return nil }, nil); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) remove() {
	e.t.Helper()
	if _, _, err := e.db.DeleteAccount("bob", func(store.Account, []string) []store.AuditEntry {
		return []store.AuditEntry{{Actor: "alice", Via: "console", Action: "user_delete", Target: "bob"}}
	}); err != nil {
		e.t.Fatal(err)
	}
}

// inheritsNothing holds that bob2, a new person, has nothing of l, nor has an agent of theirs named as
// bob's was.
func (e *env) inheritsNothing(bob2 store.Principal, l lived) {
	t := e.t
	t.Helper()
	for _, f := range []Filter{{}, {Trash: true}, {Archived: true}, {Collection: "personal"}, {Favourite: true}} {
		if got, err := e.v.List(bob2, f); err != nil || len(got) != 0 {
			t.Errorf("a new bob's items (%+v): %+v %v", f, got, err)
		}
	}
	for _, it := range []Item{l.own, l.trashed, l.archived, l.shared, l.viaGroup} {
		if got, err := e.v.Get(bob2, it.ID); err == nil {
			t.Errorf("a new bob reads %s: %+v", it.Name, got)
		}
		if _, err := e.v.Reveal(e.ctx, bob2, "console", it.ID, RevealInput{}); err == nil {
			t.Errorf("a new bob reveals %s", it.Name)
		}
	}
	if got, err := e.v.Collections(bob2); err != nil || len(got) != 0 {
		t.Errorf("a new bob's collections: %+v %v", got, err)
	}
	if got, err := e.v.Folders(bob2); err != nil || len(got) != 0 {
		t.Errorf("a new bob's folders: %+v %v", got, err)
	}
	if got, err := e.v.Sends(bob2); err != nil || len(got) != 0 {
		t.Errorf("a new bob's Sends: %+v %v", got, err)
	}
	if got, err := e.v.EmergencyAccessList(bob2); err != nil || len(got.Trusted)+len(got.Designated) != 0 {
		t.Errorf("a new bob's emergency access: %+v %v", got, err)
	}
	if got, err := e.v.Preferences(bob2); err != nil || len(got.Excluded) != 0 {
		t.Errorf("a new bob's preferences: %+v %v", got, err)
	}
	if _, err := e.db.CreateAgent(store.Agent{Name: "helper", Owner: "bob", Preset: store.PresetCustom, Scopes: []string{"status:read", UseScope}, CreatedBy: "bob"}); err != nil {
		t.Fatal(err)
	}
	if got, err := e.v.Grants(e.alice, GrantFilter{}); err != nil || slices.ContainsFunc(got, func(g GrantView) bool { return g.Agent == "helper" }) {
		t.Errorf("grants of the agent helper: %+v %v", got, err)
	}
	if c, err := e.v.Collection(e.alice, l.bobs.ID); err != nil || len(c.Members) != 0 {
		t.Errorf("the members of Payments: %+v %v", c.Members, err)
	}
	// what is bob2's own is theirs
	mine := e.login(bob2, "Mine")
	if got, err := e.v.List(bob2, Filter{}); err != nil || len(got) != 1 || got[0].ID != mine.ID {
		t.Errorf("a new bob's own item: %+v %v", got, err)
	}
}

// files are how many files there are under dir.
func files(t *testing.T, dir string) (n int) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

// TestNameGivenAgain: a person made under the name of one who was removed has nothing of theirs in the
// vault, whether this version removed them or an earlier one, which left it all behind.
func TestNameGivenAgain(t *testing.T) {
	for how, removed := range map[string]func(*env){"removed": (*env).remove, "left behind by an earlier version": (*env).leave} {
		t.Run(how, func(t *testing.T) {
			e := newEnv(t)
			l := e.live()
			removed(e)
			e.advance(time.Hour)
			bob2 := person(t, e.db, "bob", "operator")
			e.inheritsNothing(bob2, l)
			e.advance(2 * time.Hour)
			if _, err := e.v.Sweep(e.ctx); err != nil {
				t.Fatal(err)
			}
			if n := files(t, e.v.d.AttachmentDir) + files(t, e.v.d.SendDir); n != 0 {
				t.Errorf("%d files of the removed bob are left", n)
			}
			if _, err := e.v.AccessSend(e.ctx, l.text.ID, "", "192.0.2.9"); err == nil {
				t.Error("the link of the removed bob's Send still opens")
			}
			if a := e.actions("bob"); !hasAction(a, "name_forget") || !hasAction(a, "3 vault items; 2 Sends; 1 collections; 2 emergency contacts") {
				t.Errorf("the log says what went: %q", a)
			}
			e.v = e.open() // and the head still holds
			if got, err := e.v.List(bob2, Filter{}); err != nil || len(got) != 1 {
				t.Errorf("after a restart: %+v %v", got, err)
			}
		})
	}
}

// TestAgentNameGivenAgain: an agent made under the name of one that was removed is given nothing that one
// was, another person's agent included, and finds no trace of it.
func TestAgentNameGivenAgain(t *testing.T) {
	for _, how := range []string{"removed", "left behind"} {
		t.Run(how, func(t *testing.T) {
			e := newEnv(t)
			c := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermManage})
			e.login(e.alice, "Root", c.ID)
			g, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "duty-agent", CollectionID: c.ID, Mode: ModeRead, Until: e.clock().Add(day)})
			if err != nil {
				t.Fatal(err)
			}
			if how == "removed" {
				err = e.db.DeleteAgent("duty-agent")
			} else {
				err = e.db.Storage().Update(func(tx kv.Tx) error { return tx.Delete([]byte("agents"), []byte("duty-agent")) })
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.db.CreateAgent(store.Agent{Name: "duty-agent", Owner: "alice", Preset: store.PresetCustom, Scopes: []string{UseScope}, CreatedBy: "alice"}); err != nil {
				t.Fatal(err)
			}
			if got, err := e.v.Grants(e.alice, GrantFilter{}); err != nil || len(got) != 0 {
				t.Errorf("the grant %s is still there: %+v %v", g.ID, got, err)
			}
		})
	}
}

// TestGroupNameGivenAgain: so with a group.
func TestGroupNameGivenAgain(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.CreateUserGroup(store.UserGroup{Name: "sre", Members: []string{"bob"}}, "alice", nil); err != nil {
		t.Fatal(err)
	}
	c := e.collection("Ops", Member{Kind: MemberGroup, Name: "sre", Permission: PermManage})
	if _, err := e.db.DeleteUserGroup("sre", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.CreateUserGroup(store.UserGroup{Name: "sre", Members: []string{"carol"}}, "alice", nil); err != nil {
		t.Fatal(err)
	}
	if got, err := e.v.Collections(e.carol); err != nil || len(got) != 0 {
		t.Errorf("a later group of the name has the collection: %+v %v", got, err)
	}
	if c, err := e.v.Collection(e.alice, c.ID); err != nil || len(c.Members) != 0 {
		t.Errorf("members: %+v %v", c.Members, err)
	}
}

// TestCollectionWithoutItsManager: once the only one who managed a collection is removed, an owner manages
// it, and can give it to somebody else.
func TestCollectionWithoutItsManager(t *testing.T) {
	for how, removed := range map[string]func(*env){"removed": (*env).remove, "left behind": (*env).leave} {
		t.Run(how, func(t *testing.T) {
			e := newEnv(t)
			l := e.live()
			removed(e)
			c, err := e.v.Collection(e.alice, l.bobs.ID)
			if err != nil || c.Permission != PermManage {
				t.Fatal(c, err)
			}
			members := append(c.Members, Member{Kind: MemberPerson, Name: "carol", Permission: PermManage}) // as the form sends them back
			if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", c.ID, CollectionInput{Members: &members, Revision: c.Revision}); err != nil {
				t.Fatal(err)
			}
			if got, err := e.v.Get(e.carol, l.shared.ID); err != nil || got.Permission != PermManage {
				t.Errorf("carol has it now: %+v %v", got, err)
			}
		})
	}
}

// TestRemovalCutShort: when Beacon dies once the removal is committed and before the vault's anchor is
// written, the vault opens again with it done.
func TestRemovalCutShort(t *testing.T) {
	e := newEnv(t)
	l := e.live()
	anchors, err := filepath.Glob(filepath.Join(e.dir, "anchor", "*"))
	if err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	for _, f := range anchors {
		if info, err := os.Stat(f); err == nil && !info.IsDir() {
			if before[f], err = os.ReadFile(f); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(before) == 0 {
		t.Fatal("no anchor")
	}
	e.remove()
	for f, b := range before {
		if err := os.WriteFile(f, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e.v = e.open()
	bob2 := person(t, e.db, "bob", "operator")
	e.inheritsNothing(bob2, l)
}

// TestRemovalRefused: a removal that is not committed, here for want of its entry in the operation log,
// takes nothing out of the vault, which goes on working.
func TestRemovalRefused(t *testing.T) {
	e := newEnv(t)
	l := e.live()
	log := func(from, to string) {
		t.Helper()
		if _, err := e.db.Storage().WriteHandle().ExecContext(e.ctx, "ALTER TABLE "+from+" RENAME TO "+to); err != nil {
			t.Fatal(err)
		}
	}
	log("audit_events", "audit_events_away")
	_, _, err := e.db.DeleteAccount("bob", func(store.Account, []string) []store.AuditEntry {
		return []store.AuditEntry{{Actor: "alice", Via: "console", Action: "user_delete", Target: "bob"}}
	})
	log("audit_events_away", "audit_events")
	if err == nil {
		t.Fatal("removed without a record")
	}
	if got, err := e.v.List(e.bob, Filter{}); err != nil || len(got) != 3 { // the bank, the gateway, the servers' root
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := e.v.Sends(e.bob); err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if n := files(t, e.v.d.AttachmentDir) + files(t, e.v.d.SendDir); n != 2 {
		t.Errorf("%d files", n)
	}
	if _, err := e.v.Get(e.bob, l.own.ID); err != nil {
		t.Fatal(err)
	}
}

// TestNamesWhileTheVaultIsClosed: the vault may not be open while someone is removed and another person of
// the name is made. What it holds is older than the account, and so is not theirs; saving a collection
// does not make them a member either.
func TestNamesWhileTheVaultIsClosed(t *testing.T) {
	e := newEnv(t)
	l := e.live()
	if err := e.db.Close(); err != nil {
		t.Fatal(err)
	}
	e.openStore() // a store without its vault
	e.advance(time.Hour)
	e.remove()
	e.advance(time.Hour)
	bob2 := person(t, e.db, "bob", "operator")
	e.advance(time.Hour)
	e.v = e.open()
	c, err := e.v.Collection(e.alice, l.bobs.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", c.ID, CollectionInput{Name: s("Paid"), Revision: c.Revision}); err != nil {
		t.Fatal(err)
	}
	e.inheritsNothing(bob2, l)
}
