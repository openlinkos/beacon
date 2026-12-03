package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/kv"
)

// Gateways. A machine in a network Beacon cannot reach may name a gateway (Machine.Gateway): another
// machine, which Beacon reaches over SSH at its address or through its own connector, that relays SSH
// (or Telnet, to a Telnet device) to it, as ssh -J does. One hop: a gateway names no gateway itself, and
// a machine other machines go through is behind none. A machine behind NAT connects out itself and goes
// through none; a Telnet device is nobody's gateway (machine_protocol.go). A machine that is
// another's gateway is not removed until no machine names it (ErrGatewayInUse). The checks run where a
// machine is registered, edited, restored or removed, in the same transaction.

var (
	// ErrMachineGateway is a gateway a machine may not have; the message says why.
	ErrMachineGateway = errors.New("invalid gateway")
	// ErrGatewayInUse is a machine that other machines go through, which they must drop first.
	ErrGatewayInUse = errors.New("the machine is the gateway of other machines")
)

// gatewayUsers lists, by name, the machines other than name whose gateway is name.
func gatewayUsers(tx kv.Tx, name string) []string {
	var out []string
	tx.Range(bucketMachines, kv.Range{}, func(_, v []byte) bool {
		var m Machine
		if json.Unmarshal(v, &m) == nil && m.Gateway == name && m.Name != name {
			out = append(out, m.Name)
		}
		return true
	})
	slices.Sort(out)
	return out
}

// GatewayUsers lists, by name, the machines that go through the machine called name.
func (s *Store) GatewayUsers(name string) []string {
	var out []string
	_ = s.db.View(func(tx kv.Tx) error {
		out = gatewayUsers(tx, name)
		return nil
	})
	return out
}

// checkGateway checks the gateway m names, if any: another machine on record, itself behind none, and m
// neither behind NAT nor another machine's gateway.
func checkGateway(tx kv.Tx, m Machine) error {
	if m.Gateway == "" {
		return nil
	}
	if m.Connector() {
		return fmt.Errorf("%w: %s is behind NAT and connects out itself; it goes through no gateway", ErrMachineGateway, m.Name)
	}
	if m.Gateway == m.Name {
		return fmt.Errorf("%w: %s cannot be its own gateway", ErrMachineGateway, m.Name)
	}
	gw, err := machineIn(tx, m.Gateway)
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: there is no machine called %q to be the gateway of %s", ErrMachineGateway, m.Gateway, m.Name)
	}
	if err != nil {
		return err
	}
	if gw.Gateway != "" {
		return fmt.Errorf("%w: %s is itself behind the gateway %s; a gateway is a machine Beacon reaches at its address or through its own connector (one hop)",
			ErrMachineGateway, gw.Name, gw.Gateway)
	}
	if gw.Telnet() {
		return fmt.Errorf("%w: %s is a Telnet device; a gateway is a machine Beacon reaches over SSH", ErrMachineGateway, gw.Name)
	}
	if users := gatewayUsers(tx, m.Name); len(users) > 0 {
		return fmt.Errorf("%w: %s is the gateway of %s, so it is reached directly or through its own connector (one hop)",
			ErrMachineGateway, m.Name, strings.Join(users, ", "))
	}
	return nil
}

// checkGatewayInUse refuses to remove a machine that other machines go through.
func checkGatewayInUse(tx kv.Tx, name string) error {
	if users := gatewayUsers(tx, name); len(users) > 0 {
		return fmt.Errorf("%w: %s is the gateway of %s; give them another gateway, or none, first", ErrGatewayInUse, name, strings.Join(users, ", "))
	}
	return nil
}

// gatewayText is a gateway as the audit log writes it.
func gatewayText(name string) string {
	if name == "" {
		return "none"
	}
	return name
}

// Route says how Beacon reaches the machine: "direct", "connector" or "gateway".
func (m Machine) Route() string {
	switch {
	case m.Connector():
		return "connector"
	case m.Gateway != "":
		return "gateway"
	}
	return "direct"
}
