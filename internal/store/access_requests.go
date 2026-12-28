package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Access requests: an agent or a person that lacks something asks for it where it is refused, and whoever may give
// it gives it. A request is only the asking. It holds what is wanted in a few fields (AccessWant), never a call: what
// is given is given by the operation there is for it, as whoever gives it and within what they may give (package api,
// access_requests.go), and nothing here changes what anybody may do.
//
// It gives access, never leave for an action: no command, session or change waits for one. And it is no input request
// (inputs.go), by which a person gives a value and no right.

var bucketAccessRequests = []byte("access-requests")

const (
	// AccessRequestTTL is how long a request waits for an answer.
	AccessRequestTTL = 7 * 24 * time.Hour
	// AccessRequestKept is how long after that, or after it was answered, a request can be read.
	AccessRequestKept = 7 * 24 * time.Hour
	// MaxAccessRequests is how many requests one agent or person makes in 24 hours.
	MaxAccessRequests = 20
	// AccessRequestAgain is how long what was refused is not asked for again.
	AccessRequestAgain = 24 * time.Hour
)

// States of an access request.
const (
	AccessOpen      = "open"
	AccessGranted   = "granted"
	AccessRefused   = "refused"
	AccessWithdrawn = "withdrawn"
	AccessExpired   = "expired"
)

// Kinds of an access request.
const (
	WantRole   = "role"
	WantAccess = "access" // machines, clusters and databases
	WantVault  = "vault"
	// WantDirectory is the names of what an agent's person has and it was not given (directory.go): what there is to
	// ask for. It is an agent's, and has no more to it.
	WantDirectory = "directory"
)

// AccessWant is what is asked for, by its kind: a role, or for a custom agent scopes; machines, clusters and
// databases, or all of them, as the accounts named or as every one; a vault grant on an item, a collection or the
// personal vault of the agent's own person; or the directory. Days is how long it lasts from when it is given, 0 for no end.
type AccessWant struct {
	Kind             string   `json:"kind"`
	Role             string   `json:"role,omitempty"`
	Scopes           []string `json:"scopes,omitempty"`
	All              bool     `json:"all,omitempty"`
	Machines         []string `json:"machines,omitempty"`
	Clusters         []string `json:"clusters,omitempty"`
	Databases        []string `json:"databases,omitempty"`
	Accounts         []string `json:"accounts,omitempty"`
	DatabaseAccounts []string `json:"database_accounts,omitempty"`
	Item             string   `json:"item,omitempty"`       // its id or its name, as whoever asks wrote it; its id from who sees it by name
	Collection       string   `json:"collection,omitempty"` // likewise
	Personal         bool     `json:"personal,omitempty"`
	Mode             string   `json:"mode,omitempty"`
	Days             int      `json:"days,omitempty"`
}

// AccessRequest is a request for access. Asker and AskerName are who asked (Principal.Key, Name): the agent or the
// person, whatever the credential, as access is given to them. State is as kept; StateAt is what it is now.
type AccessRequest struct {
	ID        string     `json:"id"`
	Asker     string     `json:"asker"`
	AskerName string     `json:"asker_name"`
	Want      AccessWant `json:"want"`
	Reason    string     `json:"reason"`
	Run       string     `json:"run,omitempty"`
	Created   time.Time  `json:"created"`
	Expires   time.Time  `json:"expires"`
	State     string     `json:"state"`
	By        string     `json:"by,omitempty"` // who answered (Principal.Name)
	Answered  time.Time  `json:"answered,omitzero"`
	Note      string     `json:"note,omitempty"` // why it was refused

	// Person is the asker's own person, or the asker when it is one, as this was read; Live whether the asker still is
	// the one that asked, enabled and not ended.
	Person string `json:"-"`
	Live   bool   `json:"-"`
}

// Errors of access requests.
var (
	// ErrAccessClosed is a request that takes no answer any more; the message says why.
	ErrAccessClosed = errors.New("the access request is closed")
	// ErrTooManyAccess means the asker asked as often as it may.
	ErrTooManyAccess = fmt.Errorf("you asked for access %d times in 24 hours; wait for the answers", MaxAccessRequests)
	// ErrAccessRefused means the same was refused a short while ago.
	ErrAccessRefused = errors.New("this was refused")
)

// Agent is the agent that asked, "" for a person.
func (r AccessRequest) Agent() string {
	name, ok := strings.CutPrefix(r.Asker, "agent:")
	if !ok {
		return ""
	}
	return name
}

// StateAt is the request's state at now: expired once its time is over or its asker is gone.
func (r AccessRequest) StateAt(now time.Time) string {
	if r.State == AccessOpen && (!r.Live || !now.Before(r.Expires)) {
		return AccessExpired
	}
	return r.State
}

// AskedBy reports whether p asked: the agent or the person itself, with any credential of theirs, as what is given is
// given to all of them; never someone made since under the same name.
func (r AccessRequest) AskedBy(p Principal) bool { return p.Did(r.Asker, r.Created) }

// gone is when the request is forgotten.
func (r AccessRequest) gone() time.Time {
	if !r.Answered.IsZero() {
		return r.Answered.Add(AccessRequestKept)
	}
	return r.Expires.Add(AccessRequestKept)
}

// accessAskerNow is an agent or a person that asked, as they are now: whose they are, since when, and whether enabled.
type accessAskerNow struct {
	person  string
	created time.Time
	live    bool
}

func accessAskerIn(tx kv.Tx, key string, now time.Time) (a accessAskerNow, ok bool) {
	if name, ok := strings.CutPrefix(key, "user:"); ok {
		acc, ok := getAccount(tx, name)
		return accessAskerNow{acc.Username, acc.Created, !acc.Disabled}, ok
	}
	agent, ok := getAgent(tx, strings.TrimPrefix(key, "agent:"))
	if !ok {
		return a, false
	}
	_, live := agentPrincipal(tx, agent.Name, now)
	return accessAskerNow{agent.Owner, agent.Created, live}, true
}

// accessAsker fills in whose request r is, unless who asked is gone and another has the name.
func accessAsker(r *AccessRequest, a accessAskerNow, ok bool) {
	if ok && !a.created.After(r.Created) {
		r.Person, r.Live = a.person, a.live
	}
}

func accessRequestIn(tx kv.Tx, id string, now time.Time) (AccessRequest, bool) {
	var r AccessRequest
	if id == "" || !decodeKey(tx, bucketAccessRequests, []byte(id), &r) || !now.Before(r.gone()) {
		return AccessRequest{}, false
	}
	a, ok := accessAskerIn(tx, r.Asker, now)
	accessAsker(&r, a, ok)
	return r, true
}

func accessRequestsIn(tx kv.Tx, now time.Time) []AccessRequest {
	var out []AccessRequest
	tx.Range(bucketAccessRequests, kv.Range{}, func(_, v []byte) bool {
		var r AccessRequest
		if json.Unmarshal(v, &r) == nil && now.Before(r.gone()) {
			out = append(out, r)
		}
		return true
	})
	type found struct {
		accessAskerNow
		ok bool
	}
	askers := map[string]found{} // each read once, for all that they asked
	for i := range out {
		a, seen := askers[out[i].Asker]
		if !seen {
			a.accessAskerNow, a.ok = accessAskerIn(tx, out[i].Asker, now)
			askers[out[i].Asker] = a
		}
		accessAsker(&out[i], a.accessAskerNow, a.ok)
	}
	slices.SortFunc(out, func(a, b AccessRequest) int { return b.Created.Compare(a.Created) })
	return out
}

func putAccessRequest(tx kv.Tx, r AccessRequest) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return tx.Put(bucketAccessRequests, []byte(r.ID), b)
}

// AskAccess keeps a request of asker's, an agent or a person, with the operation log's entries record gives, in one
// transaction. r gives what is wanted, the reason and the run. The same thing asked for again while the request is open
// is that request (again), so that an agent that tries twice asks once; and what was refused is not asked for again
// within AccessRequestAgain, so that nobody is worn down.
func (s *Store) AskAccess(asker Principal, r AccessRequest, record func(AccessRequest) []AuditEntry) (out AccessRequest, again bool, err error) {
	if !asker.ActsForPerson() {
		return AccessRequest{}, false, errors.New("a token of its own asks for no access")
	}
	id, err := randomID(18)
	if err != nil {
		return AccessRequest{}, false, err
	}
	now := s.now().UTC()
	r.ID, r.Asker, r.AskerName = id, asker.Key(), asker.Name()
	r.Created, r.Expires, r.State = now, now.Add(AccessRequestTTL), AccessOpen
	r.By, r.Answered, r.Note = "", time.Time{}, ""
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if _, err := pruneAccessRequests(tx, now); err != nil {
			return err
		}
		who, ok := accessAskerIn(tx, r.Asker, now)
		accessAsker(&r, who, ok)
		if !r.Live || !asker.Did(r.Asker, now) {
			return ErrNotFound // the asker was removed or disabled while the request came in
		}
		asked := 0
		for _, old := range accessRequestsIn(tx, now) {
			if old.Asker != r.Asker || !asker.Did(old.Asker, old.Created) {
				continue
			}
			if now.Sub(old.Created) < 24*time.Hour {
				asked++
			}
			if !reflect.DeepEqual(old.Want, r.Want) {
				continue
			}
			switch state := old.StateAt(now); {
			case state == AccessOpen:
				r, again = old, true
				return nil
			case state == AccessRefused && now.Sub(old.Answered) < AccessRequestAgain:
				why := ""
				if old.Note != "" {
					why = ": " + old.Note
				}
				return fmt.Errorf("%w by %s on %s%s; ask again a day after that, or talk to them", ErrAccessRefused, old.By, old.Answered.Format(time.RFC3339), why)
			}
		}
		if asked >= MaxAccessRequests {
			return ErrTooManyAccess
		}
		if err := putAccessRequest(tx, r); err != nil {
			return err
		}
		return s.appendRecords(raw, record(r))
	})
	if err != nil {
		return AccessRequest{}, false, err
	}
	return r, again, nil
}

// AccessRequest is the request id, whoever asked.
func (s *Store) AccessRequest(id string) (AccessRequest, bool) {
	var r AccessRequest
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		r, ok = accessRequestIn(tx, id, s.now())
		return nil
	})
	return r, ok
}

// AccessRequests are the requests kept, the newest first.
func (s *Store) AccessRequests() []AccessRequest {
	var out []AccessRequest
	_ = s.db.View(func(tx kv.Tx) error {
		out = accessRequestsIn(tx, s.now())
		return nil
	})
	return out
}

// AnswerAccess closes the open request id in state for by, with note and record's entries: both or neither. That by
// may, and for AccessGranted that it was given, is the caller's to see to.
func (s *Store) AnswerAccess(id string, by Principal, state, note string, record func(AccessRequest) []AuditEntry) (AccessRequest, error) {
	if state != AccessGranted && state != AccessRefused && state != AccessWithdrawn {
		return AccessRequest{}, fmt.Errorf("an access request is not answered with %q", state)
	}
	var r AccessRequest
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		now := s.now().UTC()
		var ok bool
		if r, ok = accessRequestIn(tx, id, now); !ok {
			return ErrNotFound
		}
		if err := r.Closed(now); err != nil {
			return err
		}
		r.State, r.By, r.Answered, r.Note = state, by.Name(), now, note
		if err := putAccessRequest(tx, r); err != nil {
			return err
		}
		return s.appendRecords(raw, record(r))
	})
	if err != nil {
		return AccessRequest{}, err
	}
	return r, nil
}

// Closed says why the request takes no answer at now; nil while it is open.
func (r AccessRequest) Closed(now time.Time) error {
	switch {
	case r.State != AccessOpen:
		return fmt.Errorf("%w: %s by %s", ErrAccessClosed, r.State, r.By)
	case !r.Live:
		return fmt.Errorf("%w: %s was removed or disabled, or has ended", ErrAccessClosed, r.AskerName)
	case !now.Before(r.Expires):
		return fmt.Errorf("%w: it expired on %s", ErrAccessClosed, r.Expires.Format(time.DateOnly))
	}
	return nil
}

func pruneAccessRequests(tx kv.Tx, now time.Time) (int, error) {
	return deleteAccessRequests(tx, func(r AccessRequest) bool { return !now.Before(r.gone()) })
}

// deleteAccessRequests deletes the requests that go says.
func deleteAccessRequests(tx kv.Tx, goes func(AccessRequest) bool) (int, error) {
	var keys [][]byte
	tx.Range(bucketAccessRequests, kv.Range{}, func(k, v []byte) bool {
		var r AccessRequest
		if json.Unmarshal(v, &r) == nil && goes(r) {
			keys = append(keys, slices.Clone(k))
		}
		return true
	})
	for _, k := range keys {
		if err := tx.Delete(bucketAccessRequests, k); err != nil {
			return 0, err
		}
	}
	return len(keys), nil
}

// RequestHint ends a refusal for lack of a role, a scope or access: that p can ask for it, and how. Nothing for a token of
// its own, which asks for nothing.
func (p Principal) RequestHint() string {
	switch {
	case p.Agent != "":
		return "; ask for it with request_access (POST /api/v1/access-requests)"
	case p.User != "":
		return "; ask for it on the console's Access requests page"
	}
	return ""
}

// ErrSignInCovers refuses to ask for what the sign-in one asks with would not reach once it is given.
var ErrSignInCovers = errors.New("the sign-in you ask with does not cover this")

// SignInTakes reports whether the credential p came with goes with what w asks for once p's agent has it: nil, or
// ErrSignInCovers with what to do. An OAuth sign-in goes with clusters only when its agent had every one as it was
// allowed (Grant), and one from before may be held to a role and to machines that its consent named.
func (s *Store) SignInTakes(p Principal, w AccessWant) error {
	if p.Grant == "" {
		return nil
	}
	if g, ok := s.Grant(p.Grant); ok && (w.Kind == WantRole && g.Preset != "" || w.Kind == WantAccess && p.namedCeiling) {
		return fmt.Errorf("%w: it is held to what its consent named; sign in to Beacon again, then ask", ErrSignInCovers)
	}
	if len(w.Clusters) > 0 && !p.takesClusters() {
		return fmt.Errorf("%w: an OAuth sign-in goes with clusters only when its agent has all machines, clusters and databases; use a cluster with a token of the agent, "+
			"which your person makes on the console's Agents page, and ask with that", ErrSignInCovers)
	}
	return nil
}
