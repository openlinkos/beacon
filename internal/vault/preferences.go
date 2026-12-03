package vault

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// A person's own vault preferences: when the vault locks in the console (Bitwarden's vault timeout),
// their domain rules (the global equivalent domains they exclude, and groups of their own), and their
// email forwarding services' API tokens, sealed, for the username generator (forward.go). They
// sit under the signed head like the rows that decide who may do what, since the domain rules decide
// on which sites a login is offered; a row is bound to the account by when it was made, so that an
// account made again under the same name starts afresh.

// Lock timeouts: how long without activity in the console before the vault locks. There is no
// "never": secrets always need an unlock that lasts.
const (
	LockOnRestart      = "browser_restart" // until the browser restarts
	DefaultLockTimeout = "15m"
)

// LockTimeouts are the timeouts a person may choose, shortest first.
var LockTimeouts = []string{"1m", "5m", "15m", "30m", "1h", "4h", LockOnRestart}

// lockDuration is how long the timeout t lets the vault stay unlocked without activity; 0 for
// LockOnRestart, which lasts while the browser and the console session do.
func lockDuration(t string) time.Duration {
	if t == LockOnRestart {
		return 0
	}
	d, err := time.ParseDuration(t)
	if err != nil || !slices.Contains(LockTimeouts, t) {
		d, _ = time.ParseDuration(DefaultLockTimeout)
	}
	return d
}

const prefsKey = "p/"

// prefsRow is a person's preferences as the signed head keeps them.
type prefsRow struct {
	User        string                  `json:"user"`
	Account     time.Time               `json:"account_created"`
	LockTimeout string                  `json:"lock_timeout,omitempty"`
	Excluded    []string                `json:"excluded_domains,omitempty"` // global groups' ids
	Custom      [][]string              `json:"custom_domains,omitempty"`
	Forwarders  map[string]forwarderRow `json:"forwarders,omitempty"`
	Updated     time.Time               `json:"updated"`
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

func (r prefsRow) lockTimeout() string {
	if slices.Contains(LockTimeouts, r.LockTimeout) {
		return r.LockTimeout
	}
	return DefaultLockTimeout
}

// Preferences is a person's vault preferences (GET /api/v1/vault/preferences). Forwarders lists every
// email forwarding service, saying whether the person saved a token for it, never the token.
type Preferences struct {
	LockTimeout  string            `json:"lock_timeout"`
	LockTimeouts []string          `json:"lock_timeouts"`
	Equivalent   [][]string        `json:"equivalent_domains"`
	Excluded     []string          `json:"excluded_global_equivalent_domains"`
	Global       []EquivalentGroup `json:"global_equivalent_domains"`
	Forwarders   []ForwarderView   `json:"forwarders"`
}

// PreferencesInput changes a person's preferences; what is left out stays. Forwarders changes the
// services named, each to ForwarderInput, or removes one given null.
type PreferencesInput struct {
	LockTimeout *string                    `json:"lock_timeout,omitempty"`
	Equivalent  *[][]string                `json:"equivalent_domains,omitempty"`
	Excluded    *[]string                  `json:"excluded_global_equivalent_domains,omitempty"`
	Forwarders  map[string]*ForwarderInput `json:"forwarders,omitempty"`
}

func (r prefsRow) view(policy Policies) Preferences {
	out := Preferences{LockTimeout: policy.capLock(r.lockTimeout()), Equivalent: [][]string{},
		Excluded: []string{}, Global: make([]EquivalentGroup, 0, len(globalEquivalents))}
	for _, t := range LockTimeouts { // those an owner's policy allows
		if policy.capLock(t) == t {
			out.LockTimeouts = append(out.LockTimeouts, t)
		}
	}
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
	var out Preferences
	err := s.read(p, func(st *state, w who) error {
		if !w.person() {
			return ErrDenied
		}
		out = st.prefsOf(w.user).view(st.policy)
		return nil
	})
	return out, err
}

// SetPreferences changes the person's own vault preferences. Recorded, never with a token; never echoed
// to the chat. Saving or removing a forwarding service's token needs the vault unlocked in the console,
// or a recent sign-in.
func (s *Service) SetPreferences(ctx context.Context, p store.Principal, via string, in PreferencesInput) (Preferences, error) {
	if !p.Person() {
		return Preferences{}, ErrDenied
	}
	if in.Forwarders != nil {
		if p.Device() {
			return Preferences{}, ErrDenied
		}
		if err := checkForwarders(in.Forwarders); err != nil {
			return Preferences{}, err
		}
		if Lockable(p) {
			if err := s.unlocked(p); err != nil {
				return Preferences{}, err
			}
		} else if !s.recent(p) {
			return Preferences{}, ErrReauth
		}
	}
	if in.LockTimeout != nil && !slices.Contains(LockTimeouts, *in.LockTimeout) {
		return Preferences{}, inputErr("lock_timeout is " + strings.Join(LockTimeouts, ", "))
	}
	if in.LockTimeout != nil && s.Policies().capLock(*in.LockTimeout) != *in.LockTimeout {
		return Preferences{}, policyErr("an owner's policy allows a vault timeout of at most " + s.Policies().MaxLockTimeout)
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
		if in.LockTimeout != nil && *in.LockTimeout != r.lockTimeout() {
			r.LockTimeout = *in.LockTimeout
			changed = append(changed, "lock timeout "+r.LockTimeout)
		}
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
		out = r.view(st.policy)
		return nil
	})
	return out, err
}
