package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Tokens that renew themselves: a token's holder asks for a new secret before the old one expires, so
// that nobody hands out long-lived tokens by hand. The token keeps its name, scopes, subject, machines,
// SSH keys and history; only the secret and the expiry change, and the old secret keeps working for a
// grace period, long enough for a client to swap its token file. Tokens of enrolled machines are not
// renewed this way: `enroll -rotate` replaces them.

const (
	// RenewGrace is how long the secret a renewal replaced keeps working.
	RenewGrace = 10 * time.Minute
	// RenewEvery is the least time between two renewals of one token.
	RenewEvery = 24 * time.Hour
)

var (
	// ErrTooSoon means the token was renewed less than RenewEvery ago.
	ErrTooSoon = errors.New("the token was renewed less than 24 hours ago")
	// ErrNotRenewable means the token is an enrolled machine's, replaced with enroll -rotate.
	ErrNotRenewable = errors.New("the token is an enrolled machine's and cannot renew itself; beacon enroll -rotate replaces it")
)

// RotatedScopes are the scopes of enrolled machines' tokens (beacon enroll probe|host|heartbeat),
// which are replaced with enroll -rotate rather than renewed by their holder.
var RotatedScopes = []string{"probe:write", "host:write", "heartbeat:write"}

// NoEnd is the lifetime of a token that time does not end, which whoever gives it chooses: never, as `token
// create -expires` takes it. Such a token's Expires is the zero time, unless what it goes with ends: its agent, or
// the OAuth sign-in it was issued through. It is negative, so that a record without a lifetime is never taken for one.
const NoEnd time.Duration = -1

// MaxTokenTTL is the longest a token lasts that has an end.
const MaxTokenTTL = 2 * 366 * 24 * time.Hour

func checkTTL(ttl time.Duration) error {
	if ttl != NoEnd && (ttl < time.Hour || ttl > MaxTokenTTL) {
		return errors.New("a token must expire between 1 hour and 2 years from now")
	}
	return nil
}

// Endless reports whether time does not end the token.
func (t Token) Endless() bool { return t.Lifetime == NoEnd && t.Expires.IsZero() }

// Expired reports whether the token has expired at now.
func (t Token) Expired(now time.Time) bool { return !t.Endless() && !now.Before(t.Expires) }

// lasts is when a token with its lifetime expires that is given, or renewed, at now: the zero time for NoEnd.
func (t Token) lasts(now time.Time) time.Time {
	if t.Lifetime == NoEnd {
		return time.Time{}
	}
	return now.Add(t.Lifetime)
}

// FormatTTL writes a lifetime the way `token create -expires` takes it (ctl.ParseTTL): never for NoEnd, whole
// days as 365d, anything else in Go's form (12h0m0s).
func FormatTTL(d time.Duration) string {
	if d == NoEnd {
		return "never"
	}
	if d > 0 && d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", int64(d/(24*time.Hour)))
	}
	return d.String()
}

// Renewable reports whether the token may renew itself: it is not an enrolled machine's.
func (t Token) Renewable() bool {
	return !slices.ContainsFunc(t.Scopes, func(s string) bool { return slices.Contains(RotatedScopes, s) })
}

// RenewableAt is when the token may next renew itself: now if it never was, else RenewEvery after the
// last renewal.
func (t Token) RenewableAt() time.Time {
	if t.Renewed.IsZero() {
		return t.Created
	}
	return t.Renewed.Add(RenewEvery)
}

// RenewToken gives the token called name a new secret, expiring its Lifetime from now (never with NoEnd), and returns the
// secret, which is not stored and cannot be shown again. The old secret stays valid for RenewGrace.
// The token is read from the database inside the write, so a revoke that landed on another instance
// of a pair is not written back from a stale cache.
func (s *Store) RenewToken(name string) (string, Token, error) {
	return s.renewToken(name, nil)
}

func (s *Store) renewToken(name string, record func(Token) []AuditEntry) (string, Token, error) {
	secret, err := newSecret(TokenPrefix)
	if err != nil {
		return "", Token{}, err
	}
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	var t Token
	var old, before string
	var beforeUntil time.Time
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		before, beforeUntil = "", time.Time{}
		v := tx.Get(bucketTokens, []byte(name))
		if v == nil {
			return ErrNotFound
		}
		if err := json.Unmarshal(v, &t); err != nil {
			return err
		}
		if t.Lifetime == 0 {
			t.Lifetime = t.Expires.Sub(t.Created)
		}
		if !t.Renewable() {
			return ErrNotRenewable
		}
		now := s.now().UTC()
		if !t.Renewed.IsZero() && now.Before(t.Renewed.Add(RenewEvery)) {
			return fmt.Errorf("%w; it may renew again at %s", ErrTooSoon, t.Renewed.Add(RenewEvery).Format(time.RFC3339))
		}
		if t.Lifetime <= 0 && t.Lifetime != NoEnd {
			t.Lifetime = t.Expires.Sub(t.Created)
		}
		// the secret the last renewal replaced stops counting as issued RetiredFor after it stopped
		// working; the one replaced now does so RetiredFor after OldUntil (retired.go)
		if t.OldHash != "" && now.Before(t.OldUntil.Add(RetiredFor)) {
			if err := retire(tx, now, t.OldUntil.Add(RetiredFor), t.OldHash); err != nil {
				return err
			}
			before, beforeUntil = t.OldHash, t.OldUntil.Add(RetiredFor)
		}
		old = t.Hash
		t.OldHash, t.OldUntil = old, now.Add(RenewGrace)
		t.Hash, t.Expires, t.Renewed = hashToken(secret), t.lasts(now), now
		if t.Agent != "" {
			a, _ := getAgent(tx, t.Agent)
			t.Expires = earlier(t.Expires, a.Ends)
		}
		if err := t.withinSignIn(tx, now); err != nil {
			return err
		}
		b, err := json.Marshal(t)
		if err != nil {
			return err
		}
		if t.Agent == "" {
			t.MachineAccess = directAccess(tx, "token:"+t.Name) // for the cache; its rule holds it
		}
		if err := tx.Put(bucketTokens, []byte(name), b); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(t))
		}
		return nil
	})
	if err != nil {
		return "", Token{}, err
	}
	s.mu.Lock()
	delete(s.tokens, old)
	s.tokens[t.Hash] = t
	s.mu.Unlock()
	if before != "" {
		s.noteRetired(beforeUntil, before)
	}
	return secret, t, nil
}

// byOldHash finds the token whose last renewal replaced the secret with this hash, while its grace
// period lasts. The caller holds s.mu. Only a miss on the current hashes comes here, so the walk over
// the few tokens costs nothing in the common case.
func (s *Store) byOldHash(h string) (Token, bool) {
	now := s.now()
	for _, t := range s.tokens {
		if t.OldHash == h && now.Before(t.OldUntil) {
			return t, true
		}
	}
	return Token{}, false
}

// ErrBeyondSignIn refuses to let a token last longer through an OAuth sign-in it was not issued through: what a
// sign-in gives ends with it (minted.go), and this token would not.
var ErrBeyondSignIn = errors.New("a sign-in through OAuth lets no token last longer that was not issued through it, since what it gives ends with it")

// SetTokenLifetimeRecorded gives the agent's token called name the lifetime ttl, from now, writing what record gives
// in the same transaction, if check allows it for the agent as it is then. The token keeps its secret; like a new one
// it ends with its agent and with the OAuth sign-in it was issued through, at the latest. One that has expired stays
// so. cred is the credential of who changes it (Principal.Cred), see ErrBeyondSignIn.
func (s *Store) SetTokenLifetimeRecorded(name string, ttl time.Duration, cred string, check func(Agent) error, record Record[Token]) (Token, error) {
	if err := checkTTL(ttl); err != nil {
		return Token{}, err
	}
	return s.changeToken(name, func(tx kv.Tx, t *Token) error {
		a, ok := getAgent(tx, t.Agent)
		if t.Agent == "" || !ok {
			return fmt.Errorf("token %s is no agent's", name)
		}
		if check != nil {
			if err := check(a); err != nil {
				return err
			}
		}
		now, was := s.now().UTC(), *t
		if t.Expired(now) || a.Ended(now) {
			return fmt.Errorf("token %s has expired; make another", name)
		}
		t.Lifetime = ttl
		t.Expires = earlier(t.lasts(now), a.Ends)
		if err := t.withinSignIn(tx, now); err != nil {
			return err
		}
		longer := !was.Endless() && (t.Endless() || t.Expires.After(was.Expires))
		if via := grantOf(tx, cred); longer && via != "" && via != t.Via {
			return ErrBeyondSignIn
		}
		return nil
	}, record)
}
