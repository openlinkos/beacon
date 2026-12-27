package ports

import (
	"errors"
	"net"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestRefusing(t *testing.T) {
	addr := Refusing(t)
	if c, err := net.DialTimeout("tcp4", addr, 10*time.Second); err == nil {
		_ = c.Close()
		t.Errorf("%s took a connection", addr)
	}
	if runtime.GOOS != "darwin" { // which gives the port of a connection to a listener that names it
		if ln, err := net.Listen("tcp4", addr); err == nil {
			_ = ln.Close()
			t.Errorf("another took the TCP port %s", addr)
		}
	}
}

func TestRefusingUDP(t *testing.T) {
	addr := RefusingUDP(t)
	if pc, err := net.ListenPacket("udp4", addr); err == nil {
		_ = pc.Close()
		t.Errorf("another took the UDP port %s", addr)
	}
	c, err := net.Dial("udp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	wait := 10 * time.Second
	if runtime.GOOS == "windows" { // where nothing comes
		wait = 200 * time.Millisecond
	}
	_ = c.SetDeadline(time.Now().Add(wait))
	if _, err := c.Write([]byte("anyone?")); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Read(make([]byte, 16)); err == nil {
		t.Errorf("%s answered %d bytes", addr, n)
	} else if runtime.GOOS != "windows" && !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("%s did not refuse the datagram: %v", addr, err)
	}
}

func TestPair(t *testing.T) {
	pc, ln := Pair(t)
	if pc.LocalAddr().String() != ln.Addr().String() {
		t.Errorf("UDP on %s, TCP on %s", pc.LocalAddr(), ln.Addr())
	}
}
