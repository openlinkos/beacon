package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/store"
)

// What an administrator does about a person's sign-ins: resetting their two-factor sign-in when they
// lost their authenticator, ending their console sessions, removing them; and who may read the sign-in
// log. Each is checked like the other changes to people (admin, withinRole), audited and echoed.

// SignInSessionView is a console sign-in, a browser extension's device credential (Kind extension, with
// the Name the extension gave), or a connection token (Kind connection_token, its Name the SSH user
// ACCOUNT@MACHINE), as its person and the administrators see it: never its secret. A connection token
// also says what it signs in to (Machine as Account), the sign-ins it allows (Uses) and has made (Used,
// LastSeen the latest), and by when its first had to come (FirstUse); Address and UserAgent are where it
// was made.
type SignInSessionView struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // console, extension or connection_token
	Name      string    `json:"name,omitempty"`
	Current   bool      `json:"current"`
	Address   string    `json:"address,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	Method    string    `json:"method,omitempty"`
	Created   time.Time `json:"created"`
	LastSeen  time.Time `json:"last_seen,omitzero"`
	Expires   time.Time `json:"expires"`
	Machine   string    `json:"machine,omitempty"`
	Account   string    `json:"account,omitempty"`
	Uses      *int      `json:"uses,omitempty"`
	Used      *int      `json:"used,omitempty"`
	FirstUse  time.Time `json:"first_use,omitzero"`
}

// SignInSessionViews lists the person's console sessions; current is the hash of the caller's own, if any.
func SignInSessionViews(list []store.ConsoleSession, current string) []SignInSessionView {
	out := make([]SignInSessionView, 0, len(list))
	for _, cs := range list {
		kind := cs.Kind
		if kind == "" {
			kind = store.SignInConsole
		}
		v := SignInSessionView{ID: cs.ID(), Kind: kind, Name: cs.Name, Current: cs.Hash == current, Address: cs.Address,
			UserAgent: cs.UserAgent, Method: cs.Method, Created: cs.Created, LastSeen: cs.LastSeen, Expires: cs.Expires}
		if kind == store.SessionConnect {
			uses, used := cs.Uses, cs.Used
			v.Uses, v.Used, v.FirstUse = &uses, &used, cs.FirstUse
			if cs.Target != nil {
				v.Machine, v.Account = cs.Target.Machine, cs.Target.Account
			}
		}
		out = append(out, v)
	}
	return out
}

// actOnPerson checks that who may act on the account called username: an admin, within the account's
// role (withinRole).
func (b *Bridge) actOnPerson(who Actor, username, what string) error {
	if err := b.needsAdmin(who, what); err != nil {
		return err
	}
	a, ok := b.d.Store.Account(username)
	if !ok {
		return fmt.Errorf("%w: no account %q", store.ErrNotFound, username)
	}
	return b.withinRole(who, a.Role)
}

// takeOverPerson is actOnPerson for what gets hold of the person's way in (mayTakeOverPerson).
func (b *Bridge) takeOverPerson(who Actor, username, what string) error {
	if err := b.needsAdmin(who, what); err != nil {
		return err
	}
	a, ok := b.d.Store.Account(username)
	if !ok {
		return fmt.Errorf("%w: no account %q", store.ErrNotFound, username)
	}
	return b.mayTakeOverPerson(who, a, what)
}

// ResetTwoFactor takes a person's second factors off their account, for someone who lost their
// authenticator and their recovery codes, or their keys, or whose email codes cannot reach them: the
// authenticator app, the passkeys and security keys, email codes, and the remembered devices. They sign
// in with their password alone next, and are asked to set it up again when the owner requires it.
// Their console sessions end. An agent does it only when it administers (mayTakeOverPerson).
func (b *Bridge) ResetTwoFactor(ctx context.Context, who Actor, username string) error {
	if err := b.takeOverPerson(who, username, "resetting two-factor sign-in"); err != nil {
		return err
	}
	_, _, err := b.d.Store.ResetSecondFactors(username, func(before, _ store.Account) []store.AuditEntry {
		detail := ""
		if n := len(before.WebAuthn); n > 0 {
			detail = fmt.Sprintf("with %d passkeys and security keys", n)
		}
		return store.TwoFactorAudit(b.now(), who.Name, who.Via, "two_factor_reset", username, detail)
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return unrecorded("two_factor_reset", username)
	case err != nil:
		return err
	}
	b.d.Store.DeleteAccountSessions(username, "")
	b.echo(ctx, b.t("%s reset the two-factor sign-in of %s via %s", who.Name, username, b.viaName(who.Via)))
	b.notify(ctx, username, mail.Notice{Kind: mail.NoticeTwoFactorOff, By: b.displayName(who)})
	return nil
}

// PasskeyChanged tells the alert chat that a person added or removed one of their passkeys or security
// keys (the API changes and audits them): a key may sign them in, so the team hears of it as of an SSH
// key. The person's confirmed address is told too.
func (b *Bridge) PasskeyChanged(ctx context.Context, who Actor, name string, added bool) {
	kind := mail.NoticeKeyRemoved
	if added {
		kind = mail.NoticeKeyAdded
		b.echo(ctx, b.t("%s added the passkey or security key %s via %s", who.Name, name, b.viaName(who.Via)))
	} else {
		b.echo(ctx, b.t("%s removed the passkey or security key %s via %s", who.Name, name, b.viaName(who.Via)))
	}
	if p, ok := b.caller(who); ok && p.Person() {
		b.notify(ctx, p.User, mail.Notice{Kind: kind, Name: name})
	}
}

// EmailCodesChanged tells the alert chat that a person turned email codes on or off as a second step
// of signing in (the API changes and audits it), and tells their confirmed address.
func (b *Bridge) EmailCodesChanged(ctx context.Context, who Actor, on bool) {
	kind := mail.NoticeEmailCodesOff
	if on {
		kind = mail.NoticeEmailCodesOn
		b.echo(ctx, b.t("%s turned email codes on via %s", who.Name, b.viaName(who.Via)))
	} else {
		b.echo(ctx, b.t("%s turned email codes off via %s", who.Name, b.viaName(who.Via)))
	}
	if p, ok := b.caller(who); ok && p.Person() {
		b.notify(ctx, p.User, mail.Notice{Kind: kind})
	}
}

// UserSessions lists a person's console sessions, for an administrator.
func (b *Bridge) UserSessions(who Actor, username string) ([]SignInSessionView, error) {
	if err := b.actOnPerson(who, username, "listing someone's sessions"); err != nil {
		return nil, err
	}
	return SignInSessionViews(b.d.Store.AccountSessions(username), ""), nil
}

// EndUserSessions ends every console session of a person, and reports how many there were. What they
// may do is unchanged: they can sign in again.
func (b *Bridge) EndUserSessions(ctx context.Context, who Actor, username string) (int, error) {
	if err := b.actOnPerson(who, username, "ending someone's sessions"); err != nil {
		return 0, err
	}
	n := b.d.Store.DeleteAccountSessions(username, "")
	b.Recheck() // what their connection tokens opened closes at once
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_sessions_end", Target: username, Detail: fmt.Sprint(n)})
	if n > 0 {
		b.echo(ctx, b.t("%s signed %s out everywhere via %s", who.Name, username, b.viaName(who.Via)))
	}
	return n, nil
}

// DeleteUser removes a person with their agents and every credential those have (store.DeleteAccount);
// what they did stays on record. Nobody removes their own account here, nor their agent the account it acts
// for, and Beacon keeps an owner.
func (b *Bridge) DeleteUser(ctx context.Context, who Actor, username string) ([]string, error) {
	if err := b.actOnPerson(who, username, "removing people"); err != nil {
		return nil, err
	}
	if p, ok := b.caller(who); ok && p.User == username {
		if p.Agent != "" {
			return nil, fmt.Errorf("%w: an agent cannot remove the person it acts for; another owner can", ErrForbidden)
		}
		return nil, fmt.Errorf("%w: you cannot remove your own account; another owner can", ErrForbidden)
	}
	_, agents, err := b.d.Store.DeleteAccount(username, func(a store.Account, agents []string) []store.AuditEntry {
		detail := a.Role
		if len(agents) > 0 {
			detail += ", with agents " + strings.Join(agents, ", ")
		}
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_delete", Target: username, Detail: detail}}
	})
	b.Recheck() // what they and their agents had open on machines closes
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return agents, unrecorded("user_delete", username)
	case err != nil:
		return agents, err
	}
	b.echo(ctx, b.t("%s removed %s from Beacon via %s", who.Name, username, b.viaName(who.Via)))
	return agents, nil
}

// WithdrawResetLinks withdraws the pending password reset links for a person, and reports how many there
// were. Withdrawing only takes access away, so any administrator may.
func (b *Bridge) WithdrawResetLinks(ctx context.Context, who Actor, username string) (int, error) {
	if err := b.needsAdmin(who, "withdrawing a link"); err != nil {
		return 0, err
	}
	n := 0
	for _, l := range b.d.Store.ResetLinks() {
		if l.User == username {
			if _, err := b.WithdrawLink(ctx, who, l.ID()); err != nil && !errors.Is(err, store.ErrNotFound) {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// readsSignIns reports whether who reads everyone's sign-ins: an administrator (an owner, an agent or a
// token of its own with accounts:write) and an auditor (store.AuditScope).
func (b *Bridge) readsSignIns(who Actor) bool {
	if b.admin(who) {
		return true
	}
	p, ok := b.caller(who)
	return ok && p.Has(store.AuditScope)
}

// signInsOf narrows f to what who may read of the sign-in log: everyone's (readsSignIns); a person only their own, whatever the filter
// names, since their account was made. Any other agent or token reads none.
func (b *Bridge) signInsOf(who Actor, f store.SignInFilter) (store.SignInFilter, error) {
	if !b.readsSignIns(who) {
		p, ok := b.caller(who)
		if !ok || !p.Person() {
			return f, fmt.Errorf("%w: reading the sign-in log needs %s or accounts:write%s", ErrForbidden, store.AuditScope, p.RequestHint())
		}
		f.Username = p.User
		if a, ok := b.d.Store.Account(p.User); ok && f.From.Before(a.Created) { // before it, the name was another's
			f.From = a.Created
		}
	}
	return f, nil
}

// MayReadSignIns is why who reads nothing of the sign-in log, if that is so.
func (b *Bridge) MayReadSignIns(who Actor) error {
	_, err := b.signInsOf(who, store.SignInFilter{})
	return err
}

// SignIns reads the sign-in log, as much of it as who may read (signInsOf).
func (b *Bridge) SignIns(who Actor, f store.SignInFilter) ([]store.SignIn, int, error) {
	f, err := b.signInsOf(who, f)
	if err != nil {
		return nil, 0, err
	}
	out, total, err := b.d.Store.SignIns(f)
	if out == nil {
		out = []store.SignIn{}
	}
	return out, total, err
}

// FailedSignIns counts the sign-ins that failed from start to end, by slots of width, in what who may read
// of the sign-in log.
func (b *Bridge) FailedSignIns(ctx context.Context, who Actor, start, end time.Time, width time.Duration) ([]events.Tally, error) {
	f, err := b.signInsOf(who, store.SignInFilter{To: end})
	if err != nil {
		return nil, err
	}
	return b.d.Store.SignInTallies(ctx, f, start, width)
}
