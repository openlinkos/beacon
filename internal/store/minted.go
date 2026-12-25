package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// What an OAuth sign-in gives out. A person lets a client in for a time, with a preset and machines, and can
// end that sign-in. The tokens and SSH keys that whoever holds it makes meanwhile, for its own agent or for
// another one it administers, would otherwise outlast it: so each remembers the sign-in (Via, grant:ID), is
// deleted with it, never expires after it, and as a credential of the sign-in's own agent does no more than
// the consent allowed. What such a token makes in turn comes from the same sign-in.
//
// A token issued with a standalone token is not tied to it: replacing one's token by a new one, and
// revoking the old, is how a harness rotates it.

// grantOf is the OAuth sign-in (grant:ID) that the credential cred (Principal.Cred) comes from: itself, or
// the one a token was issued through; "" for any other credential.
func grantOf(tx kv.Tx, cred string) string {
	kind, name, _ := strings.Cut(cred, ":")
	switch kind {
	case "grant":
		return cred
	case "token":
		var t Token
		if decodeKey(tx, bucketTokens, []byte(name), &t) {
			return t.Via
		}
	}
	return ""
}

// GrantOf is the OAuth sign-in (grant:ID) that the credential cred (Principal.Cred) comes from; "" for one
// that comes from none.
func (s *Store) GrantOf(cred string) string {
	via := ""
	_ = s.db.View(func(tx kv.Tx) error {
		via = grantOf(tx, cred)
		return nil
	})
	return via
}

// liveSignIn is the grant that via (grant:ID) names, while it lasts.
func liveSignIn(tx kv.Tx, via string, now time.Time) (Grant, bool) {
	id, ok := strings.CutPrefix(via, "grant:")
	var g Grant
	return g, ok && decodeKey(tx, bucketGrants, []byte(id), &g) && now.Before(g.Expires)
}

// withinSignIn ends t no later than the sign-in it is issued through, and refuses it when that has ended.
func (t *Token) withinSignIn(tx kv.Tx, now time.Time) error {
	if t.Via == "" {
		return nil
	}
	g, ok := liveSignIn(tx, t.Via, now)
	if !ok {
		return fmt.Errorf("%w: the sign-in this token is issued through has ended", ErrNotFound)
	}
	if g.Expires.Before(t.Expires) {
		t.Expires = g.Expires
	}
	return nil
}

// agentTokenPrincipal resolves the agent whose credential t is: within the consent of the OAuth sign-in the
// token was issued through, when that is the agent's own, and nobody once the sign-in has ended.
func agentTokenPrincipal(tx kv.Tx, t Token, now time.Time) (Principal, bool) {
	if t.Via == "" {
		return agentPrincipal(tx, t.Agent, now)
	}
	g, ok := liveSignIn(tx, t.Via, now)
	switch {
	case !ok:
		return Principal{}, false
	case g.Agent != t.Agent:
		return agentPrincipal(tx, t.Agent, now)
	}
	p, ok := grantPrincipal(tx, g, now)
	p.Client = "" // the client's name is for the client's own requests
	return p, ok
}

// mintedToken is the token called name, when an OAuth sign-in gave it.
func (s *Store) mintedToken(name string) (Token, bool) {
	var t Token
	found := false
	_ = s.db.View(func(tx kv.Tx) error {
		found = decodeKey(tx, bucketTokens, []byte(name), &t) && t.Via != ""
		return nil
	})
	return t, found
}

// withSignIn leaves out of tokens those whose sign-in ended. deleteGrants deletes them from the database;
// the cache of tokens (Store.tokens) keeps them until it is read again, and accepts none of them.
func (s *Store) withSignIn(tokens []Token) []Token {
	now := s.now()
	_ = s.db.View(func(tx kv.Tx) error {
		tokens = slices.DeleteFunc(tokens, func(t Token) bool {
			if t.Via == "" {
				return false
			}
			_, live := liveSignIn(tx, t.Via, now)
			return !live
		})
		return nil
	})
	return tokens
}

// dropMinted deletes the tokens issued through the grants gone, by id.
func dropMinted(tx kv.Tx, now time.Time, gone map[string]bool) error {
	var minted []Token
	tx.Range(bucketTokens, kv.Range{}, func(_, v []byte) bool {
		var t Token
		if json.Unmarshal(v, &t) == nil && t.Via != "" && gone[strings.TrimPrefix(t.Via, "grant:")] {
			minted = append(minted, t)
		}
		return true
	})
	for _, t := range minted {
		if err := deleteToken(tx, t, now); err != nil {
			return err
		}
	}
	return nil
}
