package store

import (
	"errors"
	"strings"
	"testing"
)

// TestMachineGateway: a machine's gateway is another machine on record, behind none itself, and no
// machine behind NAT has one; it is part of the machine's settings, with their history, audit and
// restore; and a gateway in use is not removed.
func TestMachineGateway(t *testing.T) {
	s, _ := open(t)
	gw, err := s.RegisterMachine(Machine{Name: "edge-gw", Address: "gw.example.net:22", User: "beacon", HostKey: "ssh-ed25519 AAAAgw"}, nil, "cli")
	if err != nil {
		t.Fatal(err)
	}
	db, err := s.RegisterMachine(Machine{Name: "db-1", Address: "10.0.0.12:22", Gateway: "edge-gw", User: "beacon", HostKey: "ssh-ed25519 AAAAdb"}, nil, "api")
	if err != nil || db.Gateway != "edge-gw" || db.Route() != "gateway" || gw.Route() != "direct" {
		t.Fatalf("a machine behind a gateway: %+v %v", db, err)
	}
	if h, _ := s.MachineMetadataHistory("db-1", 0, 10); len(h.Revisions) != 1 || h.Revisions[0].Metadata.Gateway != "edge-gw" {
		t.Errorf("the first version does not name the gateway: %+v", h)
	}
	if users := s.GatewayUsers("edge-gw"); len(users) != 1 || users[0] != "db-1" {
		t.Errorf("what goes through the gateway: %v", users)
	}

	refused := func(what string, err error, says string) {
		t.Helper()
		if !errors.Is(err, ErrMachineGateway) || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err = s.RegisterMachine(Machine{Name: "db-2", Address: "10.0.0.13:22", Gateway: "db-1", User: "beacon", HostKey: "ssh-ed25519 AAAAdb2"}, nil, "api")
	refused("a chain of gateways", err, "db-1 is itself behind the gateway edge-gw")
	_, err = s.RegisterMachine(Machine{Name: "db-2", Address: "10.0.0.13:22", Gateway: "nope", User: "beacon", HostKey: "ssh-ed25519 AAAAdb2"}, nil, "api")
	refused("a gateway that is no machine", err, `no machine called "nope"`)
	_, err = s.RegisterMachine(Machine{Name: "nat-1", Address: ConnectorAddress, Gateway: "edge-gw", User: "beacon"}, nil, "api")
	refused("a machine behind NAT", err, "behind NAT")
	if _, err := s.RegisterMachine(Machine{Name: "jump", Address: "jump.example.net:22", User: "beacon", HostKey: "ssh-ed25519 AAAAjump"}, nil, "cli"); err != nil {
		t.Fatal(err)
	}
	other := "jump"
	_, _, err = s.PatchMachineMetadata("edge-gw", MachineMetadataUpdate{Gateway: &other}, 0, "alice", "console", nil)
	refused("a gateway in use put behind another machine", err, "edge-gw is the gateway of db-1")
	self := "db-1"
	_, _, err = s.PatchMachineMetadata("db-1", MachineMetadataUpdate{Gateway: &self}, 0, "alice", "console", nil)
	refused("its own gateway", err, "its own gateway")

	// an address once per gateway: the same address behind another gateway, or none, is another machine's
	if _, err := s.RegisterMachine(Machine{Name: "db-twin", Address: "10.0.0.12:22", Gateway: "edge-gw", User: "beacon", HostKey: "ssh-ed25519 AAAAtwin"}, nil, "api"); !errors.Is(err, ErrMachineAlias) {
		t.Errorf("a second machine at the address behind the same gateway: %v", err)
	}
	if _, err := s.RegisterMachine(Machine{Name: "office-db", Address: "10.0.0.12:22", User: "beacon", HostKey: "ssh-ed25519 AAAAoffice"}, nil, "api"); err != nil {
		t.Errorf("a machine Beacon dials at an address another network has too: %v", err)
	}
	// moving db-1 out from behind its gateway puts it at office-db's address
	none := ""
	if _, _, err := s.PatchMachineMetadata("db-1", MachineMetadataUpdate{Gateway: &none}, 0, "alice", "console", nil); !errors.Is(err, ErrMachineAlias) {
		t.Errorf("a change of gateway onto another machine's address: %v", err)
	}
	if err := s.DeleteMachine("office-db"); err != nil {
		t.Fatal(err)
	}

	// the gateway is a setting with its history
	before, after, err := s.PatchMachineMetadata("db-1", MachineMetadataUpdate{Gateway: &none, IfVersion: &db.MetadataVersion}, 0, "alice", "console", nil)
	if err != nil || before.Gateway != "edge-gw" || after.Gateway != "" || after.Address != "10.0.0.12:22" || after.HostKey != db.HostKey {
		t.Fatalf("dropping the gateway: %+v %v", after, err)
	}
	if a := s.AuditLog(1); len(a) != 1 || a[0].Action != "machine_update" || !strings.Contains(a[0].Detail, "gateway edge-gw -> none") {
		t.Errorf("the audit: %+v", a)
	}
	if after.Registration() != db.Registration() {
		t.Error("a change of gateway made a new registration")
	}
	if err := s.DeleteMachine("edge-gw"); err != nil {
		t.Fatalf("removing a gateway no machine goes through: %v", err)
	}
	// a version naming a gateway that is gone is not restored
	if _, _, err := s.PatchMachineMetadata("db-1", MachineMetadataUpdate{IfVersion: &after.MetadataVersion}, db.MetadataVersion, "alice", "console", nil); !errors.Is(err, ErrMachineGateway) {
		t.Errorf("restoring a version through a gateway that is gone: %v", err)
	}
	if _, err := s.RegisterMachine(Machine{Name: "edge-gw", Address: "gw.example.net:22", User: "beacon", HostKey: "ssh-ed25519 AAAAgw"}, nil, "cli"); err != nil {
		t.Fatal(err)
	}
	_, restored, err := s.PatchMachineMetadata("db-1", MachineMetadataUpdate{IfVersion: &after.MetadataVersion}, db.MetadataVersion, "alice", "console", nil)
	if err != nil || restored.Gateway != "edge-gw" {
		t.Fatalf("restoring the version through the gateway: %+v %v", restored, err)
	}

	// a gateway in use stays
	err = s.DeleteMachineIf("edge-gw", func(Machine) error { return nil })
	if !errors.Is(err, ErrGatewayInUse) || !strings.Contains(err.Error(), "edge-gw is the gateway of db-1") {
		t.Errorf("removing a gateway in use: %v", err)
	}
	if _, ok := s.Machine("edge-gw"); !ok {
		t.Fatal("the gateway in use was removed")
	}
	// a refusal of the caller's comes first
	if err := s.DeleteMachineIf("edge-gw", func(Machine) error { return errors.New("not yours") }); err == nil || err.Error() != "not yours" {
		t.Errorf("the caller's check: %v", err)
	}
}
