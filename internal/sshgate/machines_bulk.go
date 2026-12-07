package sshgate

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// MachinesChange is one change to several machines at once, as the console's machine list makes it for
// the machines chosen: groups to put them in or take them out of, labels to set or remove, accounts to
// add (an account template's among them) or take away, a note to give them all (empty clears theirs),
// or Remove to remove them.
type MachinesChange struct {
	Machines       []string               `json:"machines" jsonschema:"the machines, by name"`
	AddGroups      []string               `json:"add_groups,omitempty" jsonschema:"machine group IDs to put them in"`
	RemoveGroups   []string               `json:"remove_groups,omitempty" jsonschema:"machine group IDs to take them out of"`
	SetLabels      map[string]string      `json:"set_labels,omitempty" jsonschema:"labels to give them, key to value; their other labels stay"`
	RemoveLabels   []string               `json:"remove_labels,omitempty" jsonschema:"label keys to take away"`
	AddAccounts    []store.MachineAccount `json:"add_accounts,omitempty" jsonschema:"accounts to give them, each with a note on what it may do; an account a machine has already stays as it is"`
	RemoveAccounts []string               `json:"remove_accounts,omitempty" jsonschema:"account names to take away; a machine keeps at least one, and when its default goes the first left is the default"`
	Note           *string                `json:"note,omitempty" jsonschema:"a note to give each of them in place of theirs; empty clears it"`
	Template       string                 `json:"template,omitempty" jsonschema:"an account template's name: give them its account with its note, as add_accounts does"`
	Remove         bool                   `json:"remove,omitempty" jsonschema:"remove them instead"`
}

// MachineResult is what came of a change to one machine: OK, with Changed when its settings changed (a
// machine already as asked is left as it is), or the Error, with its stable Code.
type MachineResult struct {
	Machine string `json:"machine"`
	OK      bool   `json:"ok"`
	Changed bool   `json:"changed,omitempty"`
	Error   string `json:"error,omitempty"`
	Code    string `json:"code,omitempty"`
}

// maxMachinesChange is how many machines one change takes.
const maxMachinesChange = 500

// ChangeMachines makes c to each of its machines in turn, each checked exactly as the change to one
// machine is (machines:write and access to all machines; only an owner changes a core machine, and only a
// person, or beacon on the host, a machine's accounts) and recorded as its own: a new version of its
// settings with its audit entry, or its removal's. A machine refused, or changed by someone else
// meanwhile, says why in its result, and the others go on. The chat hears of the change once.
func (g *Gate) ChangeMachines(ctx context.Context, who Actor, c MachinesChange) ([]MachineResult, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	names := slices.Compact(slices.Sorted(slices.Values(c.Machines)))
	if c.Template != "" {
		t, ok := g.d.Store.AccountTemplate(c.Template)
		if !ok {
			return nil, fmt.Errorf("%w %q", ErrNoTemplate, c.Template)
		}
		c.AddAccounts = append(slices.Clone(c.AddAccounts), t.Account())
	}
	edits := len(c.AddGroups) + len(c.RemoveGroups) + len(c.SetLabels) + len(c.RemoveLabels) + len(c.AddAccounts) + len(c.RemoveAccounts)
	if c.Note != nil {
		edits++
	}
	switch {
	case len(names) == 0 || len(names) > maxMachinesChange:
		return nil, fmt.Errorf("%w: give 1 to %d machines", ErrBadInput, maxMachinesChange)
	case c.Remove && edits > 0:
		return nil, fmt.Errorf("%w: remove the machines, or change their groups, labels, accounts or note, not both", ErrBadInput)
	case !c.Remove && edits == 0:
		return nil, fmt.Errorf("%w: give groups, labels or accounts to add or take away, or a note, or remove", ErrBadInput)
	}
	if err := checkAccountChange(c); err != nil {
		return nil, err
	}
	for _, id := range append(slices.Clone(c.AddGroups), c.RemoveGroups...) {
		if _, ok := g.d.Store.MachineGroup(id); !ok {
			return nil, fmt.Errorf("%w %q", ErrNoGroup, id)
		}
	}
	results := make([]MachineResult, 0, len(names))
	var done []string
	for _, name := range names {
		r := MachineResult{Machine: name}
		var err error
		if c.Remove {
			err = g.forget(who, name)
			r.Changed = err == nil
		} else {
			r.Changed, err = g.changeOne(who, name, c)
		}
		if err != nil {
			r.Error, r.Code = err.Error(), ErrorCode(err)
		} else {
			r.OK = true
		}
		if r.Changed {
			done = append(done, name)
		}
		results = append(results, r)
	}
	if len(done) > 0 {
		g.Recheck() // what was open on a machine removed, or by whoever a group, label or account no longer lets in, closes
		list := strings.Join(done, ", ")
		if c.Template != "" { // each machine's change is on record; this says which template they came from
			if err := g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "account_template_apply", Target: "account_template:" + c.Template,
				Detail: fmt.Sprintf("added to %d machines: %s", len(done), list)}); err != nil {
				g.d.Log.Warn("an account template's use was not audited; each machine's change is", "template", c.Template, "err", err)
			}
		}
		switch {
		case c.Remove && len(done) == 1:
			g.post(ctx, i18n.T(g.lang(), "%s removed machine %s", who.Name, list))
		case c.Remove:
			g.post(ctx, i18n.T(g.lang(), "%s removed %d machines: %s", who.Name, len(done), list))
		case len(done) == 1:
			g.post(ctx, i18n.T(g.lang(), "%s changed machine %s", who.Name, list))
		default:
			g.post(ctx, i18n.T(g.lang(), "%s changed %d machines: %s", who.Name, len(done), list))
		}
	}
	return results, nil
}

// checkAccountChange checks the accounts c adds and takes away: each an account name, none both added
// and taken away, each note one line of at most 200 characters.
func checkAccountChange(c MachinesChange) error {
	for _, a := range c.AddAccounts {
		switch {
		case !store.ValidMachineUser(a.Name):
			return fmt.Errorf("%w: %q is not an account name", ErrBadInput, a.Name)
		case slices.Contains(c.RemoveAccounts, a.Name):
			return fmt.Errorf("%w: %s is both added and taken away", ErrBadInput, a.Name)
		case utf8.RuneCountInString(a.Note) > 200 || strings.ContainsAny(a.Note, "\r\n"):
			return fmt.Errorf("%w: the note on %s is one line of at most 200 characters", ErrBadInput, a.Name)
		}
	}
	for _, a := range c.RemoveAccounts {
		if !store.ValidMachineUser(a) {
			return fmt.Errorf("%w: %q is not an account name", ErrBadInput, a)
		}
	}
	return nil
}

// changeOne gives one machine the groups, labels, accounts and note c says, as one change of its
// settings made on the version it was read at; changed says whether there was anything to change.
func (g *Gate) changeOne(who Actor, name string, c MachinesChange) (bool, error) {
	m, ok := g.d.Store.Machine(name)
	if !ok {
		return false, fmt.Errorf("%w called %q", ErrNoMachine, name)
	}
	groups := slices.DeleteFunc(slices.Clone(m.Groups), func(id string) bool { return slices.Contains(c.RemoveGroups, id) })
	for _, id := range c.AddGroups {
		if !slices.Contains(groups, id) {
			groups = append(groups, id)
		}
	}
	labels := maps.Clone(m.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	for _, k := range c.RemoveLabels {
		delete(labels, k)
	}
	maps.Copy(labels, c.SetLabels)
	accounts := slices.DeleteFunc(m.AccountList(), func(a store.MachineAccount) bool { return slices.Contains(c.RemoveAccounts, a.Name) })
	for _, a := range c.AddAccounts {
		if !slices.ContainsFunc(accounts, func(x store.MachineAccount) bool { return x.Name == a.Name }) {
			accounts = append(accounts, store.MachineAccount{Name: a.Name, Note: strings.TrimSpace(a.Note)})
		}
	}
	if len(accounts) == 0 {
		return false, fmt.Errorf("%w: %s would be left without an account; a machine keeps at least one", ErrBadInput, name)
	}
	note := m.Note
	if c.Note != nil {
		note = strings.TrimSpace(*c.Note)
	}
	if slices.Equal(compact(groups), compact(m.Groups)) && maps.Equal(labels, m.Labels) && slices.Equal(accounts, m.AccountList()) && note == m.Note {
		return false, nil
	}
	version := m.MetadataVersion
	up := MachineUpdate{Groups: &groups, Labels: &labels, Note: &note, IfVersion: &version}
	if len(c.AddAccounts)+len(c.RemoveAccounts) > 0 {
		up.Accounts = &accounts
	}
	before, after, err := g.patchMachine(who, name, up, 0)
	return err == nil && before.MetadataVersion != after.MetadataVersion, err
}
