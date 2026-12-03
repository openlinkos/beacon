package mail

import (
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// What an email code is for (store.EmailCodeSignIn and the others), as its message says.
const (
	CodeSignIn  = store.EmailCodeSignIn  // the second step of signing in
	CodeEnable  = store.EmailCodeEnable  // turning email codes on, on My account
	CodeConfirm = store.EmailCodeConfirm // entering the password again for a sensitive action
)

// Code is an email code to send: what it is for, the code itself, when it expires, and where the
// request that asked for it came from (the client's address and browser).
type Code struct {
	Purpose   string
	Code      string
	Expires   time.Time
	Address   string
	UserAgent string
}

// SendCode queues an email code for a person, to their confirmed address only (ErrNoAddress), in their
// language. A code not delivered before it expires is dropped. The message says the code, what it is
// for, when it expires and who asked for it; it holds no link, so that it signs nobody in.
func (s *Service) SendCode(a store.Account, c Code) error {
	if !s.Enabled() {
		return ErrOff
	}
	if !Confirmed(a) {
		return ErrNoAddress
	}
	set := s.settings()
	l, ok := codeLetter(set, language(a, set), a.Username, c)
	if !ok {
		return ErrNoAddress
	}
	return s.queueUntil("code:"+c.Purpose, a.Email, l, c.Expires)
}

// codeLetter writes the message of an email code for username in lang; false for a purpose it does not
// know.
func codeLetter(set Settings, lang i18n.Lang, username string, c Code) (letter, bool) {
	title := set.Title
	l := letter{Lang: lang, Code: c.Code}
	var after string
	switch c.Purpose {
	case CodeSignIn:
		l.Subject = i18n.T(lang, "Your code to sign in to %s", title)
		l.Lines = []string{i18n.T(lang, "Enter this code to finish signing in to your account %s on %s:", username, title)}
		after = i18n.T(lang, "If you are not signing in, someone has your password: change it at once on My account, and tell an owner. The code alone signs nobody in.")
	case CodeEnable:
		l.Subject = i18n.T(lang, "Your code to turn on email codes for %s", title)
		l.Lines = []string{i18n.T(lang, "Enter this code on My account to turn on email codes for your account %s on %s. Signing in may then ask for a code sent to this address.", username, title)}
		after = i18n.T(lang, "If you did not ask for this, someone is signed in as you: change your password at once, and tell an owner.")
	case CodeConfirm:
		l.Subject = i18n.T(lang, "Your code to confirm a sensitive action on %s", title)
		l.Lines = []string{i18n.T(lang, "Enter this code with your password to confirm a sensitive action as %s on %s, such as unlocking the vault or changing how you sign in:", username, title)}
		after = i18n.T(lang, "If you did not ask for this, someone is signed in as you: change your password at once, and tell an owner.")
	default:
		return letter{}, false
	}
	l.Facts = append(l.Facts, fact{i18n.T(lang, "Expires"), when(c.Expires, set.Location)})
	if c.Address != "" {
		l.Facts = append(l.Facts, fact{i18n.T(lang, "Address"), c.Address})
	}
	if b := browser(c.UserAgent); b != "" {
		l.Facts = append(l.Facts, fact{i18n.T(lang, "Browser"), b})
	}
	l.After = []string{after, i18n.T(lang, "Give this code to nobody: Beacon never asks for it by phone, chat or email.")}
	l.Footer = []string{i18n.T(lang, "%s sent this code for the account %s, only to the address you confirmed.", title, username)}
	if set.PublicURL != "" {
		l.Footer = append(l.Footer, i18n.T(lang, "Beacon never asks for your password by email, and its notices have no link that signs you in: open Beacon yourself at %s.", set.PublicURL))
	} else {
		l.Footer = append(l.Footer, i18n.T(lang, "Beacon never asks for your password by email, and its notices have no link that signs you in: open Beacon yourself."))
	}
	return l, true
}
