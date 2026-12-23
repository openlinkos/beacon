package vault

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Grant gives one agent (by name, owner and creation, so a new agent of the same name gets nothing) an
// item or a whole collection, in use or read mode, until a time. The agent never gets more than its
// owner's own permission there, measured at each request.
type Grant struct {
	ID           string    `json:"id"`
	Agent        string    `json:"agent"`
	Owner        string    `json:"owner"`
	AgentCreated time.Time `json:"agent_created"`
	Item         string    `json:"item,omitempty"`
	Collection   string    `json:"collection,omitempty"`
	Mode         string    `json:"mode"`
	Until        time.Time `json:"until"`
	Created      time.Time `json:"created"`
	CreatedBy    string    `json:"created_by,omitempty"`
}

func (g *Grant) matches(a *store.Agent) bool {
	return g.Agent == a.Name && g.Owner == a.Owner && g.AgentCreated.Equal(a.Created)
}

// GrantView is a grant as a person sees it.
type GrantView struct {
	ID             string    `json:"id"`
	Agent          string    `json:"agent"`
	Owner          string    `json:"owner"`
	ItemID         string    `json:"item_id,omitempty"`
	ItemName       string    `json:"item_name,omitempty"`
	CollectionID   string    `json:"collection_id,omitempty"`
	CollectionName string    `json:"collection_name,omitempty"`
	Mode           string    `json:"mode"`
	Until          time.Time `json:"until"`
	Expired        bool      `json:"expired"`
	CreatedAt      time.Time `json:"created_at"`
	CreatedBy      string    `json:"created_by,omitempty"`
}

// GrantInput gives an agent an item or a collection.
type GrantInput struct {
	Agent        string    `json:"agent"`
	ItemID       string    `json:"item_id,omitempty"`
	CollectionID string    `json:"collection_id,omitempty"`
	Mode         string    `json:"mode"`
	Until        time.Time `json:"until"`
}

// GrantFilter narrows a list of grants.
type GrantFilter struct {
	Item, Collection, Agent string
}

func (st *state) grantView(g *Grant) GrantView {
	v := GrantView{ID: g.ID, Agent: g.Agent, Owner: g.Owner, ItemID: g.Item, CollectionID: g.Collection, Mode: g.Mode,
		Until: g.Until, Expired: !st.now.Before(g.Until), CreatedAt: g.Created, CreatedBy: g.CreatedBy}
	if it := st.item(g.Item); it != nil {
		v.ItemName = it.Name
	}
	if c := st.colls[g.Collection]; c != nil {
		v.CollectionName = c.Name
	}
	return v
}

// targetAccess is what w may do with what g (or an input) names.
func (st *state) targetAccess(w who, item, collection string) (access, bool) {
	if item != "" {
		it := st.item(item)
		if it == nil {
			return accessNone, false
		}
		return st.itemAccess(w, it), true
	}
	if st.colls[collection] == nil {
		return accessNone, false
	}
	return st.collAccess(w, collection), true
}

// Grants lists the grants p manages, and those given to p's own agents.
func (s *Service) Grants(p store.Principal, f GrantFilter) ([]GrantView, error) {
	out := []GrantView{}
	err := s.read(p, func(st *state, w who) error {
		if !w.person() {
			return ErrDenied
		}
		for _, g := range st.grants {
			if f.Item != "" && g.Item != f.Item || f.Collection != "" && g.Collection != f.Collection || f.Agent != "" && g.Agent != f.Agent {
				continue
			}
			if a, _ := st.targetAccess(w, g.Item, g.Collection); a.canManage() || g.Owner == w.user {
				out = append(out, st.grantView(g))
			}
		}
		return nil
	})
	slices.SortFunc(out, func(a, b GrantView) int {
		if n := strings.Compare(a.Agent, b.Agent); n != 0 {
			return n
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	return out, err
}

// noAgent refuses a name no agent has, whether or not an agent could have it.
func noAgent(name string) error { return inputErr("there is no agent called " + quoteName(name)) }

// CreateGrant gives an agent an item or a collection; it needs manage there and a recent sign-in, and
// the agent's owner must have the permission the mode needs. A grant to the same agent on the same
// thing is replaced.
func (s *Service) CreateGrant(ctx context.Context, p store.Principal, via string, in GrantInput) (GrantView, error) {
	in.Mode = strings.ToLower(strings.TrimSpace(in.Mode))
	if in.Mode == "" {
		in.Mode = ModeUse
	}
	switch {
	case in.Mode != ModeUse && in.Mode != ModeRead:
		return GrantView{}, inputErr("the mode is use or read")
	case (in.ItemID == "") == (in.CollectionID == ""):
		return GrantView{}, inputErr("grant either an item_id or a collection_id")
	case in.Agent == "":
		return GrantView{}, inputErr("name an agent")
	case store.ValidAgentName(in.Agent) != nil:
		return GrantView{}, noAgent(in.Agent)
	}
	if !p.Person() {
		return GrantView{}, ErrDenied
	}
	if !s.recent(p) {
		return GrantView{}, ErrReauth
	}
	var out GrantView
	err := s.write(ctx, &p, func(st *state, w who) error {
		mine, found := st.targetAccess(w, in.ItemID, in.CollectionID)
		if !found || !mine.sees() {
			return ErrNotFound
		}
		if !mine.canManage() {
			return ErrDenied
		}
		if it := st.item(in.ItemID); it != nil && !it.Deleted.IsZero() {
			return inputErr("restore the item from the trash before granting it")
		}
		if !in.Until.After(st.now) || in.Until.After(st.now.Add(MaxGrant)) {
			return inputErr("a grant ends in the future, within 365 days")
		}
		recipient, a, ok := s.d.Store.TeamAgent(st.tx, in.Agent)
		if !ok {
			return noAgent(in.Agent)
		}
		if !recipient.Has(UseScope) {
			return inputErr("the agent needs the secrets:use scope: every preset gives it, and a custom agent must choose it")
		}
		owner, ok := s.personWho(st.tx, a.Owner)
		// use needs the owner to see the item; read, to see its secrets too
		if oa, _ := st.targetAccess(owner, in.ItemID, in.CollectionID); !ok || !oa.sees() || in.Mode == ModeRead && !oa.canSecrets() {
			return inputErr("the agent's owner cannot see this themselves, so their agent cannot either")
		}
		for id, g := range st.grants {
			if g.Agent == a.Name && g.Item == in.ItemID && g.Collection == in.CollectionID {
				st.drop(grantKey + id)
				delete(st.grants, id)
			}
		}
		g := &Grant{ID: newID(), Agent: a.Name, Owner: a.Owner, AgentCreated: a.Created, Item: in.ItemID, Collection: in.CollectionID,
			Mode: in.Mode, Until: in.Until.UTC().Truncate(time.Second), Created: st.now, CreatedBy: w.name()}
		st.grants[g.ID] = g
		if err := st.save(grantKey+g.ID, g); err != nil {
			return err
		}
		out = st.grantView(g)
		target, mark := st.grantTarget(g, out)
		detail := a.Name + " " + g.Mode + " until " + g.Until.Format(time.RFC3339) + " on "
		st.record(marked(w.event(via, "vault.grant.create", g.ID, detail+target), mark))
		if mark == store.VaultOpen {
			target = i18n.T(st.lang, "a personal item")
		}
		st.tell(i18n.T(st.lang, "%s let agent %s %s %s until %s via %s", w.name(), a.Name, g.Mode, target, g.Until.Format(time.RFC3339), via))
		return nil
	})
	return out, err
}

// personalItem is what the audit log and the chat call an item in someone's own vault.
const personalItem = "a personal item"

// grantTarget is what the audit log says a grant is on, with the entry's mark.
func (st *state) grantTarget(g *Grant, v GrantView) (target, mark string) {
	if it := st.item(g.Item); g.Item != "" && (it == nil || it.Owner != "") {
		return personalItem, store.VaultOpen
	}
	return v.ItemName + v.CollectionName, store.VaultShared
}

// RevokeGrant ends a grant at once: whoever manages what it names, or the agent's owner, may.
func (s *Service) RevokeGrant(ctx context.Context, p store.Principal, via, id string) error {
	return s.write(ctx, &p, func(st *state, w who) error {
		g := st.grants[id]
		if !w.person() || g == nil {
			return ErrNotFound
		}
		if a, _ := st.targetAccess(w, g.Item, g.Collection); !a.canManage() && g.Owner != w.user {
			return ErrNotFound
		}
		v := st.grantView(g)
		st.drop(grantKey + id)
		delete(st.grants, id)
		target, mark := st.grantTarget(g, v)
		st.record(marked(w.event(via, "vault.grant.revoke", id, g.Agent+" on "+target), mark))
		if mark == store.VaultOpen {
			target = i18n.T(st.lang, "a personal item")
		}
		st.tell(i18n.T(st.lang, "%s revoked agent %s's access to %s via %s", w.name(), g.Agent, target, via))
		return nil
	})
}
