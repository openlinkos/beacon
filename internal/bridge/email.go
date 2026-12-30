package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/store"
)

// Email: people's addresses, invitations and password reset links sent by email, and the security
// notices the bridge's own operations send (package mail). Without a mail server everything here works
// as before: addresses can be given, but nothing is sent, and asking to send answers mail.ErrOff.

// SetMailer gives the bridge the system mailer; nil sends nothing.
func (b *Bridge) SetMailer(m *mail.Service) { b.mailer.Store(m) }

// Mailer is the system mailer, nil when there is none (a nil *mail.Service sends nothing).
func (b *Bridge) Mailer() *mail.Service { return b.mailer.Load() }

// InviteInput is an invitation: the role it gives, a note, and the address to send it to, if any.
type InviteInput struct {
	Role  string `json:"role"`
	Note  string `json:"note,omitempty"`
	Email string `json:"email,omitempty"`
}

// InviteWith is Invite that may send the link by email: then the link goes to that address only, is not
// shown to the caller, and the person who joins with it has that address, confirmed. Sending needs a mail
// server (mail.ErrOff); a message that cannot be queued withdraws the link.
func (b *Bridge) InviteWith(ctx context.Context, who Actor, in InviteInput) (LinkView, error) {
	if err := b.needsAdmin(who, "inviting people"); err != nil {
		return LinkView{}, err
	}
	email, err := store.CleanEmail(in.Email)
	if err != nil {
		return LinkView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	m := b.Mailer()
	if email != "" && !m.Enabled() {
		return LinkView{}, mail.ErrOff
	}
	if store.ValidRole(in.Role) {
		if err := b.withinRole(who, in.Role); err != nil {
			return LinkView{}, err
		}
	}
	code, l, err := b.d.Store.CreateEmailInvitationRecorded(in.Role, in.Note, email, linkMaker(who), func(l store.AccountLink) []store.AuditEntry {
		detail := in.Role + " " + l.Note
		if email != "" {
			detail = strings.TrimSpace(detail) + ", sent by email to " + email
		}
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_invite", Target: l.ID(), Detail: detail}}
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return LinkView{}, unrecorded("user_invite", in.Role)
	case err != nil:
		return LinkView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	u := b.consoleURL("/join", code)
	if email != "" {
		if err := m.Invite(mail.Invitation{To: email, By: b.displayName(who), Role: l.Role, Note: l.Note, URL: u, Expires: l.Expires}); err != nil {
			_, _ = b.d.Store.WithdrawLink(l.ID())
			_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_invite_withdraw", Target: l.ID(), Detail: "not sent: " + err.Error()})
			return LinkView{}, err
		}
		b.echo(ctx, b.t("%s invited someone by email to join as %s via %s", who.Name, b.roleName(l.Role), b.viaName(who.Via)))
		return linkView(l, ""), nil
	}
	b.echo(ctx, b.t("%s invited someone to join as %s via %s", who.Name, b.roleName(l.Role), b.viaName(who.Via)))
	return linkView(l, u), nil
}

// displayName is how a message names who: a person's display name with their username, an agent's with its name,
// or the name the audit log gives.
func (b *Bridge) displayName(who Actor) string {
	if p, ok := b.caller(who); ok && p.Person() {
		if a, ok := b.d.Store.Account(p.User); ok && a.DisplayName != "" && a.DisplayName != a.Username {
			return a.DisplayName + " (" + a.Username + ")"
		}
		return p.User
	}
	return b.d.Store.CalledFully(who.Name)
}

// ResetLinkWith is ResetLink that may send the link to the person's confirmed address: then it is not
// shown to the caller. Sending needs a mail server (mail.ErrOff) and a confirmed address
// (mail.ErrNoAddress); a message that cannot be queued withdraws the link.
func (b *Bridge) ResetLinkWith(ctx context.Context, who Actor, username string, send bool) (LinkView, error) {
	if !send {
		return b.ResetLink(ctx, who, username)
	}
	if err := b.needsAdmin(who, "resetting a password"); err != nil {
		return LinkView{}, err
	}
	a, ok := b.d.Store.Account(username)
	if !ok {
		return LinkView{}, fmt.Errorf("%w: no account %q", store.ErrNotFound, username)
	}
	if err := b.mayTakeOverPerson(who, a, "resetting a password"); err != nil {
		return LinkView{}, err
	}
	m := b.Mailer()
	switch {
	case !m.Enabled():
		return LinkView{}, mail.ErrOff
	case !mail.Confirmed(a):
		return LinkView{}, fmt.Errorf("%w: %s has no confirmed email address", mail.ErrNoAddress, username)
	}
	code, l, err := b.d.Store.CreateResetLinkRecorded(username, linkMaker(who), func(store.AccountLink) []store.AuditEntry {
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_reset_link", Target: username, Detail: "sent by email to " + a.Email}}
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return LinkView{}, unrecorded("user_reset_link", username)
	case err != nil:
		return LinkView{}, err
	}
	if err := m.ResetLink(a, b.displayName(who), b.consoleURL("/reset", code), l.Expires); err != nil {
		_, _ = b.d.Store.WithdrawLink(l.ID())
		_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_reset_withdraw", Target: username, Detail: "not sent: " + err.Error()})
		return LinkView{}, err
	}
	b.echo(ctx, b.t("%s sent %s a password reset link by email via %s", who.Name, username, b.viaName(who.Via)))
	v := linkView(l, "")
	v.Email = a.Email
	return v, nil
}

// SetEmail gives the account called username an email address ("" removes it): the person themself, or
// an admin who may take over their way in (mayTakeOverPerson): their links and codes go there. A new address is unconfirmed, and the link that confirms it is sent there
// when a mail server is set; the confirmed address it replaces is told. The same address again changes
// nothing.
func (b *Bridge) SetEmail(ctx context.Context, who Actor, username, email string) (UserView, error) {
	return b.setEmail(ctx, who, username, email, nil)
}

func (b *Bridge) setEmail(ctx context.Context, who Actor, username, email string, ifVersion *int64) (UserView, error) {
	self := false
	if p, ok := b.caller(who); ok && p.Person() && p.User == username {
		self = true
	} else if err := b.takeOverPerson(who, username, "changing someone's email address"); err != nil {
		return UserView{}, err
	}
	before, after, err := b.d.Store.SetEmailAtVersion(username, email, ifVersion, func(before, after store.Account) []store.AuditEntry {
		detail := "removed"
		if after.Email != "" {
			detail = after.Email + ", unconfirmed"
		}
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_email", Target: username, Detail: detail}}
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return UserView{}, unrecorded("user_email", username)
	case errors.Is(err, store.ErrBadEmail):
		return UserView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	case err != nil:
		return UserView{}, err
	}
	if before.Email == after.Email {
		return b.userView(after), nil
	}
	m := b.Mailer()
	if mail.Confirmed(before) {
		n := mail.Notice{Kind: mail.NoticeEmailChanged, Email: after.Email}
		if !self {
			n.By = b.displayName(who)
		}
		m.NotifyAccount(ctx, before, n)
	}
	if after.Email != "" && m.Enabled() {
		if _, err := b.sendVerification(after); err != nil {
			b.d.Log.Warn("the link to confirm an address was not sent", "user", username, "err", err)
		}
	}
	return b.userView(after), nil
}

// SendVerification sends the link that confirms an address again, to the address: for the person
// themself, or an admin who may act on them. It answers when the link expires.
func (b *Bridge) SendVerification(_ context.Context, who Actor, username string) (time.Time, error) {
	if p, ok := b.caller(who); !ok || !p.Person() || p.User != username {
		if err := b.actOnPerson(who, username, "sending the link that confirms someone's address"); err != nil {
			return time.Time{}, err
		}
	}
	a, ok := b.d.Store.Account(username)
	if !ok {
		return time.Time{}, fmt.Errorf("%w: no account %q", store.ErrNotFound, username)
	}
	if !b.Mailer().Enabled() {
		return time.Time{}, mail.ErrOff
	}
	return b.sendVerification(a)
}

func (b *Bridge) sendVerification(a store.Account) (time.Time, error) {
	code, l, err := b.d.Store.CreateVerifyLink(a.Username)
	if err != nil {
		return time.Time{}, err
	}
	a.Email = l.Email
	if err := b.Mailer().Verification(a, b.consoleURL("/verify", code), l.Expires); err != nil {
		_ = b.d.Store.WithdrawVerifyLinks(a.Username)
		return time.Time{}, err
	}
	return l.Expires, nil
}

// VerifyEmail confirms an address with the link sent there (store.VerifyEmail), recorded with it.
func (b *Bridge) VerifyEmail(_ context.Context, code string) (store.Account, error) {
	a, err := b.d.Store.VerifyEmail(code, func(a store.Account) []store.AuditEntry {
		return []store.AuditEntry{{Time: b.now(), Actor: a.Username, Via: "console", Action: "user_email_confirm", Target: a.Username, Detail: a.Email}}
	})
	if errors.Is(err, store.ErrUnrecorded) {
		return store.Account{}, unrecorded("user_email_confirm", "")
	}
	return a, err
}

// notify sends a security notice to a person, when they have a confirmed address and a mail server is
// set; where the request came from is in ctx (mail.WithClient).
func (b *Bridge) notify(ctx context.Context, username string, n mail.Notice) {
	b.Mailer().Notify(ctx, username, n)
}
