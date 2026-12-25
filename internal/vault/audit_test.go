package vault

import (
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

type chat struct {
	mu    sync.Mutex
	texts []string
}

func (c *chat) Send(_ context.Context, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.texts = append(c.texts, text)
	return nil
}

// TestPersonalNamesStayPersonal does everything there is to do with a personal item, its files, its
// passkeys, a folder, a Send and an agent's grant, and looks for the names in the audit log and the
// alert chat.
func TestPersonalNamesStayPersonal(t *testing.T) {
	e := newEnv(t)
	bot := &chat{}
	e.v.UpdateSettings(nil, false, i18n.EN, bot)
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.db.CreateAgent(store.Agent{Name: "bob-agent", Owner: "bob", Preset: store.PresetCustom, Scopes: []string{"status:read", UseScope}, CreatedBy: "bob"}); err != nil {
		t.Fatal(err)
	}
	it := e.login(e.bob, "Quokka one")
	f, err := e.v.CreateFolder(e.ctx, e.bob, "console", "Quokka folder")
	must(f, err)
	must(e.v.RenameFolder(e.ctx, e.bob, "console", f.ID, "Quokka drawer"))
	must(e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{Name: s("Quokka two"), FolderID: &f.ID, Archived: b(true), Revision: it.Revision}))
	must(e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{Archived: b(false)}))
	cl, err := e.v.Clone(e.ctx, e.bob, "console", it.ID, CloneInput{Name: s("Quokka three")})
	must(cl, err)
	a := e.attach(e.bob, it.ID, "quokka.pdf", []byte("x"))
	must(e.download(e.bob, it.ID, a.ID, ""))
	must(nil, e.v.DeleteAttachment(e.ctx, e.bob, "console", it.ID, a.ID))
	made, _ := e.passkeyFor(e.bob, it.ID)
	must(e.v.DeletePasskey(e.ctx, e.bob, "console", it.ID, made.Credential.ID))
	g, err := e.v.CreateGrant(e.ctx, e.bob, "console", GrantInput{Agent: "bob-agent", ItemID: it.ID, Mode: ModeUse, Until: e.clock().Add(time.Hour)})
	must(g, err)
	must(nil, e.v.RevokeGrant(e.ctx, e.bob, "console", g.ID))
	must(e.v.Bulk(e.ctx, e.bob, "console", BulkInput{Action: "trash", IDs: []string{it.ID, cl.ID}}))
	must(e.v.Restore(e.ctx, e.bob, "console", it.ID))
	must(e.v.Trash(e.ctx, e.bob, "console", it.ID))
	must(nil, e.v.Purge(e.ctx, e.bob, "console", it.ID))
	must(nil, e.v.DeleteFolder(e.ctx, e.bob, "console", f.ID))
	b64 := base64.RawURLEncoding.EncodeToString
	snd, err := e.v.CreateSend(e.ctx, e.bob, "console", SendInput{Name: s("Quokka send"), Ciphertext: s(b64(make([]byte, 40))), IV: s(b64(make([]byte, 12))),
		DeletionAt: timep(e.clock().Add(48 * time.Hour))})
	must(snd, err)
	must(e.v.UpdateSend(e.ctx, e.bob, "console", snd.ID, SendInput{Name: s("Quokka sent"), Revision: snd.Revision}))
	must(nil, e.v.DeleteSend(e.ctx, e.bob, "console", snd.ID))

	entries := e.db.AuditLog(1000)
	done := map[string]bool{}
	for _, x := range entries {
		done[x.Action] = true
		if strings.Contains(strings.ToLower(x.Detail+x.Reason+x.Target), "quokka") || strings.Contains(x.Detail, "db.example.com") {
			t.Errorf("%s says %q", x.Action, x.Detail)
		}
	}
	for _, action := range []string{"vault.item.create", "vault.item.update", "vault.item.archive", "vault.item.unarchive", "vault.item.clone", "vault.attachment.upload",
		"vault.attachment.download", "vault.attachment.delete", "vault.passkey.create", "vault.passkey.delete", "vault.grant.create", "vault.grant.revoke", "vault.item.trash",
		"vault.item.restore", "vault.item.purge", "vault.folder.create", "vault.folder.rename", "vault.folder.delete", "vault.send.create", "vault.send.update", "vault.send.delete"} {
		if !done[action] {
			t.Errorf("%s was not done", action)
		}
	}
	all := strings.Join(bot.texts, "\n")
	if strings.Contains(strings.ToLower(all), "quokka") || !strings.Contains(all, "bob gave agent bob-agent access to a personal item until") || !strings.Contains(all, "bob revoked agent bob-agent's access to a personal item") {
		t.Errorf("the chat: %s", all)
	}
	if n, err := e.db.VerifyAudit(); err != nil {
		t.Errorf("the chain: %v %v", n, err)
	}
}

// TestWhoReadsVaultEntries: the owner of a personal item, an administrator who is not, a member of the
// collection, someone with no part in it, and a token, each with entries from before the marks (the
// names are in them) and since.
func TestWhoReadsVaultEntries(t *testing.T) {
	e := newEnv(t)
	dave := person(t, e.db, "dave", "viewer")
	token := store.Principal{Token: "status", Scopes: []string{"status:read"}}
	ops := e.collection("Ops", Member{Kind: MemberPerson, Name: "carol", Permission: PermView})
	mine, shared := e.login(e.bob, "Bob's mail"), e.login(e.alice, "Router", ops.ID)
	e.advance(time.Minute)
	entry := func(actor, action, target, detail, vault string) store.AuditEntry {
		return store.AuditEntry{Time: e.clock(), Actor: actor, Via: "console", Action: action, Target: target, Detail: detail, Vault: vault}
	}
	early := entry("bob", "vault.item.purge", "gone", "Another Bob's", "")
	early.Time = e.clock().Add(-1000 * time.Hour)
	for _, c := range []struct {
		what  string
		entry store.AuditEntry
		who   string
	}{
		{"a personal item's name", entry("bob", "vault.item.create", mine.ID, "Bob's mail", ""), "bob"},
		{"what an administrator did with it", entry("alice", "vault.item.reveal", mine.ID, "password (emergency access to bob's vault)", ""), "bob"},
		{"an agent's use of it", entry("bob / bob-agent", "vault.item.use", mine.ID, "GET https://api.example.com", ""), "bob"},
		{"one with nothing private", entry("bob", "vault.item.create", mine.ID, "a clone of 1", store.VaultOpen), "bob alice carol dave token"},
		{"a personal item's file", entry("bob", "vault.attachment.upload", mine.ID, "tax.pdf (3 bytes)", ""), "bob"},
		{"one that is gone", entry("bob", "vault.item.purge", "gone", "Old mail", ""), "bob"},
		{"one gone, of an earlier account of the name", early, ""},
		{"a shared item's name", entry("alice", "vault.item.create", shared.ID, "Router", store.VaultShared), "alice carol"},
		{"the same, from before", entry("alice", "vault.item.create", shared.ID, "Router", ""), "alice carol"},
		{"another name of it, from before", entry("bob", "vault.item.create", shared.ID, "When it was bob's", ""), ""},
		{"a shared item's file, from before", entry("alice", "vault.attachment.upload", shared.ID, "router.cfg (3 bytes)", ""), "alice"},
		{"a field of it, from before", entry("alice", "vault.item.reveal", shared.ID, "password", ""), "alice carol"},
		{"a reason from when it was bob's own", entry("bob / bob-agent", "vault.item.read", shared.ID, "to pay from Bob's bank", store.VaultPersonal), ""},
		{"a shared one that is gone", entry("carol", "vault.item.purge", "gone", "Switch", store.VaultShared), "alice carol"},
		{"a collection's name", entry("alice", "vault.collection.update", ops.ID, "Ops: person carol", ""), "alice carol"},
		{"a collection that is gone", entry("alice", "vault.collection.delete", "gone", "Old", ""), "alice"},
		{"a folder", entry("bob", "vault.folder.create", "f1", "Bank", ""), "bob"},
		{"a Send", entry("bob", "vault.send.create", "s1", "For the accountant", ""), "bob"},
		{"a Send opened", entry("anonymous", "vault.send.access", "s1", "view 1", ""), "bob alice carol dave token"},
		{"an address for a site", entry("bob", "vault.generate.alias", "bob", "addy.io for shop.example.com", ""), "bob"},
		{"a grant on something gone", entry("bob", "vault.grant.create", "g1", "bob-agent read until x on Bob's mail", ""), "bob"},
		{"emergency access", entry("bob", "vault.emergency.invite", "e1", "carol (view)", ""), "bob alice carol dave token"},
	} {
		var who []string
		for _, p := range []struct {
			name string
			p    store.Principal
		}{{"bob", e.bob}, {"alice", e.alice}, {"carol", e.carol}, {"dave", dave}, {"token", token}} {
			if e.v.MayRead(p.p, []store.AuditEntry{c.entry})[0] {
				who = append(who, p.name)
			}
		}
		if got := strings.Join(who, " "); got != c.who {
			t.Errorf("%s: read by %q, want %q", c.what, got, c.who)
		}
	}
	// without a vault, only what is open
	var none *Service
	if got := none.MayRead(e.bob, []store.AuditEntry{entry("bob", "vault.item.create", mine.ID, "Bob's mail", ""), entry("bob", "vault.item.create", mine.ID, "", store.VaultOpen)}); !slices.Equal(got, []bool{false, true}) {
		t.Errorf("without a vault: %v", got)
	}

	// an item's own list of what was done goes by the same: the member sees no name from before
	for _, x := range []store.AuditEntry{entry("bob", "vault.item.update", shared.ID, "When it was bob's", ""), entry("alice", "vault.item.update", shared.ID, "Router", "")} {
		if err := e.db.Audit(x); err != nil {
			t.Fatal(err)
		}
	}
	acts, err := e.v.History(e.carol, shared.ID, 10)
	if err != nil || len(acts) != 3 || acts[0].Detail != "Router" || acts[1].Detail != "" || acts[2].Detail != "Router" {
		t.Errorf("the item's activity: %+v %v", acts, err)
	}
}

// TestCloneTellsNoOtherName: a clone in a collection does not name the personal item it was made from,
// and the entry of the original does not name the clone.
func TestCloneTellsNoOtherName(t *testing.T) {
	e := newEnv(t)
	bot := &chat{}
	e.v.UpdateSettings(nil, false, i18n.EN, bot)
	ops := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	mine := e.login(e.bob, "Quokka")
	if _, err := e.v.Clone(e.ctx, e.bob, "console", mine.ID, CloneInput{Name: s("Mail relay"), CollectionIDs: &[]string{ops.ID}}); err != nil {
		t.Fatal(err)
	}
	router := e.login(e.bob, "Router", ops.ID)
	if _, err := e.v.Clone(e.ctx, e.bob, "console", router.ID, CloneInput{Name: s("Quokka at home"), CollectionIDs: &[]string{}}); err != nil {
		t.Fatal(err)
	}
	named := false
	for _, x := range e.db.AuditLog(100) {
		if strings.Contains(x.Detail, "Quokka") {
			t.Errorf("%s says %q", x.Action, x.Detail)
		}
		named = named || x.Action == "vault.item.create" && x.Detail == "Mail relay (a clone of "+mine.ID+")"
	}
	if all := strings.Join(bot.texts, "\n"); !named || strings.Contains(all, "Quokka") || !strings.Contains(all, "Mail relay") {
		t.Errorf("the clone's entry is there: %v; the chat: %s", named, all)
	}
}
