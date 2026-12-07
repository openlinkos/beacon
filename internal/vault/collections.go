package vault

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Member kinds.
const (
	MemberPerson = "person"
	MemberGroup  = "group"
)

// Member is a person or a group in a collection, with a permission.
type Member struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Permission string `json:"permission"`
}

// Collection is a shared set of items. Owners manage every collection; members get their permission.
type Collection struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Members     []Member  `json:"members"`
	Version     int64     `json:"version"`
	Created     time.Time `json:"created"`
	CreatedBy   string    `json:"created_by,omitempty"`
	Updated     time.Time `json:"updated"`
}

// CollectionView is a collection as a person sees it.
type CollectionView struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Members     []Member  `json:"members"`
	Permission  string    `json:"permission"`
	Items       int       `json:"items"`
	Revision    int64     `json:"revision"`
	CreatedAt   time.Time `json:"created_at"`
	CreatedBy   string    `json:"created_by,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// CollectionInput creates or changes a collection. Members, when given, replace the members. A new name
// with RenameNested renames the collections nested under the old one, as Bitwarden nests them by name,
// those the caller manages: renaming Ops to Operations makes Ops/Databases Operations/Databases.
type CollectionInput struct {
	Name         *string   `json:"name,omitempty"`
	Description  *string   `json:"description,omitempty"`
	Members      *[]Member `json:"members,omitempty"`
	RenameNested bool      `json:"rename_nested,omitempty"`
	Revision     int64     `json:"revision,omitempty"`
}

// nestedUnder names the collections w sees that are nested under collection id by name: "Ops/Databases"
// and "Ops/Web/Prod" under "Ops". A parent's permission gives nothing in them; each keeps its own.
func (st *state) nestedUnder(w who, id string) map[string]bool {
	out := map[string]bool{}
	parent := st.colls[id]
	if parent == nil {
		return out
	}
	for _, c := range st.colls {
		if c.ID != id && strings.HasPrefix(c.Name, parent.Name+"/") && st.collAccess(w, c.ID).sees() {
			out[c.ID] = true
		}
	}
	return out
}

func (st *state) collView(w who, c *Collection) CollectionView {
	n := 0
	st.eachItem(func(it *itemRow) {
		if it.Deleted.IsZero() && slices.Contains(it.Collections, c.ID) {
			n++
		}
	})
	ms := slices.Clone(c.Members)
	if ms == nil {
		ms = []Member{}
	}
	return CollectionView{ID: c.ID, Name: c.Name, Description: c.Description, Members: ms, Permission: permName(st.collAccess(w, c.ID)),
		Items: n, Revision: c.Version, CreatedAt: c.Created, CreatedBy: c.CreatedBy, UpdatedAt: c.Updated}
}

// Collections lists the collections p is in (an owner: all of them), by name.
func (s *Service) Collections(p store.Principal) ([]CollectionView, error) {
	out := []CollectionView{}
	err := s.read(p, func(st *state, w who) error {
		if !w.person() {
			return ErrDenied
		}
		for _, c := range st.colls {
			if st.collAccess(w, c.ID).sees() {
				out = append(out, st.collView(w, c))
			}
		}
		return nil
	})
	slices.SortFunc(out, func(a, b CollectionView) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, err
}

// Collection returns one collection p is in.
func (s *Service) Collection(p store.Principal, id string) (CollectionView, error) {
	var out CollectionView
	err := s.read(p, func(st *state, w who) error {
		c := st.colls[id]
		if !w.person() || c == nil || !st.collAccess(w, id).sees() {
			return ErrNotFound
		}
		out = st.collView(w, c)
		return nil
	})
	return out, err
}

func (s *Service) checkMembers(ms []Member) ([]Member, error) {
	if len(ms) > 500 {
		return nil, inputErr("a collection has at most 500 members")
	}
	out := []Member{}
	seen := map[string]bool{}
	g := s.groups()
	for _, m := range ms {
		m.Name = strings.TrimSpace(m.Name)
		if accessOf(m.Permission) == accessNone {
			return nil, inputErr("a member's permission is view_without_secrets, view, edit or manage")
		}
		switch m.Kind {
		case MemberPerson:
			if _, ok := s.d.Store.Account(m.Name); !ok {
				return nil, inputErr("there is no person called " + quoteName(m.Name))
			}
		case MemberGroup:
			if g == nil || !g.GroupExists(m.Name) {
				return nil, inputErr("there is no group called " + quoteName(m.Name))
			}
		default:
			return nil, inputErr("a member's kind is person or group")
		}
		if seen[m.Kind+"\x00"+m.Name] {
			return nil, inputErr("a member is listed twice")
		}
		seen[m.Kind+"\x00"+m.Name] = true
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Member) int {
		if n := strings.Compare(a.Kind, b.Kind); n != 0 {
			return n
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

func quoteName(s string) string {
	if !lineOK(s, 64) {
		return "that"
	}
	return `"` + s + `"`
}

func collectionFields(in CollectionInput, c *Collection) error {
	if in.Name != nil {
		name, err := validName(*in.Name)
		if err != nil {
			return err
		}
		c.Name = name
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if !textOK(d, 2000) {
			return inputErr("a description is at most 2000 bytes of text")
		}
		c.Description = d
	}
	return nil
}

// CreateCollection makes a collection; only an owner may.
func (s *Service) CreateCollection(ctx context.Context, p store.Principal, via string, in CollectionInput) (CollectionView, error) {
	c := Collection{ID: newID(), Version: 1}
	if in.Name == nil {
		return CollectionView{}, inputErr("give the collection a name")
	}
	if err := collectionFields(in, &c); err != nil {
		return CollectionView{}, err
	}
	if in.Members != nil {
		ms, err := s.checkMembers(*in.Members)
		if err != nil {
			return CollectionView{}, err
		}
		c.Members = ms
	}
	var out CollectionView
	err := s.write(ctx, &p, func(st *state, w who) error {
		if !w.person() || !w.owner {
			return ErrDenied
		}
		c.Created, c.Updated, c.CreatedBy = st.now, st.now, w.name()
		st.colls[c.ID] = &c
		if err := st.save(collectionKey+c.ID, c); err != nil {
			return err
		}
		st.record(w.event(via, "vault.collection.create", c.ID, c.Name))
		st.tell(i18n.T(st.lang, "%s created vault collection %s via %s", w.name(), c.Name, via))
		out = st.collView(w, &c)
		return nil
	})
	return out, err
}

// UpdateCollection renames a collection or replaces its members; it needs manage there.
func (s *Service) UpdateCollection(ctx context.Context, p store.Principal, via, id string, in CollectionInput) (CollectionView, error) {
	var members []Member
	if in.Members != nil {
		var err error
		if members, err = s.checkMembers(*in.Members); err != nil {
			return CollectionView{}, err
		}
	}
	var out CollectionView
	err := s.write(ctx, &p, func(st *state, w who) error {
		old := st.colls[id]
		if !w.person() || old == nil || !st.collAccess(w, id).sees() {
			return ErrNotFound
		}
		if !st.collAccess(w, id).canManage() {
			return ErrDenied
		}
		if in.Revision != old.Version {
			return ErrConflict
		}
		c := *old
		if err := collectionFields(in, &c); err != nil {
			return err
		}
		detail := c.Name
		if in.Members != nil {
			c.Members = members
			detail += ": " + memberWords(members)
		}
		if in.RenameNested && c.Name != old.Name {
			if err := st.renameNested(w, via, id, c.Name); err != nil {
				return err
			}
		}
		c.Version++
		c.Updated = st.now
		st.colls[id] = &c
		if err := st.save(collectionKey+id, c); err != nil {
			return err
		}
		st.record(w.event(via, "vault.collection.update", id, detail))
		st.tell(i18n.T(st.lang, "%s changed vault collection %s via %s", w.name(), detail, via))
		out = st.collView(w, &c)
		return nil
	})
	return out, err
}

// renameNested gives the collections nested under collection id, as it is named before its change, the
// name to instead; each is recorded as a change of its own. Those w does not manage keep their names.
func (st *state) renameNested(w who, via, id, to string) error {
	from := st.colls[id].Name
	for _, nid := range slices.Sorted(maps.Keys(st.nestedUnder(w, id))) {
		if !st.collAccess(w, nid).canManage() {
			continue
		}
		c := *st.colls[nid]
		name, err := validName(to + strings.TrimPrefix(c.Name, from))
		if err != nil {
			return inputErr("a collection nested under it would have a name longer than 200 characters")
		}
		c.Name, c.Version, c.Updated = name, c.Version+1, st.now
		st.colls[nid] = &c
		if err := st.save(collectionKey+nid, c); err != nil {
			return err
		}
		st.record(w.event(via, "vault.collection.update", nid, name))
		st.tell(i18n.T(st.lang, "%s changed vault collection %s via %s", w.name(), name, via))
	}
	return nil
}

func memberWords(ms []Member) string {
	parts := make([]string, 0, len(ms))
	for _, m := range ms {
		parts = append(parts, m.Kind+" "+m.Name+" "+m.Permission)
	}
	if len(parts) == 0 {
		return "no members"
	}
	return strings.Join(parts, ", ")
}

// DeleteCollection deletes a collection that no item depends on alone; its grants go with it.
func (s *Service) DeleteCollection(ctx context.Context, p store.Principal, via, id string) error {
	return s.write(ctx, &p, func(st *state, w who) error {
		c := st.colls[id]
		if !w.person() || c == nil || !st.collAccess(w, id).sees() {
			return ErrNotFound
		}
		if !st.collAccess(w, id).canManage() {
			return ErrDenied
		}
		var lonely bool
		var shared []*itemRow
		st.eachItem(func(it *itemRow) {
			if slices.Contains(it.Collections, id) {
				if len(it.Collections) == 1 {
					lonely = true
				}
				shared = append(shared, it)
			}
		})
		if lonely {
			return ErrNotEmpty
		}
		for _, it := range shared {
			next := *it
			next.Collections = slices.DeleteFunc(slices.Clone(it.Collections), func(c string) bool { return c == id })
			next.Version++
			next.Updated, next.UpdatedBy = st.now, w.name()
			if err := st.saveItem(&next); err != nil {
				return err
			}
		}
		for gid, g := range st.grants {
			if g.Collection == id {
				st.drop(grantKey + gid)
				delete(st.grants, gid)
			}
		}
		delete(st.colls, id)
		st.drop(collectionKey + id)
		st.record(w.event(via, "vault.collection.delete", id, c.Name))
		st.tell(i18n.T(st.lang, "%s deleted vault collection %s via %s", w.name(), c.Name, via))
		return nil
	})
}
