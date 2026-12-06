package store

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// A connection token lets a person use their own SSH client (ssh, sftp, scp, rsync, or any program
// that speaks SSH) through the SSH channel without registering a key: its secret is the password for
// one target, a machine as one of its accounts, given as the SSH user ACCOUNT@MACHINE, and for nothing
// else. It is issued to a person, in a console session with a recent sign-in, and kept beside the
// console sessions (bucketConsole, Kind SessionConnect), so that it is listed with them and ends with
// them (a new password, a reset, signing out everywhere, disabling or removing the account). Only the
// SHA-256 of its secret is stored, as for a session id.
//
// It signs in at most Uses times, the first within ConnectFirstUse of being made, and lasts until it
// expires: then what it opened closes (CredentialLive, connect:ID). The channel checks the person's
// access rules at each sign-in and while what it opened stays open, as for a key.

// ConnectPrefix starts a connection token's secret.
const ConnectPrefix = "lbc_"

// SessionConnect is the Kind of a connection token.
const SessionConnect = "connection_token"

// MethodConnect is how a sign-in with a connection token is named in the sign-in log.
const MethodConnect = "connection_token"

// ConnectFirstUse is how soon after it is made a connection token must sign in for the first time; one
// not used by then lapses, so that a token copied and forgotten does not lie about.
const ConnectFirstUse = 5 * time.Minute

// ConnectMachine is the kind of target a connection token signs in to now: a machine, as one of its
// accounts. Other kinds (a database reached through the channel) may follow.
const ConnectMachine = "machine"

// ConnectTarget is what a connection token signs in to.
type ConnectTarget struct {
	Kind    string `json:"kind"`
	Machine string `json:"machine"`
	Account string `json:"account"`
}

// User is the SSH user name the token signs in as: ACCOUNT@MACHINE, as the channel takes it.
func (t ConnectTarget) User() string { return t.Account + "@" + t.Machine }

// Why a connection token did not sign in, for the sign-in log; the client is told none of it.
const (
	ConnectUnknown   = "no such connection token"
	ConnectOtherUser = "a connection token for another user name"
	ConnectEnded     = "the connection token ended"
	ConnectUnused    = "the connection token was not used within 5 minutes"
	ConnectUsedUp    = "the connection token has made all its sign-ins"
	ConnectDisabled  = "the account is disabled"
	ConnectNoSSH     = "the person may not use the SSH channel now"
)

// IsConnectSecret reports whether secret has the form of a connection token's.
func IsConnectSecret(secret string) bool { return strings.HasPrefix(secret, ConnectPrefix) }

// CreateConnectToken issues the account a connection token for target, which lasts life and signs in at
// most uses times, and returns its secret, which is not stored and cannot be shown again. record gives
// the audit entries written with it, in the same transaction: no token without its record.
func (s *Store) CreateConnectToken(a Account, target ConnectTarget, life time.Duration, uses int, info SessionInfo,
	record func(ConsoleSession) []AuditEntry) (string, ConsoleSession, error) {
	if a.Disabled {
		return "", ConsoleSession{}, ErrDisabled
	}
	id, err := randomID(24)
	if err != nil {
		return "", ConsoleSession{}, err
	}
	secret := ConnectPrefix + id
	now := s.now().UTC()
	t := target
	cs := ConsoleSession{Hash: hashSession(secret), User: a.Username, Kind: SessionConnect, Name: target.User(), Target: &t,
		Created: now, Expires: now.Add(life), FirstUse: now.Add(min(ConnectFirstUse, life)), Uses: uses,
		Address: info.Address, UserAgent: clip(info.UserAgent, 256), Method: info.Method}
	b, err := json.Marshal(cs)
	if err != nil {
		return "", ConsoleSession{}, err
	}
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		cur, ok := getAccount(tx, a.Username)
		if !ok || cur.Disabled {
			return ErrDisabled
		}
		if err := deleteConsole(tx, func(x ConsoleSession) bool { return !now.Before(x.Expires) }); err != nil {
			return err
		}
		if err := tx.Put(bucketConsole, []byte(cs.Hash), b); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(cs))
		}
		return nil
	})
	if err != nil {
		return "", ConsoleSession{}, err
	}
	return secret, cs, nil
}

// UseConnectToken signs in with a connection token's secret as the SSH user user, counting the sign-in.
// It answers the person it was issued to, as their role and rules allow now, and the token after this
// sign-in. Refused, it answers why (ConnectUnknown and the rest), with the token when the secret is one,
// so that the sign-in log can name its owner; nothing is counted then.
func (s *Store) UseConnectToken(secret, user string) (Principal, ConsoleSession, string) {
	if !IsConnectSecret(secret) {
		return Principal{}, ConsoleSession{}, ConnectUnknown
	}
	hash := hashSession(secret)
	now := s.now()
	var cs ConsoleSession
	known := func(tx kv.Tx) bool {
		cs = ConsoleSession{}
		if !decodeKey(tx, bucketConsole, []byte(hash), &cs) || cs.Kind != SessionConnect || cs.Hash != hash || cs.Target == nil {
			cs = ConsoleSession{}
			return false
		}
		return true
	}
	found := false
	_ = s.db.View(func(tx kv.Tx) error { // a secret nobody holds takes no write
		found = known(tx)
		return nil
	})
	if !found {
		return Principal{}, ConsoleSession{}, ConnectUnknown
	}
	var p Principal
	refused := ConnectUnknown
	err := s.db.Update(func(tx kv.Tx) error {
		if !known(tx) { // revoked meanwhile
			return nil
		}
		a, enabled := getAccount(tx, cs.User)
		enabled = enabled && !a.Disabled
		switch {
		case cs.Target.User() != user:
			refused = ConnectOtherUser
		case !now.Before(cs.Expires):
			refused = ConnectEnded
		case cs.Used == 0 && !now.Before(cs.FirstUse):
			refused = ConnectUnused
		case cs.Used >= cs.Uses:
			refused = ConnectUsedUp
		case !enabled:
			refused = ConnectDisabled
		default:
			if p = personPrincipal(tx, a, now); !p.Has("machines:ssh") {
				refused = ConnectNoSSH
				break
			}
			refused = ""
			cs.Used++
			cs.LastSeen = now.UTC()
			b, err := json.Marshal(cs)
			if err != nil {
				return err
			}
			if err := tx.Put(bucketConsole, []byte(hash), b); err != nil {
				return err
			}
			p.Expires = cs.Expires
		}
		return nil
	})
	switch {
	case err != nil || refused == ConnectUnknown:
		return Principal{}, ConsoleSession{}, ConnectUnknown
	case refused != "":
		return Principal{}, cs, refused
	}
	return p, cs, ""
}

// ConnectTokens lists the account's connection tokens that have not ended, the newest first.
func (s *Store) ConnectTokens(username string) []ConsoleSession {
	var out []ConsoleSession
	now := s.now()
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketConsole, kv.Range{}, func(_, v []byte) bool {
			var x ConsoleSession
			if json.Unmarshal(v, &x) == nil && x.Kind == SessionConnect && x.User == username && now.Before(x.Expires) {
				out = append(out, x)
			}
			return true
		})
		return nil
	})
	slices.SortFunc(out, func(a, b ConsoleSession) int { return b.Created.Compare(a.Created) })
	return out
}

// RevokeConnectToken ends one of the account's connection tokens, by its ID (ConsoleSession.ID), and
// answers it as it was.
func (s *Store) RevokeConnectToken(username, id string) (ConsoleSession, error) {
	var gone ConsoleSession
	n := 0
	if len(id) == 16 {
		n = s.deleteSessions(func(x ConsoleSession) bool {
			if x.Kind == SessionConnect && x.User == username && x.ID() == id {
				gone = x
				return true
			}
			return false
		})
	}
	if n == 0 {
		return ConsoleSession{}, ErrNotFound
	}
	return gone, nil
}

// connectTokenLive reports whether the person's connection token with this ID (ConsoleSession.ID) still
// holds what it opened: it has not ended or been revoked, and the account is enabled. How many sign-ins
// it has left does not matter here.
func (s *Store) connectTokenLive(user, id string) bool {
	if len(id) != 16 {
		return false
	}
	now := s.now()
	live := false
	_ = s.db.View(func(tx kv.Tx) error {
		found := false
		tx.Range(bucketConsole, kv.Range{Prefix: []byte(id)}, func(_, v []byte) bool {
			var x ConsoleSession
			found = json.Unmarshal(v, &x) == nil && x.Kind == SessionConnect && x.User == user && x.ID() == id && now.Before(x.Expires)
			return !found
		})
		if found { // read after the walk: PostgreSQL reads nothing inside a range it is still walking
			a, ok := getAccount(tx, user)
			live = ok && !a.Disabled
		}
		return nil
	})
	return live
}
