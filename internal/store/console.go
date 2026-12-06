package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// The console's sign-ins: a person signs in to the console (package web) with their username and
// password, or pastes a Beacon token, and gets a session bound to that account or that token, kept
// here. Only the SHA-256 of a session's id is stored, as for tokens, so that the database alone opens no
// session. The bucket is made with the first sign-in.

var bucketConsole = []byte("console_sessions")

// ConsoleSession is one sign-in to the console. User names the account it is bound to: what it may do
// is what the account's role allows, read afresh each time, and disabling the account ends it. (Sessions
// of earlier releases bound to a token have no User, and end when next used.) CSRF is the secret every form of the session carries. Address, UserAgent and Method
// say where it signed in from and how; LastSeen when it was last used (to the minute); Confirmed when the
// person last entered their password again for a sensitive action (ConfirmConsoleSession). Kind is empty
// for a console sign-in, or SessionExtension for a browser extension's device credential (devices.go),
// with the Name the extension gave and the hash of the authorisation Code it was issued for.
type ConsoleSession struct {
	Hash      string    `json:"hash"`
	User      string    `json:"user,omitempty"`
	Kind      string    `json:"kind,omitempty"`
	Name      string    `json:"name,omitempty"`
	Code      string    `json:"code,omitempty"`
	Created   time.Time `json:"created"`
	Expires   time.Time `json:"expires"`
	CSRF      string    `json:"csrf"`
	Address   string    `json:"address,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	Method    string    `json:"method,omitempty"`
	LastSeen  time.Time `json:"last_seen,omitzero"`
	Confirmed time.Time `json:"confirmed,omitzero"`

	// The vault's lock in this session (vaultlock.go): VaultKey is the SHA-256 of the browser's own
	// unlock cookie, VaultSeen when the person unlocked the vault or was last active in it, and VaultUntil
	// when it locks unless they are active again. All empty: locked.
	VaultKey   string    `json:"vault_key,omitempty"`
	VaultSeen  time.Time `json:"vault_seen,omitzero"`
	VaultUntil time.Time `json:"vault_until,omitzero"`

	// A connection token's (Kind SessionConnect, connect_tokens.go): Target is what it signs in to, its
	// Name the SSH user name; Uses how many sign-ins it allows, Used how many it has made, and FirstUse
	// the time by which the first must come.
	Target   *ConnectTarget `json:"target,omitempty"`
	Uses     int            `json:"uses,omitempty"`
	Used     int            `json:"used,omitempty"`
	FirstUse time.Time      `json:"first_use,omitzero"`
}

// ID names a session without its secret: the start of its hash, for listing and ending it.
func (c ConsoleSession) ID() string {
	if len(c.Hash) < 16 {
		return c.Hash
	}
	return c.Hash[:16]
}

// ConfirmedWithin reports whether the person entered their password again within d of now.
func (c ConsoleSession) ConfirmedWithin(now time.Time, d time.Duration) bool {
	return !c.Confirmed.IsZero() && now.Sub(c.Confirmed) < d
}

// SessionInfo is where and how a sign-in came: the client's address, its user agent, the method.
type SessionInfo struct {
	Address, UserAgent, Method string
}

// ErrNoSession means the console session is unknown or has ended.
var ErrNoSession = errors.New("no such console session")

// randomID is n random bytes in base64url without padding.
func randomID(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashSession(id string) string {
	sum := sha256.Sum256([]byte("console:" + id))
	return hex.EncodeToString(sum[:])
}

// CreateAccountSession signs the account in to the console for ttl. A sign-in counts as a confirmation
// of the password (ConfirmedWithin) from its start.
func (s *Store) CreateAccountSession(a Account, ttl time.Duration, info SessionInfo) (string, ConsoleSession, error) {
	return s.createConsoleSession(ConsoleSession{User: a.Username, Address: info.Address, UserAgent: clip(info.UserAgent, 256),
		Method: info.Method, Confirmed: s.now().UTC()}, ttl)
}

func (s *Store) createConsoleSession(cs ConsoleSession, ttl time.Duration) (string, ConsoleSession, error) {
	id, err := randomID(32)
	if err != nil {
		return "", ConsoleSession{}, err
	}
	csrf, err := randomID(32)
	if err != nil {
		return "", ConsoleSession{}, err
	}
	now := s.now().UTC()
	cs.Hash, cs.Created, cs.Expires, cs.CSRF, cs.LastSeen = hashSession(id), now, now.Add(ttl), csrf, now
	b, err := json.Marshal(cs)
	if err != nil {
		return "", ConsoleSession{}, err
	}
	err = s.db.Update(func(tx kv.Tx) error {
		if err := deleteConsole(tx, func(x ConsoleSession) bool { return !now.Before(x.Expires) }); err != nil {
			return err
		}
		return tx.Put(bucketConsole, []byte(cs.Hash), b)
	})
	if err != nil {
		return "", ConsoleSession{}, err
	}
	return id, cs, nil
}

// ConsoleSessionByID returns the console session whose id this is, if it has not ended. Whether its
// account may still act is the caller's to check. A device credential is never a console session, even
// when its secret comes as the cookie.
func (s *Store) ConsoleSessionByID(id string) (ConsoleSession, error) {
	if id == "" {
		return ConsoleSession{}, ErrNoSession
	}
	var cs ConsoleSession
	found := false
	_ = s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketConsole, []byte(hashSession(id))); v != nil {
			found = json.Unmarshal(v, &cs) == nil
		}
		return nil
	})
	if !found || cs.Kind != "" || !s.now().Before(cs.Expires) {
		return ConsoleSession{}, ErrNoSession
	}
	return cs, nil
}

// touchEvery is how often a session's LastSeen is written: once a minute at most.
const touchEvery = time.Minute

// TouchConsoleSession notes that the session whose id this is was used now, at most once a minute.
func (s *Store) TouchConsoleSession(cs ConsoleSession) {
	now := s.now().UTC()
	if now.Sub(cs.LastSeen) < touchEvery {
		return
	}
	s.changeSession(cs.Hash, func(x *ConsoleSession) { x.LastSeen = now })
}

// ConfirmConsoleSession notes that the person of the session whose id this is entered their password
// (and code) again now, for sensitive actions that ask for a recent sign-in.
func (s *Store) ConfirmConsoleSession(id string) (ConsoleSession, error) {
	var out ConsoleSession
	ok := s.changeSession(hashSession(id), func(x *ConsoleSession) { x.Confirmed = s.now().UTC(); out = *x })
	if !ok {
		return ConsoleSession{}, ErrNoSession
	}
	return out, nil
}

// changeSession changes the stored session with this hash, if it is there.
func (s *Store) changeSession(hash string, change func(*ConsoleSession)) bool {
	found := false
	_ = s.db.Update(func(tx kv.Tx) error {
		v := tx.Get(bucketConsole, []byte(hash))
		var x ConsoleSession
		if v == nil {
			return nil
		}
		if err := json.Unmarshal(v, &x); err != nil {
			return err
		}
		change(&x)
		found = true
		b, err := json.Marshal(x)
		if err != nil {
			return err
		}
		return tx.Put(bucketConsole, []byte(hash), b)
	})
	return found
}

// AccountSessions lists the account's console sessions that have not ended, the newest first.
func (s *Store) AccountSessions(username string) []ConsoleSession {
	var out []ConsoleSession
	now := s.now()
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketConsole, kv.Range{}, func(_, v []byte) bool {
			var x ConsoleSession
			if json.Unmarshal(v, &x) == nil && x.User == username && now.Before(x.Expires) {
				out = append(out, x)
			}
			return true
		})
		return nil
	})
	slices.SortFunc(out, func(a, b ConsoleSession) int { return b.Created.Compare(a.Created) })
	return out
}

// EndAccountSession ends one of the account's sessions, by its ID (ConsoleSession.ID).
func (s *Store) EndAccountSession(username, id string) error {
	n := 0
	if len(id) == 16 {
		n = s.deleteSessions(func(x ConsoleSession) bool { return x.User == username && x.ID() == id })
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteConsoleSession ends the session whose id this is; an unknown one is no error.
func (s *Store) DeleteConsoleSession(id string) error {
	return s.db.Update(func(tx kv.Tx) error {
		return tx.Delete(bucketConsole, []byte(hashSession(id)))
	})
}

// DeleteAccountSessions ends every session of the account but the one whose id is keep ("" ends them
// all), and reports how many there were.
func (s *Store) DeleteAccountSessions(username, keep string) int {
	kept := ""
	if keep != "" {
		kept = hashSession(keep)
	}
	return s.deleteSessions(func(x ConsoleSession) bool { return x.User == username && x.Hash != kept })
}

func (s *Store) deleteSessions(match func(ConsoleSession) bool) int {
	n := 0
	_ = s.db.Update(func(tx kv.Tx) error {
		return deleteConsole(tx, func(x ConsoleSession) bool {
			if match(x) {
				n++
				return true
			}
			return false
		})
	})
	return n
}

// deleteConsole removes the sessions for which drop returns true.
func deleteConsole(tx kv.Tx, drop func(ConsoleSession) bool) error {
	var keys [][]byte
	tx.Range(bucketConsole, kv.Range{}, func(k, v []byte) bool {
		var x ConsoleSession
		if json.Unmarshal(v, &x) != nil || drop(x) {
			keys = append(keys, append([]byte(nil), k...))
		}
		return true
	})
	for _, k := range keys {
		if err := tx.Delete(bucketConsole, k); err != nil {
			return err
		}
	}
	return nil
}

// EachSession calls fn with the records of SSH sessions, the newest first, until fn returns false; the
// console's lists walk them this way rather than loading them all.
func (s *Store) EachSession(fn func(SessionRecord) bool) {
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketSessions, kv.Range{Reverse: true}, func(_, v []byte) bool {
			var r SessionRecord
			if json.Unmarshal(v, &r) != nil {
				return true
			}
			return fn(r)
		})
		return nil
	})
}

// SessionOf is the console session the principal came with (Principal.InConsoleSession), or its device
// credential (AuthenticateDevice), if it is a person's and has not ended.
func (s *Store) SessionOf(p Principal) (ConsoleSession, bool) {
	var cs ConsoleSession
	found := false
	_ = s.db.View(func(tx kv.Tx) error {
		cs, found = sessionIn(tx, p, s.now())
		return nil
	})
	return cs, found
}

// sessionIn is the live session p came with, read in tx: its console session, or its device credential.
func sessionIn(tx kv.Tx, p Principal, now time.Time) (ConsoleSession, bool) {
	kind := ""
	switch p.proof.kind {
	case proofConsole:
	case proofDevice:
		kind = SessionExtension
	default:
		return ConsoleSession{}, false
	}
	var cs ConsoleSession
	if !p.Person() || !decodeKey(tx, bucketConsole, []byte(p.proof.hash), &cs) || cs.Kind != kind || cs.User != p.User || !now.Before(cs.Expires) {
		return ConsoleSession{}, false
	}
	return cs, true
}

// RecentSignIn reports whether the person signed in to the console session they came with (or connected
// the device credential they came with), or entered their password again in it (ConfirmConsoleSession),
// within d. Any other bearer credential never is recent.
func (s *Store) RecentSignIn(p Principal, d time.Duration) bool {
	cs, ok := s.SessionOf(p)
	return ok && cs.ConfirmedWithin(s.now(), d)
}
