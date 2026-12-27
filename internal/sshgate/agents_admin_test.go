package sshgate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// agentOf makes owner's agent with a token of its own, and is it.
func (e *env) agentOf(t *testing.T, name, owner, preset string, access store.MachineAccess) Actor {
	t.Helper()
	if _, err := e.st.CreateAgent(store.Agent{Name: name, Owner: owner, Preset: preset, MachineAccess: access}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.st.CreateAgentToken(name, time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := e.st.Authenticate(secret)
	if !ok {
		t.Fatalf("the token of %s does not work", name)
	}
	return Actor{Name: p.Name(), Via: "api", Key: p.Key(), Cred: p.Cred()}
}

// signedIn is the agent called name signed in through OAuth, held to preset and access.
func (e *env) signedIn(t *testing.T, name, preset string, access store.MachineAccess) Actor {
	t.Helper()
	g, err := e.st.CreateGrant(store.Grant{Agent: name, Client: "client", ClientName: "Client", Preset: preset, MachineAccess: access,
		Expires: time.Now().Add(time.Hour)}, false)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := e.st.Agent(name)
	return Actor{Name: a.Owner + " / " + name, Via: "mcp", Key: "agent:" + name, Cred: "grant:" + g.Grant.ID}
}

// role gives username another role.
func (e *env) role(t *testing.T, username, role string) {
	t.Helper()
	if _, err := e.st.UpdateAccount(username, func(a *store.Account) error { a.Role = role; return nil }); err != nil {
		t.Fatal(err)
	}
}

// TestAgentsAdministerByPermission: what a person administers with machines:write an agent that holds it does
// too, recorded as its own; without the scope, or once its owner's role no longer gives it, or as a token of
// its own, it is refused and nothing is recorded. What only an owner decides takes an owner's agent with the
// owner preset.
func TestAgentsAdministerByPermission(t *testing.T) {
	t.Parallel()
	e := telnetPeople(t)
	ctx := context.Background()
	e.person(t, "carol", "operator")
	root := e.agentOf(t, "root", "alice", store.PresetOwner, store.AllAccess())
	operator := e.agentOf(t, "helper", "bob", "operator", store.AllAccess())
	oncall := e.agentOf(t, "worker", "alice", "oncall", store.AllAccess())
	fallen := e.agentOf(t, "fallen", "carol", "operator", store.AllAccess())
	e.role(t, "carol", "viewer")
	bare := e.token(t, "bare", store.AllAccess())

	cli := Actor{Name: "cli:root", Via: "cli"}
	n := 0
	next := func(prefix string) string { n++; return fmt.Sprintf("%s-%d", prefix, n) }
	machine := func(who Actor, in MachineInput) error { // a connector machine: nothing is dialled
		in.Name, in.Address, in.ConnectorKey = next("nat"), store.ConnectorAddress, authorized(testutil.Signer(t))
		_, err := e.g.Add(ctx, who, in)
		return err
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	rule := func() store.AccessRule {
		return store.AccessRule{Name: next("rule"), Subjects: []store.Subject{{Kind: store.SubjectPerson, Name: "bob"}}, Machines: store.MachineSelector{Names: []string{"box"}}}
	}
	saved := func() store.AccessRule {
		v, err := e.g.SaveAccessRule(ctx, cli, rule(), 0)
		must(err)
		return v.AccessRule
	}
	_, err := e.g.Add(ctx, cli, MachineInput{Name: "switch-1", Address: "192.0.2.7", Protocol: "telnet"})
	must(err)
	database := func(critical bool) string {
		name := next("orders")
		_, err := e.g.AddDatabase(ctx, cli, DatabaseInput{Name: name, Engine: "postgres", Address: "192.0.2.8:5432", TLS: "off",
			Accounts: []store.MachineAccount{{Name: "app"}}, Critical: critical})
		must(err)
		return name
	}
	orders, user, pw := database(false), "admin", telnetPassword
	job := func() ScheduleView {
		v, err := e.g.SaveSchedule(ctx, consoleAlice, store.JobSchedule{Name: next("job"), Command: "true", Machines: []string{"box"}, Every: 60, Enabled: true}, 0)
		must(err)
		return v
	}
	on := true

	for _, op := range []struct {
		name    string
		owners  bool   // takes an agent that administers
		tokens  bool   // a token of its own does it too, as before
		silent  bool   // leaves no record: it reads, or stops at what was given
		want    error  // what who may do it gets
		refused error  // what the others get; ErrForbidden when nil
		undo    func() // on the host, after a success
		do      func(who Actor) error
	}{
		{name: "add a rule", do: func(who Actor) error { _, err := e.g.SaveAccessRule(ctx, who, rule(), 0); return err }},
		{name: "change a rule", do: func(who Actor) error {
			r := saved()
			r.Subjects = []store.Subject{{Kind: store.SubjectPerson, Name: "carol"}}
			_, err := e.g.SaveAccessRule(ctx, who, r, 0)
			return err
		}},
		{name: "remove a rule", do: func(who Actor) error { return e.g.DeleteAccessRule(ctx, who, saved().ID) }},
		{name: "ask what someone reaches", silent: true, do: func(who Actor) error { _, err := e.g.Access(who, "user:bob"); return err }},
		{name: "add a machine with another account", do: func(who Actor) error { return machine(who, MachineInput{User: "deploy"}) }},
		{name: "give a host key of another kind", do: func(who Actor) error { return machine(who, MachineInput{HostKey: ecdsaKey(t)}) }},
		{name: "set a machine up with a login", silent: true, want: ErrBadInput, do: func(who Actor) error {
			_, err := e.g.SetupMachine(ctx, who, "box", SetupInput{Username: "not a user"})
			return err
		}},
		{name: "keep a device's login", do: func(who Actor) error {
			_, err := e.g.SetTelnetLogin(ctx, who, "switch-1", "", TelnetLoginInput{Username: &user, Password: &pw})
			return err
		}},
		{name: "forget a device's login", do: func(who Actor) error {
			e.keptLogin(t, "switch-1", TelnetLoginInput{})
			_, err := e.g.ClearTelnetLogin(ctx, who, "switch-1", "")
			return err
		}},
		{name: "keep a database's login", do: func(who Actor) error {
			_, err := e.g.SetDatabaseLogin(ctx, who, orders, "app", DatabaseLoginInput{User: &user, Password: &pw})
			return err
		}},
		{name: "switch another's job off", refused: ErrNoSchedule, do: func(who Actor) error {
			s := job().JobSchedule
			s.Enabled = false
			_, err := e.g.SaveSchedule(ctx, who, s, 0)
			return err
		}},
		{name: "remove another's job", refused: ErrNoSchedule, do: func(who Actor) error { return e.g.DeleteSchedule(ctx, who, job().ID) }},
		{name: "pause access", tokens: true, undo: func() { must(e.g.SetPaused(ctx, cli, false)) }, do: func(who Actor) error { return e.g.SetPaused(ctx, who, true) }},
		{name: "resume access", owners: true, refused: ErrResumeForbidden, undo: func() {}, do: func(who Actor) error {
			must(e.g.SetPaused(ctx, cli, true))
			err := e.g.SetPaused(ctx, who, false)
			if err != nil {
				must(e.g.SetPaused(ctx, cli, false))
			}
			return err
		}},
		{name: "mark a machine critical", owners: true, do: func(who Actor) error { return machine(who, MachineInput{Critical: true}) }},
		{name: "change a critical machine", owners: true, do: func(who Actor) error {
			name := next("core")
			must(func() error {
				_, err := e.g.Add(ctx, cli, MachineInput{Name: name, Address: store.ConnectorAddress, ConnectorKey: authorized(testutil.Signer(t)), Critical: true})
				return err
			}())
			note := "seen"
			_, err := e.g.Update(ctx, who, name, MachineUpdate{Note: &note})
			return err
		}},
		{name: "mark a database critical", owners: true, do: func(who Actor) error {
			_, err := e.g.UpdateDatabase(ctx, who, database(false), DatabaseUpdate{Critical: &on})
			return err
		}},
		{name: "keep a critical database's login", owners: true, do: func(who Actor) error {
			_, err := e.g.SetDatabaseLogin(ctx, who, database(true), "app", DatabaseLoginInput{User: &user, Password: &pw})
			return err
		}},
	} {
		t.Run(op.name, func(t *testing.T) {
			may := []Actor{root}
			mayNot := []Actor{oncall, fallen}
			if op.owners {
				mayNot = append(mayNot, operator)
			} else {
				may = append(may, operator)
			}
			if op.tokens {
				may = append(may, bare)
			} else {
				mayNot = append(mayNot, bare)
			}
			by := func(who Actor) (n int) {
				for _, a := range e.st.AuditLog(1000) {
					if a.Actor == who.Name {
						n++
					}
				}
				return n
			}
			for _, who := range may {
				before := by(who)
				if err := op.do(who); !errors.Is(err, op.want) {
					t.Errorf("%s: %v", who.Name, err)
				} else if after := by(who); !op.silent && after == before {
					t.Errorf("%s: not in the operation log under its name", who.Name)
				}
				if op.undo != nil {
					op.undo()
				}
			}
			want := op.refused
			if want == nil {
				want = ErrForbidden
			}
			for _, who := range mayNot {
				before := by(who)
				if err := op.do(who); !errors.Is(err, want) {
					t.Errorf("%s is not refused: %v", who.Name, err)
				}
				if after := by(who); after != before {
					t.Errorf("%s: a refusal left %d records", who.Name, after-before)
				}
			}
		})
	}
	e.noSecretAnywhere(t)
	for _, who := range []Actor{root, operator} { // who may set a login reads none back
		ds, err := e.g.Databases(who)
		if err != nil || len(ds) == 0 {
			t.Fatalf("%s sees %d databases: %v", who.Name, len(ds), err)
		}
		if b, _ := json.Marshal(ds); strings.Contains(string(b), pw) || !strings.Contains(string(b), `"login_set":true`) {
			t.Errorf("the databases as %s sees them: %s", who.Name, b)
		}
	}
	if _, err := e.g.Add(ctx, root, MachineInput{Name: "as-root", Address: store.ConnectorAddress, ConnectorKey: authorized(testutil.Signer(t)), User: "root"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("an agent that administers signs Beacon in as root: %v", err)
	}
}

// TestRulesGiveNoMoreThanHeld: a rule gives no more than whoever writes it may use, people and agents alike:
// not other machines, accounts, databases or clusters, nor for longer, to others or to themselves. What narrows a rule, or
// keeps what it gave, is not held to it. An owner gives everything; their agent, which administers, only what
// its own rules reach.
func TestRulesGiveNoMoreThanHeld(t *testing.T) {
	t.Parallel()
	e := telnetPeople(t)
	ctx := context.Background()
	e.person(t, "dave", "oncall")
	cli := Actor{Name: "cli:root", Via: "cli"}
	if _, err := e.st.DeleteAccessRule(store.EveryoneRuleID, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"orders", "ledger"} {
		if _, err := e.g.AddDatabase(ctx, cli, DatabaseInput{Name: name, Engine: "postgres", Address: "192.0.2.8:5432", TLS: "off",
			Accounts: []store.MachineAccount{{Name: "app"}, {Name: "admin"}}}); err != nil {
			t.Fatal(err)
		}
	}
	save := func(who Actor, r store.AccessRule) (store.AccessRule, error) {
		v, err := e.g.SaveAccessRule(ctx, who, r, 0)
		return v.AccessRule, err
	}
	subject := func(key string) []store.Subject { s, _ := store.SubjectOf(key); return []store.Subject{s} }
	all, names := store.MachineSelector{All: true}, func(n ...string) store.MachineSelector { return store.MachineSelector{Names: n} }
	held := store.AccessRule{Name: "held", Subjects: subject("user:bob"), Machines: all, Accounts: []string{"beacon"},
		Databases: names("orders"), DatabaseAccounts: []string{"app"}}
	if _, err := save(cli, held); err != nil {
		t.Fatal(err)
	}
	bobs := e.agentOf(t, "helper", "bob", "operator", store.AllMachines())
	root := e.agentOf(t, "root", "alice", store.PresetOwner, store.AllMachines())
	boxed := e.agentOf(t, "boxed", "alice", store.PresetOwner, store.NamedAccess("box"))

	give := func(change func(*store.AccessRule)) store.AccessRule {
		r := store.AccessRule{Name: "given", Subjects: subject("agent:boxed"), Machines: names("box"), Accounts: []string{"beacon"}}
		change(&r)
		return r
	}
	within := give(func(*store.AccessRule) {})
	beyond := map[string]store.AccessRule{
		"every account of a machine":     give(func(r *store.AccessRule) { r.Accounts = nil }),
		"another account of a machine":   give(func(r *store.AccessRule) { r.Accounts = []string{"beacon", "deploy"} }),
		"another database":               give(func(r *store.AccessRule) { r.Databases = names("ledger") }),
		"every database":                 give(func(r *store.AccessRule) { r.Databases, r.DatabaseAccounts = all, []string{"app"} }),
		"another account of a database":  give(func(r *store.AccessRule) { r.Databases, r.DatabaseAccounts = names("orders"), []string{"admin"} }),
		"a cluster":                      give(func(r *store.AccessRule) { r.Clusters = names("prod") }),
		"to themselves, a database more": give(func(r *store.AccessRule) { r.Subjects, r.Databases = subject("user:bob"), names("ledger") }),
		"one that is switched off":       give(func(r *store.AccessRule) { r.Databases, r.Disabled = names("ledger"), true }),
	}
	if _, _, err := e.st.AddCluster(store.Cluster{Name: "prod", Server: "https://192.0.2.9:6443"}, false, "alice", "test", func(c *store.Cluster) error {
		c.Credential, c.Sealed = store.CredentialToken, []byte("sealed")
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	for what, r := range beyond {
		for _, who := range []Actor{consoleBob, bobs} {
			if _, err := save(who, r); !errors.Is(err, ErrForbidden) || !errors.Is(err, store.ErrBeyondReach) {
				t.Errorf("%s gives %s: %v", who.Name, what, err)
			}
		}
		if given, err := save(consoleAlice, r); err != nil {
			t.Errorf("an owner gives %s: %v", what, err)
		} else if err := e.g.DeleteAccessRule(ctx, consoleBob, given.ID); err != nil { // whoever holds less takes it away
			t.Errorf("a person takes away %s: %v", what, err)
		}
	}
	if _, err := save(consoleBob, within); err != nil {
		t.Errorf("a person gives what they have: %v", err)
	}
	// the agent reaches as every account, its owner as beacon: it gives what both do
	if _, err := save(bobs, within); err != nil {
		t.Errorf("an agent gives what it and its owner have: %v", err)
	}
	orders := give(func(r *store.AccessRule) { r.Databases, r.DatabaseAccounts = names("orders"), []string{"app"} })
	if _, err := save(consoleBob, orders); err != nil {
		t.Errorf("a person gives a database they use: %v", err)
	}
	for _, who := range []Actor{bobs, root} {
		if _, err := save(who, orders); !errors.Is(err, store.ErrBeyondReach) {
			t.Errorf("%s gives a database that only its owner uses: %v", who.Name, err)
		}
		itself := orders
		itself.Subjects = subject(who.Key)
		if _, err := save(who, itself); !errors.Is(err, store.ErrBeyondReach) {
			t.Errorf("%s gives itself its owner's database: %v", who.Name, err)
		}
	}
	// limited to some machines, it writes no rule, not even for those
	for what, r := range map[string]store.AccessRule{"a machine it does not reach": give(func(r *store.AccessRule) { r.Machines = names("elsewhere") }), "its own machine": within} {
		if _, err := save(boxed, r); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "all machines") {
			t.Errorf("an agent limited to box gives %s: %v", what, err)
		}
	}
	// signed in through OAuth, it gives no cluster and no more than the sign-in names
	if _, err := save(cli, store.AccessRule{Name: "root's cluster", Subjects: subject("agent:root"), Clusters: names("prod")}); err != nil {
		t.Fatal(err)
	}
	cluster := store.AccessRule{Name: "prod", Subjects: subject("user:bob"), Clusters: names("prod")}
	if _, err := save(root, cluster); err != nil {
		t.Errorf("an agent gives a cluster it uses: %v", err)
	}
	if _, err := save(e.signedIn(t, "root", store.PresetOwner, store.AllMachines()), cluster); !errors.Is(err, store.ErrBeyondReach) {
		t.Errorf("an OAuth sign-in, which reaches no cluster, gives one: %v", err)
	}

	// a rule that gives more than they have, changed by who holds less
	wide, err := save(consoleAlice, store.AccessRule{Name: "wide", Subjects: append(subject("user:dave"), subject("agent:boxed")...), Machines: names("box"), Databases: names("ledger", "orders")})
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []Actor{consoleBob, bobs} {
		for what, c := range map[string]struct {
			change func(*store.AccessRule)
			ok     bool
		}{
			"describing it":           {func(r *store.AccessRule) { r.Description = "from " + who.Name }, true},
			"switching it off":        {func(r *store.AccessRule) { r.Disabled = true }, true},
			"taking a database out":   {func(r *store.AccessRule) { r.Databases = names("ledger") }, true},
			"taking someone out":      {func(r *store.AccessRule) { r.Subjects = subject("user:dave") }, true},
			"ending it":               {func(r *store.AccessRule) { r.ValidUntil = time.Now().Add(time.Hour) }, true},
			"giving it to themselves": {func(r *store.AccessRule) { r.Subjects = append(slices.Clone(r.Subjects), subject(who.Key)...) }, false},
			"giving another database": {func(r *store.AccessRule) { r.Databases = all }, false},
		} {
			r, _ := e.st.AccessRule(wide.ID)
			r = wideAgain(r, wide)
			if _, err := e.g.SaveAccessRule(ctx, cli, r, 0); err != nil { // as it was
				t.Fatal(err)
			}
			c.change(&r)
			switch _, err := save(who, r); {
			case c.ok && err != nil:
				t.Errorf("%s, %s: %v", who.Name, what, err)
			case !c.ok && !errors.Is(err, store.ErrBeyondReach):
				t.Errorf("%s, %s beyond their own: %v", who.Name, what, err)
			}
		}
		off := wide
		off.Disabled = true
		if _, err := save(cli, off); err != nil {
			t.Fatal(err)
		}
		if _, err := save(who, wide); !errors.Is(err, store.ErrBeyondReach) {
			t.Errorf("%s switches on what gives more than they have: %v", who.Name, err)
		}
	}
}

// wideAgain is rule r as was was, at r's version.
func wideAgain(r, was store.AccessRule) store.AccessRule {
	was.Version = r.Version
	return was
}

// TestPauseNeedsNoMachines: whoever holds machines:write pauses access, a person and an agent alike, with a
// rule for some machines, or for none, and does not resume it: an operator's agent that was stopped cannot
// start itself again. Whoever administers Beacon resumes it, without a machine too.
func TestPauseNeedsNoMachines(t *testing.T) {
	t.Parallel()
	e := telnetPeople(t)
	ctx := context.Background()
	if _, err := e.st.DeleteAccessRule(store.EveryoneRuleID, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	e.person(t, "carol", "operator")
	e.person(t, "dave", "oncall")
	carol, dave := Actor{Name: "carol", Via: "console", Key: "user:carol"}, Actor{Name: "dave", Via: "console", Key: "user:dave"}
	if p, _ := e.st.AccountPrincipal("carol"); !p.NoMachines() {
		t.Fatalf("carol reaches %+v", p.MachineAccess)
	}
	boxed := e.agentOf(t, "boxed", "alice", "operator", store.NamedAccess("box"))
	hers := e.agentOf(t, "hers", "carol", "operator", store.AllAccess())
	worker := e.agentOf(t, "worker", "alice", "oncall", store.AllAccess())
	daves := e.agentOf(t, "daves", "dave", store.PresetOwner, store.AllAccess())
	root := e.agentOf(t, "root", "alice", store.PresetOwner, store.NamedAccess("box"))
	for _, who := range []Actor{carol, boxed, hers} {
		for _, no := range []Actor{dave, worker, daves} {
			if err := e.g.SetPaused(ctx, no, true); !errors.Is(err, ErrForbidden) || e.g.Paused() {
				t.Errorf("%s pauses it: %v", no.Name, err)
			}
		}
		if err := e.g.SetPaused(ctx, who, true); err != nil || !e.g.Paused() {
			t.Errorf("%s pauses it: %v", who.Name, err)
		}
		for _, no := range []Actor{dave, worker, daves, who} {
			if err := e.g.SetPaused(ctx, no, false); !errors.Is(err, ErrResumeForbidden) || !e.g.Paused() {
				t.Errorf("%s resumes it: %v", no.Name, err)
			}
		}
		if err := e.g.SetPaused(ctx, root, false); err != nil || e.g.Paused() {
			t.Errorf("%s resumes it: %v", root.Name, err)
		}
	}
	// an owner's agent resumes it only while its person is an owner
	if err := e.g.SetPaused(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	e.role(t, "carol", "owner") // Beacon keeps an owner
	e.role(t, "alice", "operator")
	if err := e.g.SetPaused(ctx, root, false); !errors.Is(err, ErrResumeForbidden) || !e.g.Paused() {
		t.Errorf("the agent of someone who was an owner resumes it: %v", err)
	}
}

// TestLimitedAgentKeepsToItsMachines: an agent limited to some machines sees and switches off only the saved
// jobs on its machines, and ends no session on another.
func TestLimitedAgentKeepsToItsMachines(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := telnetPeople(t)
	ctx := context.Background()
	other, _ := e.st.Machine("box")
	other.Name = "other"
	if err := e.st.PutMachine(other); err != nil {
		t.Fatal(err)
	}
	boxed := e.agentOf(t, "boxed", "alice", store.PresetOwner, store.NamedAccess("box"))
	save := func(name string, machines ...string) ScheduleView {
		v, err := e.g.SaveSchedule(ctx, consoleBob, store.JobSchedule{Name: name, Command: "true", Machines: machines, Every: 60, Enabled: true}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	mine, wide := save("on box", "box"), save("on both", "box", "other")
	if l, err := e.g.Schedules(boxed); err != nil || len(l) != 1 || l[0].ID != mine.ID {
		t.Errorf("the jobs it oversees: %+v %v", l, err)
	}
	if err := e.g.DeleteSchedule(ctx, boxed, wide.ID); !errors.Is(err, ErrNoSchedule) {
		t.Errorf("it removes a job on another machine: %v", err)
	}
	if err := e.g.DeleteSchedule(ctx, boxed, mine.ID); err != nil {
		t.Errorf("it removes one on its own: %v", err)
	}

	// sessions: alice's shell on other is not its to see, end or share
	id, done := e.shellOf(t, consoleBob, "other")
	if err := e.g.Terminate(ctx, boxed, id, "stop"); !errors.Is(err, ErrTerminateForbidden) {
		t.Errorf("it ends a session on another machine: %v", err)
	}
	if _, err := e.g.Share(ctx, boxed, id, ShareInput{Link: true, Mode: ShareWatch, Minutes: 60}); !errors.Is(err, ErrShareForbidden) {
		t.Errorf("it shares a session on another machine: %v", err)
	}
	if err := e.g.Terminate(ctx, consoleAlice, id, "stop"); err != nil {
		t.Fatal(err)
	}
	<-done
}

// shellOf opens who's shell on machine as the console's terminal does, and says when it has ended.
func (e *env) shellOf(t *testing.T, who Actor, machine string) (string, <-chan error) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := e.g.InteractiveShell(context.Background(), who, machine, ShellIO{Cols: 80, Rows: 24, Output: func([]byte) error { return nil }, Events: make(chan ShellEvent)})
		done <- err
	}()
	return e.liveID(t), done
}

// TestAgentsShareAndEndSessions: an agent with machines:write shares and ends the sessions it may see, as a
// person does, under its own name; one without it, or whose owner lost it, does not; and no agent joins one,
// though a share names a person.
func TestAgentsShareAndEndSessions(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := telnetPeople(t)
	ctx := context.Background()
	e.person(t, "carol", "operator")
	operator := e.agentOf(t, "helper", "alice", "operator", store.AllAccess())
	oncall := e.agentOf(t, "worker", "alice", "oncall", store.AllAccess())
	fallen := e.agentOf(t, "fallen", "carol", "operator", store.AllAccess())
	e.role(t, "carol", "viewer")

	id, done := e.shellOf(t, consoleBob, "box")
	for _, who := range []Actor{oncall, fallen} {
		if _, err := e.g.Share(ctx, who, id, ShareInput{Person: "alice", Mode: ShareWatch, Minutes: 60}); !errors.Is(err, ErrShareForbidden) {
			t.Errorf("%s shares it: %v", who.Name, err)
		}
		if err := e.g.Terminate(ctx, who, id, "stop"); !errors.Is(err, ErrTerminateForbidden) {
			t.Errorf("%s ends it: %v", who.Name, err)
		}
	}
	link, err := e.g.Share(ctx, operator, id, ShareInput{Link: true, Mode: ShareType, Minutes: 60})
	if err != nil {
		t.Fatalf("an agent with machines:write shares it: %v", err)
	}
	if s, err := e.g.Shares(operator, id); err != nil || len(s.Shares) != 1 || s.Shares[0].By != operator.Name {
		t.Errorf("its shares: %+v %v", s, err)
	}
	for _, who := range []Actor{operator, oncall} {
		if _, err := e.join(t, who, id, link.ID, link.Code); !errors.Is(err, store.ErrPersonOnly) {
			t.Errorf("%s joins: %v", who.Name, err)
		}
	}
	if err := e.g.EndShare(ctx, operator, id, link.ID); err != nil {
		t.Errorf("an agent ends its share: %v", err)
	}
	if err := e.g.Terminate(ctx, operator, id, "runs away"); err != nil {
		t.Fatalf("an agent with machines:write ends it: %v", err)
	}
	<-done
	r, _ := e.st.Session(id)
	if r.StoppedBy != operator.Name || r.StopReason != "runs away" {
		t.Errorf("the record: %+v", r)
	}
	ended := false
	for _, a := range e.st.AuditLog(50) {
		ended = ended || a.Action == "ssh_terminate" && a.Actor == operator.Name
	}
	if !ended {
		t.Error("the operation log does not say that the agent ended it")
	}
	if _, err := e.g.ConnectTokens(operator); !errors.Is(err, store.ErrPersonOnly) {
		t.Errorf("connection tokens stay a person's: %v", err)
	}
}

// TestLabelsAndGroupsStayWithinReach: rules select by label and by group, so nobody, a person or an agent,
// relabels a machine or a database, or moves it or its group, so that a rule gives more than they may give.
func TestLabelsAndGroupsStayWithinReach(t *testing.T) {
	t.Parallel()
	e := telnetPeople(t)
	ctx := context.Background()
	host := Actor{Name: "cli:root", Via: "cli"}
	ops := e.agentOf(t, "ops", "alice", "operator", store.MachineAccess{})
	if _, err := e.st.DeleteAccessRule(store.EveryoneRuleID, "test", "cli", nil); err != nil { // which gives bob every machine
		t.Fatal(err)
	}
	p, _ := e.st.AccountPrincipal("bob")
	bob := Actor{Name: p.Name(), Via: "console", Key: p.Key()}
	group := func(name string) store.MachineGroup {
		t.Helper()
		v, err := e.g.SaveMachineGroup(ctx, host, store.MachineGroup{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return v.MachineGroup
	}
	dev, prod := group("dev"), group("prod")
	if _, err := e.g.AddDatabase(ctx, host, DatabaseInput{Name: "orders", Engine: "postgres", Address: "192.0.2.9:5432", Groups: []string{prod.ID},
		Accounts: []store.MachineAccount{{Name: "app"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.SetGroupMachines(ctx, host, prod.ID, []string{"box"}, nil); err != nil {
		t.Fatal(err)
	}
	label := store.MachineSelector{Labels: []store.LabelSelector{{Key: "env", Value: "dev"}}}
	under := store.MachineSelector{Groups: []string{dev.ID}}
	everyone := []store.Subject{{Kind: store.SubjectAgent, Name: "ops"}, {Kind: store.SubjectPerson, Name: "bob"}}
	for _, r := range []store.AccessRule{
		{Name: "logs everywhere", Machines: store.MachineSelector{All: true}, Accounts: []string{"logs"}},
		{Name: "labelled dev", Machines: label, Databases: label},
		{Name: "the group dev", Machines: under, Databases: under},
	} {
		r.Subjects = everyone
		if _, _, err := e.st.SaveAccessRule(r, 0, "test", "cli", nil); err != nil {
			t.Fatal(err)
		}
	}
	labels, groups := map[string]string{"env": "dev"}, []string{dev.ID}
	for i, who := range []Actor{ops, bob} {
		moved := prod
		moved.Parent = dev.ID
		version := func() int64 { m, _ := e.st.Machine("box"); return m.MetadataVersion }()
		for what, change := range map[string]func() error{
			"labels a machine":  func() error { _, err := e.g.Update(ctx, who, "box", MachineUpdate{Labels: &labels}); return err },
			"moves a machine":   func() error { _, err := e.g.Update(ctx, who, "box", MachineUpdate{Groups: &groups}); return err },
			"puts a machine in": func() error { _, err := e.g.SetGroupMachines(ctx, who, dev.ID, []string{"box"}, nil); return err },
			"labels a database": func() error {
				_, err := e.g.UpdateDatabase(ctx, who, "orders", DatabaseUpdate{Labels: &labels})
				return err
			},
			"moves a database": func() error {
				_, err := e.g.UpdateDatabase(ctx, who, "orders", DatabaseUpdate{Groups: &groups})
				return err
			},
			"moves the group of both": func() error { _, err := e.g.SaveMachineGroup(ctx, who, moved); return err },
			"registers a machine anew": func() error {
				_, err := e.g.Add(ctx, who, MachineInput{Name: "box", Address: store.ConnectorAddress, Labels: labels, Replace: true})
				return err
			},
			"adds a machine": func() error {
				_, err := e.g.Add(ctx, who, MachineInput{Name: "nas", Address: store.ConnectorAddress, Groups: groups})
				return err
			},
		} {
			if err := change(); !errors.Is(err, ErrForbidden) || !errors.Is(err, store.ErrBeyondReach) {
				t.Errorf("%s %s: %v", who.Name, what, err)
			}
		}
		p, _ := e.g.livePrincipal(who)
		m, _ := e.st.Machine("box")
		d, _ := e.st.Database("orders")
		if p.Allows(m, "beacon") || p.CoversDatabase(d) || m.MetadataVersion != version {
			t.Errorf("%s reaches what it relabelled", who.Name)
		}
		rows, err := e.g.ImportRows(ctx, who, []ImportRow{{Name: "nas", Address: "192.0.2.30", Labels: labels}}, false)
		if err != nil || len(rows.Rows[0].Problems) != 1 {
			t.Errorf("%s previews an import beyond its reach: %+v %v", who.Name, rows.Rows, err)
		}
		// what gives nothing new, and what it could give itself, goes ahead
		test := map[string]string{"env": fmt.Sprintf("test-%d", i)}
		if _, err := e.g.Update(ctx, who, "box", MachineUpdate{Labels: &test}); err != nil {
			t.Errorf("%s labels a machine as no rule names it: %v", who.Name, err)
		}
		noted := prod
		noted.Note = "changed by " + who.Name
		if _, err := e.g.SaveMachineGroup(ctx, who, noted); err != nil {
			t.Errorf("%s notes a group: %v", who.Name, err)
		}
	}
	p, _ = e.st.AccountPrincipal("alice")
	if _, err := e.g.Update(ctx, Actor{Name: p.Name(), Via: "console", Key: p.Key()}, "box", MachineUpdate{Labels: &labels}); err != nil {
		t.Errorf("an owner: %v", err)
	}
}
