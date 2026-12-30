package bridge

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/store"
)

// What people are told of access requests (package api, access_requests.go): the alert chat, and by email whoever may
// give what is asked for. And who that is, for a role: the checks of the operations that give it.

// AccessRequestURL is the console's page of an access request.
func (b *Bridge) AccessRequestURL(id string) string {
	return b.apiURL("/workspace/access-requests/" + id)
}

// roleWord names a role, a person's or an agent's (its preset), in lang.
func roleWord(lang i18n.Lang, role string) string {
	switch role {
	case "viewer":
		return i18n.T(lang, "Viewer")
	case "readonly":
		return i18n.T(lang, "Read only")
	case store.RoleAuditor:
		return i18n.T(lang, "Auditor")
	case "oncall":
		return i18n.T(lang, "User")
	case "operator":
		return i18n.T(lang, "Operator")
	case store.PresetOwner:
		return i18n.T(lang, "Owner")
	case store.PresetCustom:
		return i18n.T(lang, "Custom")
	}
	return role
}

// WantTitle is WantWords where they stand alone, as a name in a list.
func WantTitle(lang i18n.Lang, w store.AccessWant, named bool) string {
	words := []rune(WantWords(lang, w, named))
	words[0] = unicode.ToUpper(words[0])
	return string(words)
}

// WantWords is what an access request asks for, in lang: "Operator role", "machines web-1, web-2 for 7 days". Of a
// vault grant, which may be on something in a person's own vault, named says the item or the collection as whoever
// asks wrote it, and is only for who may read the request; the chat and the operation log are not told it.
func WantWords(lang i18n.Lang, w store.AccessWant, named bool) string {
	list := func(names []string) string { return strings.Join(names, ", ") }
	some := func(names []string, one, more string) string {
		if len(names) == 1 {
			return one
		}
		return more
	}
	out := ""
	switch w.Kind {
	case store.WantRole:
		if w.Role == "" {
			return some(w.Scopes, i18n.T(lang, "scope %s", list(w.Scopes)), i18n.T(lang, "scopes %s", list(w.Scopes)))
		}
		return i18n.T(lang, "%s role", roleWord(lang, w.Role))
	case store.WantVault:
		switch {
		case w.Personal:
			out = i18n.T(lang, "a personal vault")
		case w.Item != "" && named:
			out = i18n.T(lang, "vault item %s", w.Item)
		case w.Item != "":
			out = i18n.T(lang, "a vault item")
		case named:
			out = i18n.T(lang, "vault collection %s", w.Collection)
		default:
			out = i18n.T(lang, "a vault collection")
		}
		out = i18n.T(lang, "%s (%s)", out, modeWord(lang, w.Mode))
	case store.WantDirectory:
		return i18n.T(lang, "names of everything its owner sees")
	default:
		var parts []string
		if w.All {
			parts = append(parts, i18n.T(lang, "all machines, clusters and databases"))
		}
		if len(w.Machines) > 0 {
			parts = append(parts, some(w.Machines, i18n.T(lang, "machine %s", list(w.Machines)), i18n.T(lang, "machines %s", list(w.Machines))))
		}
		if len(w.Clusters) > 0 {
			parts = append(parts, some(w.Clusters, i18n.T(lang, "cluster %s", list(w.Clusters)), i18n.T(lang, "clusters %s", list(w.Clusters))))
		}
		if len(w.Databases) > 0 {
			parts = append(parts, some(w.Databases, i18n.T(lang, "database %s", list(w.Databases)), i18n.T(lang, "databases %s", list(w.Databases))))
		}
		out = strings.Join(parts, ", ")
		if as := slices.Concat(w.Accounts, w.DatabaseAccounts); len(as) > 0 {
			out = i18n.T(lang, "%s as %s", out, list(as))
		}
	}
	if w.Days > 0 {
		return i18n.T(lang, "%s for %d days", out, w.Days)
	}
	return out
}

// modeWord names the mode of a vault grant, as the vault does.
func modeWord(lang i18n.Lang, mode string) string {
	switch mode {
	case "use":
		return i18n.T(lang, "Use only")
	case "read":
		return i18n.T(lang, "View")
	case "edit":
		return i18n.T(lang, "Edit")
	}
	return i18n.T(lang, "Manage")
}

// AccessRuleName names the access rule that gives what r asks for: who asked, and for what.
func (b *Bridge) AccessRuleName(r store.AccessRequest) string {
	name := r.Agent()
	if name == "" {
		name = r.Person
	}
	return clean(name+": "+WantWords(b.rt().Lang, r.Want, false), 100, false)
}

// AccessAsked tells the chat that who asks for access, and by email the people in to, who may give it, when they have
// a confirmed address and a mail server is set. The chat is not told why someone asks for something in the vault.
func (b *Bridge) AccessAsked(ctx context.Context, who Actor, r store.AccessRequest, to []string) {
	what := WantWords(b.rt().Lang, r.Want, false)
	if r.Want.Kind == store.WantVault {
		b.echo(ctx, b.t("%s asks for access via %s: %s", who.Name, b.viaName(who.Via), what))
	} else {
		b.echo(ctx, b.t("%s asks for access via %s: %s (%s)", who.Name, b.viaName(who.Via), what, chatSafe(r.Reason)))
	}
	b.mailAccess(r, to, b.Mailer().AccessAsked)
}

// AccessAnswered tells the chat what became of an access request, and by email the person who asked.
func (b *Bridge) AccessAnswered(ctx context.Context, who Actor, r store.AccessRequest) {
	what := WantWords(b.rt().Lang, r.Want, false)
	switch r.State {
	case store.AccessGranted:
		b.echo(ctx, b.t("%s granted the access %s asked for via %s: %s", who.Name, r.AskerName, b.viaName(who.Via), what))
	case store.AccessRefused:
		b.echo(ctx, b.t("%s refused the access %s asked for via %s: %s", who.Name, r.AskerName, b.viaName(who.Via), what))
	default:
		b.echo(ctx, b.t("%s withdrew an access request via %s: %s", who.Name, b.viaName(who.Via), what))
		return
	}
	if r.Agent() == "" {
		b.mailAccess(r, []string{r.Person}, b.Mailer().AccessAnswered)
	}
}

func (b *Bridge) mailAccess(r store.AccessRequest, to []string, send func(store.Account, mail.AccessRequest) error) {
	if !b.Mailer().Enabled() {
		return
	}
	for _, name := range to {
		a, ok := b.d.Store.Account(name)
		if !ok {
			continue
		}
		err := send(a, mail.AccessRequest{From: b.d.Store.CalledFully(r.AskerName), What: func(lang i18n.Lang) string { return WantWords(lang, r.Want, true) }, Reason: r.Reason,
			URL: b.AccessRequestURL(r.ID), Expires: r.Expires, By: b.d.Store.CalledFully(r.By), Granted: r.State == store.AccessGranted, Note: r.Note})
		if err != nil {
			b.d.Log.Warn("a person was not told of an access request by email", "user", name, "err", err)
		}
	}
}

// MayGiveAgent reports whether who may give the agent called name preset, scopes when it is custom, and machines
// (nil: as they are), as UpdateAgent would have it, but for a person's recent sign-in, which giving it asks for. It
// changes nothing.
func (b *Bridge) MayGiveAgent(who Actor, name, preset string, scopes []string, machines *store.MachineAccess) error {
	a, err := b.manageableAgent(who, name)
	if err != nil {
		return err
	}
	owner, ok := b.d.Store.Account(a.Owner)
	if !ok {
		return ErrForbidden
	}
	if preset == store.PresetCustom {
		if err := b.checkCustom(who, owner, scopes); err != nil {
			return err
		}
	} else if !store.PresetWithin(preset, owner.Role) {
		return beyondOwner(preset, owner)
	}
	access := a.Live(b.now())
	if machines != nil {
		access = *machines
	}
	if !b.grantWidens(who, a, preset, scopes, access) {
		return nil
	}
	return b.withinCaller(who, preset, scopes, access)
}

// MayShowAgent reports whether who may show the agent called name the directory, as UpdateAgent would have it. It
// changes nothing.
func (b *Bridge) MayShowAgent(who Actor, name string) error {
	a, err := b.manageableAgent(who, name)
	if err != nil {
		return err
	}
	return b.mayShow(who, a)
}

// MayGivePerson reports whether who may give a person role, as UpdateUser would have it. It changes nothing.
func (b *Bridge) MayGivePerson(who Actor, username, role string) error {
	if err := b.needsAdmin(who, "changing people"); err != nil {
		return err
	}
	a, ok := b.d.Store.Account(username)
	if !ok {
		return fmt.Errorf("%w: no account %q", store.ErrNotFound, username)
	}
	if err := b.withinRole(who, a.Role); err != nil {
		return err
	}
	return b.withinRole(who, role)
}

// beyondOwner refuses an agent a role that gives more than its owner's.
func beyondOwner(preset string, owner store.Account) error {
	return fmt.Errorf("%w: the role %s gives more than %s's role (%s) allows", ErrBadInput, preset, owner.Username, owner.Role)
}
