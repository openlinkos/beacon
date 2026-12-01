package store

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// A person's browser extension holds a device credential: a sign-in of its own, kept beside the console
// sessions (bucketConsole) with Kind SessionExtension, so that it is listed with them and ends with them
// (a new password, a reset, two-factor reset, signing out everywhere, disabling or removing the account).
// Only the SHA-256 of its secret is stored, as for a session id. It is presented as a bearer credential
// (DevicePrefix), never as the console's cookie (ConsoleSessionByID refuses it), and resolves only through
// AuthenticateDevice: to the person, with no scopes, for the vault's few routes the API lets it reach
// (package api). It lasts DeviceLifetime from its last use.

// DevicePrefix starts a browser extension's device credential.
const DevicePrefix = "lbd_"

// SessionExtension is the Kind of a browser extension's device credential.
const SessionExtension = "extension"

// DeviceLifetime is how long a device credential lasts after it was last used.
const DeviceLifetime = 30 * 24 * time.Hour

// SignInExtension is a sign-in log entry for connecting a browser extension; MethodApproval is how: the
// person approved it in a signed-in console session.
const (
	SignInExtension = "extension"
	MethodApproval  = "approval"
)

// IsDeviceSecret reports whether secret has the form of a device credential.
func IsDeviceSecret(secret string) bool { return strings.HasPrefix(secret, DevicePrefix) }

// Device reports whether the principal came with a browser extension's device credential.
func (p Principal) Device() bool { return p.proof.kind == proofDevice && p.Person() }

// CreateDeviceSession issues a device credential to the account for its browser extension called name,
// valid DeviceLifetime. code is the hash of the authorisation code it is issued for (RevokeDeviceCode).
// The approval in the console needed a recent sign-in, so the credential counts as signed in from now.
func (s *Store) CreateDeviceSession(a Account, name string, info SessionInfo, code string) (string, ConsoleSession, error) {
	if a.Disabled {
		return "", ConsoleSession{}, ErrDisabled
	}
	id, err := randomID(32)
	if err != nil {
		return "", ConsoleSession{}, err
	}
	secret := DevicePrefix + id
	now := s.now().UTC()
	cs := ConsoleSession{Hash: hashSession(secret), User: a.Username, Kind: SessionExtension, Name: clip(name, 64), Code: code,
		Created: now, Expires: now.Add(DeviceLifetime), Address: info.Address, UserAgent: clip(info.UserAgent, 256),
		Method: MethodApproval, LastSeen: now, Confirmed: now}
	b, err := json.Marshal(cs)
	if err != nil {
		return "", ConsoleSession{}, err
	}
	err = s.db.Update(func(tx kv.Tx) error {
		cur, ok := getAccount(tx, a.Username)
		if !ok || cur.Disabled {
			return ErrDisabled
		}
		if err := deleteConsole(tx, func(x ConsoleSession) bool { return !now.Before(x.Expires) }); err != nil {
			return err
		}
		return tx.Put(bucketConsole, []byte(cs.Hash), b)
	})
	if err != nil {
		return "", ConsoleSession{}, err
	}
	return secret, cs, nil
}

// AuthenticateDevice resolves a device credential: the person it was issued to, while their account is
// enabled and the credential has not ended. The principal has no scopes: what it reaches is the API's
// to say. Each use (at most once a minute) notes when it was last used and extends it to
// DeviceLifetime from now.
func (s *Store) AuthenticateDevice(secret string) (Principal, ConsoleSession, bool) {
	if !IsDeviceSecret(secret) {
		return Principal{}, ConsoleSession{}, false
	}
	hash := hashSession(secret)
	now := s.now()
	var cs ConsoleSession
	var p Principal
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		if !decodeKey(tx, bucketConsole, []byte(hash), &cs) || cs.Kind != SessionExtension || cs.Hash != hash || !now.Before(cs.Expires) {
			return nil
		}
		a, found := getAccount(tx, cs.User)
		if !found || a.Disabled {
			return nil
		}
		p = Principal{User: a.Username, Scopes: []string{}, Expires: cs.Expires, proof: credentialProof{kind: proofDevice, hash: hash}}
		ok = true
		return nil
	})
	if !ok {
		return Principal{}, ConsoleSession{}, false
	}
	if now.Sub(cs.LastSeen) >= touchEvery {
		at := now.UTC()
		s.changeSession(hash, func(x *ConsoleSession) {
			if x.Kind == SessionExtension && now.Before(x.Expires) {
				x.LastSeen, x.Expires = at, at.Add(DeviceLifetime)
				cs = *x
			}
		})
		p.Expires = cs.Expires
	}
	return p, cs, true
}

// DeviceOf is the device credential the principal came with, if it has not ended.
func (s *Store) DeviceOf(p Principal) (ConsoleSession, bool) {
	if !p.Device() {
		return ConsoleSession{}, false
	}
	return s.SessionOf(p)
}

// Devices lists the account's device credentials that have not ended, the newest first.
func (s *Store) Devices(username string) []ConsoleSession {
	return slices.DeleteFunc(s.AccountSessions(username), func(x ConsoleSession) bool { return x.Kind != SessionExtension })
}

// EndDevice ends one of the account's device credentials, by its ID (ConsoleSession.ID), and returns it.
func (s *Store) EndDevice(username, id string) (ConsoleSession, error) {
	var ended ConsoleSession
	n := 0
	if len(id) == 16 {
		n = s.deleteSessions(func(x ConsoleSession) bool {
			if x.User == username && x.Kind == SessionExtension && x.ID() == id {
				ended = x
				return true
			}
			return false
		})
	}
	if n == 0 {
		return ConsoleSession{}, ErrNotFound
	}
	return ended, nil
}

// EndOwnDevice ends the device credential the principal came with: an extension disconnecting itself.
func (s *Store) EndOwnDevice(p Principal) (ConsoleSession, error) {
	cs, ok := s.DeviceOf(p)
	if !ok {
		return ConsoleSession{}, ErrNotFound
	}
	if s.deleteSessions(func(x ConsoleSession) bool { return x.Hash == cs.Hash }) == 0 {
		return ConsoleSession{}, ErrNotFound
	}
	return cs, nil
}

// RevokeDeviceCode ends the device credential issued for the authorisation code whose hash is code: a
// code presented twice may have been stolen on the way, so what it bought goes too.
func (s *Store) RevokeDeviceCode(code string) (ConsoleSession, bool) {
	var ended ConsoleSession
	n := 0
	if code != "" {
		n = s.deleteSessions(func(x ConsoleSession) bool {
			if x.Kind == SessionExtension && x.Code == code {
				ended = x
				return true
			}
			return false
		})
	}
	return ended, n > 0
}

// issuedDevice reports whether secret is a device credential Beacon holds, live or not yet swept.
func (s *Store) issuedDevice(secret string) bool {
	found := false
	_ = s.db.View(func(tx kv.Tx) error {
		var cs ConsoleSession
		found = decodeKey(tx, bucketConsole, []byte(hashSession(secret)), &cs) && cs.Kind == SessionExtension
		return nil
	})
	return found
}
