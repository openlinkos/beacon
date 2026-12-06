package ctl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

func testSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestDatabasesOverTheSocket: beacon on the host adds a database, at this host's own address too (which
// nobody else may), changes it, keeps and forgets an account's login, which no answer or audit entry
// holds, gives it in an access rule, and removes it.
func TestDatabasesOverTheSocket(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	key, err := secrets.DeriveAEAD(bytes.Repeat([]byte{7}, 32), "beacon/machine-logins/v1")
	if err != nil {
		t.Fatal(err)
	}
	st.SetMachineLoginKey(key)
	gate, err := sshgate.New(sshgate.Deps{Store: st, HostKey: testSigner(t), CA: testSigner(t), Dir: t.TempDir(), Keep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(st, nil, gate))
	defer srv.Close()
	c := newClient(func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(srv.URL, "http://"))
	})
	ctx := context.Background()

	in := sshgate.DatabaseInput{Name: "orders", Engine: "postgres", Address: "127.0.0.1", Default: "orders",
		Accounts: []store.MachineAccount{{Name: "ro", Note: "reads"}, {Name: "rw"}}, Labels: map[string]string{"env": "prod"}}
	v, err := c.AddDatabase(ctx, in)
	if err != nil || v.Address != "127.0.0.1:5432" || len(v.Accounts) != 2 || v.Accounts[0].LoginSet {
		t.Fatalf("a database at this host's own address, from the host: %+v %v", v, err)
	}
	if d, _ := st.Database("orders"); !d.Local || !strings.HasPrefix(d.AddedBy, "cli:") {
		t.Errorf("recorded as given by beacon on the host: %+v", d)
	}
	if _, err := c.AddDatabase(ctx, in); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Errorf("adding it twice: %v", err)
	}
	if _, err := c.AddDatabase(ctx, sshgate.DatabaseInput{Name: "bad", Engine: "oracle", Address: "db.example.com", Accounts: in.Accounts}); err == nil {
		t.Error("an engine Beacon does not speak")
	}
	note := "orders, primary"
	if v, err = c.UpdateDatabase(ctx, "orders", sshgate.DatabaseUpdate{Note: &note}); err != nil || v.Note != note || v.Version < 2 {
		t.Fatalf("a note: %+v %v", v, err)
	}
	if _, err := c.UpdateDatabase(ctx, "nowhere", sshgate.DatabaseUpdate{Note: &note}); err == nil || !strings.Contains(err.Error(), "no such database") {
		t.Errorf("changing a database that is not there: %v", err)
	}

	const secret = "pa55-Wd-for-orders"
	user, password := "orders_ro", secret
	v, err = c.SetDatabaseLogin(ctx, "orders", "ro", sshgate.DatabaseLoginInput{User: &user, Password: &password})
	if err != nil || !v.Accounts[0].LoginSet || !strings.HasPrefix(v.Accounts[0].SetBy, "cli:") || v.Accounts[1].LoginSet {
		t.Fatalf("keeping a login: %+v %v", v, err)
	}
	list, err := c.Databases(ctx)
	answer, _ := json.Marshal(list)
	if err != nil || len(list) != 1 || strings.Contains(string(answer), secret) || strings.Contains(string(answer), user) {
		t.Fatalf("the list: %s %v", answer, err)
	}
	if _, err := c.SetDatabaseLogin(ctx, "orders", "nobody", sshgate.DatabaseLoginInput{Password: &password}); err == nil {
		t.Error("a login for an account the database does not have")
	}
	audit, _ := json.Marshal(st.AuditLog(50))
	if !strings.Contains(string(audit), "database_login_set") || strings.Contains(string(audit), secret) || strings.Contains(string(audit), user) {
		t.Errorf("the audit log: %s", audit)
	}

	rule, err := c.AddAccessRule(ctx, store.AccessRule{Name: "everyone reads orders", Subjects: []store.Subject{{Kind: "everyone"}},
		Databases: store.MachineSelector{Names: []string{"orders"}}, DatabaseAccounts: []string{"ro"}})
	if err != nil || len(rule.Databases.Names) != 1 || len(rule.DatabaseAccounts) != 1 || !rule.Machines.Empty() {
		t.Fatalf("a rule for the database: %+v %v", rule, err)
	}
	if !strings.Contains(store.RuleSummary(rule.AccessRule), "databases") {
		t.Errorf("its summary: %s", store.RuleSummary(rule.AccessRule))
	}

	if v, err = c.ClearDatabaseLogin(ctx, "orders", "ro"); err != nil || v.Accounts[0].LoginSet {
		t.Fatalf("forgetting the login: %+v %v", v, err)
	}
	if err := c.RemoveDatabase(ctx, "orders"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveDatabase(ctx, "orders"); err == nil || !strings.Contains(err.Error(), "no such database") {
		t.Errorf("removing it twice: %v", err)
	}
	if list, err := c.Databases(ctx); err != nil || len(list) != 0 {
		t.Errorf("after removing it: %+v %v", list, err)
	}
}
