package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/store"
)

// Browser extensions: a person connects Beacon's extension to their vault, and it fills logins with a
// device credential of its own (store/devices.go).
//
// Connecting is OAuth's authorization code flow with PKCE, the code delivered to the browser tab the
// extension opened, never to a party that only asked for it:
//
//  1. The extension makes a code verifier and its S256 challenge, and opens
//     /workspace/connect-extension?challenge=…&state=…&name=… in a tab.
//  2. The person, signed in to the console with a recent sign-in, approves: POST /api/v1/devices/authorise
//     with the challenge and the name answers a one-time code valid two minutes, bound to the person and
//     the challenge. The console puts it in that tab's fragment (/workspace/connect-extension/done#code=…),
//     where the extension, watching the tab it opened, reads it.
//  3. The extension exchanges the code and the verifier: POST /api/v1/devices/token answers the device
//     credential (lbd_…), shown this once. A code works once; presented again, the credential it bought
//     is revoked. A link someone else sends cannot connect their extension: the code goes only to the
//     browser that approved it, and only the extension that made the challenge holds the verifier.
//
// The credential is sent as a bearer token. It reaches only deviceRoutes: the vault's status and list
// (logins, matched to a page's address), a login's password or TOTP code (each reveal audited with via
// extension, under the vault's recent sign-in and reprompt rules), the password entered again, and the
// credential itself; and, for the offer to save or update a login after a sign-in form is submitted,
// saving a login into the person's own vault, changing the password of a login they may edit (never a
// reprompt one), and whether a password differs from a login's (under a reveal's rules); keeping in such a
// login a TOTP secret read from a QR code on the page; and, when the person chooses Beacon for a site's
// passkey, making the passkey in a login and signing the site's sign-in with it (under a reveal's rules,
// the private key never leaving Beacon). Anything else answers auth.device_scope. It lasts 30 days from
// its last use, is listed with the person's sessions, and ends with them.

func init() {
	Routes = append(Routes, "POST /api/v1/devices/authorise", "GET /api/v1/devices", "DELETE /api/v1/devices/{id}",
		"GET /api/v1/devices/current", "DELETE /api/v1/devices/current")
	PublicRoutes = append(PublicRoutes, "POST /api/v1/devices/token")
}

// deviceRoutes are the only routes a device credential reaches.
var deviceRoutes = map[string]bool{
	"GET " + vaultPath:                         true,
	"POST " + vaultPath + "/verify":            true,
	"GET " + vaultPath + "/items":              true,
	"POST " + vaultPath + "/items/{id}/reveal": true,
	"GET /api/v1/devices/current":              true,
	"DELETE /api/v1/devices/current":           true,
	// offering to save or update a login
	"POST " + vaultPath + "/logins":                      true,
	"PUT " + vaultPath + "/items/{id}/password":          true,
	"POST " + vaultPath + "/items/{id}/password/compare": true,
	// a TOTP secret read from a QR code on the page
	"PUT " + vaultPath + "/items/{id}/totp": true,
	// passkeys: making one for a site, and signing its sign-in
	"POST " + vaultPath + "/passkeys":                              true,
	"POST " + vaultPath + "/items/{id}/passkeys/{credential}/sign": true,
}

// deviceCodeTTL is how long an approval's code may wait for its exchange.
const deviceCodeTTL = 2 * time.Minute

// maxDeviceCodes bounds the codes waiting for their exchange.
const maxDeviceCodes = 1000

// deviceCodes are the approvals waiting for their exchange, by the code's hash, and the codes used.
type deviceCodes struct {
	mu      sync.Mutex
	pending map[string]deviceApproval
	spent   map[string]time.Time
}

type deviceApproval struct {
	user, name, challenge string
	expires               time.Time
}

func (s *Server) registerDevices(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/devices/authorise", s.withSession(s.authoriseDevice))
	mux.HandleFunc("POST /api/v1/devices/token", s.deviceToken)
	mux.Handle("GET /api/v1/devices", s.withSession(s.listDevices))
	mux.Handle("DELETE /api/v1/devices/{id}", s.withSession(s.endDevice))
	mux.Handle("GET /api/v1/devices/current", s.withPrincipal("", s.currentDevice))
	mux.Handle("DELETE /api/v1/devices/current", s.withPrincipal("", s.disconnectDevice))
}

type deviceKey struct{}

// serveDevice serves h for a request that came with a device credential: only on deviceRoutes.
func (s *Server) serveDevice(w http.ResponseWriter, r *http.Request, secret, scope string, h func(http.ResponseWriter, *http.Request, store.Principal)) {
	p, d, err := s.Auth.CheckDevice(r, secret)
	switch {
	case errors.Is(err, ErrBlocked):
		w.Header().Set("Retry-After", RetryAfter(d))
		writeError(w, http.StatusTooManyRequests, "auth.too_many_failures", "too many failed attempts from this address; try again in "+WaitWords(d))
	case err != nil:
		w.Header().Set("WWW-Authenticate", `Bearer realm="beacon", error="invalid_token"`)
		writeError(w, http.StatusUnauthorized, "auth.invalid", "the browser extension's credential is unknown or has ended; connect the extension again")
	case !deviceRoutes[r.Pattern] || scope != "":
		writeError(w, http.StatusForbidden, "auth.device_scope", "a browser extension's credential reaches only the vault's logins; other clients use a token")
	default:
		h(w, r.WithContext(context.WithValue(r.Context(), deviceKey{}, true)), p)
	}
}

// fromDevice reports whether the request came with a device credential.
func fromDevice(r *http.Request) bool {
	on, _ := r.Context().Value(deviceKey{}).(bool)
	return on
}

// DeviceView is a browser extension's device credential as its person sees it: never its secret.
type DeviceView struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Address   string    `json:"address,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	Created   time.Time `json:"created"`
	LastSeen  time.Time `json:"last_seen,omitzero"`
	Expires   time.Time `json:"expires"`
}

func deviceView(cs store.ConsoleSession) DeviceView {
	return DeviceView{ID: cs.ID(), Name: cs.Name, Address: cs.Address, UserAgent: cs.UserAgent, Created: cs.Created, LastSeen: cs.LastSeen, Expires: cs.Expires}
}

// DeviceUser is whom a device credential belongs to.
type DeviceUser struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name,omitempty"`
}

// PKCEChallengeOK reports whether c is a PKCE S256 challenge: a base64url SHA-256 without padding.
// The extension's connection and Beacon's OAuth server both take one.
func PKCEChallengeOK(c string) bool {
	b, err := base64.RawURLEncoding.DecodeString(c)
	return err == nil && len(c) == 43 && len(b) == sha256.Size
}

// PKCEVerified reports whether verifier is a PKCE code verifier (RFC 7636 section 4.1) whose S256
// challenge is challenge.
func PKCEVerified(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 || strings.ContainsFunc(verifier, func(c rune) bool { return !unreserved(c) }) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:]) == challenge
}

// unreserved reports whether c may be in a code verifier: a letter, a digit, or one of -._~.
func unreserved(c rune) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", c)
}

// RandomCode is a one-time code: 32 random bytes in base64url without padding.
func RandomCode() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashDeviceCode(code string) string {
	sum := sha256.Sum256([]byte("device-code:" + code))
	return hex.EncodeToString(sum[:])
}

// deviceName tidies the name an extension gives itself: one line of at most 64 characters.
func deviceName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Browser extension"
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", false
	}
	return name, true
}

// authoriseDevice is the person's approval in the console: {challenge, name}. It needs a recent sign-in
// (auth.recent_sign_in: enter the password again with POST /sign-in/confirm), and answers {code,
// expires}: the console hands the code to the extension's tab.
func (s *Server) authoriseDevice(w http.ResponseWriter, r *http.Request, c Session) {
	var in struct {
		Challenge string `json:"challenge"`
		Name      string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	name, ok := deviceName(in.Name)
	switch {
	case !PKCEChallengeOK(in.Challenge):
		writeError(w, http.StatusBadRequest, "bad_input", "challenge is the base64url SHA-256 of the extension's code verifier (S256), 43 characters")
		return
	case !ok:
		writeError(w, http.StatusBadRequest, "bad_input", "name is one line of at most 64 characters")
		return
	case !c.Session.ConfirmedWithin(s.Auth.now(), s.Auth.policy().RecentSignIn):
		writeError(w, http.StatusForbidden, "auth.recent_sign_in", "connecting a browser extension needs a recent sign-in; enter your password again (POST /api/v1/sign-in/confirm)")
		return
	}
	code, err := RandomCode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "upstream", "no code could be made; try again")
		return
	}
	now := s.Auth.now()
	expires := now.Add(deviceCodeTTL)
	d := &s.deviceCodes
	d.mu.Lock()
	if d.pending == nil {
		d.pending = map[string]deviceApproval{}
	}
	for k, a := range d.pending {
		if !now.Before(a.expires) {
			delete(d.pending, k)
		}
	}
	full := len(d.pending) >= maxDeviceCodes
	if !full {
		d.pending[hashDeviceCode(code)] = deviceApproval{user: c.Account.Username, name: name, challenge: in.Challenge, expires: expires}
	}
	d.mu.Unlock()
	if full {
		w.Header().Set("Retry-After", RetryAfter(deviceCodeTTL))
		writeError(w, http.StatusServiceUnavailable, "upstream", "too many browser extensions are connecting at once; try again in a few minutes")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "expires": expires.UTC()})
}

// deviceToken exchanges an approval's code and the extension's code verifier for a device credential:
// {code, code_verifier}. It answers {token, expires, device, user}; the token is shown this once. A
// wrong, expired or used code, or a verifier that does not match, is device.code_invalid and counts as a
// failed attempt from the address; a code used twice revokes what it bought.
func (s *Server) deviceToken(w http.ResponseWriter, r *http.Request) {
	if d, blocked := s.Auth.BlockedFor(r); blocked {
		w.Header().Set("Retry-After", RetryAfter(d))
		writeError(w, http.StatusTooManyRequests, "auth.too_many_failures", "too many failed attempts from this address; try again in "+WaitWords(d))
		return
	}
	var in struct {
		Code     string `json:"code"`
		Verifier string `json:"code_verifier"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	invalid := func() {
		s.Auth.Fail(r)
		writeError(w, http.StatusBadRequest, "device.code_invalid", "the code is unknown, used or expired, or the code verifier does not match; connect the extension again")
	}
	h, now := hashDeviceCode(in.Code), s.Auth.now()
	d := &s.deviceCodes
	d.mu.Lock()
	a, found := d.pending[h]
	delete(d.pending, h) // one-time, whatever comes next
	if d.spent == nil {
		d.spent = map[string]time.Time{}
	}
	for k, at := range d.spent {
		if now.Sub(at) > 2*deviceCodeTTL {
			delete(d.spent, k)
		}
	}
	_, replay := d.spent[h]
	if found && len(d.spent) < maxDeviceCodes*10 {
		d.spent[h] = now
	}
	d.mu.Unlock()
	if replay {
		if cs, ok := s.Auth.Store.RevokeDeviceCode(h); ok {
			_ = s.Auth.Store.Audit(store.AuditEntry{Time: now, Actor: cs.User, Via: "extension", Action: "extension_disconnect", Target: cs.User,
				Detail: cs.Name + " (" + cs.ID() + "): its connection code was used again"})
		}
		s.Log.Warn("a browser extension's connection code was used again; the credential it bought is revoked")
		invalid()
		return
	}
	if !found || !now.Before(a.expires) || !PKCEVerified(in.Verifier, a.challenge) {
		invalid()
		return
	}
	acc, ok := s.Auth.Store.Account(a.user)
	if !ok || acc.Disabled {
		invalid()
		return
	}
	address := ""
	if ip := s.Auth.Client(r); ip.IsValid() {
		address = ip.String()
	}
	secret, cs, err := s.Auth.Store.CreateDeviceSession(acc, a.name, store.SessionInfo{Address: address, UserAgent: r.UserAgent()}, h)
	if err != nil {
		if errors.Is(err, store.ErrDisabled) {
			invalid()
			return
		}
		s.Log.Error("issuing a device credential failed", "err", err)
		writeError(w, http.StatusInternalServerError, "upstream", "the browser extension could not be connected; try again")
		return
	}
	s.Auth.Remember(r, secret)
	s.Auth.note(r, acc.Username, store.SignInExtension, store.MethodApproval, store.SignInSuccess, cs.Name)
	_ = s.Auth.Store.Audit(store.AuditEntry{Time: now, Actor: acc.Username, Via: "extension", Action: "extension_connect", Target: acc.Username,
		Detail: cs.Name + " (" + cs.ID() + "), until " + cs.Expires.UTC().Format(time.RFC3339)})
	writeJSON(w, http.StatusOK, map[string]any{"token": secret, "expires": cs.Expires, "device": deviceView(cs),
		"user": DeviceUser{Username: acc.Username, DisplayName: acc.DisplayName}})
}

func (s *Server) listDevices(w http.ResponseWriter, _ *http.Request, c Session) {
	out := []DeviceView{}
	for _, cs := range s.Auth.Store.Devices(c.Account.Username) {
		out = append(out, deviceView(cs))
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

// endDevice disconnects one of the person's browser extensions.
func (s *Server) endDevice(w http.ResponseWriter, r *http.Request, c Session) {
	cs, err := s.Auth.Store.EndDevice(c.Account.Username, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "device.not_found", "no such browser extension of yours")
		return
	}
	_ = s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: c.Principal.Name(), Via: "console", Action: "extension_disconnect",
		Target: c.Account.Username, Detail: cs.Name + " (" + cs.ID() + ")"})
	w.WriteHeader(http.StatusNoContent)
}

// currentDevice is the device credential the request came with, and whose it is.
func (s *Server) currentDevice(w http.ResponseWriter, _ *http.Request, p store.Principal) {
	cs, ok := s.Auth.Store.DeviceOf(p)
	if !ok {
		writeError(w, http.StatusNotFound, "device.not_found", "this request did not come with a browser extension's credential")
		return
	}
	u := DeviceUser{Username: p.User}
	if acc, found := s.Auth.Store.Account(p.User); found {
		u.DisplayName = acc.DisplayName
	}
	writeJSON(w, http.StatusOK, map[string]any{"device": deviceView(cs), "user": u})
}

// disconnectDevice ends the device credential the request came with: the extension disconnecting.
func (s *Server) disconnectDevice(w http.ResponseWriter, _ *http.Request, p store.Principal) {
	cs, err := s.Auth.Store.EndOwnDevice(p)
	if err != nil {
		writeError(w, http.StatusNotFound, "device.not_found", "this request did not come with a browser extension's credential")
		return
	}
	_ = s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: p.User, Via: "extension", Action: "extension_disconnect",
		Target: p.User, Detail: cs.Name + " (" + cs.ID() + ")"})
	w.WriteHeader(http.StatusNoContent)
}
