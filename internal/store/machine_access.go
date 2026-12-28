package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// Machine access: which machines a credential reaches on the SSH channel, and whether it may change
// machines. It is always explicit. AccessAll is every machine, machines added later included, and with
// Everything, as whoever chooses all gives it, every Kubernetes cluster and database too; AccessNamed is only
// the machines named. Anything else, a missing value included, reaches no machine, and so does an empty list
// of names: nothing ever falls back to all.
//
// A named machine can carry an end (MachineUntil): from then on it is not reached, and
// TidyMachineAccess forgets it. A critical machine (Machine.Critical) is reached as any other: the mark
// says only an owner changes it. An owner reaches every machine (AccessEvery); an agent never reaches
// more than its owner, and an OAuth grant never more than its agent.

// Machine access values.
const (
	// AccessAll is every machine, including machines added later.
	AccessAll = "all"
	// AccessNamed is only the machines named.
	AccessNamed = "named"
	// AccessEvery is every machine as an owner reaches them, through no rule. No credential holds it.
	AccessEvery = "every"
)

// MachineAccess is a credential's machine access: Access, the Machines named (with AccessNamed) and when
// the access to a named machine ends (none: it does not).
//
// The names are stored under machine_names. Versions before machine access was explicit read a list
// under machines, where an empty list meant every machine; Older keeps that key holding a name no machine
// can have (NoMachineName), so that such a version, run on this database, reaches no machine with any
// credential. The old key is read only by the one-time move (MigrateMachineAccess).
type MachineAccess struct {
	Access       string               `json:"machine_access,omitempty"`
	Machines     []string             `json:"machine_names,omitempty"`
	MachineUntil map[string]time.Time `json:"machine_until,omitempty"`
	// Everything says of AccessAll that it covers every cluster and database as well, those added later
	// included. Access given before all meant that, and a browser sign-in allowed then, are without it: they
	// cover the machines alone until someone chooses all again.
	Everything bool          `json:"everything,omitempty"`
	Older      olderMachines `json:"machines"`
}

// NoMachineName is the one machine older versions find on every stored credential: MachineName never
// matches it, so it names no machine there is.
const NoMachineName = "(none: upgrade Beacon)"

// olderMachines is the machines key as older versions read it: always written as [NoMachineName],
// whatever the access is, and never read back.
type olderMachines struct{}

var olderMachinesJSON, _ = json.Marshal([]string{NoMachineName})

func (olderMachines) MarshalJSON() ([]byte, error) { return olderMachinesJSON, nil }

func (*olderMachines) UnmarshalJSON([]byte) error { return nil }

// storedBefore is a credential as versions before explicit machine access stored it: the machines it
// named, an empty list meaning every machine. Access is set on everything written since.
type storedBefore struct {
	Access   string   `json:"machine_access"`
	Machines []string `json:"machines"`
}

// AllAccess is every machine, cluster and database: what all gives.
func AllAccess() MachineAccess {
	return MachineAccess{Access: AccessAll, Everything: true}.normal()
}

// AllMachines is every machine, and no cluster or database: what all gave before it covered those.
func AllMachines() MachineAccess {
	return MachineAccess{Access: AccessAll}.normal()
}

// NamedAccess is AccessNamed with names: none of them, no machine.
func NamedAccess(names ...string) MachineAccess {
	return MachineAccess{Access: AccessNamed, Machines: names}.normal()
}

// IsAll reports whether the access covers every machine.
func (a MachineAccess) IsAll() bool { return a.Access == AccessAll || a.Access == AccessEvery }

// IsEverything reports whether the access covers every machine, cluster and database.
func (a MachineAccess) IsEverything() bool {
	return a.IsEvery() || a.Access == AccessAll && a.Everything
}

// IsEvery reports whether the access is an owner's.
func (a MachineAccess) IsEvery() bool { return a.Access == AccessEvery }

// Names reports whether machine is named (whether or not its access has ended: see Live).
func (a MachineAccess) Names(machine string) bool { return slices.Contains(a.Machines, machine) }

// Until is when the access to the named machine ends; zero when it does not.
func (a MachineAccess) Until(machine string) time.Time { return a.MachineUntil[machine] }

// Covers reports whether the access covers machine.
func (a MachineAccess) Covers(machine string) bool {
	return a.IsAll() || a.Names(machine)
}

// None reports whether the access reaches no machine at all.
func (a MachineAccess) None() bool { return !a.IsAll() && len(a.Machines) == 0 }

// Live is the access without the named machines whose access ended at now or before.
func (a MachineAccess) Live(now time.Time) MachineAccess {
	if len(a.MachineUntil) == 0 {
		return a.clone()
	}
	out := a.clone()
	for name, until := range a.MachineUntil {
		if !now.Before(until) {
			out.Machines = slices.DeleteFunc(out.Machines, func(m string) bool { return m == name })
			delete(out.MachineUntil, name)
		}
	}
	return out.normal()
}

// expired lists the named machines whose access ended at now or before.
func (a MachineAccess) expired(now time.Time) []string {
	var out []string
	for name, until := range a.MachineUntil {
		if a.Names(name) && !now.Before(until) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func (a MachineAccess) clone() MachineAccess {
	return MachineAccess{Access: a.Access, Everything: a.Everything, Machines: slices.Clone(a.Machines), MachineUntil: maps.Clone(a.MachineUntil)}
}

// normal sorts and compacts the names and keeps ends only for named machines; all names none, since it
// covers every machine. A missing access becomes AccessNamed: what is written is always explicit, and a
// write without names reaches nothing.
func (a MachineAccess) normal() MachineAccess {
	out := a.clone()
	if out.Access == "" {
		out.Access = AccessNamed
	}
	out.Everything = out.Everything && out.Access == AccessAll
	if out.IsAll() {
		out.Machines, out.MachineUntil = nil, nil
	}
	out.Machines = compactNames(out.Machines)
	for name, until := range out.MachineUntil {
		if !out.Names(name) || until.IsZero() {
			delete(out.MachineUntil, name)
		}
	}
	if len(out.MachineUntil) == 0 {
		out.MachineUntil = nil
	} else {
		for name, until := range out.MachineUntil {
			out.MachineUntil[name] = until.UTC()
		}
	}
	return out
}

// check refuses an access a credential may not hold: AccessEvery, an unknown value, a bad machine name.
func (a MachineAccess) check() error {
	switch a.Access {
	case AccessAll, AccessNamed:
	default:
		return fmt.Errorf("machine access %q: it is %s or %s", a.Access, AccessAll, AccessNamed)
	}
	for _, m := range a.Machines {
		if !MachineName.MatchString(m) {
			return fmt.Errorf("machine %q: names are lower case letters, digits and dashes", m)
		}
	}
	return nil
}

// Within reports whether a gives nothing beyond b: every machine a covers, b covers as long or longer, and
// every cluster and database when a covers those.
func (a MachineAccess) Within(b MachineAccess) bool {
	switch {
	case b.IsEvery():
		return true
	case a.IsEvery():
		return false
	case a.IsAll() && !b.IsAll(), a.IsEverything() && !b.IsEverything():
		return false
	}
	for _, m := range a.Machines {
		if b.IsAll() {
			continue
		}
		if !b.Names(m) {
			return false
		}
		if ub := b.Until(m); !ub.IsZero() {
			if ua := a.Until(m); ua.IsZero() || ua.After(ub) {
				return false
			}
		}
	}
	return true
}

// IntersectAccess is what every layer covers: an agent's access within its owner's, a grant's within
// its agent's. Named machines carry the earliest end any layer gives them.
func IntersectAccess(layers ...MachineAccess) MachineAccess {
	if len(layers) == 0 {
		return NamedAccess()
	}
	out := MachineAccess{Access: AccessEvery, Everything: !slices.ContainsFunc(layers, func(l MachineAccess) bool { return !l.IsEverything() })}
	for _, l := range layers {
		switch {
		case l.IsEvery():
		case l.IsAll() && out.Access != AccessNamed:
			out.Access = AccessAll
		default:
			out.Access = AccessNamed
		}
	}
	var names []string
	for _, l := range layers {
		names = append(names, l.Machines...)
	}
	for _, m := range compactNames(names) {
		var until time.Time
		covered := true
		for _, l := range layers {
			if !l.Covers(m) {
				covered = false
				break
			}
			if u := l.Until(m); l.Names(m) && !u.IsZero() && (until.IsZero() || u.Before(until)) {
				until = u
			}
		}
		if !covered {
			continue
		}
		out.Machines = append(out.Machines, m)
		if !until.IsZero() {
			if out.MachineUntil == nil {
				out.MachineUntil = map[string]time.Time{}
			}
			out.MachineUntil[m] = until
		}
	}
	if out.IsAll() {
		out.Machines, out.MachineUntil = nil, nil
	}
	out.Everything = out.Everything && out.Access == AccessAll
	return out
}

// String is the access for the audit log and the command line: every machine, everything (all machines,
// clusters and databases), all (machines alone), named box, db (until …), none.
func (a MachineAccess) String() string {
	var names []string
	for _, m := range a.Machines {
		if u := a.Until(m); !u.IsZero() {
			m += " (until " + u.UTC().Format("2006-01-02 15:04Z") + ")"
		}
		names = append(names, m)
	}
	switch {
	case a.IsEvery():
		return "every machine"
	case a.IsEverything():
		return "everything"
	case a.IsAll():
		return "all"
	case len(names) == 0:
		return "none"
	}
	return "named " + strings.Join(names, ", ")
}

// ---- the machines a list names, as the command line writes them

// ParseMachineList reads a machine access as the command line writes it: all, none, or names, separated
// by commas, each optionally with @END, when its access ends: a duration (72h, 30d) from now, a date
// (2026-12-31) or a time (RFC 3339), or never. all covers every machine, cluster and database (AllAccess),
// and names after it add nothing.
// Forever holds the names given @never.
func ParseMachineList(text string, now time.Time) (access MachineAccess, forever []string, err error) {
	access = MachineAccess{Access: AccessNamed}
	for _, item := range strings.Split(text, ",") {
		item = strings.TrimSpace(item)
		name, end, hasEnd := strings.Cut(item, "@")
		switch {
		case item == "":
			continue
		case item == "all":
			access.Access, access.Everything = AccessAll, true
			continue
		case item == "none":
			continue
		case !MachineName.MatchString(name):
			return MachineAccess{}, nil, fmt.Errorf("machine %q: names are lower case letters, digits and dashes", name)
		}
		access.Machines = append(access.Machines, name)
		if !hasEnd {
			continue
		}
		if end == "never" {
			forever = append(forever, name)
			continue
		}
		until, err := ParseEnd(end, now)
		if err != nil {
			return MachineAccess{}, nil, fmt.Errorf("machine %s: %w", name, err)
		}
		if access.MachineUntil == nil {
			access.MachineUntil = map[string]time.Time{}
		}
		access.MachineUntil[name] = until
	}
	return access.normal(), compactNames(forever), nil
}

// ParseEnd reads when a named machine's access, or an agent, ends, as the command line writes it: a duration
// from now, a date or a time.
func ParseEnd(text string, now time.Time) (time.Time, error) {
	if d, ok := strings.CutSuffix(text, "d"); ok {
		if n, err := strconv.Atoi(d); err == nil && n > 0 {
			return now.Add(time.Duration(n) * 24 * time.Hour).UTC(), nil
		}
	}
	if d, err := time.ParseDuration(text); err == nil {
		if d < time.Hour {
			return time.Time{}, errors.New("the access ends at least an hour from now")
		}
		return now.Add(d).UTC(), nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00", time.DateOnly} {
		if t, err := time.Parse(layout, text); err == nil {
			if !t.After(now) {
				return time.Time{}, errors.New("the access must end in the future")
			}
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("%s: write the end as a duration (72h, 30d), a date (2026-12-31), a time (RFC 3339) or never", text)
}

// KeepEnds gives every machine named in a and in before the end it had in before, unless a gives it
// another or forever names it: a change that keeps a machine keeps its end.
func KeepEnds(a, before MachineAccess, forever ...string) MachineAccess {
	out := a.clone()
	for _, m := range out.Machines {
		if _, given := out.MachineUntil[m]; given || !before.Names(m) || before.Until(m).IsZero() || slices.Contains(forever, m) {
			continue
		}
		if out.MachineUntil == nil {
			out.MachineUntil = map[string]time.Time{}
		}
		out.MachineUntil[m] = before.Until(m)
	}
	return out.normal()
}

// ---- the move to explicit machine access, and named machines whose access ended

// metaMachineAccess marks the one-time move to explicit machine access as done.
var metaMachineAccess = []byte("machine_access_explicit")

// MachineAccessChange is one credential, or one rule, whose machine access Beacon changed by itself:
// Kind is token, agent, grant, account or rule, Name the token's, agent's or person's name, the grant's
// ID or the rule's, and Access what it is now.
type MachineAccessChange struct {
	Kind   string
	Name   string
	Access MachineAccess
	Ended  []string // TidyMachineAccess: the named machines whose access ended
}

// migratedAccess is the explicit access of a credential stored as raw before access was explicit. A list
// that holds NoMachineName was written since, and read by an older version: it reaches no machine.
func migratedAccess(raw []byte) (MachineAccess, error) {
	var old storedBefore
	if err := json.Unmarshal(raw, &old); err != nil {
		return MachineAccess{}, err
	}
	switch {
	case slices.Contains(old.Machines, NoMachineName):
		return NamedAccess(), nil
	case len(old.Machines) == 0: // an empty list used to reach every machine
		return AllMachines(), nil
	}
	return NamedAccess(old.Machines...), nil
}

// MigrateMachineAccess makes the machine access of credentials from before it was explicit explicit,
// once, so that what each reaches stays as it was: a token of its own with people's scopes, an agent or an
// OAuth grant that named no machines (which reached every machine) gets access to all machines; one
// that named machines keeps them. Tokens of machines and services reach no machine, as before. Each change is in the audit log, in the same transaction; a database moved
// already is left alone.
func (s *Store) MigrateMachineAccess() ([]MachineAccessChange, error) {
	var out []MachineAccessChange
	now := s.now().UTC()
	s.tokenMu.Lock()
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		out = nil
		if tx.Get(bucketMeta, metaMachineAccess) != nil {
			return nil
		}
		// The audit entries are written after the walks.
		var entries []*events.Event
		record := func(c MachineAccessChange) {
			out = append(out, c)
			detail := "machine access made explicit: " + c.Access.String()
			entries = append(entries, &events.Event{Time: now, Actor: "beacon", Via: "migration", Action: "machine_access_migrate",
				Object: c.Kind + ":" + c.Name, Detail: detail})
		}
		type put struct {
			bucket, key []byte
			v           any
		}
		var puts []put
		var fail error
		tx.Range(bucketTokens, kv.Range{}, func(k, v []byte) bool {
			var t Token
			if fail = json.Unmarshal(v, &t); fail != nil {
				return false
			}
			if t.Agent != "" || t.Access != "" {
				return true
			}
			people := slices.ContainsFunc(t.Scopes, func(sc string) bool { return slices.Contains(PeopleScopes, sc) })
			if !people { // a machine's or a service's token: it never reached a machine
				t.MachineAccess = NamedAccess()
			} else {
				if t.MachineAccess, fail = migratedAccess(v); fail != nil {
					return false
				}
				record(MachineAccessChange{Kind: "token", Name: t.Name, Access: t.MachineAccess})
			}
			puts = append(puts, put{bucketTokens, bytesClone(k), t})
			return true
		})
		if fail != nil {
			return fail
		}
		tx.Range(bucketAgents, kv.Range{}, func(k, v []byte) bool {
			var a Agent
			if fail = json.Unmarshal(v, &a); fail != nil {
				return false
			}
			if a.Access != "" {
				return true
			}
			if a.MachineAccess, fail = migratedAccess(v); fail != nil {
				return false
			}
			puts = append(puts, put{bucketAgents, bytesClone(k), a})
			record(MachineAccessChange{Kind: "agent", Name: a.Name, Access: a.MachineAccess})
			return true
		})
		if fail != nil {
			return fail
		}
		tx.Range(bucketGrants, kv.Range{}, func(k, v []byte) bool {
			var g Grant
			if fail = json.Unmarshal(v, &g); fail != nil {
				return false
			}
			if g.Access != "" {
				return true
			}
			if g.MachineAccess, fail = migratedAccess(v); fail != nil {
				return false
			}
			puts = append(puts, put{bucketGrants, bytesClone(k), g})
			record(MachineAccessChange{Kind: "grant", Name: g.ID, Access: g.MachineAccess})
			return true
		})
		if fail != nil {
			return fail
		}
		for _, p := range puts {
			b, err := json.Marshal(p.v)
			if err != nil {
				return err
			}
			if err := tx.Put(p.bucket, p.key, b); err != nil {
				return err
			}
		}
		for _, e := range entries {
			if err := s.audit.AppendTx(raw, e); err != nil {
				return err
			}
		}
		return tx.Put(bucketMeta, metaMachineAccess, []byte(now.Format(time.RFC3339Nano)))
	})
	s.tokenMu.Unlock()
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		if err := s.RefreshTokens(); err != nil {
			return out, err
		}
	}
	return out, nil
}

// TidyMachineAccess forgets the named machines whose access ended at now or before, on every access rule
// (a token's, an agent's and a person's own among them) and OAuth grant, and records each change in the
// audit log in the same transaction.
// Their access ended when the time came, whether or not this has run; this keeps what is shown and
// stored in step.
func (s *Store) TidyMachineAccess(now time.Time) ([]MachineAccessChange, error) {
	var out []MachineAccessChange
	s.tokenMu.Lock()
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		out = nil
		type put struct {
			bucket, key []byte
			v           any
		}
		var puts []put
		// The audit entries are written after the walks.
		var entries []*events.Event
		tidy := func(bucket, key []byte, kind, name string, a *MachineAccess, v any) bool {
			ended := a.expired(now)
			if len(ended) == 0 {
				return true
			}
			*a = a.Live(now)
			puts = append(puts, put{bucket, bytesClone(key), v})
			c := MachineAccessChange{Kind: kind, Name: name, Access: *a, Ended: ended}
			out = append(out, c)
			entries = append(entries, &events.Event{Time: now.UTC(), Actor: "beacon", Via: "ssh", Action: "machine_access_end",
				Object: kind + ":" + name, Detail: "access ended to " + strings.Join(ended, ", ") + "; now " + a.String()})
			return true
		}
		var gone [][]byte     // subjects' own rules left with no machine
		var narrowed []string // agents whose own machines these were
		for _, r := range accessRules(tx) {
			var ended []string
			for m, u := range r.MachineUntil {
				if !now.Before(u) {
					ended = append(ended, m)
				}
			}
			if len(ended) == 0 {
				continue
			}
			slices.Sort(ended)
			r.Machines.Names = slices.DeleteFunc(r.Machines.Names, func(m string) bool { return slices.Contains(ended, m) })
			for _, m := range ended {
				delete(r.MachineUntil, m)
			}
			kind, name := ruleOwner(r)
			if kind == "agent" {
				narrowed = append(narrowed, name)
			}
			access := ruleAccess(r)
			switch {
			case r.Direct() && access.None():
				gone = append(gone, []byte(r.ID))
			case r.Machines.Empty():
				r.Disabled = true // a rule left selecting nothing stays, switched off, for people to see
				puts = append(puts, put{bucketAccessRules, []byte(r.ID), r})
			default:
				puts = append(puts, put{bucketAccessRules, []byte(r.ID), r})
			}
			out = append(out, MachineAccessChange{Kind: kind, Name: name, Access: access, Ended: ended})
			detail := "access ended to " + strings.Join(ended, ", ")
			if r.Direct() {
				detail += "; now " + access.String()
			}
			entries = append(entries, &events.Event{Time: now.UTC(), Actor: "beacon", Via: "ssh", Action: "machine_access_end",
				Object: kind + ":" + name, Detail: detail})
		}
		for _, k := range gone {
			if err := tx.Delete(bucketAccessRules, k); err != nil {
				return err
			}
		}
		for _, name := range narrowed { // a form that still names the machine would give it back, for good
			if a, ok := getAgent(tx, name); ok {
				a.Version++
				if err := putAgent(tx, a); err != nil {
					return err
				}
			}
		}
		tx.Range(bucketGrants, kv.Range{}, func(k, v []byte) bool {
			g := new(Grant)
			if json.Unmarshal(v, g) != nil {
				return true
			}
			return tidy(bucketGrants, k, "grant", g.ID, &g.MachineAccess, g)
		})
		for _, p := range puts {
			b, err := json.Marshal(p.v)
			if err != nil {
				return err
			}
			if err := tx.Put(p.bucket, p.key, b); err != nil {
				return err
			}
		}
		for _, e := range entries {
			if err := s.audit.AppendTx(raw, e); err != nil {
				return err
			}
		}
		return nil
	})
	s.tokenMu.Unlock()
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(out, func(c MachineAccessChange) bool { return c.Kind == "token" }) {
		if err := s.RefreshTokens(); err != nil {
			return out, err
		}
	}
	return out, nil
}

// Summary says in a sentence which machines the access covers, for the API's readers.
func (a MachineAccess) Summary() string {
	var names []string
	for _, m := range a.Machines {
		if u := a.Until(m); !u.IsZero() {
			m += " (until " + u.UTC().Format("2006-01-02 15:04 UTC") + ")"
		}
		names = append(names, m)
	}
	switch {
	case a.IsEvery():
		return "every machine, as an owner"
	case a.IsEverything():
		return "all machines, clusters and databases, including those added later"
	case a.IsAll():
		return "all machines, including machines added later"
	case len(names) == 0:
		return "no machines"
	}
	return "only the machines named: " + strings.Join(names, ", ")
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
