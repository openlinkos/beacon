package vault

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// A person's own vault preferences: their domain rules (the global equivalent domains they exclude, and
// groups of their own), and their email forwarding services' API tokens, sealed, for the username
// generator (forward.go). They
// sit under the signed head like the rows that decide who may do what, since the domain rules decide
// on which sites a login is offered; a row is bound to the account by when it was made, so that an
// account made again under the same name starts afresh.

const prefsKey = "p/"

// prefsRow is a person's preferences as the signed head keeps them.
type prefsRow struct {
	User       string                  `json:"user"`
	Account    time.Time               `json:"account_created"`
	Excluded   []string                `json:"excluded_domains,omitempty"` // global groups' ids
	Custom     [][]string              `json:"custom_domains,omitempty"`
	Forwarders map[string]forwarderRow `json:"forwarders,omitempty"`
	Updated    time.Time               `json:"updated"`
}

// prefsOf is the person's preferences; the defaults when they have none, or theirs belonged to an
// account removed since.
func (st *state) prefsOf(user string) prefsRow {
	r := prefsRow{User: user}
	key := prefsKey + user
	if _, named := st.h.Head.Entries[key]; !named || user == "" {
		return r
	}
	var stored prefsRow
	a := st.account(user)
	if !st.verified(key, &stored) || stored.User != user || a == nil || !a.Created.Equal(stored.Account) {
		return r
	}
	return stored
}

// Preferences is a person's vault preferences (GET /api/v1/vault/preferences). Forwarders lists every
// email forwarding service, saying whether the person saved a token for it, never the token.
type Preferences struct {
	Equivalent [][]string        `json:"equivalent_domains"`
	Excluded   []string          `json:"excluded_global_equivalent_domains"`
	Global     []EquivalentGroup `json:"global_equivalent_domains"`
	Forwarders []ForwarderView   `json:"forwarders"`
}

// PreferencesInput changes a person's preferences; what is left out stays. Forwarders changes the
// services named, each to ForwarderInput, or removes one given null.
type PreferencesInput struct {
	Equivalent *[][]string                `json:"equivalent_domains,omitempty"`
	Excluded   *[]string                  `json:"excluded_global_equivalent_domains,omitempty"`
	Forwarders map[string]*ForwarderInput `json:"forwarders,omitempty"`
}

func (r prefsRow) view() Preferences {
	out := Preferences{Equivalent: [][]string{},
		Excluded: []string{}, Global: make([]EquivalentGroup, 0, len(globalEquivalents))}
	for _, g := range r.Custom {
		out.Equivalent = append(out.Equivalent, slices.Clone(g))
	}
	out.Excluded = append(out.Excluded, r.Excluded...)
	for _, g := range globalEquivalents {
		out.Global = append(out.Global, EquivalentGroup{ID: g.ID, Domains: slices.Clone(g.Domains), Excluded: slices.Contains(r.Excluded, g.ID)})
	}
	out.Forwarders = r.forwarders()
	return out
}

// Preferences is the person's own vault preferences, with the global equivalent domains.
func (s *Service) Preferences(p store.Principal) (Preferences, error) {
	if err := personOnly(p); err != nil {
		return Preferences{}, err
	}
	var out Preferences
	err := s.read(p, func(st *state, w who) error {
		out = st.prefsOf(w.user).view()
		return nil
	})
	return out, err
}

// SetPreferences changes the person's own vault preferences. Recorded, never with a token; never echoed
// to the chat. A forwarding service's token is saved or removed in the console only.
func (s *Service) SetPreferences(ctx context.Context, p store.Principal, via string, in PreferencesInput) (Preferences, error) {
	if err := personOnly(p); err != nil {
		return Preferences{}, err
	}
	if in.Forwarders != nil {
		if p.Device() {
			return Preferences{}, ErrDenied
		}
		if err := checkForwarders(in.Forwarders); err != nil {
			return Preferences{}, err
		}
		if !inConsole(p) {
			return Preferences{}, ErrDenied
		}
	}
	var custom [][]string
	if in.Equivalent != nil {
		var err error
		if custom, err = customGroups(*in.Equivalent); err != nil {
			return Preferences{}, err
		}
	}
	var excluded []string
	if in.Excluded != nil {
		for _, id := range *in.Excluded {
			if !globalGroup(id) {
				return Preferences{}, inputErr("there is no global group of equivalent domains called " + quoteName(id))
			}
			if !slices.Contains(excluded, id) {
				excluded = append(excluded, id)
			}
		}
		slices.Sort(excluded)
	}
	var out Preferences
	err := s.write(ctx, &p, func(st *state, w who) error {
		a := st.account(w.user)
		if !w.person() || a == nil {
			return ErrDenied
		}
		r := st.prefsOf(w.user)
		r.User, r.Account, r.Updated = w.user, a.Created, st.now
		var changed []string
		if in.Equivalent != nil && !slices.EqualFunc(custom, r.Custom, slices.Equal) {
			r.Custom = custom
			changed = append(changed, "groups of equivalent domains of their own: "+strconv.Itoa(len(custom)))
		}
		if in.Excluded != nil && !slices.Equal(excluded, r.Excluded) {
			r.Excluded = excluded
			words := "none"
			if len(excluded) > 0 {
				words = strings.Join(excluded, ", ")
			}
			changed = append(changed, "global equivalent domains excluded: "+words)
		}
		if in.Forwarders != nil {
			more, err := s.setForwarders(&r, w.user, in.Forwarders)
			if err != nil {
				return err
			}
			changed = append(changed, more...)
		}
		if len(changed) > 0 {
			if err := st.save(prefsKey+w.user, r); err != nil {
				return err
			}
			st.record(w.event(via, "vault.preferences", w.user, strings.Join(changed, "; ")))
		}
		out = r.view()
		return nil
	})
	return out, err
}
