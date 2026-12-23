package sshgate

// Machines behind a gateway. A machine in a network Beacon cannot reach names a gateway: another machine,
// which Beacon reaches at its address or through its own connector, in that network. Beacon reaches the
// machine through it as ssh -J does: it signs in to the gateway, asks it for a direct-tcpip channel to the
// machine's address, and runs the machine's own SSH handshake over that channel, with the machine's pinned
// host key and a certificate for the machine's account. One hop: a gateway is behind no gateway itself
// (store/machine_gateway.go).
//
// The gateway hop is Beacon's own. Its certificate is for the gateway's default account, allows port
// forwarding and nothing else (any session it opens runs false), and is issued whoever the connection is
// for: reaching a machine through its gateway takes access to the machine, never to the gateway. Its key
// ID names Beacon's connection, the machine and its address, and for whom, so that the gateway's sshd log
// ties each forward to the session on the machine, whose record names the gateway (SessionRecord.Gateway).
// Beacon records no session on the gateway for it: nothing runs there, and what passes is the machine's
// SSH, encrypted end to end and recorded as the machine's session. Each connection to a machine behind a
// gateway has its own connection to the gateway, closed with it.
//
// A Telnet device behind a gateway is reached the same way (telnet.go): the gateway's channel carries its
// Telnet, encrypted from Beacon to the gateway and in the clear only from the gateway to the device, in
// the device's own network. A Telnet device is nobody's gateway.
//
// Naming a gateway is a change of the machine's route, which takes what changing its address takes
// (machine_writes.go), and an owner when the gateway is critical. A gateway on Beacon's own host (a
// loopback or link-local address, or localhost) dials from that host, so whatever address a machine
// behind it has may be Beacon's own: only beacon on the host names such a gateway. Behind any other
// gateway, a loopback address is the gateway's own host, a machine on record already and refused as its
// second record by its host keys.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// Check SSH's outcomes on the gateway's hop: the gateway could not be reached, showed another host key
// than the one pinned, refused Beacon's certificate, or could not (or would not) reach the machine.
const (
	SSHCheckGatewayUnreachable     SSHCheckStatus = "gateway_unreachable"
	SSHCheckGatewayHostKeyMismatch SSHCheckStatus = "gateway_host_key_mismatch"
	SSHCheckGatewayRefused         SSHCheckStatus = "gateway_refused"
	SSHCheckGatewayForwardFailed   SSHCheckStatus = "gateway_forward_failed"
)

// ErrGatewayInUse is the answer for removing a machine that other machines go through.
var ErrGatewayInUse = errors.New("the machine is the gateway of other machines")

// hopError is a failure on the way to a machine through its gateway, with the Check SSH outcome that
// names the hop: the gateway itself, or the gateway's way on to the machine.
type hopError struct {
	status SSHCheckStatus
	err    error
}

func (e *hopError) Error() string { return e.err.Error() }
func (e *hopError) Unwrap() error { return e.err }

// gatewayUnreachable is a gateway Beacon could not reach, or that broke off the handshake.
func gatewayUnreachable(gw string, why any) error {
	return &hopError{SSHCheckGatewayUnreachable, fmt.Errorf("%w: the gateway %s is unreachable: %v", ErrUnreachable, gw, why)}
}

// gatewayCert is the certificate Beacon signs in to the gateway gw with, for one connection conn through
// it to the machine m, on behalf of who: for gw's default account, allowing port forwarding and nothing
// else, with any session forced to run false. Its key ID says which connection, to which machine and
// for whom, for the gateway's sshd log.
func (g *Gate) gatewayCert(gw, m store.Machine, who Actor, conn string) (ssh.Signer, error) {
	return g.sign(gw, fmt.Sprintf("beacon %s to %s (%s) for %s via %s", conn, m.Name, m.Address, who.Name, who.Via), ssh.Permissions{
		CriticalOptions: map[string]string{"force-command": "false"},
		Extensions:      map[string]string{"permit-port-forwarding": ""},
	})
}

// gatewayClient signs in to the gateway gw, for a connection conn to the machine m, checking gw's pinned
// host key. Unless local, a gateway reached at a local address is refused (errLocalGateway): naming it
// takes beacon on the host.
func (g *Gate) gatewayClient(ctx context.Context, gw, m store.Machine, who Actor, conn string, local bool) (*ssh.Client, error) {
	if gw.Gateway != "" { // the store keeps none; one hop, in any case
		return nil, gatewayUnreachable(gw.Name, "it is itself behind the gateway "+gw.Gateway+", and Beacon goes through one gateway at most")
	}
	var nc net.Conn
	var err error
	if gw.Connector() {
		nc, err = g.connect(ctx, &gw) // fails fast when its connector is not connected
	} else {
		nc, err = g.d.Dial(ctx, "tcp", gw.Address)
	}
	if err != nil {
		return nil, gatewayUnreachable(gw.Name, err)
	}
	if !local && !gw.Connector() && ReachedLocal(nc) {
		_ = nc.Close()
		return nil, errLocalGateway(gw)
	}
	hk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(gw.HostKey))
	if err != nil {
		_ = nc.Close()
		return nil, gatewayUnreachable(gw.Name, fmt.Sprintf("its pinned host key does not parse: %v", err))
	}
	signer, err := g.gatewayCert(gw, m, who, conn)
	if err != nil {
		_ = nc.Close()
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = nc.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer stop()
	auth, asked := certAuth(signer)
	cfg := machineClientConfig(gw, hk, auth)
	keyShown, keyWrong := false, false
	verify := cfg.HostKeyCallback
	cfg.HostKeyCallback = func(host string, addr net.Addr, key ssh.PublicKey) error {
		err := verify(host, addr, key)
		keyShown, keyWrong = err == nil, err != nil
		return err
	}
	c, chans, reqs, err := ssh.NewClientConn(nc, gw.Address, cfg)
	if err != nil {
		_ = nc.Close()
		switch {
		case keyWrong:
			return nil, &hopError{SSHCheckGatewayHostKeyMismatch, fmt.Errorf("%w: the gateway %s did not show the host key pinned for it; nothing was sent through it", ErrUnreachable, gw.Name)}
		case keyShown && !connectionFailed(err):
			return nil, &hopError{SSHCheckGatewayRefused, fmt.Errorf("%w: the gateway %s did not accept Beacon's certificate for %s; check that the account exists there and that its sshd trusts Beacon's certificate authority (%s): %v",
				ErrUnreachable, gw.Name, gw.User, AddMachineDocs, err)} //nolint:errorlint // one wrapped error is enough
		}
		return nil, gatewayUnreachable(gw.Name, err)
	}
	_ = nc.SetDeadline(time.Time{})
	if *asked { // a check of the gateway that passed, as of the machine itself (dial)
		g.keepConnectivity(gw, SSHCheckReady)
	}
	return ssh.NewClient(c, chans, reqs), nil
}

// forwardThrough asks the gateway gw, on the client gc, for a direct-tcpip channel to addr, as ssh -W
// does, and gives it as a connection to the sshd there. The gateway, not Beacon, resolves a host name in
// addr, in its own network. Ctx ending closes gc: the channel's opening waits for the gateway's answer.
func forwardThrough(ctx context.Context, gc *ssh.Client, gw store.Machine, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%w: the address %q: %v", ErrUnreachable, addr, err) //nolint:errorlint // one wrapped error is enough
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("%w: the address %q has no port", ErrUnreachable, addr)
	}
	payload := ssh.Marshal(struct {
		Host     string
		Port     uint32
		OrigHost string
		OrigPort uint32
	}{host, uint32(p), "0.0.0.0", 0}) // the originator is Beacon, at no address of the gateway's network
	stop := context.AfterFunc(ctx, func() { _ = gc.Close() })
	ch, reqs, err := gc.OpenChannel("direct-tcpip", payload)
	if !stop() { // ctx ended, and closed the client under the opening
		if err == nil {
			_ = ch.Close()
		}
		return nil, &hopError{SSHCheckTimedOut, fmt.Errorf("%w: the gateway %s did not open the way to %s in time", ErrUnreachable, gw.Name, addr)}
	}
	if err != nil {
		var oe *ssh.OpenChannelError
		switch {
		case errors.As(err, &oe) && oe.Reason == ssh.Prohibited:
			return nil, &hopError{SSHCheckGatewayForwardFailed, fmt.Errorf("%w: the gateway %s could not reach %s: its sshd does not let %s forward there (%s); it needs AllowTcpForwarding yes or local for %s, and %s in PermitOpen if that is set",
				ErrUnreachable, gw.Name, addr, gw.User, oe.Message, gw.User, addr)}
		case errors.As(err, &oe):
			return nil, &hopError{SSHCheckGatewayForwardFailed, fmt.Errorf("%w: the gateway %s could not reach %s: %s", ErrUnreachable, gw.Name, addr, oe.Message)}
		}
		return nil, gatewayUnreachable(gw.Name, err)
	}
	go ssh.DiscardRequests(reqs)
	return &chanConn{Channel: ch, name: gw.Name + "/" + addr}, nil
}

// viaConn is a connection to a machine through its gateway: closing it closes the connection to the
// gateway, which is its alone.
type viaConn struct {
	net.Conn
	gateway *ssh.Client
}

func (c *viaConn) Close() error {
	err := c.Conn.Close()
	_ = c.gateway.Close()
	return err
}

// gatewayOf returns the gateway m goes through.
func (g *Gate) gatewayOf(m store.Machine) (store.Machine, error) {
	gw, ok := g.d.Store.Machine(m.Gateway)
	if !ok {
		return store.Machine{}, gatewayUnreachable(m.Gateway, "it is no longer a machine on record")
	}
	return gw, nil
}

// throughGateway opens a connection to m's sshd through its gateway, for the connection conn on behalf
// of who.
func (g *Gate) throughGateway(ctx context.Context, m store.Machine, who Actor, conn string) (net.Conn, error) {
	gw, err := g.gatewayOf(m)
	if err != nil {
		return nil, err
	}
	gc, err := g.gatewayClient(ctx, gw, m, who, conn, true)
	if err != nil {
		return nil, err
	}
	nc, err := forwardThrough(ctx, gc, gw, m.Address)
	if err != nil {
		_ = gc.Close()
		return nil, err
	}
	return &viaConn{Conn: nc, gateway: gc}, nil
}

// hostKeysVia asks the machine m at its address, through the gateway gw, for a host key of each kind
// (probeHostKeys): one connection to the gateway, and a channel through it for each kind. Local is as for
// gatewayClient.
func (g *Gate) hostKeysVia(ctx context.Context, gw, m store.Machine, who Actor, local bool) (hostKeySet, error) {
	ctx, cancel := context.WithTimeout(ctx, hostKeysWait)
	defer cancel()
	gc, err := g.gatewayClient(ctx, gw, m, who, newID(g.now()), local)
	if err != nil {
		return nil, err
	}
	defer func() { _ = gc.Close() }()
	return probeHostKeys(func() (net.Conn, error) {
		nc, err := forwardThrough(ctx, gc, gw, m.Address)
		if err != nil {
			return nil, err
		}
		if dl, ok := ctx.Deadline(); ok {
			_ = nc.SetDeadline(dl)
		}
		return nc, nil
	}, m.Address)
}

// gatewaySetupNote is what a gateway's setup says, as comments, of what its sshd must allow the gateway's
// default account: forwarding to the machines behind it, by name.
func (g *Gate) gatewaySetupNote(gw store.Machine, users []string) string {
	var addrs []string
	for _, name := range users {
		if m, ok := g.d.Store.Machine(name); ok {
			addrs = append(addrs, m.Address)
		}
	}
	return fmt.Sprintf("# a gateway for %s: its sshd must let %s open TCP forwards to them (AllowTcpForwarding yes, the default, or local);\n"+
		"# PermitOpen, if set, must list %s\n", strings.Join(users, ", "), gw.User, strings.Join(addrs, " "))
}

// localGateway reports whether gw is dialled at Beacon's own host or its link (LocalHost).
func localGateway(gw store.Machine) bool {
	if gw.Connector() {
		return false
	}
	h, _, err := net.SplitHostPort(gw.Address)
	if err != nil {
		h = gw.Address
	}
	return LocalHost(h)
}

// errLocalGateway refuses a gateway on Beacon's own host to anyone but beacon on the host.
func errLocalGateway(gw store.Machine) error {
	return fmt.Errorf("%w: the gateway %s is at %s, this host's own address or link, and a machine behind it may be this host itself; only beacon machine on the host names it as a gateway",
		ErrForbidden, gw.Name, gw.Address)
}

// checkGatewayInput checks the gateway a machine called name is to go through before Beacon dials
// anything: another machine on record, behind no gateway itself, and name no other machine's gateway.
// The store checks again as it writes.
func (g *Gate) checkGatewayInput(name, gateway string) (store.Machine, error) {
	if gateway == name {
		return store.Machine{}, fmt.Errorf("%w: %s cannot be its own gateway", ErrBadInput, name)
	}
	gw, ok := g.d.Store.Machine(gateway)
	if !ok {
		return store.Machine{}, fmt.Errorf("%w: there is no machine called %q to be the gateway of %s", ErrBadInput, gateway, name)
	}
	if gw.Gateway != "" {
		return store.Machine{}, fmt.Errorf("%w: %s is itself behind the gateway %s; a gateway is a machine Beacon reaches at its address or through its own connector (one hop)",
			ErrBadInput, gw.Name, gw.Gateway)
	}
	if gw.Telnet() {
		return store.Machine{}, fmt.Errorf("%w: %s is a Telnet device; a gateway is a machine Beacon reaches over SSH", ErrBadInput, gw.Name)
	}
	if users := g.d.Store.GatewayUsers(name); len(users) > 0 {
		return store.Machine{}, fmt.Errorf("%w: %s is the gateway of %s, so it is reached directly or through its own connector (one hop)", ErrBadInput, name, strings.Join(users, ", "))
	}
	return gw, nil
}

// mayRoute checks a change of a machine's route from before to after: through a gateway on Beacon's own
// host, or to a machine dialled at a local address once it goes through no gateway, takes beacon on the
// host.
func (g *Gate) mayRoute(who Actor, before, after store.Machine) error {
	if before.Gateway == after.Gateway || cli(who) || g.d.LocalMachines {
		return nil
	}
	if after.Gateway == "" {
		h, _, err := net.SplitHostPort(after.Address)
		if err != nil {
			h = after.Address
		}
		if !after.Connector() && LocalHost(h) {
			return errLocal(after.Address)
		}
		return nil
	}
	if gw, ok := g.d.Store.Machine(after.Gateway); ok && localGateway(gw) {
		return errLocalGateway(gw)
	}
	return nil
}

// criticalGateway reports whether after goes through a critical gateway it did not go through before:
// naming a critical machine as a gateway takes an owner.
func (g *Gate) criticalGateway(before, after store.Machine, exists bool) bool {
	if after.Gateway == "" || exists && before.Gateway == after.Gateway {
		return false
	}
	gw, ok := g.d.Store.Machine(after.Gateway)
	return ok && gw.Critical
}
