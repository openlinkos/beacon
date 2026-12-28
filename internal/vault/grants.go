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
// item, a whole collection or the personal vault of its owner, in one of four modes, until a time. The
// agent never gets more than its owner's own permission there, measured at each request.
type Grant struct {
	ID           string    `json:"id"`
	Agent        string    `json:"agent"`
	Owner        string    `json:"owner"`
	AgentCreated time.Time `json:"agent_created"`
	Item         string    `json:"item,omitempty"`
	Collection   string    `json:"collection,omitempty"`
	// Personal opens the personal vault of Owner, the agent's own person: a grant names nobody else's.
	Personal  bool      `json:"personal,omitempty"`
	Mode      string    `json:"mode"`
	Until     time.Time `json:"until"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"created_by,omitempty"`
}

func (g *Grant) matches(a *store.Agent) bool {
	return g.Agent == a.Name && g.Owner == a.Owner && g.AgentCreated.Equal(a.Created)
}

// GrantView is a grant as whoever lists it sees it: with the name of its item or collection only while they
// see that themselves.
type GrantView struct {
	ID             string    `json:"id"`
	Agent          string    `json:"agent"`
	Owner          string    `json:"owner"`
	ItemID         string    `json:"item_id,omitempty"`
	ItemName       string    `json:"item_name,omitempty"`
	CollectionID   string    `json:"collection_id,omitempty"`
	CollectionName string    `json:"collection_name,omitempty"`
	Personal       bool      `json:"personal,omitempty"` // the personal vault of Owner
	Mode           string    `json:"mode"`
	Until          time.Time `json:"until"`
	Expired        bool      `json:"expired"`
	CreatedAt      time.Time `json:"created_at"`
	CreatedBy      string    `json:"created_by,omitempty"`
	// LastUsed is when the agent last did something it held by this grant that is recorded: used, read or
	// changed an item. Looking at a list is none. Never: nothing.
	LastUsed time.Time `json:"last_used,omitzero"`
}

// GrantInput gives an agent an item, a collection or (Personal) the personal vault of its owner.
type GrantInput struct {
	Agent        string    `json:"agent"`
	ItemID       string    `json:"item_id,omitempty"`
	CollectionID string    `json:"collection_id,omitempty"`
	Personal     bool      `json:"personal,omitempty"`
	Mode         string    `json:"mode"`
	Until        time.Time `json:"until"`
}

// GrantFilter narrows a list of grants.
type GrantFilter struct {
	Item, Collection, Agent string
	Personal                bool // only grants on the personal vault of p's person
}

// grantView is g for someone who sees what it is on, or not: a grant is listed after its end, and after its
// agent's owner lost their access, and then tells no name its target has now.
func (st *state) grantView(g *Grant, sees bool) GrantView {
	v := GrantView{ID: g.ID, Agent: g.Agent, Owner: g.Owner, ItemID: g.Item, CollectionID: g.Collection, Personal: g.Personal, Mode: g.Mode,
		Until: g.Until, Expired: !st.now.Before(g.Until), CreatedAt: g.Created, CreatedBy: g.CreatedBy, LastUsed: st.lastUsed(g.ID)}
	if sees {
		v.ItemName, v.CollectionName = st.grantNames(g)
	}
	return v
}

// lastUsed is when the grant with this id was last used; the zero time for never.
func (st *state) lastUsed(id string) time.Time {
	t, _ := time.Parse(time.RFC3339, string(st.tx.Get(grantUsed, []byte(id))))
	return t
}

// touchGrants notes the time on the grants by which agent w held what it did in this transaction, as its
// audit records name it. An agent that holds something by its role uses no grant.
func (st *state) touchGrants(w who) error {
	if w.agent == nil {
		return nil
	}
	for _, e := range st.audit {
		var g *Grant
		switch aboutOf(store.AuditEntry{Action: e.Action, Target: e.Object}) {
		case aboutItem:
			if it := st.item(e.Object); it != nil {
				_, g = st.itemHold(w, it)
			}
		case aboutCollection:
			_, g = st.collHold(w, e.Object)
		}
		if g != nil {
			if err := st.tx.Put(grantUsed, []byte(g.ID), []byte(st.now.Format(time.RFC3339))); err != nil {
				return err
			}
		}
	}
	return nil
}

// grantNames are the names of the item and the collection g is on, as they are now.
func (st *state) grantNames(g *Grant) (item, collection string) {
	if it := st.item(g.Item); it != nil {
		item = it.Name
	}
	if c := st.colls[g.Collection]; c != nil {
		collection = c.Name
	}
	return item, collection
}

// target is what a grant is on.
type target struct {
	item, collection string
	owner            string // whose personal vault, for a grant on one
}

func (g *Grant) target() target {
	t := target{item: g.Item, collection: g.Collection}
	if g.Personal {
		t.owner = g.Owner
	}
	return t
}

// targetHold is what w may do with t, with the grant an agent holds it by; false when there is no t.
func (st *state) targetHold(w who, t target) (access, *Grant, bool) {
	switch {
	case t.owner != "":
		if t.owner != w.user {
			return accessNone, nil, true
		}
		a, by := st.vaultHold(w)
		return a, by, true
	case t.item != "":
		it := st.item(t.item)
		if it == nil {
			return accessNone, nil, false
		}
		a, by := st.itemHold(w, it)
		return a, by, true
	case st.colls[t.collection] == nil:
		return accessNone, nil, false
	}
	a, by := st.collHold(w, t.collection)
	return a, by, true
}

// Grants lists the grants on what p manages, and those given to p: to a person's own agents, or to the
// agent itself.
func (s *Service) Grants(p store.Principal, f GrantFilter) ([]GrantView, error) {
	out := []GrantView{}
	err := s.read(p, func(st *state, w who) error {
		for _, g := range st.grants {
			if f.Item != "" && g.Item != f.Item || f.Collection != "" && g.Collection != f.Collection || f.Agent != "" && g.Agent != f.Agent ||
				f.Personal && (!g.Personal || g.Owner != w.user) {
				continue
			}
			if a, _, _ := st.targetHold(w, g.target()); a.canManage() || w.given(g) {
				out = append(out, st.grantView(g, a.sees()))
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

// given reports whether g was given to w: to one of a person's own agents, or to the agent itself.
func (w who) given(g *Grant) bool {
	if w.agent != nil {
		return g.matches(w.agent)
	}
	return g.Owner == w.user && w.user != ""
}

// noAgent refuses a name no agent has, whether or not an agent could have it.
func noAgent(name string) error { return inputErr("there is no agent called " + quoteName(name)) }

// CreateGrant gives an agent an item, a collection or its owner's personal vault. It needs manage there,
// and of a person a recent sign-in; the agent's owner must have the permission the mode needs. An agent
// gives no more than it holds: no mode above its own there, for no longer than its own grant lasts, and
// nothing to itself. A personal vault opens to its own person's agents alone, by them or by an agent of
// theirs that manages it. A grant to the same agent on the same thing is replaced.
func (s *Service) CreateGrant(ctx context.Context, p store.Principal, via string, in GrantInput) (GrantView, error) {
	if err := in.check(); err != nil {
		return GrantView{}, err
	}
	if p.Person() && !s.recent(p) {
		return GrantView{}, ErrReauth
	}
	var out GrantView
	err := s.write(ctx, &p, func(st *state, w who) error {
		on, a, err := st.mayGrant(w, in)
		if err != nil {
			return err
		}
		for id, g := range st.grants {
			if g.Agent == a.Name && g.target() == on {
				st.drop(grantKey + id)
				delete(st.grants, id)
			}
		}
		g := &Grant{ID: newID(), Agent: a.Name, Owner: a.Owner, AgentCreated: a.Created, Item: in.ItemID, Collection: in.CollectionID, Personal: in.Personal,
			Mode: in.Mode, Until: in.Until.UTC().Truncate(time.Second), Created: st.now, CreatedBy: w.name()}
		st.grants[g.ID] = g
		if err := st.save(grantKey+g.ID, g); err != nil {
			return err
		}
		out = st.grantView(g, true)
		name, mark := st.grantTarget(g)
		detail := a.Name + " " + g.Mode + " until " + g.Until.Format(time.RFC3339) + " on "
		st.record(marked(w.event(via, "vault.grant.create", g.ID, detail+name), mark))
		st.tell(i18n.T(st.lang, "%s gave agent %s access to %s until %s via %s: %s", w.name(), a.Name, st.grantWords(name, mark), g.Until.Format(time.RFC3339), via,
			modeWords(st.lang, g.Mode)))
		return nil
	})
	return out, err
}

// check puts the mode in its form and says what is wrong with a grant as it was sent.
func (in *GrantInput) check() error {
	in.Mode = strings.ToLower(strings.TrimSpace(in.Mode))
	if in.Mode == "" {
		in.Mode = ModeUse
	}
	named := 0
	for _, is := range []bool{in.ItemID != "", in.CollectionID != "", in.Personal} {
		if is {
			named++
		}
	}
	switch {
	case modeAccess(in.Mode) == accessNone:
		return inputErr("the mode is use, read, edit or manage")
	case named != 1:
		return inputErr("grant one of an item_id, a collection_id and personal")
	case in.Agent == "":
		return inputErr("name an agent")
	case store.ValidAgentName(in.Agent) != nil:
		return noAgent(in.Agent)
	}
	return nil
}

// mayGrant reports whether w may give the grant in, which check found well formed: what it is on, and the agent.
func (st *state) mayGrant(w who, in GrantInput) (target, store.Agent, error) {
	no := func(err error) (target, store.Agent, error) { return target{}, store.Agent{}, err }
	on, gives := target{item: in.ItemID, collection: in.CollectionID}, modeAccess(in.Mode)
	if in.Personal {
		on.owner = w.user
	}
	// whoever gives a grant manages there, and so holds every mode they may give
	mine, by, found := st.targetHold(w, on)
	switch {
	case in.Personal && !mine.canManage():
		return no(w.lacksVault(PermManage))
	case in.ItemID != "" && (!found || !mine.sees()):
		return no(w.notFound())
	case !found || !mine.sees():
		return no(ErrNotFound)
	case !mine.canManage():
		return no(w.lacks(PermManage))
	}
	if it := st.item(in.ItemID); it != nil && !it.Deleted.IsZero() {
		return no(inputErr("restore the item from the trash before granting it"))
	}
	if !in.Until.After(st.now) || in.Until.After(st.now.Add(MaxGrant)) {
		return no(inputErr("a grant ends in the future, within 365 days"))
	}
	if by != nil && in.Until.After(by.Until) {
		return no(inputErr("a grant you give ends no later than your own there, at " + by.Until.Format(time.RFC3339)))
	}
	recipient, a, ok := st.s.d.Store.TeamAgent(st.tx, in.Agent)
	if !ok {
		return no(noAgent(in.Agent))
	}
	if w.agent != nil && a.Name == w.agent.Name {
		return no(Refusal{Kind: ErrDenied, Text: "you cannot give yourself a grant" + w.p.RequestHint()})
	}
	if !recipient.Has(UseScope) {
		return no(inputErr("the agent needs the secrets:use scope: every role but auditor gives it, and a custom agent must choose it"))
	}
	if in.Personal && a.Owner != w.user {
		return no(inputErr("a personal vault opens only to its own person's agents"))
	}
	owner := st.ownerOf(&a)
	if owner == nil {
		return no(errOwnerCannot)
	}
	// use needs the owner to see the item; read, to see its secrets too; edit and manage, to edit or manage it
	if theirs, _, _ := st.targetHold(*owner, on); !theirs.sees() {
		return no(errOwnerCannot)
	} else if gives&^theirs != 0 {
		return no(inputErr("the agent's owner may only " + permWords[permName(theirs)] + " here, so their agent cannot do more"))
	}
	return on, a, nil
}

var errOwnerCannot = inputErr("the agent's owner cannot see this themselves, so their agent cannot either")

// permWords are the permissions as a refusal says them.
var permWords = map[string]string{PermViewWithoutSecrets: "view without secrets", PermView: "view", PermEdit: "edit"}

// modeWords is a mode as people read it: the collections' permission of the same reach, but for ModeUse.
func modeWords(lang i18n.Lang, mode string) string {
	switch mode {
	case ModeUse:
		return i18n.T(lang, "Use only")
	case ModeRead:
		return i18n.T(lang, "View")
	case ModeEdit:
		return i18n.T(lang, "Edit")
	}
	return i18n.T(lang, "Manage")
}

// What the audit log and the chat call something in someone's own vault, and that vault.
const (
	personalItem  = "a personal item"
	personalVault = "a personal vault"
)

// grantTarget is what the audit log says a grant is on, with the entry's mark.
func (st *state) grantTarget(g *Grant) (name, mark string) {
	if g.Personal {
		return personalVault, store.VaultOpen
	}
	if it := st.item(g.Item); g.Item != "" && (it == nil || it.Owner != "") {
		return personalItem, store.VaultOpen
	}
	item, collection := st.grantNames(g)
	return item + collection, store.VaultShared
}

// grantWords is grantTarget's name as the chat says it.
func (st *state) grantWords(name, mark string) string {
	switch {
	case mark != store.VaultOpen:
		return name
	case name == personalVault:
		return i18n.T(st.lang, "a personal vault")
	}
	return i18n.T(st.lang, "a personal item")
}

// RevokeGrant ends a grant at once: whoever manages what it names, or the agent's owner, may.
func (s *Service) RevokeGrant(ctx context.Context, p store.Principal, via, id string) error {
	return s.write(ctx, &p, func(st *state, w who) error {
		g := st.grants[id]
		if g == nil {
			return ErrNotFound
		}
		a, _, _ := st.targetHold(w, g.target())
		if !a.canManage() && (w.agent != nil || !w.given(g)) {
			if w.given(g) {
				return w.lacks(PermManage)
			}
			return ErrNotFound
		}
		st.drop(grantKey + id)
		delete(st.grants, id)
		name, mark := st.grantTarget(g)
		logged := name
		if mark == store.VaultShared && !a.sees() { // they read their own entry, and no name they may not see now
			logged = g.Item + g.Collection
		}
		st.record(marked(w.event(via, "vault.grant.revoke", id, g.Agent+" on "+logged), mark))
		st.tell(i18n.T(st.lang, "%s revoked agent %s's access to %s via %s", w.name(), g.Agent, st.grantWords(name, mark), via))
		return nil
	})
}
