package probe

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"time"
)

// ---- icmp

// Ping is written here with the standard library alone, so that the probe needs no dependency for it:
// an echo request is eight bytes of header and a little data. The probe opens an unprivileged ICMP
// datagram socket where the system allows one (Linux within net.ipv4.ping_group_range, macOS, the BSDs)
// and a raw socket otherwise (root or CAP_NET_RAW). Where neither opens, the probe fails with the
// reason config and says why.

const (
	icmpEchoRequest4 = 8
	icmpEchoReply4   = 0
	icmpEchoRequest6 = 128
	icmpEchoReply6   = 129
)

// errPingUnavailable is why a ping cannot be sent on this system.
var errPingUnavailable = errors.New("ping is not available on this system")

// icmpConn is an open ICMP socket. dgram says whether it is a datagram socket, whose replies the
// system matches to it (and whose identifier it may rewrite), or a raw one.
type icmpConn struct {
	net.PacketConn
	dgram bool
}

func (c icmpConn) addr(ip net.IP) net.Addr {
	if c.dgram {
		return &net.UDPAddr{IP: ip}
	}
	return &net.IPAddr{IP: ip}
}

func (p *Prober) icmp(ctx context.Context, m ICMPModule, target string) Result {
	ips, err := p.resolve(ctx, m.IPConfig, target)
	if err != nil {
		return fail(classify(ctx, err), err)
	}
	ip := ips[0]
	v6 := ip.To4() == nil
	conn, err := listenICMP(v6)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	defer func() { _ = conn.Close() }()
	packets := max(m.Packets, 1)
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(10 * time.Second)
	}
	each := time.Until(deadline) / time.Duration(packets)
	var idb [2]byte
	_, _ = rand.Read(idb[:])
	id := binary.BigEndian.Uint16(idb[:])
	var last error
	for seq := 1; seq <= packets && ctx.Err() == nil; seq++ {
		err := ping(conn, ip, v6, id, uint16(seq), time.Now().Add(each))
		if err == nil {
			return Result{Success: true}
		}
		last = err
	}
	if ctx.Err() != nil && last == nil {
		last = ctx.Err()
	}
	return fail(ReasonNoReply, last)
}

// ping sends one echo request and waits until deadline for its reply.
func ping(conn icmpConn, ip net.IP, v6 bool, id, seq uint16, deadline time.Time) error {
	msg := echoRequest(v6, id, seq)
	if _, err := conn.WriteTo(msg, conn.addr(ip)); err != nil {
		return err
	}
	_ = conn.SetReadDeadline(deadline)
	buf := make([]byte, 1500)
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			return err
		}
		if !sameIP(from, ip) {
			continue
		}
		if isReply(buf[:n], v6, id, seq, conn.dgram) {
			return nil
		}
	}
}

func sameIP(a net.Addr, ip net.IP) bool {
	switch x := a.(type) {
	case *net.UDPAddr:
		return x.IP.Equal(ip)
	case *net.IPAddr:
		return x.IP.Equal(ip)
	}
	return false
}

// echoRequest is an ICMP (or ICMPv6) echo request with a little data. ICMPv6's checksum is the
// system's to fill in.
func echoRequest(v6 bool, id, seq uint16) []byte {
	b := make([]byte, 8, 8+16)
	b[0] = icmpEchoRequest4
	if v6 {
		b[0] = icmpEchoRequest6
	}
	binary.BigEndian.PutUint16(b[4:], id)
	binary.BigEndian.PutUint16(b[6:], seq)
	b = append(b, "beacon-probe/pin"...)
	if !v6 {
		binary.BigEndian.PutUint16(b[2:], checksum(b))
	}
	return b
}

// isReply reports whether b is the reply to the request with id and seq. A datagram socket's identifier
// is the system's own, so there only the sequence counts. An IPv4 header in front (macOS gives one on
// datagram sockets) is skipped.
func isReply(b []byte, v6 bool, id, seq uint16, dgram bool) bool {
	if !v6 && len(b) >= 20 && b[0]>>4 == 4 {
		if hl := int(b[0]&0x0f) * 4; hl >= 20 && len(b) >= hl {
			b = b[hl:]
		}
	}
	want := byte(icmpEchoReply4)
	if v6 {
		want = icmpEchoReply6
	}
	if len(b) < 8 || b[0] != want {
		return false
	}
	return binary.BigEndian.Uint16(b[6:]) == seq && (dgram || binary.BigEndian.Uint16(b[4:]) == id)
}

// checksum is the Internet checksum (RFC 1071) of b.
func checksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(b[i])<<8 | uint32(b[i+1])
	}
	if len(b)%2 == 1 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for sum>>16 != 0 {
		sum = sum&0xffff + sum>>16
	}
	return ^uint16(sum)
}
