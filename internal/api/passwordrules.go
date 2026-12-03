package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/openlinkos/beacon/internal/passwords"
	"github.com/openlinkos/beacon/internal/store"
)

// The owner's rules for new sign-in passwords (security.password; passwords.Rules), as signing in
// applies them. Every password set through the store meets them (store.SetPasswordCheck, which
// Server.Register installs): joining with an invitation or the setup link, a reset link, and a change
// on My account. Each refusal names the rule: password.too_short, password.too_few_kinds,
// password.too_guessable, password.breached; password.check_unavailable when the breach check, which an
// owner switches on, cannot reach Have I Been Pwned (it then refuses rather than lets a password through
// unchecked). Passwords already set are not forced to change: at each sign-in with a password, the
// password given is judged by the rules in force, and only the fingerprint of the rules it did not meet
// is kept (store.Account.PasswordUnmet), for a note on My account while those rules stand.

const (
	// breachTimeout bounds the breach check of a new password.
	breachTimeout = 10 * time.Second
	// noteTimeout bounds the breach check of the password a person signs in with, which holds up the
	// sign-in: without an answer by then, what was found before stays.
	noteTimeout = 3 * time.Second
)

// errBreachCheck means a new password could not be checked against known breaches, which the rules
// ask for.
var errBreachCheck = errors.New("the password could not be checked against known breaches: Have I Been Pwned did not answer; try again in a minute")

// passwordRules are the rules in force for new sign-in passwords.
func (a *Auth) passwordRules() passwords.Rules { return a.policy().Password.Normal() }

func (a *Auth) breaches() *passwords.Breaches {
	if a.Breaches != nil {
		return a.Breaches
	}
	return defaultBreaches
}

var defaultBreaches = &passwords.Breaches{}

// passwordHints are the words of an account a password should not be built on: its username, display
// name and address.
func passwordHints(username string, acc store.Account) []string {
	return []string{username, acc.DisplayName, acc.Email}
}

// CheckNewPassword checks a new password for username by the owner's rules: its length, its kinds of
// character, its strength, and, when the rules ask, known breaches. It is the store's PasswordCheck,
// which also says a password shorter than Beacon's least length (store.ErrPasswordShort, as without
// rules, when the rules ask no more).
func (a *Auth) CheckNewPassword(username, password string) error {
	rules := a.passwordRules()
	acc, _ := a.Store.Account(username)
	if err := rules.Check(password, passwordHints(username, acc)...); err != nil {
		var re *passwords.RuleError
		if errors.As(err, &re) && re.Rule == passwords.RuleLength && rules.MinLength <= store.MinPassword {
			return store.ErrPasswordShort
		}
		return err
	}
	if !rules.RefuseBreached {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), breachTimeout)
	defer cancel()
	n, err := a.breaches().Count(ctx, password)
	if err != nil {
		a.log().Warn("a new password could not be checked against known breaches", "err", err)
		return errBreachCheck
	}
	if n > 0 {
		return &passwords.RuleError{Rule: passwords.RuleBreached}
	}
	return nil
}

// notePassword judges the password a person just signed in with by the rules in force, for the note on
// My account: whether it meets them is kept as the fingerprint of the rules it did not meet, and nothing
// else of it. Without an answer from the breach check, what was found before stays.
func (a *Auth) notePassword(acc store.Account, password string) {
	rules := a.passwordRules()
	unmet := ""
	if !rules.IsDefault() {
		if rules.Check(password, passwordHints(acc.Username, acc)...) != nil {
			unmet = rules.Fingerprint()
		} else if rules.RefuseBreached {
			ctx, cancel := context.WithTimeout(context.Background(), noteTimeout)
			n, err := a.breaches().Count(ctx, password)
			cancel()
			if err != nil {
				return
			}
			if n > 0 {
				unmet = rules.Fingerprint()
			}
		}
	}
	if unmet != acc.PasswordUnmet {
		if err := a.Store.NotePasswordRules(acc.Username, unmet); err != nil {
			a.log().Warn("what was found of a password at sign-in was not kept", "user", acc.Username, "err", err)
		}
	}
}

// PasswordBelowRules reports whether the person's password did not meet the rules in force when they
// last signed in with it, for the note on My account.
func (a *Auth) PasswordBelowRules(acc store.Account) bool {
	return acc.PasswordUnmet != "" && acc.PasswordUnmet == a.passwordRules().Fingerprint()
}

// passwordError answers a new password that is refused, naming the rule; false when err is none of
// them.
func passwordError(w http.ResponseWriter, err error) bool {
	var re *passwords.RuleError
	switch {
	case errors.Is(err, store.ErrPasswordShort), errors.Is(err, store.ErrPasswordLong), errors.Is(err, store.ErrPasswordUsername),
		errors.Is(err, store.ErrPasswordCommon):
		writeError(w, http.StatusBadRequest, "password.weak", err.Error())
	case errors.As(err, &re):
		code := map[string]string{passwords.RuleLength: "password.too_short", passwords.RuleKinds: "password.too_few_kinds",
			passwords.RuleStrength: "password.too_guessable", passwords.RuleBreached: "password.breached"}[re.Rule]
		if code == "" {
			code = "password.weak"
		}
		writeError(w, http.StatusBadRequest, code, re.Error())
	case errors.Is(err, errBreachCheck):
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusServiceUnavailable, "password.check_unavailable", err.Error())
	default:
		return false
	}
	return true
}

// rulesView is the rules in force, for a page that asks for a new password to show.
func (a *Auth) rulesView() *passwords.Rules {
	r := a.passwordRules()
	return &r
}
