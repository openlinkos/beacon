package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/webauthn"
)

// A person's sign-in and their own account, over REST: signing in (with the second step when two-factor
// sign-in asks for it) and out, entering the password again for a sensitive action, the display name,
// the password, two-factor sign-in, the console sessions; and the sign-in log. Signing in sets the
// console's session cookie; the routes for one's own account take that session, with its CSRF secret in
// X-CSRF-Token on every change. Agents and tokens have no account of their own here.

// ConsoleCookie holds the id of a console session. __Host- keeps it to this host, Secure and on /.
const ConsoleCookie = "__Host-beacon-console"

// CSRFHeader carries a console session's CSRF secret on a change.
const CSRFHeader = "X-CSRF-Token"

func init() {
	Routes = append(Routes,
		"POST /api/v1/sign-out", "POST /api/v1/sign-in/confirm",
		"PATCH /api/v1/me", "PUT /api/v1/me/password",
		"GET /api/v1/me/two-factor", "POST /api/v1/me/two-factor", "POST /api/v1/me/two-factor/confirm",
		"DELETE /api/v1/me/two-factor", "POST /api/v1/me/two-factor/recovery-codes",
		"GET /api/v1/me/sessions", "DELETE /api/v1/me/sessions", "DELETE /api/v1/me/sessions/{id}",
		"GET /api/v1/sign-ins")
}

// PublicRoutes are the routes open without a credential, for the test that keeps the OpenAPI
// description in step.
var PublicRoutes = []string{descriptionRoute, "GET /api/v1/sign-in", "POST /api/v1/sign-in", "POST /api/v1/sign-in/two-factor"}

func (s *Server) registerAccount(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/sign-in", s.signInInfo)
	mux.HandleFunc("POST /api/v1/sign-in", s.signIn)
	mux.HandleFunc("POST /api/v1/sign-in/two-factor", s.signInCode)
	mux.Handle("POST /api/v1/sign-out", s.withSession(s.signOut))
	mux.Handle("POST /api/v1/sign-in/confirm", s.withSession(s.confirmSignIn))
	mux.Handle("PATCH /api/v1/me", s.withSession(s.updateMe))
	mux.Handle("PUT /api/v1/me/password", s.withSession(s.changePassword))
	mux.Handle("GET /api/v1/me/two-factor", s.withSession(s.twoFactorStatus))
	mux.Handle("POST /api/v1/me/two-factor", s.withSession(s.beginTwoFactor))
	mux.Handle("POST /api/v1/me/two-factor/confirm", s.withSession(s.confirmTwoFactor))
	mux.Handle("DELETE /api/v1/me/two-factor", s.withSession(s.disableTwoFactor))
	mux.Handle("POST /api/v1/me/two-factor/recovery-codes", s.withSession(s.newRecoveryCodes))
	mux.Handle("GET /api/v1/me/sessions", s.withSession(s.mySessions))
	mux.Handle("DELETE /api/v1/me/sessions", s.withSession(s.endOtherSessions))
	mux.Handle("DELETE /api/v1/me/sessions/{id}", s.withSession(s.endMySession))
	mux.Handle("GET /api/v1/sign-ins", s.with("", s.signIns))
}

// ---- the console session

// Session is a person signed in to the console: the session's id (from the cookie), the session, and who
// it resolves to now.
type Session struct {
	ID        string
	Session   store.ConsoleSession
	Principal store.Principal
	Account   store.Account
}

// actor is who the session is to the bridge.
func (c Session) actor() bridge.Actor { return bridge.ActorOf(c.Principal, "console") }

// ConsoleSessionOf returns the console session the request carries, if it is a person's that has not
// ended and whose account may still act.
func (s *Server) ConsoleSessionOf(r *http.Request) (Session, bool) {
	c, err := r.Cookie(ConsoleCookie)
	if err != nil || c.Value == "" {
		return Session{}, false
	}
	st := s.Auth.Store
	cs, err := st.ConsoleSessionByID(c.Value)
	if err != nil || cs.User == "" {
		return Session{}, false
	}
	a, ok := st.Account(cs.User)
	p, live := st.AccountPrincipal(cs.User)
	if !ok || !live || a.Disabled {
		_ = st.DeleteConsoleSession(c.Value)
		return Session{}, false
	}
	return Session{ID: c.Value, Session: cs, Principal: p, Account: a}, true
}

// withSession guards h with a person's console session; a change also needs the session's CSRF secret
// in X-CSRF-Token and, when the browser says, a request from Beacon's own pages. What it guards is a
// person's own (store.ErrPersonOnly): a bearer credential that works is refused with auth.person_required.
func (s *Server) withSession(h func(w http.ResponseWriter, r *http.Request, c Session)) http.Handler {
	return guarded{person: true, HandlerFunc: func(w http.ResponseWriter, r *http.Request) {
		c, ok := s.ConsoleSessionOf(r)
		if !ok {
			s.noSession(w, r, "sign in to Beacon")
			return
		}
		switch {
		case !sameOrigin(r):
			writeError(w, http.StatusForbidden, "auth.cross_origin", "the console's session is accepted only from Beacon's own pages")
			return
		case !safeMethod(r.Method) && !equalSecret(r.Header.Get(CSRFHeader), c.Session.CSRF):
			writeError(w, http.StatusForbidden, "auth.csrf", "the X-CSRF-Token header is missing or does not match the session; reload the console and try again")
			return
		}
		s.Auth.Store.TouchConsoleSession(c.Session)
		h(w, s.withClient(r), c)
	}}
}

// noSession answers a request without the console session it takes: an agent or a token, whose credential
// works, is told that this stays a person's (auth.person_required), anyone else to sign in, as msg says.
func (s *Server) noSession(w http.ResponseWriter, r *http.Request, msg string) {
	if c, ok := callOf(r); strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || ok && c.as != nil {
		s.withPrincipal("", func(w http.ResponseWriter, _ *http.Request, _ store.Principal) {
			personOnlyError(w, store.ErrPersonOnly)
		}).ServeHTTP(w, r)
		return
	}
	writeError(w, http.StatusUnauthorized, "auth.required", msg)
}

// Recent reports whether p, a person in a console session (store.Principal.InConsoleSession), signed in
// or entered their password again within the security settings' recent sign-in window, or within, when
// that is shorter. The vault keeps a window of its own.
func (a *Auth) Recent(p store.Principal, within time.Duration) bool {
	d := a.policy().RecentSignIn
	if within > 0 && within < d {
		d = within
	}
	return a.Store.RecentSignIn(p, d)
}

func (s *Server) sessionCookie(id string, expires time.Time) *http.Cookie {
	c := &http.Cookie{Name: ConsoleCookie, Value: id, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
	if expires.IsZero() {
		c.MaxAge = -1
	} else {
		c.Expires = expires.UTC()
		c.MaxAge = max(1, int(expires.Sub(s.Auth.now()).Seconds()))
	}
	return c
}

// ---- signing in and out

// SignedIn is the answer to a finished sign-in: who, until when, the CSRF secret for changes, where to
// go next, and the recovery codes when two-factor sign-in was set up on the way.
type SignedIn struct {
	Status        string                   `json:"status"`
	User          bridge.UserView          `json:"user"`
	Expires       time.Time                `json:"expires"`
	CSRF          string                   `json:"csrf"`
	Next          string                   `json:"next,omitempty"`
	RecoveryCodes []string                 `json:"recovery_codes,omitempty"`
	Session       bridge.SignInSessionView `json:"session"`
}

// localNext keeps a next path on this site, or nothing.
func localNext(next string) string {
	odd := func(r rune) bool { return r <= ' ' || r == 0x7f || r == '\\' }
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsFunc(next, odd) {
		return ""
	}
	if u, err := url.Parse(next); err != nil || u.Host != "" || u.Scheme != "" {
		return ""
	}
	return next
}

// signInRefused answers a refused step with its stable code.
func (s *Server) signInRefused(w http.ResponseWriter, r *http.Request, username string, err error) {
	switch {
	case errors.Is(err, ErrBlocked):
		wait := time.Minute
		if d, ok := s.Auth.BlockedFor(r); ok {
			wait = d
		}
		if d, ok := s.Auth.UserBlockedFor(r, username); ok && d > wait {
			wait = d
		}
		w.Header().Set("Retry-After", RetryAfter(wait))
		writeError(w, http.StatusTooManyRequests, "auth.too_many_failures", "too many failed sign-ins; try again in "+WaitWords(wait))
	case errors.Is(err, store.ErrDisabled):
		writeError(w, http.StatusForbidden, "auth.disabled", "this account is disabled; an owner can enable it")
	case errors.Is(err, store.ErrBadCredentials):
		writeError(w, http.StatusUnauthorized, "auth.bad_credentials", "wrong username or password")
	case errors.Is(err, store.ErrBadCode):
		writeError(w, http.StatusUnauthorized, "auth.bad_code", err.Error())
	case errors.Is(err, store.ErrEmailCodeExpired):
		writeError(w, http.StatusUnauthorized, "auth.code_expired", err.Error())
	case errors.Is(err, store.ErrNoChallenge):
		writeError(w, http.StatusUnauthorized, "auth.challenge_expired", err.Error())
	case errors.Is(err, errEmailUnavailable):
		writeError(w, http.StatusServiceUnavailable, "two_factor.email_unavailable", err.Error())
	case errors.Is(err, store.ErrEmailCodesOff):
		writeError(w, http.StatusConflict, "two_factor.email_off", err.Error())
	case errors.Is(err, store.ErrTwoFactorUnavailable):
		writeError(w, http.StatusServiceUnavailable, "two_factor.unavailable", err.Error())
	case errors.Is(err, errBadKey):
		writeError(w, http.StatusUnauthorized, "auth.bad_key", err.Error())
	case errors.Is(err, errNoKeys):
		writeError(w, http.StatusNotFound, "webauthn.not_found", err.Error())
	case errors.Is(err, store.ErrWebAuthnChallenge):
		writeError(w, http.StatusBadRequest, "webauthn.challenge_expired", err.Error())
	case errors.Is(err, store.ErrWebAuthnBusy):
		w.Header().Set("Retry-After", RetryAfter(store.WebAuthnChallengeTTL))
		writeError(w, http.StatusServiceUnavailable, "webauthn.busy", err.Error())
	case errors.Is(err, webauthn.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "webauthn.unavailable", err.Error())
	default:
		s.Log.Error("sign-in failed", "err", err)
		writeError(w, http.StatusInternalServerError, "auth.failed", "signing in failed; try again")
	}
}

// finish starts the session of a finished sign-in and answers with it. A sign-in from a browser of a new
// kind, or one that remembered the browser, is told to the person's confirmed address.
func (s *Server) finish(w http.ResponseWriter, r *http.Request, step Step, next string) {
	newBrowser := s.newBrowser(r, step.Account.Username) // before this sign-in is in the log
	id, cs, err := s.Auth.StartSession(r, step)
	if err != nil {
		s.signInRefused(w, r, step.Account.Username, err)
		return
	}
	s.signInNotice(r, step, newBrowser)
	http.SetCookie(w, s.sessionCookie(id, cs.Expires))
	_ = s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: step.Account.Username, Via: "console", Action: "console_sign_in",
		Detail: step.Method + ", until " + cs.Expires.UTC().Format(time.RFC3339)})
	views := bridge.SignInSessionViews([]store.ConsoleSession{cs}, cs.Hash)
	writeJSON(w, http.StatusOK, SignedIn{Status: StepSignedIn, User: s.Bridge.UserViewOf(step.Account), Expires: cs.Expires, CSRF: cs.CSRF,
		Next: next, RecoveryCodes: step.RecoveryCodes, Session: views[0]})
}

// fromSameSite refuses a request a browser marks as coming from another site: signing in sets the
// session's cookie, and no other site may sign a person in with an account of its choosing.
func fromSameSite(w http.ResponseWriter, r *http.Request) bool {
	if !sameOrigin(r) {
		writeError(w, http.StatusForbidden, "auth.cross_origin", "sign in from Beacon's own pages")
		return false
	}
	return true
}

// signIn is the first step: {username, password, next}. It answers the finished sign-in, or the second
// step to take: {status: two_factor, challenge, expires} or {status: two_factor_setup, challenge, expires,
// secret, otpauth_uri}.
// signInInfo is what the sign-in page needs before anyone signs in: whether Beacon has no account yet,
// so that the page says how the first is made (beacon setup on its host) rather than ask for a password
// nobody has.
func (s *Server) signInInfo(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]bool{"setup_required": !s.Auth.Store.HasAccounts()})
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	if !fromSameSite(w, r) {
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Next     string `json:"next"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	next := localNext(in.Next)
	step, err := s.Auth.PasswordStep(r, in.Username, in.Password, SignInKind(next))
	if err != nil {
		s.signInRefused(w, r, in.Username, err)
		return
	}
	if step.Status != StepSignedIn {
		writeJSON(w, http.StatusOK, step)
		return
	}
	s.finish(w, r, step, next)
}

// signInCode is the second step: {challenge, code} or {challenge, credential}, where code is the
// authenticator's current code or a recovery code (or, when setting up, the new authenticator's first
// code), or with method email the code POST /sign-in/two-factor/email sent (emailcodes.go), and
// credential a security key's answer to the options POST /sign-in/two-factor/options gave. With
// remember, this browser skips the second step for 30 days (webauthn.go).
func (s *Server) signInCode(w http.ResponseWriter, r *http.Request) {
	if !fromSameSite(w, r) {
		return
	}
	var in struct {
		Challenge  string          `json:"challenge"`
		Code       string          `json:"code"`
		Credential json.RawMessage `json:"credential"`
		Method     string          `json:"method"` // email for a code sent by email; none: as the account has it
		Remember   bool            `json:"remember"`
		Next       string          `json:"next"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	user := ""
	if c, err := s.Auth.Store.Challenge(in.Challenge); err == nil {
		user = c.User
	}
	var step Step
	var err error
	switch {
	case len(in.Credential) > 0 && string(in.Credential) != "null":
		step, err = s.Auth.KeyStep(r, in.Challenge, in.Credential)
	case s.Auth.useEmailCode(in.Challenge, in.Method):
		step, err = s.Auth.EmailCodeStep(r, in.Challenge, in.Code)
	default:
		step, err = s.Auth.CodeStep(r, in.Challenge, in.Code)
	}
	if err != nil {
		s.signInRefused(w, r, user, err)
		return
	}
	if in.Remember {
		step.Remembered = s.rememberDevice(w, r, step.Account.Username)
	}
	s.finish(w, r, step, localNext(in.Next))
}

func (s *Server) signOut(w http.ResponseWriter, _ *http.Request, c Session) {
	_ = s.Auth.Store.DeleteConsoleSession(c.ID)
	http.SetCookie(w, s.sessionCookie("", time.Time{}))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// passwordAndCode is what a sensitive change asks for again: the password, and a code when the person
// signs in with codes (from the authenticator app, a recovery code, or the email code POST
// /sign-in/confirm/email sent).
type passwordAndCode struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

// reconfirm checks the password (and code) again, answering the refusal itself.
func (s *Server) reconfirm(w http.ResponseWriter, r *http.Request, c Session, in passwordAndCode) bool {
	err := s.Auth.Reconfirm(r, c.Account.Username, in.Password, in.Code, c.Session.Hash)
	switch {
	case err == nil:
		return true
	case errors.Is(err, store.ErrBadCredentials):
		writeError(w, http.StatusForbidden, "auth.bad_password", "the password is wrong")
	default:
		s.signInRefused(w, r, c.Account.Username, err)
	}
	return false
}

// confirmSignIn takes the password (and the code, with two-factor sign-in) again, so that sensitive
// actions work in this session for the recent sign-in window.
func (s *Server) confirmSignIn(w http.ResponseWriter, r *http.Request, c Session) {
	var in passwordAndCode
	if !readJSON(w, r, &in) || !s.reconfirm(w, r, c, in) {
		return
	}
	cs, err := s.Auth.Store.ConfirmConsoleSession(c.ID)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "auth.required", "sign in to Beacon")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"confirmed": cs.Confirmed, "until": cs.Confirmed.Add(s.Auth.policy().RecentSignIn)})
}

// ---- the person's own account

// updateMe changes the person's display name, their email address, or both: {display_name, email}. A new
// address ("" removes it) takes a recent sign-in, is unconfirmed until they open the link sent there,
// and the confirmed address it replaces is told.
func (s *Server) updateMe(w http.ResponseWriter, r *http.Request, c Session) {
	var in struct {
		DisplayName *string `json:"display_name"`
		Email       *string `json:"email"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	u := s.Bridge.UserViewOf(c.Account)
	if in.Email != nil {
		clean, err := store.CleanEmail(*in.Email)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		if clean != c.Account.Email && !s.recentSignIn(w, c, "changing your email address") {
			return
		}
	}
	if in.DisplayName != nil {
		var err error
		if u, err = s.Bridge.UpdateProfile(r.Context(), c.actor(), *in.DisplayName); err != nil {
			s.peopleError(w, err, "user.not_found")
			return
		}
	}
	if in.Email != nil {
		var err error
		if u, err = s.Bridge.SetEmail(r.Context(), c.actor(), c.Account.Username, *in.Email); err != nil {
			s.peopleError(w, err, "user.not_found")
			return
		}
	}
	writeJSON(w, http.StatusOK, u)
}

// changePassword changes the person's password; their other sessions end, this one stays.
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, c Session) {
	var in struct {
		Current  string `json:"current_password"`
		Password string `json:"new_password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if s.Auth.blocked(r, c.Account.Username) {
		s.signInRefused(w, r, c.Account.Username, ErrBlocked)
		return
	}
	err := s.Bridge.ChangePassword(r.Context(), c.actor(), in.Current, in.Password, c.ID)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case errors.Is(err, store.ErrBadCredentials):
		s.Auth.countFailure(r, c.Account.Username)
		writeError(w, http.StatusForbidden, "auth.bad_password", "the current password is wrong")
	case errors.Is(err, store.ErrPasswordShort), errors.Is(err, store.ErrPasswordLong), errors.Is(err, store.ErrPasswordUsername), errors.Is(err, store.ErrPasswordCommon):
		writeError(w, http.StatusBadRequest, "password.weak", err.Error())
	default:
		s.peopleError(w, err, "user.not_found")
	}
}

// TwoFactorStatus is a person's two-factor sign-in as they see it: Enabled is the authenticator app;
// SecurityKeys counts their passkeys and security keys, each a second factor too; EmailCodes says
// whether they sign in with codes sent by email (emailcodes.go), and EmailCodesAvailable whether a code
// can go to them now: a mail server is set and their address is confirmed.
type TwoFactorStatus struct {
	Enabled             bool      `json:"enabled"`
	Since               time.Time `json:"since,omitzero"`
	RecoveryCodesLeft   int       `json:"recovery_codes_left"`
	SecurityKeys        int       `json:"security_keys"`
	EmailCodes          bool      `json:"email_codes"`
	EmailCodesSince     time.Time `json:"email_codes_since,omitzero"`
	EmailCodesAvailable bool      `json:"email_codes_available"`
	Required            bool      `json:"required"` // the owner requires it of everyone
}

func (s *Server) twoFactorStatus(w http.ResponseWriter, _ *http.Request, c Session) {
	a := c.Account
	st := TwoFactorStatus{Enabled: a.TwoFactorEnabled(), RecoveryCodesLeft: a.RecoveryCodesLeft(), SecurityKeys: len(a.WebAuthn),
		EmailCodes: a.EmailCodesOn(), EmailCodesSince: a.EmailCodes, EmailCodesAvailable: s.Mail.Enabled() && mail.Confirmed(a),
		Required: s.Auth.policy().RequireTwoFactor}
	if st.Enabled {
		st.Since = a.TwoFactor.Enabled
	}
	writeJSON(w, http.StatusOK, st)
}

// beginTwoFactor makes a new authenticator secret, after the password (and, when two-factor sign-in is
// on already, a code from the current authenticator). It answers {secret, otpauth_uri}: show the URI as
// a QR code. Nothing changes until POST /api/v1/me/two-factor/confirm.
func (s *Server) beginTwoFactor(w http.ResponseWriter, r *http.Request, c Session) {
	var in passwordAndCode
	if !readJSON(w, r, &in) || !s.reconfirm(w, r, c, in) {
		return
	}
	setup, err := s.Auth.Store.BeginTwoFactor(c.Account.Username, s.Auth.policy().Issuer)
	if err != nil {
		s.twoFactorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": setup.Secret, "otpauth_uri": setup.Key.URI()})
}

func (s *Server) twoFactorError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrBadCode):
		writeError(w, http.StatusBadRequest, "auth.bad_code", err.Error())
	case errors.Is(err, store.ErrNoPendingTwoFactor):
		writeError(w, http.StatusConflict, "two_factor.not_pending", err.Error())
	case errors.Is(err, store.ErrTwoFactorOff):
		writeError(w, http.StatusConflict, "two_factor.off", err.Error())
	case errors.Is(err, store.ErrTwoFactorUnavailable):
		writeError(w, http.StatusServiceUnavailable, "two_factor.unavailable", err.Error())
	case errors.Is(err, store.ErrUnrecorded), errors.Is(err, bridge.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		s.Log.Error("two-factor operation failed", "err", err)
		writeError(w, http.StatusInternalServerError, "two_factor.failed", "the change failed; try again")
	}
}

// confirmTwoFactor turns two-factor sign-in on with the new authenticator's first code, and answers the
// recovery codes, shown this once.
func (s *Server) confirmTwoFactor(w http.ResponseWriter, r *http.Request, c Session) {
	var in struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if s.Auth.blocked(r, c.Account.Username) {
		s.signInRefused(w, r, c.Account.Username, ErrBlocked)
		return
	}
	action := "two_factor_enable"
	if c.Account.TwoFactorEnabled() {
		action = "two_factor_replace"
	}
	codes, err := s.Auth.Store.ConfirmTwoFactor(c.Account.Username, in.Code, func(_, after store.Account) []store.AuditEntry {
		return store.TwoFactorAudit(s.Auth.now(), c.Principal.Name(), "console", action, after.Username, "")
	})
	if errors.Is(err, store.ErrBadCode) {
		s.Auth.countFailure(r, c.Account.Username)
	}
	if err != nil {
		s.twoFactorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

// disableTwoFactor turns the authenticator app off, with the password and a code; not while the owner
// requires two-factor sign-in, unless a passkey, a security key or email codes stay. The remembered
// devices go.
func (s *Server) disableTwoFactor(w http.ResponseWriter, r *http.Request, c Session) {
	var in passwordAndCode
	if !readJSON(w, r, &in) {
		return
	}
	if !c.Account.TwoFactorEnabled() {
		s.twoFactorError(w, store.ErrTwoFactorOff)
		return
	}
	if s.Auth.policy().RequireTwoFactor && len(c.Account.WebAuthn) == 0 && !c.Account.EmailCodesOn() {
		writeError(w, http.StatusConflict, "two_factor.required", "the owner requires two-factor sign-in; set up a new authenticator instead of turning it off")
		return
	}
	if !s.reconfirm(w, r, c, in) {
		return
	}
	_, err := s.Auth.Store.RemoveTwoFactor(c.Account.Username, func(_, after store.Account) []store.AuditEntry {
		return store.TwoFactorAudit(s.Auth.now(), c.Principal.Name(), "console", "two_factor_disable", after.Username, "")
	})
	if err != nil {
		s.twoFactorError(w, err)
		return
	}
	s.Mail.Notify(r.Context(), c.Account.Username, mail.Notice{Kind: mail.NoticeTwoFactorOff})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// newRecoveryCodes replaces the recovery codes, with the password and a code, and answers the new ones.
func (s *Server) newRecoveryCodes(w http.ResponseWriter, r *http.Request, c Session) {
	var in passwordAndCode
	if !readJSON(w, r, &in) {
		return
	}
	if !c.Account.TwoFactorEnabled() {
		s.twoFactorError(w, store.ErrTwoFactorOff)
		return
	}
	if !s.reconfirm(w, r, c, in) {
		return
	}
	codes, err := s.Auth.Store.NewRecoveryCodes(c.Account.Username, func(_, after store.Account) []store.AuditEntry {
		return store.TwoFactorAudit(s.Auth.now(), c.Principal.Name(), "console", "two_factor_recovery_codes", after.Username, "")
	})
	if err != nil {
		s.twoFactorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

// ---- sessions

func (s *Server) mySessions(w http.ResponseWriter, _ *http.Request, c Session) {
	writeJSON(w, http.StatusOK, map[string]any{"sessions": bridge.SignInSessionViews(s.Auth.Store.AccountSessions(c.Account.Username), c.Session.Hash)})
}

func (s *Server) endMySession(w http.ResponseWriter, r *http.Request, c Session) {
	id := r.PathValue("id")
	if s.SSH != nil && slices.ContainsFunc(s.Auth.Store.ConnectTokens(c.Account.Username), func(t store.ConsoleSession) bool { return t.ID() == id }) {
		// a connection token: revoked as such, which closes what it opened (connect_tokens.go)
		if _, err := s.SSH.RevokeConnectToken(r.Context(), gateActor(c.actor()), id); err != nil {
			s.gateError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	if err := s.Auth.Store.EndAccountSession(c.Account.Username, id); err != nil {
		writeError(w, http.StatusNotFound, "session.not_found", "no such session of yours")
		return
	}
	_ = s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: c.Principal.Name(), Via: "console", Action: "console_sign_out", Target: c.Account.Username, Detail: id})
	if id == c.Session.ID() {
		http.SetCookie(w, s.sessionCookie("", time.Time{}))
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// endOtherSessions signs the person out everywhere but here.
func (s *Server) endOtherSessions(w http.ResponseWriter, _ *http.Request, c Session) {
	n := s.Auth.Store.DeleteAccountSessions(c.Account.Username, c.ID)
	s.Bridge.Recheck() // what their connection tokens opened closes at once
	_ = s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: c.Principal.Name(), Via: "console", Action: "console_sign_out", Target: c.Account.Username, Detail: "other sessions: " + strconv.Itoa(n)})
	writeJSON(w, http.StatusOK, map[string]int{"ended": n})
}

// ---- the sign-in log

// signIns reads the sign-in log: username, kind (console, oauth, ssh), result, from and to (RFC 3339),
// limit (1 to 1000, 100 by default) and offset; or after, for what was recorded since. An administrator
// reads everyone's; a person their own.
func (s *Server) signIns(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	q := r.URL.Query()
	f := store.SignInFilter{Username: strings.ToLower(strings.TrimSpace(q.Get("username"))), Kind: q.Get("kind"), Result: q.Get("result"), Limit: 100}
	asCSV, ok := wantsCSV(w, r)
	if !ok {
		return
	}
	if asCSV && !exportParams(w, q, &f.Limit, &f.Offset) || !asCSV && !pageParams(w, q, &f.Limit, &f.Offset) {
		return
	}
	if !timeParams(w, q, &f.From, &f.To) {
		return
	}
	if asCSV {
		if !noAfter(w, q) {
			s.exportSignIns(w, who, f)
		}
		return
	}
	if q.Has("after") && s.Bridge.MayReadSignIns(who) == nil { // whoever may not is told so below, and nothing of the log
		st := s.Auth.Store
		if f.Resume = true; !afterParam(w, q, st.SignInHead, st.SignInBefore, &f.After, &f.MaxSeq) {
			return
		}
	}
	out, total, err := s.Bridge.SignIns(who, f)
	switch {
	case errors.Is(err, bridge.ErrForbidden):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case err != nil:
		s.Log.Error("sign-in log unreadable", "err", err)
		writeError(w, http.StatusInternalServerError, "sign_ins.unavailable", "the sign-in log cannot be read")
	default:
		answer := map[string]any{"sign_ins": out, "total": total}
		if f.Resume {
			answer["resume"] = f.MaxSeq
			if total > len(out) && len(out) > 0 {
				answer["resume"], answer["more"] = out[len(out)-1].Seq, true
			}
		}
		writeJSON(w, http.StatusOK, answer)
	}
}

// exportSignIns answers with the sign-ins f selects as CSV, as far as who may read them.
func (s *Server) exportSignIns(w http.ResponseWriter, who bridge.Actor, f store.SignInFilter) {
	start := f.Offset
	if f.To.IsZero() { // what comes in while the export reads its pages does not move them
		f.To = time.Now()
	}
	out, total, err := exportPages(start, f.Limit, func(offset, n int) ([]store.SignIn, int, error) {
		f.Offset, f.Limit = offset, n
		return s.Bridge.SignIns(who, f)
	})
	switch {
	case errors.Is(err, bridge.ErrForbidden):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
		return
	case err != nil:
		s.Log.Error("sign-in log unreadable", "err", err)
		writeError(w, http.StatusInternalServerError, "sign_ins.unavailable", "the sign-in log cannot be read")
		return
	}
	rows := make([][]string, 0, len(out))
	for _, x := range out {
		rows = append(rows, []string{strconv.FormatUint(x.Seq, 10), csvTime(x.Time), x.Username, x.Agent, x.Kind, x.Method, x.Result,
			x.Address, x.UserAgent, x.Detail})
	}
	writeCSV(w, "sign-ins", []string{"seq", "time", "username", "agent", "kind", "method", "result", "address", "user_agent", "detail"},
		rows, total, start+len(out) < total)
}

// pageParams reads limit (1 to 1000) and offset (0 or more) into their places, keeping what is there
// when a parameter is absent.
func pageParams(w http.ResponseWriter, q url.Values, limit, offset *int) bool {
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			writeError(w, http.StatusBadRequest, "bad_input", "limit is 1 to 1000")
			return false
		}
		*limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "bad_input", "offset is 0 or more")
			return false
		}
		*offset = n
	}
	return true
}

// maxExcluded is how many names one exclude leaves out at most.
const maxExcluded = 100

// excludeParam reads exclude, the comma-separated names of what a list leaves out: kinds of session
// or of command record, actions of the audit log. A name nothing has leaves nothing out.
func excludeParam(w http.ResponseWriter, q url.Values, into *[]string) bool {
	for _, v := range strings.Split(q.Get("exclude"), ",") {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(*into, v) {
			*into = append(*into, v)
		}
		if len(*into) > maxExcluded {
			writeError(w, http.StatusBadRequest, "bad_input", "exclude takes at most "+strconv.Itoa(maxExcluded)+" names")
			return false
		}
	}
	return true
}

// timeParams reads from and to (RFC 3339).
func timeParams(w http.ResponseWriter, q url.Values, from, to *time.Time) bool {
	for name, at := range map[string]*time.Time{"from": from, "to": to} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeError(w, http.StatusBadRequest, "bad_input", name+" is an RFC 3339 time")
				return false
			}
			*at = t
		}
	}
	return true
}
