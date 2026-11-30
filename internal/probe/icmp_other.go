//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package probe

// listenICMP is not available on this system.
func listenICMP(bool) (icmpConn, error) { return icmpConn{}, errPingUnavailable }
