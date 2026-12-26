package bridge

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Who may give an agent what: scopes, the owner preset and machine access (store.MachineAccess). Nobody
// gives more than they have. A person gives all machines to an agent, which reaches no more than its owner
// does; an agent only when it has them itself; a token of its own never. A change that gives nothing new
// (it narrows, or keeps what was there) is not held to the caller.

// MachineAccessView is a machine access as the API shows it: Access is all, named or none; Everything whether
// all covers every cluster and database too; Machines the machines named; Until when the access to a named
// machine ends; Summary the same in a sentence.
type MachineAccessView struct {
	Access     string               `json:"machine_access"`
	Everything bool                 `json:"everything,omitempty"`
	Machines   []string             `json:"machines,omitempty"`
	Until      map[string]time.Time `json:"machine_until,omitempty"`
	Summary    string               `json:"machine_summary"`
}

// MachineAccess is the access the view shows.
func (v MachineAccessView) MachineAccess() store.MachineAccess {
	switch v.Access {
	case store.AccessEvery:
		return store.MachineAccess{Access: store.AccessEvery}
	case store.AccessAll:
		return store.MachineAccess{Access: store.AccessAll, Everything: v.Everything}
	}
	return store.MachineAccess{Access: store.AccessNamed, Machines: slices.Clone(v.Machines), MachineUntil: v.Until}
}

// AccessView shows a.
func AccessView(a store.MachineAccess) MachineAccessView {
	v := MachineAccessView{Access: a.Access, Everything: a.IsEverything(), Machines: slices.Clone(a.Machines), Until: a.MachineUntil, Summary: a.Summary()}
	switch {
	case a.IsEvery():
		v.Access, v.Machines, v.Until = store.AccessEvery, nil, nil
	case a.None():
		v.Access = "none"
	case !a.IsAll():
		v.Access = store.AccessNamed
	}
	return v
}

// cliActor reports whether who is beacon on the host, through the admin socket.
func cliActor(who Actor) bool { return who.Via == "cli" && who.Key == "" }

// freeVault reports whether sc is store.VaultScope given by someone who need not hold it: a person to any
// agent they manage, a token of its own with a preset, which always gives it. What an agent finds in the
// vault is only what someone grants it there, within what the giver may.
func freeVault(caller store.Principal, preset, sc string) bool {
	return sc == store.VaultScope && (caller.Person() || caller.Agent == "" && preset != store.PresetCustom)
}

// withinCaller reports whether who may give an agent this preset, or these scopes when it is custom, and
// this machine access. The command line may. Anyone else is read afresh: every scope must be one they hold
// (but see freeVault); the owner preset is given only by who administers; a machine named must be enrolled
// and one they reach. An agent gives machines only as it uses them itself: every one only when it has every
// one, each for no longer than its own access lasts, and as every account only when it may use every
// account. It changes nothing.
func (b *Bridge) withinCaller(who Actor, preset string, custom []string, access store.MachineAccess) error {
	if cliActor(who) {
		return nil
	}
	caller, ok := b.caller(who)
	if !ok {
		return fmt.Errorf("%w: you cannot grant a scope you do not hold", ErrForbidden)
	}
	for _, sc := range store.AgentScopes(preset, custom) {
		if !freeVault(caller, preset, sc) {
			if err := b.givesScope(caller, sc); err != nil {
				return err
			}
		}
	}
	if preset == store.PresetOwner && !caller.Administers() {
		return fmt.Errorf("%w: an agent with the owner role administers Beacon; only an owner, their agent with that role, or beacon on the host, gives it", ErrForbidden)
	}
	if access.IsAll() && !caller.Person() && (caller.Agent == "" || !caller.IsAll()) {
		return fmt.Errorf("%w: only a person, an agent that has it, or beacon on the host, gives access to all machines; name the machines instead", ErrForbidden)
	}
	if access.IsEverything() && caller.Agent != "" && !caller.IsEverything() {
		return fmt.Errorf("%w: access to all covers every cluster and database too, which you do not have; name the machines instead", ErrForbidden)
	}
	for _, m := range access.Machines {
		if !caller.Covers(m) {
			return fmt.Errorf("%w: you cannot grant machine %s; you do not reach it", ErrForbidden, m)
		}
		if _, enrolled := b.d.Store.Machine(m); !enrolled {
			return fmt.Errorf("%w: no machine is called %s", ErrBadInput, m)
		}
	}
	if caller.Agent != "" && !access.None() {
		if err := b.d.Store.Reach(caller).GivesAccess(access); err != nil {
			return fmt.Errorf("%w: %v", ErrForbidden, err) //nolint:errorlint // one wrapped error is enough
		}
	}
	return nil
}

// givesScope reports whether caller may give an agent scope (store.Reach.GivesScope).
func (b *Bridge) givesScope(caller store.Principal, scope string) error {
	switch err := b.d.Store.Reach(caller).GivesScope(scope); {
	case errors.Is(err, store.ErrNotHeld):
		return fmt.Errorf("%w: you cannot grant %s; you do not hold it", ErrForbidden, scope)
	case err != nil:
		return fmt.Errorf("%w: %v", ErrForbidden, err) //nolint:errorlint // one wrapped error is enough
	}
	return nil
}

// grantWidens reports whether the resulting preset, custom scopes or machine access give an agent something
// it did not already have: a scope, the owner preset, access to all machines, a machine it did not reach, or
// a longer access to one. store.VaultScope, which every preset gives, is not counted when a token of its own
// or the command line sets a preset.
func (b *Bridge) grantWidens(who Actor, before store.Agent, preset string, custom []string, access store.MachineAccess) bool {
	if preset == store.PresetOwner && before.Preset != store.PresetOwner {
		return true
	}
	caller, _ := b.caller(who)
	wanted := store.AgentScopes(before.Preset, before.Scopes)
	for _, sc := range store.AgentScopes(preset, custom) {
		if !slices.Contains(wanted, sc) && (sc != store.VaultScope || preset == store.PresetCustom || caller.ActsForPerson()) {
			return true
		}
	}
	return !access.Within(before.Live(b.now()))
}

// agentAccess is the machine access an agent is to have: a machine it named already keeps its end,
// unless access gives another or forever names it.
func (b *Bridge) agentAccess(access, before store.MachineAccess, forever []string) store.MachineAccess {
	return store.KeepEnds(access, before, forever...)
}

// accessWords names the machines an access covers, for the chat.
func (b *Bridge) accessWords(a store.MachineAccess) string {
	names := strings.Join(a.Machines, ", ")
	switch {
	case a.IsEverything():
		return b.t("all machines, clusters and databases")
	case a.IsAll():
		return b.t("all machines")
	case names == "":
		return b.t("no machines")
	}
	return names
}

// MachineChoice reads a machine access sent to the API or MCP: access is all or named, machines the
// machines named; all is every cluster and database as well (store.AllAccess). Neither sent is nil: nothing to
// change. machines alone names those machines; an empty list names none, which reaches no machine. Nothing sent
// ever means all.
func MachineChoice(access *string, machines *[]string) (*store.MachineAccess, error) {
	if access == nil && machines == nil {
		return nil, nil
	}
	var names []string
	if machines != nil {
		names = *machines
	}
	out := store.NamedAccess(names...)
	if access != nil {
		switch *access {
		case store.AccessAll:
			out = store.AllAccess()
		case store.AccessNamed:
		default:
			return nil, fmt.Errorf("%w: machine_access is %s or %s", ErrBadInput, store.AccessAll, store.AccessNamed)
		}
	}
	for _, m := range out.Machines {
		if !store.MachineName.MatchString(m) {
			return nil, fmt.Errorf("%w: machine %q: names are lower case letters, digits and dashes", ErrBadInput, m)
		}
	}
	return &out, nil
}
