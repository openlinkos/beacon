package vault

import (
	"context"
	"reflect"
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
	Owner       string        // whose personal vault holds it; "" when it is shared
	Collections []string      // their names, when it is shared
	Readers     []string      // the people and the agents who may read its secrets, by name
	Addresses   []string      // where a login is used, or an API credential is sent
	Links       []LinkedPlace // those that get its value too
	Revision    int64
	Updated     time.Time
	UpdatedBy   string

	asked whereabouts // what it is the answer to
}

// LinkedPlace is a place an item is linked to (links.go), by its kind, its name and where it sends the value.
type LinkedPlace struct{ Kind, Name, Destination string }

// whereabouts is an item, or where a new one would go, as someone asks for it.
type whereabouts struct {
	viewer, item, owner string
	collections         []string
}

// everyone are all people and agents who may have access to the vault.
func (st *state) everyone() (all []who) {
	s := st.s
	people, agents := s.d.Store.TeamNames(st.tx)
	for _, name := range people {
		if w, ok := s.personWho(st.tx, name); ok {
			w.direct = true // emergency access reads too
			all = append(all, w)
		}
	}
	for _, name := range agents {
		if p, a, ok := s.d.Store.TeamAgent(st.tx, name); ok && p.Has(UseScope) {
			all = append(all, who{p: p, user: p.User, agent: &a, owner: s.administers(p, s.groupsOf(st.tx, p.User))})
		}
	}
	return all
}

// look is where the vault keeps what at asks for now.
func (s *Service) look(at whereabouts) (out Kept, err error) {
	err = s.d.Store.Storage().View(func(tx kv.Tx) error {
		st, err := s.newState(tx)
		if err != nil {
			return err
		}
		out, err = st.kept(at)
		return err
	})
	return out, err
}

// kept is where what at asks for is kept in st, when its viewer sees it.
func (st *state) kept(at whereabouts) (Kept, error) {
	all := st.everyone()
	it := &itemRow{Collections: at.collections}
	switch {
	case at.item != "":
		if it = st.item(at.item); it == nil || !sees(all, at.viewer, func(w who) access { return st.itemAccess(w, it) }) {
			return Kept{}, ErrNotFound
		}
	case len(at.collections) == 0:
		if it.Owner = at.owner; at.viewer != at.owner {
			return Kept{}, ErrNotFound
		}
	default:
		for _, id := range at.collections {
			if !sees(all, at.viewer, func(w who) access { return st.collAccess(w, id) }) {
				return Kept{}, ErrNotFound
			}
		}
	}
	out := st.placed(it, all)
	out.asked = at
	return out, nil
}

type keptKey struct{}

// Expecting has every change of the vault made with the context it answers refused with ErrConflict once one of kept,
// as PlaceOf and PlaceIn told it, is not as it was: another item, address, collection or reader. That is found in the
// transaction of the change, so nothing comes between the two.
func Expecting(ctx context.Context, kept ...Kept) context.Context {
	return context.WithValue(ctx, keptKey{}, kept)
}

// expected is nil when the vault is as Expecting has it.
func (st *state) expected(ctx context.Context) error {
	kept, _ := ctx.Value(keptKey{}).([]Kept)
	for _, was := range kept {
		if now, err := st.kept(was.asked); err != nil || !reflect.DeepEqual(now, was) {
			return ErrConflict
		}
	}
	return nil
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
	for _, l := range st.linksOf(it.ID, false) {
		out.Links = append(out.Links, LinkedPlace{l.Kind, l.Name, l.Destination})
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
	return s.look(whereabouts{viewer: viewer, item: id})
}

// PlaceIn is where an item in collections is kept, for viewer, or without any an item in the personal vault of owner.
func (s *Service) PlaceIn(viewer, owner string, collections []string) (Kept, error) {
	return s.look(whereabouts{viewer: viewer, owner: owner, collections: collections})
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
