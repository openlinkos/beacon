package store

import (
	"errors"
	"testing"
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
