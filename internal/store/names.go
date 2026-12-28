package store

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Names are given again: once a person, an agent or a group is removed, another may be made under the same
// name. So whatever is kept under a name goes in the transaction that removes its bearer (forget), and
// once more in the one that makes a new bearer, before it is there: what an earlier version left behind
// reaches nobody. What is kept elsewhere under names (the vault's rows, the settings) goes with it through
// the keepers registered with KeepNames.

// Kinds of a Name.
const (
	NamePerson = "person"
	NameAgent  = "agent"
	NameGroup  = "group"
)

// Name is a person, an agent or a group by the name its records know it by.
type Name struct{ Kind, Name string }

func (n Name) key() string {
	if n.Kind == NamePerson {
		return "user:" + n.Name
	}
	return n.Kind + ":" + n.Name
}

// NameKeeper takes names out of records the store does not keep itself, as their bearers are removed
// (made false) or just before new ones are made (made true). It is called before the transaction, with none
// of the store's locks held, and may take its own, which Done lets go of. An error stops the change.
type NameKeeper func(names []Name, made bool) (NameWork, error)

// NameWork is a keeper's part in one change; either function may be nil. In runs inside the transaction and
// says what it took out, in words for the operation log (12 vault items); Done runs after it, committed or not.
type NameWork struct {
	In   func(tx kv.Tx, raw *sql.Tx) ([]string, error)
	Done func(committed bool)
}

// KeepNames registers a keeper. They are called in the order they were registered, before the service
// serves anyone.
func (s *Store) KeepNames(k NameKeeper) { s.keepers = append(s.keepers, k) }

// forgetting is one change that takes names out: begin, in inside the transaction, done after it.
type forgetting struct {
	s      *Store
	names  []Name
	made   bool
	work   []NameWork
	agents []string // whose tokens went
	hashes []string // of the secrets that went, to retire
	until  time.Time
}

// forgetNames readies the keepers and takes tokenMu, which done lets go of.
func (s *Store) forgetNames(made bool, names ...Name) (*forgetting, error) {
	f := &forgetting{s: s, names: names, made: made}
	for _, k := range s.keepers {
		w, err := k(names, made)
		if err != nil {
			f.end(false)
			return nil, err
		}
		f.work = append(f.work, w)
	}
	s.tokenMu.Lock()
	return f, nil
}

// in takes the names out of everything, in tx, and says what went, in words.
func (f *forgetting) in(tx kv.Tx, raw *sql.Tx) ([]string, error) {
	now := f.s.now()
	f.until, f.agents, f.hashes = now.Add(RetiredFor), nil, nil
	var words []string
	for _, w := range f.work {
		if w.In == nil {
			continue
		}
		more, err := w.In(tx, raw)
		if err != nil {
			return nil, err
		}
		words = append(words, more...)
	}
	jobs, stars, seats := 0, 0, 0
	for _, n := range f.names {
		rules, err := dropSubject(tx, n.key()) // its rule, and its place in others
		if err != nil {
			return nil, err
		}
		seats += rules
		switch n.Kind {
		case NamePerson:
			j, st, err := forgetPerson(tx, n.Name)
			if err != nil {
				return nil, err
			}
			jobs, stars = jobs+j, stars+st
		case NameAgent:
			hashes, err := forgetAgent(tx, n.Name, now, f.until)
			if err != nil {
				return nil, err
			}
			if err := tx.Delete(bucketAgentCallbacks, []byte(n.Name)); err != nil {
				return nil, err
			}
			f.agents, f.hashes = append(f.agents, n.Name), append(f.hashes, hashes...)
			j, err := disownJobs(tx, n.key())
			if err != nil {
				return nil, err
			}
			jobs += j
		}
	}
	if !f.made { // part of the account or the agent, as its groups and credentials are
		seats, stars = 0, 0
	}
	for _, c := range []struct {
		n    int
		what string
	}{{seats, " access rules"}, {jobs, " saved jobs"}, {stars, " favourite machines"}} {
		if c.n > 0 {
			words = append(words, strconv.Itoa(c.n)+c.what)
		}
	}
	return words, nil
}

// done ends the change: the cache forgets the tokens that went, the keepers finish.
func (f *forgetting) done(committed bool) {
	if committed && len(f.agents) > 0 {
		f.s.mu.Lock()
		for h, t := range f.s.tokens {
			if slices.Contains(f.agents, t.Agent) {
				delete(f.s.tokens, h)
			}
		}
		f.s.mu.Unlock()
		f.s.noteRetired(f.until, f.hashes...)
	}
	f.s.tokenMu.Unlock()
	f.end(committed)
}

func (f *forgetting) end(committed bool) {
	for _, w := range slices.Backward(f.work) {
		if w.Done != nil {
			w.Done(committed)
		}
	}
}

// NameForgot is the action of the operation log's entry on what was kept under a name and went with its
// bearer, or, by Beacon itself, before the name was given again.
const NameForgot = "name_forget"

// Forgot is that entry, by whoever by says; none when nothing went.
func Forgot(by AuditEntry, name string, words []string) []AuditEntry {
	if len(words) == 0 {
		return nil
	}
	return []AuditEntry{{Time: by.Time, Actor: by.Actor, Via: by.Via, Action: NameForgot, Target: name, Detail: strings.Join(words, "; ")}}
}

// leftBehind is Beacon's own entry on what an earlier bearer of name had left.
func leftBehind(name string, words []string) []AuditEntry {
	return Forgot(AuditEntry{Actor: "beacon", Via: "system"}, name, words)
}

// forgetPerson takes username out of the store: the links they made and those for them, their console
// sessions with the browser extensions, connection tokens and kubectl credentials among them, sign-ins half
// done, remembered devices, groups and favourite machines. The jobs they saved stay, for an owner to look
// at or remove: they are nobody's to run and their schedules are off. It counts the jobs and favourites.
func forgetPerson(tx kv.Tx, username string) (jobs, stars int, err error) {
	err = deleteLinks(tx, func(l AccountLink) bool {
		return l.Maker == "user:"+username || (l.Kind == LinkReset || l.Kind == LinkVerify) && l.User == username
	})
	if err != nil {
		return 0, 0, err
	}
	if err := deleteConsole(tx, func(x ConsoleSession) bool { return x.User == username }); err != nil {
		return 0, 0, err
	}
	for _, bucket := range [][]byte{bucketChallenges, bucketEmailCodes, bucketWebAuthnChallenges, bucketPasskeyChallenges, bucketRemembered} {
		if err := deleteOf(tx, bucket, username); err != nil {
			return 0, 0, err
		}
	}
	if err := leaveGroups(tx, username); err != nil {
		return 0, 0, err
	}
	if err := forgetInputs(tx, username); err != nil {
		return 0, 0, err
	}
	if _, err := deleteAccessRequests(tx, func(r AccessRequest) bool { return r.Asker == "user:"+username }); err != nil {
		return 0, 0, err
	}
	stars = len(favourites(tx, username))
	if err := tx.Delete(bucketFavouriteMachines, []byte(username)); err != nil {
		return 0, 0, err
	}
	jobs, err = disownJobs(tx, "user:"+username)
	return jobs, stars, err
}

// deleteOf deletes the records of bucket whose user is username.
func deleteOf(tx kv.Tx, bucket []byte, username string) error {
	var keys [][]byte
	tx.Range(bucket, kv.Range{}, func(k, v []byte) bool {
		var x struct {
			User string `json:"user"`
		}
		if json.Unmarshal(v, &x) == nil && x.User == username {
			keys = append(keys, slices.Clone(k))
		}
		return true
	})
	for _, k := range keys {
		if err := tx.Delete(bucket, k); err != nil {
			return err
		}
	}
	return nil
}

// disownJobs makes the jobs that key, a person or an agent, saved nobody's: a job runs with the rights of
// whoever made it, from its schedule and from an alert, so none may find someone else under that name.
// CreatorName still says whose it was.
func disownJobs(tx kv.Tx, key string) (int, error) {
	var own []JobSchedule
	tx.Range(bucketJobSchedules, kv.Range{}, func(_, v []byte) bool {
		var j JobSchedule
		if json.Unmarshal(v, &j) == nil && j.Creator == key {
			own = append(own, j)
		}
		return true
	})
	for _, j := range own {
		j.Creator, j.CreatorCred, j.Enabled, j.Next = noCreator, "", false, time.Time{}
		j.Version++
		if err := putSchedule(tx, j); err != nil {
			return 0, err
		}
	}
	return len(own), nil
}

// noCreator is the creator of a job whose maker is gone: no principal's key.
const noCreator = "removed"

// forgetAgent takes an agent's credentials out of the store: its tokens, its OAuth grants and their access
// tokens, the links it made, its input requests and its access requests. It returns the hashes of the secrets that went.
func forgetAgent(tx kv.Tx, name string, now, until time.Time) ([]string, error) {
	var names, hashes []string
	tx.Range(bucketTokens, kv.Range{}, func(_, v []byte) bool {
		var t Token
		if json.Unmarshal(v, &t) == nil && t.Agent == name {
			names = append(names, t.Name)
			hashes = append(hashes, retiredHashes(t, now)...)
		}
		return true
	})
	for _, n := range names {
		if err := tx.Delete(bucketTokens, []byte(n)); err != nil {
			return nil, err
		}
	}
	if err := retire(tx, now, until, hashes...); err != nil { // its harness may still send them (retired.go)
		return nil, err
	}
	if err := deleteLinks(tx, func(l AccountLink) bool { return l.Maker == "agent:"+name }); err != nil {
		return nil, err
	}
	if _, err := deleteInputs(tx, func(r InputRequest) bool { return r.Asker == "agent:"+name }); err != nil {
		return nil, err
	}
	if _, err := deleteAccessRequests(tx, func(r AccessRequest) bool { return r.Asker == "agent:"+name }); err != nil {
		return nil, err
	}
	return hashes, deleteGrants(tx, now, func(g Grant) bool { return g.Agent == name })
}
