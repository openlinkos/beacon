package config

import (
	"net"
	"net/netip"
	"os"
	"slices"
)

// ContainerNetworks, among trusted_proxies, stands for the networks of Beacon's own container, whatever
// addresses they were given: the containers beside it, such as a proxy of the same compose project, and
// the network's gateway, which is where a connection to a port published on the host's loopback interface
// comes from, a proxy on the host among them.
//
// It is no more than that. A client that reaches a port published to the whole network keeps its own
// address there with Docker Engine on Linux, and is not trusted. Docker Desktop and rootless engines give
// every connection the gateway's, so that such a client could claim any address: publish the port on the
// loopback interface, as deploy/compose.yaml does. Outside a container, or in one that shares the host's
// network, the word trusts nobody, as those networks are other people's.
const ContainerNetworks = "docker"

// containerNetworks are the private networks this container is attached to; none outside a container.
var containerNetworks = func() []netip.Prefix {
	if !inContainer() {
		return nil
	}
	links, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, l := range links {
		if l.Name == "docker0" || l.Name == "podman0" {
			return nil // the host's own interfaces: it runs with the host's network
		}
		addrs, err := l.Addrs()
		if err != nil || l.Flags&net.FlagLoopback != 0 {
			continue
		}
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err == nil && p.Addr().IsPrivate() {
				out = append(out, p.Masked())
			}
		}
	}
	return out
}

func inContainer() bool {
	return slices.ContainsFunc([]string{"/.dockerenv", "/run/.containerenv"}, func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	})
}
