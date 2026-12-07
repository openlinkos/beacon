package sshgate

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
)

// MachinesChange is one change to several machines at once, as the console's machine list makes it for
// the machines chosen: groups to put them in or take them out of, labels to set or remove, or Remove to
// remove them.
type MachinesChange struct {
	Machines     []string          `json:"machines" jsonschema:"the machines, by name"`
	AddGroups    []string          `json:"add_groups,omitempty" jsonschema:"machine group IDs to put them in"`
	RemoveGroups []string          `json:"remove_groups,omitempty" jsonschema:"machine group IDs to take them out of"`
	SetLabels    map[string]string `json:"set_labels,omitempty" jsonschema:"labels to give them, key to value; their other labels stay"`
	RemoveLabels []string          `json:"remove_labels,omitempty" jsonschema:"label keys to take away"`
	Remove       bool              `json:"remove,omitempty" jsonschema:"remove them instead"`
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
// machine is (machines:write and access to all machines; only an owner changes a core machine) and
// recorded as its own: a new version of its settings with its audit entry, or its removal's. A machine
// refused, or changed by someone else meanwhile, says why in its result, and the others go on. The chat
// hears of the change once.
func (g *Gate) ChangeMachines(ctx context.Context, who Actor, c MachinesChange) ([]MachineResult, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	names := slices.Compact(slices.Sorted(slices.Values(c.Machines)))
	edits := len(c.AddGroups) + len(c.RemoveGroups) + len(c.SetLabels) + len(c.RemoveLabels)
	switch {
	case len(names) == 0 || len(names) > maxMachinesChange:
		return nil, fmt.Errorf("%w: give 1 to %d machines", ErrBadInput, maxMachinesChange)
	case c.Remove && edits > 0:
		return nil, fmt.Errorf("%w: remove the machines, or change their groups and labels, not both", ErrBadInput)
	case !c.Remove && edits == 0:
		return nil, fmt.Errorf("%w: give groups or labels to add or remove, or remove", ErrBadInput)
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
		g.Recheck() // what was open on a machine removed, or by whoever a group or label no longer lets in, closes
		list := strings.Join(done, ", ")
		switch {
		case c.Remove && len(done) == 1:
			g.post(ctx, i18n.T(g.lang(), "%s removed machine %s", who.Name, list))
		case c.Remove:
			g.post(ctx, i18n.T(g.lang(), "%s removed %d machines: %s", who.Name, len(done), list))
		case len(done) == 1:
			g.post(ctx, i18n.T(g.lang(), "%s changed machine %s", who.Name, list))
		default:
			g.post(ctx, i18n.T(g.lang(), "%s changed the groups or labels of %d machines: %s", who.Name, len(done), list))
		}
	}
	return results, nil
}

// changeOne gives one machine the groups and labels c says, as one change of its settings made on the
// version it was read at; changed says whether there was anything to change.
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
	if slices.Equal(compact(groups), compact(m.Groups)) && maps.Equal(labels, m.Labels) {
		return false, nil
	}
	version := m.MetadataVersion
	before, after, err := g.patchMachine(who, name, MachineUpdate{Groups: &groups, Labels: &labels, IfVersion: &version}, 0)
	return err == nil && before.MetadataVersion != after.MetadataVersion, err
}
