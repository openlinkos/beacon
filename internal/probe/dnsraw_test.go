package probe

import (
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDNS answers every query on UDP with the answers make builds for its question, copying the id and
// the question back; truncated makes it set TC over UDP and answer in full over TCP.
func fakeDNS(t *testing.T, rcode byte, answers func(q []byte) []byte, truncated bool) string {
	t.Helper()
	answer := func(q []byte) []byte {
		end := 12
		for q[end] != 0 {
			end += int(q[end]) + 1
		}
		end += 5
		out := append([]byte{}, q[:2]...)
		out = append(out, 0x81, 0x80|rcode, 0, 1)
		body := answers(q[12:end])
		n := 0
		if body != nil {
			n = 1
		}
		out = binary.BigEndian.AppendUint16(out, uint16(n))
		out = append(out, 0, 0, 0, 0)
		out = append(out, q[12:end]...)
		return append(out, body...)
	}
	// a truncated answer sends the client to TCP on the same port: take a port free for both, as another
	// test may hold the TCP port of the number UDP was given
	var pc net.PacketConn
	var ln net.Listener
	for i := range 100 {
		var err error
		if !truncated {
			if pc, err = net.ListenPacket("udp", "127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			break
		}
		// in turn the number UDP was given and the one TCP was given: a Windows runner may reserve for TCP
		// the whole range it hands out for UDP
		if i%2 == 0 {
			if pc, err = net.ListenPacket("udp", "127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			if ln, err = net.Listen("tcp", pc.LocalAddr().String()); err == nil {
				break
			}
			_ = pc.Close()
			pc = nil
			continue
		}
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		if pc, err = net.ListenPacket("udp", ln.Addr().String()); err == nil {
			break
		}
		_ = ln.Close()
		ln, pc = nil, nil
	}
	if pc == nil {
		t.Fatal("no port free for both UDP and TCP")
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			a := answer(buf[:n])
			if truncated {
				a = append(a[:2:2], a[2]|0x02, a[3], 0, 1, 0, 0, 0, 0, 0, 0)
				a = append(a, buf[12:n]...)
			}
			_, _ = pc.WriteTo(a, addr)
		}
	}()
	if truncated {
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				var l [2]byte
				_, _ = c.Read(l[:])
				q := make([]byte, binary.BigEndian.Uint16(l[:]))
				_, _ = c.Read(q)
				a := answer(q)
				_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...))
				_ = c.Close()
			}
		}()
	}
	return pc.LocalAddr().String()
}

// rr is an answer: a pointer to the question's name, the type, class IN, a TTL and the data.
func rr(t uint16, data []byte) []byte {
	out := []byte{0xc0, 12}
	out = binary.BigEndian.AppendUint16(out, t)
	out = append(out, 0, 1, 0, 0, 1, 44)
	out = binary.BigEndian.AppendUint16(out, uint16(len(data)))
	return append(out, data...)
}

// TestRawDNS: CAA and SOA records, asked for by hand, read in dig's form and the shorter forms an
// expectation may name, over UDP and over TCP when the answer is cut; a missing name is a DNS failure.
func TestRawDNS(t *testing.T) {
	caa := fakeDNS(t, 0, func([]byte) []byte {
		return rr(257, append([]byte{0, 5}, "issueletsencrypt.org"...))
	}, false)
	p := &Prober{}
	run := func(m DNSModule) Result {
		t.Helper()
		mod := Module{Prober: "dns", Timeout: Duration(2 * time.Second), DNS: m}
		if err := mod.check(); err != nil {
			t.Fatal(err)
		}
		if mod.Protocol() != 5 {
			t.Errorf("%s is of protocol %d", m.QueryType, mod.Protocol())
		}
		return p.runT(&mod, "example.com")
	}
	for _, want := range []string{`0 issue "letsencrypt.org"`, "issue letsencrypt.org", "letsencrypt.org"} {
		wantReason(t, "CAA "+want, run(DNSModule{Server: caa, QueryType: "CAA", Expect: []string{want}}), "")
	}
	other := run(DNSModule{Server: caa, QueryType: "CAA", Expect: []string{"pki.goog"}})
	wantReason(t, "another CA", other, ReasonDNSAnswer)
	if other.Seen != `0 issue "letsencrypt.org"` {
		t.Errorf("the answer that was not expected: %q", other.Seen)
	}

	soaData := []byte{3, 'n', 's', '1', 0xc0, 12} // ns1.example.com., compressed
	soaData = append(soaData, 10, 'h', 'o', 's', 't', 'm', 'a', 's', 't', 'e', 'r', 0xc0, 12)
	for _, v := range []uint32{2026120301, 7200, 3600, 1209600, 300} {
		soaData = binary.BigEndian.AppendUint32(soaData, v)
	}
	soa := fakeDNS(t, 0, func([]byte) []byte { return rr(6, soaData) }, true)
	wantReason(t, "SOA over TCP", run(DNSModule{Server: soa, QueryType: "SOA", Expect: []string{"ns1.example.com"}}), "")
	wantReason(t, "SOA in full", run(DNSModule{Server: soa, QueryType: "SOA",
		Expect: []string{"ns1.example.com. hostmaster.example.com. 2026120301 7200 3600 1209600 300"}}), "")

	missing := fakeDNS(t, 3, func([]byte) []byte { return nil }, false)
	wantReason(t, "no such name", run(DNSModule{Server: missing, QueryType: "CAA"}), ReasonDNS)
	empty := fakeDNS(t, 0, func([]byte) []byte { return nil }, false)
	wantReason(t, "no CAA record", run(DNSModule{Server: empty, QueryType: "CAA"}), ReasonDNSAnswer)
}

// TestDNSAsksTheNameAsWritten: a monitor asks for its name and nothing else. The server here has no
// record for the name itself but answers for any longer one, as a wildcard under the probe's search
// domain would, so the check fails rather than passing as name.<domain>.
func TestDNSAsksTheNameAsWritten(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	server := fakeDNS(t, 0, func(q []byte) []byte {
		var labels []string
		for i := 0; q[i] != 0; i += int(q[i]) + 1 {
			labels = append(labels, string(q[i+1:i+1+int(q[i])]))
		}
		name := strings.Join(labels, ".")
		mu.Lock()
		asked = append(asked, name)
		mu.Unlock()
		if name == "missing.example" || binary.BigEndian.Uint16(q[len(q)-4:]) != 1 {
			return nil
		}
		return rr(1, []byte{192, 0, 2, 1})
	}, false)
	p := &Prober{}
	m := &Module{Prober: "dns", Timeout: Duration(2 * time.Second), DNS: DNSModule{Server: server}}
	if err := m.check(); err != nil {
		t.Fatal(err)
	}
	wantReason(t, "a name with no record", p.runT(m, "missing.example"), ReasonDNS)
	wantReason(t, "a name with one", p.runT(m, "shop.example"), "")
	mu.Lock()
	defer mu.Unlock()
	for _, name := range asked {
		if name != "missing.example" && name != "shop.example" {
			t.Errorf("asked for %q", name)
		}
	}
	for _, c := range [][3]string{{"A", "shop.example", "shop.example."}, {"MX", "shop.example.", "shop.example."},
		{"A", "192.0.2.1", "192.0.2.1"}, {"PTR", "192.0.2.1", "192.0.2.1"}} {
		if got := absolute(c[0], c[1]); got != c[2] {
			t.Errorf("%s %s is asked as %q", c[0], c[1], got)
		}
	}
}

func TestDNSName(t *testing.T) {
	loop := []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xc0, 12}
	if _, _, err := dnsName(loop, 12); err == nil {
		t.Error("a pointer to itself")
	}
	if _, _, err := dnsName([]byte{5, 'a', 'b'}, 0); err == nil {
		t.Error("a label longer than the message")
	}
	if _, _, err := dnsQuery("a..example.com", 6); err == nil {
		t.Error("an empty label")
	}
}
