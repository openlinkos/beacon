package store

import (
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

type proofKind uint8

const (
	proofToken proofKind = iota + 1
	proofAccess
	proofConsole
	proofDevice // a browser extension's device credential (devices.go)
	proofAsked  // the credential an input request was asked with (inputs.go): hash is its Principal.Cred
)

// credentialProof carries the credential that was presented, by its hash, without ever being
// serialised as principal metadata. Team credentials recheck this proof in their transaction.
type credentialProof struct {
	kind  proofKind
	hash  string
	since time.Time // of proofAsked: when it asked, which no credential made later did
}

// InConsoleSession ties the current principal to the exact console session id that was presented.
func (p Principal) InConsoleSession(id string) Principal {
	if id != "" && p.Person() {
		p.proof = credentialProof{kind: proofConsole, hash: hashSession(id)}
	}
	return p
}

// TeamPrincipal revalidates a person using an account session or their browser extension's device
// credential, or an agent using the exact OAuth access token or standalone agent token that
// authenticated the request, or asked for the call a person's values complete (inputs.go). It reads identity and policy from the same database transaction that will
// record the operation.
func (s *Store) TeamPrincipal(tx kv.Tx, p Principal) (Principal, Agent, bool) {
	var current Principal
	now := s.now()
	switch p.proof.kind {
	case proofConsole, proofDevice:
		if _, live := sessionIn(tx, p, now); live {
			if account, found := getAccount(tx, p.User); found && !account.Disabled {
				return personPrincipal(tx, account, now), Agent{}, true
			}
		}
		return Principal{}, Agent{}, false
	case proofToken:
		var token Token
		if p.Agent == "" || !decodeKey(tx, bucketTokens, []byte(p.Token), &token) ||
			token.Agent != p.Agent || !matchesTeamToken(token, p.proof.hash, now) {
			return Principal{}, Agent{}, false
		}
		current, _ = agentTokenPrincipal(tx, token, now)
	case proofAccess:
		var a accessRecord
		if p.Agent == "" || !decodeKey(tx, bucketAccess, []byte(p.proof.hash), &a) || a.Grant != p.Grant || !now.Before(a.Expires) {
			return Principal{}, Agent{}, false
		}
		gs := grants(tx, func(g Grant) bool { return g.ID == a.Grant })
		if len(gs) != 1 || gs[0].Agent != p.Agent || !now.Before(gs[0].Expires) {
			return Principal{}, Agent{}, false
		}
		current, _ = grantPrincipal(tx, gs[0], now)
	case proofAsked:
		current, _ = askerIn(tx, InputRequest{Asker: p.Key(), AskerCred: p.proof.hash, Created: p.proof.since}, now)
	default:
		return Principal{}, Agent{}, false
	}
	if current.Agent == "" || current.User != p.User {
		return Principal{}, Agent{}, false
	}
	agent, ok := getAgent(tx, current.Agent)
	return current, agent, ok
}

func matchesTeamToken(t Token, hash string, now time.Time) bool {
	return hash != "" && now.Before(t.Expires) && (hash == t.Hash || hash == t.OldHash && now.Before(t.OldUntil))
}

// TeamAgent finds a delegation's recipient and live owner from the current transaction.
func (s *Store) TeamAgent(tx kv.Tx, name string) (Principal, Agent, bool) {
	p, ok := agentPrincipal(tx, name, s.now())
	if !ok {
		return Principal{}, Agent{}, false
	}
	a, ok := getAgent(tx, name)
	return p, a, ok
}

// TeamMaker is who made something at since that the vault does for them later (a link), by their Key and Cred, as
// they are now: a person whose account is enabled, or an agent whose very credential still works, as for an input
// request (askerIn); and nobody made since under their name.
func (s *Store) TeamMaker(tx kv.Tx, key, cred string, since time.Time) (Principal, Agent, bool) {
	if name, ok := strings.CutPrefix(key, "user:"); ok {
		p, ok := s.TeamPerson(tx, name)
		return p, Agent{}, ok && p.Did(key, since)
	}
	p, ok := askerIn(tx, InputRequest{Asker: key, AskerCred: cred, Created: since}, s.now())
	if !ok || p.Agent == "" {
		return Principal{}, Agent{}, false
	}
	a, ok := getAgent(tx, p.Agent)
	return p, a, ok
}

// SessionProof is the hash of the console session (InConsoleSession) or the device credential
// (AuthenticateDevice) a person came with, or "": the vault keys a person's recent re-authentication by it.
func (p Principal) SessionProof() string {
	if (p.proof.kind == proofConsole || p.proof.kind == proofDevice) && p.Person() {
		return p.proof.hash
	}
	return ""
}

// SignedInAt is when the console session or the device credential p came with began; zero when p has
// none or it has ended.
func (s *Store) SignedInAt(tx kv.Tx, p Principal) time.Time {
	cs, ok := sessionIn(tx, p, s.now())
	if !ok {
		return time.Time{}
	}
	return cs.Created
}

// TeamPerson resolves an enabled account as a person from the current transaction: whose access the
// vault measures an agent's against.
func (s *Store) TeamPerson(tx kv.Tx, username string) (Principal, bool) {
	a, ok := getAccount(tx, username)
	if !ok || a.Disabled {
		return Principal{}, false
	}
	return personPrincipal(tx, a, s.now()), true
}

// TeamNames are the usernames of the accounts and the names of the agents the current transaction sees.
func (s *Store) TeamNames(tx kv.Tx) (people, agents []string) {
	names := func(bucket []byte) (out []string) {
		tx.Range(bucket, kv.Range{}, func(k, _ []byte) bool {
			out = append(out, string(k))
			return true
		})
		return out
	}
	return names(bucketAccounts), names(bucketAgents)
}

// TeamAccount is the account of username as the current transaction sees it, disabled or not: the
// vault's emergency access binds each person by when their account was made, so that an account made
// again under the same name inherits nothing.
func (s *Store) TeamAccount(tx kv.Tx, username string) (Account, bool) {
	return getAccount(tx, username)
}
