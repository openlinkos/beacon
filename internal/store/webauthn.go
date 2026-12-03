package store

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/kv"
)

// Passkeys and security keys (WebAuthn) on people's accounts. A credential is kept on its account as an
// SSH key is: its ID, its public key (a COSE_Key), its sign counter, the transports and whether it is
// discoverable as the browser said, and its authenticator's AAGUID. Nothing secret: the private key
// never leaves the authenticator. The account also gets a random user handle, which its authenticators
// hold instead of the username. Any of its credentials answers the second step after the password; a
// discoverable one that verifies the person (a passkey) signs in alone, as both factors.
//
// A ceremony (registering a credential, signing in with a passkey, the second step) begins with a
// challenge Beacon makes, kept here by its SHA-256 only. It lasts five minutes and the first answer uses
// it up, right or wrong, so a captured answer cannot be played again.

// WebAuthnCredential is a passkey or a security key on an account.
type WebAuthnCredential struct {
	ID           string    `json:"id"` // base64url, as browsers name it
	Name         string    `json:"name"`
	PublicKey    []byte    `json:"public_key"` // the COSE_Key
	SignCount    uint32    `json:"sign_count,omitempty"`
	Transports   []string  `json:"transports,omitempty"`
	Discoverable bool      `json:"discoverable,omitempty"`
	AAGUID       string    `json:"aaguid,omitempty"`
	Created      time.Time `json:"created"`
	LastUsed     time.Time `json:"last_used,omitzero"`
}

// HasSecondFactor reports whether the account has a second step to sign in with: an authenticator app,
// a passkey or a security key, or email codes.
func (a Account) HasSecondFactor() bool {
	return a.TwoFactorEnabled() || len(a.WebAuthn) > 0 || a.EmailCodesOn()
}

// WebAuthnCredential returns the account's credential with this ID.
func (a Account) WebAuthnCredential(id string) (WebAuthnCredential, bool) {
	for _, c := range a.WebAuthn {
		if c.ID == id {
			return c, true
		}
	}
	return WebAuthnCredential{}, false
}

// The kinds of WebAuthn ceremony.
const (
	CeremonyRegister   = "register"    // a person adds a credential, in a console session
	CeremonyPasskey    = "passkey"     // anyone signs in with a passkey alone
	CeremonySecondStep = "second_step" // the second step of a sign-in, after the password
	CeremonyUnlock     = "unlock"      // a person unlocks the vault in a console session
)

const (
	// MaxWebAuthnCredentials is how many passkeys and security keys an account holds.
	MaxWebAuthnCredentials = 20
	// WebAuthnChallengeTTL is how long a ceremony waits for its answer.
	WebAuthnChallengeTTL = 5 * time.Minute
	// maxPasskeyChallenges bounds the passkey sign-ins under way at once, which anyone may begin, and
	// maxWebAuthnChallenges the other ceremonies, which only a person with a password begins.
	maxPasskeyChallenges  = 5000
	maxWebAuthnChallenges = 20000
	// Ceremonies that ended are cleared once a kind has clearAt of them kept, at most once in
	// clearEvery: until then a lookup refuses them by their time.
	clearAt    = 1000
	clearEvery = time.Minute
)

// Passkey sign-ins are kept apart from the others, so that those anyone may begin never crowd out a
// person's own.
var (
	bucketWebAuthnChallenges = []byte("webauthn_challenges")
	bucketPasskeyChallenges  = []byte("webauthn_passkey_challenges")
)

// WebAuthnChallenge is a ceremony under way. Bound is what it belongs to besides the account: the hash
// of the console session that began a registration, or of the sign-in challenge whose second step it is.
// Passkey says a registration asked for a passkey: discoverable, and verifying the person.
type WebAuthnChallenge struct {
	Hash    string    `json:"hash"`
	Kind    string    `json:"kind"`
	User    string    `json:"user,omitempty"`
	Bound   string    `json:"bound,omitempty"`
	Passkey bool      `json:"passkey,omitempty"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
}

// WebAuthn errors.
var (
	// ErrWebAuthnChallenge means a ceremony's challenge is unknown, used already or expired.
	ErrWebAuthnChallenge = errors.New("the passkey request is unknown, used already or expired; start again")
	// ErrWebAuthnBusy means too many passkey sign-ins are under way.
	ErrWebAuthnBusy = errors.New("too many passkey sign-ins are under way; try again in a few minutes")
	// ErrSignCount means a credential's sign counter did not move on from the one stored: it may have
	// been copied.
	ErrSignCount = errors.New("the key's sign counter went backwards, so the key may have been copied; it is refused")
	// ErrSecondFactorRequired means removing the credential would leave the account without a second
	// factor while the owner requires one.
	ErrSecondFactorRequired = errors.New("the owner requires two-factor sign-in; keep an authenticator app or another key")
	// ErrTooManyKeys means the account holds MaxWebAuthnCredentials already.
	ErrTooManyKeys = fmt.Errorf("an account holds at most %d passkeys and security keys; remove one first", MaxWebAuthnCredentials)
	// ErrBadKeyName means a credential's name is not one line of at most 64 characters.
	ErrBadKeyName = errors.New("a key's name is one line of at most 64 characters")
)

// HashWebAuthnChallenge is what is kept of a ceremony's challenge.
func HashWebAuthnChallenge(challenge []byte) string {
	sum := sha256.Sum256(append([]byte("webauthn:"), challenge...))
	return hex.EncodeToString(sum[:])
}

// WebAuthnUserHandle is the account's user handle for its authenticators: 32 random bytes, made the first
// time they are asked for and kept.
func (s *Store) WebAuthnUserHandle(username string) ([]byte, error) {
	var handle string
	err := s.db.Update(func(tx kv.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if a.WebAuthnUser == "" {
			id, err := randomID(32)
			if err != nil {
				return err
			}
			a.WebAuthnUser = id
			if err := putAccount(tx, a); err != nil {
				return err
			}
		}
		handle = a.WebAuthnUser
		return nil
	})
	if err != nil {
		return nil, err
	}
	return base64.RawURLEncoding.DecodeString(handle)
}

// CreateWebAuthnChallenge begins a ceremony: it makes a challenge of 32 random bytes and keeps c under
// its hash until it is answered or WebAuthnChallengeTTL passes. Passkey sign-ins, which anyone may
// begin, are at most maxPasskeyChallenges at once, the other ceremonies maxWebAuthnChallenges
// (ErrWebAuthnBusy).
func (s *Store) CreateWebAuthnChallenge(c WebAuthnChallenge) ([]byte, WebAuthnChallenge, error) {
	id, err := randomID(32)
	if err != nil {
		return nil, WebAuthnChallenge{}, err
	}
	challenge, _ := base64.RawURLEncoding.DecodeString(id)
	now := s.now().UTC()
	c.Hash, c.Created, c.Expires = HashWebAuthnChallenge(challenge), now, now.Add(WebAuthnChallengeTTL)
	v, err := json.Marshal(c)
	if err != nil {
		return nil, WebAuthnChallenge{}, err
	}
	bucket, limit := bucketWebAuthnChallenges, maxWebAuthnChallenges
	if c.Kind == CeremonyPasskey {
		bucket, limit = bucketPasskeyChallenges, maxPasskeyChallenges
	}
	err = s.db.Update(func(tx kv.Tx) error {
		n := tx.Count(bucket)
		if last := s.ceremonies.Load(); n >= clearAt && now.Sub(time.Unix(0, last)) >= clearEvery {
			s.ceremonies.Store(now.UnixNano())
			for _, b := range [][]byte{bucketWebAuthnChallenges, bucketPasskeyChallenges} {
				if err := clearCeremonies(tx, b, now); err != nil {
					return err
				}
			}
			n = tx.Count(bucket)
		}
		if n >= limit {
			return ErrWebAuthnBusy
		}
		return tx.Put(bucket, []byte(c.Hash), v)
	})
	if err != nil {
		return nil, WebAuthnChallenge{}, err
	}
	return challenge, c, nil
}

// clearCeremonies deletes the ceremonies of bucket that ended by now.
func clearCeremonies(tx kv.Tx, bucket []byte, now time.Time) error {
	var old [][]byte
	tx.Range(bucket, kv.Range{}, func(k, v []byte) bool {
		var x WebAuthnChallenge
		if json.Unmarshal(v, &x) != nil || !now.Before(x.Expires) {
			old = append(old, append([]byte(nil), k...))
		}
		return true
	})
	for _, k := range old {
		if err := tx.Delete(bucket, k); err != nil {
			return err
		}
	}
	return nil
}

// TakeWebAuthnChallenge finds the ceremony a challenge belongs to and ends it, whatever comes of the
// answer: ErrWebAuthnChallenge when it is unknown, used already or expired.
func (s *Store) TakeWebAuthnChallenge(challenge []byte) (WebAuthnChallenge, error) {
	var c WebAuthnChallenge
	found := false
	key := []byte(HashWebAuthnChallenge(challenge))
	err := s.db.Update(func(tx kv.Tx) error {
		for _, b := range [][]byte{bucketPasskeyChallenges, bucketWebAuthnChallenges} {
			if v := tx.Get(b, key); v != nil {
				found = json.Unmarshal(v, &c) == nil
				return tx.Delete(b, key)
			}
		}
		return nil
	})
	if err != nil {
		return WebAuthnChallenge{}, err
	}
	if !found || len(challenge) == 0 || !s.now().Before(c.Expires) {
		return WebAuthnChallenge{}, ErrWebAuthnChallenge
	}
	return c, nil
}

// CleanKeyName makes a credential's name safe to keep and show: trimmed, one line of at most 64
// characters; empty becomes fallback.
func CleanKeyName(name, fallback string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fallback
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", ErrBadKeyName
	}
	return name, nil
}

// accountByWebAuthn finds the account that holds the credential with this ID.
func accountByWebAuthn(tx kv.Tx, id string) (Account, WebAuthnCredential, bool) {
	var holder string
	tx.Range(bucketAccounts, kv.Range{}, func(k, v []byte) bool {
		var a Account
		if json.Unmarshal(v, &a) == nil {
			if _, ok := a.WebAuthnCredential(id); ok {
				holder = string(k)
			}
		}
		return holder == ""
	})
	if holder == "" {
		return Account{}, WebAuthnCredential{}, false
	}
	a, ok := getAccount(tx, holder) // after the walk: PostgreSQL runs no statement while a Range is open
	if !ok {
		return Account{}, WebAuthnCredential{}, false
	}
	c, ok := a.WebAuthnCredential(id)
	return a, c, ok
}

// AccountByWebAuthn returns the account that holds the credential with this ID, and the credential.
func (s *Store) AccountByWebAuthn(id string) (Account, WebAuthnCredential, bool) {
	var a Account
	var c WebAuthnCredential
	found := false
	if id == "" {
		return a, c, false
	}
	_ = s.db.View(func(tx kv.Tx) error {
		a, c, found = accountByWebAuthn(tx, id)
		return nil
	})
	return a, c, found
}

// AddWebAuthnCredential keeps a new credential on the account, named (CleanKeyName) and dated now. A
// credential another account holds, or this one already, is ErrExists; an account holds at most
// MaxWebAuthnCredentials. record gives the audit entries written with it.
func (s *Store) AddWebAuthnCredential(username string, c WebAuthnCredential, record Record[Account]) (WebAuthnCredential, error) {
	name, err := CleanKeyName(c.Name, "Passkey")
	if err != nil {
		return WebAuthnCredential{}, err
	}
	if c.ID == "" || len(c.PublicKey) == 0 {
		return WebAuthnCredential{}, errors.New("a credential has an ID and a public key")
	}
	c.Name, c.Created, c.LastUsed = name, s.now().UTC(), time.Time{}
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if _, _, taken := accountByWebAuthn(tx, c.ID); taken {
			return fmt.Errorf("%w: this passkey or security key is registered already", ErrExists)
		}
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if a.Disabled {
			return ErrDisabled
		}
		if len(a.WebAuthn) >= MaxWebAuthnCredentials {
			return ErrTooManyKeys
		}
		before := a
		a.WebAuthn = append(slices.Clip(a.WebAuthn), c)
		if err := putAccount(tx, a); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(before, a))
		}
		return nil
	})
	if err != nil {
		return WebAuthnCredential{}, err
	}
	return c, nil
}

// RemoveWebAuthnCredential takes a credential off the account. keepSecondFactor (the owner requires
// two-factor sign-in) refuses to take the last second factor (ErrSecondFactorRequired). When no second
// factor is left, the remembered devices go too: there is no second step left for them to skip. It takes
// access away, so it is made whether or not the audit log can be written; the caller records it.
func (s *Store) RemoveWebAuthnCredential(username, id string, keepSecondFactor bool) (WebAuthnCredential, error) {
	var gone WebAuthnCredential
	err := s.db.Update(func(tx kv.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		c, ok := a.WebAuthnCredential(id)
		if !ok {
			return ErrNotFound
		}
		a.WebAuthn = slices.DeleteFunc(slices.Clone(a.WebAuthn), func(x WebAuthnCredential) bool { return x.ID == id })
		if keepSecondFactor && !a.HasSecondFactor() {
			return ErrSecondFactorRequired
		}
		if err := putAccount(tx, a); err != nil {
			return err
		}
		if !a.HasSecondFactor() {
			if _, err := forgetRemembered(tx, username); err != nil {
				return err
			}
		}
		gone = c
		return nil
	})
	return gone, err
}

// UseWebAuthnCredential notes that the account's credential signed in now with signCount. A counter that
// does not move on from the one stored, when both are above zero, is ErrSignCount and changes nothing:
// the key may have been copied. A counter of zero, from an authenticator that keeps none, is taken and
// leaves the stored one as it is.
func (s *Store) UseWebAuthnCredential(username, id string, signCount uint32) (WebAuthnCredential, error) {
	var out WebAuthnCredential
	err := s.db.Update(func(tx kv.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		i := slices.IndexFunc(a.WebAuthn, func(c WebAuthnCredential) bool { return c.ID == id })
		if i < 0 {
			return ErrNotFound
		}
		c := a.WebAuthn[i]
		if c.SignCount != 0 && signCount != 0 && signCount <= c.SignCount {
			out = c
			return ErrSignCount
		}
		c.SignCount = max(c.SignCount, signCount)
		c.LastUsed = s.now().UTC()
		a.WebAuthn = slices.Clone(a.WebAuthn)
		a.WebAuthn[i], out = c, c
		return putAccount(tx, a)
	})
	return out, err
}

// NoteSignIn notes that the person signed in now with a passkey, as SignIn does after a password, and
// returns the account; ErrDisabled for a disabled one.
func (s *Store) NoteSignIn(username string) (Account, error) {
	var out Account
	err := s.db.Update(func(tx kv.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if a.Disabled {
			return ErrDisabled
		}
		a.LastSignIn = s.now().UTC()
		out = a
		return putAccount(tx, a)
	})
	return out, err
}

// SameUserHandle reports whether handle is the account's user handle, in constant time.
func (a Account) SameUserHandle(handle []byte) bool {
	mine, err := base64.RawURLEncoding.DecodeString(a.WebAuthnUser)
	return err == nil && len(mine) > 0 && subtle.ConstantTimeCompare(mine, handle) == 1
}

// ResetSecondFactors takes every second factor off the account, for someone who lost them: the
// authenticator app (a pending one too), the recovery codes, the passkeys and security keys, email
// codes, and the remembered devices. It returns the account as it was and how many keys went; ErrTwoFactorOff when it
// had none. record gives the audit entries written with it.
func (s *Store) ResetSecondFactors(username string, record Record[Account]) (Account, int, error) {
	var before Account
	keys := 0
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if a.TwoFactor == nil && len(a.WebAuthn) == 0 && !a.EmailCodesOn() {
			return ErrTwoFactorOff
		}
		before, keys = a, len(a.WebAuthn)
		had := a.HasSecondFactor()
		a.TwoFactor, a.WebAuthn, a.EmailCodes = nil, nil, time.Time{}
		if err := putAccount(tx, a); err != nil {
			return err
		}
		if _, err := forgetRemembered(tx, username); err != nil {
			return err
		}
		if !had {
			return nil // only a pending authenticator went: nothing to record
		}
		if record != nil {
			return s.appendRecords(raw, record(before, a))
		}
		return nil
	})
	return before, keys, err
}
