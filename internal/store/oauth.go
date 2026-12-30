package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// What MCP's OAuth leaves in the store (package oauth speaks the protocol): the clients that registered
// themselves, and the grants a person allowed, each an agent's credential. An access token lasts an hour
// and is opaque, kept as its SHA-256 like a token; a refresh token is replaced by every use, and the use
// of one already replaced revokes its grant, since only a thief would send it.

var (
	bucketClients = []byte("oauth_clients")
	bucketGrants  = []byte("oauth_grants")
	bucketAccess  = []byte("oauth_access")
)

const (
	// AccessPrefix starts an OAuth access token, RefreshPrefix a refresh token.
	AccessPrefix  = "lba_"
	RefreshPrefix = "lbr_"
	// AccessTTL is how long an access token lasts.
	AccessTTL = time.Hour
	// ClientUnused is how long a client registration is kept if it is never used to sign in.
	ClientUnused = 24 * time.Hour
	// ClientFresh is how long a registration never used to sign in is kept from making room for new
	// ones: after it was made, and after a person last opened its consent page, so that a burst of
	// registrations cannot end a sign-in under way.
	ClientFresh = 10 * time.Minute
	// MaxClients bounds the registrations kept.
	MaxClients = 1000
	// keepSpent is how many replaced refresh tokens a grant remembers.
	keepSpent = 20
)

// OAuth errors.
var (
	// ErrBadGrant means a refresh token is unknown, expired or not the client's.
	ErrBadGrant = errors.New("the grant is unknown, expired or revoked")
	// ErrReplayed means a refresh token was used again after it was replaced; the grant is revoked.
	ErrReplayed = errors.New("the refresh token was used already; the grant is revoked")
	// ErrTooMany means there are too many client registrations.
	ErrTooMany = errors.New("too many client registrations; try again later")
)

// OAuthClient is a client that registered itself (RFC 7591): a public client, with the redirect URIs it
// may use. Used is when it was first used to sign in; one never used is forgotten after ClientUnused.
// Asked is when a signed-in person last opened its consent page.
type OAuthClient struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	RedirectURIs []string  `json:"redirect_uris"`
	URI          string    `json:"uri,omitempty"`
	Created      time.Time `json:"created"`
	Used         time.Time `json:"used,omitzero"`
	Asked        time.Time `json:"asked,omitzero"`
}

// evictable reports whether the registration may make room for a new one at now: it was never used
// to sign in, and neither it nor its consent page is newer than ClientFresh.
func (c OAuthClient) evictable(now time.Time) bool {
	return c.Used.IsZero() && now.Sub(c.Created) >= ClientFresh && now.Sub(c.Asked) >= ClientFresh
}

// Grant is what a person allowed an OAuth client: to be one of their agents, Agent, until Expires or, where they
// chose so, without an end (Endless, with no Expires; Expired tells). It says
// nothing of its own about what that agent may do, which is read afresh on every request, so that a change of
// the agent holds for its sign-ins at once. Preset and MachineAccess are a ceiling only sign-ins from before
// that have, chosen on the consent page of the time: one keeps it until it ends, as the person allowed no
// more, unless it took nothing away (MigrateSignInCeilings). New ones have every machine and no preset here,
// and Everything when the agent had it as the person allowed the client: the consent page says so, and only then
// does the sign-in go with the clusters.
// Refresh is the SHA-256 of its refresh token (none without offline_access), Spent those of the refresh
// tokens it replaced, and Code that of the authorization code it came from.
type Grant struct {
	ID         string `json:"id"`
	Agent      string `json:"agent"`
	Client     string `json:"client"`
	ClientName string `json:"client_name"`
	Scope      string `json:"scope"`
	Preset     string `json:"preset"`
	MachineAccess
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"last_used,omitzero"`
	Expires  time.Time `json:"expires"`
	Endless  bool      `json:"endless,omitempty"`
	Refresh  string    `json:"refresh,omitempty"`
	Spent    []string  `json:"spent,omitempty"`
	Code     string    `json:"code,omitempty"`
}

// Expired reports whether the grant has expired at now.
func (g Grant) Expired(now time.Time) bool { return !g.Endless && !now.Before(g.Expires) }

// Issued is what a grant's token request gets: an access token, and a refresh token with offline_access.
type Issued struct {
	Access        string
	AccessExpires time.Time
	Refresh       string
	Grant         Grant
}

type accessRecord struct {
	Grant   string    `json:"grant"`
	Expires time.Time `json:"expires"`
}

// decodeKey reads the JSON value at key into v, reporting whether there was one to read.
func decodeKey(tx kv.Tx, bucket []byte, key []byte, v any) bool {
	raw := tx.Get(bucket, key)
	return raw != nil && json.Unmarshal(raw, v) == nil
}

// findKey is decodeKey for whoever has to tell what is not there (ErrNotFound) from what could not be read.
func findKey(tx kv.Tx, bucket []byte, key []byte, v any) error {
	raw := tx.Get(bucket, key)
	if raw == nil {
		return ErrNotFound
	}
	return json.Unmarshal(raw, v)
}

// ---- clients

// RegisterClient stores a client registration and gives it an ID. Registrations never used for longer
// than ClientUnused are forgotten on the way. When MaxClients are kept, the oldest one never used makes
// room, but not one made or asked for within ClientFresh, whose sign-in may be under way; ErrTooMany when
// no registration kept may go.
func (s *Store) RegisterClient(c OAuthClient) (OAuthClient, error) {
	id, err := randomID(18)
	if err != nil {
		return OAuthClient{}, err
	}
	now := s.now().UTC()
	c.ID, c.Created, c.Used = "lbc_"+id, now, time.Time{}
	err = s.db.Update(func(tx kv.Tx) error {
		var old [][]byte
		tx.Range(bucketClients, kv.Range{}, func(k, v []byte) bool {
			var x OAuthClient
			if json.Unmarshal(v, &x) != nil || (x.Used.IsZero() && now.Sub(x.Created) > ClientUnused) {
				old = append(old, append([]byte(nil), k...))
			}
			return true
		})
		for _, k := range old {
			_ = tx.Delete(bucketClients, k)
		}
		// Full: the oldest registration never used to sign in makes room, so that registering in bulk
		// cannot shut other clients out; one whose sign-in may be under way stays. Only a table of
		// registrations that have signed in, or are signing in, is full.
		for tx.Count(bucketClients) >= MaxClients {
			var oldest []byte
			var at time.Time
			tx.Range(bucketClients, kv.Range{}, func(k, v []byte) bool {
				var x OAuthClient
				if json.Unmarshal(v, &x) == nil && x.evictable(now) && (oldest == nil || x.Created.Before(at)) {
					oldest, at = append([]byte(nil), k...), x.Created
				}
				return true
			})
			if oldest == nil {
				return ErrTooMany
			}
			if err := tx.Delete(bucketClients, oldest); err != nil {
				return err
			}
		}
		v, _ := json.Marshal(c)
		return tx.Put(bucketClients, []byte(c.ID), v)
	})
	if err != nil {
		return OAuthClient{}, err
	}
	return c, nil
}

// OAuthClient returns the registered client with this ID, unless it was never used and has lapsed.
func (s *Store) OAuthClient(id string) (OAuthClient, bool) {
	var c OAuthClient
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketClients, []byte(id)); v != nil {
			ok = json.Unmarshal(v, &c) == nil
		}
		return nil
	})
	if ok && c.Used.IsZero() && s.now().Sub(c.Created) > ClientUnused {
		return OAuthClient{}, false
	}
	return c, ok
}

// AskClient records that a signed-in person opened the consent page of a registered client, so that
// the registration does not make room for others while they answer (ClientFresh). Only a registration
// never used to sign in needs it.
func (s *Store) AskClient(id string) {
	_ = s.db.Update(func(tx kv.Tx) error {
		var c OAuthClient
		if !decodeKey(tx, bucketClients, []byte(id), &c) || !c.Used.IsZero() {
			return nil
		}
		c.Asked = s.now().UTC()
		v, _ := json.Marshal(c)
		return tx.Put(bucketClients, []byte(id), v)
	})
}

// UseClient records that a registered client was used to sign in, so that it is kept.
func (s *Store) UseClient(id string) {
	_ = s.db.Update(func(tx kv.Tx) error {
		var c OAuthClient
		if !decodeKey(tx, bucketClients, []byte(id), &c) || !c.Used.IsZero() {
			return nil
		}
		c.Used = s.now().UTC()
		v, _ := json.Marshal(c)
		return tx.Put(bucketClients, []byte(id), v)
	})
}

// ---- grants

func grants(tx kv.Tx, match func(Grant) bool) []Grant {
	var out []Grant
	tx.Range(bucketGrants, kv.Range{}, func(_, v []byte) bool {
		var g Grant
		if json.Unmarshal(v, &g) == nil && (match == nil || match(g)) {
			out = append(out, g)
		}
		return true
	})
	return out
}

func putGrant(tx kv.Tx, g Grant) error {
	v, _ := json.Marshal(g)
	return tx.Put(bucketGrants, []byte(g.ID), v)
}

// deleteGrants deletes the grants that match, with their access tokens, and the tokens and the keys made
// through them. Their
// refresh and access tokens are retired at now (retired.go): the client may go on sending them for a while,
// and its retries are not guesses.
func deleteGrants(tx kv.Tx, now time.Time, match func(Grant) bool) error {
	gone := map[string]bool{}
	var hashes []string
	for _, g := range grants(tx, match) {
		gone[g.ID] = true
		hashes = append(append(hashes, g.Refresh), g.Spent...)
		if err := tx.Delete(bucketGrants, []byte(g.ID)); err != nil {
			return err
		}
	}
	if len(gone) == 0 {
		return nil
	}
	for id := range gone { // the keys and the tokens made through this grant go with it
		if err := dropKeys(tx, "grant:"+id); err != nil {
			return err
		}
	}
	if err := dropMinted(tx, now, gone); err != nil {
		return err
	}
	access, err := deleteAccess(tx, func(a accessRecord) bool { return gone[a.Grant] })
	if err != nil {
		return err
	}
	for h, a := range access {
		if now.Before(a.Expires.Add(RetiredFor)) {
			hashes = append(hashes, h)
		}
	}
	return retire(tx, now, now.Add(RetiredFor), hashes...)
}

// deleteAccess deletes the access tokens that match, and those that do not read, and returns them by
// hash. The walk only collects; the deletes come after it.
func deleteAccess(tx kv.Tx, match func(accessRecord) bool) (map[string]accessRecord, error) {
	gone := map[string]accessRecord{}
	tx.Range(bucketAccess, kv.Range{}, func(k, v []byte) bool {
		var a accessRecord
		if json.Unmarshal(v, &a) != nil || match(a) {
			gone[string(k)] = a
		}
		return true
	})
	for k := range gone {
		if err := tx.Delete(bucketAccess, []byte(k)); err != nil {
			return nil, err
		}
	}
	return gone, nil
}

// issue makes an access token for g, and a new refresh token if refresh, and stores them. An access token
// that expired is kept for RetiredFor, so that a client still sending it is known to hold one Beacon issued
// (Issued), and forgotten on the way after that.
func (s *Store) issue(tx kv.Tx, g *Grant, refresh bool) (Issued, error) {
	now := s.now().UTC()
	access, err := newSecret(AccessPrefix)
	if err != nil {
		return Issued{}, err
	}
	out := Issued{Access: access, AccessExpires: now.Add(AccessTTL)}
	if !g.Endless && g.Expires.Before(out.AccessExpires) {
		out.AccessExpires = g.Expires
	}
	if refresh {
		r, err := newSecret(RefreshPrefix)
		if err != nil {
			return Issued{}, err
		}
		out.Refresh, g.Refresh = r, hashToken(r)
	}
	if _, err := deleteAccess(tx, func(a accessRecord) bool { return !now.Before(a.Expires.Add(RetiredFor)) }); err != nil {
		return Issued{}, err
	}
	v, _ := json.Marshal(accessRecord{Grant: g.ID, Expires: out.AccessExpires})
	if err := tx.Put(bucketAccess, []byte(hashToken(access)), v); err != nil {
		return Issued{}, err
	}
	if err := putGrant(tx, *g); err != nil {
		return Issued{}, err
	}
	out.Grant = *g
	return out, nil
}

// CreateGrant stores a new grant for an existing agent and issues its first tokens: an access token, and
// a refresh token when offline.
func (s *Store) CreateGrant(g Grant, offline bool) (Issued, error) {
	id, err := randomID(12)
	if err != nil {
		return Issued{}, err
	}
	now := s.now().UTC()
	g.ID, g.Created, g.LastUsed = id, now, now
	if g.Endless {
		g.Expires = time.Time{}
	}
	if g.Expired(now) {
		return Issued{}, errors.New("a grant must end in the future")
	}
	g.MachineAccess = g.normal()
	if err := g.check(); err != nil {
		return Issued{}, err
	}
	var out Issued
	err = s.db.Update(func(tx kv.Tx) error {
		switch a, ok := getAgent(tx, g.Agent); {
		case !ok:
			return fmt.Errorf("%w: no agent %q", ErrNotFound, g.Agent)
		case a.Disabled:
			return ErrAgentDisabled
		}
		out, err = s.issue(tx, &g, offline)
		return err
	})
	return out, err
}

// metaSignInCeilings marks MigrateSignInCeilings as done.
var metaSignInCeilings = []byte("oauth_ceilings_v1")

// MigrateSignInCeilings lets, once, the OAuth sign-ins from when the consent named a preset and machines follow
// their agent as new ones do, where that ceiling takes nothing from what the agent may do now nor from what any
// rule on record gives it, whenever that begins and whether it is switched on: nobody gets more by it, and a
// later change of the agent holds for the sign-in as well. A sign-in allowed less than its agent stays within
// that until it ends. It returns how many follow now, each of them in the audit log.
func (s *Store) MigrateSignInCeilings() (int, error) {
	n, now := 0, s.now().UTC()
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		n = 0
		if tx.Get(bucketMeta, metaSignInCeilings) != nil {
			return nil
		}
		rules := accessRules(tx)
		for _, g := range grants(tx, func(g Grant) bool { return g.Preset != "" || !g.IsAll() }) {
			a, ok := getAgent(tx, g.Agent)
			if !ok {
				continue
			}
			was, reached := g.Preset, g.String()
			given := withVault(g.Preset, PresetScopes(g.Preset))
			if (a.Preset != PresetOwner || g.Preset == PresetOwner) &&
				!slices.ContainsFunc(withVault(a.Preset, a.Wanted()), func(sc string) bool { return !slices.Contains(given, sc) }) {
				g.Preset = ""
			}
			if !g.IsAll() && !slices.ContainsFunc(rules, func(r AccessRule) bool { return r.Matches("agent:"+a.Name) && !r.staysWithin(g.MachineAccess) }) {
				g.MachineAccess = AllMachines()
			}
			if was == g.Preset && reached == g.String() {
				continue
			}
			if err := putGrant(tx, g); err != nil {
				return err
			}
			n++
			if err := s.audit.AppendTx(raw, &events.Event{Time: now, Actor: "beacon", Via: "migration", Action: "machine_access_migrate", Object: "agent:" + g.Agent,
				Detail: fmt.Sprintf("the sign-in of %s follows its agent; it was allowed %s %s", g.ClientName, was, reached)}); err != nil {
				return err
			}
		}
		return tx.Put(bucketMeta, metaSignInCeilings, []byte(now.Format(time.RFC3339Nano)))
	})
	return n, err
}

// RefreshGrant uses a refresh token of client: it is replaced by a new one, with a new access token. A
// refresh token used again after it was replaced revokes its grant (ErrReplayed, with the grant that was
// revoked); an unknown or expired
// one, or another client's, is ErrBadGrant.
func (s *Store) RefreshGrant(refresh, client string) (Issued, error) {
	if !strings.HasPrefix(refresh, RefreshPrefix) {
		return Issued{}, ErrBadGrant
	}
	h := hashToken(refresh)
	now := s.now().UTC()
	var out Issued
	replayed := false
	var gone Grant
	err := s.db.Update(func(tx kv.Tx) error {
		var g Grant
		found := false
		for _, x := range grants(tx, nil) {
			if x.Refresh == h || slices.Contains(x.Spent, h) {
				g, found = x, true
			}
		}
		if !found || g.Client != client {
			return ErrBadGrant
		}
		if g.Refresh != h { // replaced already: someone else has it
			replayed, gone = true, g
			return deleteGrants(tx, now, func(x Grant) bool { return x.ID == g.ID })
		}
		if g.Expired(now) {
			_ = deleteGrants(tx, now, func(x Grant) bool { return x.ID == g.ID })
			return ErrBadGrant
		}
		if _, ok := agentPrincipal(tx, g.Agent, now); !ok { // the agent is gone, or it or its owner is disabled
			return ErrBadGrant
		}
		g.Spent = append(g.Spent, h)
		if len(g.Spent) > keepSpent {
			g.Spent = g.Spent[len(g.Spent)-keepSpent:]
		}
		g.LastUsed = now
		var err error
		out, err = s.issue(tx, &g, true)
		return err
	})
	switch {
	case replayed && err == nil:
		return Issued{Grant: gone}, ErrReplayed
	case errors.Is(err, ErrBadGrant):
		return Issued{}, ErrBadGrant
	}
	return out, err
}

// Grants lists the grants of an agent ("": every agent's), the newest first.
func (s *Store) Grants(agent string) []Grant {
	var out []Grant
	_ = s.db.View(func(tx kv.Tx) error {
		out = grants(tx, func(g Grant) bool { return agent == "" || g.Agent == agent })
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// Grant returns the grant with id.
func (s *Store) Grant(id string) (Grant, bool) {
	for _, g := range s.Grants("") {
		if g.ID == id {
			return g, true
		}
	}
	return Grant{}, false
}

// RevokeGrant revokes a grant with its tokens.
func (s *Store) RevokeGrant(id string) error {
	now := s.now()
	return s.db.Update(func(tx kv.Tx) error {
		if len(grants(tx, func(g Grant) bool { return g.ID == id })) == 0 {
			return ErrNotFound
		}
		return deleteGrants(tx, now, func(g Grant) bool { return g.ID == id })
	})
}

// RevokeCode revokes the grant made with the authorization code whose hash this is: the code was sent
// again, so someone else may have it. It reports the grant, if there was one.
func (s *Store) RevokeCode(codeHash string) (Grant, bool) {
	var gone Grant
	found := false
	now := s.now()
	_ = s.db.Update(func(tx kv.Tx) error {
		gs := grants(tx, func(g Grant) bool { return g.Code == codeHash })
		if len(gs) == 0 {
			return nil
		}
		gone, found = gs[0], true
		return deleteGrants(tx, now, func(g Grant) bool { return g.Code == codeHash })
	})
	return gone, found
}

// RevokeOAuthToken revokes an OAuth token of client (RFC 7009) and with it the whole grant, its access
// and refresh tokens alike: a client revoking any of them is signing out (Claude Code's logout sends its
// access token). It reports the grant; a token that is not the client's, or unknown, revokes nothing.
func (s *Store) RevokeOAuthToken(secret, client string) (Grant, bool) {
	h := hashToken(secret)
	var g Grant
	found := false
	now := s.now()
	_ = s.db.Update(func(tx kv.Tx) error {
		switch {
		case strings.HasPrefix(secret, AccessPrefix):
			var a accessRecord
			if !decodeKey(tx, bucketAccess, []byte(h), &a) {
				return nil
			}
			gs := grants(tx, func(x Grant) bool { return x.ID == a.Grant })
			if len(gs) == 0 || gs[0].Client != client {
				return nil
			}
			g, found = gs[0], true
			return deleteGrants(tx, now, func(x Grant) bool { return x.ID == a.Grant })
		case strings.HasPrefix(secret, RefreshPrefix):
			gs := grants(tx, func(x Grant) bool { return x.Refresh == h || slices.Contains(x.Spent, h) })
			if len(gs) == 0 || gs[0].Client != client {
				return nil
			}
			g, found = gs[0], true
			return deleteGrants(tx, now, func(x Grant) bool { return x.ID == gs[0].ID })
		}
		return nil
	})
	return g, found
}

// usedEvery is how often a grant's last use is written down.
const usedEvery = 5 * time.Minute

// verifyAccess resolves an access token to its grant's agent.
func (s *Store) verifyAccess(secret string) (Principal, bool) {
	h := hashToken(secret)
	now := s.now()
	var p Principal
	ok := false
	var g Grant
	_ = s.db.View(func(tx kv.Tx) error {
		var a accessRecord
		if !decodeKey(tx, bucketAccess, []byte(h), &a) || !now.Before(a.Expires) {
			return nil
		}
		gs := grants(tx, func(x Grant) bool { return x.ID == a.Grant })
		if len(gs) == 0 || gs[0].Expired(now) {
			return nil
		}
		g = gs[0]
		if p, ok = grantPrincipal(tx, g, now); ok {
			p.Expires = earlier(a.Expires, p.ends)
			p.proof = credentialProof{kind: proofAccess, hash: h}
		}
		return nil
	})
	if ok && now.Sub(g.LastUsed) > usedEvery {
		_ = s.db.Update(func(tx kv.Tx) error {
			gs := grants(tx, func(x Grant) bool { return x.ID == g.ID })
			if len(gs) == 0 {
				return nil
			}
			gs[0].LastUsed = now.UTC()
			return putGrant(tx, gs[0])
		})
	}
	return p, ok
}
