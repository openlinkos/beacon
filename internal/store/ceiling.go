package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// What a principal may decide, and what it may give. One rule serves people and agents: what someone may
// do follows from their role and what they were granted, never from being an agent, and nobody gives more
// than they hold. To guard an operation, ask in this order:
//
//   - Principal.Has(scope): may it do this at all. An agent's scopes are its role's within its owner's
//     role, read afresh on every request, so nothing more is asked of an agent than of a person.
//   - Principal.Administers(): where only an owner decides (critical machines, clusters and databases,
//     the owner role, the vault's administration, someone else's sign-in).
//   - Reach.GivesRole, Reach.Gives and Reach.GivesAccess: the ceiling of what it gives others.
//   - Reach.MovesMachine, MovesCluster, MovesDatabase and MovesGroup: the same ceiling for a change of what
//     rules select by, labels and groups.
//   - Principal.PersonOnly(): for the few things that stay a person's own.
//
// Principal.Owner stays a question about people: an owner reaches every machine, an agent never does
// without a rule of its own.

// Administers reports whether the principal decides what only an owner decides: a person whose role is
// owner, or an agent with the owner preset whose person is an enabled owner; signed in through OAuth, only
// when that sign-in was allowed the owner preset too. It is false for a custom agent whatever its scopes,
// for an owner-preset agent of anyone below owner (it does what its person's role allows), and for a token
// of its own. It says nothing of machines, clusters and databases: an agent that administers still reaches
// only what its rules name (Covers, Allows, CoversCluster, CoversDatabase).
func (p Principal) Administers() bool { return p.owner && p.ActsForPerson() }

// ActsForPerson reports whether the principal is a person or someone's agent, not a token of its own (a
// machine's, or one from before accounts), which has no person behind it to answer for what it does.
func (p Principal) ActsForPerson() bool { return p.User != "" }

// ErrPersonOnly refuses an agent or a token what stays a person's own, whatever its role: their sign-in
// (password, second factors, passkeys, email address and codes, console sessions, remembered devices and
// extensions, preferences, favourites), consent for an OAuth client, and what needs someone at a browser or
// their own client. The API answers it with 403 and the code auth.person_required.
var ErrPersonOnly = errors.New("only a person does this, signed in with their own account; an agent or a token cannot")

// PersonOnly is nil for a person, and ErrPersonOnly for an agent and for a token of its own.
func (p Principal) PersonOnly() error {
	if p.Person() {
		return nil
	}
	return ErrPersonOnly
}

// ErrNotHeld means a role gives a scope that whoever would give the role does not hold.
var ErrNotHeld = errors.New("the role gives more than you hold")

// MayGiveScope reports whether the principal may give an agent scope: it holds it. An agent that administers
// holds no machines:ssh while it reaches no machine, though its role has it, and may give it all the same:
// the machines are held to its reach apart (Reach).
func (p Principal) MayGiveScope(scope string) bool {
	return p.Has(scope) || scope == "machines:ssh" && p.Administers()
}

// ReadsEveryRecord reports whether the principal reads the records of every machine, cluster and database,
// whatever it reaches: a person who is an owner, and whoever holds AuditScope.
func (p Principal) ReadsEveryRecord() bool { return p.IsEvery() || p.Has(AuditScope) }

// GivesScope reports whether the principal may give an agent scope: nil, ErrNotHeld or ErrBeyondReach.
// AuditScope reads the records of everything there is and will be, so an agent that administers and does not
// hold it gives it only when it reaches everything itself, as it gives the owner role.
func (r Reach) GivesScope(scope string) error {
	if scope == AuditScope && !r.p.Has(AuditScope) && r.p.Administers() {
		every := MachineSelector{All: true}
		if err := r.Gives(AccessRule{Machines: every, Clusters: every, Databases: every}); err != nil {
			return fmt.Errorf("%s reads every record, and you give it once a person gives you access to all machines, clusters and databases: %w", scope, err)
		}
		return nil
	}
	if !r.p.MayGiveScope(scope) {
		return fmt.Errorf("%w: %s", ErrNotHeld, scope)
	}
	return nil
}

// ErrBeyondReach means whoever would give access to machines, clusters or databases does not have it.
var ErrBeyondReach = errors.New("you cannot give access beyond your own")

// Reach is the machines, clusters and databases a principal may give others: what it may use itself. It is
// read once (Store.Reach) and asked without the database, so that it serves inside a transaction, a
// RuleCheck among them.
type Reach struct {
	p         Principal
	machines  map[string]Machine
	clusters  map[string]Cluster
	databases map[string]Database
	groups    []MachineGroup
	rules     []AccessRule // every rule there is, whoever its subjects are
}

// Reach reads what p may give others now.
func (s *Store) Reach(p Principal) Reach {
	var r Reach
	_ = s.db.View(func(tx kv.Tx) error {
		r = reachIn(tx, p)
		return nil
	})
	return r
}

func reachIn(tx kv.Tx, p Principal) Reach {
	r := Reach{p: p, machines: map[string]Machine{}, clusters: map[string]Cluster{}, databases: map[string]Database{},
		groups: machineGroups(tx), rules: accessRules(tx)}
	ms, _ := machineFacts(tx)
	for _, m := range ms {
		r.machines[m.Name] = m
	}
	for _, c := range clusters(tx) {
		r.clusters[c.Name] = c
	}
	for _, d := range databases(tx) {
		r.databases[d.Name] = d
	}
	return r
}

// Gives reports whether the principal may give what rule gives, whoever its subjects are: nil, or
// ErrBeyondReach with what is beyond it. An owner may give everything. Anyone else holds the scope that
// uses it (machines:ssh for machines and databases, kubernetes:access for clusters) and, in each of its
// layers (an agent's own rules and its person's), live rules that select no less, as no fewer accounts and
// for no shorter time:
//
//   - what the rule names, a rule that selects it in any way;
//   - a group, a rule on that group, one above it, or everything: what joins the group later counts;
//   - a label, a rule on that label or everything;
//   - everything, a rule on everything;
//   - every account (none named), a rule on every account.
//
// An agent signed in through OAuth is held to its sign-in's consent too: it gives a cluster only when the
// consent covered them (takesClusters), and where the consent named machines, no more than those and no
// database. A rule that is switched off or begins later is held to the same; whether its subjects may be given
// anything is not asked.
func (r Reach) Gives(rule AccessRule) error {
	p := r.p
	if p.Owner() {
		return nil
	}
	if !rule.Machines.Empty() {
		if !p.Has("machines:ssh") {
			return fmt.Errorf("%w: you use no machine", ErrBeyondReach)
		}
		if err := r.givesMachines(rule); err != nil {
			return err
		}
	}
	if !rule.Clusters.Empty() {
		if !p.Has(ClusterKubeScope) {
			return fmt.Errorf("%w: you use no cluster", ErrBeyondReach)
		}
		if !p.takesClusters() {
			return fmt.Errorf("%w: your sign-in covers no cluster; once you have access to all machines, clusters and databases, sign in again", ErrBeyondReach)
		}
		err := r.gives("cluster", rule.Clusters, nil, func(string) time.Time { return rule.ValidUntil }, func(x AccessRule, name string) bool {
			c, ok := r.clusters[name]
			if !ok {
				c = Cluster{Name: name} // named before it is added, or after it was removed
			}
			return x.SelectsCluster(c, p.facts, p.at)
		}, func(x AccessRule) (MachineSelector, []string) { return x.Clusters, nil })
		if err != nil {
			return err
		}
	}
	if !rule.Databases.Empty() {
		if !p.Has("machines:ssh") || p.namedCeiling {
			return fmt.Errorf("%w: you use no database", ErrBeyondReach)
		}
		return r.gives("database", rule.Databases, rule.DatabaseAccounts, func(string) time.Time { return rule.ValidUntil }, func(x AccessRule, name string) bool {
			d, ok := r.databases[name]
			if !ok {
				d = Database{Name: name}
			}
			return x.SelectsDatabase(d, p.facts)
		}, func(x AccessRule) (MachineSelector, []string) { return x.Databases, x.DatabaseAccounts })
	}
	return nil
}

// GivesAccess is Gives for a subject's own machine access, which lets it use its machines as every account,
// and with Everything every cluster and every database.
func (r Reach) GivesAccess(a MachineAccess) error {
	more := MachineSelector{All: a.IsEverything()}
	return r.Gives(AccessRule{Machines: MachineSelector{All: a.IsAll(), Names: a.Machines}, MachineUntil: a.MachineUntil, Clusters: more, Databases: more})
}

// Why GivesRole refuses, besides ErrNotHeld.
var (
	// ErrOwnerRole means the role is owner, which reaches everything and changes what is critical.
	ErrOwnerRole = errors.New("the owner role reaches every machine and changes core ones; only an owner, their agent with the owner role, or beacon on the host, gives it or acts on an owner")
	// ErrRoleReach means someone with the role reaches what whoever would give it does not.
	ErrRoleReach = errors.New("whoever has it reaches more than you do")
)

// GivesRole reports whether the principal may give someone role, or act on a person who has it. An owner may
// give every role. Anyone else holds every scope the role gives (ErrNotHeld), and reaches all that the role
// brings with it (ErrRoleReach): everything, for RoleAuditor, which reads the records of everything
// (GivesScope); every machine as every account when the role uses machines, since its holder may be given any; what the rules that name one of subjects give (Subject.Key; everyone, for whoever
// is yet to join), as far as the role uses it; and for the owner role, which only who administers gives
// (ErrOwnerRole), every cluster and database too. Whether it manages people at all (accounts:write) is asked
// besides.
func (r Reach) GivesRole(role string, subjects ...string) error {
	p := r.p
	scopes := RoleScopes(role)
	for _, sc := range scopes {
		if role == "owner" && sc == AuditScope && !p.Administers() {
			continue // refused below, as the owner role is
		}
		switch err := r.GivesScope(sc); {
		case errors.Is(err, ErrBeyondReach):
			return roleReach(err)
		case err != nil:
			return err
		}
	}
	if role == "owner" && !p.Administers() {
		return ErrOwnerRole
	}
	if p.Owner() {
		return nil
	}
	every := MachineSelector{All: true}
	if role == "owner" {
		return roleReach(r.Gives(AccessRule{Machines: every, Clusters: every, Databases: every}))
	}
	machines, clusters := slices.Contains(scopes, "machines:ssh"), slices.Contains(scopes, ClusterKubeScope)
	if machines {
		if err := r.Gives(AccessRule{Machines: every}); err != nil {
			return roleReach(err)
		}
	}
	return roleReach(r.givesRules(func(x AccessRule) AccessRule {
		if !x.Matches(subjects...) {
			return AccessRule{}
		}
		if !machines {
			x.Machines, x.Databases = MachineSelector{}, MachineSelector{}
		}
		if !clusters {
			x.Clusters = MachineSelector{}
		}
		return x
	}))
}

func roleReach(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrRoleReach, err)
}

// GivesSubject reports whether the principal may give what every rule that names subject gives: what
// joining a group, or a credential of an agent, brings with it.
func (r Reach) GivesSubject(subject Subject) error {
	return r.givesRules(func(x AccessRule) AccessRule {
		if !x.Matches(subject.Key()) {
			return AccessRule{}
		}
		return x
	})
}

// givesRules is Gives of what part takes of every rule that applies or may apply yet: switched on, not
// ended, those that begin later among them.
func (r Reach) givesRules(part func(AccessRule) AccessRule) error {
	for _, x := range r.rules {
		if x.Disabled || !x.ValidUntil.IsZero() && !r.p.at.Before(x.ValidUntil) {
			continue
		}
		if err := r.Gives(part(x)); err != nil {
			return err
		}
	}
	return nil
}

// MovesMachine reports whether the principal may change a machine's labels and groups from before's to
// after's: nil, or ErrBeyondReach. A rule that selects after by them and did not select before gives the
// machine to its subjects, whoever they are, so the principal must be able to give it as that rule does. A
// new machine's before has its name alone.
func (r Reach) MovesMachine(before, after Machine) error {
	return r.moves(func(x AccessRule, was, is MachineFacts) AccessRule {
		if x.Selects(before, was, r.p.at) || !x.Selects(after, is, r.p.at) {
			return AccessRule{}
		}
		return AccessRule{Machines: MachineSelector{Names: []string{after.Name}}, Accounts: x.Accounts}
	}, r.groups)
}

// MovesCluster is MovesMachine for a cluster.
func (r Reach) MovesCluster(before, after Cluster) error {
	return r.moves(func(x AccessRule, was, is MachineFacts) AccessRule {
		if x.SelectsCluster(before, was, r.p.at) || !x.SelectsCluster(after, is, r.p.at) {
			return AccessRule{}
		}
		return AccessRule{Clusters: MachineSelector{Names: []string{after.Name}}}
	}, r.groups)
}

// MovesDatabase is MovesMachine for a database.
func (r Reach) MovesDatabase(before, after Database) error {
	return r.moves(func(x AccessRule, was, is MachineFacts) AccessRule {
		if x.SelectsDatabase(before, was) || !x.SelectsDatabase(after, is) {
			return AccessRule{}
		}
		return AccessRule{Databases: MachineSelector{Names: []string{after.Name}}, DatabaseAccounts: x.DatabaseAccounts}
	}, r.groups)
}

// MovesGroup is MovesMachine for a machine group saved as g: under another group, what is in it and under it
// is selected by the rules on that one, and on those above it.
func (r Reach) MovesGroup(g MachineGroup) error {
	groups := append(slices.DeleteFunc(slices.Clone(r.groups), func(o MachineGroup) bool { return o.ID == g.ID }), g)
	return r.moves(func(x AccessRule, was, is MachineFacts) AccessRule {
		more := AccessRule{Accounts: x.Accounts, DatabaseAccounts: x.DatabaseAccounts}
		for _, m := range r.machines {
			if !x.Selects(m, was, r.p.at) && x.Selects(m, is, r.p.at) {
				more.Machines.Names = append(more.Machines.Names, m.Name)
			}
		}
		for _, c := range r.clusters {
			if !x.SelectsCluster(c, was, r.p.at) && x.SelectsCluster(c, is, r.p.at) {
				more.Clusters.Names = append(more.Clusters.Names, c.Name)
			}
		}
		for _, d := range r.databases {
			if !x.SelectsDatabase(d, was) && x.SelectsDatabase(d, is) {
				more.Databases.Names = append(more.Databases.Names, d.Name)
			}
		}
		return more
	}, groups)
}

// moves reports whether the principal may give what each rule selects anew, as part says of the rule with
// the groups there are and with those there are to be.
func (r Reach) moves(part func(x AccessRule, was, is MachineFacts) AccessRule, groups []MachineGroup) error {
	if r.p.Owner() {
		return nil
	}
	was, is := MachineFacts{Descendants: GroupDescendants(r.groups)}, MachineFacts{Descendants: GroupDescendants(groups)}
	err := r.givesRules(func(x AccessRule) AccessRule {
		more := part(x, was, is)
		more.ValidUntil = x.ValidUntil
		return more
	})
	if err != nil {
		return fmt.Errorf("with these labels and groups an access rule would give more than you may: %w", err)
	}
	return nil
}

func (r Reach) givesMachines(rule AccessRule) error {
	p := r.p
	if p.namedCeiling { // an OAuth sign-in whose consent named machines
		if rule.Machines.All || len(rule.Machines.Groups)+len(rule.Machines.Labels) > 0 {
			return fmt.Errorf("%w: your sign-in names the machines you use", ErrBeyondReach)
		}
		for _, m := range rule.Machines.Names {
			one := MachineAccess{Access: AccessNamed, Machines: []string{m}}
			if end := rule.end(m); !end.IsZero() {
				one.MachineUntil = map[string]time.Time{m: end}
			}
			if !one.Within(p.MachineAccess) {
				return fmt.Errorf("%w: machine %s%s", ErrBeyondReach, m, untilWords(rule.end(m)))
			}
		}
	}
	return r.gives("machine", rule.Machines, rule.Accounts, rule.end, func(x AccessRule, name string) bool {
		m, ok := r.machines[name]
		if !ok {
			m = Machine{Name: name} // named before it is enrolled
		}
		return x.Selects(m, p.facts, p.at)
	}, func(x AccessRule) (MachineSelector, []string) { return x.Machines, x.Accounts })
}

// gives reports whether every layer gives what sel selects, as accounts (none: every one) and until end of
// a name ("" for a group, a label and everything). selects says whether a rule selects a name; part is the
// rule's selector and accounts of the kind.
func (r Reach) gives(kind string, sel MachineSelector, accounts []string, end func(string) time.Time,
	selects func(AccessRule, string) bool, part func(AccessRule) (MachineSelector, []string)) error {
	// covered reports whether every layer has, for each account, a live rule that match accepts, as long.
	covered := func(name string, match func(AccessRule) bool) bool {
		until := end(name)
		if len(r.p.layers) == 0 {
			return false
		}
		for _, l := range r.p.layers {
			if l.every {
				continue
			}
			has := func(account string) bool {
				return slices.ContainsFunc(l.rules, func(x AccessRule) bool {
					_, as := part(x)
					ends := x.ValidUntil
					if kind == "machine" {
						ends = x.end(name)
					}
					return x.Live(r.p.at) && match(x) && (len(as) == 0 || account != "" && slices.Contains(as, account)) &&
						(ends.IsZero() || !until.IsZero() && !until.After(ends))
				})
			}
			if len(accounts) == 0 && !has("") || slices.ContainsFunc(accounts, func(a string) bool { return !has(a) }) {
				return false
			}
		}
		return true
	}
	all := func(x AccessRule) bool { s, _ := part(x); return s.All }
	refuse := func(what, name string) error {
		as := ""
		if kind != "cluster" {
			as = " as every account"
			if len(accounts) > 0 {
				as = " as " + strings.Join(accounts, ", ")
			}
		}
		return fmt.Errorf("%w: %s%s%s", ErrBeyondReach, what, as, untilWords(end(name)))
	}
	if sel.All {
		if !covered("", all) {
			return refuse("every "+kind, "")
		}
		return nil // everything else it selects is among them
	}
	for _, name := range sel.Names {
		if !covered(name, func(x AccessRule) bool { return selects(x, name) }) {
			return refuse(kind+" "+name, name)
		}
	}
	for _, g := range sel.Groups {
		if !covered("", func(x AccessRule) bool {
			s, _ := part(x)
			return s.All || slices.ContainsFunc(s.Groups, func(above string) bool { return slices.Contains(r.p.facts.Descendants[above], g) })
		}) {
			return refuse("the "+kind+"s of group "+g, "")
		}
	}
	for _, want := range sel.Labels {
		if !covered("", func(x AccessRule) bool {
			s, _ := part(x)
			return s.All || slices.ContainsFunc(s.Labels, func(l LabelSelector) bool { return l.Key == want.Key && (l.Value == "" || l.Value == want.Value) })
		}) {
			return refuse("the "+kind+"s labelled "+want.Key+"="+want.Value, "")
		}
	}
	return nil
}

func untilWords(end time.Time) string {
	if end.IsZero() {
		return ", without an end"
	}
	return ", until " + end.UTC().Format(time.RFC3339)
}

// principalIn resolves key (Principal.Key) with the credential it came with (Principal.Cred) inside a
// transaction, for a link made by it: a person, a token of its own, or an agent whose token or OAuth
// sign-in still works and is not newer than since. An agent without one of these is nobody.
func principalIn(tx kv.Tx, key, cred string, since, now time.Time) (Principal, bool) {
	sub, ok := SubjectOf(key)
	if !ok {
		return Principal{}, false
	}
	switch sub.Kind {
	case SubjectPerson:
		a, ok := getAccount(tx, sub.Name)
		if !ok || a.Disabled {
			return Principal{}, false
		}
		return personPrincipal(tx, a, now), true
	case SubjectToken:
		var t Token
		if !decodeKey(tx, bucketTokens, []byte(sub.Name), &t) || t.Agent != "" || !now.Before(t.Expires) {
			return Principal{}, false
		}
		return resolveRules(tx, Principal{Token: t.Name, Scopes: slices.Clone(t.Scopes), Expires: t.Expires}, now, []accessLayer{layerFor(tx, key, now)}), true
	case SubjectAgent:
		with, ok := SubjectOf(cred)
		if ok && with.Kind == SubjectToken {
			var t Token
			if !decodeKey(tx, bucketTokens, []byte(with.Name), &t) || t.Agent != sub.Name || !now.Before(t.Expires) || t.Created.After(since) {
				return Principal{}, false
			}
			return agentTokenPrincipal(tx, t, now)
		}
		for _, g := range grants(tx, func(g Grant) bool { return cred == "grant:"+g.ID && g.Agent == sub.Name }) {
			if now.Before(g.Expires) {
				return grantPrincipal(tx, g, now)
			}
		}
	}
	return Principal{}, false
}
