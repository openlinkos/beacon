package vault

import (
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestAuditorReadsWhatWasDoneNotTheSecrets: an auditor, a person or an agent, reads the entries of
// collections they are no member of, with their reasons, and nothing of anyone's own vault, neither what is
// there now nor what a mark or its place says was. Neither sees or uses a shared item for that.
func TestAuditorReadsWhatWasDoneNotTheSecrets(t *testing.T) {
	e := newEnv(t)
	erin := person(t, e.db, "erin", store.RoleAuditor)
	if _, err := e.db.CreateAgent(store.Agent{Name: "watcher", Owner: "alice", Preset: store.PresetAuditor}); err != nil {
		t.Fatal(err)
	}
	watcher, ok := e.db.AgentPrincipalAnyway("watcher")
	if !ok {
		t.Fatal("no watcher")
	}
	ops := e.collection("Ops")
	mine, shared := e.login(e.bob, "Bob's mail"), e.login(e.alice, "Router", ops.ID)
	e.advance(time.Minute)
	for _, c := range []struct {
		what  string
		entry store.AuditEntry
		may   bool
	}{
		{"an agent's reading of a shared item, with its reason", store.AuditEntry{Action: "vault.item.read", Actor: "bob / bob-agent", Target: shared.ID, Detail: "Router: to restart it", Vault: store.VaultShared}, true},
		{"a shared item that is gone", store.AuditEntry{Action: "vault.item.purge", Actor: "carol", Target: "gone", Detail: "Switch", Vault: store.VaultShared}, true},
		{"a collection", store.AuditEntry{Action: "vault.collection.update", Actor: "alice", Target: ops.ID, Detail: "Ops: person carol"}, true},
		{"a personal item", store.AuditEntry{Action: "vault.item.read", Actor: "bob / bob-agent", Target: mine.ID, Detail: "to pay from Bob's bank", Vault: store.VaultPersonal}, false},
		{"a personal item, from before the marks", store.AuditEntry{Action: "vault.item.create", Actor: "bob", Target: mine.ID, Detail: "Bob's mail"}, false},
		{"a shared item, from when it was someone's own", store.AuditEntry{Action: "vault.item.update", Actor: "bob", Target: shared.ID, Detail: "Bob's router", Vault: store.VaultPersonal}, false},
		{"one that was shared, now someone's own", store.AuditEntry{Action: "vault.item.update", Actor: "bob", Target: mine.ID, Detail: "Bob's mail", Vault: store.VaultShared}, false},
		{"a folder", store.AuditEntry{Action: "vault.folder.create", Actor: "bob", Target: "f1", Detail: "Bank"}, false},
		{"a Send", store.AuditEntry{Action: "vault.send.create", Actor: "bob", Target: "s1", Detail: "For the accountant"}, false},
		{"a grant on someone's own item", store.AuditEntry{Action: "vault.grant.create", Actor: "bob", Target: "g1", Detail: "bob-agent read on Bob's mail", Vault: store.VaultPersonal}, false},
	} {
		c.entry.Time = e.clock()
		for name, p := range map[string]store.Principal{"erin": erin, "watcher": watcher} {
			if got := e.v.MayRead(p, []store.AuditEntry{c.entry})[0]; got != c.may {
				t.Errorf("%s, read by %s: %v, want %v", c.what, name, got, c.may)
			}
		}
	}
	for name, p := range map[string]store.Principal{"erin": erin, "watcher": watcher} {
		if _, err := e.v.Reveal(e.ctx, p, "console", shared.ID, RevealInput{}); err == nil {
			t.Errorf("%s revealed a password", name)
		}
	}
	if watcher.Has(UseScope) {
		t.Error("an auditor agent uses the vault")
	}
}
