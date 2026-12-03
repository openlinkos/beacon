package store

import (
	"errors"
	"fmt"
	"strings"

	"github.com/openlinkos/beacon/internal/kv"
)

// Protocols. A machine is reached over SSH unless it says otherwise. A Telnet device (a switch, a router,
// an old appliance) is reached over Telnet, for its shell and commands typed at its prompt: Beacon keeps
// no host key for it and signs no certificate; it signs in with the device's own login, which it keeps
// for the account (machine_logins.go), or a person types it. It is reached at its address or through a
// gateway, which is a machine reached over SSH; it runs no connector of its own, and no machine goes
// through it. The protocol is part of the enrolment, as the address is: it changes only when the machine
// is registered again.

// Machine protocols (Machine.Protocol keeps none for SSH).
const (
	ProtocolSSH    = "ssh"
	ProtocolTelnet = "telnet"
)

// ErrMachineProtocol is a protocol a machine may not have, or may not have where it is; the message says
// why.
var ErrMachineProtocol = errors.New("invalid protocol")

// Telnet reports whether the machine is a Telnet device.
func (m Machine) Telnet() bool { return m.Protocol == ProtocolTelnet }

// ProtocolName is the machine's protocol: ssh unless it is a Telnet device.
func (m Machine) ProtocolName() string {
	if m.Telnet() {
		return ProtocolTelnet
	}
	return ProtocolSSH
}

// NormalProtocol reads a protocol as given (ssh or telnet, in any case; none is ssh) and returns it as a
// machine keeps it: "" for SSH, ProtocolTelnet for Telnet.
func NormalProtocol(p string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "", ProtocolSSH:
		return "", nil
	case ProtocolTelnet:
		return ProtocolTelnet, nil
	}
	return "", fmt.Errorf("%w: %q: the protocol is ssh or telnet", ErrMachineProtocol, p)
}

// checkProtocol checks m's protocol where m is: kept as none or telnet; a Telnet device has no
// connector, and no machine goes through it.
func checkProtocol(tx kv.Tx, m Machine) error {
	if m.Protocol != "" && !m.Telnet() {
		return fmt.Errorf("%w: %q: the protocol is ssh or telnet", ErrMachineProtocol, m.Protocol)
	}
	if !m.Telnet() {
		return nil
	}
	if m.Connector() {
		return fmt.Errorf("%w: %s is a Telnet device, reached at its address or through a gateway; it runs no connector", ErrMachineProtocol, m.Name)
	}
	if users := gatewayUsers(tx, m.Name); len(users) > 0 {
		return fmt.Errorf("%w: %s is the gateway of %s, which Beacon reaches over SSH; give them another gateway first", ErrMachineProtocol, m.Name, strings.Join(users, ", "))
	}
	return nil
}
