package api

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/store"
)

// Email codes as a second step of signing in (store/emailcodes.go), Bitwarden's email two-step login,
// over REST:
//
//   - Turning them on is My account's, in a console session with a recent sign-in, a confirmed address
//     and a mail server: POST /me/two-factor/email sends a code there, and POST
//     /me/two-factor/email/confirm takes it, so that only a mailbox that works turns them on. DELETE
//     /me/two-factor/email turns them off, with a recent sign-in, but not as the last second factor while
//     the owner requires one. Both are audited (two_factor_email_enable, two_factor_email_disable),
//     echoed, and told to the address.
//   - Signing in: after the password, the step's methods hold email. POST /sign-in/two-factor/email sends
//     a code for the sign-in's challenge, and POST /sign-in/two-factor takes it with method email. A
//     wrong one counts as a wrong authenticator code does. The sign-in log names it email_code.
//   - Entering the password again for a sensitive action: POST /sign-in/confirm/email sends a code for
//     this console session, which POST /sign-in/confirm, and every form that asks for the password and a
//     code, takes in place of the authenticator's.
//
// Without a mail server, or without a confirmed address, no code goes: email codes cannot be turned on
// and are not offered. A person whose only second factor they are is then refused at sign-in
// (two_factor.email_unavailable) until an owner resets their two-factor sign-in, as for a lost
// authenticator, or a browser remembered for them signs them in: the password alone never does.
//
// The routes for one's own account take only the console's session, so no token, agent or MCP client
// reaches them, and there is no MCP tool for them.

func init() {
	Routes = append(Routes, "POST /api/v1/me/two-factor/email", "POST /api/v1/me/two-factor/email/confirm", "DELETE /api/v1/me/two-factor/email",
		"POST /api/v1/sign-in/confirm/email")
	PublicRoutes = append(PublicRoutes, "POST /api/v1/sign-in/two-factor/email")
}

func (s *Server) registerEmailCodes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/sign-in/two-factor/email", s.signInEmailCode)
	mux.Handle("POST /api/v1/sign-in/confirm/email", s.withSession(s.confirmEmailCode))
	mux.Handle("POST /api/v1/me/two-factor/email", s.withSession(s.beginEmailCodes))
	mux.Handle("POST /api/v1/me/two-factor/email/confirm", s.withSession(s.enableEmailCodes))
	mux.Handle("DELETE /api/v1/me/two-factor/email", s.withSession(s.disableEmailCodes))
}

// emailCodeGrace is how long a sign-in stays open after its email code expires.
const emailCodeGrace = time.Minute

// errEmailUnavailable means no email code can go to the account now: no mail server is set, or its
// address is not confirmed.
var errEmailUnavailable = errors.New("email codes cannot be sent now: Beacon has no mail server, or your address is not confirmed; sign in another way, or ask an owner to reset your two-factor sign-in")

// emailReady reports whether an email code can go to the account now.
func (a *Auth) emailReady(acc store.Account) bool {
	return acc.EmailCodesOn() && a.Mail.Enabled() && mail.Confirmed(acc)
}

// secondSteps are the second steps the account may take now: its authenticator app, its keys, and email
// codes when a code can be sent.
func (a *Auth) secondSteps(acc store.Account) []string {
	var methods []string
	if acc.TwoFactorEnabled() {
		methods = append(methods, MethodTOTP)
	}
	if len(acc.WebAuthn) > 0 {
		methods = append(methods, MethodSecurityKey)
	}
	if a.emailReady(acc) {
		methods = append(methods, MethodEmail)
	}
	return methods
}

// sendEmailCode makes a code for purpose, bound to bound, and sends it to the account's confirmed
// address, saying which client asked for it. The EmailCode returned says when another may go.
func (a *Auth) sendEmailCode(r *http.Request, acc store.Account, purpose, bound string) (store.EmailCode, error) {
	code, rec, err := a.Store.NewEmailCode(acc.Username, purpose, bound, acc.Email)
	if err != nil {
		return rec, err
	}
	address := ""
	if ip := a.client(r); ip.IsValid() {
		address = ip.String()
	}
	if err := a.Mail.SendCode(acc, mail.Code{Purpose: purpose, Code: code, Expires: rec.Expires, Address: address, UserAgent: r.UserAgent()}); err != nil {
		return rec, err
	}
	return rec, nil
}

// ReconfirmEmailCode sends an email code that Reconfirm takes in the console session bound (its hash).
func (a *Auth) ReconfirmEmailCode(r *http.Request, acc store.Account, bound string) (store.EmailCode, error) {
	switch {
	case !acc.EmailCodesOn():
		return store.EmailCode{}, store.ErrEmailCodesOff
	case !a.emailReady(acc):
		return store.EmailCode{}, errEmailUnavailable
	}
	return a.sendEmailCode(r, acc, store.EmailCodeConfirm, bound)
}

// SignInEmailCode sends an email code for the second step of the sign-in whose challenge this is, and
// keeps the challenge open while the code works. It answers as the steps do, with
// store.ErrEmailCodesOff when the account has no email codes, errEmailUnavailable when none can go, and
// the limits' store.ErrEmailCodeTooSoon and store.ErrEmailCodeLimit.
func (a *Auth) SignInEmailCode(r *http.Request, challenge string) (store.Account, store.EmailCode, error) {
	c, err := a.Store.Challenge(challenge)
	if err != nil {
		a.Fail(r) // guessing challenges counts like guessing tokens
		return store.Account{}, store.EmailCode{}, err
	}
	if a.blocked(r, c.User) {
		return store.Account{}, store.EmailCode{}, ErrBlocked
	}
	acc, ok := a.Store.Account(c.User)
	switch {
	case !ok || acc.Disabled:
		a.Store.EndChallenge(challenge)
		return store.Account{}, store.EmailCode{}, store.ErrDisabled
	case c.Setup || !acc.EmailCodesOn():
		return acc, store.EmailCode{}, store.ErrEmailCodesOff
	case !a.emailReady(acc):
		return acc, store.EmailCode{}, errEmailUnavailable
	}
	rec, err := a.sendEmailCode(r, acc, store.EmailCodeSignIn, c.Hash)
	if err != nil {
		return acc, rec, err
	}
	// a minute past the code, so that a code entered late is told it expired, and another may be asked for
	a.Store.ExtendChallenge(challenge, rec.Expires.Add(emailCodeGrace))
	return acc, rec, nil
}

// EmailCodeStep is the second step of a sign-in with a code sent by email for the challenge PasswordStep
// opened. It answers as CodeStep does: a wrong code (store.ErrBadCode) or one that expired, or none sent
// (store.ErrEmailCodeExpired), counts as a wrong code, and the challenge stays for a few more.
func (a *Auth) EmailCodeStep(r *http.Request, challenge, code string) (Step, error) {
	c, err := a.Store.Challenge(challenge)
	if err != nil {
		a.Fail(r)
		return Step{}, err
	}
	method := store.MethodEmailCode
	if a.blocked(r, c.User) {
		a.note(r, c.User, c.Kind, method, store.SignInLocked, "")
		return Step{}, ErrBlocked
	}
	acc, ok := a.Store.Account(c.User)
	if !ok || acc.Disabled {
		a.Store.EndChallenge(challenge)
		a.note(r, c.User, c.Kind, method, store.SignInDisabled, "")
		return Step{}, store.ErrDisabled
	}
	err = store.ErrEmailCodesOff
	if !c.Setup && acc.EmailCodesOn() {
		err = a.Store.CheckEmailCode(c.User, store.EmailCodeSignIn, c.Hash, acc.Email, code)
	}
	switch {
	case errors.Is(err, store.ErrBadCode), errors.Is(err, store.ErrEmailCodeExpired), errors.Is(err, store.ErrEmailCodesOff):
		a.countFailure(r, c.User)
		a.note(r, c.User, c.Kind, method, store.SignInWrongCode, "")
		if !a.Store.FailChallenge(challenge) {
			return Step{}, store.ErrNoChallenge
		}
		return Step{}, err
	case err != nil:
		return Step{}, err
	}
	a.Store.EndChallenge(challenge)
	acc, _ = a.Store.Account(c.User)
	return Step{Status: StepSignedIn, Account: acc, Method: method, Kind: c.Kind}, nil
}

// useEmailCode reports whether a second step's code is an email code: the method says so, or says
// nothing and the account has email codes without an authenticator app.
func (a *Auth) useEmailCode(challenge, method string) bool {
	switch method {
	case MethodEmail:
		return true
	case "":
		c, err := a.Store.Challenge(challenge)
		if err != nil {
			return false
		}
		acc, ok := a.Store.Account(c.User)
		return ok && acc.EmailCodesOn() && !acc.TwoFactorEnabled()
	}
	return false
}

// maskEmail shows an address to whoever has only the password: its first character and its domain.
func maskEmail(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" {
		return "•••"
	}
	r, _ := utf8.DecodeRuneInString(local)
	return string(r) + "•••@" + domain
}

// EmailCodeSent is the answer to a code sent: where it went (masked for a sign-in), when it expires, and
// when another may be asked for.
type EmailCodeSent struct {
	Email   string    `json:"email"`
	Expires time.Time `json:"expires"`
	NextAt  time.Time `json:"next_at"`
	Left    int       `json:"left"` // codes another may still go for a sign-in, or for this session now
}

func emailCodeSent(email string, rec store.EmailCode) EmailCodeSent {
	return EmailCodeSent{Email: email, Expires: rec.Expires, NextAt: rec.NextAt(), Left: max(0, store.MaxEmailCodes-rec.Sent)}
}

// emailCodeRefused answers what keeps an email code from going, or a code that is not taken; false when
// err is none of them.
func (s *Server) emailCodeRefused(w http.ResponseWriter, rec store.EmailCode, err error) bool {
	switch {
	case errors.Is(err, store.ErrEmailCodeTooSoon):
		w.Header().Set("Retry-After", RetryAfter(max(time.Second, rec.NextAt().Sub(s.Auth.now()))))
		writeError(w, http.StatusTooManyRequests, "two_factor.email_too_soon", err.Error())
	case errors.Is(err, store.ErrEmailCodeLimit):
		w.Header().Set("Retry-After", RetryAfter(store.EmailCodeWindow))
		writeError(w, http.StatusTooManyRequests, "two_factor.email_limit", err.Error())
	case errors.Is(err, store.ErrEmailCodeExpired):
		writeError(w, http.StatusUnauthorized, "auth.code_expired", err.Error())
	case errors.Is(err, store.ErrEmailCodesOff):
		writeError(w, http.StatusConflict, "two_factor.email_off", err.Error())
	case errors.Is(err, store.ErrEmailCodesOn):
		writeError(w, http.StatusConflict, "two_factor.email_on", err.Error())
	case errors.Is(err, errEmailUnavailable):
		writeError(w, http.StatusServiceUnavailable, "two_factor.email_unavailable", err.Error())
	case errors.Is(err, store.ErrEmailUnconfirmed):
		writeError(w, http.StatusConflict, "mail.no_address", err.Error())
	case errors.Is(err, mail.ErrOff), errors.Is(err, mail.ErrNoAddress), errors.Is(err, mail.ErrQueueFull):
		mailError(w, err)
	default:
		return false
	}
	return true
}

// signInEmailCode sends an email code for a sign-in's second step: {challenge} from POST /sign-in,
// answered with where it went, masked, and when it expires (EmailCodeSent).
func (s *Server) signInEmailCode(w http.ResponseWriter, r *http.Request) {
	if !fromSameSite(w, r) {
		return
	}
	var in struct {
		Challenge string `json:"challenge"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	acc, rec, err := s.Auth.SignInEmailCode(r, in.Challenge)
	if err != nil {
		if !s.emailCodeRefused(w, rec, err) {
			s.signInRefused(w, r, acc.Username, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, emailCodeSent(maskEmail(acc.Email), rec))
}

// confirmEmailCode sends an email code for entering the password again in this session (POST
// /sign-in/confirm and the forms that ask for the password and a code): EmailCodeSent.
func (s *Server) confirmEmailCode(w http.ResponseWriter, r *http.Request, c Session) {
	acc := c.Account
	rec, err := s.Auth.ReconfirmEmailCode(r, acc, c.Session.Hash)
	if err != nil {
		if !s.emailCodeRefused(w, rec, err) {
			s.twoFactorError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, emailCodeSent(acc.Email, rec))
}

// beginEmailCodes sends a code to the person's confirmed address, to turn email codes on with it: with
// a recent sign-in, while a mail server is set. Nothing changes until POST
// /me/two-factor/email/confirm.
func (s *Server) beginEmailCodes(w http.ResponseWriter, r *http.Request, c Session) {
	if !s.recentSignIn(w, c, "turning email codes on") {
		return
	}
	acc := c.Account
	var err error
	switch {
	case acc.EmailCodesOn():
		err = store.ErrEmailCodesOn
	case !s.Mail.Enabled():
		err = mail.ErrOff
	case !mail.Confirmed(acc):
		err = store.ErrEmailUnconfirmed
	}
	var rec store.EmailCode
	if err == nil {
		rec, err = s.Auth.sendEmailCode(r, acc, store.EmailCodeEnable, c.Session.Hash)
	}
	if err != nil {
		if !s.emailCodeRefused(w, rec, err) {
			s.twoFactorError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, emailCodeSent(acc.Email, rec))
}

// enableEmailCodes turns email codes on with the code beginEmailCodes sent: {code}. A wrong one counts
// as a wrong sign-in code. Audited (two_factor_email_enable), echoed, and told to the address.
func (s *Server) enableEmailCodes(w http.ResponseWriter, r *http.Request, c Session) {
	var in struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	user := c.Account.Username
	if s.Auth.blocked(r, user) {
		s.signInRefused(w, r, user, ErrBlocked)
		return
	}
	if !s.recentSignIn(w, c, "turning email codes on") {
		return
	}
	if !mail.Confirmed(c.Account) {
		s.emailCodeRefused(w, store.EmailCode{}, store.ErrEmailUnconfirmed)
		return
	}
	err := s.Auth.Store.CheckEmailCode(user, store.EmailCodeEnable, c.Session.Hash, c.Account.Email, in.Code)
	if err == nil {
		_, err = s.Auth.Store.EnableEmailCodes(user, func(_, after store.Account) []store.AuditEntry {
			return store.TwoFactorAudit(s.Auth.now(), c.Principal.Name(), "console", "two_factor_email_enable", user, after.Email)
		})
	} else {
		s.Auth.countFailure(r, user)
	}
	if err != nil {
		if errors.Is(err, store.ErrBadCode) {
			writeError(w, http.StatusBadRequest, "auth.bad_code", err.Error())
		} else if !s.emailCodeRefused(w, store.EmailCode{}, err) {
			s.twoFactorError(w, err)
		}
		return
	}
	s.Bridge.EmailCodesChanged(r.Context(), c.actor(), true)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// disableEmailCodes turns email codes off, with a recent sign-in; not the last second factor while the
// owner requires two-factor sign-in (two_factor.required). The remembered devices go. Audited
// (two_factor_email_disable), echoed, and told to the address.
func (s *Server) disableEmailCodes(w http.ResponseWriter, r *http.Request, c Session) {
	if !s.recentSignIn(w, c, "turning email codes off") {
		return
	}
	user := c.Account.Username
	_, err := s.Auth.Store.DisableEmailCodes(user, s.Auth.policy().RequireTwoFactor, func(_, _ store.Account) []store.AuditEntry {
		return store.TwoFactorAudit(s.Auth.now(), c.Principal.Name(), "console", "two_factor_email_disable", user, "")
	})
	switch {
	case errors.Is(err, store.ErrSecondFactorRequired):
		writeError(w, http.StatusConflict, "two_factor.required", "the owner requires two-factor sign-in; set up an authenticator app or a key before turning email codes off")
		return
	case err != nil:
		if !s.emailCodeRefused(w, store.EmailCode{}, err) {
			s.twoFactorError(w, err)
		}
		return
	}
	s.Bridge.EmailCodesChanged(r.Context(), c.actor(), false)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
