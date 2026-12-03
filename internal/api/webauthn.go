package api

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/webauthn"
)

// Passkeys and security keys (WebAuthn) for people's sign-in, and remembered devices.
//
// Registering is My account's, in a console session with a recent sign-in: POST /me/passkeys/options
// begins it with a challenge bound to the session, for a passkey (discoverable, the person verified) or
// a security key (any credential, the person verified where the key can); the console passes the options
// to navigator.credentials.create(), and POST /me/passkeys sends the answer with a name. Removing one
// takes a recent sign-in too. Both are audited (webauthn_add, webauthn_remove).
//
// Signing in:
//   - with a passkey alone: POST /sign-in/passkey/options gives a challenge with no allowCredentials and
//     userVerification required, the person picks a passkey, and POST /sign-in/passkey sends the
//     answer. A passkey that verified the person is both factors, and signs them in.
//   - with a security key as the second step: after the password, POST /sign-in/two-factor/options with
//     the sign-in's challenge gives the account's credentials (userVerification preferred), and POST
//     /sign-in/two-factor sends the answer as credential.
//
// The relying party ID is the host of public_url, and the one origin taken is that URL's origin. Every
// challenge is used up by its first answer and lasts five minutes. A sign counter that goes backwards
// refuses the key and is logged.
//
// The second step may remember the browser (remember): a random token in RememberCookie, HttpOnly,
// Secure and SameSite=Lax, of which Beacon keeps the SHA-256 only. For 30 days the password alone signs
// in there. GET /me/remembered-devices lists them; DELETE ends one or all (audited:
// remembered_device_add, remembered_device_remove).
//
// All of this is a person's own and interactive: the account's routes take only the console's session,
// so no token, agent or MCP client reaches them, and there is no MCP tool for them.

// RememberCookie holds a remembered device's token. __Host- keeps it to this host, Secure and on /.
const RememberCookie = "__Host-beacon-remember"

func init() {
	Routes = append(Routes, "GET /api/v1/me/passkeys", "POST /api/v1/me/passkeys/options", "POST /api/v1/me/passkeys",
		"DELETE /api/v1/me/passkeys/{id}", "GET /api/v1/me/remembered-devices", "DELETE /api/v1/me/remembered-devices",
		"DELETE /api/v1/me/remembered-devices/{id}")
	PublicRoutes = append(PublicRoutes, "POST /api/v1/sign-in/passkey/options", "POST /api/v1/sign-in/passkey",
		"POST /api/v1/sign-in/two-factor/options")
}

func (s *Server) registerWebAuthn(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/sign-in/passkey/options", s.passkeySignInOptions)
	mux.HandleFunc("POST /api/v1/sign-in/passkey", s.passkeySignIn)
	mux.HandleFunc("POST /api/v1/sign-in/two-factor/options", s.secondStepOptions)
	mux.Handle("GET /api/v1/me/passkeys", s.withSession(s.listPasskeys))
	mux.Handle("POST /api/v1/me/passkeys/options", s.withSession(s.passkeyOptions))
	mux.Handle("POST /api/v1/me/passkeys", s.withSession(s.addPasskey))
	mux.Handle("DELETE /api/v1/me/passkeys/{id}", s.withSession(s.removePasskey))
	mux.Handle("GET /api/v1/me/remembered-devices", s.withSession(s.listRemembered))
	mux.Handle("DELETE /api/v1/me/remembered-devices", s.withSession(s.forgetAllRemembered))
	mux.Handle("DELETE /api/v1/me/remembered-devices/{id}", s.withSession(s.forgetRemembered))
}

var (
	// errBadKey means a passkey or a security key is unknown, or its answer does not verify.
	errBadKey = errors.New("the passkey or security key was not accepted; try again, or sign in another way")
	// errNoKeys means the account has no passkey or security key to answer with.
	errNoKeys = errors.New("the account has no passkey or security key")
)

// maxPasskeyAsks is how many passkey sign-ins one address may begin in failWindow.
const maxPasskeyAsks = 60

// relyingParty is Beacon as WebAuthn sees it, from public_url (webauthn.ErrUnavailable without one).
func (a *Auth) relyingParty() (webauthn.RelyingParty, error) {
	return webauthn.NewRelyingParty(a.policy().PublicURL)
}

func (a *Auth) log() *slog.Logger {
	if a.Log != nil {
		return a.Log
	}
	return slog.Default()
}

// askPasskey counts a passkey sign-in begun from the request's address, and reports how long to wait
// when the address has begun too many.
func (a *Auth) askPasskey(r *http.Request) (time.Duration, bool) {
	addr := addrKey(a.client(r))
	a.mu.Lock()
	defer a.mu.Unlock()
	if d, over := a.left(a.passkeyAsks.get(addr), maxPasskeyAsks); over {
		return d, false
	}
	a.passkeyAsks.count(addr, a.now(), maxPasskeyAsks)
	return 0, true
}

// remembered reports whether the request's browser is remembered for username (RememberCookie).
func (a *Auth) remembered(r *http.Request, username string) bool {
	c, err := r.Cookie(RememberCookie)
	if err != nil || c.Value == "" {
		return false
	}
	_, ok := a.Store.RememberedDeviceFor(c.Value, username)
	return ok
}

// keyCheck is the ceremony an assertion must answer: its kind, its account ("" for a passkey, which
// names its own), what it is bound to, and whether the person must have been verified.
type keyCheck struct {
	kind, user, bound string
	requireUV         bool
}

// verifyKey checks an assertion: it ends the ceremony its challenge names (store.ErrWebAuthnChallenge
// when there is none, or it is of another kind, account or sign-in), finds the credential, checks the
// answer with its stored key and the user handle, and notes its use and its counter. It returns the
// account and the credential as far as they are known, and why a refusal (errBadKey) was made, for the
// sign-in log. Nothing it returns carries the challenge.
func (a *Auth) verifyKey(rp webauthn.RelyingParty, raw []byte, want keyCheck) (store.Account, store.WebAuthnCredential, string, error) {
	var acc store.Account
	var cred store.WebAuthnCredential
	bad := func(why string) (store.Account, store.WebAuthnCredential, string, error) {
		if cred.Name != "" {
			why = cred.Name + ": " + why
		}
		return acc, cred, why, errBadKey
	}
	as, err := webauthn.ParseAssertion(raw)
	if err != nil {
		return bad(err.Error())
	}
	challenge, err := webauthn.ClientChallenge(as.Response.ClientDataJSON)
	if err != nil {
		return bad(err.Error())
	}
	if want.user != "" {
		acc, _ = a.Store.Account(want.user)
	}
	cer, err := a.Store.TakeWebAuthnChallenge(challenge)
	if err == nil && (cer.Kind != want.kind || cer.User != want.user || cer.Bound != want.bound) {
		err = store.ErrWebAuthnChallenge // a challenge of another ceremony
	}
	if err != nil {
		return acc, cred, err.Error(), err
	}
	id := webauthn.Encode(as.RawID)
	ok := false
	if want.user != "" {
		cred, ok = acc.WebAuthnCredential(id)
	} else {
		acc, cred, ok = a.Store.AccountByWebAuthn(id)
	}
	if !ok {
		return bad("a passkey or security key Beacon does not know for the account")
	}
	handle := as.Response.UserHandle
	if len(handle) > 0 && !acc.SameUserHandle(handle) || want.requireUV && len(handle) == 0 {
		return bad("the authenticator named another account")
	}
	got, err := rp.VerifyAssertion(as, challenge, cred.PublicKey, want.requireUV)
	if err != nil {
		return bad(err.Error())
	}
	if _, err := a.Store.UseWebAuthnCredential(acc.Username, id, got.SignCount); err != nil {
		if errors.Is(err, store.ErrSignCount) {
			a.log().Warn("a passkey or security key was refused: its sign counter went backwards, so it may have been copied",
				"user", acc.Username, "key", cred.Name, "stored", cred.SignCount, "given", got.SignCount)
			return acc, cred, cred.Name + ": " + err.Error(), fmt.Errorf("%w: %w", errBadKey, store.ErrSignCount)
		}
		return acc, cred, "", err
	}
	return acc, cred, "", nil
}

// KeyStep is the second step of a sign-in with a passkey or a security key: the browser's answer to
// the options POST /sign-in/two-factor/options gave for the challenge PasswordStep opened. It answers
// as CodeStep does, with errBadKey for a key that is not accepted (counted like a wrong code), errNoKeys
// when the account has none, and store.ErrWebAuthnChallenge when the key's challenge is used or over.
func (a *Auth) KeyStep(r *http.Request, challenge string, credential []byte) (Step, error) {
	c, err := a.Store.Challenge(challenge)
	if err != nil {
		a.Fail(r)
		return Step{}, err
	}
	method := store.MethodSecurityKey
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
	if c.Setup || len(acc.WebAuthn) == 0 {
		return Step{}, errNoKeys
	}
	rp, err := a.relyingParty()
	if err != nil {
		return Step{}, err
	}
	_, _, why, err := a.verifyKey(rp, credential, keyCheck{kind: store.CeremonySecondStep, user: c.User, bound: c.Hash})
	switch {
	case errors.Is(err, errBadKey), errors.Is(err, store.ErrWebAuthnChallenge):
		a.countFailure(r, c.User)
		a.note(r, c.User, c.Kind, method, store.SignInWrongKey, why)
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

// PasskeyStep signs a person in to kind with a passkey alone: the browser's answer to the options POST
// /sign-in/passkey/options gave. The passkey must have verified the person, so it counts as both
// factors. It answers ErrBlocked while the address is locked out (or the username is, to it), errBadKey
// for a passkey that is not accepted (counted as a failed attempt from the address),
// store.ErrWebAuthnChallenge when the challenge is used or over, and store.ErrDisabled.
func (a *Auth) PasskeyStep(r *http.Request, credential []byte, kind string) (Step, error) {
	if _, blocked := a.BlockedFor(r); blocked {
		return Step{}, ErrBlocked
	}
	rp, err := a.relyingParty()
	if err != nil {
		return Step{}, err
	}
	method := store.MethodPasskey
	acc, _, why, err := a.verifyKey(rp, credential, keyCheck{kind: store.CeremonyPasskey, requireUV: true})
	switch {
	case errors.Is(err, errBadKey), errors.Is(err, store.ErrWebAuthnChallenge):
		a.Fail(r)
		a.note(r, acc.Username, kind, method, store.SignInWrongKey, why)
		return Step{}, err
	case err != nil:
		return Step{}, err
	}
	user := acc.Username
	if a.blocked(r, user) {
		a.note(r, user, kind, method, store.SignInLocked, "")
		return Step{}, ErrBlocked
	}
	acc, err = a.Store.NoteSignIn(user)
	switch {
	case errors.Is(err, store.ErrDisabled), errors.Is(err, store.ErrNotFound):
		a.note(r, user, kind, method, store.SignInDisabled, "")
		return Step{}, store.ErrDisabled
	case err != nil:
		return Step{}, err
	}
	return Step{Status: StepSignedIn, Account: acc, Method: method, Kind: kind}, nil
}

// descriptors names the account's credentials to the browser.
func descriptors(creds []store.WebAuthnCredential) []webauthn.Descriptor {
	out := make([]webauthn.Descriptor, 0, len(creds))
	for _, c := range creds {
		if id, err := base64.RawURLEncoding.DecodeString(c.ID); err == nil {
			out = append(out, webauthn.CredentialDescriptor(id, c.Transports))
		}
	}
	return out
}

// aaguid writes an authenticator's AAGUID as a UUID; nothing for none.
func aaguid(b []byte) string {
	if len(b) != 16 || string(b) == string(make([]byte, 16)) {
		return ""
	}
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// ---- signing in

// passkeySignInOptions begins a sign-in with a passkey: {publicKey}, the options for
// navigator.credentials.get(), with no allowCredentials, so that the person picks one of their
// passkeys, and userVerification required.
func (s *Server) passkeySignInOptions(w http.ResponseWriter, r *http.Request) {
	if !fromSameSite(w, r) {
		return
	}
	if d, blocked := s.Auth.BlockedFor(r); blocked {
		w.Header().Set("Retry-After", RetryAfter(d))
		writeError(w, http.StatusTooManyRequests, "auth.too_many_failures", "too many failed sign-ins; try again in "+WaitWords(d))
		return
	}
	if d, ok := s.Auth.askPasskey(r); !ok {
		w.Header().Set("Retry-After", RetryAfter(d))
		writeError(w, http.StatusTooManyRequests, "webauthn.busy", "too many passkey sign-ins from this address; try again in "+WaitWords(d))
		return
	}
	rp, err := s.Auth.relyingParty()
	if err != nil {
		s.signInRefused(w, r, "", err)
		return
	}
	challenge, _, err := s.Auth.Store.CreateWebAuthnChallenge(store.WebAuthnChallenge{Kind: store.CeremonyPasskey})
	if err != nil {
		s.signInRefused(w, r, "", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": rp.Request(challenge, nil, "required", store.WebAuthnChallengeTTL)})
}

// passkeySignIn signs a person in with a passkey: {credential, next}, where credential is the browser's
// answer to get() in WebAuthn's JSON form.
func (s *Server) passkeySignIn(w http.ResponseWriter, r *http.Request) {
	if !fromSameSite(w, r) {
		return
	}
	var in struct {
		Credential json.RawMessage `json:"credential"`
		Next       string          `json:"next"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	next := localNext(in.Next)
	step, err := s.Auth.PasskeyStep(r, in.Credential, SignInKind(next))
	if err != nil {
		s.signInRefused(w, r, "", err)
		return
	}
	s.finish(w, r, step, next)
}

// secondStepOptions gives the options for the second step with a security key: {challenge} from POST
// /sign-in, answered with {publicKey}, listing the account's credentials, userVerification preferred.
func (s *Server) secondStepOptions(w http.ResponseWriter, r *http.Request) {
	if !fromSameSite(w, r) {
		return
	}
	var in struct {
		Challenge string `json:"challenge"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	c, err := s.Auth.Store.Challenge(in.Challenge)
	if err != nil {
		s.Auth.Fail(r) // guessing challenges counts like guessing tokens
		s.signInRefused(w, r, "", err)
		return
	}
	acc, ok := s.Auth.Store.Account(c.User)
	switch {
	case !ok || acc.Disabled:
		s.Auth.Store.EndChallenge(in.Challenge)
		s.signInRefused(w, r, c.User, store.ErrDisabled)
		return
	case c.Setup || len(acc.WebAuthn) == 0:
		s.signInRefused(w, r, c.User, errNoKeys)
		return
	}
	rp, err := s.Auth.relyingParty()
	if err != nil {
		s.signInRefused(w, r, c.User, err)
		return
	}
	challenge, _, err := s.Auth.Store.CreateWebAuthnChallenge(store.WebAuthnChallenge{Kind: store.CeremonySecondStep, User: c.User, Bound: c.Hash})
	if err != nil {
		s.signInRefused(w, r, c.User, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": rp.Request(challenge, descriptors(acc.WebAuthn), "preferred", store.WebAuthnChallengeTTL)})
}

// ---- remembered devices

func rememberCookie(token string, expires, now time.Time) *http.Cookie {
	c := &http.Cookie{Name: RememberCookie, Value: token, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	if expires.IsZero() {
		c.MaxAge = -1
	} else {
		c.Expires = expires.UTC()
		c.MaxAge = max(1, int(expires.Sub(now).Seconds()))
	}
	return c
}

func (s *Server) clientAddress(r *http.Request) string {
	if ip := s.Auth.Client(r); ip.IsValid() {
		return ip.String()
	}
	return ""
}

// rememberDevice remembers the request's browser for username, after a second step that asked for it,
// and sets its cookie. Remembering gives access, so it is recorded with the change or not made; a
// failure leaves the sign-in as it is. It reports whether the browser was remembered.
func (s *Server) rememberDevice(w http.ResponseWriter, r *http.Request, username string) bool {
	now := s.Auth.now()
	token, d, err := s.Auth.Store.RememberDevice(username, store.SessionInfo{Address: s.clientAddress(r), UserAgent: r.UserAgent()},
		func(d store.RememberedDevice) []store.AuditEntry {
			return []store.AuditEntry{{Time: now, Actor: username, Via: "console", Action: "remembered_device_add", Target: username,
				Detail: d.ID() + ", until " + d.Expires.UTC().Format(time.RFC3339)}}
		})
	if err != nil {
		s.Log.Warn("a device could not be remembered; the sign-in goes on without it", "user", username, "err", err)
		return false
	}
	http.SetCookie(w, rememberCookie(token, d.Expires, now))
	return true
}

// RememberedView is a remembered device as its person sees it: never its token.
type RememberedView struct {
	ID        string    `json:"id"`
	Current   bool      `json:"current"`
	Address   string    `json:"address,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	Created   time.Time `json:"created"`
	Expires   time.Time `json:"expires"`
	LastUsed  time.Time `json:"last_used,omitzero"`
}

// currentRemembered is the ID of the request's own remembered device, if it has a cookie.
func currentRemembered(r *http.Request) string {
	if c, err := r.Cookie(RememberCookie); err == nil && c.Value != "" {
		return store.RememberedID(c.Value)
	}
	return ""
}

func (s *Server) listRemembered(w http.ResponseWriter, r *http.Request, c Session) {
	mine := currentRemembered(r)
	out := []RememberedView{}
	for _, d := range s.Auth.Store.RememberedDevices(c.Account.Username) {
		out = append(out, RememberedView{ID: d.ID(), Current: d.ID() == mine, Address: d.Address, UserAgent: d.UserAgent, Created: d.Created,
			Expires: d.Expires, LastUsed: d.LastUsed})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

func (s *Server) forgetRemembered(w http.ResponseWriter, r *http.Request, c Session) {
	d, err := s.Auth.Store.ForgetRememberedDevice(c.Account.Username, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "remembered.not_found", "no such remembered device of yours")
		return
	}
	_ = s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: c.Principal.Name(), Via: "console", Action: "remembered_device_remove",
		Target: c.Account.Username, Detail: d.ID()})
	if d.ID() == currentRemembered(r) {
		http.SetCookie(w, rememberCookie("", time.Time{}, s.Auth.now()))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) forgetAllRemembered(w http.ResponseWriter, _ *http.Request, c Session) {
	n, err := s.Auth.Store.ForgetRememberedDevices(c.Account.Username)
	if err != nil {
		s.Log.Error("forgetting remembered devices failed", "err", err)
		writeError(w, http.StatusInternalServerError, "upstream", "the remembered devices could not be forgotten; try again")
		return
	}
	if n > 0 {
		_ = s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: c.Principal.Name(), Via: "console", Action: "remembered_device_remove",
			Target: c.Account.Username, Detail: fmt.Sprintf("all: %d", n)})
	}
	http.SetCookie(w, rememberCookie("", time.Time{}, s.Auth.now()))
	writeJSON(w, http.StatusOK, map[string]int{"forgotten": n})
}

// ---- the person's passkeys and security keys

// PasskeyView is a passkey or a security key as its person sees it.
type PasskeyView struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Discoverable bool      `json:"discoverable"` // a passkey: it signs in alone
	Transports   []string  `json:"transports,omitempty"`
	AAGUID       string    `json:"aaguid,omitempty"`
	Created      time.Time `json:"created"`
	LastUsed     time.Time `json:"last_used,omitzero"`
}

func passkeyView(c store.WebAuthnCredential) PasskeyView {
	return PasskeyView{ID: c.ID, Name: c.Name, Discoverable: c.Discoverable, Transports: c.Transports, AAGUID: c.AAGUID, Created: c.Created, LastUsed: c.LastUsed}
}

// recentSignIn refuses an action without a recent sign-in in this session.
func (s *Server) recentSignIn(w http.ResponseWriter, c Session, what string) bool {
	if c.Session.ConfirmedWithin(s.Auth.now(), s.Auth.policy().RecentSignIn) {
		return true
	}
	writeError(w, http.StatusForbidden, "auth.recent_sign_in", what+" needs a recent sign-in; enter your password again (POST /api/v1/sign-in/confirm)")
	return false
}

// listPasskeys answers {available, passkeys}: whether public_url lets passkeys be used, and the
// person's passkeys and security keys.
func (s *Server) listPasskeys(w http.ResponseWriter, _ *http.Request, c Session) {
	_, err := s.Auth.relyingParty()
	out := make([]PasskeyView, 0, len(c.Account.WebAuthn))
	for _, k := range c.Account.WebAuthn {
		out = append(out, passkeyView(k))
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": err == nil, "passkeys": out})
}

func (s *Server) webAuthnError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, webauthn.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "webauthn.unavailable", err.Error())
	case errors.Is(err, store.ErrWebAuthnChallenge):
		writeError(w, http.StatusBadRequest, "webauthn.challenge_expired", err.Error())
	case errors.Is(err, store.ErrWebAuthnBusy):
		w.Header().Set("Retry-After", RetryAfter(store.WebAuthnChallengeTTL))
		writeError(w, http.StatusServiceUnavailable, "webauthn.busy", err.Error())
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "webauthn.exists", "this passkey or security key is registered already")
	case errors.Is(err, store.ErrTooManyKeys):
		writeError(w, http.StatusConflict, "webauthn.too_many", err.Error())
	case errors.Is(err, store.ErrBadKeyName):
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "webauthn.not_found", "no such passkey or security key of yours")
	case errors.Is(err, store.ErrSecondFactorRequired):
		writeError(w, http.StatusConflict, "two_factor.required", err.Error())
	case errors.Is(err, store.ErrDisabled):
		writeError(w, http.StatusForbidden, "auth.disabled", "this account is disabled; an owner can enable it")
	case errors.Is(err, store.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	case errors.Is(err, webauthn.ErrMalformed), errors.Is(err, webauthn.ErrKey), errors.Is(err, webauthn.ErrType),
		errors.Is(err, webauthn.ErrChallenge), errors.Is(err, webauthn.ErrOrigin), errors.Is(err, webauthn.ErrRPID),
		errors.Is(err, webauthn.ErrUserPresence), errors.Is(err, webauthn.ErrUserVerification), errors.Is(err, webauthn.ErrNoCredential),
		errors.Is(err, webauthn.ErrAttestation), errors.Is(err, webauthn.ErrSignature):
		writeError(w, http.StatusBadRequest, "webauthn.invalid", "the key's answer was not accepted: "+err.Error())
	default:
		s.Log.Error("a passkey operation failed", "err", err)
		writeError(w, http.StatusInternalServerError, "upstream", "the change failed; try again")
	}
}

// passkeyOptions begins registering a passkey or a security key: {kind: passkey | security_key}. It
// needs a recent sign-in, and answers {publicKey}, the options for navigator.credentials.create(), with
// a challenge bound to this session and the person's credentials excluded.
func (s *Server) passkeyOptions(w http.ResponseWriter, r *http.Request, c Session) {
	var in struct {
		Kind string `json:"kind"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Kind != "passkey" && in.Kind != "security_key" {
		writeError(w, http.StatusBadRequest, "bad_input", "kind is passkey or security_key")
		return
	}
	if !s.recentSignIn(w, c, "adding a passkey or security key") {
		return
	}
	rp, err := s.Auth.relyingParty()
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	if len(c.Account.WebAuthn) >= store.MaxWebAuthnCredentials {
		s.webAuthnError(w, store.ErrTooManyKeys)
		return
	}
	handle, err := s.Auth.Store.WebAuthnUserHandle(c.Account.Username)
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	passkey := in.Kind == "passkey"
	challenge, _, err := s.Auth.Store.CreateWebAuthnChallenge(store.WebAuthnChallenge{Kind: store.CeremonyRegister, User: c.Account.Username,
		Bound: c.Session.Hash, Passkey: passkey})
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	display := c.Account.DisplayName
	if display == "" {
		display = c.Account.Username
	}
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": rp.Creation(challenge, handle, c.Account.Username, display,
		descriptors(c.Account.WebAuthn), passkey, store.WebAuthnChallengeTTL)})
}

// addPasskey finishes registering: {name, credential}, where credential is the browser's answer to
// create() in WebAuthn's JSON form. It needs a recent sign-in, the challenge this session began, and an
// answer that verifies; the new credential is audited with it (webauthn_add) or not kept.
func (s *Server) addPasskey(w http.ResponseWriter, r *http.Request, c Session) {
	var in struct {
		Name       string          `json:"name"`
		Credential json.RawMessage `json:"credential"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !s.recentSignIn(w, c, "adding a passkey or security key") {
		return
	}
	rp, err := s.Auth.relyingParty()
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	reg, err := webauthn.ParseRegistration(in.Credential)
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	challenge, err := webauthn.ClientChallenge(reg.Response.ClientDataJSON)
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	cer, err := s.Auth.Store.TakeWebAuthnChallenge(challenge)
	if err == nil && (cer.Kind != store.CeremonyRegister || cer.User != c.Account.Username || cer.Bound != c.Session.Hash) {
		err = store.ErrWebAuthnChallenge
	}
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	cred, err := rp.VerifyRegistration(reg, challenge, cer.Passkey)
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	discoverable := cer.Passkey
	if cred.Discoverable != nil {
		discoverable = *cred.Discoverable
	}
	fallback, kind := "Security key", "security key"
	if cer.Passkey {
		fallback = "Passkey"
	}
	if discoverable && cred.UserVerified {
		kind = "passkey"
	}
	name, err := store.CleanKeyName(in.Name, fallback)
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	saved, err := s.Auth.Store.AddWebAuthnCredential(c.Account.Username, store.WebAuthnCredential{ID: webauthn.Encode(cred.ID), Name: name,
		PublicKey: cred.PublicKey, SignCount: cred.SignCount, Transports: cred.Transports, Discoverable: discoverable, AAGUID: aaguid(cred.AAGUID)},
		func(_, _ store.Account) []store.AuditEntry {
			return []store.AuditEntry{{Time: s.Auth.now(), Actor: c.Principal.Name(), Via: "console", Action: "webauthn_add", Target: c.Account.Username,
				Detail: name + " (" + kind + ")"}}
		})
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	s.Bridge.PasskeyChanged(r.Context(), c.actor(), saved.Name, true)
	writeJSON(w, http.StatusCreated, passkeyView(saved))
}

// removePasskey takes one of the person's passkeys or security keys off, with a recent sign-in; not the
// last second factor while the owner requires two-factor sign-in. Audited (webauthn_remove) and echoed.
func (s *Server) removePasskey(w http.ResponseWriter, r *http.Request, c Session) {
	if !s.recentSignIn(w, c, "removing a passkey or security key") {
		return
	}
	gone, err := s.Auth.Store.RemoveWebAuthnCredential(c.Account.Username, r.PathValue("id"), s.Auth.policy().RequireTwoFactor)
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	_ = s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: c.Principal.Name(), Via: "console", Action: "webauthn_remove",
		Target: c.Account.Username, Detail: gone.Name})
	s.Bridge.PasskeyChanged(r.Context(), c.actor(), gone.Name, false)
	w.WriteHeader(http.StatusNoContent)
}
