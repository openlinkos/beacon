// Package clientip extracts the client's real IP from a request.
//
// X-Forwarded-For is trusted only when it comes from a configured proxy, and the first untrusted
// address is taken scanning from right to left: the rightmost entry was added by the proxy nearest to
// us, while the leftmost can be anything the client chooses to write (for example private addresses
// added by a corporate network proxy). This matches Caddy's trusted_proxies_strict.
package clientip

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
)

// Resolver resolves client IP addresses and supports atomic updates to its trusted proxy prefixes.
type Resolver struct {
	trusted    atomic.Pointer[[]netip.Prefix]
	useXRealIP bool
}

// New creates a Resolver. When trusted is empty no proxy is trusted and the TCP source address is
// used directly.
func New(trusted []netip.Prefix, useXRealIP bool) *Resolver {
	r := &Resolver{useXRealIP: useXRealIP}
	r.SetTrusted(trusted)
	return r
}

// SetTrusted atomically replaces the trusted proxy ranges.
func (r *Resolver) SetTrusted(trusted []netip.Prefix) {
	cp := slices.Clone(trusted)
	r.trusted.Store(&cp)
}

func (r *Resolver) isTrusted(a netip.Addr) bool {
	if r == nil {
		return false
	}
	p := r.trusted.Load()
	if p == nil {
		return false
	}
	for _, pfx := range *p {
		if pfx.Contains(a) {
			return true
		}
	}
	return false
}

// Remote parses RemoteAddr (the TCP source address).
func Remote(req *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		host = req.RemoteAddr
	}
	return parse(host)
}

// parse strips the IPv6 zone and turns IPv4-mapped addresses back into IPv4. It returns the zero value
// when parsing fails.
func parse(s string) netip.Addr {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		// X-Forwarded-For occasionally carries a port or square brackets
		if ap, err2 := netip.ParseAddrPort(strings.TrimSpace(s)); err2 == nil {
			a = ap.Addr()
		} else {
			return netip.Addr{}
		}
	}
	return a.WithZone("").Unmap()
}

// ClientIP returns the client IP and the TCP source address.
func (r *Resolver) ClientIP(req *http.Request) (client, remote netip.Addr) {
	remote = Remote(req)
	if !remote.IsValid() || !r.isTrusted(remote) {
		return remote, remote
	}
	if r.useXRealIP {
		if a := parse(req.Header.Get("X-Real-IP")); a.IsValid() {
			return a, remote
		}
	}
	// Multiple X-Forwarded-For lines are joined in order, equivalent to one comma-separated line
	var hops []string
	for _, v := range req.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	client = remote
	for i := len(hops) - 1; i >= 0; i-- {
		a := parse(hops[i])
		if !a.IsValid() {
			// Malformed value: stop looking further left, as anything to the left is untrustworthy
			return client, remote
		}
		client = a
		if !r.isTrusted(a) {
			return client, remote
		}
	}
	// Every hop is a trusted proxy: use the leftmost one
	return client, remote
}
