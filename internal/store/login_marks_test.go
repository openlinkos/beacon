package store

import (
	"errors"
	"testing"

	"github.com/openlinkos/beacon/internal/kv"
)

// TestLoginMarks: the mark of the vault's link stays with the login it was stored with, and goes when a user name or
// a password is typed, when it is taken off by its own name, and with the login itself.
func TestLoginMarks(t *testing.T) {
	s, _ := openTest(t)
	withLoginKey(t, s)
	owner(t, s, "alice")
	if _, err := s.RegisterMachine(Machine{Name: "switch-1", Address: "10.0.0.2:23", User: "admin", Protocol: ProtocolTelnet}, nil, "api"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddDatabase(Database{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432",
		Accounts: []DatabaseAccount{{Name: "app", Link: "forged"}}}, false, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	user, password, prompt := "app", "s3cret-Pa55", `#\s*$`
	marks := func(what, database, device string) {
		t.Helper()
		d, _ := s.Database("orders")
		if got := d.Accounts[0].Link; got != database {
			t.Errorf("%s: the database's mark is %q", what, got)
		}
		if l, _ := s.MachineLogin("switch-1", "admin"); l.Link != device {
			t.Errorf("%s: the device's mark is %q", what, l.Link)
		}
	}
	put := func(u, p *string, link string) {
		t.Helper()
		if _, err := s.PutDatabaseLogin("orders", "app", DatabaseLoginChange{User: u, Password: p, By: "alice", Link: link}, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PutMachineLogin("switch-1", "admin", MachineLoginChange{Username: u, Password: p, By: "alice", Link: link}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	marks("a database added", "", "")
	put(&user, &password, "l1")
	marks("linked", "l1", "l1")

	// what types no login leaves it, and who gave it
	if _, err := s.PutDatabaseLogin("orders", "app", DatabaseLoginChange{By: "dave"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if l, err := s.PutMachineLogin("switch-1", "admin", MachineLoginChange{ShellPrompt: &prompt, By: "dave"}, nil, nil); err != nil || l.SetBy != "alice" || l.ShellPrompt != prompt {
		t.Errorf("the prompts changed: %+v %v", l, err)
	}
	marks("nothing typed", "l1", "l1")
	if d, _ := s.Database("orders"); d.Accounts[0].SetBy != "alice" {
		t.Errorf("nothing typed: %+v", d.Accounts[0])
	}
	for what, typed := range map[string][2]*string{"a user name": {&user, nil}, "a password": {nil, &password}} {
		put(&user, &password, "l1")
		put(typed[0], typed[1], "")
		marks("typed "+what, "", "")
	}

	// a mark is taken off by its own name; the login stays
	put(&user, &password, "l2")
	unlink := func(link string) {
		t.Helper()
		if kept, err := s.UnlinkDatabaseLogin("orders", "app", link); !kept || err != nil {
			t.Errorf("the database's: %v %v", kept, err)
		}
		if kept, err := s.UnlinkMachineLogin("switch-1", "admin", link); !kept || err != nil {
			t.Errorf("the device's: %v %v", kept, err)
		}
	}
	unlink("l1")
	unlink("")
	marks("another link ended", "l2", "l2")
	unlink("l2")
	marks("its link ended", "", "")
	if _, l, ok, err := s.OpenDatabaseLogin("orders", "app"); !ok || err != nil || l.Password != password {
		t.Errorf("the database's login: %v %v", ok, err)
	}
	if l, d, ok, err := s.OpenMachineLogin("switch-1", "admin"); !ok || err != nil || d.Password != password || l.ShellPrompt != prompt {
		t.Errorf("the device's login: %+v %v %v", l, ok, err)
	}
	for _, at := range [][2]string{{"orders", "nobody"}, {"nowhere", "app"}} {
		if kept, err := s.UnlinkDatabaseLogin(at[0], at[1], "l2"); kept || err != nil {
			t.Errorf("%v: %v %v", at, kept, err)
		}
		if kept, err := s.UnlinkMachineLogin(at[0], at[1], "l2"); kept || err != nil {
			t.Errorf("%v: %v %v", at, kept, err)
		}
	}

	// If is asked with the login as it is in the same transaction, and what it refuses changes nothing
	put(&user, &password, "l3")
	refused, other := errors.New("refused"), "0ther-Pa55"
	var seen string
	if _, err := s.PutMachineLogin("switch-1", "admin", MachineLoginChange{Password: &other, If: func(m Machine, now *MachineLogin) error {
		seen = m.Address + " " + now.Link
		return refused
	}}, nil, nil); !errors.Is(err, refused) || seen != "10.0.0.2:23 l3" {
		t.Errorf("%v, asked with %q", err, seen)
	}
	if _, d, _, _ := s.OpenMachineLogin("switch-1", "admin"); d.Password != password {
		t.Error("a refused change was made")
	}
	if _, err := s.DeleteMachineLogin("switch-1", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutMachineLogin("switch-1", "admin", MachineLoginChange{Password: &other, If: func(_ Machine, now *MachineLogin) error {
		if now != nil {
			t.Errorf("a login that was deleted: %+v", now)
		}
		return refused
	}}, nil, nil); !errors.Is(err, refused) {
		t.Error(err)
	}
	if _, _, err := s.DeleteDatabaseLogin("orders", "app", nil, nil); err != nil {
		t.Fatal(err)
	}
	marks("deleted", "", "")
}

// TestWhatCannotBeReadIsNotGone: a record that does not decode, and a store that does not answer, are told apart from
// one that is not there, for the vault, which ends the link of a place that is gone.
func TestWhatCannotBeReadIsNotGone(t *testing.T) {
	s, _ := openTest(t)
	withLoginKey(t, s)
	if _, err := s.RegisterMachine(Machine{Name: "switch-1", Address: "192.0.2.2:23", User: "admin", Protocol: ProtocolTelnet}, nil, "api"); err != nil {
		t.Fatal(err)
	}
	password := "s3cret-Pa55"
	if _, err := s.PutMachineLogin("switch-1", "admin", MachineLoginChange{Password: &password, By: "alice"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddDatabase(Database{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432", Accounts: []DatabaseAccount{{Name: "app"}}}, false, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddCluster(Cluster{Name: "prod", Server: "https://k8s.example.com", CA: "ca", Credential: CredentialToken, Sealed: []byte("sealed")}, false, "alice", "api", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.PutChannel(NotificationChannel{ID: "chat", Name: "Chat"}, nil, AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	kinds := []struct {
		name        string
		bucket, key []byte
		find        func(name string) error
		list        func() error
	}{
		{"chat", bucketChannels, []byte("chat"), func(name string) error { _, err := s.FindChannel(name); return err }, func() error { _, err := s.FindChannels(); return err }},
		{"prod", bucketClusters, []byte("prod"), func(name string) error { _, err := s.FindCluster(name); return err }, func() error { _, err := s.FindClusters(); return err }},
		{"orders", bucketDatabases, []byte("orders"), func(name string) error { _, err := s.FindDatabase(name); return err }, func() error { _, err := s.FindDatabases(); return err }},
		{"admin", bucketMachineLogins, machineLoginKeyOf("switch-1", "admin"), func(name string) error { _, err := s.FindMachineLogin("switch-1", name); return err }, func() error { _, err := s.FindMachineLogins("switch-1"); return err }},
		{"switch-1", bucketMachines, []byte("switch-1"), func(name string) error { _, err := s.FindMachine(name); return err }, func() error { _, err := s.FindMachines(); return err }},
	}
	for _, k := range kinds {
		if err := errors.Join(k.find(k.name), k.list()); err != nil {
			t.Errorf("%s: %v", k.name, err)
		}
		if err := k.find("nobody"); !errors.Is(err, ErrNotFound) {
			t.Errorf("beside %s: %v", k.name, err)
		}
		if err := s.db.Update(func(tx kv.Tx) error { return tx.Put(k.bucket, k.key, []byte("{")) }); err != nil {
			t.Fatal(err)
		}
		if err := k.find(k.name); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s, which does not decode: %v", k.name, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reads.expected.Store(true)
	for _, k := range kinds {
		if err := k.find(k.name); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s, of a store that is closed: %v", k.name, err)
		}
		if err := k.list(); err == nil {
			t.Errorf("a list with %s, of a store that is closed", k.name)
		}
	}
}
