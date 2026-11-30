package store

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// A machine marked critical is reached only by rules that name it, and an agent's or a token's rule
// names a critical machine for CriticalGrantTTL unless an owner says otherwise. Names given while the
// machine was not critical, by whoever could give them then, would otherwise become critical names with
// no end: when a machine becomes critical, every rule that names it for an agent or a token, and every
// OAuth grant that names it, keeps it until now + CriticalGrantTTL at the latest, each change in the audit
// log in the same transaction. A shorter end stays. Rules for people alone are not changed: an owner
// names critical machines for people.

// keyedPut is a record to write after a walk: a PostgreSQL transaction runs no other statement while a
// Range has its rows open.
type keyedPut struct {
	bucket, key []byte
	v           any
}

// forCredentials reports whether a rule gives access to an agent or a token.
func (r AccessRule) forCredentials() bool {
	return slices.ContainsFunc(r.Subjects, func(s Subject) bool { return s.Kind == SubjectAgent || s.Kind == SubjectToken })
}

// ruleOwner names a rule for the audit log and the chat: the subject whose own rule it is
// (token:NAME, agent:NAME, user:NAME), or rule:ID.
func ruleOwner(r AccessRule) (kind, name string) {
	if r.Origin != "" {
		kind, name, _ = strings.Cut(r.Origin, ":")
		if kind == "user" {
			kind = "account"
		}
		return kind, name
	}
	return "rule", r.ID
}

// criticalEnds works out, in tx, the ends that machine's becoming critical at now gives the rules and
// grants that name it: the records to write, their audit entries, and whether a token's rule is among
// them.
func criticalEnds(tx kv.Tx, machine string, now time.Time, actor, via string) (puts []keyedPut, entries []*events.Event, tokens bool) {
	until := now.Add(CriticalGrantTTL).UTC()
	for _, r := range accessRules(tx) {
		if !slices.Contains(r.Machines.Names, machine) || !r.forCredentials() {
			continue
		}
		if u := r.MachineUntil[machine]; !u.IsZero() && !u.After(until) {
			continue
		}
		if r.MachineUntil == nil {
			r.MachineUntil = map[string]time.Time{}
		}
		r.MachineUntil[machine] = until
		puts = append(puts, keyedPut{bucketAccessRules, []byte(r.ID), r})
		kind, name := ruleOwner(r)
		detail := "machine " + machine + " marked critical: access to it ends " + until.Format(time.RFC3339)
		if r.Origin != "" {
			detail += "; now " + ruleAccess(r).String()
		}
		entries = append(entries, &events.Event{Time: now.UTC(), Actor: actor, Via: via, Action: "machine_access_critical", Object: kind + ":" + name, Detail: detail})
		tokens = tokens || kind == "token"
	}
	tx.Range(bucketGrants, kv.Range{}, func(k, v []byte) bool {
		g := new(Grant)
		if json.Unmarshal(v, g) != nil || !g.Names(machine) {
			return true
		}
		if u := g.Until(machine); !u.IsZero() && !u.After(until) {
			return true
		}
		if g.MachineUntil == nil {
			g.MachineUntil = map[string]time.Time{}
		}
		g.MachineUntil[machine] = until
		puts = append(puts, keyedPut{bucketGrants, bytesClone(k), g})
		entries = append(entries, &events.Event{Time: now.UTC(), Actor: actor, Via: via, Action: "machine_access_critical", Object: "grant:" + g.ID,
			Detail: "machine " + machine + " marked critical: access to it ends " + until.Format(time.RFC3339) + "; now " + g.String()})
		return true
	})
	return puts, entries, tokens
}

// endCriticalNames gives the rules and grants that name machine, just marked critical, their ends, in
// tx, and reports whether a token's rule changed.
func (s *Store) endCriticalNames(tx kv.Tx, raw *sql.Tx, machine string, now time.Time, actor, via string) (bool, error) {
	puts, entries, tokens := criticalEnds(tx, machine, now, actor, via)
	for _, p := range puts {
		b, err := json.Marshal(p.v)
		if err != nil {
			return false, err
		}
		if err := tx.Put(p.bucket, p.key, b); err != nil {
			return false, err
		}
	}
	for _, e := range entries {
		if err := s.audit.AppendTx(raw, e); err != nil {
			return false, err
		}
	}
	return tokens, nil
}

// NamedOn lists the rules for agents and tokens, and the OAuth grants, that name machine, by kind and
// name: for the chat when a machine becomes critical. A subject's own rule is listed as that subject; any
// other rule by its name.
func (s *Store) NamedOn(machine string) []MachineAccessChange {
	var out []MachineAccessChange
	_ = s.db.View(func(tx kv.Tx) error {
		for _, r := range accessRules(tx) {
			if !slices.Contains(r.Machines.Names, machine) || !r.forCredentials() {
				continue
			}
			kind, name := ruleOwner(r)
			if r.Origin == "" {
				name = r.Name
			}
			out = append(out, MachineAccessChange{Kind: kind, Name: name, Access: ruleAccess(r)})
		}
		tx.Range(bucketGrants, kv.Range{}, func(_, v []byte) bool {
			var g Grant
			if json.Unmarshal(v, &g) == nil && g.Names(machine) {
				out = append(out, MachineAccessChange{Kind: "grant", Name: g.ID, Access: g.MachineAccess})
			}
			return true
		})
		return nil
	})
	slices.SortFunc(out, func(a, b MachineAccessChange) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Name, b.Name))
	})
	return out
}
