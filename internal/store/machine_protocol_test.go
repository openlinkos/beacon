package store

import (
	"errors"
	"strings"
	"testing"
)

// TestMachineProtocol: a Telnet device is kept with its protocol and no host key; it may go through a
// gateway reached over SSH, never through a Telnet device or a connector of its own; no machine goes
// through it, and a gateway in use is not registered again as a Telnet device.
func TestMachineProtocol(t *testing.T) {
	s, _ := open(t)
	if p, err := NormalProtocol(" Telnet "); err != nil || p != ProtocolTelnet {
		t.Errorf("telnet: %q %v", p, err)
	}
	if p, err := NormalProtocol("SSH"); err != nil || p != "" {
		t.Errorf("ssh is kept as none: %q %v", p, err)
	}
	if _, err := NormalProtocol("rdp"); !errors.Is(err, ErrMachineProtocol) {
		t.Errorf("rdp: %v", err)
	}
	gw, err := s.RegisterMachine(Machine{Name: "edge-gw", Address: "gw.example.net:22", User: "beacon", HostKey: "ssh-ed25519 AAAAgw"}, nil, "cli")
	if err != nil || gw.Telnet() || gw.ProtocolName() != ProtocolSSH {
		t.Fatalf("an SSH machine: %+v %v", gw, err)
	}
	sw, err := s.RegisterMachine(Machine{Name: "switch-1", Address: "192.0.2.10:23", Gateway: "edge-gw", Protocol: ProtocolTelnet, User: "beacon"}, nil, "api")
	if err != nil || !sw.Telnet() || sw.ProtocolName() != ProtocolTelnet || sw.HostKey != "" {
		t.Fatalf("a Telnet device behind a gateway: %+v %v", sw, err)
	}
	if m, ok := s.Machine("switch-1"); !ok || !m.Telnet() {
		t.Fatalf("the protocol is not kept: %+v", m)
	}
	// two Telnet devices with no host key are not each other's second record
	if _, err := s.RegisterMachine(Machine{Name: "switch-2", Address: "192.0.2.11:23", Protocol: ProtocolTelnet, User: "beacon"}, nil, "api"); err != nil {
		t.Fatalf("a second Telnet device: %v", err)
	}
	if _, err := s.RegisterMachine(Machine{Name: "switch-3", Address: "192.0.2.11:23", Protocol: ProtocolTelnet, User: "beacon"}, nil, "api"); !errors.Is(err, ErrMachineAlias) {
		t.Errorf("a Telnet device at another's address: %v", err)
	}

	_, err = s.RegisterMachine(Machine{Name: "db-1", Address: "10.0.0.12:22", Gateway: "switch-2", User: "beacon", HostKey: "ssh-ed25519 AAAAdb"}, nil, "api")
	if !errors.Is(err, ErrMachineGateway) || !strings.Contains(err.Error(), "switch-2 is a Telnet device") {
		t.Errorf("a machine through a Telnet device: %v", err)
	}
	_, err = s.RegisterMachine(Machine{Name: "nat-sw", Address: ConnectorAddress, Protocol: ProtocolTelnet, User: "beacon"}, nil, "api")
	if !errors.Is(err, ErrMachineProtocol) || !strings.Contains(err.Error(), "no connector") {
		t.Errorf("a Telnet device behind NAT: %v", err)
	}
	_, err = s.RegisterMachine(Machine{Name: "odd", Address: "192.0.2.12:23", Protocol: "SSH", User: "beacon"}, nil, "api")
	if !errors.Is(err, ErrMachineProtocol) {
		t.Errorf("a protocol not kept as Beacon keeps it: %v", err)
	}
	old, _ := s.Machine("edge-gw")
	again := old
	again.Protocol, again.HostKey, again.HostKeys = ProtocolTelnet, "", ""
	_, err = s.RegisterMachine(again, &old, "cli")
	if !errors.Is(err, ErrMachineProtocol) || !strings.Contains(err.Error(), "gateway of switch-1") {
		t.Errorf("a gateway in use registered again as a Telnet device: %v", err)
	}
	// the gateway changes like any machine's
	none := ""
	if _, after, err := s.PatchMachineMetadata("switch-1", MachineMetadataUpdate{Gateway: &none}, 0, "alice", "console", nil); err != nil || after.Gateway != "" || !after.Telnet() {
		t.Errorf("a Telnet device's route: %+v %v", after, err)
	}
	sw2 := "switch-2"
	if _, _, err := s.PatchMachineMetadata("switch-1", MachineMetadataUpdate{Gateway: &sw2}, 0, "alice", "console", nil); !errors.Is(err, ErrMachineGateway) {
		t.Errorf("a Telnet device as a gateway, set by an edit: %v", err)
	}
}
