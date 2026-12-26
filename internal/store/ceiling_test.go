package store

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// agentToken makes an agent with a token and says who the token is.
func agentToken(t *testing.T, s *Store, a Agent) (Principal, LinkMaker) {
	t.Helper()
	if _, err := s.CreateAgent(a); err != nil {
		t.Fatal(err)
	}
	secret, _, err := s.CreateAgentToken(a.Name, 24*time.Hour, a.Owner)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := s.Authenticate(secret)
	if !ok {
		t.Fatalf("the token of %s does not work", a.Name)
	}
	return p, LinkMaker{Name: p.Name(), Key: p.Key(), Cred: p.Cred()}
}

func TestOwnerPreset(t *testing.T) {
	// the owner's role, but the reading of every record, which is chosen for an agent, never brought by a role
	want := slices.DeleteFunc(RoleScopes("owner"), func(s string) bool { return s == AuditScope })
	if !ValidPreset(PresetOwner) || !slices.Equal(PresetScopes(PresetOwner), want) {
		t.Error("the owner preset is not the owner's role")
	}
	for _, role := range Roles {
		if got := PresetWithin(PresetOwner, role); got != (role == "owner") {
			t.Errorf("the owner preset within %s: %v", role, got)
		}
		if def := PresetFor(role); def == PresetOwner || !PresetWithin(def, role) {
			t.Errorf("the default preset for %s: %s", role, def)
		}
	}
	if PresetWithin("readonly", "") || PresetAtMost(PresetOwner, "operator") || !PresetAtMost("operator", PresetOwner) {
		t.Error("the owner preset is not the strongest")
	}
	if got := ClosestPreset(PeopleScopes); got != PresetCustom {
		t.Errorf("an owner's scopes alone make the preset %s", got)
	}
	if !slices.Contains(AgentScopes("readonly", nil), VaultScope) || slices.Contains(AgentScopes(PresetCustom, []string{"status:read"}), VaultScope) {
		t.Error("every preset asks for the vault, a custom agent only when chosen")
	}
}

// TestAdministers: a person who is an owner, and an agent with the owner preset whose person is an enabled
// owner, through an OAuth sign-in only when it was allowed that preset too; nobody else, whatever their scopes.
func TestAdministers(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "carol", "owner")
	invite(t, s, "bob", "operator")
	admin, _ := agentToken(t, s, Agent{Name: "admin", Owner: "carol", Preset: PresetOwner, MachineAccess: NamedAccess("web")})
	bobs, _ := agentToken(t, s, Agent{Name: "bobs", Owner: "bob", Preset: PresetOwner})
	custom, _ := agentToken(t, s, Agent{Name: "custom", Owner: "carol", Preset: PresetCustom, Scopes: PeopleScopes})
	plain, _ := agentToken(t, s, Agent{Name: "plain", Owner: "carol", Preset: "operator"})
	secret, _, _ := s.CreateToken("script", PeopleScopes, time.Hour, "cli:root")
	token, _ := s.Authenticate(secret)
	carol, _ := s.AccountPrincipal("carol")
	bob, _ := s.AccountPrincipal("bob")
	for _, c := range []struct {
		name                   string
		p                      Principal
		administers, forPerson bool
	}{
		{"an owner", carol, true, true}, {"an operator", bob, false, true}, {"an owner's agent with the owner preset", admin, true, true},
		{"an operator's agent with the owner preset", bobs, false, true}, {"a custom agent with every scope", custom, false, true},
		{"an operator agent of an owner", plain, false, true}, {"a token of its own with every scope", token, false, false},
	} {
		if c.p.Administers() != c.administers || c.p.ActsForPerson() != c.forPerson {
			t.Errorf("%s: administers %v, acts for a person %v", c.name, c.p.Administers(), c.p.ActsForPerson())
		}
		if err := c.p.PersonOnly(); (err == nil) != c.p.Person() || err != nil && !errors.Is(err, ErrPersonOnly) {
			t.Errorf("%s: person only: %v", c.name, err)
		}
	}
	if admin.Owner() || admin.IsAll() || !admin.Covers("web") || admin.Covers("db") {
		t.Errorf("an agent that administers reaches more than its own rules: %+v", admin.MachineAccess)
	}
	if bobs.Has("accounts:write") || !bobs.Has("machines:write") || !admin.Has("accounts:write") {
		t.Errorf("the owner preset within the person's role: %v, %v", bobs.Scopes, admin.Scopes)
	}
	for preset, want := range map[string]bool{"operator": false, PresetOwner: true, "": true} {
		in, err := s.CreateGrant(Grant{Agent: "admin", Client: "lbc_x", ClientName: "Client", Preset: preset, Expires: now.Add(time.Hour), MachineAccess: AllAccess()}, false)
		if err != nil {
			t.Fatal(err)
		}
		if p, ok := s.Authenticate(in.Access); !ok || p.Administers() != want {
			t.Errorf("an OAuth sign-in allowed %q administers: %v", preset, p.Administers())
		}
	}
	// demoting the person ends it at once, and promoting bob makes his agent administer
	if _, err := s.UpdateAccount("carol", func(a *Account) error { a.Role = "operator"; return nil }); err != nil {
		t.Fatal(err)
	}
	if p, ok := s.Principal("agent:admin"); !ok || p.Administers() || p.Has("accounts:write") {
		t.Errorf("the agent of a demoted owner still administers: %v", p.Scopes)
	}
	if _, err := s.UpdateAccount("bob", func(a *Account) error { a.Role = "owner"; return nil }); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Principal("agent:bobs"); !p.Administers() {
		t.Error("the owner-preset agent of a person promoted to owner does not administer")
	}
}

// TestReachGivesRole: nobody gives a role that brings more than they hold: its scopes, every machine as every
// account when it uses machines, what the rules give everyone (or the person it is about), and everything an
// owner reaches for the owner role.
func TestReachGivesRole(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	every := MachineSelector{All: true}
	rule := func(r AccessRule, subject Subject) {
		t.Helper()
		r.Name, r.Subjects = "rule for "+subject.Key(), []Subject{subject}
		if _, _, err := s.SaveAccessRule(r, 0, "alice", "test", nil); err != nil {
			t.Fatal(err)
		}
	}
	agent := func(a Agent) Principal {
		t.Helper()
		a.Owner = "alice"
		p, _ := agentToken(t, s, a)
		return p
	}
	agent(Agent{Name: "full", Preset: PresetOwner, MachineAccess: AllMachines()}) // and the rest by a rule
	agent(Agent{Name: "everything", Preset: PresetOwner, MachineAccess: AllAccess()})
	agent(Agent{Name: "all", Preset: PresetOwner, MachineAccess: AllMachines()})
	agent(Agent{Name: "some", Preset: PresetOwner, MachineAccess: NamedAccess("web")})
	agent(Agent{Name: "none", Preset: PresetOwner})
	agent(Agent{Name: "account", Preset: PresetOwner})
	agent(Agent{Name: "custom", Preset: PresetCustom, Scopes: PeopleScopes, MachineAccess: AllAccess()})
	agent(Agent{Name: "reader", Preset: PresetCustom, Scopes: []string{"accounts:write", "status:read", "sessions:read"}})
	rule(AccessRule{Clusters: every, Databases: every}, Subject{Kind: SubjectAgent, Name: "full"})
	rule(AccessRule{Machines: every, Accounts: []string{"beacon"}}, Subject{Kind: SubjectAgent, Name: "account"})
	agent(Agent{Name: "supervisor", Preset: PresetAuditor})
	agent(Agent{Name: "hirer", Preset: PresetCustom, Scopes: append(RoleScopes(RoleAuditor), "accounts:write")})
	check := func(when string, name string, want [5]error, subjects ...string) { // viewer, auditor, oncall, operator, owner
		t.Helper()
		key := "agent:" + name
		if name == "alice" {
			key = "user:alice"
		}
		p, ok := s.Principal(key)
		if !ok {
			t.Fatalf("no principal %s", key)
		}
		for i, role := range Roles {
			if err := s.Reach(p).GivesRole(role, append(subjects, SubjectEveryone)...); !errors.Is(err, want[i]) {
				t.Errorf("%s: %s gives %s: %v, want %v", when, name, role, err, want[i])
			}
		}
	}
	beyond := [5]error{nil, ErrRoleReach, ErrRoleReach, ErrRoleReach, ErrRoleReach}
	check("no rule for everyone", "alice", [5]error{})
	check("no rule for everyone", "full", [5]error{})
	check("no rule for everyone", "everything", [5]error{})
	// no cluster, no database: an auditor would read more than it does
	check("no rule for everyone", "all", [5]error{nil, ErrRoleReach, nil, nil, ErrRoleReach})
	check("no rule for everyone", "supervisor", [5]error{nil, nil, ErrNotHeld, ErrNotHeld, ErrNotHeld}) // and holds no accounts:write
	check("no rule for everyone", "hirer", [5]error{nil, nil, ErrNotHeld, ErrNotHeld, ErrNotHeld})
	check("no rule for everyone", "some", beyond)
	check("no rule for everyone", "none", beyond)
	check("every machine as one account", "account", beyond)
	check("no rule for everyone", "custom", [5]error{nil, nil, nil, nil, ErrOwnerRole})
	check("no rule for everyone", "reader", [5]error{nil, ErrNotHeld, ErrNotHeld, ErrNotHeld, ErrNotHeld})

	invite(t, s, "bob", "oncall")
	rule(AccessRule{Clusters: MachineSelector{Names: []string{"prod"}}}, Subject{Kind: SubjectPerson, Name: "bob"})
	check("a rule for bob", "all", [5]error{nil, ErrRoleReach, nil, nil, ErrRoleReach})
	check("a rule for bob, about bob", "all", beyond, "user:bob") // a viewer uses no cluster
	rule(AccessRule{Clusters: MachineSelector{Names: []string{"prod"}}}, Subject{Kind: SubjectEveryone})
	check("a rule for everyone", "all", beyond)
	check("a rule for everyone", "full", [5]error{})
	check("a rule for everyone", "everything", [5]error{})
	check("a rule for everyone", "alice", [5]error{})
}

// TestReachGives: nobody gives access to machines, clusters and databases beyond their own, by name, group,
// label or all, as accounts and for a time they do not have.
func TestReachGives(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	prod, err := s.SaveMachineGroup(MachineGroup{Name: "Production"}, "alice", "test")
	if err != nil {
		t.Fatal(err)
	}
	dbs, err := s.SaveMachineGroup(MachineGroup{Name: "Databases", Parent: prod.ID}, "alice", "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Machine{
		{Name: "web", Address: "192.0.2.1:22", User: "beacon", Groups: []string{dbs.ID}},
		{Name: "db", Address: "192.0.2.2:22", User: "beacon", Labels: map[string]string{"env": "prod"}},
		{Name: "nas", Address: "192.0.2.3:22", User: "beacon"},
	} {
		if err := s.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	agentToken(t, s, Agent{Name: "admin", Owner: "alice", Preset: PresetOwner, MachineAccess: MachineAccess{Access: AccessNamed, Machines: []string{"box"},
		MachineUntil: map[string]time.Time{"box": now.Add(48 * time.Hour)}}})
	mine := []Subject{{Kind: SubjectAgent, Name: "admin"}}
	for _, r := range []AccessRule{
		{Name: "a group", Subjects: mine, Machines: MachineSelector{Groups: []string{prod.ID}}},
		{Name: "a label, two accounts", Subjects: mine, Machines: MachineSelector{Labels: []LabelSelector{{Key: "env", Value: "prod"}}}, Accounts: []string{"beacon", "deploy"}},
		{Name: "off", Subjects: mine, Machines: MachineSelector{All: true}, Disabled: true},
		{Name: "clusters", Subjects: mine, Clusters: MachineSelector{Groups: []string{prod.ID}}},
		{Name: "databases", Subjects: mine, Databases: MachineSelector{All: true}, DatabaseAccounts: []string{"app"}, ValidUntil: now.Add(24 * time.Hour)},
	} {
		if _, _, err := s.SaveAccessRule(r, 0, "alice", "test", nil); err != nil {
			t.Fatal(err)
		}
	}
	admin, _ := s.Principal("agent:admin")
	reach := s.Reach(admin)
	names := func(n ...string) MachineSelector { return MachineSelector{Names: n} }
	in := func(d time.Duration) time.Time { return now.Add(d) }
	for _, c := range []struct {
		name string
		rule AccessRule
		may  bool
	}{
		{"nothing", AccessRule{}, true},
		{"a machine of the group", AccessRule{Machines: names("web")}, true},
		{"the group", AccessRule{Machines: MachineSelector{Groups: []string{prod.ID}}}, true},
		{"a group under it", AccessRule{Machines: MachineSelector{Groups: []string{dbs.ID}}}, true},
		{"a machine outside", AccessRule{Machines: names("web", "nas")}, false},
		{"every machine", AccessRule{Machines: MachineSelector{All: true}}, false},
		{"another group", AccessRule{Machines: MachineSelector{Groups: []string{"other"}}}, false},
		{"a labelled machine as every account", AccessRule{Machines: names("db")}, false},
		{"a labelled machine as its accounts", AccessRule{Machines: names("db"), Accounts: []string{"deploy", "beacon"}}, true},
		{"a labelled machine as another account", AccessRule{Machines: names("db"), Accounts: []string{"deploy", "root"}}, false},
		{"the label", AccessRule{Machines: MachineSelector{Labels: []LabelSelector{{Key: "env", Value: "prod"}}}, Accounts: []string{"deploy"}}, true},
		{"the label with any value", AccessRule{Machines: MachineSelector{Labels: []LabelSelector{{Key: "env"}}}, Accounts: []string{"deploy"}}, false},
		{"a machine for longer", AccessRule{Machines: names("box")}, false},
		{"a machine for as long", AccessRule{Machines: names("box"), ValidUntil: in(48 * time.Hour)}, true},
		{"a machine for less", AccessRule{Machines: names("box"), MachineUntil: map[string]time.Time{"box": in(time.Hour)}}, true},
		{"the group's clusters", AccessRule{Clusters: MachineSelector{Groups: []string{dbs.ID}}}, true},
		{"every cluster", AccessRule{Clusters: MachineSelector{All: true}}, false},
		{"databases without an end", AccessRule{Databases: MachineSelector{All: true}, DatabaseAccounts: []string{"app"}}, false},
		{"databases as every account", AccessRule{Databases: MachineSelector{All: true}, ValidUntil: in(time.Hour)}, false},
		{"databases as the account, for less", AccessRule{Databases: MachineSelector{Groups: []string{"other"}}, DatabaseAccounts: []string{"app"}, ValidUntil: in(time.Hour)}, true},
	} {
		if err := reach.Gives(c.rule); (err == nil) != c.may || err != nil && !errors.Is(err, ErrBeyondReach) {
			t.Errorf("%s: %v, want allowed %v", c.name, err, c.may)
		}
	}
	if err := reach.GivesAccess(NamedAccess("web")); err != nil {
		t.Errorf("its own machine: %v", err)
	}
	if reach.GivesAccess(NamedAccess("db")) == nil || reach.GivesAccess(AllAccess()) == nil {
		t.Error("a subject's own access, which is as every account, went beyond the reach")
	}

	everything := AccessRule{Machines: MachineSelector{All: true}, Clusters: MachineSelector{All: true}, Databases: MachineSelector{All: true}}
	alice, _ := s.AccountPrincipal("alice")
	if err := s.Reach(alice).Gives(everything); err != nil {
		t.Errorf("an owner: %v", err)
	}
	// an OAuth sign-in is held to its consent as well, and one without machines:ssh gives no machine
	for _, c := range []struct {
		access MachineAccess
		rule   AccessRule
		may    bool
	}{
		{AllAccess(), AccessRule{Machines: names("web")}, true},
		{AllMachines(), AccessRule{Machines: names("web")}, true},
		{AllMachines(), AccessRule{Clusters: MachineSelector{Groups: []string{dbs.ID}}}, false},
		{NamedAccess("web"), AccessRule{Machines: names("web")}, true},
		{NamedAccess("web"), AccessRule{Machines: MachineSelector{Groups: []string{dbs.ID}}}, false},
		{NamedAccess("nas"), AccessRule{Machines: names("web")}, false},
		{NamedAccess("web"), AccessRule{Databases: MachineSelector{All: true}, DatabaseAccounts: []string{"app"}, ValidUntil: in(time.Hour)}, false},
	} {
		issued, err := s.CreateGrant(Grant{Agent: "admin", Client: "lbc_x", ClientName: "Client", Preset: PresetOwner, Expires: in(time.Hour), MachineAccess: c.access}, false)
		if err != nil {
			t.Fatal(err)
		}
		p, _ := s.Authenticate(issued.Access)
		if err := s.Reach(p).Gives(c.rule); (err == nil) != c.may {
			t.Errorf("a sign-in for %s gives %s: %v", c.access, RuleSummary(c.rule), err)
		}
	}
	reader, _ := agentToken(t, s, Agent{Name: "reader", Owner: "alice", Preset: "readonly", MachineAccess: AllAccess()})
	if s.Reach(reader).Gives(AccessRule{Machines: names("web")}) == nil {
		t.Error("an agent that may not use machines gives one")
	}
}

// TestReachMoves: a change of labels, of groups or of a group's place is held to what whoever makes it may
// give, as far as a rule selects something anew by it, whoever that rule is for.
func TestReachMoves(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "operator")
	if _, err := s.DeleteAccessRule(EveryoneRuleID, "alice", "test", nil); err != nil { // which gives bob every machine
		t.Fatal(err)
	}
	group := func(name, parent string) MachineGroup {
		t.Helper()
		g, err := s.SaveMachineGroup(MachineGroup{Name: name, Parent: parent}, "alice", "test")
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	dev, prod := group("dev", ""), group("prod", "")
	web := group("web", dev.ID)
	box := Machine{Name: "box", Address: "192.0.2.1:22", User: "beacon", Groups: []string{prod.ID}, Labels: map[string]string{"env": "prod"}}
	if err := s.PutMachine(box); err != nil {
		t.Fatal(err)
	}
	main, orders := Cluster{Name: "main", Groups: []string{prod.ID}}, Database{Name: "orders", Groups: []string{prod.ID}}
	agentToken(t, s, Agent{Name: "ops", Owner: "alice", Preset: "operator"})
	ops, bob, all := Subject{Kind: SubjectAgent, Name: "ops"}, Subject{Kind: SubjectPerson, Name: "bob"}, MachineSelector{All: true}
	label := func(v string) MachineSelector {
		return MachineSelector{Labels: []LabelSelector{{Key: "env", Value: v}}}
	}
	in := func(g MachineGroup) MachineSelector { return MachineSelector{Groups: []string{g.ID}} }
	for _, r := range []AccessRule{
		{Subjects: []Subject{ops, bob}, Machines: all, Accounts: []string{"logs"}},
		{Subjects: []Subject{ops, bob}, Machines: label("dev"), Clusters: label("dev"), Databases: label("dev")},
		{Subjects: []Subject{{Kind: SubjectEveryone}}, Machines: label("logs"), Accounts: []string{"logs"}},
		{Subjects: []Subject{{Kind: SubjectEveryone}}, Machines: label("off"), Disabled: true},
		{Subjects: []Subject{{Kind: SubjectEveryone}}, Machines: label("later"), ValidFrom: now.Add(time.Hour)},
		{Subjects: []Subject{{Kind: SubjectEveryone}}, Machines: in(dev), Clusters: in(dev), Databases: in(dev)},
	} {
		r.Name = "rule"
		if _, _, err := s.SaveAccessRule(r, 0, "alice", "test", nil); err != nil {
			t.Fatal(err)
		}
	}
	to := func(env string, groups ...string) (Machine, Cluster, Database) {
		l := map[string]string{"env": env}
		return Machine{Name: "box", Labels: l, Groups: groups}, Cluster{Name: "main", Labels: l, Groups: groups}, Database{Name: "orders", Labels: l, Groups: groups}
	}
	for _, key := range []string{"agent:ops", "user:bob"} {
		p, _ := s.Principal(key)
		reach := s.Reach(p)
		for _, c := range []struct {
			name               string
			env                string
			group              string
			machine, elsewhere bool // whether a machine may be moved so, and a cluster and a database
		}{
			{"nothing a rule names", "test", prod.ID, true, true},
			{"a label of its own rule", "dev", prod.ID, false, false},
			{"a label of a rule for others, as an account it has", "logs", prod.ID, true, true},
			{"a label of a rule that is off", "off", prod.ID, true, true},
			{"a label of a rule that begins later", "later", prod.ID, false, true},
			{"a group a rule names", "prod", dev.ID, false, false},
			{"a group under it", "prod", web.ID, false, false},
		} {
			m, k, d := to(c.env, c.group)
			for what, got := range map[string]struct {
				err error
				may bool
			}{
				"machine": {reach.MovesMachine(box, m), c.machine}, "new machine": {reach.MovesMachine(Machine{Name: "box"}, m), c.machine},
				"cluster": {reach.MovesCluster(main, k), c.elsewhere}, "database": {reach.MovesDatabase(orders, d), c.elsewhere},
			} {
				if (got.err == nil) != got.may || got.err != nil && !errors.Is(got.err, ErrBeyondReach) {
					t.Errorf("%s, %s to %s: %v, want allowed %v", key, what, c.name, got.err, got.may)
				}
			}
		}
		if m, _, _ := to("dev", web.ID); reach.MovesMachine(m, m) != nil {
			t.Errorf("%s: no change of labels or groups is refused", key)
		}
		moved := prod
		moved.Parent = web.ID
		if err := reach.MovesGroup(moved); !errors.Is(err, ErrBeyondReach) {
			t.Errorf("%s moves the group of box under one a rule names: %v", key, err)
		}
		moved.Parent, moved.Note = "", "production"
		if err := reach.MovesGroup(moved); err != nil {
			t.Errorf("%s notes a group: %v", key, err)
		}
		if err := reach.MovesGroup(MachineGroup{ID: "new", Name: "new", Parent: dev.ID}); err != nil {
			t.Errorf("%s adds an empty group: %v", key, err)
		}
	}
	alice, _ := s.AccountPrincipal("alice")
	if m, _, _ := to("dev", dev.ID); s.Reach(alice).MovesMachine(box, m) != nil {
		t.Error("an owner, who reaches everything, is held")
	}
}

// TestAgentLinksFollowTheirMaker: an invitation or a reset link an agent made works only while the agent,
// with the credential it made it with, could still make it.
func TestAgentLinksFollowTheirMaker(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "carol", "owner")
	invite(t, s, "vic", "viewer")
	_, by := agentToken(t, s, Agent{Name: "admin", Owner: "carol", Preset: PresetOwner, MachineAccess: AllAccess()})
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "what an owner reaches", Subjects: []Subject{{Kind: SubjectAgent, Name: "admin"}},
		Clusters: MachineSelector{All: true}, Databases: MachineSelector{All: true}}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	_, custom := agentToken(t, s, Agent{Name: "custom", Owner: "carol", Preset: PresetCustom, Scopes: []string{"accounts:write", "status:read", "sessions:read"}})
	works := func(what, code string, want error) {
		t.Helper()
		if _, err := s.Link("", code); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", what, err, want)
		}
	}
	inv, _, _ := s.CreateInvitation("owner", "", by)
	reset, _, _ := s.CreateResetLink("vic", by)
	works("an administering agent's invitation of an owner", inv, nil)
	works("its reset link", reset, nil)
	viewer, _, _ := s.CreateInvitation("viewer", "", custom)
	works("a custom agent's invitation within its scopes", viewer, nil)
	over, _, _ := s.CreateInvitation("oncall", "", custom)
	works("a custom agent's invitation beyond its scopes", over, ErrLinkWithdrawn)
	theirs, _, _ := s.CreateResetLink("vic", custom)
	works("a reset link of an agent that does not administer", theirs, ErrLinkWithdrawn)
	bare, _, _ := s.CreateInvitation("viewer", "", LinkMaker{Name: "x", Key: "agent:admin"})
	works("a link that names no credential of its agent", bare, ErrLinkWithdrawn)

	narrow := func(preset string) {
		t.Helper()
		if _, err := s.UpdateAgent("admin", func(a *Agent) error { a.Preset = preset; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	narrow("operator")
	works("an invitation of an agent made an operator", inv, ErrLinkWithdrawn)
	narrow(PresetOwner)
	works("the invitation once it administers again", inv, nil)

	// through an OAuth sign-in, within what it was allowed and for as long as it lasts
	issued, err := s.CreateGrant(Grant{Agent: "admin", Client: "lbc_x", ClientName: "Client", Preset: PresetOwner, Expires: now.Add(time.Hour), MachineAccess: NamedAccess("web")}, false)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.Authenticate(issued.Access)
	signedIn := LinkMaker{Name: p.Name(), Key: p.Key(), Cred: p.Cred()}
	viewer, _, _ = s.CreateInvitation("viewer", "", signedIn)
	works("an invitation through a sign-in", viewer, nil)
	over, _, _ = s.CreateInvitation("operator", "", signedIn)
	works("an invitation beyond the sign-in's machines", over, ErrLinkWithdrawn)
	if err := s.RevokeGrant(p.Grant); err != nil {
		t.Fatal(err)
	}
	works("an invitation whose sign-in ended", viewer, ErrLinkWithdrawn)

	// revoking the token it was made with, and a new one of the same name
	if err := s.RevokeToken(strings.TrimPrefix(by.Cred, "token:")); err != nil {
		t.Fatal(err)
	}
	works("an invitation whose token was revoked", inv, ErrLinkWithdrawn)
	*now = now.Add(time.Minute)
	if _, tok, err := s.CreateAgentToken("admin", time.Hour, "carol"); err != nil || "token:"+tok.Name != by.Cred {
		t.Fatalf("the same name again: %v %v", tok.Name, err)
	}
	works("the invitation under a newer token of that name", inv, ErrLinkWithdrawn)

	// demoting the person takes away the links their agents made, for good
	viewer, _, _ = s.CreateInvitation("viewer", "", custom)
	works("an invitation before", viewer, nil)
	role := func(r string) {
		t.Helper()
		if _, err := s.UpdateAccount("carol", func(a *Account) error { a.Role = r; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	role("operator")
	role("owner")
	works("an invitation by the agent of an owner demoted and promoted again", viewer, ErrBadLink)
	viewer, _, _ = s.CreateInvitation("viewer", "", custom)
	works("a new one", viewer, nil)
	if _, err := s.RemoveAgent("custom"); err != nil {
		t.Fatal(err)
	}
	works("an invitation of a removed agent", viewer, ErrBadLink)
}

// TestClaimNeverMakesAnAdministrator: a legacy token with every scope becomes a custom agent, never one
// with the owner preset, nor a credential of one that has it.
func TestClaimNeverMakesAnAdministrator(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	if _, err := s.CreateAgent(Agent{Name: "admin", Owner: "alice", Preset: PresetOwner}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateToken("script", PeopleScopes, time.Hour, "cli:root"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ClaimToken("script", "alice", "", PresetOwner, "alice", nil); !errors.Is(err, ErrClaimWidens) {
		t.Errorf("claimed with the owner preset: %v", err)
	}
	if _, _, err := s.ClaimToken("script", "alice", "admin", "", "alice", nil); err == nil {
		t.Error("claimed into an agent that administers")
	}
	a, _, err := s.ClaimToken("script", "alice", "", "", "alice", nil)
	if err != nil || a.Preset != PresetCustom {
		t.Errorf("claimed as %s: %v", a.Preset, err)
	}
}

// TestChecksAreAskedInTheWrite: what whoever makes a change may give is asked in the transaction that makes
// it, while no other write happens, of the agent as it is then; and a refusal leaves nothing behind.
func TestChecksAreAskedInTheWrite(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	agentToken(t, s, Agent{Name: "claude", Owner: "alice", Preset: "readonly"})
	refused := errors.New("refused")
	asked := 0
	check := func() error {
		asked++
		done := make(chan error, 1)
		go func() {
			_, err := s.UpdateAccount("alice", func(a *Account) error { a.DisplayName = "Alice"; return nil })
			done <- err
		}()
		t.Cleanup(func() { <-done })
		select {
		case <-done:
			t.Error("another write went ahead while the check was asked")
			done <- nil
		case <-time.After(50 * time.Millisecond):
		}
		if p, ok := s.AccountPrincipal("alice"); !ok || s.Reach(p).GivesAccess(AllAccess()) != nil {
			t.Error("a check cannot read the store")
		}
		return refused
	}
	ofClaude := func(a Agent) error {
		if a.Name != "claude" || a.Preset != "readonly" {
			t.Errorf("asked about %+v", a)
		}
		return check()
	}
	key, err := ParseSSHKey("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGdW4IRo2jQ8l5gDLrPqSYl7Dl1VcA3KLb5aR7Fo3uqo")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateToken("script", AgentScopes("readonly", nil), 24*time.Hour, "test"); err != nil {
		t.Fatal(err)
	}
	for what, change := range map[string]func() error{
		"an agent": func() error {
			_, err := s.CreateAgentRecorded(Agent{Name: "codex", Owner: "alice", Preset: "readonly"}, nil, check, nil)
			return err
		},
		"a token": func() error {
			_, _, err := s.CreateAgentTokenRecorded("claude", time.Hour, "test", "", ofClaude, nil)
			return err
		},
		"a key":   func() error { _, err := s.AddAgentSSHKeyRecorded("claude", key, ofClaude, nil); return err },
		"a claim": func() error { _, _, err := s.ClaimToken("script", "alice", "claude", "", "test", ofClaude); return err },
	} {
		before := asked
		if err := change(); !errors.Is(err, refused) || asked != before+1 {
			t.Errorf("%s: %v, asked %d times", what, err, asked-before)
		}
	}
	a, _ := s.Agent("claude")
	if _, made := s.Agent("codex"); made || len(a.SSHKeys) != 0 || len(s.AgentTokens("claude")) != 1 {
		t.Errorf("a refused change was made: %+v, %d tokens", a, len(s.AgentTokens("claude")))
	}
}
