package store

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// The vault's lock in a console session, as Bitwarden's vault timeout: signing in, or entering the
// password (and code) again to unlock, unlocks the vault in that session until the person has been
// inactive for the time they chose (package vault judges it). The unlock is bound to a cookie of the
// browser's own, without an expiry, so that it ends when the browser restarts even though the console
// session lasts: only the SHA-256 of its secret is kept, beside the session's.

// touchVaultEvery is how often activity in an unlocked vault is written: every 10 seconds at most.
const touchVaultEvery = 10 * time.Second

func hashVaultKey(key string) string {
	sum := sha256.Sum256([]byte("vault-unlock:" + key))
	return hex.EncodeToString(sum[:])
}

// WithVaultKey is the principal of a console session with the browser's vault unlock cookie, key;
// none ("") when the browser has none.
func (p Principal) WithVaultKey(key string) Principal {
	switch {
	case p.proof.kind != proofConsole:
	case key == "":
		p.proof.vault = ""
	default:
		p.proof.vault = hashVaultKey(key)
	}
	return p
}

// changeOwnSession changes the live console session p came with, in one transaction; false when there
// is none.
func (s *Store) changeOwnSession(p Principal, change func(*ConsoleSession, time.Time) bool) bool {
	if p.proof.kind != proofConsole {
		return false
	}
	found := false
	_ = s.db.Update(func(tx kv.Tx) error {
		now := s.now().UTC()
		cs, ok := sessionIn(tx, p, now)
		if !ok || !change(&cs, now) {
			return nil
		}
		found = true
		b, err := json.Marshal(cs)
		if err != nil {
			return err
		}
		return tx.Put(bucketConsole, []byte(cs.Hash), b)
	})
	return found
}

// UnlockVault unlocks the vault in the console session p came with until until (zero: until the
// session ends), and answers the secret of the browser's new unlock cookie. The caller has checked the
// person's password, and their code with two-factor sign-in, or has just signed them in.
func (s *Store) UnlockVault(p Principal, until time.Time) (string, error) {
	key, err := randomID(32)
	if err != nil {
		return "", err
	}
	ok := s.changeOwnSession(p, func(cs *ConsoleSession, now time.Time) bool {
		cs.VaultKey, cs.VaultSeen, cs.VaultUntil = hashVaultKey(key), now, capUntil(until, cs.Expires)
		return true
	})
	if !ok {
		return "", ErrNoSession
	}
	return key, nil
}

// LockVault locks the vault in the console session p came with.
func (s *Store) LockVault(p Principal) {
	s.changeOwnSession(p, func(cs *ConsoleSession, _ time.Time) bool {
		if cs.VaultKey == "" && cs.VaultUntil.IsZero() {
			return false // locked already: nothing to write
		}
		cs.VaultKey, cs.VaultSeen, cs.VaultUntil = "", time.Time{}, time.Time{}
		return true
	})
}

// VaultUnlockOf is the vault's unlock in the console session p came with: when the person unlocked it
// or was last active in it, and when it locks unless they are active again. ok is false when the vault
// is locked there, or p did not come with the browser's unlock cookie that unlocked it.
func (s *Store) VaultUnlockOf(p Principal) (seen, until time.Time, ok bool) {
	cs, live := s.SessionOf(p)
	if !live || !vaultKeyMatches(cs, p) || !s.now().Before(cs.VaultUntil) {
		return time.Time{}, time.Time{}, false
	}
	return cs.VaultSeen, cs.VaultUntil, true
}

// TouchVault notes the person's activity in the unlocked vault of p's console session now, and that
// it stays unlocked until until (zero: until the session ends); written every 10 seconds at most.
func (s *Store) TouchVault(p Principal, until time.Time) {
	cs, live := s.SessionOf(p)
	if !live || !vaultKeyMatches(cs, p) || s.now().Sub(cs.VaultSeen) < touchVaultEvery {
		return
	}
	s.changeOwnSession(p, func(cs *ConsoleSession, now time.Time) bool {
		if !vaultKeyMatches(*cs, p) || !now.Before(cs.VaultUntil) {
			return false // it locked meanwhile: activity never unlocks it again
		}
		cs.VaultSeen, cs.VaultUntil = now, capUntil(until, cs.Expires)
		return true
	})
}

func vaultKeyMatches(cs ConsoleSession, p Principal) bool {
	return cs.VaultKey != "" && p.proof.vault != "" && subtle.ConstantTimeCompare([]byte(cs.VaultKey), []byte(p.proof.vault)) == 1
}

// capUntil is until, at most the session's end; zero is the session's end.
func capUntil(until, expires time.Time) time.Time {
	if until.IsZero() || until.After(expires) {
		return expires
	}
	return until.UTC()
}
