package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// unmoveAccessRules makes the database one from before access rules: no rules, not moved.
func unmoveAccessRules(t *testing.T, s *Store) {
	t.Helper()
	if err := s.db.Update(func(tx kv.Tx) error {
		for _, r := range accessRules(tx) {
			if err := tx.Delete(bucketAccessRules, []byte(r.ID)); err != nil {
				return err
			}
		}
		return tx.Delete(bucketMeta, metaAccessRules)
	}); err != nil {
		t.Fatal(err)
	}
}

// putRaw stores v as it is under key, as a version before access rules would have.
func putRaw(t *testing.T, s *Store, bucket []byte, key string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Put(bucket, []byte(key), raw) }); err != nil {
		t.Fatal(err)
	}
}

// TestMigrateAccessRulesKeepsReach: moving machine access onto rules, and making the rules simple
// (SimplifyAccessRules), takes nothing from anybody at any moment: each person, token, agent and OAuth
// sign-in reaches, now, after the first named machine's end and after the last, every machine the access
// stored on their records gave them when critical machines were reached by name alone, and may use it
// as every account. The critical machines named on a person's account become an ordinary rule of
// theirs; critical machines are reached through all as any other.
func TestMigrateAccessRulesKeepsReach(t *testing.T) {
	s, now := openTest(t)
	start := *now
	owner(t, s, "alice")
	invite(t, s, "bob", "oncall")
	invite(t, s, "carol", "operator")
	invite(t, s, "dave", "viewer")
	for _, m := range []Machine{
		{Name: "box", Address: "box.example.com:22", User: "beacon"},
		{Name: "web", Address: "web.example.com:22", User: "deploy", Accounts: []MachineAccount{{Name: "deploy"}, {Name: "beacon", Note: "read only"}}},
		{Name: "ca", Address: "ca.example.com:22", User: "beacon", Critical: true},
		{Name: "db", Address: "db.example.com:22", User: "beacon", Critical: true},
	} {
		if err := s.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	soon, later := start.Add(24*time.Hour), start.Add(72*time.Hour)
	until := func(pairs ...any) map[string]time.Time {
		out := map[string]time.Time{}
		for i := 0; i < len(pairs); i += 2 {
			out[pairs[i].(string)] = pairs[i+1].(time.Time)
		}
		return out
	}
	exp := start.Add(365 * 24 * time.Hour)
	// The records as the version before rules stored them: machine access on each.
	tokens := []Token{
		{Name: "everywhere", Hash: hashToken("lbt_a"), Scopes: []string{"machines:ssh", "machines:write", "status:read"}, Expires: exp,
			MachineAccess: MachineAccess{Access: AccessAll, Machines: []string{"ca"}, MachineUntil: until("ca", soon)}},
		{Name: "one", Hash: hashToken("lbt_b"), Scopes: []string{"machines:ssh"}, Expires: exp, MachineAccess: NamedAccess("box", "db")},
		{Name: "nothing", Hash: hashToken("lbt_c"), Scopes: []string{"machines:ssh"}, Expires: exp, MachineAccess: NamedAccess()},
		{Name: "probe-x", Hash: hashToken("lbt_d"), Scopes: []string{"probe:write"}, Subject: "x", Expires: exp, MachineAccess: NamedAccess()},
	}
	agents := []Agent{
		{Name: "wide", Owner: "alice", Preset: "operator", MachineAccess: MachineAccess{Access: AccessAll, Machines: []string{"ca", "db"},
			MachineUntil: until("ca", soon, "db", later)}},
		{Name: "bobs", Owner: "bob", Preset: "oncall", MachineAccess: MachineAccess{Access: AccessAll, Machines: []string{"ca"}}},
		{Name: "carols", Owner: "carol", Preset: "operator", MachineAccess: NamedAccess("web", "ca")},
		{Name: "idle", Owner: "carol", Preset: "operator", MachineAccess: NamedAccess()},
	}
	grants := []Grant{
		{ID: "g-wide", Agent: "wide", Client: "c1", Preset: "operator", Expires: exp, MachineAccess: NamedAccess("box", "ca")},
		{ID: "g-bobs", Agent: "bobs", Client: "c2", Preset: "oncall", Expires: exp, MachineAccess: AllAccess()},
	}
	for _, tok := range tokens {
		putRaw(t, s, bucketTokens, tok.Name, tok)
	}
	for _, a := range agents {
		putRaw(t, s, bucketAgents, a.Name, a)
	}
	for _, g := range grants {
		putRaw(t, s, bucketGrants, g.ID, g)
	}
	criticalNamed := map[string]MachineAccess{"bob": {Access: AccessNamed, Machines: []string{"ca"}, MachineUntil: until("ca", later)},
		"carol": {Access: AccessNamed, Machines: []string{"db"}}}
	for name, named := range criticalNamed { // as an earlier version stored them on the account
		var a map[string]any
		_ = s.db.View(func(tx kv.Tx) error { return json.Unmarshal(tx.Get(bucketAccounts, []byte(name)), &a) })
		a["critical_machines"], a["critical_until"] = named.Machines, named.MachineUntil
		putRaw(t, s, bucketAccounts, name, a)
	}
	unmoveAccessRules(t, s)
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Put(bucketMeta, metaMachineAccess, []byte("done")) }); err != nil {
		t.Fatal(err)
	}

	// What each reached before, worked out as the version before rules did, from the records as stored:
	// all covered a critical machine only when it also named it; a named machine until its end.
	critical := func(m string) bool { return m == "ca" || m == "db" }
	coveredBefore := func(at time.Time, m string, layers ...MachineAccess) bool {
		for _, l := range layers {
			u, ends := l.MachineUntil[m]
			named := slices.Contains(l.Machines, m) && (!ends || at.Before(u))
			covered := l.Access == AccessEvery || named || l.Access == AccessAll && !critical(m)
			if !covered {
				return false
			}
		}
		return len(layers) > 0
	}
	account := func(name string) Account {
		var a Account
		_ = s.db.View(func(tx kv.Tx) error { decodeKey(tx, bucketAccounts, []byte(name), &a); return nil })
		return a
	}
	accountAccess := func(a Account) MachineAccess { // a person's, as the version before rules had it
		if a.Role == "owner" {
			return MachineAccess{Access: AccessEvery}
		}
		named := criticalNamed[a.Username]
		return MachineAccess{Access: AccessAll, Machines: named.Machines, MachineUntil: named.MachineUntil}
	}
	type subject struct {
		name   string
		layers func() []MachineAccess
		key    string
		cred   string
	}
	var subjects []subject
	for _, u := range []string{"alice", "bob", "carol", "dave"} {
		acc := account(u)
		subjects = append(subjects, subject{"user:" + u, func() []MachineAccess { return []MachineAccess{accountAccess(acc)} }, "user:" + u, ""})
	}
	for _, tok := range tokens[:3] {
		subjects = append(subjects, subject{"token:" + tok.Name, func() []MachineAccess { return []MachineAccess{tok.MachineAccess} }, "token:" + tok.Name, ""})
	}
	agentOf := map[string]Agent{}
	for _, a := range agents {
		agentOf[a.Name] = a
		owner := account(a.Owner)
		subjects = append(subjects, subject{"agent:" + a.Name, func() []MachineAccess {
			return []MachineAccess{a.MachineAccess, accountAccess(owner)}
		}, "agent:" + a.Name, ""})
	}
	for _, g := range grants {
		a := agentOf[g.Agent]
		owner := account(a.Owner)
		subjects = append(subjects, subject{"grant:" + g.ID, func() []MachineAccess {
			return []MachineAccess{a.MachineAccess, accountAccess(owner), g.MachineAccess}
		}, "agent:" + a.Name, "grant:" + g.ID})
	}
	before := map[string]map[time.Time]map[string]bool{}
	moments := []time.Time{start, soon.Add(time.Minute), later.Add(time.Minute)}
	for _, sub := range subjects {
		before[sub.name] = map[time.Time]map[string]bool{}
		for _, at := range moments {
			before[sub.name][at] = map[string]bool{}
			for _, m := range []string{"box", "web", "ca", "db"} {
				before[sub.name][at][m] = coveredBefore(at, m, sub.layers()...)
			}
		}
	}

	moved, err := s.MigrateAccessRules()
	if err != nil {
		t.Fatal(err)
	}
	// every token of its own with machines, every agent with machines, every person with critical
	// machines named, and the rule for everyone
	if len(moved) != 2+3+2+1 {
		t.Errorf("moved %d rules: %+v", len(moved), moved)
	}
	audited := 0
	for _, e := range s.AuditLog(100) {
		if e.Action == "access_rule_migrate" {
			audited++
		}
	}
	if audited != len(moved) {
		t.Errorf("audited %d moves, want %d", audited, len(moved))
	}
	unsimplify(t, s)
	if err := s.SimplifyAccessRules(); err != nil {
		t.Fatal(err)
	}
	_ = s.db.View(func(tx kv.Tx) error {
		for _, b := range [][]byte{bucketTokens, bucketAgents, bucketAccounts} {
			tx.Range(b, kv.Range{}, func(k, v []byte) bool {
				var x struct {
					Access   string   `json:"machine_access"`
					Names    []string `json:"machine_names"`
					Critical []string `json:"critical_machines"`
				}
				_ = json.Unmarshal(v, &x)
				if x.Access != "" || len(x.Names) > 0 || len(x.Critical) > 0 {
					t.Errorf("%s %s still stores machine access: %s", b, k, v)
				}
				return true
			})
		}
		return nil
	})

	machinesNow := map[string]Machine{}
	for _, m := range s.Machines() {
		machinesNow[m.Name] = m
	}
	for _, at := range moments {
		*now = at
		for _, sub := range subjects {
			p, ok := s.PrincipalWith(sub.key, sub.cred)
			if name, agent := strings.CutPrefix(sub.key, "agent:"); agent && sub.cred == "" { // no credential of its own here
				_ = s.db.View(func(tx kv.Tx) error { p, ok = agentPrincipal(tx, name, at); return nil })
			}
			if !ok {
				t.Fatalf("%s does not resolve", sub.name)
			}
			for _, m := range []string{"box", "web", "ca", "db"} {
				if !before[sub.name][at][m] {
					continue
				}
				if !p.Covers(m) {
					t.Errorf("%s at +%s lost %s", sub.name, at.Sub(start), m)
				}
				// and uses it as every account wherever it reaches (machines:ssh aside)
				if !p.Has("machines:ssh") {
					continue
				}
				for _, account := range machinesNow[m].AccountNames() {
					if !p.Allows(machinesNow[m], account) {
						t.Errorf("%s at +%s lost %s as %s", sub.name, at.Sub(start), m, account)
					}
				}
			}
		}
	}
	*now = start

	// what the agent's page and the token list show is still each one's own access
	if a, _ := s.Agent("carols"); !slices.Equal(a.Machines, []string{"ca", "web"}) || a.Access != AccessNamed {
		t.Errorf("an agent read back: %+v", a.MachineAccess)
	}
	if tok := tokenNamed(s, "everywhere"); !tok.IsAll() {
		t.Errorf("a token read back: %+v", tok.MachineAccess)
	}
	// a person's critical machines are an ordinary rule of theirs, with their ends; everyone reaches ca
	var bobs AccessRule
	for _, r := range s.AccessRules() {
		if r.Matches("user:bob") && !r.Direct() && slices.Equal(r.Machines.Names, []string{"ca"}) {
			bobs = r
		}
	}
	if bobs.ID == "" || !bobs.MachineUntil["ca"].Equal(later) || !strings.Contains(bobs.Name, "bob") {
		t.Errorf("bob's critical machines as a rule: %+v", bobs)
	}
	if _, ok := s.AccessRule(directRuleID("user:bob")); ok {
		t.Error("bob keeps a rule of his own")
	}
	if dave, _ := s.AccountPrincipal("dave"); !dave.Covers("ca") {
		t.Error("everyone's rule does not reach a critical machine")
	}

	// once only
	if again, err := s.MigrateAccessRules(); err != nil || len(again) != 0 {
		t.Errorf("a second move: %+v %v", again, err)
	}
}

// TestAccessRules: rules select machines by name, group and label, critical machines as any other;
// accounts and actions are what the rules say; validity and the switch apply; an agent stays within its
// owner; and a subject's own rule is changed only through it.
func TestAccessRules(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "oncall")
	prod, err := s.SaveMachineGroup(MachineGroup{Name: "Production"}, "alice", "test")
	if err != nil {
		t.Fatal(err)
	}
	dbs, err := s.SaveMachineGroup(MachineGroup{Name: "Databases", Parent: prod.ID}, "alice", "test")
	if err != nil || dbs.ID != "databases" {
		t.Fatalf("a group: %+v %v", dbs, err)
	}
	if _, err := s.SaveMachineGroup(MachineGroup{ID: prod.ID, Name: "Production", Parent: dbs.ID}, "alice", "test"); !errors.Is(err, ErrGroupCycle) {
		t.Errorf("a group under its own child: %v", err)
	}
	for _, m := range []Machine{
		{Name: "web", Address: "web.example.com:22", User: "deploy", Accounts: []MachineAccount{{Name: "deploy"}, {Name: "root", Note: "full"}}, Labels: map[string]string{"env": "prod"}},
		{Name: "pg", Address: "pg.example.com:22", User: "beacon", Groups: []string{dbs.ID}},
		{Name: "vault", Address: "vault.example.com:22", User: "beacon", Groups: []string{dbs.ID}, Labels: map[string]string{"env": "prod"}, Critical: true},
		{Name: "lab", Address: "lab.example.com:22", User: "beacon"},
	} {
		if err := s.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketAccessRules, []byte(EveryoneRuleID)) }); err != nil {
		t.Fatal(err)
	}
	machine := func(name string) Machine { m, _ := s.Machine(name); return m }
	bob := func() Principal { p, _ := s.AccountPrincipal("bob"); return p }
	if p := bob(); p.Reaches("web") || p.Reaches("lab") {
		t.Fatalf("no rule reaches nothing: %+v", p.MachineAccess)
	}

	_, r, err := s.SaveAccessRule(AccessRule{Name: "Databases for bob", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}},
		Machines: MachineSelector{Groups: []string{prod.ID}, Labels: []LabelSelector{{Key: "env", Value: "prod"}}},
		Accounts: []string{"deploy", "beacon"}}, 0, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = r
	p := bob()
	switch {
	case !p.Reaches("pg") || !p.Reaches("web"):
		t.Errorf("a group (and the groups under it) and a label select: %+v", p.MachineAccess)
	case !p.Reaches("vault") || !p.Allows(machine("vault"), "beacon"):
		t.Error("a group or a label does not select a critical machine")
	case p.Reaches("lab"):
		t.Error("a machine no rule selects")
	case !p.Allows(machine("web"), "deploy") || p.Allows(machine("web"), "root"):
		t.Error("the accounts a rule names")
	case fmt.Sprint(p.Grants(machine("web"))) != fmt.Sprint([]AccountGrant{{Account: "deploy"}}):
		t.Errorf("grants: %+v", p.Grants(machine("web")))
	}

	// a critical machine by name too; an agent within its owner
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "vault", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}, {Kind: SubjectAgent, Name: "helper"}},
		Machines: MachineSelector{Names: []string{"vault"}}}, 0, "alice", "test", nil); err == nil {
		t.Error("a rule for an agent that does not exist")
	}
	if _, err := s.CreateAgent(Agent{Name: "helper", Owner: "bob", Preset: "oncall", MachineAccess: AllAccess()}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "vault", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}},
		Machines: MachineSelector{Names: []string{"vault"}}}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if p := bob(); !p.Reaches("vault") || !p.Allows(machine("vault"), "beacon") {
		t.Errorf("a critical machine named: %+v", p.MachineAccess)
	}
	if _, _, err := s.CreateAgentToken("helper", 30*24*time.Hour, "bob"); err != nil {
		t.Fatal(err)
	}
	agent, _ := s.AgentPrincipal("helper")
	switch {
	case agent.Reaches("lab"):
		t.Error("an agent beyond its owner")
	case !agent.Reaches("vault"):
		t.Error("an agent's all does not reach a critical machine its owner reaches")
	case !agent.Allows(machine("web"), "deploy") || agent.Allows(machine("web"), "root"):
		t.Error("an agent may use what its own rule and its owner's both allow")
	}

	// validity and the switch
	rules := s.AccessRules()
	var first AccessRule
	for _, x := range rules {
		if x.Name == "Databases for bob" {
			first = x
		}
	}
	first.ValidUntil = now.Add(time.Hour)
	if _, _, err := s.SaveAccessRule(first, first.Version, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SaveAccessRule(first, first.Version, "alice", "test", nil); !errors.Is(err, ErrConflict) {
		t.Errorf("a stale version: %v", err)
	}
	*now = now.Add(2 * time.Hour)
	if p := bob(); p.Reaches("web") {
		t.Error("a rule past its end")
	}

	// a subject's own rule is changed through the subject
	direct, ok := s.AccessRule(directRuleID("agent:helper"))
	if !ok || !direct.Direct() {
		t.Fatalf("the agent's own rule: %+v", direct)
	}
	if _, _, err := s.SaveAccessRule(direct, 0, "alice", "test", nil); !errors.Is(err, ErrDirectRule) {
		t.Errorf("an agent's own rule changed as a rule: %v", err)
	}
	if err := s.DeleteAgent("helper"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.AccessRule(directRuleID("agent:helper")); ok {
		t.Error("a deleted agent's rule stays")
	}

	// a group that goes leaves its machines and its rules
	if _, err := s.DeleteMachineGroup(prod.ID, "alice", "test"); !errors.Is(err, ErrGroupNotEmpty) {
		t.Errorf("a group with a group under it: %v", err)
	}
	if n, err := s.DeleteMachineGroup(dbs.ID, "alice", "test"); err != nil || n != 2 {
		t.Fatalf("removing a group: %d %v", n, err)
	}
	if m := machine("pg"); len(m.Groups) != 0 {
		t.Errorf("a machine still in a removed group: %v", m.Groups)
	}

}

// TestMachineAssets: accounts keep the default first, labels and groups are checked, and the history
// restores them.
func TestMachineAssets(t *testing.T) {
	s, _ := openTest(t)
	if err := s.PutMachine(Machine{Name: "web", Address: "web.example.com:22", User: "beacon"}); err != nil {
		t.Fatal(err)
	}
	m, _ := s.Machine("web")
	if !slices.Equal(m.AccountNames(), []string{"beacon"}) || m.PlatformName() != PlatformLinux {
		t.Fatalf("a machine from before accounts: %v %s", m.AccountNames(), m.PlatformName())
	}
	accounts := []MachineAccount{{Name: "deploy", Note: "deploys"}, {Name: "beacon"}}
	labels := map[string]string{"env": "prod", "team": "web"}
	_, after, err := s.PatchMachineMetadata("web", MachineMetadataUpdate{Accounts: &accounts, Labels: &labels}, 0, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if after.User != "beacon" || !slices.Equal(after.AccountNames(), []string{"beacon", "deploy"}) {
		t.Errorf("the default account stays first: %s %v", after.User, after.AccountNames())
	}
	bad := map[string]string{"Env": "x"}
	if _, _, err := s.PatchMachineMetadata("web", MachineMetadataUpdate{Labels: &bad}, 0, "alice", "test", nil); !errors.Is(err, ErrMachineLabels) {
		t.Errorf("a bad label: %v", err)
	}
	groups := []string{"nowhere"}
	if _, _, err := s.PatchMachineMetadata("web", MachineMetadataUpdate{Groups: &groups}, 0, "alice", "test", nil); !errors.Is(err, ErrMachineGroups) {
		t.Errorf("a group that does not exist: %v", err)
	}
	h, err := s.MachineMetadataHistory("web", 0, 10)
	if err != nil || len(h.Revisions) < 2 {
		t.Fatalf("history: %+v %v", h, err)
	}
	cur := h.Version
	if _, restored, err := s.PatchMachineMetadata("web", MachineMetadataUpdate{IfVersion: &cur}, h.Revisions[len(h.Revisions)-1].Version, "alice", "test", nil); err != nil ||
		!slices.Equal(restored.AccountNames(), []string{"beacon"}) || len(restored.Labels) != 0 {
		t.Errorf("restored: %+v %v", restored, err)
	}
}

// TestRuleBeyond: what a changed rule gives that it did not, which is all of it when it reaches more people
// or applies for longer, and nothing when it narrows.
func TestRuleBeyond(t *testing.T) {
	soon := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	was := AccessRule{Name: "web", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}}, Accounts: []string{"deploy"},
		Machines:  MachineSelector{Names: []string{"web-1"}, Groups: []string{"g1"}, Labels: []LabelSelector{{Key: "env", Value: "prod"}}},
		Databases: MachineSelector{Names: []string{"orders"}}, DatabaseAccounts: []string{"app"}, ValidFrom: soon, ValidUntil: soon.AddDate(0, 1, 0),
		MachineUntil: map[string]time.Time{"web-1": soon.AddDate(0, 0, 7)}}
	whole := []AccessRule{was}
	names := func(n ...string) MachineSelector { return MachineSelector{Names: n} }
	for name, c := range map[string]struct {
		change func(*AccessRule)
		want   []AccessRule // Machines, Clusters, Databases, Accounts and DatabaseAccounts alone are compared
	}{
		"nothing":      {func(*AccessRule) {}, nil},
		"another name": {func(r *AccessRule) { r.Name = "all of web" }, nil},
		"switched off": {func(r *AccessRule) { r.Disabled = true }, nil},
		"fewer":        {func(r *AccessRule) { r.Machines, r.Databases = names("web-1"), MachineSelector{} }, nil},
		"later":        {func(r *AccessRule) { r.ValidFrom = soon.AddDate(0, 0, 1) }, nil},
		"ends earlier": {func(r *AccessRule) { r.ValidUntil = soon.AddDate(0, 0, 1) }, nil},
		"nobody":       {func(r *AccessRule) { r.Subjects = nil }, nil},
		"one more person": {func(r *AccessRule) {
			r.Subjects = append(slices.Clone(r.Subjects), Subject{Kind: SubjectPerson, Name: "eve"})
		}, whole},
		"someone else":     {func(r *AccessRule) { r.Subjects = []Subject{{Kind: SubjectAgent, Name: "bob"}} }, whole},
		"earlier":          {func(r *AccessRule) { r.ValidFrom = time.Time{} }, whole},
		"ends later":       {func(r *AccessRule) { r.ValidUntil = soon.AddDate(1, 0, 0) }, whole},
		"without an end":   {func(r *AccessRule) { r.ValidUntil = time.Time{} }, whole},
		"another machine":  {func(r *AccessRule) { r.Machines.Names = []string{"web-1", "web-2"} }, []AccessRule{{Machines: names("web-2"), Accounts: []string{"deploy"}, DatabaseAccounts: []string{"app"}}}},
		"a machine longer": {func(r *AccessRule) { r.MachineUntil = nil }, []AccessRule{{Machines: names("web-1"), Accounts: []string{"deploy"}, DatabaseAccounts: []string{"app"}}}},
		"another group": {func(r *AccessRule) { r.Machines.Groups = []string{"g2"} },
			[]AccessRule{{Machines: MachineSelector{Groups: []string{"g2"}}, Accounts: []string{"deploy"}, DatabaseAccounts: []string{"app"}}}},
		"any value of a label": {func(r *AccessRule) { r.Machines.Labels = []LabelSelector{{Key: "env"}} },
			[]AccessRule{{Machines: MachineSelector{Labels: []LabelSelector{{Key: "env"}}}, Accounts: []string{"deploy"}, DatabaseAccounts: []string{"app"}}}},
		"every machine": {func(r *AccessRule) { r.Machines = MachineSelector{All: true} },
			[]AccessRule{{Machines: MachineSelector{All: true}, Accounts: []string{"deploy"}, DatabaseAccounts: []string{"app"}}}},
		"a cluster": {func(r *AccessRule) { r.Clusters = names("prod") },
			[]AccessRule{{Clusters: names("prod"), Accounts: []string{"deploy"}, DatabaseAccounts: []string{"app"}}}},
		"another account": {func(r *AccessRule) { r.Accounts = []string{"admin", "deploy"} },
			[]AccessRule{{Machines: was.Machines, Accounts: []string{"admin"}, DatabaseAccounts: []string{"app"}}}},
		"every account": {func(r *AccessRule) { r.Accounts = nil }, []AccessRule{{Machines: was.Machines, DatabaseAccounts: []string{"app"}}}},
		"every account of a database": {func(r *AccessRule) { r.DatabaseAccounts = nil },
			[]AccessRule{{Databases: was.Databases, Accounts: []string{"deploy"}}}},
	} {
		now := was
		c.change(&now)
		got := now.Beyond(was)
		if len(got) != len(c.want) {
			t.Errorf("%s: %+v", name, got)
			continue
		}
		for i, g := range got {
			w := c.want[i]
			if sel(g.Machines) != sel(w.Machines) || sel(g.Clusters) != sel(w.Clusters) || sel(g.Databases) != sel(w.Databases) ||
				!slices.Equal(g.Accounts, w.Accounts) || !slices.Equal(g.DatabaseAccounts, w.DatabaseAccounts) {
				t.Errorf("%s: %+v, want %+v", name, g, w)
			}
		}
	}
	off := was
	off.Disabled = true
	if got := was.Beyond(off); len(got) != 1 || !slices.Equal(got[0].Machines.Names, was.Machines.Names) {
		t.Errorf("switched on: %+v", got)
	}
}

// sel is a selector to compare, whether a part it does not have is nil or empty.
func sel(s MachineSelector) string { return fmt.Sprint(s.All, s.Names, s.Groups, s.Labels) }
