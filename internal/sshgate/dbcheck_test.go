package sshgate

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// checkAudits are the database_check audit entries of database orders, oldest first.
func checkAudits(e *env) []string {
	var out []string
	for _, a := range e.st.AuditLog(200) {
		if a.Action == "database_check" && a.Target == store.DatabaseTarget("orders") {
			out = append(out, a.Detail)
		}
	}
	slices.Reverse(out)
	return out
}

// TestCheckDatabasePostgres: Beacon signs in with the login it keeps and signs out, running nothing and
// opening no session; a wrong password, no login, TLS the server does not offer and a server not there
// are each said so; the check is audited before and after, and nothing holds the password.
func TestCheckDatabasePostgres(t *testing.T) {
	const password = "pg-s3cret-Pa55"
	f := pgCustodyServer(t, "orders_ro", password)
	e := dbEnv(t, store.DatabasePostgres, f.addr, "orders_ro", password)
	ctx := context.Background()
	agent := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	host := Actor{Name: "root", Via: "cli"}

	r, err := e.g.CheckDatabase(ctx, agent, "orders", "ro")
	if err != nil || r.Status != DatabaseCheckReady || r.Version != "16.4" || r.Problem != "" || r.Database != "orders" || r.Account != "ro" ||
		r.Engine != store.DatabasePostgres || r.TLS != store.DatabaseTLSOff || r.ID == "" || r.CheckedAt.IsZero() {
		t.Fatalf("%+v %v", r, err)
	}
	if seen := f.all(); !strings.Contains(seen, "startup user=orders_ro database=orders application_name=beacon") || strings.Contains(seen, "query") {
		t.Fatalf("the server saw %q", seen)
	}
	if got := e.st.Sessions(10, func(store.SessionRecord) bool { return true }); len(got) != 0 {
		t.Fatalf("a check opened sessions: %+v", got)
	}
	if got := checkAudits(e); len(got) != 2 || got[0] != r.ID+" account ro: started" || got[1] != r.ID+" account ro: ready" {
		t.Fatalf("audit: %q", got)
	}

	// an account no rule gives the agent: refused; beacon on the host checks it, and it keeps no login
	if _, err := e.g.CheckDatabase(ctx, agent, "orders", "rw"); !errors.Is(err, ErrDenied) {
		t.Fatalf("rw for the agent: %v", err)
	}
	if r, err := e.g.CheckDatabase(ctx, host, "orders", "rw"); err != nil || r.Status != DatabaseCheckNoLogin || !strings.Contains(r.Problem, "keeps no login") {
		t.Fatalf("rw: %+v %v", r, err)
	}
	if _, err := e.g.CheckDatabase(ctx, host, "orders", "nobody"); !errors.Is(err, ErrBadInput) {
		t.Fatalf("an account it does not have: %v", err)
	}
	if _, err := e.g.CheckDatabase(ctx, agent, "nope", "ro"); !errors.Is(err, ErrNoDatabase) {
		t.Fatalf("no database: %v", err)
	}

	// a wrong password: refused, in the server's words, without the password
	wrong := "Wr0ng-pa55word"
	if _, err := e.st.PutDatabaseLogin("orders", "ro", store.DatabaseLoginChange{Password: &wrong}, nil, nil); err != nil {
		t.Fatal(err)
	}
	r, err = e.g.CheckDatabase(ctx, agent, "orders", "ro")
	if err != nil || r.Status != DatabaseCheckLoginRefused || !strings.Contains(r.Problem, "28P01 password authentication failed") || strings.Contains(r.Problem, wrong) {
		t.Fatalf("a wrong password: %+v %v", r, err)
	}

	// TLS the server does not offer (a new route forgets the login: it is kept again)
	if _, _, err := e.st.UpdateDatabase("orders", 0, "alice", "cli", func(d *store.Database) error { d.TLS = store.DatabaseTLSRequire; return nil }, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.PutDatabaseLogin("orders", "ro", store.DatabaseLoginChange{User: new("orders_ro"), Password: new(password)}, nil, nil); err != nil {
		t.Fatal(err)
	}
	r, err = e.g.CheckDatabase(ctx, host, "orders", "ro")
	if err != nil || r.Status != DatabaseCheckTLSFailed || r.TLS != store.DatabaseTLSRequire || !strings.Contains(r.Problem, "does not offer TLS") {
		t.Fatalf("TLS: %+v %v", r, err)
	}

	// nothing there
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := ln.Addr().String()
	_ = ln.Close()
	if _, _, err := e.st.UpdateDatabase("orders", 0, "alice", "cli", func(d *store.Database) error { d.Address, d.TLS = gone, store.DatabaseTLSOff; return nil }, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.PutDatabaseLogin("orders", "ro", store.DatabaseLoginChange{User: new("orders_ro"), Password: new(password)}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if r, err := e.g.CheckDatabase(ctx, host, "orders", "ro"); err != nil || r.Status != DatabaseCheckUnreachable || r.Problem == "" {
		t.Fatalf("nothing there: %+v %v", r, err)
	}

	// the pause switch stops it before it starts
	if err := e.g.SetPaused(ctx, host, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.CheckDatabase(ctx, agent, "orders", "ro"); !errors.Is(err, ErrPaused) {
		t.Fatalf("paused: %v", err)
	}
	e.noSecrets(t, password, wrong)
}

// TestCheckDatabaseMySQL: as for PostgreSQL, with MySQL's handshake; a PostgreSQL database whose address
// answers as MySQL is said to speak another protocol.
func TestCheckDatabaseMySQL(t *testing.T) {
	const password = "my-s3cret-Pa55"
	f := myCustodyServer(t, "orders_ro", password)
	e := dbEnv(t, store.DatabaseMySQL, f.addr, "orders_ro", password)
	ctx := context.Background()
	agent := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}

	r, err := e.g.CheckDatabase(ctx, agent, "orders", "ro")
	if err != nil || r.Status != DatabaseCheckReady || r.Version != "8.0.36-fake" {
		t.Fatalf("%+v %v", r, err)
	}
	if seen := f.all(); !strings.Contains(seen, "login user=orders_ro database=orders") || strings.Contains(seen, "query") {
		t.Fatalf("the server saw %q", seen)
	}
	wrong := "Wr0ng-pa55word"
	if _, err := e.st.PutDatabaseLogin("orders", "ro", store.DatabaseLoginChange{Password: &wrong}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if r, err := e.g.CheckDatabase(ctx, agent, "orders", "ro"); err != nil || r.Status != DatabaseCheckLoginRefused || !strings.Contains(r.Problem, "Access denied") {
		t.Fatalf("a wrong password: %+v %v", r, err)
	}

	pg := dbEnv(t, store.DatabasePostgres, f.addr, "orders_ro", password)
	if r, err := pg.g.CheckDatabase(ctx, agent, "orders", "ro"); err != nil || r.Status != DatabaseCheckProtocolError {
		t.Fatalf("PostgreSQL at a MySQL server: %+v %v", r, err)
	}
	e.noSecrets(t, password, wrong)
}

// TestCheckDatabaseThroughMachine: a database in a machine's network is checked through that machine, as
// a statement reaches it, and whoever may change databases checks it without an access rule.
func TestCheckDatabaseThroughMachine(t *testing.T) {
	const password = "pg-s3cret-Pa55"
	f := pgCustodyServer(t, "orders_ro", password)
	n := newGatewayNet(t)
	n.gw.route("10.0.0.40:5432", f.addr)
	d := store.Database{Name: "orders", Engine: store.DatabasePostgres, Address: "10.0.0.40:5432", Via: "edge-gw", Default: "orders",
		Accounts: []store.DatabaseAccount{{Name: "ro"}}}
	if _, _, err := n.e.st.AddDatabase(d, false, "alice", "cli", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.st.PutDatabaseLogin("orders", "ro", store.DatabaseLoginChange{User: new("orders_ro"), Password: new(password)}, nil, nil); err != nil {
		t.Fatal(err)
	}
	r, err := n.e.g.CheckDatabase(context.Background(), n.ops, "orders", "ro")
	if err != nil || r.Status != DatabaseCheckReady || r.Via != "edge-gw" {
		t.Fatalf("%+v %v", r, err)
	}
	if !slices.Contains(n.gw.forwards(), "10.0.0.40:5432") {
		t.Fatalf("the machine forwarded to %q", n.gw.forwards())
	}
}
