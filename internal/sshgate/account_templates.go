package sshgate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Account templates (store.AccountTemplate): a machine account described once and added to many machines
// at once, the machines chosen by name, group or label. Templates are changed as machines are
// (mayChange), and applying one is one change of each machine's accounts (ChangeMachines with Template),
// each checked and recorded as its own: only a person changes accounts, and an owner a core machine's.
// A template's machines are those with an account of its name; removing it leaves those accounts as
// they are.

// ErrNoTemplate is an account template that does not exist.
var ErrNoTemplate = errors.New("no such account template")

// AccountTemplateView is a template with the machines that have its account, by name.
type AccountTemplateView struct {
	store.AccountTemplate
	Machines []string `json:"machines"`
}

// AccountTemplates lists the account templates, each with its machines.
func (g *Gate) AccountTemplates() []AccountTemplateView {
	out := []AccountTemplateView{}
	if g == nil {
		return out
	}
	ms := g.d.Store.Machines()
	for _, t := range g.d.Store.AccountTemplates() {
		out = append(out, templateView(t, ms))
	}
	return out
}

// templateView is t with the machines among ms that have its account.
func templateView(t store.AccountTemplate, ms []store.Machine) AccountTemplateView {
	v := AccountTemplateView{AccountTemplate: t, Machines: []string{}}
	for _, m := range ms {
		if m.HasAccount(t.Name) {
			v.Machines = append(v.Machines, m.Name)
		}
	}
	slices.Sort(v.Machines)
	return v
}

// SaveAccountTemplate adds the template t (add) or changes its note. A template of root is only beacon's
// on the host, which alone has Beacon sign in to a machine as root.
func (g *Gate) SaveAccountTemplate(ctx context.Context, who Actor, t store.AccountTemplate, add bool) (AccountTemplateView, error) {
	if g == nil {
		return AccountTemplateView{}, ErrDisabled
	}
	if err := g.mayChange(who, machineChange{root: strings.TrimSpace(t.Name) == rootUser}); err != nil {
		return AccountTemplateView{}, err
	}
	saved, err := g.d.Store.SaveAccountTemplate(t, add, who.Name, who.Via)
	if err != nil {
		return AccountTemplateView{}, templateError(err)
	}
	if add {
		g.post(ctx, i18n.T(g.lang(), "%s added account template %s", who.Name, saved.Name))
	}
	return templateView(saved, g.d.Store.Machines()), nil
}

// RemoveAccountTemplate removes the template of name and returns the machines that keep its account:
// removing a template changes no machine.
func (g *Gate) RemoveAccountTemplate(ctx context.Context, who Actor, name string) ([]string, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	if err := g.mayChange(who, machineChange{}); err != nil {
		return nil, err
	}
	t, ok := g.d.Store.AccountTemplate(name)
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrNoTemplate, name)
	}
	if err := g.d.Store.DeleteAccountTemplate(name, who.Name, who.Via); err != nil {
		return nil, templateError(err)
	}
	g.post(ctx, i18n.T(g.lang(), "%s removed account template %s; the machines keep the account", who.Name, name))
	return templateView(t, g.d.Store.Machines()).Machines, nil
}

// ApplyAccountTemplate adds the template's account, with its note, to every machine sel selects, each
// checked and recorded as ChangeMachines does; a machine that has the account keeps it as it is.
func (g *Gate) ApplyAccountTemplate(ctx context.Context, who Actor, name string, sel store.MachineSelector) ([]MachineResult, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	if _, ok := g.d.Store.AccountTemplate(name); !ok {
		return nil, fmt.Errorf("%w %q", ErrNoTemplate, name)
	}
	if sel.Empty() {
		return nil, fmt.Errorf("%w: choose the machines: by name, by group, by label, or all", ErrBadInput)
	}
	for _, id := range sel.Groups {
		if _, ok := g.d.Store.MachineGroup(id); !ok {
			return nil, fmt.Errorf("%w %q", ErrNoGroup, id)
		}
	}
	f := store.MachineFacts{Descendants: store.GroupDescendants(g.d.Store.MachineGroups())}
	var names []string
	for _, m := range g.d.Store.Machines() {
		if sel.Selects(m, f) {
			names = append(names, m.Name)
		}
	}
	for _, n := range sel.Names { // a machine named that is none says so in its result
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%w: no machine is in those groups or carries those labels", ErrBadInput)
	}
	return g.ChangeMachines(ctx, who, MachinesChange{Machines: names, Template: name})
}

// templateError maps the store's errors of templates to the channel's.
func templateError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w: %v", ErrNoTemplate, err) //nolint:errorlint // one wrapped error is enough
	case errors.Is(err, store.ErrBadTemplate), errors.Is(err, store.ErrExists):
		return fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	return err
}
