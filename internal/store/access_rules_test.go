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

// TestMigrateAccessRulesKeepsReach: moving machine access onto rules gives nobody more or less than
// they reached before, at every moment: each person, token, agent and OAuth sign-in reaches the same
// machines now, after the first named machine's end and after the last, as the access stored on their
// records gave them; and they may do everything there as every account, as before.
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
	for name, named := range map[string]MachineAccess{"bob": {Access: AccessNamed, Machines: []string{"ca"}, MachineUntil: until("ca", later)}, "carol": NamedAccess("db")} {
		var a Account
		_ = s.db.View(func(tx kv.Tx) error { decodeKey(tx, bucketAccounts, []byte(name), &a); return nil })
		a.CriticalMachines, a.CriticalUntil = named.Machines, named.MachineUntil
		putRaw(t, s, bucketAccounts, name, a)
	}
	unmoveAccessRules(t, s)
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Put(bucketMeta, metaMachineAccess, []byte("done")) }); err != nil {
		t.Fatal(err)
	}

	// What each reached before, worked out as the version before rules did, from the records as stored.
	critical := func(m string) bool { return m == "ca" || m == "db" }
	account := func(name string) Account {
		var a Account
		_ = s.db.View(func(tx kv.Tx) error { decodeKey(tx, bucketAccounts, []byte(name), &a); return nil })
		return a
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
			var live []MachineAccess
			for _, l := range sub.layers() {
				live = append(live, l.Live(at))
			}
			access := IntersectAccess(critical, live...)
			before[sub.name][at] = map[string]bool{}
			for _, m := range []string{"box", "web", "ca", "db"} {
				before[sub.name][at][m] = access.Covers(m, critical(m))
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
				want := before[sub.name][at][m]
				if got := p.Covers(m); got != want {
					t.Errorf("%s at +%s covers %s: %v, before rules %v", sub.name, at.Sub(start), m, got, want)
				}
				// and as every account, for every action, wherever it reaches (machines:ssh aside)
				if !p.Has("machines:ssh") {
					continue
				}
				for _, account := range machinesNow[m].AccountNames() {
					for _, action := range Actions {
						if got := p.Allows(machinesNow[m], account, action); got != want {
							t.Errorf("%s at +%s %s on %s as %s: %v, want %v", sub.name, at.Sub(start), action, m, account, got, want)
						}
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
	if tok := tokenNamed(s, "everywhere"); !tok.IsAll() || !tok.Names("ca") || !tok.Until("ca").Equal(soon) {
		t.Errorf("a token read back: %+v", tok.MachineAccess)
	}
	if a, _ := s.Account("bob"); !slices.Equal(a.CriticalMachines, []string{"ca"}) || !a.CriticalUntil["ca"].Equal(later) {
		t.Errorf("a person read back: %v %v", a.CriticalMachines, a.CriticalUntil)
	}

	// once only
	if again, err := s.MigrateAccessRules(); err != nil || len(again) != 0 {
		t.Errorf("a second move: %+v %v", again, err)
	}
}

// TestAccessRules: rules select machines by name, group and label; critical machines only by name;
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
		Accounts: []string{"deploy", "beacon"}, Actions: []string{ActionShell, ActionDownload}}, 0, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = r
	p := bob()
	switch {
	case !p.Reaches("pg") || !p.Reaches("web"):
		t.Errorf("a group (and the groups under it) and a label select: %+v", p.MachineAccess)
	case p.Reaches("vault"):
		t.Error("a group or a label selects a critical machine")
	case p.Reaches("lab"):
		t.Error("a machine no rule selects")
	case !p.Allows(machine("web"), "deploy", ActionShell) || p.Allows(machine("web"), "root", ActionShell):
		t.Error("the accounts a rule names")
	case p.Allows(machine("web"), "deploy", ActionUpload) || p.Allows(machine("pg"), "beacon", ActionExec):
		t.Error("an action the rule does not give")
	case fmt.Sprint(p.Grants(machine("web"))) != fmt.Sprint([]AccountGrant{{Account: "deploy", Actions: []string{ActionShell, ActionDownload}}}):
		t.Errorf("grants: %+v", p.Grants(machine("web")))
	}

	// a critical machine by name; an agent within its owner
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "vault", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}, {Kind: SubjectAgent, Name: "helper"}},
		Machines: MachineSelector{Names: []string{"vault"}}, Actions: []string{ActionExec}}, 0, "alice", "test", nil); err == nil {
		t.Error("a rule for an agent that does not exist")
	}
	if _, err := s.CreateAgent(Agent{Name: "helper", Owner: "bob", Preset: "oncall", MachineAccess: AllAccess()}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "vault", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}},
		Machines: MachineSelector{Names: []string{"vault"}}, Actions: []string{ActionExec}}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if p := bob(); !p.Reaches("vault") || !p.Allows(machine("vault"), "beacon", ActionExec) {
		t.Errorf("a critical machine named: %+v", p.MachineAccess)
	}
	if _, _, err := s.CreateAgentToken("helper", 30*24*time.Hour, "bob"); err != nil {
		t.Fatal(err)
	}
	agent, _ := s.AgentPrincipal("helper")
	switch {
	case agent.Reaches("lab"):
		t.Error("an agent beyond its owner")
	case agent.Reaches("vault"):
		t.Error("an agent's all reaches a critical machine its owner was named")
	case !agent.Allows(machine("web"), "deploy", ActionShell) || agent.Allows(machine("web"), "deploy", ActionUpload):
		t.Error("an agent may do what its own rule and its owner's both allow")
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

// TestClipboardActionsAdded: a database from before the copy and paste actions gives them, once, to every
// rule that allows a shell, so that nobody's terminal loses copying and pasting; a rule without a shell
// does not get them, and a rule changed afterwards keeps what it was given.
func TestClipboardActionsAdded(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "oncall")
	put := func(r AccessRule) {
		t.Helper()
		putRaw(t, s, bucketAccessRules, r.ID, r)
	}
	put(AccessRule{ID: "ar-shell", Name: "shell", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}}, Machines: MachineSelector{All: true},
		Actions: []string{ActionShell, ActionExec}, Version: 1})
	put(AccessRule{ID: "ar-exec", Name: "exec", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}}, Machines: MachineSelector{All: true},
		Actions: []string{ActionExec}, Version: 1})
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketMeta, metaClipboardActions) }); err != nil {
		t.Fatal(err)
	}
	if err := s.addClipboardActions(); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.AccessRule("ar-shell"); strings.Join(r.Actions, ",") != "shell,exec,copy,paste" {
		t.Errorf("a rule with a shell: %v", r.Actions)
	}
	if r, _ := s.AccessRule("ar-exec"); strings.Join(r.Actions, ",") != "exec" {
		t.Errorf("a rule without a shell: %v", r.Actions)
	}
	r, _ := s.AccessRule("ar-shell")
	r.Actions = []string{ActionShell}
	if _, _, err := s.SaveAccessRule(r, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.addClipboardActions(); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.AccessRule("ar-shell"); strings.Join(r.Actions, ",") != "shell" {
		t.Errorf("once only: %v", r.Actions)
	}
}
