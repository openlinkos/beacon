package store

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Email codes, a second step of signing in as Bitwarden's email two-step login is: a person with a
// confirmed address may turn them on (EnableEmailCodes), and a sign-in may then ask for a code by email
// instead of one from an authenticator app. A code is six digits, valid for EmailCodeTTL, sent only to
// the confirmed address, and kept here as SHA-256 only, bound to what asked for it (a sign-in's challenge,
// or the console session turning them on or confirming a sensitive action) and to the address it went
// to: a code of another sign-in, or one sent before the address changed, is wrong. Only the latest code
// of a binding works, and once. A sign-in takes at most MaxEmailCodes codes, a console session as many in
// EmailCodeWindow, each at least EmailCodeEvery after the one before, and one account at most
// maxEmailCodesPerUser in EmailCodeWindow, so that nobody fills a mailbox with them.

// What an email code is for, as it is bound.
const (
	EmailCodeSignIn  = "sign_in" // the second step of a sign-in, bound to its challenge
	EmailCodeEnable  = "enable"  // turning email codes on, bound to the console session
	EmailCodeConfirm = "confirm" // entering the password again for a sensitive action, bound to the console session
)

const (
	// EmailCodeTTL is how long an email code works.
	EmailCodeTTL = 10 * time.Minute
	// EmailCodeEvery is the least time between two codes for one binding.
	EmailCodeEvery = 30 * time.Second
	// MaxEmailCodes is how many codes a sign-in takes, or a console session in EmailCodeWindow.
	MaxEmailCodes = 5
	// EmailCodeWindow is the window the limits count codes in.
	EmailCodeWindow = 10 * time.Minute
	// maxEmailCodesPerUser is how many codes one account is sent in EmailCodeWindow.
	maxEmailCodesPerUser = 10
	// emailCodeAttempts is how many wrong codes a binding takes before its code stops working.
	emailCodeAttempts = 5
	// EmailCodeDigits is how long a code is.
	EmailCodeDigits = 6
)

var bucketEmailCodes = []byte("email_codes")

// EmailCode is what is kept of the codes sent for one binding: the latest code's hash (none once used,
// or after too many wrong ones), when it expires, and how many codes went and when, for the limits.
type EmailCode struct {
	Key      string    `json:"key"` // purpose:bound
	User     string    `json:"user"`
	Purpose  string    `json:"purpose"`
	Hash     string    `json:"hash,omitempty"`
	Sent     int       `json:"sent"`
	First    time.Time `json:"first"` // when the first code counted went
	Last     time.Time `json:"last"`
	Expires  time.Time `json:"expires"`
	Attempts int       `json:"attempts,omitempty"`
}

// NextAt is when another code may be sent for the binding.
func (c EmailCode) NextAt() time.Time { return c.Last.Add(EmailCodeEvery) }

// Email code errors.
var (
	// ErrEmailCodesOff means the account does not sign in with email codes.
	ErrEmailCodesOff = errors.New("email codes are not turned on for this account")
	// ErrEmailCodesOn means email codes are on already.
	ErrEmailCodesOn = errors.New("email codes are on already")
	// ErrEmailUnconfirmed means the account has no confirmed address for codes to go to.
	ErrEmailUnconfirmed = errors.New("email codes need a confirmed email address: add yours on My account and open the link Beacon sends there")
	// ErrEmailCodeTooSoon means a code went for the binding less than EmailCodeEvery ago.
	ErrEmailCodeTooSoon = errors.New("a code was sent less than 30 seconds ago; wait for it")
	// ErrEmailCodeLimit means as many codes went as the limits allow.
	ErrEmailCodeLimit = errors.New("as many codes were sent as Beacon sends: for a sign-in, sign in again with your password; otherwise wait ten minutes")
	// ErrEmailCodeExpired means no code works for the binding: none was sent, or it expired, was used or
	// took too many wrong tries.
	ErrEmailCodeExpired = errors.New("the code has expired or was used; ask for a new one")
	// ErrBadEmailCode means an email code is wrong. It is an ErrBadCode.
	ErrBadEmailCode error = codeError{msg: "the code is wrong; enter the latest code Beacon sent to your email address", is: ErrBadCode}
	// ErrEmailCodesNeedAddress means the address cannot be removed while email codes are on.
	ErrEmailCodesNeedAddress = errors.New("email codes are on, so the address stays: change it to another, or turn email codes off first")
)

// codeError is an error of its own words that is also another.
type codeError struct {
	msg string
	is  error
}

func (e codeError) Error() string        { return e.msg }
func (e codeError) Is(target error) bool { return target == e.is }

// EmailCodesOn reports whether the account may sign in with email codes.
func (a Account) EmailCodesOn() bool { return !a.EmailCodes.IsZero() }

func emailCodeKey(purpose, bound string) string { return purpose + ":" + bound }

// hashEmailCode is what is kept of a code: its SHA-256 with its binding, the account and the address it
// went to.
func hashEmailCode(key, username, email, code string) string {
	sum := sha256.Sum256([]byte("email-code:" + key + ":" + username + ":" + strings.ToLower(email) + ":" + code))
	return hex.EncodeToString(sum[:])
}

// cleanEmailCode puts a code as a person types it in its usual form: digits only.
func cleanEmailCode(code string) string {
	return strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(strings.TrimSpace(code))
}

// LooksLikeEmailCode reports whether code has the form of an email code: six digits, spaces apart.
func LooksLikeEmailCode(code string) bool {
	c := cleanEmailCode(code)
	return len(c) == EmailCodeDigits && strings.Trim(c, "0123456789") == ""
}

func newEmailCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// NewEmailCode makes a code for username, for purpose and bound to bound (the hash of the sign-in's
// challenge or of the console session), to be sent to email, and returns it: it is not kept, only its
// hash. It replaces the binding's code before. ErrEmailCodeTooSoon within EmailCodeEvery of the last
// (the EmailCode returned says when the next may go), ErrEmailCodeLimit past the limits.
func (s *Store) NewEmailCode(username, purpose, bound, email string) (string, EmailCode, error) {
	code, err := newEmailCode()
	if err != nil {
		return "", EmailCode{}, err
	}
	key := emailCodeKey(purpose, bound)
	now := s.now().UTC()
	var out EmailCode
	err = s.db.Update(func(tx kv.Tx) error {
		var old [][]byte
		var cur EmailCode
		found, recent := false, 0
		tx.Range(bucketEmailCodes, kv.Range{}, func(k, v []byte) bool {
			var x EmailCode
			if json.Unmarshal(v, &x) != nil || now.After(x.Expires) && now.Sub(x.First) >= EmailCodeWindow {
				old = append(old, append([]byte(nil), k...))
				return true
			}
			if x.Key == key {
				cur, found = x, true
			}
			if x.User == username && now.Sub(x.First) < EmailCodeWindow {
				recent += x.Sent
			}
			return true
		})
		for _, k := range old {
			if err := tx.Delete(bucketEmailCodes, k); err != nil {
				return err
			}
		}
		if found && cur.User != username {
			found = false // another account's binding: never shared
			cur = EmailCode{}
		}
		if !found || purpose != EmailCodeSignIn && now.Sub(cur.First) >= EmailCodeWindow {
			cur = EmailCode{Key: key, User: username, Purpose: purpose, First: now}
		}
		switch {
		case cur.Sent >= MaxEmailCodes || recent >= maxEmailCodesPerUser:
			out = cur
			return ErrEmailCodeLimit
		case cur.Sent > 0 && now.Before(cur.NextAt()):
			out = cur
			return ErrEmailCodeTooSoon
		}
		cur.Hash = hashEmailCode(key, username, email, code)
		cur.Sent++
		cur.Last, cur.Expires, cur.Attempts = now, now.Add(EmailCodeTTL), 0
		v, err := json.Marshal(cur)
		if err != nil {
			return err
		}
		out = cur
		return tx.Put(bucketEmailCodes, []byte(key), v)
	})
	if err != nil {
		return "", out, err
	}
	return code, out, nil
}

// PendingEmailCode reports whether a code for username works for the binding now.
func (s *Store) PendingEmailCode(username, purpose, bound string) bool {
	pending := false
	_ = s.db.View(func(tx kv.Tx) error {
		c, ok := getEmailCode(tx, []byte(emailCodeKey(purpose, bound)))
		pending = ok && c.User == username && c.Hash != "" && s.now().Before(c.Expires)
		return nil
	})
	return pending
}

// getEmailCode reads a binding's codes in tx.
func getEmailCode(tx kv.Tx, key []byte) (EmailCode, bool) {
	var c EmailCode
	v := tx.Get(bucketEmailCodes, key)
	return c, v != nil && json.Unmarshal(v, &c) == nil
}

// CheckEmailCode checks code against the binding's latest, sent to email, and uses it up when it is
// right. ErrEmailCodeExpired when none works (none sent, expired, used, or too many wrong tries),
// ErrBadEmailCode when it is wrong: after emailCodeAttempts wrong ones, the code stops working.
func (s *Store) CheckEmailCode(username, purpose, bound, email, code string) error {
	key := []byte(emailCodeKey(purpose, bound))
	code = cleanEmailCode(code)
	var result error
	err := s.db.Update(func(tx kv.Tx) error {
		c, ok := getEmailCode(tx, key)
		if !ok || c.User != username || c.Hash == "" || !s.now().Before(c.Expires) {
			result = ErrEmailCodeExpired
			return nil
		}
		if subtle.ConstantTimeCompare([]byte(c.Hash), []byte(hashEmailCode(string(key), username, email, code))) == 1 {
			c.Hash = ""
		} else {
			result = ErrBadEmailCode
			if c.Attempts++; c.Attempts >= emailCodeAttempts {
				c.Hash = ""
			}
		}
		b, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return tx.Put(bucketEmailCodes, key, b)
	})
	if err != nil {
		return err
	}
	return result
}

// EnableEmailCodes turns email codes on for the account, which must have a confirmed address
// (ErrEmailUnconfirmed); ErrEmailCodesOn when they are on. record gives the audit entries written with
// it, or nothing changes.
func (s *Store) EnableEmailCodes(username string, record Record[Account]) (Account, error) {
	var out Account
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAccount(tx, username)
		switch {
		case !ok:
			return ErrNotFound
		case a.Disabled:
			return ErrDisabled
		case a.EmailCodesOn():
			return ErrEmailCodesOn
		case a.Email == "" || a.EmailVerified.IsZero():
			return ErrEmailUnconfirmed
		}
		before := a
		a.EmailCodes = s.now().UTC()
		if err := putAccount(tx, a); err != nil {
			return err
		}
		out = a
		if record != nil {
			return s.appendRecords(raw, record(before, a))
		}
		return nil
	})
	return out, err
}

// DisableEmailCodes turns email codes off for the account; with keepSecondFactor (the owner requires
// two-factor sign-in), not when they are its last second factor (ErrSecondFactorRequired). The
// remembered devices go, as when the authenticator app is turned off. ErrEmailCodesOff when they were
// off. record gives the audit entries written with it, or nothing changes.
func (s *Store) DisableEmailCodes(username string, keepSecondFactor bool, record Record[Account]) (Account, error) {
	var out Account
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if !a.EmailCodesOn() {
			return ErrEmailCodesOff
		}
		before := a
		a.EmailCodes = time.Time{}
		if keepSecondFactor && !a.HasSecondFactor() {
			return ErrSecondFactorRequired
		}
		if err := putAccount(tx, a); err != nil {
			return err
		}
		if _, err := forgetRemembered(tx, username); err != nil {
			return err
		}
		out = a
		if record != nil {
			return s.appendRecords(raw, record(before, a))
		}
		return nil
	})
	return out, err
}

// ExtendChallenge keeps a sign-in's challenge open until at least until, so that it outlives the email
// code sent for it; a challenge that ended stays ended.
func (s *Store) ExtendChallenge(id string, until time.Time) {
	_ = s.db.Update(func(tx kv.Tx) error {
		key := []byte(hashChallenge(id))
		var c SignInChallenge
		v := tx.Get(bucketChallenges, key)
		if open := v != nil && json.Unmarshal(v, &c) == nil && s.now().Before(c.Expires); !open || !until.After(c.Expires) {
			return nil
		}
		c.Expires = until.UTC()
		b, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return tx.Put(bucketChallenges, key, b)
	})
}
