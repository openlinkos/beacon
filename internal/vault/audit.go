package vault

import (
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

// What the audit log says about the vault. Whoever holds status:read reads the log, so an entry about
// something personal (an item in someone's own vault, a folder, a Send) names it by its id alone, and
// is marked store.VaultOpen: its detail tells nothing private. An entry about an item in a collection
// has its name, for whoever sees the item, and is marked store.VaultShared. What has something of a
// personal item in it all the same (the address it was used for, an agent's reason for reading it) is
// marked store.VaultPersonal, for the item's owner alone. An entry without a mark is from before them.
//
// The log is a hash chain, so what older entries say stays in them; MayRead says who reads it.

// itemEvent is an entry about it. The detail is named when the item is in collections, and plain, which
// may hold no name, when it is personal.
func (w who) itemEvent(via, action string, it *itemRow, named, plain string) events.Event {
	if it.Owner == "" {
		return marked(w.event(via, action, it.ID, named), store.VaultShared)
	}
	return marked(w.event(via, action, it.ID, plain), store.VaultOpen)
}

// innerEvent is an entry about it whose detail is not for everyone, whatever vault the item is in.
func (w who) innerEvent(via, action string, it *itemRow, detail string) events.Event {
	mark := store.VaultPersonal
	if it.Owner == "" {
		mark = store.VaultShared
	}
	return marked(w.event(via, action, it.ID, detail), mark)
}

func marked(e events.Event, vault string) events.Event {
	e.Context = store.VaultContext(vault)
	return e
}

// What an entry's target is, for the actions whose details may hold a name.
const (
	aboutItem       = "item"
	aboutGrant      = "grant"
	aboutCollection = "collection"
	aboutOwn        = "own"   // a folder, a Send: whose entry it is, is whose thing it is
	aboutTaken      = "taken" // a vault taken over: the detail names the collection its items went to
)

func aboutOf(e store.AuditEntry) string {
	family, _, _ := strings.Cut(strings.TrimPrefix(e.Action, "vault."), ".")
	switch family {
	case "item", "passkey", "attachment":
		return aboutItem
	case "grant":
		return aboutGrant
	case "folder":
		return aboutOwn
	case "send":
		if e.Action == "vault.send.access" || e.Action == "vault.send.upload" {
			return "" // counts and sizes
		}
		return aboutOwn
	case "generate":
		return aboutOwn // the site an address was made for
	case "collection", "export", "import", "migrate":
		if e.Target == "" {
			return ""
		}
		return aboutCollection
	case "emergency":
		if e.Action == "vault.emergency.takeover" {
			return aboutTaken
		}
	}
	return ""
}

// namedBefore are the actions whose entries had an item's name, or a file's, in their detail before
// personal items' were left out: with the item in a collection since, that may be a name of its
// owner's own from when it was personal.
func namedBefore(action string) bool {
	switch action {
	case "vault.item.create", "vault.item.update", "vault.item.clone", "vault.item.trash", "vault.item.restore", "vault.item.purge",
		"vault.item.archive", "vault.item.unarchive":
		return true
	}
	return strings.HasPrefix(action, "vault.attachment.")
}

// MayRead says of each of entries, all with vault.* actions, whether p may read its detail and reason.
// It holds without a vault too (a nil Service): what tells nothing private may be read.
func (s *Service) MayRead(p store.Principal, entries []store.AuditEntry) []bool {
	out := make([]bool, len(entries))
	closed := false
	for i, e := range entries {
		out[i] = e.Vault == store.VaultOpen || aboutOf(e) == ""
		closed = closed || !out[i]
	}
	if s == nil || !closed {
		return out
	}
	_ = s.read(p, func(st *state, w who) error { // an error: no person nor agent with a vault, who reads no more
		for i, e := range entries {
			out[i] = out[i] || st.mayRead(w, e)
		}
		return nil
	})
	if p.Has(store.AuditScope) { // an auditor needs no vault of their own
		_ = s.d.Store.Storage().View(func(tx kv.Tx) error {
			st, err := s.newState(tx)
			if err != nil {
				return err
			}
			for i, e := range entries {
				out[i] = out[i] || st.audited(e)
			}
			return nil
		})
	}
	return out
}

// audited reports whether an auditor (store.AuditScope) reads e: what was done with a collection, and with
// an item or a grant that was in one then and is not in someone's own vault now. Nothing of a personal vault
// is, nor what an entry from before the marks may tell of one.
func (st *state) audited(e store.AuditEntry) bool {
	shared := func(id string) bool {
		it := st.item(id)
		return it == nil || it.Owner == ""
	}
	switch aboutOf(e) {
	case aboutCollection:
		return true
	case aboutItem:
		return e.Vault == store.VaultShared && shared(e.Target)
	case aboutGrant:
		g := st.grants[e.Target]
		return e.Vault == store.VaultShared && (g == nil || !g.Personal && (g.Item == "" || shared(g.Item)))
	}
	return false
}

func (st *state) mayRead(w who, e store.AuditEntry) bool {
	switch aboutOf(e) {
	case aboutItem:
		return st.mayReadItem(w, e, st.item(e.Target))
	case aboutGrant:
		g := st.grants[e.Target]
		if g == nil {
			return st.gone(w, e)
		}
		if g.Item == "" {
			return st.collAccess(w, g.Collection).sees() || st.own(w, e)
		}
		return st.mayReadItem(w, e, st.item(g.Item))
	case aboutCollection:
		if st.colls[e.Target] == nil {
			return w.owner || st.own(w, e)
		}
		return st.collAccess(w, e.Target).sees()
	case aboutTaken:
		return w.owner || st.own(w, e)
	}
	return st.own(w, e)
}

func (st *state) mayReadItem(w who, e store.AuditEntry, it *itemRow) bool {
	switch {
	case it == nil:
		return st.gone(w, e)
	case it.Owner != "" && w.person():
		return it.Owner == w.user
	case it.Owner != "":
		return st.own(w, e)
	case !st.visible(w, it):
		return false
	case e.Vault == store.VaultPersonal: // from when it was someone's own
		return st.own(w, e)
	}
	return e.Vault == store.VaultShared || st.own(w, e) || e.Detail == it.Name ||
		aboutOf(e) == aboutItem && !namedBefore(e.Action) ||
		aboutOf(e) == aboutGrant && strings.HasSuffix(e.Detail, " on "+it.Name)
}

// gone is who reads about something that is no more: whoever did it, and the vault's administrators,
// who saw every collection's items, when it was in one.
func (st *state) gone(w who, e store.AuditEntry) bool {
	return w.owner && e.Vault == store.VaultShared || st.own(w, e)
}

// own reports whether w did e: a person themselves or through an agent of theirs, an agent itself, since
// the account or the agent was made (a name may be given again). What someone did in a vault they saw
// through emergency access is its owner's to read.
func (st *state) own(w who, e store.AuditEntry) bool {
	if strings.Contains(e.Detail, " (emergency access to ") {
		return false
	}
	if w.agent != nil {
		return e.Actor == w.name() && !e.Time.Before(w.agent.Created)
	}
	a := st.account(w.user)
	return a != nil && !e.Time.Before(a.Created) && (e.Actor == w.user || strings.HasPrefix(e.Actor, w.user+" / "))
}

// withoutUnread empties the details of entries that p may not read.
func (s *Service) withoutUnread(p store.Principal, entries []store.AuditEntry) []store.AuditEntry {
	entries = slices.Clone(entries)
	for i, ok := range s.MayRead(p, entries) {
		if !ok {
			entries[i].Detail, entries[i].Reason = "", ""
		}
	}
	return entries
}

// ItemNames are the names of the items p sees, in the trash and the archive too, by their ids: what the
// records of other parts, which keep an item's id, call it for whoever may see it. None without a vault.
func (s *Service) ItemNames(p store.Principal) map[string]string {
	out := map[string]string{}
	if s == nil || p.Device() {
		return out
	}
	_ = s.read(p, func(st *state, w who) error { // an error: no person nor agent with a vault, who sees none
		st.eachItem(func(it *itemRow) {
			if st.visible(w, it) && !st.borrowed(w, it) {
				out[it.ID] = it.Name
			}
		})
		return nil
	})
	return out
}
