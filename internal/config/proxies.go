package config

import (
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path"
	"slices"
	"strings"
)

// ContainerNetworks, among trusted_proxies, stands for the networks of Beacon's own container, whatever
// addresses they were given: the containers beside it, such as a proxy of the same compose project, and
// the network's gateway, which is where a connection to a port published on the host's loopback interface
// comes from, a proxy on the host among them.
//
// It is no more than that. A client that reaches a port published to the whole network keeps its own
// address there with Docker Engine on Linux, and is not trusted. Docker Desktop and rootless engines give
// every connection the gateway's, so that such a client could claim any address: publish the port on the
// loopback interface, as deploy/compose.yaml does. Outside a container, and on a network that is not the
// container's but the host's or the LAN's (network_mode: host, macvlan), the word trusts nobody.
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
		addrs, err := l.Addrs()
		if err != nil || !bridged(os.DirFS("/sys/class/net"), l.Name) {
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

// InContainer reports whether Beacon runs in a container, whose own addresses machines elsewhere never see.
func InContainer() bool { return inContainer() }

func inContainer() bool {
	return slices.ContainsFunc([]string{"/.dockerenv", "/run/.containerenv"}, func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	})
}

// bridged reports whether an interface is one end of a pair whose other end is on a bridge of the host, as
// a container's is on a network of its own. The host's own card is its own link; an interface on the LAN
// itself (macvlan, ipvlan) names its kind.
func bridged(sys fs.FS, name string) bool {
	read := func(file string) string {
		b, err := fs.ReadFile(sys, path.Join(name, file))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	own, peer := read("ifindex"), read("iflink")
	return own != "" && peer != "" && own != peer && !strings.Contains(read("uevent"), "DEVTYPE=")
}
