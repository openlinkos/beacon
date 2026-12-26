package vault

import (
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Kept is where an item is kept, or would be, and who reads its secrets there: what a person is shown before
// they give a value for it (package api, input requests). It holds no secret, and is for a person who sees the item
// or the collections themselves: to another there is none.
type Kept struct {
	Name        string
	Owner       string   // whose personal vault holds it; "" when it is shared
	Collections []string // their names, when it is shared
	Readers     []string // the people and the agents who may read its secrets, by name
	Addresses   []string // where a login is used, or an API credential is sent
	Revision    int64
	Updated     time.Time
	UpdatedBy   string
}

// look runs fn on the vault as it is, for Beacon itself, with every person and agent who may have access.
func (s *Service) look(fn func(st *state, all []who) error) error {
	var people, agents []string
	for _, a := range s.d.Store.Accounts() {
		people = append(people, a.Username)
	}
	for _, a := range s.d.Store.Agents("") {
		agents = append(agents, a.Name)
	}
	return s.d.Store.Storage().View(func(tx kv.Tx) error {
		st, err := s.newState(tx)
		if err != nil {
			return err
		}
		var all []who
		for _, name := range people {
			if w, ok := s.personWho(tx, name); ok {
				w.direct = true // emergency access reads too
				all = append(all, w)
			}
		}
		for _, name := range agents {
			if p, a, ok := s.d.Store.TeamAgent(tx, name); ok && p.Has(UseScope) {
				all = append(all, who{p: p, user: p.User, agent: &a, owner: s.administers(p, s.groupsOf(tx, p.User))})
			}
		}
		return fn(st, all)
	})
}

// placed is where it is kept, and who of all reads it there.
func (st *state) placed(it *itemRow, all []who) Kept {
	out := Kept{Name: it.Name, Owner: it.Owner, Revision: it.Version, Updated: it.Updated, UpdatedBy: it.UpdatedBy}
	for _, id := range it.Collections {
		if c := st.colls[id]; c != nil {
			out.Collections = append(out.Collections, c.Name)
		}
	}
	for _, w := range all {
		if st.itemAccess(w, it).canSecrets() {
			out.Readers = append(out.Readers, w.p.Name())
		}
	}
	if it.Summary.Endpoint != "" {
		out.Addresses = append(out.Addresses, it.Summary.Endpoint)
	}
	for _, u := range it.Summary.URIs {
		out.Addresses = append(out.Addresses, u.URI)
	}
	slices.SortFunc(out.Collections, strings.Compare)
	slices.SortFunc(out.Readers, strings.Compare)
	return out
}

// sees reports whether the person called name is one of all and may do what ok asks.
func sees(all []who, name string, ok func(who) access) bool {
	return slices.ContainsFunc(all, func(w who) bool { return w.agent == nil && w.user == name && ok(w).sees() })
}

// PlaceOf is where the item id is kept, for viewer.
func (s *Service) PlaceOf(viewer, id string) (Kept, error) {
	var out Kept
	err := s.look(func(st *state, all []who) error {
		it := st.item(id)
		if it == nil || !sees(all, viewer, func(w who) access { return st.itemAccess(w, it) }) {
			return ErrNotFound
		}
		out = st.placed(it, all)
		return nil
	})
	return out, err
}

// PlaceIn is where an item in collections is kept, for viewer, or without any an item in the personal vault of owner.
func (s *Service) PlaceIn(viewer, owner string, collections []string) (Kept, error) {
	var out Kept
	err := s.look(func(st *state, all []who) error {
		it := &itemRow{Collections: collections}
		if len(collections) == 0 {
			it.Owner = owner
			if viewer != owner {
				return ErrNotFound
			}
		}
		for _, id := range collections {
			if !sees(all, viewer, func(w who) access { return st.collAccess(w, id) }) {
				return ErrNotFound
			}
		}
		out = st.placed(it, all)
		return nil
	})
	return out, err
}

// OwnerOf is whose personal vault holds the item id: "" when it is shared, or there is none.
func (s *Service) OwnerOf(id string) string {
	owner := ""
	_ = s.d.Store.Storage().View(func(tx kv.Tx) error {
		st, err := s.newState(tx)
		if err != nil {
			return err
		}
		if it := st.item(id); it != nil {
			owner = it.Owner
		}
		return nil
	})
	return owner
}
