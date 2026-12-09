package monitor

import (
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/probe"
)

// TestDockerHost: a docker monitor that names a Docker host is checked from any location and compiles
// to a module of the seventh protocol with the host's Engine; one that names none stays as it was.
func TestDockerHost(t *testing.T) {
	hosts := map[string]probe.DockerModule{"build": {Host: "tcp://docker-1.example.com:2376", TLS: true,
		TLSConfig: &probe.TLSConfig{CAFile: "docker-ca.pem", CertFile: "docker-cert.pem", KeyFile: "docker-key.pem"}}}
	k := Known{DockerHosts: hosts}
	m := Monitor{ID: "web", Type: TypeDocker, Target: "/web", Regions: []string{"overseas"}, IPVersion: "ip4", Docker: &Docker{Host: " build "}}
	m.Normalize()
	if err := m.Check(k); err != nil {
		t.Fatal(err)
	}
	if m.Target != "web" || m.IPVersion != "ip4" || m.Docker.Host != "build" {
		t.Errorf("normalised: %+v", m)
	}
	c, err := k.Compile([]Monitor{m})
	if err != nil {
		t.Fatal(err)
	}
	mod := c.Modules[ModuleName("web")]
	if mod.Protocol() != 7 || mod.Docker.Host != "tcp://docker-1.example.com:2376" || mod.Docker.PreferredIPProtocol != "ip4" ||
		mod.Docker.TLSConfig.CertFile != "docker-cert.pem" || len(c.Sets["overseas-monitors"]) != 1 {
		t.Errorf("compiled: %+v %+v", mod.Docker, c.Sets)
	}
	mod.Docker.TLSConfig.CAFile = "changed.pem"
	if hosts["build"].TLSConfig.CAFile != "docker-ca.pem" {
		t.Error("a module shares the host's TLS files")
	}
	if _, err := m.Module(); err == nil {
		t.Error("a module without the Docker hosts")
	}
	if err := m.Check(Known{DockerHosts: map[string]probe.DockerModule{}}); err == nil || !strings.Contains(err.Error(), `docker.host "build" is not a Docker host`) {
		t.Errorf("a Docker host that is not there: %v", err)
	}
	if c := m.Clone(); c.Docker == m.Docker {
		t.Error("a clone shares the Docker settings")
	}

	local := Monitor{ID: "local", Type: TypeDocker, Target: "web", Locations: []string{"edge-a"}, IPVersion: "ip4", Docker: &Docker{Host: "  "}}
	local.Normalize()
	if local.Docker != nil || local.IPVersion != "" {
		t.Errorf("no Docker host: %+v", local)
	}
	if err := local.Check(k); err != nil {
		t.Error(err)
	}
	if mod, err := local.Module(); err != nil || mod.Protocol() != 4 || mod.Docker != (probe.DockerModule{}) {
		t.Errorf("each location's own Engine: %+v %v", mod, err)
	}
	everywhere := Monitor{ID: "e", Type: TypeDocker, Target: "web", Interval: 60, Timeout: 20, Severity: "critical"}
	everywhere.Normalize()
	if err := everywhere.Check(k); err == nil || !strings.Contains(err.Error(), "locations: name the probe locations") {
		t.Errorf("each location's own Engine needs the locations: %v", err)
	}
	other := Monitor{ID: "o", Type: TypeTCP, Target: "example.com:443", Docker: &Docker{Host: "build"}}
	other.Normalize()
	if other.Docker != nil {
		t.Error("a tcp monitor keeps Docker settings")
	}
}
