//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package probe

import (
	"context"
	"fmt"
	"net"
	"os"
	"syscall"
)

// listenICMP opens an unprivileged ICMP datagram socket, or failing that a raw one.
func listenICMP(v6 bool) (icmpConn, error) {
	family, proto, raw := syscall.AF_INET, syscall.IPPROTO_ICMP, "ip4:icmp"
	if v6 {
		family, proto, raw = syscall.AF_INET6, syscall.IPPROTO_ICMPV6, "ip6:ipv6-icmp"
	}
	fd, err := syscall.Socket(family, syscall.SOCK_DGRAM, proto)
	if err == nil {
		syscall.CloseOnExec(fd)
		f := os.NewFile(uintptr(fd), "icmp")
		c, ferr := net.FilePacketConn(f)
		_ = f.Close()
		if ferr == nil {
			return icmpConn{PacketConn: c, dgram: true}, nil
		}
		err = ferr
	}
	c, rerr := (&net.ListenConfig{}).ListenPacket(context.Background(), raw, "")
	if rerr == nil {
		return icmpConn{PacketConn: c}, nil
	}
	return icmpConn{}, fmt.Errorf("%w: neither an unprivileged ICMP socket (%v; on Linux, sysctl net.ipv4.ping_group_range) "+
		"nor a raw one (%v; root or CAP_NET_RAW) could be opened", errPingUnavailable, err, rerr)
}
