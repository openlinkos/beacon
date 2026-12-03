package vault

import (
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Locking the vault in the console, as Bitwarden's vault timeout. In a console session, revealing or
// copying a secret, a TOTP code, downloading a file, cloning with secrets and exporting need the vault
// unlocked there: by signing in, or by the password (and code) entered again (the API's unlock), and it
// stays unlocked while the person is active in the console, until they have been inactive for the
// timeout they chose (Preferences), or the browser restarts. The unlock and the person's last activity
// are kept on the console session (store.UnlockVault); activity is the vault's gated operations and the
// console's own report of the person at work (KeepUnlocked). A browser extension keeps the recent
// sign-in of its own (gate).

// LockState is the vault's lock in a console session.
type LockState struct {
	Timeout string    `json:"timeout"`
	Locked  bool      `json:"locked"`
	LocksAt time.Time `json:"locks_at,omitzero"` // unless the person is active again; none with LockOnRestart
}

// Lockable reports whether p is a person in a console session, where the vault locks.
func Lockable(p store.Principal) bool { return p.Person() && !p.Device() && p.SessionProof() != "" }

// timeoutOf is the lock timeout p chose.
func (s *Service) timeoutOf(p store.Principal) (string, error) {
	t := DefaultLockTimeout
	err := s.read(p, func(st *state, w who) error {
		if !w.person() {
			return ErrDenied
		}
		t = st.policy.capLock(st.prefsOf(w.user).lockTimeout())
		return nil
	})
	return t, err
}

// lockState judges the lock of p's console session under timeout t; ran out says that p's browser
// had it unlocked until the timeout, made shorter since, ran out.
func (s *Service) lockState(p store.Principal, t string) (out LockState, ranOut bool) {
	out = LockState{Timeout: t, Locked: true}
	seen, until, ok := s.d.Store.VaultUnlockOf(p)
	if !ok {
		return out, false
	}
	if d := lockDuration(t); d > 0 && seen.Add(d).Before(until) {
		until = seen.Add(d) // a timeout made shorter counts at once; a longer one only from the next activity
	}
	if !s.d.Now().Before(until) {
		return out, true
	}
	out.Locked = false
	if lockDuration(t) > 0 {
		out.LocksAt = until.UTC()
	}
	return out, false
}

// until is when an unlock or activity now keeps the vault unlocked to under timeout t; zero: while
// the console session lasts.
func (s *Service) until(t string) time.Time {
	if d := lockDuration(t); d > 0 {
		return s.d.Now().Add(d)
	}
	return time.Time{}
}

// LockState is the vault's lock in p's console session; false when p is not a person there.
func (s *Service) LockState(p store.Principal) (LockState, bool) {
	if !Lockable(p) {
		return LockState{}, false
	}
	t, err := s.timeoutOf(p)
	if err != nil {
		return LockState{}, false
	}
	st, ranOut := s.lockState(p, t)
	if ranOut {
		s.d.Store.LockVault(p) // an unlock that ran out never comes back, whatever the timeout becomes
	}
	return st, true
}

// KeepUnlocked notes that the person is at work in the console: an unlocked vault stays unlocked for
// the timeout from now. It never unlocks a locked one.
func (s *Service) KeepUnlocked(p store.Principal) (LockState, bool) {
	st, ok := s.LockState(p)
	if !ok || st.Locked {
		return st, ok
	}
	s.d.Store.TouchVault(p, s.until(st.Timeout))
	st, _ = s.lockState(p, st.Timeout)
	return st, true
}

// Unlock unlocks the vault in p's console session and answers the secret of the browser's unlock
// cookie. The caller has checked the person's password, and their code with two-factor sign-in, or has
// just signed them in; it counts as entering the password again, for what needs a recent sign-in.
func (s *Service) Unlock(p store.Principal) (string, LockState, error) {
	if !Lockable(p) {
		return "", LockState{}, ErrDenied
	}
	t, err := s.timeoutOf(p)
	if err != nil {
		return "", LockState{}, err
	}
	key, err := s.d.Store.UnlockVault(p, s.until(t))
	if err != nil {
		return "", LockState{}, ErrDenied
	}
	s.verified.Store(p.SessionProof(), s.d.Now())
	st, _ := s.lockState(p.WithVaultKey(key), t)
	return key, st, nil
}

// Lock locks the vault in p's console session at once.
func (s *Service) Lock(p store.Principal) (LockState, bool) {
	if !Lockable(p) {
		return LockState{}, false
	}
	s.d.Store.LockVault(p)
	t, err := s.timeoutOf(p)
	if err != nil {
		t = DefaultLockTimeout
	}
	return LockState{Timeout: t, Locked: true}, true
}

// unlocked is nil when p, in a console session, has the vault unlocked there, and counts what p does
// as activity; ErrLocked otherwise.
func (s *Service) unlocked(p store.Principal) error {
	st, ok := s.LockState(p)
	if !ok || st.Locked {
		return ErrLocked
	}
	s.d.Store.TouchVault(p, s.until(st.Timeout))
	return nil
}
