package store

import (
	"strings"
	"testing"
)

// TestKeptLoginsStayWithTheirRoute: Beacon types a device's password, and a database's, through the machine it
// goes by. Another machine there, by a change of gateway or by the same name registered again with another host
// key, sees it, so the login goes; the same machine at a new address is the same machine.
func TestKeptLoginsStayWithTheirRoute(t *testing.T) {
	s, _ := open(t)
	withLoginKey(t, s)
	const password = "s3cret-Pa55"
	register := func(m Machine) Machine {
		t.Helper()
		var previous *Machine
		if old, ok := s.Machine(m.Name); ok {
			previous = &old
		}
		m, err := s.RegisterMachine(m, previous, "api")
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	jump := Machine{Name: "jump", Address: "jump.example.net:22", User: "beacon", HostKey: "ssh-ed25519 AAAAjump", AddedBy: "alice"}
	register(jump)
	register(Machine{Name: "other", Address: "other.example.net:22", User: "beacon", HostKey: "ssh-ed25519 AAAAother"})
	register(Machine{Name: "switch-1", Address: "10.0.0.2:23", Gateway: "jump", User: "admin", Protocol: ProtocolTelnet})
	register(Machine{Name: "switch-2", Address: "10.0.0.3:23", User: "admin", Protocol: ProtocolTelnet})
	if _, _, err := s.AddDatabase(Database{Name: "orders", Engine: DatabasePostgres, Address: "127.0.0.1:5432", Via: "jump",
		Accounts: []DatabaseAccount{{Name: "app"}}}, false, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	user, pass := "admin", password
	keep := func() {
		t.Helper()
		for _, d := range []string{"switch-1", "switch-2"} {
			if _, err := s.PutMachineLogin(d, "admin", MachineLoginChange{Username: &user, Password: &pass, By: "alice"}, nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.PutDatabaseLogin("orders", "app", DatabaseLoginChange{User: &user, Password: &pass, By: "alice"}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	has := func(what string, device, direct, database bool) {
		t.Helper()
		if _, ok := s.MachineLogin("switch-1", "admin"); ok != device {
			t.Errorf("%s: the login of the device behind the gateway: %v", what, ok)
		}
		if _, ok := s.MachineLogin("switch-2", "admin"); ok != direct {
			t.Errorf("%s: the login of the device reached directly: %v", what, ok)
		}
		if _, _, ok, err := s.OpenDatabaseLogin("orders", "app"); ok != database || err != nil {
			t.Errorf("%s: the login of the database: %v %v", what, ok, err)
		}
	}
	audited := func(target, says string) {
		t.Helper()
		for _, a := range s.AuditLog(100) {
			if strings.Contains(a.Detail, password) {
				t.Fatalf("the operation log holds the password: %+v", a)
			}
			if a.Target == target && strings.Contains(a.Detail, says) {
				return
			}
		}
		t.Errorf("the operation log does not say of %s: %s", target, says)
	}

	keep()
	note := "in the rack"
	if _, _, err := s.PatchMachineMetadata("switch-1", MachineMetadataUpdate{Note: &note}, 0, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	has("a note", true, true, true)

	// through another machine, or none, and back by restoring the version before
	before, _ := s.Machine("switch-1")
	other, none := "other", ""
	if _, _, err := s.PatchMachineMetadata("switch-1", MachineMetadataUpdate{Gateway: &other}, 0, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	has("another gateway", false, true, true)
	audited("switch-1", "gateway jump -> other; kept logins forgotten (the route changed)")
	keep()
	now, _ := s.Machine("switch-1")
	if _, _, err := s.PatchMachineMetadata("switch-1", MachineMetadataUpdate{IfVersion: &now.MetadataVersion}, before.MetadataVersion, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	has("an older version restored", false, true, true)
	keep()
	if _, _, err := s.PatchMachineMetadata("switch-1", MachineMetadataUpdate{Gateway: &none}, 0, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	has("no gateway", false, true, true)
	jumpName := "jump"
	if _, _, err := s.PatchMachineMetadata("switch-1", MachineMetadataUpdate{Gateway: &jumpName}, 0, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}

	// the gateway registered again: at a new address with its host key it is the same machine
	keep()
	jump.Address = "jump-2.example.net:22"
	register(jump)
	has("the gateway at a new address", true, true, true)
	jump.HostKey = "ssh-ed25519 AAAAanother"
	register(jump)
	has("another machine under the gateway's name", false, true, false)
	audited("switch-1", "kept logins forgotten (jump was registered again with another host key)")
	audited(DatabaseTarget("orders"), "kept logins forgotten (jump was registered again with another host key)")
	keep()
	jump.Address, jump.HostKey = ConnectorAddress, "" // whose host key is not known yet
	register(jump)
	has("a machine behind NAT under the gateway's name", false, true, false)

	// a machine removed and registered again under its name is another, whatever went through it
	jump.Address, jump.HostKey = "jump.example.net:22", "ssh-ed25519 AAAAjump"
	register(jump)
	keep()
	if _, _, err := s.PatchMachineMetadata("switch-1", MachineMetadataUpdate{Gateway: &none}, 0, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMachine("jump"); err != nil {
		t.Logf("a machine a database goes through is not removed: %v", err)
		return
	}
	register(jump)
	has("a machine removed and registered again", false, true, false)
}
