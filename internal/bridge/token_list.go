package bridge

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TokenListView is a token as a list shows it: never the secret or its hash. Kind is agent (an agent's
// credential; what it may do follows the agent), machine (an enrolled probe's, host's, heartbeat's or
// another machine's), or standalone (a token of its own, made on the host). Scopes are a token of its
// own's. Current is the caller's own; Revocable says whether the caller may delete it here.
type TokenListView struct {
	Name               string    `json:"name"`
	Kind               string    `json:"kind"`
	Agent              string    `json:"agent,omitempty"`
	Owner              string    `json:"owner,omitempty"`
	Subject            string    `json:"subject,omitempty"`
	Scopes             []string  `json:"scopes"`
	Legacy             bool      `json:"legacy,omitempty"` // from before agents: an owner may make it an agent's
	*MachineAccessView           // a token of its own that reaches machines; an agent's reach is its agent's
	CreatedBy          string    `json:"created_by,omitempty"`
	Created            time.Time `json:"created"`
	Expires            time.Time `json:"expires"`
	Lifetime           string    `json:"lifetime"`
	Renewed            time.Time `json:"renewed,omitzero"`
	Expired            bool      `json:"expired"`
	Current            bool      `json:"current"`
	Revocable          bool      `json:"revocable"`
}

// tokenKind sorts a token: an agent's, a machine's or one of its own.
func tokenKind(t store.Token) string {
	switch {
	case t.Agent != "":
		return "agent"
	case t.Subject != "" || slices.ContainsFunc(store.SubjectScopes, t.Has):
		return "machine"
	}
	return "standalone"
}

// Tokens lists the tokens who may see, the newest first: an administrator every token; a person their
// agents'; an agent its own; a token of its own itself.
func (b *Bridge) Tokens(who Actor) ([]TokenListView, error) {
	admin := b.admin(who)
	p, ok := b.caller(who)
	if !ok && !admin {
		return nil, ErrForbidden
	}
	owners := map[string]string{} // agent → owner
	for _, a := range b.d.Store.Agents("") {
		owners[a.Name] = a.Owner
	}
	now := b.now()
	all := b.d.Store.Tokens()
	sort.SliceStable(all, func(i, j int) bool { return all[i].Created.After(all[j].Created) })
	out := []TokenListView{}
	for _, t := range all {
		owner := owners[t.Agent]
		switch {
		case admin:
		case p.Agent != "":
			if t.Agent != p.Agent {
				continue
			}
		case p.Person():
			if t.Agent == "" || owner != p.User {
				continue
			}
		default:
			if t.Name != p.Token {
				continue
			}
		}
		v := TokenListView{Name: t.Name, Kind: tokenKind(t), Agent: t.Agent, Owner: owner, Subject: t.Subject, Scopes: []string{},
			Legacy: store.Legacy(t), CreatedBy: t.CreatedBy, Created: t.Created, Expires: t.Expires, Lifetime: store.FormatTTL(t.Lifetime),
			Renewed: t.Renewed, Expired: !now.Before(t.Expires), Current: who.Cred == "token:"+t.Name}
		if t.Agent == "" {
			v.Scopes = slices.Clone(t.Scopes)
			if t.Has("machines:ssh") || t.Has("machines:write") {
				access := AccessView(t.Live(now))
				v.MachineAccessView = &access
			}
		}
		v.Revocable = Revocable(t) && b.mayDelete(who, t) == nil
		out = append(out, v)
	}
	return out, nil
}

// mayDelete reports whether who may delete t through DeleteToken.
func (b *Bridge) mayDelete(who Actor, t store.Token) error {
	if t.Agent != "" && b.mayRevoke(who, t) == nil {
		return nil
	}
	if err := b.mayRevokeAny(who); err != nil {
		return err
	}
	return b.mayRevoke(who, t)
}

// DeleteToken deletes a token: an agent's by the agent itself, its owner or an administrator who manages
// that owner, as on the agent's page (no machines:write needed); any other revocable token as RevokeToken
// allows.
func (b *Bridge) DeleteToken(ctx context.Context, who Actor, name string) error {
	if t, ok := b.token(name); ok && t.Agent != "" && b.mayRevoke(who, t) == nil {
		return b.revokeToken(ctx, who, name)
	}
	return b.RevokeToken(ctx, who, name)
}
