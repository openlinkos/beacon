// Package ports gives tests what they cannot have by asking for a free port and hoping it stays free: an address
// that refuses connections for as long as the test runs, and one number for both UDP and TCP. It depends on the
// standard library alone, so that the tests of any package can use it.
package ports

import (
	"io"
	"net"
	"testing"
)

// Refusing is a TCP address of this host that refuses every connection until the test ends. The port is the near
// end of a connection the test keeps open: nothing listens on it, and the system gives it to nobody else, as it may
// the port of a listener that was closed.
func Refusing(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return near(t, "tcp4", ln.Addr())
}

// RefusingUDP is a UDP address of this host that takes no datagram until the test ends: its port belongs to a
// socket that hears its own peer alone. Whoever sends one is told so, except on Windows, which says nothing: there
// it waits for an answer in vain, as it does with a port that nobody has.
func RefusingUDP(t testing.TB) string {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	return near(t, "udp4", pc.LocalAddr())
}

// near is this end of a connection to peer, kept open until the test ends. It is bound to the address of peer before
// it connects: a socket that connects without that is bound to all addresses first, and on Windows another may then
// bind the same port of one of them.
func near(t testing.TB, network string, peer net.Addr) string {
	t.Helper()
	var here net.Addr
	switch p := peer.(type) {
	case *net.TCPAddr:
		here = &net.TCPAddr{IP: p.IP}
	case *net.UDPAddr:
		here = &net.UDPAddr{IP: p.IP}
	}
	c, err := (&net.Dialer{LocalAddr: here}).Dial(network, peer.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c.LocalAddr().String()
}

// Pair listens on one port of this host over UDP and over TCP, until the test ends. No system gives out such a
// pair: it takes a number for one and asks for the same of the other, in turn, as Windows may keep from TCP the
// whole range it hands out for UDP. A number that fails is held until the search ends, so that none is tried twice.
func Pair(t testing.TB) (net.PacketConn, net.Listener) {
	t.Helper()
	var held []io.Closer
	defer func() {
		for _, c := range held {
			_ = c.Close()
		}
	}()
	found := func(pc net.PacketConn, ln net.Listener) (net.PacketConn, net.Listener) {
		t.Cleanup(func() { _ = pc.Close(); _ = ln.Close() })
		return pc, ln
	}
	for range 100 {
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp4", pc.LocalAddr().String())
		if err == nil {
			return found(pc, ln)
		}
		held = append(held, pc)
		if ln, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		if pc, err = net.ListenPacket("udp4", ln.Addr().String()); err == nil {
			return found(pc, ln)
		}
		held = append(held, ln)
	}
	t.Fatal("no port free for both UDP and TCP")
	return nil, nil
}
