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
//   - Principal.MayGiveRole, Reach.Gives and Reach.GivesAccess: the ceiling of what it gives others.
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

// MayGiveRole reports whether the principal may give someone role, or act on a person who has it: it holds
// every scope the role gives (ErrNotHeld otherwise), administers when the role is owner (ErrOwnerRole), and
// reaches all machines when the role reaches machines (ErrRoleMachines). An owner may give every role; so
// may an agent that administers and has access to all machines. Whether it manages people at all
// (accounts:write) is asked besides.
func (p Principal) MayGiveRole(role string) error {
	for _, sc := range RoleScopes(role) {
		if !p.MayGiveScope(sc) {
			return fmt.Errorf("%w: %s", ErrNotHeld, sc)
		}
	}
	return RoleWithin(role, p.Administers(), p.MachineAccess)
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
}

// Reach reads what p may give others now.
func (s *Store) Reach(p Principal) Reach {
	r := Reach{p: p, machines: map[string]Machine{}, clusters: map[string]Cluster{}, databases: map[string]Database{}}
	for _, m := range s.Machines() {
		r.machines[m.Name] = m
	}
	for _, c := range s.Clusters() {
		r.clusters[c.Name] = c
	}
	for _, d := range s.Databases() {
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
// An agent signed in through OAuth is held to its sign-in's consent too: it gives no cluster, and where the
// consent named machines, no more than those and no database. A rule that is switched off or begins later is
// held to the same; whether its subjects may be given anything is not asked.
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
		if !p.Has(ClusterKubeScope) || p.Grant != "" {
			return fmt.Errorf("%w: you use no cluster", ErrBeyondReach)
		}
		err := r.gives("cluster", rule.Clusters, nil, func(string) time.Time { return rule.ValidUntil }, func(x AccessRule, name string) bool {
			c, ok := r.clusters[name]
			return ok && x.SelectsCluster(c, p.facts, p.at)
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
			return ok && x.SelectsDatabase(d, p.facts)
		}, func(x AccessRule) (MachineSelector, []string) { return x.Databases, x.DatabaseAccounts })
	}
	return nil
}

// GivesAccess is Gives for a subject's own machine access, which lets it use its machines as every account.
func (r Reach) GivesAccess(a MachineAccess) error {
	return r.Gives(AccessRule{Machines: MachineSelector{All: a.IsAll(), Names: a.Machines}, MachineUntil: a.MachineUntil})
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
			return agentPrincipal(tx, sub.Name, now)
		}
		for _, g := range grants(tx, func(g Grant) bool { return cred == "grant:"+g.ID && g.Agent == sub.Name }) {
			if now.Before(g.Expires) {
				return grantPrincipal(tx, g, now)
			}
		}
	}
	return Principal{}, false
}
