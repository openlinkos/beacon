package ports

import (
	"net"
	"testing"
	"time"
)

func TestRefusing(t *testing.T) {
	addr := Refusing(t)
	if c, err := net.DialTimeout("tcp4", addr, 10*time.Second); err == nil {
		_ = c.Close()
		t.Errorf("%s took a connection", addr)
	}
	pc, err := net.ListenPacket("udp4", RefusingUDP(t))
	if err == nil {
		_ = pc.Close()
		t.Errorf("another took the UDP port %s", pc.LocalAddr())
	}
}

func TestPair(t *testing.T) {
	pc, ln := Pair(t)
	if pc.LocalAddr().String() != ln.Addr().String() {
		t.Errorf("UDP on %s, TCP on %s", pc.LocalAddr(), ln.Addr())
	}
}
