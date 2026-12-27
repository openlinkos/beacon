package store

import (
	"errors"
	"testing"
	"time"
)

// TestAllIsEverything: all, given to an agent, is every machine, cluster and database, later ones included, as
// far as its person reaches them; so an owner's agent with the owner role gives what an owner gives. One given
// machines by name, or all before it meant more than machines, gives none of that.
func TestAllIsEverything(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "operator")
	if _, err := s.DeleteAccessRule(EveryoneRuleID, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	cluster := func(name string) Cluster {
		_, c, err := s.AddCluster(Cluster{Name: name, Server: "https://" + name + ".example.com", Credential: CredentialToken, Sealed: []byte("sealed")}, false, "alice", "test", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	database := func(name string) Database {
		_, d, err := s.AddDatabase(Database{Name: name, Engine: "postgres", Address: name + ".example.com:5432", Accounts: []DatabaseAccount{{Name: "app"}}}, false, "alice", "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	put := func(name string) Machine {
		m := Machine{Name: name, Address: name + ".example.com:22", User: "ops"}
		if err := s.PutMachine(m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	web, prod, orders := put("web"), cluster("prod"), database("orders")
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "bob", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}}, Machines: MachineSelector{Names: []string{"web"}},
		Databases: MachineSelector{Names: []string{"orders"}}}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	reads := func(p Principal, m Machine, c Cluster, d Database) [3]bool {
		return [3]bool{p.Allows(m, "ops"), p.UsesCluster(c), p.UsesDatabase(d, "app")}
	}
	agent := func(name string) Principal {
		t.Helper()
		p, ok := s.Principal("agent:" + name)
		if !ok {
			t.Fatalf("no agent %s", name)
		}
		return p
	}
	agentToken(t, s, Agent{Name: "root", Owner: "alice", Preset: PresetOwner, MachineAccess: AllAccess()})
	agentToken(t, s, Agent{Name: "older", Owner: "alice", Preset: PresetOwner, MachineAccess: AllMachines()})
	agentToken(t, s, Agent{Name: "some", Owner: "alice", Preset: PresetOwner, MachineAccess: NamedAccess("web", "db")})
	agentToken(t, s, Agent{Name: "bobs", Owner: "bob", Preset: "operator", MachineAccess: AllAccess()})
	db, staging, ledger := put("db"), cluster("staging"), database("ledger") // added later
	for _, c := range []struct {
		agent       string
		first, then [3]bool
		everything  bool
	}{
		{"root", [3]bool{true, true, true}, [3]bool{true, true, true}, true},
		{"older", [3]bool{true, false, false}, [3]bool{true, false, false}, false},
		{"some", [3]bool{true, false, false}, [3]bool{true, false, false}, false},
		{"bobs", [3]bool{true, false, true}, [3]bool{false, false, false}, false}, // no more than its person
	} {
		p := agent(c.agent)
		if got := reads(p, web, prod, orders); got != c.first {
			t.Errorf("%s uses a machine, a cluster, a database: %v, want %v", c.agent, got, c.first)
		}
		if got := reads(p, db, staging, ledger); got != c.then {
			t.Errorf("%s uses those added later: %v, want %v", c.agent, got, c.then)
		}
		if p.IsEverything() != c.everything {
			t.Errorf("%s reaches %s", c.agent, p.Summary())
		}
		reach := s.Reach(p)
		if err := reach.GivesScope(AuditScope); (err == nil) != c.everything {
			t.Errorf("%s gives the auditor's reading: %v", c.agent, err)
		}
		if err := reach.GivesAccess(AllAccess()); (err == nil) != c.everything {
			t.Errorf("%s gives all: %v", c.agent, err)
		}
		if err := reach.GivesRole("owner"); (err == nil) != c.everything {
			t.Errorf("%s gives the owner role: %v", c.agent, err)
		}
	}
	if err := s.Reach(agent("some")).GivesAccess(NamedAccess("web")); err != nil {
		t.Errorf("a machine of its own: %v", err)
	}

	// a browser sign-in goes with the clusters only when its consent page said so, and never beyond its agent
	signIn := func(name string, access MachineAccess) Principal {
		in, err := s.CreateGrant(Grant{Agent: name, Client: "lbc_x", ClientName: "Client", MachineAccess: access, Expires: now.Add(time.Hour)}, false)
		if err != nil {
			t.Fatal(err)
		}
		p, ok := s.Authenticate(in.Access)
		if !ok {
			t.Fatalf("the sign-in of %s does not work", name)
		}
		return p
	}
	if p := signIn("root", AllAccess()); !p.UsesCluster(prod) || !p.UsesDatabase(ledger, "app") || s.Reach(p).GivesRole(RoleAuditor) != nil || s.Reach(p).GivesRole("owner") != nil {
		t.Error("a sign-in allowed all does not administer as its agent")
	}
	if p := signIn("root", AllMachines()); p.UsesCluster(prod) || !errors.Is(s.Reach(p).GivesRole(RoleAuditor), ErrRoleReach) || !errors.Is(s.Reach(p).GivesAccess(AllAccess()), ErrBeyondReach) {
		t.Error("a sign-in from before all covered clusters uses or gives them")
	}
	if p := signIn("some", AllAccess()); p.UsesCluster(prod) || p.IsAll() || s.Reach(p).GivesRole(RoleAuditor) == nil {
		t.Error("a sign-in reaches more than its agent")
	}

	// chosen again, all is everything; narrowed, it is gone at once
	set := func(name string, access MachineAccess) Principal {
		if _, err := s.UpdateAgent(name, func(a *Agent) error { a.MachineAccess = access; return nil }); err != nil {
			t.Fatal(err)
		}
		return agent(name)
	}
	if p := set("older", AllAccess()); !p.UsesCluster(prod) || !p.IsEverything() {
		t.Error("all chosen again leaves the clusters out")
	}
	if p := set("root", NamedAccess("web")); p.UsesCluster(prod) || p.UsesDatabase(orders, "app") || p.Allows(db, "ops") || s.Reach(p).GivesRole(RoleAuditor) == nil {
		t.Error("an agent narrowed to a machine keeps the rest")
	}
}
