package api

import (
	"encoding/json"
	"net/http"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// Locking the vault in the console, as Bitwarden's vault timeout (vault/lock.go). Signing in unlocks it
// in the browser; after the person's chosen time without activity in the console it locks, and secrets
// answer vault.locked until they unlock it with their password and, with two-factor sign-in, their
// code. The unlock is bound to VaultCookie, a cookie without an expiry, which the browser drops when it
// restarts. These routes take the console's session only: an API token has no vault to lock.

// VaultCookie holds the secret of the vault's unlock in this browser; only its SHA-256 is kept, on the
// console session. __Host- keeps it to this host, Secure and on /; it has no expiry, so that it ends
// when the browser does.
const VaultCookie = "__Host-beacon-vault"

var vaultLockRoutes = []string{"POST " + vaultPath + "/unlock", "POST " + vaultPath + "/lock", "POST " + vaultPath + "/activity",
	"POST " + vaultPath + "/unlock/options"}

func (s *Server) registerVaultLock(mux *http.ServeMux) {
	mux.Handle(vaultLockRoutes[0], s.withSession(s.vaultUnlock))
	mux.Handle(vaultLockRoutes[1], s.withSession(s.vaultLock))
	mux.Handle(vaultLockRoutes[2], s.withSession(s.vaultActivity))
	mux.Handle(vaultLockRoutes[3], s.withSession(s.vaultUnlockOptions))
}

func vaultCookie(key string) *http.Cookie {
	c := &http.Cookie{Name: VaultCookie, Value: key, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
	if key == "" {
		c.MaxAge = -1
	}
	return c
}

// vaultKeyOf is the secret of the browser's vault unlock the request came with, if any.
func vaultKeyOf(r *http.Request) string {
	if c, err := r.Cookie(VaultCookie); err == nil {
		return c.Value
	}
	return ""
}

// unlockAtSignIn unlocks the vault in the console session a sign-in just started, as signing in to
// Bitwarden's web vault unlocks it.
func (s *Server) unlockAtSignIn(w http.ResponseWriter, username, session string) {
	if s.Vault == nil {
		return
	}
	p, ok := s.Auth.Store.AccountPrincipal(username)
	if !ok {
		return
	}
	if key, _, err := s.Vault.Unlock(p.InConsoleSession(session)); err == nil {
		http.SetCookie(w, vaultCookie(key))
	}
}

// vaultUnlockOptions begins unlocking the vault with one of the person's passkeys or security keys, as
// Bitwarden unlocks with biometrics: {publicKey} for navigator.credentials.get(), the person verified
// (a fingerprint, a face or the device's PIN), bound to this console session.
func (s *Server) vaultUnlockOptions(w http.ResponseWriter, _ *http.Request, c Session) {
	if len(c.Account.WebAuthn) == 0 {
		writeError(w, http.StatusConflict, "webauthn.none", "add a passkey or a security key on My account first")
		return
	}
	rp, err := s.Auth.relyingParty()
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	challenge, _, err := s.Auth.Store.CreateWebAuthnChallenge(store.WebAuthnChallenge{Kind: store.CeremonyUnlock, User: c.Account.Username, Bound: c.Session.Hash})
	if err != nil {
		s.webAuthnError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"publicKey": rp.Request(challenge, descriptors(c.Account.WebAuthn), "required", store.WebAuthnChallengeTTL)})
}

// vaultUnlock takes the password, and the code with two-factor sign-in, or the answer of a passkey or
// a security key that verified the person (credential, for the options vaultUnlockOptions gave), and
// unlocks the vault in this browser; it counts as a recent sign-in too.
func (s *Server) vaultUnlock(w http.ResponseWriter, r *http.Request, c Session) {
	if s.Vault == nil {
		vaultError(w, vault.ErrState)
		return
	}
	var in struct {
		passwordAndCode
		Credential json.RawMessage `json:"credential"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.Credential) > 0 {
		rp, err := s.Auth.relyingParty()
		if err != nil {
			s.webAuthnError(w, err)
			return
		}
		if _, _, why, err := s.Auth.verifyKey(rp, in.Credential, keyCheck{kind: store.CeremonyUnlock, user: c.Account.Username, bound: c.Session.Hash, requireUV: true}); err != nil {
			s.Auth.log().Info("a vault unlock with a passkey was refused", "user", c.Account.Username, "why", why)
			s.signInRefused(w, r, c.Account.Username, err)
			return
		}
	} else if !s.reconfirm(w, r, c, in.passwordAndCode) {
		return
	}
	key, st, err := s.Vault.Unlock(c.Principal.InConsoleSession(c.ID))
	if err != nil {
		vaultError(w, err)
		return
	}
	_, _ = s.Auth.Store.ConfirmConsoleSession(c.ID)
	http.SetCookie(w, vaultCookie(key))
	writeJSON(w, http.StatusOK, st)
}

// vaultLock locks the vault in this browser at once.
func (s *Server) vaultLock(w http.ResponseWriter, _ *http.Request, c Session) {
	if s.Vault == nil {
		vaultError(w, vault.ErrState)
		return
	}
	st, _ := s.Vault.Lock(c.Principal.InConsoleSession(c.ID))
	http.SetCookie(w, vaultCookie(""))
	writeJSON(w, http.StatusOK, st)
}

// vaultActivity is the console saying the person is at work: an unlocked vault stays unlocked for the
// timeout from now; a locked one stays locked.
func (s *Server) vaultActivity(w http.ResponseWriter, r *http.Request, c Session) {
	if s.Vault == nil {
		vaultError(w, vault.ErrState)
		return
	}
	st, _ := s.Vault.KeepUnlocked(c.Principal.InConsoleSession(c.ID).WithVaultKey(vaultKeyOf(r)))
	writeJSON(w, http.StatusOK, st)
}
