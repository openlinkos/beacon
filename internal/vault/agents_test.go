package vault

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// What an agent may do in the vault: its grant's mode, never beyond its owner's own permission, on an
// item, a collection or its owner's personal vault.

// bot makes an agent of owner's with a preset and signs it in.
func (e *env) bot(name, owner, preset string) store.Principal {
	e.t.Helper()
	if _, err := e.db.CreateAgent(store.Agent{Name: name, Owner: owner, Preset: preset, CreatedBy: owner}); err != nil {
		e.t.Fatal(err)
	}
	secret, _, err := e.db.CreateAgentToken(name, 400*24*time.Hour, owner)
	if err != nil {
		e.t.Fatal(err)
	}
	p, ok := e.db.Authenticate(secret)
	if !ok {
		e.t.Fatal("the agent's token")
	}
	return p
}

// give has p grant agent mode on what on names, for a day.
func (e *env) give(p store.Principal, agent, mode string, on GrantInput) GrantView {
	e.t.Helper()
	on.Agent, on.Mode = agent, mode
	if on.Until.IsZero() {
		on.Until = e.clock().Add(24 * time.Hour)
	}
	if p.Person() && !e.v.recent(p) {
		e.fresh(p)
	}
	g, err := e.v.CreateGrant(e.ctx, p, "console", on)
	if err != nil {
		e.t.Fatalf("%s gives %s %s: %v", p.Name(), agent, mode, err)
	}
	return g
}

// refused reports whether err is the vault refusing for want of a permission.
func refused(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrDenied) || errors.Is(err, ErrUseOnly)
}

const plan = `{"items":[{"type":1,"name":"Imported","login":{"username":"u","password":"Imported-Pass-1"}}],"folders":[]}`

// place is what one operation works on, made by the vault's owner for it alone.
type place struct {
	coll       CollectionView
	item       Item
	trashed    Item
	attachment Attachment
	passkey    string
}

// inCollection are the operations on a collection and its items, with the least mode each needs.
var inCollection = []struct {
	name, mode string
	run        func(*env, store.Principal, place) error
}{
	{"list", ModeUse, func(e *env, p store.Principal, at place) error {
		list, err := e.v.List(p, Filter{Collection: at.coll.ID})
		if err == nil && len(list) != 1 {
			return ErrNotFound
		}
		return err
	}},
	{"get", ModeUse, func(e *env, p store.Principal, at place) error { _, err := e.v.Get(p, at.item.ID); return err }},
	{"collection", ModeUse, func(e *env, p store.Principal, at place) error {
		_, err := e.v.Collection(p, at.coll.ID)
		return err
	}},
	{"attachments", ModeUse, func(e *env, p store.Principal, at place) error {
		_, err := e.v.Attachments(p, at.item.ID)
		return err
	}},
	{"history", ModeUse, func(e *env, p store.Principal, at place) error { _, err := e.v.History(p, at.item.ID, 10); return err }},
	{"reveal", ModeRead, func(e *env, p store.Principal, at place) error {
		it, err := e.v.Reveal(e.ctx, p, "api", at.item.ID, RevealInput{Reason: "rotate"})
		if err == nil && (len(it.PasswordHistory) != 1 || it.TOTP == nil) {
			return errors.New("a reveal without the password history or the code")
		}
		return err
	}},
	{"totp", ModeRead, func(e *env, p store.Principal, at place) error {
		_, err := e.v.ItemTOTP(e.ctx, p, "api", at.item.ID, "")
		return err
	}},
	{"compare", ModeRead, func(e *env, p store.Principal, at place) error {
		_, err := e.v.ComparePassword(p, at.item.ID, "x")
		return err
	}},
	{"download", ModeRead, func(e *env, p store.Principal, at place) error {
		got, err := e.download(p, at.item.ID, at.attachment.ID, "")
		if err == nil && string(got) != "recovery codes" {
			return errors.New("not the file")
		}
		return err
	}},
	{"reports", ModeRead, func(e *env, p store.Principal, _ place) error {
		r, err := e.v.Reports(e.ctx, p, "api", ReportInput{})
		if err == nil && r.Checked != 1 {
			return errors.New("not the one item")
		}
		return err
	}},
	{"breaches", ModeRead, func(e *env, p store.Principal, _ place) error {
		_, err := e.v.Breaches(e.ctx, p, "api", "app")
		if errors.Is(err, ErrBreachOff) { // past the check of who asks
			return nil
		}
		return err
	}},
	{"create", ModeEdit, func(e *env, p store.Principal, at place) error {
		it, err := e.v.CreateItem(e.ctx, p, "api", ItemInput{Type: TypeNote, Name: s("Made"), CollectionIDs: &[]string{at.coll.ID}, Content: Content{Notes: s("n")}})
		if err == nil && (it.Owner != "" || it.CreatedBy != p.Name() || it.UpdatedBy != p.Name()) {
			return errors.New("not made by the agent in the collection")
		}
		return err
	}},
	{"generate key", ModeEdit, func(e *env, p store.Principal, at place) error {
		it, err := e.v.CreateItem(e.ctx, p, "api", ItemInput{Type: TypeSSHKey, Name: s("Key"), GenerateKey: true, CollectionIDs: &[]string{at.coll.ID}})
		if err == nil && it.Content != nil {
			return errors.New("the answer holds the key")
		}
		return err
	}},
	{"update", ModeEdit, func(e *env, p store.Principal, at place) error {
		it, err := e.v.UpdateItem(e.ctx, p, "api", at.item.ID, ItemInput{Revision: at.item.Revision, Name: s("Renamed"), Content: Content{Login: &Login{Password: s("Another-Pass-1")}}})
		if err == nil && (it.UpdatedBy != p.Name() || it.CreatedBy != "alice") {
			return errors.New("not changed by the agent")
		}
		return err
	}},
	{"set password", ModeEdit, func(e *env, p store.Principal, at place) error {
		_, err := e.v.SetPassword(e.ctx, p, "api", at.item.ID, "Another-Pass-2", 0)
		return err
	}},
	{"set totp", ModeEdit, func(e *env, p store.Principal, at place) error {
		_, err := e.v.SetTOTP(e.ctx, p, "api", at.item.ID, "JBSWY3DPEHPK3PXQ", 0)
		return err
	}},
	{"delete passkey", ModeEdit, func(e *env, p store.Principal, at place) error {
		_, err := e.v.DeletePasskey(e.ctx, p, "api", at.item.ID, at.passkey)
		return err
	}},
	{"trash", ModeEdit, func(e *env, p store.Principal, at place) error {
		it, err := e.v.Trash(e.ctx, p, "api", at.item.ID)
		if err == nil && it.DeletedBy != p.Name() {
			return errors.New("not trashed by the agent")
		}
		return err
	}},
	{"list the trash", ModeEdit, func(e *env, p store.Principal, at place) error {
		list, err := e.v.List(p, Filter{Collection: at.coll.ID, Trash: true})
		if err == nil && len(list) != 1 {
			return ErrNotFound
		}
		return err
	}},
	{"restore", ModeEdit, func(e *env, p store.Principal, at place) error {
		_, err := e.v.Restore(e.ctx, p, "api", at.trashed.ID)
		return err
	}},
	{"bulk trash", ModeEdit, func(e *env, p store.Principal, at place) error {
		rs, err := e.v.Bulk(e.ctx, p, "api", BulkInput{Action: BulkTrash, IDs: []string{at.item.ID}})
		if err != nil {
			return err
		}
		return rs[0].Err
	}},
	{"clone", ModeEdit, func(e *env, p store.Principal, at place) error {
		_, err := e.v.Clone(e.ctx, p, "api", at.item.ID, CloneInput{CollectionIDs: &[]string{at.coll.ID}})
		return err
	}},
	{"attach", ModeEdit, func(e *env, p store.Principal, at place) error {
		_, err := e.v.AddAttachment(e.ctx, p, "api", at.item.ID, "a.txt", 1, strings.NewReader("a"))
		return err
	}},
	{"delete attachment", ModeEdit, func(e *env, p store.Principal, at place) error {
		return e.v.DeleteAttachment(e.ctx, p, "api", at.item.ID, at.attachment.ID)
	}},
	{"preview an import", ModeEdit, func(e *env, p store.Principal, at place) error {
		_, err := e.v.Import(e.ctx, p, "api", ImportInput{Format: "bitwarden_json", Content: plan, CollectionID: at.coll.ID}, true)
		return err
	}},
	{"import", ModeEdit, func(e *env, p store.Principal, at place) error {
		out, err := e.v.Import(e.ctx, p, "api", ImportInput{Format: "bitwarden_json", Content: plan, CollectionID: at.coll.ID}, false)
		if err == nil && out.Imported != 1 {
			return errors.New("not imported")
		}
		return err
	}},
	{"purge", ModeManage, func(e *env, p store.Principal, at place) error { return e.v.Purge(e.ctx, p, "api", at.trashed.ID) }},
	{"rename the collection", ModeManage, func(e *env, p store.Principal, at place) error {
		_, err := e.v.UpdateCollection(e.ctx, p, "api", at.coll.ID, CollectionInput{Name: s("Renamed"), Revision: at.coll.Revision})
		return err
	}},
	{"members", ModeManage, func(e *env, p store.Principal, at place) error {
		ms := append(slices.Clone(at.coll.Members), Member{Kind: MemberPerson, Name: "carol", Permission: PermView})
		_, err := e.v.UpdateCollection(e.ctx, p, "api", at.coll.ID, CollectionInput{Members: &ms, Revision: at.coll.Revision})
		return err
	}},
	{"delete the collection", ModeManage, func(e *env, p store.Principal, at place) error {
		err := e.v.DeleteCollection(e.ctx, p, "api", at.coll.ID)
		if errors.Is(err, ErrNotEmpty) { // past the check of who asks
			return nil
		}
		return err
	}},
	{"grant", ModeManage, func(e *env, p store.Principal, at place) error {
		_, err := e.v.CreateGrant(e.ctx, p, "api", GrantInput{Agent: "duty-agent", ItemID: at.item.ID, Mode: ModeUse, Until: e.clock().Add(time.Hour)})
		return err
	}},
	{"revoke", ModeManage, func(e *env, p store.Principal, at place) error {
		gs, err := e.v.Grants(e.alice, GrantFilter{Collection: at.coll.ID, Agent: "duty-agent"})
		if err != nil || len(gs) != 1 {
			return errors.New("no grant to end")
		}
		return e.v.RevokeGrant(e.ctx, p, "api", gs[0].ID)
	}},
}

// makePlace makes a collection that bob is in with perm, with one login in use and one in the trash, and
// duty-agent's grant on it.
func (e *env) makePlace(perm string) place {
	e.t.Helper()
	at := place{coll: e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: perm})}
	if !e.v.recent(e.alice) {
		e.fresh(e.alice)
	}
	it := e.login(e.alice, "Database", at.coll.ID)
	if _, err := e.v.SetPassword(e.ctx, e.alice, "console", it.ID, "Correct-Horse-10", 0); err != nil {
		e.t.Fatal(err)
	}
	made, _ := e.passkeyFor(e.alice, it.ID)
	at.passkey = made.Credential.ID
	at.attachment = e.attach(e.alice, it.ID, "codes.txt", []byte("recovery codes"))
	at.trashed = e.login(e.alice, "Old", at.coll.ID)
	if _, err := e.v.Trash(e.ctx, e.alice, "console", at.trashed.ID); err != nil {
		e.t.Fatal(err)
	}
	var err error
	if at.item, err = e.v.Get(e.alice, it.ID); err != nil {
		e.t.Fatal(err)
	}
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{CollectionID: at.coll.ID})
	return at
}

// setMember makes members those of at's collection.
func (e *env) setMember(at *place, members ...Member) {
	e.t.Helper()
	members = append([]Member{}, members...)
	c, err := e.v.UpdateCollection(e.ctx, e.alice, "console", at.coll.ID, CollectionInput{Revision: at.coll.Revision, Members: &members})
	if err != nil {
		e.t.Fatal(err)
	}
	at.coll = c
}

// Every operation on a collection takes the mode it says: an agent with it succeeds, one with the mode
// below is refused, and so is one whose owner may only do less, whatever its grant says.
func TestAgentModesInACollection(t *testing.T) {
	for _, op := range inCollection {
		t.Run(op.name, func(t *testing.T) {
			e := newEnv(t)
			bot := e.bot("bob-bot", "bob", "operator")
			e.makePlace(PermManage) // bob's too, and not the agent's: what the agent lists and counts leaves it out
			least := slices.Index(Modes, op.mode)
			// what is refused changes nothing, so those run on one place, before what succeeds on it
			at := e.makePlace(PermManage)
			try := func(what string, grant, perm int, allowed bool) {
				t.Helper()
				if perm < 0 {
					e.setMember(&at)
				} else {
					e.setMember(&at, Member{Kind: MemberPerson, Name: "bob", Permission: Permissions[perm]})
				}
				for _, g := range e.grantsOf("bob-bot") {
					if err := e.v.RevokeGrant(e.ctx, e.alice, "console", g.ID); err != nil {
						t.Fatal(err)
					}
				}
				if grant >= 0 {
					// a grant is given while bob may do as much, and measured against what he may do now
					now := at.coll.Members
					e.setMember(&at, Member{Kind: MemberPerson, Name: "bob", Permission: PermManage})
					e.give(e.alice, "bob-bot", Modes[grant], GrantInput{CollectionID: at.coll.ID})
					e.setMember(&at, now...)
				}
				if err := op.run(e, bot, at); allowed && err != nil || !allowed && !refused(err) {
					t.Errorf("an agent %s: %v", what, err)
				}
			}
			try("with the mode below", least-1, 3, false)
			try("whose owner may do less", 3, least-1, false)
			if least > 0 {
				try("whose owner is no member", 3, -1, false)
			}
			try("with the mode", least, 3, true)
			if op.mode != ModeManage {
				at = e.makePlace(PermManage)
				try("with a stronger mode, capped at its owner's", 3, least, true)
			}
		})
	}
}

func (e *env) grantsOf(agent string) []GrantView {
	e.t.Helper()
	gs, err := e.v.Grants(e.alice, GrantFilter{Agent: agent})
	if err != nil {
		e.t.Fatal(err)
	}
	return gs
}

// sealed is a Send called name, encrypted by whoever makes it: Beacon does not look inside.
func sealed(name string) SendInput {
	return SendInput{Name: s(name), Ciphertext: s(strings.Repeat("A", 40)), IV: s(strings.Repeat("A", 16))}
}

// inVault are the operations in a personal vault, with the least mode each needs.
var inVault = []struct {
	name, mode string
	run        func(*env, store.Principal, Item, Folder) error
}{
	{"list", ModeUse, func(e *env, p store.Principal, it Item, f Folder) error {
		list, err := e.v.List(p, Filter{Collection: "personal"})
		if err == nil && !slices.ContainsFunc(list, func(x Item) bool { return x.ID == it.ID && x.FolderID == f.ID && x.Owner == p.User }) {
			return ErrNotFound
		}
		return err
	}},
	{"folders", ModeUse, func(e *env, p store.Principal, _ Item, _ Folder) error { _, err := e.v.Folders(p); return err }},
	{"reveal", ModeRead, func(e *env, p store.Principal, it Item, _ Folder) error {
		_, err := e.v.Reveal(e.ctx, p, "api", it.ID, RevealInput{Reason: "rotate"})
		return err
	}},
	{"export", ModeRead, func(e *env, p store.Principal, it Item, _ Folder) error {
		out, err := e.v.Export(e.ctx, p, "api", ExportInput{Format: ExportJSON})
		if err == nil && (!strings.Contains(out.Content, uuidOf(it.ID)) || !strings.Contains(out.Content, "Correct-Horse-9")) {
			return errors.New("the export lacks the item")
		}
		return err
	}},
	{"create", ModeEdit, func(e *env, p store.Principal, _ Item, f Folder) error {
		it, err := e.v.CreateItem(e.ctx, p, "api", ItemInput{Type: TypeNote, Name: s("Made"), FolderID: &f.ID, Content: Content{Notes: s("n")}})
		if err == nil && (it.Owner != p.User || it.CreatedBy != p.Name() || it.FolderID != f.ID) {
			return errors.New("not its owner's item, by the agent, in the folder")
		}
		return err
	}},
	{"save a login", ModeEdit, func(e *env, p store.Principal, _ Item, _ Folder) error {
		_, err := e.v.SaveLogin(e.ctx, p, "api", LoginInput{URI: "https://example.com", Username: "u", Password: "Saved-Pass-1"})
		return err
	}},
	{"update", ModeEdit, func(e *env, p store.Principal, it Item, _ Folder) error {
		_, err := e.v.UpdateItem(e.ctx, p, "api", it.ID, ItemInput{Revision: it.Revision, Name: s("Renamed")})
		return err
	}},
	{"trash", ModeEdit, func(e *env, p store.Principal, it Item, _ Folder) error {
		_, err := e.v.Trash(e.ctx, p, "api", it.ID)
		return err
	}},
	{"clone", ModeEdit, func(e *env, p store.Principal, it Item, f Folder) error {
		c, err := e.v.Clone(e.ctx, p, "api", it.ID, CloneInput{})
		if err == nil && (c.Owner != p.User || c.FolderID != f.ID) {
			return errors.New("not beside the original")
		}
		return err
	}},
	{"archive", ModeEdit, func(e *env, p store.Principal, it Item, _ Folder) error {
		c, err := e.v.UpdateItem(e.ctx, p, "api", it.ID, ItemInput{Archived: b(true)})
		if err == nil && c.ArchivedAt.IsZero() {
			return errors.New("not archived")
		}
		return err
	}},
	{"take out of the folder", ModeEdit, func(e *env, p store.Principal, it Item, _ Folder) error {
		rs, err := e.v.Bulk(e.ctx, p, "api", BulkInput{Action: BulkFolder, IDs: []string{it.ID}, FolderID: s("")})
		if err != nil {
			return err
		}
		return rs[0].Err
	}},
	{"make a folder", ModeEdit, func(e *env, p store.Principal, _ Item, _ Folder) error {
		_, err := e.v.CreateFolder(e.ctx, p, "api", "Made")
		return err
	}},
	{"rename a folder", ModeEdit, func(e *env, p store.Principal, _ Item, f Folder) error {
		_, err := e.v.RenameFolder(e.ctx, p, "api", f.ID, "Renamed")
		return err
	}},
	{"delete a folder", ModeEdit, func(e *env, p store.Principal, _ Item, f Folder) error {
		return e.v.DeleteFolder(e.ctx, p, "api", f.ID)
	}},
	{"import", ModeEdit, func(e *env, p store.Principal, _ Item, _ Folder) error {
		file := `{"items":[{"type":1,"name":"Imported","folderId":"f1","favorite":true,"login":{"username":"u","password":"Imported-Pass-1"}}],"folders":[{"id":"f1","name":"From the file"}]}`
		out, err := e.v.Import(e.ctx, p, "api", ImportInput{Format: "bitwarden_json", Content: file}, false)
		if err == nil && (out.Imported != 1 || len(out.Folders) != 1) {
			return errors.New("not imported with its folder")
		}
		return err
	}},
	{"list the Sends", ModeRead, func(e *env, p store.Principal, _ Item, _ Folder) error {
		made, err := e.v.CreateSend(e.ctx, e.bob, "console", sealed("Listed"))
		if err != nil {
			return errors.New("bob makes no Send")
		}
		list, err := e.v.Sends(p)
		if err == nil && !slices.ContainsFunc(list, func(x Send) bool { return x.ID == made.ID }) {
			return errors.New("not its owner's")
		}
		return err
	}},
	{"make a Send", ModeEdit, func(e *env, p store.Principal, _ Item, _ Folder) error {
		made, err := e.v.CreateSend(e.ctx, p, "api", sealed("Made"))
		if err != nil {
			return err
		}
		if list, _ := e.v.Sends(e.bob); p.User == "bob" && !slices.ContainsFunc(list, func(x Send) bool { return x.ID == made.ID }) {
			return errors.New("not its owner's")
		}
		return nil
	}},
	{"change and end a Send", ModeEdit, func(e *env, p store.Principal, _ Item, _ Folder) error {
		made, err := e.v.CreateSend(e.ctx, e.bob, "console", sealed("Changed"))
		if err != nil {
			return errors.New("bob makes no Send")
		}
		if _, err := e.v.UpdateSend(e.ctx, p, "api", made.ID, SendInput{Revision: made.Revision, Disabled: b(true)}); err != nil {
			if ended := e.v.DeleteSend(e.ctx, p, "api", made.ID); ended == nil {
				return errors.New("ended by one who may not change it")
			}
			return err
		}
		return e.v.DeleteSend(e.ctx, p, "api", made.ID)
	}},
	{"send a file", ModeEdit, func(e *env, p store.Principal, _ Item, _ Folder) error {
		in, blob := sealed("File"), "0123456789ab and the ciphertext with its tag"
		in.Type, in.FileSize = SendFile, new(int64)
		*in.FileSize = int64(len(blob))
		made, err := e.v.CreateSend(e.ctx, e.bob, "console", in)
		if err != nil {
			return errors.New("bob makes no Send")
		}
		_, err = e.v.UploadSendFile(e.ctx, p, "api", made.ID, int64(len(blob)), strings.NewReader(blob))
		return err
	}},
	{"purge", ModeManage, func(e *env, p store.Principal, it Item, _ Folder) error {
		if _, err := e.v.Trash(e.ctx, e.bob, "console", it.ID); err != nil {
			return err
		}
		return e.v.Purge(e.ctx, p, "api", it.ID)
	}},
	{"grant the vault", ModeManage, func(e *env, p store.Principal, _ Item, _ Folder) error {
		_, err := e.v.CreateGrant(e.ctx, p, "api", GrantInput{Agent: "bob-bot-2", Personal: true, Mode: ModeRead, Until: e.clock().Add(time.Hour)})
		return err
	}},
	{"grant an item", ModeManage, func(e *env, p store.Principal, it Item, _ Folder) error {
		_, err := e.v.CreateGrant(e.ctx, p, "api", GrantInput{Agent: "bob-bot-2", ItemID: it.ID, Mode: ModeManage, Until: e.clock().Add(time.Hour)})
		return err
	}},
}

// The same in the owner's personal vault. A grant on a personal vault opens that of the agent's owner and
// nobody else's, and nothing when its owner's account is disabled.
func TestAgentModesInAPersonalVault(t *testing.T) {
	e := newEnv(t)
	bot := e.bot("bob-bot", "bob", "operator")
	e.bot("bob-bot-2", "bob", "operator")
	carols := e.bot("carol-bot", "carol", "readonly")
	hers := e.login(e.carol, "Carol's own")
	e.give(e.carol, "carol-bot", ModeManage, GrantInput{Personal: true})
	for _, op := range inVault {
		least := slices.Index(Modes, op.mode)
		for _, c := range []struct {
			what    string
			grant   int
			by      store.Principal
			allowed bool
		}{
			{"with the mode", least, bot, true},
			{"with the mode below", least - 1, bot, false},
			{"of someone else, who gave it their own vault", -1, carols, false},
		} {
			f, err := e.v.CreateFolder(e.ctx, e.bob, "console", "Work")
			if err != nil {
				t.Fatal(err)
			}
			it := e.login(e.bob, "Mail")
			if it, err = e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{FolderID: &f.ID}); err != nil {
				t.Fatal(err)
			}
			if c.grant >= 0 {
				e.give(e.bob, "bob-bot", Modes[c.grant], GrantInput{Personal: true})
			}
			// what carol's agent makes without naming an item goes to carol's vault: it reaches nothing of bob's
			before, _ := e.v.List(e.bob, Filter{})
			err = op.run(e, c.by, it, f)
			if c.by.User == "carol" {
				after, _ := e.v.List(e.bob, Filter{})
				if op.name != "purge" && !sameItems(before, after) {
					t.Errorf("%s by carol's agent changed bob's vault", op.name)
				}
			} else if c.allowed && err != nil || !c.allowed && !refused(err) {
				t.Errorf("%s by an agent %s: %v", op.name, c.what, err)
			}
			if gs, err := e.v.Grants(e.bob, GrantFilter{Personal: true}); err != nil {
				t.Fatal(err)
			} else {
				for _, g := range gs {
					if err := e.v.RevokeGrant(e.ctx, e.bob, "console", g.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		e.advance(11 * time.Minute)
	}

	// bob's agent manages bob's vault, and reaches nothing of carol's nor of alice's
	e.give(e.bob, "bob-bot", ModeManage, GrantInput{Personal: true})
	mine := e.login(e.bob, "Kept")
	for name, id := range map[string]string{"carol": hers.ID, "alice": e.login(e.alice, "Alice's own").ID} {
		_, err := e.v.Reveal(e.ctx, bot, "api", id, RevealInput{Reason: "x"})
		want(t, err, ErrNotFound, "a read of an item of "+name)
		_, err = e.v.Trash(e.ctx, bot, "api", id)
		want(t, err, ErrNotFound, "trashing an item of "+name)
	}
	if out, err := e.v.Export(e.ctx, bot, "api", ExportInput{Format: ExportJSON}); err != nil || strings.Contains(out.Content, uuidOf(hers.ID)) {
		t.Fatalf("an export of bob's vault: %v", err)
	}

	// bob's account is disabled: his agent's grant gives nothing, and works again with him
	setDisabled := func(off bool) {
		t.Helper()
		if _, err := e.db.UpdateAccount("bob", func(a *store.Account) error { a.Disabled = off; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	setDisabled(true)
	_, err := e.v.List(bot, Filter{})
	want(t, err, ErrDenied, "a list for a disabled person's agent")
	_, err = e.v.CreateItem(e.ctx, bot, "api", ItemInput{Type: TypeNote, Name: s("x")})
	want(t, err, ErrDenied, "a new item for a disabled person's agent")
	_, err = e.v.Reveal(e.ctx, bot, "api", mine.ID, RevealInput{Reason: "x"})
	want(t, err, ErrDenied, "a read for a disabled person's agent")
	setDisabled(false)
	if list, err := e.v.List(bot, Filter{Collection: "personal"}); err != nil || len(list) == 0 {
		t.Fatalf("with bob back: %d %v", len(list), err)
	}
}

func sameItems(a, b []Item) bool {
	return slices.EqualFunc(a, b, func(x, y Item) bool { return x.ID == y.ID && x.Revision == y.Revision && x.FolderID == y.FolderID })
}

// An agent that may edit one collection writes nowhere else, and carries nothing out of it.
func TestAgentStaysWhereItsGrantIs(t *testing.T) {
	e := newEnv(t)
	a, other := e.collection("A"), e.collection("B")
	inA, inB := e.login(e.alice, "In A", a.ID), e.login(e.alice, "In B", other.ID)
	both := e.login(e.alice, "In both", a.ID, other.ID)
	own := e.login(e.alice, "Alice's own")
	e.give(e.alice, "duty-agent", ModeEdit, GrantInput{CollectionID: a.ID})
	create := func(ids *[]string) error {
		_, err := e.v.CreateItem(e.ctx, e.agent, "api", ItemInput{Type: TypeNote, Name: s("x"), CollectionIDs: ids, Content: Content{Notes: s("n")}})
		return err
	}
	move := func(it Item, ids ...string) error {
		_, err := e.v.UpdateItem(e.ctx, e.agent, "api", it.ID, ItemInput{Revision: it.Revision, CollectionIDs: &ids})
		return err
	}
	for what, err := range map[string]error{
		"an item in B":              create(&[]string{other.ID}),
		"an item in A and B":        create(&[]string{a.ID, other.ID}),
		"an item in alice's vault":  create(nil),
		"an item with an empty set": create(&[]string{}),
		"moving an item to B":       move(inA, other.ID),
		"sharing an item with B":    move(inA, a.ID, other.ID),
		"taking an item out of B":   move(both, a.ID),
		"sharing alice's own":       move(own, a.ID),
		"taking B's item to A":      move(inB, a.ID),
	} {
		if !refused(err) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for what, in := range map[string]CloneInput{"alice's vault": {}, "B": {CollectionIDs: &[]string{other.ID}}} {
		_, err := e.v.Clone(e.ctx, e.agent, "api", inA.ID, in)
		want(t, err, ErrDenied, "a clone into "+what)
	}
	for what, in := range map[string]ImportInput{"alice's vault": {}, "B": {CollectionID: other.ID}} {
		in.Format, in.Content = "bitwarden_json", plan
		_, err := e.v.Import(e.ctx, e.agent, "api", in, false)
		want(t, err, ErrDenied, "an import into "+what)
	}
	rs, err := e.v.Bulk(e.ctx, e.agent, "api", BulkInput{Action: BulkCollections, IDs: []string{inA.ID, inB.ID, own.ID, both.ID}, AddCollectionIDs: []string{a.ID}, RemoveCollectionIDs: []string{other.ID}})
	if err != nil || rs[0].Err != nil || !refused(rs[1].Err) || !refused(rs[2].Err) || !refused(rs[3].Err) {
		t.Fatalf("regrouping: %+v %v", rs, err)
	}

	// the marks are alice's: her folders, favourites and archive take her vault
	f, err := e.v.CreateFolder(e.ctx, e.alice, "console", "Work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.UpdateItem(e.ctx, e.alice, "console", inA.ID, ItemInput{FolderID: &f.ID, Favourite: b(true)}); err != nil {
		t.Fatal(err)
	}
	if it, err := e.v.Get(e.agent, inA.ID); err != nil || it.FolderID != "" || it.Favourite {
		t.Fatalf("the agent sees alice's marks: %+v %v", it, err)
	}
	for what, in := range map[string]ItemInput{"a folder": {FolderID: s("")}, "the archive": {Archived: b(true)}, "a favourite": {Favourite: b(false)}} {
		_, err := e.v.UpdateItem(e.ctx, e.agent, "api", inA.ID, in)
		want(t, err, ErrDenied, what+" without a grant on alice's vault")
	}
	c, err := e.v.Clone(e.ctx, e.agent, "api", inA.ID, CloneInput{CollectionIDs: &[]string{a.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if it, _ := e.v.Get(e.alice, c.ID); it.FolderID != "" {
		t.Fatal("an agent's clone was filed in alice's folder")
	}
	// what it imports makes no folder of alice's either
	file := `{"items":[{"type":1,"name":"Imported","folderId":"f1","favorite":true,"login":{"username":"u","password":"Imported-Pass-1"}}],"folders":[{"id":"f1","name":"From the file"}]}`
	if out, err := e.v.Import(e.ctx, e.agent, "api", ImportInput{Format: "bitwarden_json", Content: file, CollectionID: a.ID}, false); err != nil || out.Imported != 1 || len(out.Folders) != 0 {
		t.Fatalf("an import into A: %+v %v", out, err)
	}
	if fs, _ := e.v.Folders(e.alice); len(fs) != 1 {
		t.Fatalf("alice's folders: %+v", fs)
	}
	if favourites, _ := e.v.List(e.alice, Filter{Favourite: true}); len(favourites) != 1 {
		t.Fatalf("alice's favourites: %+v", favourites)
	}

	// with her vault: folders and the archive, and a favourite stays hers to choose
	e.give(e.alice, "duty-agent", ModeEdit, GrantInput{Personal: true})
	if it, err := e.v.UpdateItem(e.ctx, e.agent, "api", inA.ID, ItemInput{FolderID: s(""), Favourite: b(true)}); err != nil || it.FolderID != "" || !it.Favourite {
		t.Fatalf("filing for alice: %+v %v", it, err)
	}
	_, err = e.v.UpdateItem(e.ctx, e.agent, "api", inA.ID, ItemInput{Favourite: b(false)})
	want(t, err, store.ErrPersonOnly, "changing alice's favourites")
}

// An agent that may only use an item learns its secret nowhere.
func TestUseGrantTellsNoSecret(t *testing.T) {
	e := newEnv(t)
	ops, mine := e.collection("Ops"), e.collection("Mine")
	secret := e.login(e.alice, "Database", ops.ID)
	file := e.attach(e.alice, secret.ID, "codes.txt", []byte("recovery"))
	readable := e.login(e.alice, "Readable", mine.ID)
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{CollectionID: ops.ID})
	e.give(e.alice, "duty-agent", ModeEdit, GrantInput{CollectionID: mine.ID})
	e.give(e.alice, "duty-agent", ModeEdit, GrantInput{Personal: true})

	var seen []any
	keep := func(v any, err error) error {
		if err == nil {
			seen = append(seen, v)
		}
		return err
	}
	it, err := e.v.Get(e.agent, secret.ID)
	if keep(it, err) != nil || it.Summary.HasTOTP || it.Permission != PermViewWithoutSecrets {
		t.Fatalf("the item: %+v %v", it, err)
	}
	list, err := e.v.List(e.agent, Filter{Collection: ops.ID})
	if keep(list, err) != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	hist, err := e.v.History(e.agent, secret.ID, 100)
	if keep(hist, err) != nil {
		t.Fatal(err)
	}
	// its clone, where the agent may read everything, has no secret in it
	cl, err := e.v.Clone(e.ctx, e.agent, "api", secret.ID, CloneInput{CollectionIDs: &[]string{mine.ID}})
	if err != nil {
		t.Fatal(err)
	}
	read, err := e.v.Reveal(e.ctx, e.agent, "api", cl.ID, RevealInput{Reason: "look"})
	if keep(read, err) != nil || read.Login == nil || str(read.Login.Password) != "" || str(read.Login.TOTP) != "" {
		t.Fatalf("the clone: %+v %v", read.Login, err)
	}
	// a change of the item is refused, and so is moving it to where the agent reads
	_, err = e.v.UpdateItem(e.ctx, e.agent, "api", secret.ID, ItemInput{Revision: secret.Revision, CollectionIDs: &[]string{mine.ID}})
	want(t, err, ErrDenied, "moving it")
	_, err = e.v.UpdateItem(e.ctx, e.agent, "api", secret.ID, ItemInput{Revision: secret.Revision, Reprompt: b(false)})
	want(t, err, ErrDenied, "changing it")
	_, err = e.v.SetPassword(e.ctx, e.agent, "api", secret.ID, "x", 0)
	want(t, err, ErrDenied, "its password")
	_, err = e.v.Reveal(e.ctx, e.agent, "api", secret.ID, RevealInput{Reason: "look"})
	want(t, err, ErrUseOnly, "a reveal")
	_, err = e.v.ItemTOTP(e.ctx, e.agent, "api", secret.ID, "")
	want(t, err, ErrUseOnly, "its code")
	_, err = e.v.ComparePassword(e.agent, secret.ID, "Correct-Horse-9")
	want(t, err, ErrUseOnly, "a comparison")
	_, err = e.download(e.agent, secret.ID, file.ID, "")
	want(t, err, ErrUseOnly, "its attachment")
	_, err = e.v.Export(e.ctx, e.agent, "api", ExportInput{Format: ExportJSON, CollectionID: ops.ID})
	want(t, err, ErrDenied, "an export of its collection")
	_, err = e.v.Export(e.ctx, e.agent, "api", ExportInput{Format: ExportJSON, Organization: true})
	want(t, err, ErrDenied, "an export of the organisation")
	// a report is on what the agent may read: not on this one, though its password is the readable one's
	r, err := e.v.Reports(e.ctx, e.agent, "api", ReportInput{})
	if keep(r, err) != nil || r.Checked != 1 || len(r.Reused) != 0 {
		t.Fatalf("the reports: %+v %v", r, err)
	}
	raw, _ := json.Marshal([]any{seen})
	for _, leak := range []string{"Correct-Horse-9", "JBSWY3DPEHPK3PXP"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("%s is among the answers", leak)
		}
	}
	// where it may read, an item in both places is exported once and without the others
	if _, err := e.v.UpdateItem(e.ctx, e.alice, "console", readable.ID, ItemInput{Revision: readable.Revision, CollectionIDs: &[]string{mine.ID, ops.ID}}); err != nil {
		t.Fatal(err)
	}
	out, err := e.v.Export(e.ctx, e.agent, "api", ExportInput{Format: ExportJSON, CollectionID: mine.ID})
	if err != nil || out.Items != 2 || strings.Contains(out.Content, uuidOf(secret.ID)) {
		t.Fatalf("an export of Mine: %+v %v", out, err)
	}
}

// A collection's export takes the owner's leave to export it, a passkey's private key never goes to an
// agent, and an agent's export is told in the chat.
func TestAgentExport(t *testing.T) {
	e := newEnv(t)
	chat := &recordingBot{}
	e.v.UpdateSettings(nil, false, "en", chat)
	bot := e.bot("bob-bot", "bob", "operator")
	c := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	it := e.login(e.alice, "Database", c.ID)
	e.fresh(e.alice)
	e.passkeyFor(e.alice, it.ID)
	e.give(e.alice, "bob-bot", ModeRead, GrantInput{CollectionID: c.ID})
	_, err := e.v.Export(e.ctx, bot, "api", ExportInput{Format: ExportJSON, CollectionID: c.ID})
	want(t, err, ErrDenied, "an export bob may not make")
	cur, _ := e.v.Collection(e.alice, c.ID)
	if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", c.ID, CollectionInput{Revision: cur.Revision, Members: &[]Member{{Kind: MemberPerson, Name: "bob", Permission: PermManage}}}); err != nil {
		t.Fatal(err)
	}
	out, err := e.v.Export(e.ctx, bot, "api", ExportInput{Format: ExportEncryptedJSON, CollectionID: c.ID, ExportPassword: "a long password"})
	if err != nil || out.Items != 1 || out.PasskeysLeftOut != 1 {
		t.Fatalf("the agent's export: %+v %v", out, err)
	}
	if !slices.ContainsFunc(chat.lines(), func(l string) bool {
		return l == "bob / bob-bot exported vault collection Ops (1 item) via api"
	}) {
		t.Errorf("the chat: %q", chat.lines())
	}
	hers, err := e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportEncryptedJSON, CollectionID: c.ID, ExportPassword: "a long password", Password: "password-of-alice"})
	if err != nil || hers.PasskeysLeftOut != 0 {
		t.Fatalf("a person's: %+v %v", hers, err)
	}
	_, err = e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportJSON, CollectionID: c.ID})
	want(t, err, ErrPassword, "a person's without their password")
}

// An agent that manages gives no more than it holds: not for longer, not to itself, not to an agent whose
// owner could not do as much, and never a personal vault but its owner's, to its owner's agents.
func TestAgentGivesNoMoreThanItHolds(t *testing.T) {
	e := newEnv(t)
	bot, second := e.bot("bob-bot", "bob", "operator"), e.bot("bob-second", "bob", "operator")
	e.bot("carol-bot", "carol", "readonly")
	c := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermManage}, Member{Kind: MemberPerson, Name: "carol", Permission: PermView})
	elsewhere := e.collection("Finance")
	it := e.login(e.alice, "Database", c.ID)
	hidden := e.login(e.alice, "Ledger", elsewhere.ID)
	until := e.clock().Add(24 * time.Hour)
	try := func(p store.Principal, in GrantInput) error {
		if in.Until.IsZero() {
			in.Until = until
		}
		_, err := e.v.CreateGrant(e.ctx, p, "api", in)
		return err
	}
	for _, mode := range []string{ModeUse, ModeRead, ModeEdit} {
		e.give(e.alice, "bob-bot", mode, GrantInput{CollectionID: c.ID, Until: until})
		want(t, try(bot, GrantInput{Agent: "bob-second", CollectionID: c.ID, Mode: ModeUse}), ErrDenied, "a grant by an agent with "+mode)
	}
	mine := e.give(e.alice, "bob-bot", ModeManage, GrantInput{CollectionID: c.ID, Until: until})

	want(t, try(bot, GrantInput{Agent: "bob-bot", CollectionID: c.ID, Mode: ModeManage}), ErrDenied, "a grant to itself")
	want(t, try(bot, GrantInput{Agent: "bob-bot", ItemID: it.ID, Mode: ModeUse}), ErrDenied, "a grant to itself on an item")
	want(t, try(bot, GrantInput{Agent: "bob-second", CollectionID: c.ID, Mode: ModeUse, Until: until.Add(time.Hour)}), ErrInput, "a grant beyond its own end")
	want(t, try(bot, GrantInput{Agent: "bob-second", ItemID: it.ID, Mode: ModeUse, Until: until.Add(time.Hour)}), ErrInput, "a grant on an item beyond its own end")
	want(t, try(bot, GrantInput{Agent: "bob-second", CollectionID: elsewhere.ID, Mode: ModeUse}), ErrNotFound, "a grant elsewhere")
	want(t, try(bot, GrantInput{Agent: "bob-second", ItemID: hidden.ID, Mode: ModeUse}), ErrNotFound, "a grant on an item elsewhere")
	want(t, try(bot, GrantInput{Agent: "bob-second", Personal: true, Mode: ModeUse}), ErrDenied, "bob's vault, which it does not hold")
	want(t, try(bot, GrantInput{Agent: "carol-bot", CollectionID: c.ID, Mode: ModeEdit}), ErrInput, "more than the agent's owner may do")
	if err := try(bot, GrantInput{Agent: "carol-bot", CollectionID: c.ID, Mode: ModeRead}); err != nil {
		t.Fatalf("what carol may do: %v", err)
	}
	cur, _ := e.v.Collection(e.alice, c.ID)
	if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", c.ID, CollectionInput{Revision: cur.Revision, Members: &[]Member{{Kind: MemberPerson, Name: "bob", Permission: PermManage}}}); err != nil {
		t.Fatal(err)
	}
	want(t, try(bot, GrantInput{Agent: "carol-bot", CollectionID: c.ID, Mode: ModeUse}), ErrInput, "an agent whose owner does not see it")

	// what it gives is recorded as its own act for bob
	e.give(bot, "bob-second", ModeManage, GrantInput{CollectionID: c.ID, Until: until})
	if g := e.grantsOf("bob-second"); len(g) != 1 || g[0].CreatedBy != "bob / bob-bot" || g[0].Mode != ModeManage {
		t.Fatalf("the grant: %+v", g)
	}
	// each lists what is on what it manages, and may end the other's; neither prolongs itself through the other
	if gs, err := e.v.Grants(second, GrantFilter{Collection: c.ID}); err != nil || len(gs) != 3 {
		t.Fatalf("the grants: %+v %v", gs, err)
	}
	want(t, try(second, GrantInput{Agent: "bob-bot", CollectionID: c.ID, Mode: ModeManage, Until: until.Add(time.Minute)}), ErrInput, "a longer grant back")
	if err := e.v.RevokeGrant(e.ctx, second, "api", mine.ID); err != nil {
		t.Fatal(err)
	}
	want(t, try(bot, GrantInput{Agent: "bob-second", CollectionID: c.ID, Mode: ModeUse}), ErrNotFound, "a grant once its own has ended")

	// an agent without manage sees its own grant only, and cannot end it
	e.give(e.alice, "bob-bot", ModeEdit, GrantInput{CollectionID: c.ID, Until: until})
	gs, err := e.v.Grants(bot, GrantFilter{})
	if err != nil || len(gs) != 1 || gs[0].Agent != "bob-bot" {
		t.Fatalf("its own: %+v %v", gs, err)
	}
	want(t, e.v.RevokeGrant(e.ctx, bot, "api", gs[0].ID), ErrDenied, "ending its own grant")
	want(t, e.v.RevokeGrant(e.ctx, bot, "api", e.grantsOf("bob-second")[0].ID), ErrNotFound, "ending another's")

	// a personal vault: its person's agents alone, given by them or by their agent that manages it
	e.fresh(e.alice)
	e.fresh(e.bob)
	want(t, try(e.alice, GrantInput{Agent: "bob-bot", Personal: true, Mode: ModeUse}), ErrInput, "alice's vault for bob's agent")
	want(t, try(e.bob, GrantInput{Agent: "duty-agent", Personal: true, Mode: ModeUse}), ErrInput, "bob's vault for alice's agent")
	want(t, try(e.bob, GrantInput{Agent: "bob-bot", Personal: true, CollectionID: c.ID, Mode: ModeUse}), ErrInput, "two things at once")
	want(t, try(e.bob, GrantInput{Agent: "bob-bot", Mode: ModeUse}), ErrInput, "nothing")
	want(t, try(e.bob, GrantInput{Agent: "bob-bot", Personal: true, Mode: "own"}), ErrInput, "an unknown mode")
	e.give(e.bob, "bob-bot", ModeManage, GrantInput{Personal: true, Until: until})
	want(t, try(bot, GrantInput{Agent: "carol-bot", Personal: true, Mode: ModeUse}), ErrInput, "bob's vault for carol's agent, by bob's")
	want(t, try(bot, GrantInput{Agent: "bob-bot", Personal: true, Mode: ModeManage}), ErrDenied, "bob's vault to itself")
	e.give(bot, "bob-second", ModeEdit, GrantInput{Personal: true, Until: until})
	if _, err := e.v.CreateFolder(e.ctx, second, "api", "Made for bob"); err != nil {
		t.Fatal(err)
	}
	// nobody else sees or ends it, an owner included
	personal, err := e.v.Grants(e.bob, GrantFilter{Personal: true})
	if err != nil || len(personal) != 2 || !personal[0].Personal || personal[0].Owner != "bob" {
		t.Fatalf("bob's: %+v %v", personal, err)
	}
	if gs, _ := e.v.Grants(e.alice, GrantFilter{Agent: "bob-second"}); slices.ContainsFunc(gs, func(g GrantView) bool { return g.Personal }) {
		t.Fatalf("alice sees who bob let into his vault: %+v", gs)
	}
	want(t, e.v.RevokeGrant(e.ctx, e.alice, "console", personal[0].ID), ErrNotFound, "alice ending a grant on bob's vault")

	// a person needs a recent sign-in, an agent its credential
	e.advance(RecentWindow + time.Minute)
	want(t, try(e.bob, GrantInput{Agent: "bob-bot", Personal: true, Mode: ModeUse}), ErrReauth, "bob later")
	e.give(bot, "bob-second", ModeUse, GrantInput{Personal: true, Until: until})
}

// An agent whose owner loses their access stops at once, whatever its grants say.
func TestAgentStopsWithItsOwner(t *testing.T) {
	e := newEnv(t)
	bot := e.bot("bob-bot", "bob", "operator")
	c := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	it := e.login(e.alice, "Database", c.ID)
	e.give(e.alice, "bob-bot", ModeEdit, GrantInput{CollectionID: c.ID})
	write := func() error {
		cur, err := e.v.Get(e.alice, it.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.v.UpdateItem(e.ctx, bot, "api", it.ID, ItemInput{Revision: cur.Revision, Name: s("By the agent")})
		return err
	}
	set := func(ms ...Member) {
		t.Helper()
		cur, _ := e.v.Collection(e.alice, c.ID)
		if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", c.ID, CollectionInput{Revision: cur.Revision, Members: &ms}); err != nil {
			t.Fatal(err)
		}
	}
	if err := write(); err != nil {
		t.Fatal(err)
	}
	set(Member{Kind: MemberPerson, Name: "bob", Permission: PermView})
	want(t, write(), ErrDenied, "a write when bob may only view")
	if got, err := e.v.Get(bot, it.ID); err != nil || got.Grant.Mode != ModeRead || got.Permission != PermView {
		t.Fatalf("what the grant gives now: %+v %v", got.Grant, err)
	}
	set()
	want(t, write(), ErrNotFound, "a write when bob is no member")
	_, err := e.v.CreateItem(e.ctx, bot, "api", ItemInput{Type: TypeNote, Name: s("x"), CollectionIDs: &[]string{c.ID}})
	want(t, err, ErrDenied, "a new item when bob is no member")
	set(Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	if err := write(); err != nil {
		t.Fatalf("with bob back: %v", err)
	}
	e.advance(25 * time.Hour)
	want(t, write(), ErrNotFound, "a write after the grant's end")
}

// A grant's row counts only under the signed head: one written or changed behind Beacon's back gives
// nothing. A grant from before the new modes reads as it did.
func TestForgedGrantsGiveNothing(t *testing.T) {
	e := newEnv(t)
	c := e.collection("Ops")
	it := e.login(e.alice, "Database", c.ID)
	own := e.login(e.alice, "Alice's own")
	g := e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
	key := []byte(grantKey + g.ID)
	var row []byte
	_ = e.db.Storage().View(func(tx kvTx) error { row = slices.Clone(tx.Get(bucket, key)); return nil })
	if strings.Contains(string(row), "personal") {
		t.Fatalf("a grant on an item is stored as it was before personal vaults: %s", row)
	}
	var real Grant
	if err := json.Unmarshal(row, &real); err != nil {
		t.Fatal(err)
	}
	put := func(k []byte, v []byte) {
		if err := e.db.Storage().Update(func(tx kvTx) error { return tx.Put(bucket, k, v) }); err != nil {
			t.Fatal(err)
		}
	}
	reads := func(v *Service, what string) {
		t.Helper()
		for _, id := range []string{it.ID, own.ID} {
			if _, err := v.Reveal(e.ctx, e.agent, "api", id, RevealInput{Reason: "x"}); !refused(err) {
				t.Errorf("%s: %v", what, err)
			}
			if _, err := v.Trash(e.ctx, e.agent, "api", id); !refused(err) {
				t.Errorf("%s, trashing: %v", what, err)
			}
		}
	}
	for what, change := range map[string]func(*Grant){
		"a stronger mode":  func(g *Grant) { g.Mode = ModeManage },
		"a personal vault": func(g *Grant) { g.Item, g.Personal, g.Mode = "", true, ModeManage },
		"a collection":     func(g *Grant) { g.Item, g.Collection, g.Mode = "", c.ID, ModeEdit },
		"a later end":      func(g *Grant) { g.Until, g.Mode = g.Until.Add(time.Hour), ModeRead },
	} {
		forged := real
		change(&forged)
		b, _ := json.Marshal(forged)
		put(key, b)
		reads(e.v, what)
		reads(e.open(), what+", after a restart")
		if _, err := e.v.Use(e.ctx, e.agent, "api", it.ID, UseInput{}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: the row counts for something still: %v", what, err)
		}
		// and as a row of its own
		forged.ID = newID()
		b, _ = json.Marshal(forged)
		put([]byte(grantKey+forged.ID), b)
		put(key, row)
		reads(e.v, what+", as a row the head does not name")
	}
	if list, err := e.v.List(e.agent, Filter{}); err != nil || len(list) != 1 || list[0].Grant.Mode != ModeUse {
		t.Fatalf("the grant as it was: %+v %v", list, err)
	}
}

// Whoever administers the vault makes collections, manages every one and exports the organisation: an
// owner's agent with the owner preset, and an admin's, but nobody's personal vault without a grant.
func TestAgentsThatAdminister(t *testing.T) {
	e := newEnv(t)
	c := e.collection("Ops")
	it := e.login(e.alice, "Database", c.ID)
	own := e.login(e.alice, "Alice's own")
	admin := e.bot("alice-admin", "alice", store.PresetOwner)
	bobs := e.bot("bob-admin", "bob", store.PresetOwner)
	operator := e.bot("alice-operator", "alice", "operator")
	administers := func(p store.Principal) bool {
		t.Helper()
		now := p // as a request made now finds it
		if err := e.db.Storage().View(func(tx kvTx) error {
			var ok bool
			if now, _, ok = e.db.TeamPrincipal(tx, p); !ok {
				return errors.New("no such agent")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		made, err := e.v.CreateCollection(e.ctx, p, "api", CollectionInput{Name: s("Made")})
		_, orgErr := e.v.Export(e.ctx, p, "api", ExportInput{Format: ExportJSON, Organization: true})
		if err != nil {
			want(t, err, ErrDenied, "a collection by "+p.Name())
			want(t, orgErr, ErrDenied, "the organisation's export by "+p.Name())
			if e.v.Manages(now) {
				t.Errorf("%s manages the vault", p.Name())
			}
			return false
		}
		if made.CreatedBy != p.Name() || made.Permission != PermManage || orgErr != nil || !e.v.Manages(now) {
			t.Fatalf("%s: %+v %v", p.Name(), made, orgErr)
		}
		if err := e.v.DeleteCollection(e.ctx, p, "api", made.ID); err != nil {
			t.Fatal(err)
		}
		return true
	}
	if !administers(admin) {
		t.Error("an owner's agent with the owner preset does not administer")
	}
	for _, p := range []store.Principal{operator, bobs, e.agent} {
		if administers(p) {
			t.Errorf("%s administers", p.Name())
		}
	}
	e.v.SetAdmins([]string{"bob"})
	if !administers(bobs) {
		t.Error("an admin's agent with the owner preset does not administer")
	}
	bobsOther := e.bot("bob-operator", "bob", "operator")
	if administers(bobsOther) {
		t.Error("an admin's agent of another preset administers")
	}
	// signed in through OAuth, an admin's agent is not known to have been allowed as much
	if e.v.administers(store.Principal{User: "bob", Agent: "bob-admin", Preset: store.PresetOwner, Grant: "g1"}, nil) {
		t.Error("an admin's agent administers through an OAuth sign-in")
	}
	e.v.SetAdmins(nil)
	if administers(bobs) {
		t.Error("bob's agent administers once he does not")
	}

	// by its role it manages what is shared, with no grant and no end; a personal vault takes one
	got, err := e.v.Get(admin, it.ID)
	if err != nil || got.Permission != PermManage || got.Grant != nil {
		t.Fatalf("a shared item: %+v %v", got, err)
	}
	if _, err := e.v.CreateGrant(e.ctx, admin, "api", GrantInput{Agent: "duty-agent", CollectionID: c.ID, Mode: ModeEdit, Until: e.clock().Add(300 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.CreateGrant(e.ctx, admin, "api", GrantInput{Agent: "bob-operator", CollectionID: c.ID, Mode: ModeUse, Until: e.clock().Add(time.Hour)})
	want(t, err, ErrInput, "an agent whose owner is no member")
	_, err = e.v.Get(admin, own.ID)
	want(t, err, ErrNotFound, "its owner's personal item")
	_, err = e.v.CreateItem(e.ctx, admin, "api", ItemInput{Type: TypeNote, Name: s("x")})
	want(t, err, ErrDenied, "an item in its owner's vault")
	_, err = e.v.CreateGrant(e.ctx, admin, "api", GrantInput{Agent: "duty-agent", Personal: true, Mode: ModeUse, Until: e.clock().Add(time.Hour)})
	want(t, err, ErrDenied, "a grant on its owner's vault")

	// alice is an owner no more: neither is her agent
	if _, err := e.db.UpdateAccount("bob", func(a *store.Account) error { a.Role = "owner"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.UpdateAccount("alice", func(a *store.Account) error { a.Role = "operator"; return nil }); err != nil {
		t.Fatal(err)
	}
	if administers(admin) {
		t.Error("the agent administers once its owner does not")
	}
	_, err = e.v.Get(admin, it.ID)
	want(t, err, ErrNotFound, "a shared item then")
}

// What stays a person's own refuses an agent whatever it holds, saying that a person does it.
func TestPersonOnly(t *testing.T) {
	e := newEnv(t)
	admin := e.bot("alice-admin", "alice", store.PresetOwner)
	it := e.login(e.alice, "Database")
	e.give(e.alice, "alice-admin", ModeManage, GrantInput{Personal: true})
	id := strings.Repeat("0", 32)
	for what, call := range map[string]func() error{
		"verify":               func() error { _, err := e.v.Verify(admin, "x"); return err },
		"preferences":          func() error { _, err := e.v.Preferences(admin); return err },
		"changing preferences": func() error { _, err := e.v.SetPreferences(e.ctx, admin, "api", PreferencesInput{}); return err },
		"an email alias": func() error {
			_, err := e.v.GenerateFor(e.ctx, admin, "api", GeneratorInput{Type: "username", UsernameType: "forwarded", Forwarder: "addy_io"})
			return err
		},
		"the emergency contacts": func() error { _, err := e.v.EmergencyAccessList(admin); return err },
		"an emergency contact": func() error {
			_, err := e.v.InviteEmergencyContact(e.ctx, admin, "api", EmergencyInput{Grantee: "bob", Level: EmergencyView, WaitDays: 7})
			return err
		},
		"asking for a vault":        func() error { _, err := e.v.RequestEmergencyAccess(e.ctx, admin, "api", id); return err },
		"a vault seen in emergency": func() error { _, err := e.v.EmergencyItems(e.ctx, admin, "api", id); return err },
		"taking a vault over":       func() error { _, err := e.v.TakeOver(e.ctx, admin, "api", id, TakeoverInput{}); return err },
		"a passkey": func() error {
			_, err := e.v.CreatePasskey(e.ctx, admin, "api", PasskeyInput{ItemID: it.ID})
			return err
		},
		"signing with a passkey": func() error {
			_, err := e.v.SignPasskey(e.ctx, admin, "api", it.ID, "x", PasskeySignInput{})
			return err
		},
	} {
		err := call()
		if !errors.Is(err, store.ErrPersonOnly) || !errors.Is(err, ErrDenied) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// Every write of an agent's is recorded as its own, for its owner, without a secret, and what is shared is
// told in the chat. A reprompt item asks nothing more of an agent, whose credential is its proof.
func TestAgentWritesAreRecorded(t *testing.T) {
	e := newEnv(t)
	chat := &recordingBot{}
	e.v.UpdateSettings(nil, false, "en", chat)
	c := e.collection("Ops")
	e.give(e.alice, "duty-agent", ModeManage, GrantInput{CollectionID: c.ID})
	e.give(e.alice, "duty-agent", ModeManage, GrantInput{Personal: true})
	const secret = "Written-By-Agent-7"
	in := ItemInput{Type: TypeLogin, Name: s("Shop"), Reprompt: b(true), CollectionIDs: &[]string{c.ID}, Content: Content{Login: &Login{Username: s("shop"), Password: s(secret)}}}
	shared, err := e.v.CreateItem(e.ctx, e.agent, "mcp", in)
	if err != nil {
		t.Fatal(err)
	}
	in.Name, in.CollectionIDs = s("Private shop"), nil
	own, err := e.v.CreateItem(e.ctx, e.agent, "mcp", in)
	if err != nil || own.Owner != "alice" {
		t.Fatalf("%+v %v", own, err)
	}
	if got, err := e.v.Reveal(e.ctx, e.agent, "mcp", own.ID, RevealInput{Reason: "check"}); err != nil || str(got.Login.Password) != secret {
		t.Fatalf("an agent's read of a reprompt item: %v", err)
	}
	_, err = e.v.Reveal(e.ctx, e.alice, "console", own.ID, RevealInput{})
	want(t, err, ErrPassword, "alice's without her password")
	if _, err := e.v.UpdateItem(e.ctx, e.agent, "mcp", shared.ID, ItemInput{Revision: shared.Revision, Reprompt: b(false), Content: Content{Login: &Login{Password: s(secret + "b")}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.ItemTOTP(e.ctx, e.agent, "mcp", own.ID, ""); !errors.Is(err, ErrInput) {
		t.Fatalf("an item without a TOTP: %v", err)
	}
	for _, id := range []string{shared.ID, own.ID} {
		if _, err := e.v.Trash(e.ctx, e.agent, "mcp", id); err != nil {
			t.Fatal(err)
		}
		if err := e.v.Purge(e.ctx, e.agent, "mcp", id); err != nil {
			t.Fatal(err)
		}
	}
	entries := 0
	for _, a := range e.db.AuditLog(100) {
		if strings.Contains(a.Detail, "Written-By-Agent") {
			t.Errorf("%s holds the secret: %s", a.Action, a.Detail)
		}
		if a.Target != shared.ID && a.Target != own.ID || a.Actor == "alice" {
			continue
		}
		entries++
		if a.Actor != "alice / duty-agent" || a.Via != "mcp" {
			t.Errorf("%s by %s via %s", a.Action, a.Actor, a.Via)
		}
		if a.Target == own.ID && strings.Contains(a.Detail, "Private shop") {
			t.Errorf("%s names a personal item: %s", a.Action, a.Detail)
		}
	}
	if entries != 8 { // two made, one read, one changed, two trashed, two deleted for good
		t.Errorf("%d entries", entries)
	}
	lines := strings.Join(chat.lines(), "\n")
	for _, says := range []string{"alice gave agent duty-agent access to Ops until ", ": Manage", "access to a personal vault until",
		"alice / duty-agent created vault item Shop via mcp", "alice / duty-agent deleted vault item Shop for good via mcp"} {
		if !strings.Contains(lines, says) {
			t.Errorf("the chat lacks %q:\n%s", says, lines)
		}
	}
	if strings.Contains(lines, "Private shop") || strings.Contains(lines, "Written-By-Agent") {
		t.Errorf("the chat tells of a personal item or a secret:\n%s", lines)
	}

	// the limits are an agent's too
	it := e.login(e.alice, "Database", c.ID)
	e.advance(11 * time.Minute)
	for i := range 60 {
		if _, err := e.v.Reveal(e.ctx, e.agent, "mcp", it.ID, RevealInput{Reason: "loop"}); err != nil {
			t.Fatalf("reveal %d: %v", i, err)
		}
	}
	_, err = e.v.Reveal(e.ctx, e.agent, "mcp", it.ID, RevealInput{Reason: "loop"})
	want(t, err, ErrRateLimited, "the 61st reveal")
	// each of an agent's looks at a code is recorded
	for range 2 {
		if _, err := e.v.ItemTOTP(e.ctx, e.agent, "mcp", it.ID, ""); err != nil {
			t.Fatal(err)
		}
	}
	if looks := e.audited("vault.item.totp"); len(looks) != 2 {
		t.Errorf("%d looks recorded", len(looks))
	}
}

// Edit on one personal item changes it where it is: taking it out of its person's vault, which cannot be
// undone, needs edit on the vault. The person moves their own as before.
func TestAGrantOnAPersonalItemKeepsItInItsVault(t *testing.T) {
	e := newEnv(t)
	bot := e.bot("bob-bot", "bob", "operator")
	c := e.collection("Team", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit}, Member{Kind: MemberPerson, Name: "carol", Permission: PermView})
	e.give(e.alice, "bob-bot", ModeEdit, GrantInput{CollectionID: c.ID})
	share := func(p store.Principal, id string) error {
		t.Helper()
		cur, err := e.v.Get(e.bob, id)
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.v.UpdateItem(e.ctx, p, "api", id, ItemInput{Revision: cur.Revision, CollectionIDs: &[]string{c.ID}})
		return err
	}
	shareMany := func(p store.Principal, id string) error {
		t.Helper()
		rs, err := e.v.Bulk(e.ctx, p, "api", BulkInput{Action: BulkCollections, IDs: []string{id}, AddCollectionIDs: []string{c.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return rs[0].Err
	}
	still := func(id, when string) {
		t.Helper()
		if it, err := e.v.Get(e.bob, id); err != nil || it.Owner != "bob" || len(it.CollectionIDs) != 0 || it.Permission != PermManage {
			t.Errorf("bob's item %s: owner %q in %v, %q %v", when, it.Owner, it.CollectionIDs, it.Permission, err)
		}
		_, err := e.v.Reveal(e.ctx, e.carol, "console", id, RevealInput{})
		want(t, err, ErrNotFound, "carol's look at bob's item "+when)
	}

	bank := e.login(e.bob, "Bob's bank")
	for _, mode := range []string{ModeEdit, ModeManage} { // the item's own grant, whatever its mode
		e.give(e.bob, "bob-bot", mode, GrantInput{ItemID: bank.ID})
		for how, err := range map[string]error{"alone": share(bot, bank.ID), "in bulk": shareMany(bot, bank.ID)} {
			want(t, err, ErrDenied, "sharing it "+how+" with "+mode+" on the item")
			if !strings.Contains(err.Error(), "an edit grant on that vault") {
				t.Errorf("the refusal does not say what it takes: %v", err)
			}
		}
		still(bank.ID, "after a move with "+mode+" on it")
	}
	if it, err := e.v.UpdateItem(e.ctx, bot, "api", bank.ID, ItemInput{Revision: bank.Revision, Name: s("Bank"), CollectionIDs: &[]string{}}); err != nil || it.Owner != "bob" {
		t.Fatalf("a change where it is: %+v %v", it, err)
	}
	// a copy is the agent's own new item in the collection; bob's stays where it is
	if copied, err := e.v.Clone(e.ctx, bot, "api", bank.ID, CloneInput{CollectionIDs: &[]string{c.ID}}); err != nil || copied.Owner != "" || copied.ID == bank.ID {
		t.Fatalf("a clone into the collection: %+v %v", copied, err)
	}
	still(bank.ID, "after a clone")

	// on the vault it takes edit
	e.give(e.bob, "bob-bot", ModeRead, GrantInput{Personal: true})
	want(t, share(bot, bank.ID), ErrDenied, "sharing it with read on the vault")
	still(bank.ID, "with read on the vault")
	e.give(e.bob, "bob-bot", ModeEdit, GrantInput{Personal: true})
	for how, move := range map[string]func(store.Principal, string) error{"alone": share, "in bulk": shareMany} {
		for who, p := range map[string]store.Principal{"the agent with edit on the vault": bot, "bob": e.bob} {
			it := e.login(e.bob, "Shared "+how+" by "+who)
			if err := move(p, it.ID); err != nil {
				t.Errorf("sharing %s by %s: %v", how, who, err)
			}
			if got, err := e.v.Get(e.carol, it.ID); err != nil || got.Owner != "" {
				t.Errorf("shared %s by %s: %+v %v", how, who, got, err)
			}
		}
	}
}

// What a file calls a favourite is one when the person imports it. Their agent's import files and archives
// for them, and leaves their favourites to them.
func TestAnAgentsImportSetsNoFavourites(t *testing.T) {
	e := newEnv(t)
	bot := e.bot("bob-bot", "bob", "operator")
	c := e.collection("Team", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	e.give(e.bob, "bob-bot", ModeEdit, GrantInput{Personal: true})
	e.give(e.alice, "bob-bot", ModeEdit, GrantInput{CollectionID: c.ID})
	const file = `{"items":[{"type":1,"name":"Imported","folderId":"f1","favorite":true,"login":{"username":"u","password":"Imported-Pass-1"}}],"folders":[{"id":"f1","name":"From the file"}]}`
	favourites := func() int {
		t.Helper()
		list, err := e.v.List(e.bob, Filter{Favourite: true})
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	for _, into := range []string{"", c.ID} {
		if out, err := e.v.Import(e.ctx, bot, "api", ImportInput{Format: "bitwarden_json", Content: file, CollectionID: into}, false); err != nil || out.Imported != 1 {
			t.Fatalf("the agent's import: %+v %v", out, err)
		}
	}
	if n := favourites(); n != 0 {
		t.Errorf("the agent's imports made %d favourites of bob's", n)
	}
	fs, err := e.v.Folders(e.bob)
	if err != nil || len(fs) != 1 {
		t.Fatalf("bob's folders: %+v %v", fs, err)
	}
	if filed, err := e.v.List(e.bob, Filter{Folder: fs[0].ID}); err != nil || len(filed) != 2 {
		t.Errorf("filed for bob: %d %v", len(filed), err)
	}

	// nor by any other way in
	_, err = e.v.CreateItem(e.ctx, bot, "api", ItemInput{Type: TypeNote, Name: s("n"), Favourite: b(true)})
	want(t, err, store.ErrPersonOnly, "a new favourite by the agent")
	star := e.login(e.bob, "Starred")
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", star.ID, ItemInput{Favourite: b(true)}); err != nil {
		t.Fatal(err)
	}
	if copied, err := e.v.Clone(e.ctx, bot, "api", star.ID, CloneInput{}); err != nil || copied.Favourite {
		t.Errorf("the agent's clone of a favourite: %+v %v", copied, err)
	}
	if n := favourites(); n != 1 {
		t.Errorf("bob chose one favourite and has %d", n)
	}

	if _, err := e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: "bitwarden_json", Content: file}, false); err != nil {
		t.Fatal(err)
	}
	if n := favourites(); n != 2 {
		t.Errorf("bob's own import kept no favourite: %d", n)
	}
}

// A grant is listed after it ended, and after its agent's owner lost their access. It names what it is on
// only to who sees that now, an agent or a person; so does the record of its end by who does not.
func TestGrantsNameOnlyWhatIsSeen(t *testing.T) {
	e := newEnv(t)
	bot := e.bot("bob-bot", "bob", "operator")
	at := place{coll: e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermView})}
	it := e.login(e.alice, "Database", at.coll.ID)
	give := func() {
		t.Helper()
		e.give(e.alice, "bob-bot", ModeUse, GrantInput{ItemID: it.ID})
		e.give(e.alice, "bob-bot", ModeUse, GrantInput{CollectionID: at.coll.ID})
	}
	rename := func(item, collection string, members ...Member) {
		t.Helper()
		var err error
		if it, err = e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Revision: it.Revision, Name: &item}); err != nil {
			t.Fatal(err)
		}
		members = append([]Member{}, members...)
		if at.coll, err = e.v.UpdateCollection(e.ctx, e.alice, "console", at.coll.ID, CollectionInput{Revision: at.coll.Revision, Name: &collection, Members: &members}); err != nil {
			t.Fatal(err)
		}
	}
	// names are what p's list tells of the two grants: the item's name and the collection's
	names := func(p store.Principal, what, item, collection string) {
		t.Helper()
		gs, err := e.v.Grants(p, GrantFilter{Agent: "bob-bot"})
		if err != nil || len(gs) != 2 {
			t.Fatalf("%s: %+v %v", what, gs, err)
		}
		for _, g := range gs {
			if g.ItemID != "" && g.ItemName != item || g.CollectionID != "" && g.CollectionName != collection || g.ItemID == "" && g.CollectionID == "" {
				t.Errorf("%s: a grant on item %q, collection %q", what, g.ItemName, g.CollectionName)
			}
		}
	}
	bob := Member{Kind: MemberPerson, Name: "bob", Permission: PermView}
	give()
	names(bot, "the agent, with its grants", "Database", "Ops")

	// bob is no member any more: neither he nor his agent sees what became of them
	rename("Merger", "Merger with Example")
	for what, p := range map[string]store.Principal{"the agent": bot, "bob": e.bob} {
		_, err := e.v.Get(p, it.ID)
		want(t, err, ErrNotFound, "the item, without access, for "+what)
		names(p, what+", without access", "", "")
	}
	names(e.alice, "alice, who manages them", "Merger", "Merger with Example")

	// back again, and then the grants end: the agent sees nothing there, and bob does
	rename("Database 2", "Ops 2", bob)
	names(bot, "the agent, with bob back", "Database 2", "Ops 2")
	e.advance(25 * time.Hour)
	rename("Database 3", "Ops 3", bob)
	_, err := e.v.Get(bot, it.ID)
	want(t, err, ErrNotFound, "the item, after the grant's end")
	names(bot, "the agent, after the end", "", "")
	names(e.bob, "bob, after the end", "Database 3", "Ops 3")

	// bob, no member, ends them: his own entry in the log has the ids, the chat the names it always has
	rename("Merger", "Merger with Example")
	chat := &recordingBot{}
	e.v.UpdateSettings(nil, false, "en", chat)
	gs, _ := e.v.Grants(e.bob, GrantFilter{Agent: "bob-bot"})
	for _, g := range gs {
		if err := e.v.RevokeGrant(e.ctx, e.bob, "console", g.ID); err != nil {
			t.Fatal(err)
		}
	}
	var logged []string
	for _, a := range e.db.AuditLog(100) {
		if a.Action == "vault.grant.revoke" {
			logged = append(logged, a.Detail)
		}
	}
	slices.Sort(logged)
	if ids := slices.Sorted(slices.Values([]string{"bob-bot on " + it.ID, "bob-bot on " + at.coll.ID})); !slices.Equal(logged, ids) {
		t.Errorf("the entries of bob's revocations: %q", logged)
	}
	if lines := strings.Join(chat.lines(), "\n"); !strings.Contains(lines, "access to Merger via") || !strings.Contains(lines, "access to Merger with Example via") {
		t.Errorf("the chat: %s", lines)
	}
}
