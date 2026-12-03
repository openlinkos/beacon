package mail

import (
	"context"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// What a security notice is about.
const (
	NoticeSignIn             = "sign_in"             // a sign-in from a browser not seen before, or a browser remembered
	NoticePassword           = "password"            // a new password
	NoticeTwoFactorOff       = "two_factor_off"      // the authenticator app turned off, or two-factor sign-in reset by an owner
	NoticeKeyAdded           = "key_added"           // a passkey or security key added
	NoticeKeyRemoved         = "key_removed"         // a passkey or security key removed
	NoticeEmergencyRequested = "emergency_requested" // to the grantor: the contact asked for access
	NoticeEmergencyApproved  = "emergency_approved"  // to the contact: the grantor approved
	NoticeEmergencyGranted   = "emergency_granted"   // to the contact: the wait ran out
	NoticeEmergencyLapsed    = "emergency_lapsed"    // to the grantor: the wait ran out, the contact has access
	NoticeEmailChanged       = "email_changed"       // to the old address: the address changed or was removed
	NoticeEmailCodesOn       = "email_codes_on"      // email codes turned on as a second step
	NoticeEmailCodesOff      = "email_codes_off"     // email codes turned off
)

// Notice is a security notice for one person: what happened (Kind), when, from where (the client's
// address and browser; ClientOf the context when not given), and who did it when that was not the
// person themself (By, an owner). Name is the key's name, or the other person of an emergency access.
type Notice struct {
	Kind      string
	At        time.Time
	Address   string
	UserAgent string
	By        string
	Name      string

	NewBrowser bool // a sign-in from a browser not seen before for the account
	Remembered bool // a sign-in that remembered the browser for the second step
	ResetLink  bool // a new password chosen with a reset link

	Takeover bool      // emergency access that may take the vault over
	WaitDays int       // emergency access's wait
	GrantsAt time.Time // when a pending request is granted by itself

	Email string // a changed address: the new one, none when it was removed
}

// Notify sends a notice to the person called username, in their language, if they have a confirmed
// address and a mail server is set; otherwise it does nothing. A notice that cannot be queued is
// logged, and changes nothing else.
func (s *Service) Notify(ctx context.Context, username string, n Notice) {
	if !s.Enabled() {
		return
	}
	a, ok := s.d.Store.Account(username)
	if !ok {
		return
	}
	s.NotifyAccount(ctx, a, n)
}

// NotifyAccount is Notify for an account as it was: a changed address is told at the address it had.
func (s *Service) NotifyAccount(ctx context.Context, a store.Account, n Notice) {
	if !s.Enabled() || !Confirmed(a) || a.Disabled {
		return
	}
	if n.Address == "" && n.UserAgent == "" {
		c := ClientOf(ctx)
		n.Address, n.UserAgent = c.Address, c.UserAgent
	}
	if n.At.IsZero() {
		n.At = s.d.Now()
	}
	set := s.settings()
	l, ok := notice(set, language(a, set), a.Username, n)
	if !ok {
		return
	}
	if err := s.queue("notice:"+n.Kind, a.Email, l); err != nil {
		s.d.Log.Warn("a security notice was not queued", "kind", n.Kind, "err", err)
	}
}

// notice writes a notice for username in lang; false for a kind it does not know.
func notice(set Settings, lang i18n.Lang, username string, n Notice) (letter, bool) {
	title := set.Title
	l := letter{Lang: lang}
	var lines []string
	var after string
	switch n.Kind {
	case NoticeSignIn:
		l.Subject = i18n.T(lang, "New sign-in to your account on %s", title)
		switch {
		case n.NewBrowser:
			lines = append(lines, i18n.T(lang, "Someone signed in to your account %s on %s from a browser it had not been signed in from before.", username, title))
			if n.Remembered {
				lines = append(lines, i18n.T(lang, "That browser was also remembered: for 30 days it skips the second step of signing in."))
			}
		case n.Remembered:
			lines = append(lines, i18n.T(lang, "Someone signed in to your account %s on %s and had the browser remembered: for 30 days it skips the second step of signing in.", username, title))
		default:
			return letter{}, false
		}
		lines = append(lines, i18n.T(lang, "If this was you, there is nothing to do."))
		after = i18n.T(lang, "If it was not, change your password at once: that signs out every other session and forgets the remembered browsers. Then tell an owner.")
	case NoticePassword:
		l.Subject = i18n.T(lang, "The password of your account on %s was changed", title)
		if n.ResetLink {
			lines = append(lines, i18n.T(lang, "The password of your account %s on %s was changed with a password reset link.", username, title))
		} else {
			lines = append(lines, i18n.T(lang, "The password of your account %s on %s was changed.", username, title))
		}
		after = i18n.T(lang, "If you did not change it, ask an owner for a password reset link at once, and tell them this happened.")
	case NoticeTwoFactorOff:
		l.Subject = i18n.T(lang, "Two-factor sign-in was turned off for your account on %s", title)
		if n.By != "" {
			lines = append(lines, i18n.T(lang, "%s reset two-factor sign-in for your account %s on %s: your authenticator app, passkeys, security keys, email codes and remembered browsers were removed.", n.By, username, title))
		} else {
			lines = append(lines, i18n.T(lang, "The authenticator app was turned off as a second step of signing in to your account %s on %s.", username, title))
		}
		after = i18n.T(lang, "If you did not do or ask for this, change your password at once, set two-factor sign-in up again on My account, and tell an owner.")
	case NoticeEmailCodesOn:
		l.Subject = i18n.T(lang, "Email codes were turned on for your account on %s", title)
		lines = append(lines, i18n.T(lang, "Email codes were turned on as a second step of signing in to your account %s on %s: signing in may now ask for a code sent to this address.", username, title))
		after = i18n.T(lang, "If you did not do this, change your password at once, turn email codes off on My account, and tell an owner.")
	case NoticeEmailCodesOff:
		l.Subject = i18n.T(lang, "Email codes were turned off for your account on %s", title)
		lines = append(lines, i18n.T(lang, "Email codes were turned off as a second step of signing in to your account %s on %s.", username, title))
		after = i18n.T(lang, "If you did not do or ask for this, change your password at once, set two-factor sign-in up again on My account, and tell an owner.")
	case NoticeKeyAdded:
		l.Subject = i18n.T(lang, "A passkey or security key was added to your account on %s", title)
		lines = append(lines, i18n.T(lang, "A passkey or security key named %s was added to your account %s on %s.", n.Name, username, title))
		after = i18n.T(lang, "If you did not add it, remove it on My account, change your password, and tell an owner.")
	case NoticeKeyRemoved:
		l.Subject = i18n.T(lang, "A passkey or security key was removed from your account on %s", title)
		lines = append(lines, i18n.T(lang, "The passkey or security key named %s was removed from your account %s on %s.", n.Name, username, title))
		after = i18n.T(lang, "If you did not remove it, change your password at once and tell an owner.")
	case NoticeEmergencyRequested:
		l.Subject = i18n.T(lang, "%s asked for emergency access to your vault on %s", n.Name, title)
		if n.Takeover {
			lines = append(lines, i18n.T(lang, "%s, your emergency contact, asked for emergency access to your vault on %s, to view and take over your personal items.", n.Name, title))
		} else {
			lines = append(lines, i18n.T(lang, "%s, your emergency contact, asked for emergency access to your vault on %s, to view your personal items.", n.Name, title))
		}
		lines = append(lines, i18n.T(lang, "Access is granted by itself at %s unless you reject the request in the vault, under Emergency access.", when(n.GrantsAt, set.Location)))
		after = i18n.T(lang, "If you do not expect this, reject the request and talk to %s.", n.Name)
	case NoticeEmergencyApproved:
		l.Subject = i18n.T(lang, "%s granted you emergency access to their vault on %s", n.Name, title)
		if n.Takeover {
			lines = append(lines, i18n.T(lang, "%s approved your request: you may now view and take over their personal items in the vault, under Emergency access.", n.Name))
		} else {
			lines = append(lines, i18n.T(lang, "%s approved your request: you may now view their personal items in the vault, under Emergency access.", n.Name))
		}
		after = i18n.T(lang, "What you open there is recorded. If you did not ask for this access, tell %s.", n.Name)
	case NoticeEmergencyGranted:
		l.Subject = i18n.T(lang, "Your emergency access to the vault of %s on %s is granted", n.Name, title)
		if n.Takeover {
			lines = append(lines, i18n.T(lang, "The wait of %d days ran out without %s rejecting your request: you may now view and take over their personal items in the vault, under Emergency access.", n.WaitDays, n.Name))
		} else {
			lines = append(lines, i18n.T(lang, "The wait of %d days ran out without %s rejecting your request: you may now view their personal items in the vault, under Emergency access.", n.WaitDays, n.Name))
		}
		after = i18n.T(lang, "What you open there is recorded.")
	case NoticeEmergencyLapsed:
		l.Subject = i18n.T(lang, "%s now has emergency access to your vault on %s", n.Name, title)
		if n.Takeover {
			lines = append(lines, i18n.T(lang, "You did not reject the request of %s within the wait of %d days, so they may now view and take over your personal items.", n.Name, n.WaitDays))
		} else {
			lines = append(lines, i18n.T(lang, "You did not reject the request of %s within the wait of %d days, so they may now view your personal items.", n.Name, n.WaitDays))
		}
		after = i18n.T(lang, "If this is not what you want, revoke the access at once in the vault, under Emergency access.")
	case NoticeEmailChanged:
		l.Subject = i18n.T(lang, "The email address of your account on %s was changed", title)
		switch {
		case n.Email == "" && n.By != "":
			lines = append(lines, i18n.T(lang, "%s removed the email address of your account %s on %s: Beacon sends this address nothing more.", n.By, username, title))
		case n.Email == "":
			lines = append(lines, i18n.T(lang, "The email address of your account %s on %s was removed: Beacon sends this address nothing more.", username, title))
		case n.By != "":
			lines = append(lines, i18n.T(lang, "%s changed the email address of your account %s on %s from this address to %s.", n.By, username, title, n.Email))
		default:
			lines = append(lines, i18n.T(lang, "The email address of your account %s on %s was changed from this address to %s.", username, title, n.Email))
		}
		after = i18n.T(lang, "If you did not do or ask for this, sign in, change your password, and tell an owner.")
	default:
		return letter{}, false
	}
	l.Lines = lines
	l.Facts = append(l.Facts, fact{i18n.T(lang, "Time"), when(n.At, set.Location)})
	if n.By != "" {
		l.Facts = append(l.Facts, fact{i18n.T(lang, "By"), n.By})
	}
	if n.Address != "" {
		l.Facts = append(l.Facts, fact{i18n.T(lang, "Address"), n.Address})
	}
	if b := browser(n.UserAgent); b != "" {
		l.Facts = append(l.Facts, fact{i18n.T(lang, "Browser"), b})
	}
	l.After = []string{after}
	l.Footer = []string{i18n.T(lang, "This is a security notice from %s for the account %s. It goes only to the address you confirmed.", title, username)}
	if set.PublicURL != "" {
		l.Footer = append(l.Footer, i18n.T(lang, "Beacon never asks for your password by email, and its notices have no link that signs you in: open Beacon yourself at %s.", set.PublicURL))
	} else {
		l.Footer = append(l.Footer, i18n.T(lang, "Beacon never asks for your password by email, and its notices have no link that signs you in: open Beacon yourself."))
	}
	return l, true
}
