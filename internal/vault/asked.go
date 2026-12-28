package vault

import (
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

// What a request for a vault grant needs to know (package api, access_requests.go): who could give it, by the very
// checks that giving it makes (CreateGrant), and whether the agent holds it already. An agent asks for an item or a
// collection by its id or by its name, as its instructions have it, and is never told whether there is one: the name
// is looked up among what whoever would give it manages, and only they are told. An agent that is shown the directory
// (directory.go) hears at once of an item that is not in it, as it sees there what there is.

// AskedGrant is a grant that p may give, with the id of what it is on and its name.
type AskedGrant struct {
	GrantInput
	Name string
}

// MayGrant reports whether p may give in now, but for a person's recent sign-in, which giving it asks for. Its ItemID
// or CollectionID may be a name. It changes nothing.
func (s *Service) MayGrant(p store.Principal, in GrantInput) (out AskedGrant, err error) {
	if err := in.check(); err != nil {
		return out, err
	}
	err = s.read(p, func(st *state, w who) error {
		out, err = st.askedGrant(w, in)
		return err
	})
	return out, err
}

// PersonMayGrant is MayGrant for a person who is not there to ask: whether they are to be told of a request, and by
// which name.
func (s *Service) PersonMayGrant(username string, in GrantInput) (out AskedGrant, may bool) {
	may = in.check() == nil && s.glance(func(st *state) bool {
		w, ok := s.personWho(st.tx, username)
		if !ok {
			return false
		}
		var err error
		out, err = st.askedGrant(w, in)
		return err == nil
	})
	return out, may
}

// AskedItem is the id of the item p, an agent, asks for by its id or its name, when it is shown the directory: one of
// those there, or one it holds and wants more of. ErrNotFound when none is, ErrInput when several are called that.
// Without the directory it is item as p wrote it, whether there is one or not.
func (s *Service) AskedItem(p store.Principal, item string) (string, error) {
	id := item
	err := s.read(p, func(st *state, w who) error {
		if w.agent == nil || !w.agent.Directory {
			return nil
		}
		var found []string
		st.eachItem(func(it *itemRow) {
			if (it.ID == item || strings.EqualFold(it.Name, item)) && it.Deleted.IsZero() && (st.visible(w, it) || st.inDirectory(w, it)) {
				found = append(found, it.ID)
			}
		})
		switch {
		case slices.Contains(found, item):
		case len(found) == 0:
			return ErrNotFound
		case len(found) > 1:
			return inputErr("several items are called " + quoteName(item) + "; ask for one by its id")
		default:
			id = found[0]
		}
		return nil
	})
	return id, err
}

// AskedName is the name of what a grant asked for is on, for p who sees it, an agent by the directory too; "" for
// anybody else.
func (s *Service) AskedName(p store.Principal, in GrantInput) (name string) {
	_ = s.read(p, func(st *state, w who) error {
		if it := st.item(in.ItemID); it != nil && !st.borrowed(w, it) && (st.visible(w, it) || st.inDirectory(w, it)) {
			name = it.Name
		} else if c := st.colls[in.CollectionID]; c != nil && st.collAccess(w, in.CollectionID).sees() {
			name = c.Name
		}
		return nil
	})
	return name
}

// AgentHolds reports whether in's agent holds already, for as long, what in would give it. It is Beacon's own look at an
// agent that is not there itself, and tells of what that agent sees and nothing else.
func (s *Service) AgentHolds(in GrantInput) bool {
	return in.check() == nil && s.glance(func(st *state) bool {
		p, a, ok := s.d.Store.TeamAgent(st.tx, in.Agent)
		if !ok || !p.Has(UseScope) {
			return false
		}
		w := who{p: p, user: p.User, agent: &a, owner: s.administers(p, s.groupsOf(st.tx, p.User))}
		on := target{item: in.ItemID, collection: in.CollectionID}
		if in.Personal {
			on.owner = w.user
		}
		if !in.Personal {
			found := st.called(on, func(t target) bool { a, _, _ := st.targetHold(w, t); return a.sees() })
			if len(found) != 1 {
				return false
			}
			on = found[0]
		}
		held, by, _ := st.targetHold(w, on)
		return modeAccess(in.Mode)&^held == 0 && (by == nil || !in.Until.After(by.Until))
	})
}

// glance runs fn on the vault as it is now, for nobody in particular; false when it cannot be read.
func (s *Service) glance(fn func(*state) bool) (yes bool) {
	s.mu.Lock()
	err := s.repairAnchor()
	s.mu.Unlock()
	if err != nil {
		return false
	}
	_ = s.d.Store.Storage().View(func(tx kv.Tx) error {
		st, err := s.newState(tx)
		if err == nil {
			yes = fn(st)
		}
		return err
	})
	return yes
}

// askedGrant is in as w may give it, with a name in place of an id looked up.
func (st *state) askedGrant(w who, in GrantInput) (AskedGrant, error) {
	if !in.Personal {
		on := target{item: in.ItemID, collection: in.CollectionID}
		found := st.called(on, func(t target) bool { a, _, _ := st.targetHold(w, t); return a.canManage() })
		switch {
		case len(found) > 1:
			return AskedGrant{}, inputErr("several you manage are called " + quoteName(in.ItemID+in.CollectionID) + "; give one of them on its own page")
		case len(found) == 1:
			in.ItemID, in.CollectionID = found[0].item, found[0].collection
		}
	}
	on, _, err := st.mayGrant(w, in)
	if err != nil {
		return AskedGrant{}, err
	}
	out := AskedGrant{GrantInput: in}
	if it := st.item(on.item); it != nil {
		out.Name = it.Name
	} else if c := st.colls[on.collection]; c != nil {
		out.Name = c.Name
	}
	return out, nil
}

// called is on itself when it names an id there is, and else every item outside the trash, or every collection, of
// that name, in capitals or not, for which held says yes.
func (st *state) called(on target, held func(target) bool) (out []target) {
	if on.item != "" {
		if st.item(on.item) != nil {
			return []target{on}
		}
		st.eachItem(func(it *itemRow) {
			if t := (target{item: it.ID}); strings.EqualFold(it.Name, on.item) && it.Deleted.IsZero() && held(t) {
				out = append(out, t)
			}
		})
		return out
	}
	if st.colls[on.collection] != nil {
		return []target{on}
	}
	for id, c := range st.colls {
		if t := (target{collection: id}); strings.EqualFold(c.Name, on.collection) && held(t) {
			out = append(out, t)
		}
	}
	return out
}
