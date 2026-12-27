package vault

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

// The vault knows people, agents and groups by name, and a name may be given again. So what is kept under
// one goes with whoever bears it, in the transaction that removes them, and once more in the one that gives
// the name to somebody new (forgetNames, the store's NameKeeper): a person's own vault with its files, their
// Sends, folders, marks and preferences, their places in collections, the emergency access they gave or
// have, and their agents' grants. As in Bitwarden, a personal vault does not outlive its account; disabling
// an account keeps it.
//
// Accounts also change while the vault is not open (with a standby, or when it cannot be verified). What it
// finds afterwards is told apart by time: whatever has a person's name on it was saved when they, or
// someone for them, put it there, so what was last saved before their account was made is not theirs, and
// reaches nobody.

// sinceKey holds when this Beacon began to take names out, in the bucket personal, whose other keys begin
// with a username. An account older than that keeps whatever is under its name, as nothing tells whose it
// is: markNames says so in the operation log.
var sinceKey = []byte("\x00names_since")

// clockSlack is by how much a clock may have been set back between making an account and saving something of
// its person's.
const clockSlack = time.Minute

// older reports whether something of name's, last saved at the latest of at, is from before their account
// was made.
func (st *state) older(name string, at ...time.Time) bool {
	a := st.account(name)
	return a != nil && a.Created.After(slices.MaxFunc(at, time.Time.Compare).Add(clockSlack))
}

// notTheirs is older for the accounts made since Beacon takes names out.
func (st *state) notTheirs(name string, at ...time.Time) bool {
	since := st.s.since
	return !since.IsZero() && st.older(name, at...) && st.account(name).Created.After(since)
}

// former is no username: the owner of what is left of someone whose name another person has now.
func former(name string) string { return name + " (removed)" }

// bearer is the owner of something kept under name and last saved at the latest of at.
func (st *state) bearer(name string, at ...time.Time) string {
	if name != "" && st.notTheirs(name, at...) {
		return former(name)
	}
	return name
}

// members leaves in c the people who are its members: those with an account, made before c was last saved.
func (st *state) members(c *Collection) {
	ghost := func(m Member) bool {
		return m.Kind == MemberPerson && (st.account(m.Name) == nil || st.notTheirs(m.Name, c.Created, c.Updated))
	}
	if !slices.ContainsFunc(c.Members, ghost) {
		return
	}
	kept := []Member{}
	for _, m := range c.Members {
		if ghost(m) {
			st.ghosts[c.ID] = append(st.ghosts[c.ID], m.Name)
		} else {
			kept = append(kept, m)
		}
	}
	c.Members = kept
}

// forgetNames is the vault's store.NameKeeper. It holds s.mu from before the transaction until it is over,
// as every change of the vault does. A vault that cannot be verified keeps its rows, which reach nobody.
func (s *Service) forgetNames(names []store.Name, _ bool) (store.NameWork, error) {
	s.mu.Lock()
	if err := s.repairAnchor(); err != nil {
		s.mu.Unlock()
		return store.NameWork{}, err
	}
	var d done
	return store.NameWork{
		In: func(tx kv.Tx, raw *sql.Tx) ([]string, error) {
			st, err := s.newState(tx)
			if errors.Is(err, ErrState) {
				s.d.Log.Error("the vault cannot be verified: what it keeps under a name stays, out of reach", "names", names)
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			words, err := st.forget(names)
			if err != nil {
				return nil, err
			}
			d, err = st.commit(raw)
			return words, err
		},
		Done: func(committed bool) {
			if !committed {
				s.mu.Unlock()
				return
			}
			_ = s.finish(context.Background(), d) // an anchor left behind is logged, and caught up with
		},
	}, nil
}

// forget takes names out of the vault, and says what went, in words.
func (st *state) forget(names []store.Name) ([]string, error) {
	var people, agents, groups []string
	for _, n := range names {
		switch n.Kind {
		case store.NamePerson:
			people = append(people, n.Name)
		case store.NameAgent:
			agents = append(agents, n.Name)
		case store.NameGroup:
			groups = append(groups, n.Name)
		}
	}
	var items []*itemRow
	sends := 0
	if len(people) > 0 {
		st.eachItem(func(it *itemRow) {
			if slices.ContainsFunc(people, func(p string) bool { return it.Owner == p || it.Owner == former(p) }) {
				items = append(items, it)
			}
		})
		if len(items) > 0 {
			st.purgeItem(items...)
		}
		var err error
		if sends, err = st.forgetSends(people); err != nil {
			return nil, err
		}
		for _, p := range people {
			if _, kept := st.h.Head.Entries[prefsKey+p]; kept {
				st.drop(prefsKey + p)
			}
			if err := st.forgetMarks(p); err != nil {
				return nil, err
			}
		}
	}
	colls := 0
	for id, c := range st.colls {
		gone := func(m Member) bool {
			return m.Kind == MemberPerson && slices.Contains(people, m.Name) || m.Kind == MemberGroup && slices.Contains(groups, m.Name)
		}
		ghost := slices.ContainsFunc(st.ghosts[id], func(p string) bool { return slices.Contains(people, p) })
		if !ghost && !slices.ContainsFunc(c.Members, gone) {
			continue
		}
		next := *c
		next.Members = slices.DeleteFunc(slices.Clone(c.Members), gone)
		next.Version++
		next.Updated = st.now
		st.colls[id] = &next
		if err := st.save(collectionKey+id, &next); err != nil {
			return nil, err
		}
		colls++
	}
	contacts := 0
	for id, r := range st.emerg {
		if slices.Contains(people, r.Grantor) || slices.Contains(people, r.Grantee) {
			delete(st.emerg, id)
			st.drop(emergencyKey + id)
			contacts++
		}
	}
	grants := 0
	for id, g := range st.grants {
		if slices.Contains(agents, g.Agent) || slices.Contains(people, g.Owner) {
			delete(st.grants, id)
			st.drop(grantKey + id)
			grants++
		}
	}
	for _, l := range st.links {
		kind, name, _ := strings.Cut(l.Maker, ":")
		if (kind == "user" && slices.Contains(people, name)) || (kind == "agent" && slices.Contains(agents, name)) {
			next := *l // nobody's now: the place keeps its value, and gets no other until somebody links it again
			next.Maker, next.Cred, next.CreatedBy = "", "", former(l.CreatedBy)
			if err := st.saveLink(&next); err != nil {
				return nil, err
			}
		}
	}
	return counted(count{len(items), " vault items"}, count{sends, " Sends"}, count{colls, " collections"},
		count{contacts, " emergency contacts"}, count{grants, " vault grants"}), nil
}

type count struct {
	n    int
	what string
}

// counted says what there is any of.
func counted(all ...count) []string {
	var words []string
	for _, c := range all {
		if c.n > 0 {
			words = append(words, itoa(c.n)+c.what)
		}
	}
	return words
}

// forgetSends deletes the Sends of people, with their files, and counts them.
func (st *state) forgetSends(people []string) (int, error) {
	var gone []*sendRow
	st.tx.Range(sendsBucket, kvRangeAll, func(_, v []byte) bool {
		var r sendRow
		if json.Unmarshal(v, &r) == nil && slices.Contains(people, r.Owner) {
			gone = append(gone, &r)
		}
		return true
	})
	for _, r := range gone {
		st.dropSendFile(r)
		if err := st.tx.Delete(sendsBucket, sendKey(r.ID)); err != nil {
			return 0, err
		}
	}
	return len(gone), nil
}

// forgetMarks deletes a person's folders and their marks on items.
func (st *state) forgetMarks(username string) error {
	var keys [][]byte
	st.tx.Range(personal, kv.Range{Prefix: []byte(username + "\x00")}, func(k, _ []byte) bool {
		keys = append(keys, slices.Clone(k))
		return true
	})
	for _, k := range keys {
		if err := st.tx.Delete(personal, k); err != nil {
			return err
		}
	}
	return nil
}

// PersonalItems counts the items in a person's own vault, in the archive and the trash too: how many
// removing them deletes.
func (s *Service) PersonalItems(username string) (int, error) {
	n := 0
	err := s.d.Store.Storage().View(func(tx kv.Tx) error {
		st, err := s.newState(tx)
		if err != nil {
			return err
		}
		st.eachItem(func(it *itemRow) {
			if it.Owner == username || it.Owner == former(username) {
				n++
			}
		})
		return nil
	})
	return n, err
}

// NamesFound is the action of the entry markNames writes.
const NamesFound = "vault.names_found"

// markNames notes when this Beacon first took names out. Versions before left a removed person's items and
// places in collections to the next person of that name; whether an account made since is another person's
// or the same one's again, only people know, so nothing is taken away: the operation log names each account
// that has something older than itself.
func (s *Service) markNames() error {
	return s.write(context.Background(), nil, func(st *state, _ who) error {
		if b := st.tx.Get(personal, sinceKey); b != nil {
			t, err := time.Parse(time.RFC3339Nano, string(b))
			if err != nil {
				return ErrState
			}
			s.since = t
			return nil
		}
		found := map[string][2]int{} // by username: items, collections
		st.eachItem(func(it *itemRow) {
			if it.Owner != "" && st.older(it.Owner, it.Created, it.Updated) {
				n := found[it.Owner]
				found[it.Owner] = [2]int{n[0] + 1, n[1]}
			}
		})
		for _, c := range st.colls {
			for _, m := range c.Members {
				if m.Kind == MemberPerson && st.older(m.Name, c.Created, c.Updated) {
					n := found[m.Name]
					found[m.Name] = [2]int{n[0], n[1] + 1}
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(found)) {
			e := systemEvent(NamesFound, strings.Join(counted(count{found[name][0], " vault items"}, count{found[name][1], " collections"}), "; "))
			e.Object = name
			st.record(marked(e, store.VaultOpen))
			s.d.Log.Warn("an account has things in the vault from before it was made: they may be another person's of that name", "account", name, "what", e.Detail)
		}
		s.since = st.now
		return st.tx.Put(personal, sinceKey, []byte(st.now.Format(time.RFC3339Nano)))
	})
}
