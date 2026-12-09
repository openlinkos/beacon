package monitor

import (
	"fmt"
	"strings"

	"github.com/openlinkos/beacon/internal/probe"
)

// Docker is where a docker monitor asks about its container: Host names a Docker host of the catalogue
// (catalog.DockerHost), an Engine on TCP that every location checking the monitor asks, over TLS with a
// client certificate when the host says so (the seventh probe protocol). Without one, each location asks
// the Engine on its own host, as its probe's operator gave it (beacon-probe -docker-host): the monitor
// then names those locations, and no region.
type Docker struct {
	Host string `json:"host,omitempty" yaml:"host,omitempty"`
}

// normalizeDocker drops a docker monitor's settings from a monitor of another type, and tidies them.
func (m *Monitor) normalizeDocker() {
	if m.Type != TypeDocker {
		m.Docker = nil
		return
	}
	// the container's name as the Engine shows it (/web) or as people say it (web)
	m.Target = strings.TrimPrefix(m.Target, "/")
	if d := m.Docker; d != nil {
		if d.Host = strings.TrimSpace(d.Host); d.Host == "" {
			m.Docker = nil
		}
	}
	if m.Docker == nil {
		m.IPVersion = "" // the probe's own Engine, on its socket or the operator's address
	}
}

// remoteDocker reports whether a docker monitor names a Docker host.
func (m *Monitor) remoteDocker() bool { return m.Docker != nil && m.Docker.Host != "" }

// checkDocker checks where a docker monitor asks: a Docker host the catalogue has, or the Engines of the
// locations it names.
func (m *Monitor) checkDocker(bad func(string, ...any), k Known) {
	if m.Type != TypeDocker {
		return
	}
	if !m.remoteDocker() {
		if len(m.Locations) == 0 || len(m.Regions) > 0 {
			bad("locations: name the probe locations whose hosts run the container, and no region: " +
				"each location asks its own host's Docker Engine (or name a Docker host in docker.host)")
		}
		return
	}
	if _, ok := k.DockerHosts[m.Docker.Host]; !ok && k.DockerHosts != nil {
		bad("docker.host %q is not a Docker host; add it to the Docker hosts first", m.Docker.Host)
	}
}

// dockerModule fills in a docker monitor's module: the Engine of the Docker host it names, if any.
func (m *Monitor) dockerModule(mod *probe.Module, ip probe.IPConfig, hosts map[string]probe.DockerModule) error {
	if !m.remoteDocker() {
		return nil // the target names the container, and each probe's operator the Engine
	}
	d, ok := hosts[m.Docker.Host]
	if !ok {
		return fmt.Errorf("docker.host %q is not a Docker host", m.Docker.Host)
	}
	if d.TLSConfig != nil {
		c := *d.TLSConfig
		d.TLSConfig = &c
	}
	d.IPConfig = ip
	mod.Docker = d
	return nil
}
