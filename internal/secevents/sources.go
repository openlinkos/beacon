package secevents

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"
)

// How Beacon knows its own logins to a machine, which UnexpectedLogin must leave out.
//
// A machine's sshd says of a login the address it came from, and Beacon's come from different ones:
//
//   - a machine Beacon dials sees the address Beacon's host leaves by. That is ssh.source_addresses where the
//     owner set it (the setting that also binds Beacon's certificates to its addresses). Where it is not set,
//     it is taken to be the address Beacon's SSH port is reached at (ssh.public_address, resolved): true of a
//     host with one address, and the owner sets ssh.source_addresses where it is not. Besides, the local
//     address of each connection Beacon made to the machine counts, where Beacon does not run in a container
//     and no address translation stands between the two (Dialled);
//   - a machine behind NAT connects out, and Beacon signs in through that connection to the machine's own
//     sshd: the login comes from the loopback interface. On such a machine every loopback login is Beacon's,
//     for all that sshd says;
//   - a machine behind a gateway sees the gateway. Its address there is taken to be the one Beacon reaches the
//     gateway at, which holds when both stand in one network; where the gateway has another address inside,
//     the owner adds it to security.trusted_sources, and the alert's text says so.
//
// The address is what sshd logs for every login alike. What tells Beacon's logins apart for certain is the
// authority that signed the certificate, which sshd logs too: an event that names it (targets.Event.CertCA)
// and names Beacon's is Beacon's own, from whatever address. The collector does not send it today.
//
// When none of this says that a login is Beacon's, the alert fires, with the source and the user in its text
// and the setting to change: one alert for a machine, which ends when the address is added.

// The hints an UnexpectedLogin alert carries for its text.
const (
	hintGateway = "gateway" // the machine is behind a gateway
	hintUnknown = "unknown" // Beacon knows no address of its own towards machines
)

// origin is where Beacon's own logins to one machine come from, as far as Beacon knows.
type origin struct {
	from     []netip.Prefix
	loopback bool     // the machine connects out: Beacon signs in from the machine itself
	gateway  string   // the machine is behind this gateway
	cas      []string // the fingerprints of Beacon's certificate authority
}

func (o origin) own(a netip.Addr, ca string) bool {
	if ca != "" && slices.Contains(o.cas, ca) {
		return true
	}
	if !a.IsValid() {
		return false
	}
	return o.loopback && a.IsLoopback() || slices.ContainsFunc(o.from, func(p netip.Prefix) bool { return p.Contains(a) })
}

func (o origin) hint() string {
	switch {
	case o.gateway != "":
		return hintGateway
	case len(o.from) == 0 && !o.loopback:
		return hintUnknown
	}
	return ""
}

// originOf is the origin of Beacon's logins to the machine called name. It may look a host name up, so it is
// not called with the state's lock held.
func (s *Service) originOf(name string, set Settings) origin {
	var o origin
	if s.d.OwnCAs != nil {
		o.cas = s.d.OwnCAs()
	}
	for _, a := range set.SourceAddresses {
		if p, err := netip.ParsePrefix(a); err == nil {
			o.from = append(o.from, p.Masked())
		}
	}
	if len(o.from) == 0 {
		o.from = s.addressesOf(set.SSHPublicAddress)
	}
	m, ok := s.d.Store.Machine(name)
	if !ok {
		return o
	}
	switch {
	case m.Connector():
		o.loopback = true
	case m.Gateway != "":
		o.gateway = m.Gateway
		if gw, ok := s.d.Store.Machine(m.Gateway); ok && !gw.Connector() {
			o.from = append(o.from, s.addressesOf(gw.Address)...)
		}
	default:
		s.names.Lock()
		for a := range s.names.dialled[m.Address] {
			o.from = append(o.from, netip.PrefixFrom(a, a.BitLen()))
		}
		s.names.Unlock()
	}
	return o
}

const (
	resolveEvery = 10 * time.Minute
	resolveWait  = 2 * time.Second
	maxNames     = 2000 // host names remembered
	maxDialled   = 8    // local addresses remembered of one machine
)

type resolved struct {
	addrs []netip.Prefix
	at    time.Time
}

// addressesOf are the addresses of host:port: the address itself, or what the name resolves to, looked up at
// most every resolveEvery and kept when a lookup fails.
func (s *Service) addressesOf(hostport string) []netip.Prefix {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	if host == "" {
		return nil
	}
	if a, ok := address(host); ok {
		return []netip.Prefix{netip.PrefixFrom(a, a.BitLen())}
	}
	now := s.now()
	s.names.Lock()
	had, ok := s.names.resolved[host]
	s.names.Unlock()
	if ok && now.Sub(had.at) < resolveEvery {
		return had.addrs
	}
	ctx, cancel := context.WithTimeout(context.Background(), resolveWait)
	defer cancel()
	got, err := s.d.Resolve(ctx, host)
	next := resolved{at: now, addrs: had.addrs}
	if err == nil {
		next.addrs = nil
		for _, a := range got {
			a = a.Unmap().WithZone("")
			next.addrs = append(next.addrs, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	s.names.Lock()
	if len(s.names.resolved) >= maxNames {
		clear(s.names.resolved)
	}
	s.names.resolved[host] = next
	s.names.Unlock()
	return next.addrs
}

// Dialled takes that Beacon connected to a machine's address (host:port, as the machine is registered) from a
// local address. It is what the machine sees of Beacon when nothing translates addresses between them: the
// local address is a public one, or both are private. Whoever wires it leaves it out where Beacon runs in a
// container, whose own addresses no machine elsewhere sees.
func (s *Service) Dialled(remote string, local net.Addr) {
	tcp, ok := local.(*net.TCPAddr)
	if !ok {
		return
	}
	from, ok := netip.AddrFromSlice(tcp.IP)
	host, _, err := net.SplitHostPort(remote)
	if !ok || err != nil {
		return
	}
	from = from.Unmap().WithZone("")
	if from.IsLoopback() || from.IsUnspecified() {
		return
	}
	if from.IsPrivate() || from.IsLinkLocalUnicast() {
		// a private address reaches a public one only through a translation
		if to, ok := address(host); !ok || !to.IsPrivate() && !to.IsLinkLocalUnicast() {
			return
		}
	}
	s.names.Lock()
	defer s.names.Unlock()
	of := s.names.dialled[remote]
	if of == nil {
		if len(s.names.dialled) >= maxNames {
			clear(s.names.dialled)
		}
		of = map[netip.Addr]bool{}
		s.names.dialled[remote] = of
	}
	if len(of) < maxDialled {
		of[from] = true
	}
}

type names struct {
	sync.Mutex
	resolved map[string]resolved
	dialled  map[string]map[netip.Addr]bool
}
