package store

import (
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/totp"
)

// Two-factor sign-in: a person's account may carry a TOTP secret (RFC 6238, the codes an authenticator
// app shows) and ten one-time recovery codes. The secret is sealed with a key derived from Beacon's
// master key (SetTwoFactorKey), since checking a code needs the secret itself; the recovery codes are
// kept only as SHA-256. A code is accepted once: the time step it matched is remembered, and a code of
// that step or an earlier one is refused afterwards.

// TwoFactor is the second factor on an account. Sealed is the confirmed secret; PendingSealed one being
// set up, not yet confirmed with a code from it. Recovery holds the hashes of the unused recovery codes.
type TwoFactor struct {
	Sealed        []byte    `json:"sealed,omitempty"`
	Enabled       time.Time `json:"enabled,omitzero"`
	Recovery      []string  `json:"recovery,omitempty"`
	LastStep      int64     `json:"last_step,omitempty"`
	PendingSealed []byte    `json:"pending_sealed,omitempty"`
	PendingSince  time.Time `json:"pending_since,omitzero"`
}

// TwoFactorEnabled reports whether the account signs in with a second factor.
func (a Account) TwoFactorEnabled() bool { return a.TwoFactor != nil && len(a.TwoFactor.Sealed) > 0 }

// RecoveryCodesLeft is how many unused recovery codes the account has.
func (a Account) RecoveryCodesLeft() int {
	if a.TwoFactor == nil {
		return 0
	}
	return len(a.TwoFactor.Recovery)
}

// How a sign-in was made, as the sign-in log and the sessions name it. The second steps (MethodTOTP,
// MethodRecoveryCode, MethodSecurityKey, MethodEmailCode) and MethodRememberedDevice follow the
// password; MethodPasskey is a passkey alone, which verified the person, as both factors.
const (
	MethodPassword         = "password"
	MethodTOTP             = "totp"
	MethodRecoveryCode     = "recovery_code"
	MethodSecurityKey      = "security_key"
	MethodEmailCode        = "email_code"
	MethodPasskey          = "passkey"
	MethodRememberedDevice = "remembered_device"
	MethodToken            = "token"
)

// RecoveryCodes is how many recovery codes an account gets at a time.
const RecoveryCodes = 10

// Two-factor errors.
var (
	// ErrBadCode means a sign-in code or a recovery code is wrong, used already or out of date.
	ErrBadCode = errors.New("the code is wrong or has been used; use the current code from your authenticator app, or a recovery code")
	// ErrTwoFactorOff means the account has no second factor to check or to turn off.
	ErrTwoFactorOff = errors.New("two-factor sign-in is not set up for this account")
	// ErrNoPendingTwoFactor means there is no new authenticator to confirm.
	ErrNoPendingTwoFactor = errors.New("there is no new authenticator to confirm; start setting it up again")
	// ErrTwoFactorUnavailable means the store has no key to seal secrets with.
	ErrTwoFactorUnavailable = errors.New("two-factor sign-in is unavailable: Beacon has no key to seal the secret with")
)

// pendingTwoFactorTTL is how long a new authenticator waits for its first code.
const pendingTwoFactorTTL = 30 * time.Minute

// twoFactorKey seals TOTP secrets (SetTwoFactorKey).
type twoFactorKey struct{ aead cipher.AEAD }

// SetTwoFactorKey sets the cipher that seals people's TOTP secrets: an AES-GCM key derived from the
// master key, so the database alone does not give them away.
func (s *Store) SetTwoFactorKey(a cipher.AEAD) { s.twoFactor.Store(&twoFactorKey{aead: a}) }

func (s *Store) seal(username string, secret []byte) ([]byte, error) {
	k := s.twoFactor.Load()
	if k == nil {
		return nil, ErrTwoFactorUnavailable
	}
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return k.aead.Seal(nonce, nonce, secret, []byte("two-factor:"+username)), nil
}

func (s *Store) unseal(username string, box []byte) ([]byte, error) {
	k := s.twoFactor.Load()
	if k == nil {
		return nil, ErrTwoFactorUnavailable
	}
	n := k.aead.NonceSize()
	if len(box) < n {
		return nil, errors.New("the sealed secret is damaged")
	}
	return k.aead.Open(nil, box[:n], box[n:], []byte("two-factor:"+username))
}

// TwoFactorSetup is a new authenticator for an account: the secret to show once, as text and as a key
// for an otpauth URI.
type TwoFactorSetup struct {
	Secret string
	Key    totp.Key
}

// BeginTwoFactor makes a new TOTP secret for username and keeps it, sealed, until it is confirmed with
// a code from it (ConfirmTwoFactor). A second factor already on the account stays until then. issuer
// names Beacon in the authenticator app.
func (s *Store) BeginTwoFactor(username, issuer string) (TwoFactorSetup, error) {
	secret, err := totp.NewSecret()
	if err != nil {
		return TwoFactorSetup{}, err
	}
	box, err := s.seal(username, secret)
	if err != nil {
		return TwoFactorSetup{}, err
	}
	err = s.db.Update(func(tx kv.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if a.TwoFactor == nil {
			a.TwoFactor = &TwoFactor{}
		}
		a.TwoFactor.PendingSealed, a.TwoFactor.PendingSince = box, s.now().UTC()
		return putAccount(tx, a)
	})
	if err != nil {
		return TwoFactorSetup{}, err
	}
	return TwoFactorSetup{Secret: totp.Encode(secret), Key: totp.New(secret, issuer, username)}, nil
}

// ConfirmTwoFactor checks code against the authenticator BeginTwoFactor made and, if it matches, makes
// it the account's second factor with a fresh set of recovery codes, which it returns: they are not
// kept and cannot be shown again. record gives the audit entry written with the change.
func (s *Store) ConfirmTwoFactor(username, code string, record Record[Account]) ([]string, error) {
	codes, hashes, err := newRecoveryCodes(username)
	if err != nil {
		return nil, err
	}
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		before := a
		tf := a.TwoFactor
		if tf == nil || len(tf.PendingSealed) == 0 || s.now().Sub(tf.PendingSince) > pendingTwoFactorTTL {
			return ErrNoPendingTwoFactor
		}
		secret, err := s.unseal(username, tf.PendingSealed)
		if err != nil {
			return err
		}
		step, ok := totp.New(secret, "", "").Verify(code, s.now(), 1)
		if !ok {
			return ErrBadCode
		}
		a.TwoFactor = &TwoFactor{Sealed: tf.PendingSealed, Enabled: s.now().UTC(), Recovery: hashes, LastStep: step}
		if err := putAccount(tx, a); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(before, a))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// CheckSecondFactor checks a sign-in code for username: the current TOTP code (each accepted once) or one
// of the recovery codes, which it uses up. It reports which it was (MethodTOTP or MethodRecoveryCode), or
// ErrBadCode, or ErrTwoFactorOff.
func (s *Store) CheckSecondFactor(username, code string) (string, error) {
	code = strings.TrimSpace(code)
	method := ""
	err := s.db.Update(func(tx kv.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrBadCode
		}
		if !a.TwoFactorEnabled() {
			return ErrTwoFactorOff
		}
		tf := a.TwoFactor
		if digits := strings.ReplaceAll(code, " ", ""); len(digits) == totp.Digits && strings.Trim(digits, "0123456789") == "" {
			secret, err := s.unseal(username, tf.Sealed)
			if err != nil {
				return err
			}
			step, ok := totp.New(secret, "", "").Verify(digits, s.now(), 1)
			if !ok || step <= tf.LastStep {
				return ErrBadCode
			}
			tf.LastStep, method = step, MethodTOTP
			return putAccount(tx, a)
		}
		h := hashRecovery(username, code)
		for i, have := range tf.Recovery {
			if subtle.ConstantTimeCompare([]byte(have), []byte(h)) == 1 {
				tf.Recovery = append(tf.Recovery[:i:i], tf.Recovery[i+1:]...)
				method = MethodRecoveryCode
				return putAccount(tx, a)
			}
		}
		return ErrBadCode
	})
	return method, err
}

// NewRecoveryCodes replaces the account's recovery codes with a fresh set and returns them.
func (s *Store) NewRecoveryCodes(username string, record Record[Account]) ([]string, error) {
	codes, hashes, err := newRecoveryCodes(username)
	if err != nil {
		return nil, err
	}
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if !a.TwoFactorEnabled() {
			return ErrTwoFactorOff
		}
		before := a
		tf := *a.TwoFactor
		tf.Recovery = hashes
		a.TwoFactor = &tf
		if err := putAccount(tx, a); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(before, a))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// RemoveTwoFactor takes the authenticator app off the account, a pending one too: the person turning it
// off. The remembered devices go with it. ErrTwoFactorOff when there was none. (An owner resetting it for
// someone who lost their authenticator takes every second factor: ResetSecondFactors.)
func (s *Store) RemoveTwoFactor(username string, record Record[Account]) (Account, error) {
	var out Account
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if a.TwoFactor == nil {
			return ErrTwoFactorOff
		}
		before := a
		enabled := a.TwoFactorEnabled()
		a.TwoFactor = nil
		if err := putAccount(tx, a); err != nil {
			return err
		}
		out = a
		if !enabled {
			return nil // only a pending authenticator went: nothing to record
		}
		if _, err := forgetRemembered(tx, username); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(before, a))
		}
		return nil
	})
	return out, err
}

// newRecoveryCodes makes RecoveryCodes codes, each ten characters in two groups of five from an
// alphabet without look-alikes (50 bits), and their hashes.
func newRecoveryCodes(username string) (codes, hashes []string, err error) {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789" // 31 letters and digits: no i, l, o, 0, 1
	for range RecoveryCodes {
		b := make([]byte, 10)
		if _, err := rand.Read(b); err != nil {
			return nil, nil, err
		}
		var sb strings.Builder
		for i, c := range b {
			if i == 5 {
				sb.WriteByte('-')
			}
			sb.WriteByte(alphabet[int(c)%len(alphabet)])
		}
		codes = append(codes, sb.String())
		hashes = append(hashes, hashRecovery(username, sb.String()))
	}
	return codes, hashes, nil
}

// hashRecovery is what is kept of a recovery code: its SHA-256 with the username, after the code is put
// in its usual form (lower case, without spaces, with the dash).
func hashRecovery(username, code string) string {
	code = strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(code))
	if len(code) == 10 {
		code = code[:5] + "-" + code[5:]
	}
	sum := sha256.Sum256([]byte("recovery:" + username + ":" + code))
	return hex.EncodeToString(sum[:])
}

// ---- the step between the password and the code

// SignInChallenge is a sign-in waiting for its second step: the password was right, and the person
// still has to give a code from their authenticator (or, with Setup, set one up because the owner
// requires it). Only the SHA-256 of its id is kept; it lasts five minutes and takes five wrong codes.
type SignInChallenge struct {
	Hash     string    `json:"hash"`
	User     string    `json:"user"`
	Kind     string    `json:"kind"` // what the person is signing in to (SignInConsole, SignInOAuth)
	Setup    bool      `json:"setup,omitempty"`
	Created  time.Time `json:"created"`
	Expires  time.Time `json:"expires"`
	Attempts int       `json:"attempts,omitempty"`
}

var bucketChallenges = []byte("sign_in_challenges")

const (
	challengeTTL      = 5 * time.Minute
	challengeAttempts = 5
)

// ErrNoChallenge means the second step of a sign-in is unknown, used, out of attempts or expired.
var ErrNoChallenge = errors.New("the sign-in has expired; sign in again with your password")

func hashChallenge(id string) string {
	sum := sha256.Sum256([]byte("challenge:" + id))
	return hex.EncodeToString(sum[:])
}

// CreateSignInChallenge starts the second step of a sign-in for username and returns its id, which is not
// stored. Challenges that ended are forgotten on the way.
func (s *Store) CreateSignInChallenge(username, kind string, setup bool) (string, SignInChallenge, error) {
	id, err := randomID(32)
	if err != nil {
		return "", SignInChallenge{}, err
	}
	now := s.now().UTC()
	c := SignInChallenge{Hash: hashChallenge(id), User: username, Kind: kind, Setup: setup, Created: now, Expires: now.Add(challengeTTL)}
	v, err := json.Marshal(c)
	if err != nil {
		return "", SignInChallenge{}, err
	}
	err = s.db.Update(func(tx kv.Tx) error {
		var old [][]byte
		tx.Range(bucketChallenges, kv.Range{}, func(k, v []byte) bool {
			var x SignInChallenge
			if json.Unmarshal(v, &x) != nil || !now.Before(x.Expires) {
				old = append(old, append([]byte(nil), k...))
			}
			return true
		})
		for _, k := range old {
			if err := tx.Delete(bucketChallenges, k); err != nil {
				return err
			}
		}
		return tx.Put(bucketChallenges, []byte(c.Hash), v)
	})
	if err != nil {
		return "", SignInChallenge{}, err
	}
	return id, c, nil
}

// Challenge returns the second step of a sign-in whose id this is, if it is still open.
func (s *Store) Challenge(id string) (SignInChallenge, error) {
	var c SignInChallenge
	found := false
	if id != "" {
		_ = s.db.View(func(tx kv.Tx) error {
			if v := tx.Get(bucketChallenges, []byte(hashChallenge(id))); v != nil {
				found = json.Unmarshal(v, &c) == nil
			}
			return nil
		})
	}
	if !found || !s.now().Before(c.Expires) || c.Attempts >= challengeAttempts {
		return SignInChallenge{}, ErrNoChallenge
	}
	return c, nil
}

// EndChallenge forgets a challenge: it was used, or the sign-in cannot go on.
func (s *Store) EndChallenge(id string) {
	_ = s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketChallenges, []byte(hashChallenge(id))) })
}

// FailChallenge counts a wrong code against a challenge and reports whether it may still be used.
func (s *Store) FailChallenge(id string) bool {
	left := false
	_ = s.db.Update(func(tx kv.Tx) error {
		key := []byte(hashChallenge(id))
		v := tx.Get(bucketChallenges, key)
		var c SignInChallenge
		if v == nil {
			return nil
		}
		if err := json.Unmarshal(v, &c); err != nil {
			return tx.Delete(bucketChallenges, key)
		}
		c.Attempts++
		if c.Attempts >= challengeAttempts {
			return tx.Delete(bucketChallenges, key)
		}
		left = true
		b, _ := json.Marshal(c)
		return tx.Put(bucketChallenges, key, b)
	})
	return left
}

// TwoFactorAudit is the audit entry a two-factor change writes, for the callers that record it.
func TwoFactorAudit(now time.Time, actor, via, action, username, detail string) []AuditEntry {
	return []AuditEntry{{Time: now, Actor: actor, Via: via, Action: action, Target: username, Detail: detail}}
}
