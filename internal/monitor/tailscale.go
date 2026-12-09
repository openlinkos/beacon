package monitor

import (
	"strings"

	"github.com/openlinkos/beacon/internal/probe"
)

// TypeTailscale pings a node of the tailnet through the Tailscale on each location's host, as tailscale
// ping does (the seventh probe protocol): up on a pong, with its latency as the response time and
// whether the path was direct or relayed through DERP. It has no settings of its own: the target names
// the node, and each probe's host its Tailscale.
const TypeTailscale = "tailscale"

// normalizeTailscale tidies a tailscale monitor: its target as Tailscale writes names, and no address
// family, which tailscaled chooses.
func (m *Monitor) normalizeTailscale() {
	if m.Type != TypeTailscale {
		return
	}
	m.Target = strings.TrimSuffix(strings.ToLower(m.Target), ".")
	m.IPVersion = ""
}

// checkTailscale checks a tailscale monitor's node, and that it names where it is checked from: a
// location whose host is not in the tailnet fails every check.
func (m *Monitor) checkTailscale(bad func(string, ...any)) {
	if m.Type != TypeTailscale {
		return
	}
	if !probe.ValidTailnetName(m.Target) {
		bad("target: the node's Tailscale address, MagicDNS name or host name, such as nas or 100.101.102.103")
	}
	if len(m.Locations) == 0 && len(m.Regions) == 0 {
		bad("locations: name the probe locations, or the regions, whose hosts are in the tailnet; " +
			"a probe without Tailscale fails the check with the reason tailscale")
	}
}
