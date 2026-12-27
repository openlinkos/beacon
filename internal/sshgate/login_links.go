package sshgate

// Logins that come from the vault. The login Beacon keeps for a Telnet device's account (telnet_login.go) and
// for a database's (databases.go) may be a vault item's instead of a typed one: PUT .../login takes vault_item,
// and from then on the vault gives the account each new value of the item (internal/vault/links.go). The bastion
// keeps its own sealed copy either way and signs in with that, so what is linked works on while the vault is
// closed.
//
// A link is bound to where the login goes: the device or the database as it is registered, its address, the
// machine it is reached through and, for a database, its engine and how its TLS is checked. The store takes the
// login away when any of those changes, as it always did, and the link's mark with it; a typed user name or
// password takes the mark alone. Either way nothing the item holds later arrives.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// The kinds of places whose logins may come from the vault. A place's id is the machine's or the database's
// name, a slash and the account.
const (
	PlaceTelnet   = "telnet"
	PlaceDatabase = "database"
)

// LinkTelnetLogins lets the logins kept for Telnet devices come from v: before Beacon serves anyone. nil, on a
// standby say, leaves them typed; those linked before work on with what they have.
func (g *Gate) LinkTelnetLogins(v *vault.Service) { g.linkLogins(v, PlaceTelnet, telnetPlace{g}) }

// LinkDatabaseLogins is LinkTelnetLogins for the logins kept for databases.
func (g *Gate) LinkDatabaseLogins(v *vault.Service) { g.linkLogins(v, PlaceDatabase, databasePlace{g}) }

func (g *Gate) linkLogins(v *vault.Service, kind string, p vault.LinkPlace) {
	if g != nil {
		g.vault.Store(v)
		v.RegisterPlace(kind, p)
	}
}

func placeID(name, account string) string { return name + "/" + account }

func placeName(name, account string) string { return name + " / " + account }

// placeActor is p as the bastion's own checks know it. They resolve it afresh.
func placeActor(p store.Principal) Actor { return Actor{Name: p.Name(), Key: p.Key(), Cred: p.Cred()} }

// placeRefusal is a refusal of the bastion's in the vault's terms.
func placeRefusal(err error) error {
	if errors.Is(err, ErrForbidden) {
		return vault.Refusal{Kind: vault.ErrDenied, Text: err.Error()}
	}
	return err
}

// digestOf tells one set of settings from another.
func digestOf(settings ...string) string {
	h := sha256.New()
	for _, s := range settings {
		_, _ = fmt.Fprintf(h, "%d:%s", len(s), s)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// loginGoes is where a login is sent, as people read it: to address, through the machine via if there is one.
func loginGoes(address, via string) string {
	if via != "" {
		return address + " through " + via
	}
	return address
}

// placeRead is a failure to read a machine or a database as a place: only what is not there is no place.
func placeRead(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return vault.ErrNoPlace
	}
	return vault.Unread(err)
}

// ---- Telnet devices

type telnetPlace struct{ g *Gate }

// telnetAt is the account of m as a place, with the login kept for it (nil: none).
func telnetAt(m store.Machine, account string, l *store.MachineLogin) vault.At {
	at := vault.At{ID: placeID(m.Name, account), Name: placeName(m.Name, account), Destination: loginGoes(m.Address, m.Gateway), Registration: m.Registration(),
		Version: m.MetadataVersion}
	if l != nil {
		at.Link, at.SetBy, at.SetAt = l.Link, l.SetBy, l.Set
	}
	return at
}

func (t telnetPlace) device(id string) (m store.Machine, account string, err error) {
	name, account, _ := strings.Cut(id, "/")
	if m, err = t.g.d.Store.FindMachine(name); err != nil {
		return m, account, placeRead(err)
	}
	if !m.Telnet() || !m.HasAccount(account) {
		return m, account, vault.ErrNoPlace
	}
	return m, account, nil
}

func (t telnetPlace) Describe(id string) (vault.At, error) {
	m, account, err := t.device(id)
	if err != nil {
		return vault.At{}, err
	}
	switch l, err := t.g.d.Store.FindMachineLogin(m.Name, account); {
	case err == nil:
		return telnetAt(m, account, &l), nil
	case errors.Is(err, store.ErrNotFound):
		return telnetAt(m, account, nil), nil
	default:
		return vault.At{}, vault.Unread(err)
	}
}

func (t telnetPlace) List() ([]vault.At, error) {
	ms, err := t.g.d.Store.FindMachines()
	if err != nil {
		return nil, err
	}
	var out []vault.At
	for _, m := range ms {
		if !m.Telnet() {
			continue
		}
		logins, err := t.g.d.Store.FindMachineLogins(m.Name)
		if err != nil {
			return nil, err
		}
		for account, l := range logins {
			out = append(out, telnetAt(m, account, &l))
		}
	}
	return out, nil
}

// Takes: a device may ask for a password alone.
func (telnetPlace) Takes(_, itemType string, asked map[string]string) ([]vault.LinkField, error) {
	return loginFields("device", itemType, asked, vault.LinkField{To: "username", From: "username", Optional: true}, vault.LinkField{To: "password", From: "password", Sealed: true})
}

func loginFields(what, itemType string, asked map[string]string, want ...vault.LinkField) ([]vault.LinkField, error) {
	if itemType != vault.TypeLogin {
		return nil, vault.InvalidLink("a " + what + "'s login comes from a login item, with a user name and a password")
	}
	return vault.LinkFields(asked, want...)
}

func (t telnetPlace) MayChange(p store.Principal, id string) error {
	m, _, err := t.device(id)
	if err != nil {
		return err
	}
	return placeRefusal(t.g.mayKeepLogin(placeActor(p), m))
}

func (t telnetPlace) Apply(ctx context.Context, id string, v vault.LinkValue) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name, account, _ := strings.Cut(id, "/")
	c := telnetChange(v)
	if err := checkTelnetLogin(c.Username, c.Password); err != nil {
		return err
	}
	c.If = func(m store.Machine, now *store.MachineLogin) error { return v.Fits(telnetAt(m, account, now)) }
	_, err := t.g.d.Store.PutMachineLogin(name, account, c, nil, func(*store.MachineLogin, store.MachineLogin) []store.AuditEntry {
		return []store.AuditEntry{linkedEntry(v, "machine_login_set", name, account)}
	})
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrMachineLogin) { // the machine, or its account, is gone
		return vault.ErrNoPlace
	}
	return err
}

func (t telnetPlace) Clear(_ context.Context, id, link string) error {
	name, account, _ := strings.Cut(id, "/")
	return cleared(t.g.d.Store.UnlinkMachineLogin(name, account, link))
}

// telnetChange is the whole login of the item: an item without a user name gives none.
func telnetChange(v vault.LinkValue) store.MachineLoginChange {
	user, password := v.Fields["username"], v.Fields["password"]
	return store.MachineLoginChange{Username: &user, Password: &password, By: v.By, Link: v.Link}
}

// ---- databases

type databasePlace struct{ g *Gate }

// databaseAt is an account of d as a place. What decides who gets its login beside the address is in Registration:
// another way of checking the server's certificate lets another server have it.
func databaseAt(d store.Database, a store.DatabaseAccount) vault.At {
	return vault.At{ID: placeID(d.Name, a.Name), Name: placeName(d.Name, a.Name), Destination: loginGoes(d.Address, d.Via), Version: d.Version, Link: a.Link, SetBy: a.SetBy, SetAt: a.Set,
		Registration: d.Registration + "-" + digestOf(d.Engine, d.Address, d.Via, d.TLS, d.CA, d.TLSServerName)}
}

func (t databasePlace) at(id string) (store.Database, store.DatabaseAccount, error) {
	name, account, _ := strings.Cut(id, "/")
	d, err := t.g.d.Store.FindDatabase(name)
	if err != nil {
		return d, store.DatabaseAccount{}, placeRead(err)
	}
	a, ok := d.Account(account)
	if !ok {
		return d, a, vault.ErrNoPlace
	}
	return d, a, nil
}

func (t databasePlace) Describe(id string) (vault.At, error) {
	d, a, err := t.at(id)
	if err != nil {
		return vault.At{}, err
	}
	return databaseAt(d, a), nil
}

func (t databasePlace) List() ([]vault.At, error) {
	ds, err := t.g.d.Store.FindDatabases()
	if err != nil {
		return nil, err
	}
	var out []vault.At
	for _, d := range ds {
		for _, a := range d.Accounts {
			if len(a.Sealed) > 0 {
				out = append(out, databaseAt(d, a))
			}
		}
	}
	return out, nil
}

// Takes: a server signs nobody in without a user name, except Redis with a password alone, whose user is default.
func (t databasePlace) Takes(id, itemType string, asked map[string]string) ([]vault.LinkField, error) {
	d, _, _ := t.at(id)
	return loginFields("database", itemType, asked, vault.LinkField{To: "user", From: "username", Optional: d.Engine == store.DatabaseRedis}, vault.LinkField{To: "password", From: "password", Sealed: true})
}

func (t databasePlace) MayChange(p store.Principal, id string) error {
	d, _, err := t.at(id)
	if err != nil {
		return err
	}
	if !p.CoversDatabase(d) && !dbManager(p) && !p.Owner() { // as Database shows it
		return vault.ErrNoPlace
	}
	return placeRefusal(t.g.mayKeepDatabaseLogin(placeActor(p), d))
}

func (t databasePlace) Apply(ctx context.Context, id string, v vault.LinkValue) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name, account, _ := strings.Cut(id, "/")
	c := databaseChange(v)
	if err := checkDatabaseLogin(c.User, c.Password); err != nil {
		return err
	}
	_, err := t.g.d.Store.PutDatabaseLogin(name, account, c, func(d store.Database) error {
		a, ok := d.Account(account)
		if !ok {
			return vault.ErrNoPlace
		}
		return v.Fits(databaseAt(d, a))
	}, func(bool) []store.AuditEntry {
		return []store.AuditEntry{linkedEntry(v, "database_login_set", store.DatabaseTarget(name), account)}
	})
	if errors.Is(err, store.ErrNotFound) {
		return vault.ErrNoPlace
	}
	return err
}

func (t databasePlace) Clear(_ context.Context, id, link string) error {
	name, account, _ := strings.Cut(id, "/")
	return cleared(t.g.d.Store.UnlinkDatabaseLogin(name, account, link))
}

func databaseChange(v vault.LinkValue) store.DatabaseLoginChange {
	user, password := v.Fields["user"], v.Fields["password"]
	if user == "" { // Redis alone (Takes)
		user = "default"
	}
	return store.DatabaseLoginChange{User: &user, Password: &password, By: v.By, Link: v.Link}
}

// ---- both

func cleared(kept bool, err error) error {
	if err == nil && !kept {
		return vault.ErrNoPlace
	}
	return err
}

// linkedEntry is the record of what the vault gave an account, on the machine or the database: it says who gave
// the value, and nothing of it. Which item it is, the vault's own record says, to who sees the item.
func linkedEntry(v vault.LinkValue, action, target, account string) store.AuditEntry {
	what := loginUpdated
	if v.First {
		what = loginLinked
	}
	return store.AuditEntry{Actor: v.By, Via: "system", Action: action, Target: target, Detail: "account " + account + ": " + what}
}

const (
	loginLinked  = "linked to a vault item"
	loginUpdated = "updated from its vault item"
)

// checkFrom refuses a login that names an item and is typed as well, and one from whom the vault cannot check.
func checkFrom(who Actor, from vault.FromItem, typed ...*string) error {
	for _, v := range typed {
		if v != nil {
			return fmt.Errorf("%w: give the login, or in vault_item the item it comes from, not both", ErrBadInput)
		}
	}
	switch {
	case from.Item == "":
		return fmt.Errorf("%w: vault_fields and destination go with vault_item, the item the login comes from", ErrBadInput)
	case who.As == nil:
		return fmt.Errorf("%w: beacon on the host reads no vault item; link it in the console or through the API", ErrForbidden)
	}
	return nil
}

// linkFrom has the vault link the account and save store the login the item holds, in one: neither is left alone. The
// value says where the login goes, which save holds to what is there as it stores it.
func (g *Gate) linkFrom(ctx context.Context, who Actor, kind, name, account string, from vault.FromItem, save vault.SaveLinked) error {
	_, err := g.vault.Load().Link(vault.WithRun(ctx, who.Run, who.Reason), *who.As, who.Via, from.Input(kind, placeID(name, account), placeName(name, account)), save)
	return err
}

type markedPlace struct{ kind, id string }

// linkMarks are the marks of the logins that come from the vault, by their places.
func (g *Gate) linkMarks() map[markedPlace]string {
	out := map[markedPlace]string{}
	for kind, p := range map[string]vault.LinkPlace{PlaceTelnet: telnetPlace{g}, PlaceDatabase: databasePlace{g}} {
		ats, _ := p.List()
		for _, at := range ats {
			if at.Link != "" {
				out[markedPlace{kind, at.ID}] = at.Link
			}
		}
	}
	return out
}

// endLinks is called before a change of machines or databases, and what it returns after it: the vault then ends
// the links of the logins the change took away, or that were typed anew. What it misses, the vault's sweep finds.
func (g *Gate) endLinks(ctx context.Context, who Actor) (after func()) {
	v := g.vault.Load()
	if v == nil {
		return func() {}
	}
	before := g.linkMarks()
	if len(before) == 0 {
		return func() {}
	}
	p := store.Principal{Token: who.Name} // the command line's, by the name the records give it
	if who.As != nil {
		p = *who.As
	} else if now, ok := g.principal(who); ok {
		p = now
	}
	return func() {
		now := g.linkMarks()
		for at, mark := range before {
			if now[at] != mark {
				v.LinkEnded(vault.WithRun(ctx, who.Run, who.Reason), p, who.Via, at.kind, at.id)
			}
		}
	}
}

// linkViews answers what is known of the link a login with mark came by, at a place of kind, as who may see it:
// nil for a typed one, or while the vault is closed. The vault is asked once, and only when a login has a mark.
type linkViews func(id, mark string) *vault.LinkView

func (g *Gate) linksFor(who Actor, kind string) linkViews {
	views := sync.OnceValue(func() map[string]vault.LinkView {
		p := store.Principal{}
		if who.As != nil {
			p = *who.As
		}
		return g.vault.Load().PlaceLinks(p, kind)
	})
	return func(id, mark string) *vault.LinkView {
		if mark == "" {
			return nil
		}
		v, ok := views()[id]
		if !ok || v.ID != mark {
			return nil
		}
		return &v
	}
}
