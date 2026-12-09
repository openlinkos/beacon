package configdb

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/probe"
)

// TestDockerHosts: a Docker host in the catalogue, named by docker monitors, compiles into their modules
// for probes of the seventh protocol only; it is checked as a probe would check it, it cannot go while a
// monitor names it, and it is exported and imported with the catalogue.
func TestDockerHosts(t *testing.T) {
	e := imported(t)
	host := catalog.DockerHost{Address: "tcp://docker-1.example.com:2376", TLS: true, CAFile: "docker-ca.pem", CertFile: "docker-cert.pem",
		KeyFile: "docker-key.pem", ServerName: " Docker-1.Example.COM "}
	raw, _ := json.Marshal(host)
	if _, err := e.s.Put(ctx, api, "docker_hosts", "build", raw, "the build server"); err != nil {
		t.Fatal(err)
	}
	if got := e.bot.last(); !strings.Contains(got, "added Docker host build via API") {
		t.Errorf("the echo: %q", got)
	}
	v, err := e.s.Get("docker_hosts", "")
	if err != nil || len(v.DockerHosts) != 1 || v.DockerHosts[0].Name != "build" || v.DockerHosts[0].ServerName != "docker-1.example.com" {
		t.Fatalf("the list: %+v %v", v.DockerHosts, err)
	}

	web := monitor.Monitor{ID: "web", Type: monitor.TypeDocker, Target: "web", IPVersion: "ip6", Docker: &monitor.Docker{Host: "build"}}
	saved, _, err := e.s.SaveMonitor(ctx, api, web, "", 0)
	if err != nil {
		t.Fatalf("a docker monitor on a Docker host needs no locations: %v", err)
	}
	if saved.IPVersion != "ip6" || saved.Docker == nil || saved.Docker.Host != "build" {
		t.Errorf("saved: %+v", saved)
	}
	module := monitor.ModuleName("web")
	if e.s.ModuleProtocol(module) != 7 || strings.Contains(string(e.s.ModulesFor(6)), module) || !strings.Contains(string(e.s.ModulesFor(7)), module) {
		t.Errorf("a docker monitor on a Docker host needs protocol 7")
	}
	ms, err := probe.ParseModules(e.s.ModulesFor(7))
	if err != nil {
		t.Fatal(err)
	}
	d := ms.Modules[module].Docker
	if d.Host != "tcp://docker-1.example.com:2376" || !d.TLS || d.TLSConfig == nil || d.TLSConfig.CAFile != "docker-ca.pem" ||
		d.TLSConfig.KeyFile != "docker-key.pem" || d.TLSConfig.ServerName != "docker-1.example.com" || d.PreferredIPProtocol != "ip6" {
		t.Errorf("the module: %+v %+v", d, d.TLSConfig)
	}
	if _, err := probe.ParseModules(e.s.ModulesFor(6)); err != nil {
		t.Errorf("a probe of protocol 6 reads its modules: %v", err)
	}
	local := monitor.Monitor{ID: "local", Type: monitor.TypeDocker, Target: "web", Locations: []string{"edge-a-us1"}}
	if _, _, err := e.s.SaveMonitor(ctx, api, local, "", 0); err != nil || e.s.ModuleProtocol(monitor.ModuleName("local")) != 4 {
		t.Errorf("a docker monitor on each location's own host stays of protocol 4: %v", err)
	}

	// what is refused, and why
	for what, c := range map[string]struct {
		key  string
		host catalog.DockerHost
		want string
	}{
		"a socket":            {"sock", catalog.DockerHost{Address: "unix:///var/run/docker.sock"}, "tcp://host:port"},
		"no port":             {"np", catalog.DockerHost{Address: "tcp://docker.example.com"}, "tcp://host:port"},
		"a path for a file":   {"p", catalog.DockerHost{Address: "tcp://docker.example.com:2376", TLS: true, CAFile: "/etc/docker/ca.pem"}, "ca_file"},
		"files without TLS":   {"f", catalog.DockerHost{Address: "tcp://docker.example.com:2376", CertFile: "c.pem", KeyFile: "k.pem"}, "go with tls"},
		"a certificate alone": {"c", catalog.DockerHost{Address: "tcp://docker.example.com:2376", TLS: true, CertFile: "c.pem"}, "go together"},
		"a bad name":          {"Build_1", catalog.DockerHost{Address: "tcp://docker.example.com:2376"}, "lower case"},
	} {
		raw, _ := json.Marshal(c.host)
		if _, err := e.s.Put(ctx, api, KindDocker, c.key, raw, ""); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := e.s.Put(ctx, api, KindDocker, "x", json.RawMessage(`{"address": "tcp://d.example.com:2375", "password": "x"}`), ""); !errors.Is(err, ErrBadInput) {
		t.Errorf("an unknown field: %v", err)
	}
	ghost := web
	ghost.ID, ghost.Docker = "ghost", &monitor.Docker{Host: "nowhere"}
	if _, _, err := e.s.SaveMonitor(ctx, api, ghost, "", 0); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), `docker.host "nowhere"`) {
		t.Errorf("a monitor naming no Docker host: %v", err)
	}
	if _, err := e.s.Delete(ctx, api, KindDocker, "build", ""); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "monitor web") {
		t.Errorf("removing a Docker host a monitor names: %v", err)
	}

	// export and import: the host comes back as it was, and nothing changes
	files, _, err := e.s.Export()
	if err != nil || !strings.Contains(files["catalog/docker_hosts.yaml"], "address: tcp://docker-1.example.com:2376") {
		t.Fatalf("the export: %v %q", err, files["catalog/docker_hosts.yaml"])
	}
	ch, err := e.s.Import(ctx, api, files, "", true)
	if err != nil || len(ch.Items) != 0 {
		t.Errorf("importing the export changes nothing: %v %+v", err, ch.Items)
	}

	// once no monitor names it, it can go
	if _, err := e.s.Delete(ctx, api, KindMonitor, "web", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Delete(ctx, api, KindDocker, "build", ""); err != nil {
		t.Errorf("removing a Docker host no monitor names: %v", err)
	}
}
