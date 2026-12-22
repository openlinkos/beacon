package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/secrets"
)

func withLoginKey(t *testing.T, s *Store) {
	t.Helper()
	k, err := secrets.DeriveAEAD(bytes.Repeat([]byte{7}, 32), "beacon/machine-logins/v1")
	if err != nil {
		t.Fatal(err)
	}
	s.SetMachineLoginKey(k)
}

// TestDatabases: a database is checked, stored with its accounts, and keeps a login for each sealed and
// never in the clear; the login stays while the database's route does, and goes when it changes, when
// its account goes, or when the database is added again.
func TestDatabases(t *testing.T) {
	s, _ := openTest(t)
	withLoginKey(t, s)
	owner(t, s, "alice")
	if _, err := s.RegisterMachine(Machine{Name: "db-1", User: "beacon"}, nil, "api"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterMachine(Machine{Name: "switch-1", User: "admin", Protocol: ProtocolTelnet}, nil, "api"); err != nil {
		t.Fatal(err)
	}
	accounts := []DatabaseAccount{{Name: "app_ro", Note: "reads"}, {Name: "admin"}}
	for _, bad := range []Database{
		{Name: "Orders", Engine: DatabasePostgres, Address: "db.example.com:5432", Accounts: accounts},
		{Name: "orders", Engine: "oracle", Address: "db.example.com:5432", Accounts: accounts},
		{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com", Accounts: accounts},
		{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432"},
		{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432", Accounts: []DatabaseAccount{{Name: "Bad Name"}}},
		{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432", Accounts: []DatabaseAccount{{Name: "a"}, {Name: "a"}}},
		{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432", Accounts: accounts, TLS: "maybe"},
		{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432", Accounts: accounts, CA: "-----BEGIN CERTIFICATE-----"},
		{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432", Accounts: accounts, Via: "nope"},
		{Name: "orders", Engine: DatabasePostgres, Address: "10.0.0.5:5432", Accounts: accounts, Via: "switch-1"},
		{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432", Accounts: accounts, Groups: []string{"nope"}},
	} {
		if _, _, err := s.AddDatabase(bad, false, "alice", "api", nil); !errors.Is(err, ErrBadDatabase) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	addr, err := DatabaseAddress(DatabaseMySQL, "db.example.com")
	if err != nil || addr != "db.example.com:3306" {
		t.Fatalf("the engine's port: %q %v", addr, err)
	}
	_, d, err := s.AddDatabase(Database{Name: "orders", Engine: DatabasePostgres, Address: "127.0.0.1:5432", Via: "db-1", TLS: DatabaseTLSRequire,
		Default: "orders", Accounts: accounts}, false, "alice", "api", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Registration == "" || d.Version != 1 || !d.HasAccount("app_ro") || d.HasAccount("nobody") {
		t.Fatalf("%+v", d)
	}
	if _, _, err := s.AddDatabase(d, false, "alice", "api", nil); !errors.Is(err, ErrExists) {
		t.Fatalf("added twice: %v", err)
	}

	user, password := "orders_ro", "s3cret-Pa55"
	if _, err := s.PutDatabaseLogin("orders", "admin", DatabaseLoginChange{Password: &password}, nil, nil); !errors.Is(err, ErrBadDatabase) {
		t.Fatalf("a new login without its user: %v", err)
	}
	if _, err := s.PutDatabaseLogin("orders", "nobody", DatabaseLoginChange{User: &user, Password: &password}, nil, nil); !errors.Is(err, ErrBadDatabase) {
		t.Fatalf("an account it does not have: %v", err)
	}
	d, err = s.PutDatabaseLogin("orders", "app_ro", DatabaseLoginChange{User: &user, Password: &password, By: "alice"}, nil, func(had bool) []AuditEntry {
		return []AuditEntry{{Actor: "alice", Via: "api", Action: "database_login_set", Target: DatabaseTarget("orders"), Detail: "account app_ro"}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := d.Account("app_ro"); len(a.Sealed) == 0 || a.SetBy != "alice" {
		t.Fatalf("%+v", a)
	}
	_, l, ok, err := s.OpenDatabaseLogin("orders", "app_ro")
	if err != nil || !ok || l.User != user || l.Password != password {
		t.Fatalf("%+v %t %v", l, ok, err)
	}
	if _, _, ok, _ := s.OpenDatabaseLogin("orders", "admin"); ok {
		t.Fatal("an account without a login opens one")
	}
	_ = s.db.View(func(tx kv.Tx) error {
		if raw := tx.Get(bucketDatabases, []byte("orders")); bytes.Contains(raw, []byte(password)) || bytes.Contains(raw, []byte(user)) {
			t.Error("the login is stored in the clear")
		}
		return nil
	})
	entries, _, err := s.AuditQuery(AuditFilter{Target: DatabaseTarget("orders"), Limit: 10})
	if err != nil || len(entries) != 2 {
		t.Fatalf("audit: %+v %v", entries, err)
	}
	for _, e := range entries {
		if strings.Contains(e.Detail, password) {
			t.Fatalf("the audit log holds the password: %+v", e)
		}
	}

	// the password alone changes; the user stays
	other := "n3w-Pa55"
	if _, err := s.PutDatabaseLogin("orders", "app_ro", DatabaseLoginChange{Password: &other}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, l, _, _ := s.OpenDatabaseLogin("orders", "app_ro"); l.User != user || l.Password != other {
		t.Fatalf("%+v", l)
	}

	// a note, a label: the login stays; an account dropped loses its own
	_, d, err = s.UpdateDatabase("orders", d.Version, "alice", "api", func(d *Database) error {
		d.Note, d.Labels = "orders, primary", map[string]string{"env": "prod"}
		d.Accounts = []DatabaseAccount{{Name: "app_ro", Note: "reads", Sealed: []byte("forged")}}
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, l, ok, err := s.OpenDatabaseLogin("orders", "app_ro"); !ok || err != nil || l.Password != other {
		t.Fatalf("the login went with a change of note: %+v %t %v", l, ok, err)
	}
	if d.HasAccount("admin") {
		t.Fatal("the account stays")
	}
	// the route changes: every login goes
	_, d, err = s.UpdateDatabase("orders", 0, "alice", "api", func(d *Database) error {
		d.Address = "10.0.0.7:5432"
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := s.OpenDatabaseLogin("orders", "app_ro"); ok {
		t.Fatal("the login stays when the address changes")
	}
	entries, _, _ = s.AuditQuery(AuditFilter{Action: "database_update", Limit: 1})
	if len(entries) != 1 || !strings.Contains(entries[0].Detail, "kept logins forgotten") {
		t.Fatalf("audit: %+v", entries)
	}
	if _, err := s.PutDatabaseLogin("orders", "app_ro", DatabaseLoginChange{User: &user, Password: &password}, nil, nil); err != nil {
		t.Fatal(err)
	}
	// added again: a new registration, without logins
	_, d2, err := s.AddDatabase(Database{Name: "orders", Engine: DatabasePostgres, Address: "10.0.0.7:5432", Accounts: accounts}, true, "alice", "api", nil)
	if err != nil || d2.Registration == d.Registration {
		t.Fatalf("%+v %v", d2, err)
	}
	if _, _, ok, _ := s.OpenDatabaseLogin("orders", "app_ro"); ok {
		t.Fatal("a database added again keeps the old login")
	}
	if _, err := s.DeleteDatabase("orders", "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Database("orders"); ok {
		t.Fatal("removed, and still there")
	}
}

// TestDatabaseRules: rules select databases as clusters, and the accounts of theirs; an agent uses one
// only when its rules and its owner's both give it; a principal whose rules give databases and no
// machine keeps machines:ssh to reach them; their sessions and records are seen by whoever covers them.
func TestDatabaseRules(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "carol", "oncall")
	if _, err := s.CreateAgent(Agent{Name: "bot", Owner: "carol", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	g, err := s.SaveMachineGroup(MachineGroup{Name: "Production"}, "alice", "api")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []Database{
		{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432", Groups: []string{g.ID}, Accounts: []DatabaseAccount{{Name: "ro"}, {Name: "rw"}}},
		{Name: "billing", Engine: DatabaseMySQL, Address: "billing.example.com:3306", Labels: map[string]string{"env": "prod"}, Accounts: []DatabaseAccount{{Name: "ro"}}},
	} {
		if _, _, err := s.AddDatabase(d, false, "alice", "api", nil); err != nil {
			t.Fatal(err)
		}
	}
	orders, _ := s.Database("orders")
	billing, _ := s.Database("billing")
	carol, _ := s.AccountPrincipal("carol")
	if carol.CoversDatabase(orders) || carol.UsesDatabase(orders, "ro") {
		t.Fatal("carol uses orders without a rule")
	}
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "bad", Subjects: []Subject{{Kind: SubjectPerson, Name: "carol"}},
		Databases: MachineSelector{All: true}, DatabaseAccounts: []string{"Not An Account"}}, 0, "alice", "api", nil); !errors.Is(err, ErrBadRule) {
		t.Fatalf("a bad account name: %v", err)
	}
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "carol: production, reading", Subjects: []Subject{{Kind: SubjectPerson, Name: "carol"}},
		Databases: MachineSelector{Groups: []string{g.ID}, Labels: []LabelSelector{{Key: "env", Value: "prod"}}}, DatabaseAccounts: []string{"ro"}}, 0, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	carol, _ = s.AccountPrincipal("carol")
	if !carol.UsesDatabase(orders, "ro") || carol.UsesDatabase(orders, "rw") || !carol.UsesDatabase(billing, "ro") {
		t.Fatalf("carol: orders ro %t, rw %t, billing ro %t", carol.UsesDatabase(orders, "ro"), carol.UsesDatabase(orders, "rw"), carol.UsesDatabase(billing, "ro"))
	}
	if !slices.Equal(carol.DatabaseAccounts(orders), []string{"ro"}) {
		t.Fatalf("%v", carol.DatabaseAccounts(orders))
	}
	bot, _ := s.AgentPrincipalAnyway("bot")
	if bot.CoversDatabase(orders) {
		t.Fatal("the agent uses orders with its owner's rule alone")
	}
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "bot: every database", Subjects: []Subject{{Kind: SubjectAgent, Name: "bot"}},
		Databases: MachineSelector{All: true}}, 0, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	bot, _ = s.AgentPrincipalAnyway("bot")
	if !bot.UsesDatabase(orders, "ro") || bot.UsesDatabase(orders, "rw") {
		t.Fatalf("the agent, within its owner: ro %t, rw %t", bot.UsesDatabase(orders, "ro"), bot.UsesDatabase(orders, "rw"))
	}
	if !bot.NoMachines() || !bot.Has("machines:ssh") {
		t.Fatalf("the agent, whose rules give it databases and no machine, keeps machines:ssh: %t (machines %+v)", bot.Has("machines:ssh"), bot.MachineAccess)
	}
	alice, _ := s.AccountPrincipal("alice")
	if !alice.UsesDatabase(orders, "rw") {
		t.Fatal("an owner does not use every account")
	}

	// sessions and records: whoever covers the database sees them
	rec := SessionRecord{ID: "20261206-120000-abcdef", Started: orders.Added.Add(time.Minute), Agent: "carol", Principal: "user:carol", Via: "ssh", Machine: DatabaseTarget("orders"), Kind: "database", Account: "ro"}
	if !s.SessionAccess(carol).Visible(rec) {
		t.Fatal("carol does not see her session on orders")
	}
	invite(t, s, "dave", "oncall")
	dave, _ := s.AccountPrincipal("dave")
	if s.SessionAccess(dave).Visible(rec) {
		t.Fatal("dave sees a session on a database no rule gives him")
	}
	if scope, ok := s.RecordScope(dave); !ok || scope == nil || len(scope.Machines) != 0 {
		t.Fatalf("dave's records, whom no rule gives anything: %#v, where nil is every record", scope)
	}
	if scope, ok := s.RecordScope(carol); !ok || !slices.Contains(scope.Machines, DatabaseTarget("orders")) {
		t.Fatalf("carol's records: %v", scope)
	}
	b, _ := json.Marshal(s.AccessRules())
	if !strings.Contains(string(b), `"database_accounts":["ro"]`) {
		t.Fatalf("%s", b)
	}
	for _, r := range s.AccessRules() {
		if strings.HasPrefix(r.Name, "carol") && !strings.Contains(RuleSummary(r), "databases group:"+g.ID+",label:env=prod as ro") {
			t.Fatalf("%s", RuleSummary(r))
		}
	}
	// the group going takes it from the database and the rule
	if _, err := s.DeleteMachineGroup(g.ID, "alice", "api"); err != nil {
		t.Fatal(err)
	}
	if orders, _ = s.Database("orders"); len(orders.Groups) != 0 {
		t.Fatalf("the database keeps the group: %v", orders.Groups)
	}
	carol, _ = s.AccountPrincipal("carol")
	if carol.CoversDatabase(orders) {
		t.Fatal("carol uses orders through a group that is gone")
	}
}
