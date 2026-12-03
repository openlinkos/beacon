package api

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/passwords"
	"github.com/openlinkos/beacon/internal/store"
)

// Signing a person in, in one or two steps. The first takes the username and the password; when the
// account has a second factor, or the owner requires one and the person has yet to set it up, it opens
// a challenge for the second step, which takes a code from the authenticator app or a recovery code (or,
// when setting up, the first code from the new authenticator), a security key's answer (webauthn.go),
// or a code sent by email (emailcodes.go).
// A browser remembered for the account skips the second step; the password is asked all the same. A
// passkey signs in alone, as both factors (webauthn.go). Every step counts failures against the same
// limits (per address and per username), and every attempt goes to the sign-in log. The REST routes
// (account.go, webauthn.go) go through here.

// SignInPolicy is what signing in needs from the settings.
type SignInPolicy struct {
	RequireTwoFactor bool
	SessionLifetime  time.Duration
	RecentSignIn     time.Duration
	Issuer           string // how authenticator apps name this Beacon
	PublicURL        string // where Beacon's pages are: passkeys are bound to its host
	// Password are the owner's rules for new sign-in passwords (passwordrules.go).
	Password passwords.Rules
}

// DefaultPolicy is the policy without settings: two-factor sign-in optional, 12-hour sign-ins, ten
// minutes of recent sign-in.
var DefaultPolicy = SignInPolicy{SessionLifetime: 12 * time.Hour, RecentSignIn: 10 * time.Minute, Issuer: "Beacon", Password: passwords.Default}

// PolicyOf reads the sign-in policy from the settings.
func PolicyOf(c *config.Config) SignInPolicy {
	p := DefaultPolicy
	if c == nil {
		return p
	}
	p.RequireTwoFactor = c.Security.RequireTwoFactor
	if d := c.Security.SessionLifetime.D(); d > 0 {
		p.SessionLifetime = d
	}
	if d := c.Security.RecentSignIn.D(); d > 0 {
		p.RecentSignIn = d
	}
	if u, err := url.Parse(c.PublicURL); err == nil && u.Host != "" {
		p.Issuer = "Beacon (" + u.Hostname() + ")"
	}
	p.PublicURL = c.PublicURL
	p.Password = c.Security.Password.Normal()
	return p
}

// policy is the sign-in policy now.
func (a *Auth) policy() SignInPolicy {
	if a.Policy != nil {
		return a.Policy()
	}
	return DefaultPolicy
}

// Where a sign-in stands.
const (
	StepSignedIn       = "signed_in"
	StepTwoFactor      = "two_factor"       // give a code from the authenticator app, or a recovery code
	StepTwoFactorSetup = "two_factor_setup" // set up an authenticator app, then give its first code
)

// The second steps a sign-in may take, as Step.Methods names them.
const (
	MethodTOTP        = store.MethodTOTP        // a code from the authenticator app, or a recovery code
	MethodSecurityKey = store.MethodSecurityKey // a passkey or a security key
	MethodEmail       = "email"                 // a code sent by email (POST /sign-in/two-factor/email)
)

// Step is where a sign-in stands after a step: signed in (the account, how), or waiting for its second
// step with the challenge to answer, the Methods it takes (totp: a code or a recovery code;
// security_key; email: a code sent by email) and, when setting up, the new authenticator's secret and
// otpauth URI. RecoveryCodes are shown once, after setting up.
type Step struct {
	Status        string    `json:"status"`
	Challenge     string    `json:"challenge,omitempty"`
	Expires       time.Time `json:"expires,omitzero"`
	Methods       []string  `json:"methods,omitempty"`
	Secret        string    `json:"secret,omitempty"`
	URI           string    `json:"otpauth_uri,omitempty"`
	RecoveryCodes []string  `json:"recovery_codes,omitempty"`

	Account store.Account `json:"-"`
	Method  string        `json:"-"`
	Kind    string        `json:"-"`
	// Remembered says the second step remembered the browser, which the person's notice tells.
	Remembered bool `json:"-"`
}

// SignInKind is what a sign-in that goes on to next is for: an OAuth client's consent, or the console.
func SignInKind(next string) string {
	if u, err := url.Parse(next); err == nil && u.Path == "/oauth/authorize" {
		return store.SignInOAuth
	}
	return store.SignInConsole
}

// lockNoteEvery is how often a refused attempt from a locked address is written to the sign-in log for
// one username: a client that keeps trying fills no log.
const lockNoteEvery = time.Minute

// note writes an attempt to the sign-in log. A failure to write it is logged by the store's caller only
// as far as the error goes: the sign-in itself does not depend on it.
func (a *Auth) note(r *http.Request, username, kind, method, result, detail string) {
	addr := a.client(r)
	if result == store.SignInLocked {
		key := userAddr{user: normalUser(username), addr: addrKey(addr)}
		a.mu.Lock()
		recent := a.lockNoted.m != nil && a.now().Sub(a.lockNoted.m[key]) < lockNoteEvery
		if !recent {
			a.lockNoted.note(key, a.now())
		}
		a.mu.Unlock()
		if recent {
			return
		}
	}
	address := ""
	if addr.IsValid() {
		address = addr.String()
	}
	_ = a.Store.RecordSignIn(store.SignIn{Username: normalUser(username), Kind: kind, Method: method, Result: result,
		Address: address, UserAgent: r.UserAgent(), Detail: detail})
}

// countFailure counts a wrong password or code from the request's client for username.
func (a *Auth) countFailure(r *http.Request, username string) {
	username = normalUser(username)
	addr := addrKey(a.client(r))
	a.mu.Lock()
	now := a.now()
	a.fails.count(addr, now, maxFails)
	a.userFails.count(username, now, maxUserFails)
	a.userAddrFails.count(userAddr{user: username, addr: addr}, now, maxUserAddrFails)
	a.mu.Unlock()
}

// blocked reports whether the request's client may not try username now: its address is locked, or the
// username is locked to it.
func (a *Auth) blocked(r *http.Request, username string) bool {
	username = normalUser(username)
	addr := addrKey(a.client(r))
	a.mu.Lock()
	defer a.mu.Unlock()
	_, locked := a.left(a.fails.get(addr), maxFails)
	if !locked {
		_, locked = a.userLocked(username, addr)
	}
	return locked
}

// PasswordStep is the first step of a sign-in to kind (store.SignInConsole or SignInOAuth). It answers
// ErrBlocked after too many failures, store.ErrBadCredentials for a wrong username or password, and
// store.ErrDisabled for a disabled account; otherwise the person is signed in, or the Step says what the
// second step asks for. A browser remembered for the account (RememberCookie) signs in without it.
func (a *Auth) PasswordStep(r *http.Request, username, password, kind string) (Step, error) {
	username = normalUser(username)
	acc, err := a.SignIn(r, username, password)
	switch {
	case errors.Is(err, ErrBlocked):
		a.note(r, username, kind, store.MethodPassword, store.SignInLocked, "")
		return Step{}, err
	case errors.Is(err, store.ErrDisabled):
		a.note(r, username, kind, store.MethodPassword, store.SignInDisabled, "")
		return Step{}, err
	case errors.Is(err, store.ErrBadCredentials):
		a.note(r, username, kind, store.MethodPassword, store.SignInWrongPassword, "")
		return Step{}, err
	case err != nil:
		return Step{}, err
	}
	a.notePassword(acc, password)
	pol := a.policy()
	switch {
	case acc.HasSecondFactor():
		if a.remembered(r, acc.Username) {
			return Step{Status: StepSignedIn, Account: acc, Method: store.MethodRememberedDevice, Kind: kind}, nil
		}
		methods := a.secondSteps(acc)
		if len(methods) == 0 { // email codes alone, and none can be sent: an owner resets two-factor sign-in
			a.note(r, username, kind, store.MethodEmailCode, store.SignInRefused, "email codes cannot be sent")
			return Step{}, errEmailUnavailable
		}
		id, c, err := a.Store.CreateSignInChallenge(acc.Username, kind, false)
		if err != nil {
			return Step{}, err
		}
		return Step{Status: StepTwoFactor, Challenge: id, Expires: c.Expires, Methods: methods, Account: acc, Kind: kind}, nil
	case pol.RequireTwoFactor:
		setup, err := a.Store.BeginTwoFactor(acc.Username, pol.Issuer)
		if err != nil {
			return Step{}, err
		}
		id, c, err := a.Store.CreateSignInChallenge(acc.Username, kind, true)
		if err != nil {
			return Step{}, err
		}
		return Step{Status: StepTwoFactorSetup, Challenge: id, Expires: c.Expires, Secret: setup.Secret, URI: setup.Key.URI(), Account: acc, Kind: kind}, nil
	}
	return Step{Status: StepSignedIn, Account: acc, Method: store.MethodPassword, Kind: kind}, nil
}

// CodeStep is the second step of a sign-in: the code for the challenge PasswordStep opened. It answers
// store.ErrNoChallenge when the challenge is unknown or over, ErrBlocked after too many failures,
// store.ErrBadCode for a wrong code (the challenge stays open for a few more), and store.ErrDisabled when
// the account was disabled meanwhile.
func (a *Auth) CodeStep(r *http.Request, challenge, code string) (Step, error) {
	c, err := a.Store.Challenge(challenge)
	if err != nil {
		a.Fail(r) // guessing challenges counts like guessing tokens
		return Step{}, err
	}
	method := store.MethodTOTP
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
	var codes []string
	if c.Setup {
		codes, err = a.Store.ConfirmTwoFactor(c.User, code, func(_, after store.Account) []store.AuditEntry {
			return store.TwoFactorAudit(a.now(), after.Username, "console", "two_factor_enable", after.Username, "at sign-in, as the owner requires")
		})
	} else {
		method, err = a.Store.CheckSecondFactor(c.User, code)
		if method == "" {
			method = store.MethodTOTP
		}
		if errors.Is(err, store.ErrTwoFactorOff) && (len(acc.WebAuthn) > 0 || acc.EmailCodesOn()) {
			err = store.ErrBadCode // no authenticator: no such code is right, and the challenge stays for another step
		}
	}
	switch {
	case errors.Is(err, store.ErrBadCode):
		a.countFailure(r, c.User)
		a.note(r, c.User, c.Kind, method, store.SignInWrongCode, "")
		if !a.Store.FailChallenge(challenge) {
			return Step{}, store.ErrNoChallenge
		}
		return Step{}, err
	case errors.Is(err, store.ErrNoPendingTwoFactor), errors.Is(err, store.ErrTwoFactorOff):
		a.Store.EndChallenge(challenge)
		return Step{}, store.ErrNoChallenge
	case err != nil:
		return Step{}, err
	}
	a.Store.EndChallenge(challenge)
	acc, _ = a.Store.Account(c.User)
	return Step{Status: StepSignedIn, Account: acc, Method: method, Kind: c.Kind, RecoveryCodes: codes}, nil
}

// StartSession signs the person of a finished sign-in in to the console for the policy's lifetime, and
// writes the sign-in to the log. It returns the session's id, for the cookie.
func (a *Auth) StartSession(r *http.Request, step Step) (string, store.ConsoleSession, error) {
	addr := a.client(r)
	address := ""
	if addr.IsValid() {
		address = addr.String()
	}
	id, cs, err := a.Store.CreateAccountSession(step.Account, a.policy().SessionLifetime,
		store.SessionInfo{Address: address, UserAgent: r.UserAgent(), Method: step.Method})
	if err != nil {
		return "", store.ConsoleSession{}, err
	}
	a.note(r, step.Account.Username, step.Kind, step.Method, store.SignInSuccess, "")
	return id, cs, nil
}

// Reconfirm checks the person's password again, and a code when they sign in with codes, for a
// sensitive action in the console session bound (its hash): a code from the authenticator app, a
// recovery code, or the email code POST /sign-in/confirm/email sent for this session. It is under the
// same limits as a sign-in, and written to the sign-in log as a failure when wrong. It answers
// ErrBlocked, store.ErrBadCredentials, store.ErrBadCode, or store.ErrEmailCodeExpired when the person
// has email codes alone and no code was sent, or it expired.
func (a *Auth) Reconfirm(r *http.Request, username, password, code, bound string) error {
	if a.blocked(r, username) {
		return ErrBlocked
	}
	acc, ok := a.Store.Account(username)
	if !ok {
		return store.ErrBadCredentials
	}
	if good, _ := store.VerifyPassword(acc.PasswordHash, password); !good {
		a.countFailure(r, username)
		a.note(r, username, store.SignInConsole, store.MethodPassword, store.SignInWrongPassword, "confirming a sensitive action")
		return store.ErrBadCredentials
	}
	if !acc.TwoFactorEnabled() && !acc.EmailCodesOn() {
		return nil // the password alone, or with a key (webauthn.go)
	}
	method, err := store.MethodTOTP, store.ErrBadCode
	if acc.EmailCodesOn() && (!acc.TwoFactorEnabled() || store.LooksLikeEmailCode(code) && a.Store.PendingEmailCode(username, store.EmailCodeConfirm, bound)) {
		method, err = store.MethodEmailCode, a.Store.CheckEmailCode(username, store.EmailCodeConfirm, bound, acc.Email, code)
	}
	if err != nil && acc.TwoFactorEnabled() {
		method, err = a.Store.CheckSecondFactor(username, code)
		if method == "" {
			method = store.MethodTOTP
		}
	}
	if err != nil {
		a.countFailure(r, username)
		a.note(r, username, store.SignInConsole, method, store.SignInWrongCode, "confirming a sensitive action")
		if acc.TwoFactorEnabled() {
			return store.ErrBadCode
		}
		return err
	}
	return nil
}
