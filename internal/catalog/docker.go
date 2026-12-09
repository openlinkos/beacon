package catalog

import (
	"strings"
	"unicode"

	"github.com/openlinkos/beacon/internal/probe"
)

// DockerHost is a Docker Engine that docker monitors may name, asked over TCP by the probe locations
// that check them: Address is tcp://host:port. With TLS the probes speak TLS to it, as docker
// --tlsverify does: CAFile is the CA its certificate must chain to (the probes' own roots without
// one), ServerName the name the certificate must carry (the address's host without one), and CertFile
// and KeyFile the client certificate and key the probes present. The three are files in each probe's
// secrets directory, named without a path (package probe, secrets.go), so that no key leaves the probes'
// machines and none is in Beacon's configuration. IgnoreTLS does not check the Engine's certificate.
//
// A docker monitor that names no Docker host asks the Engine on each location's own host, its socket or
// a socket proxy, as that probe's operator gave it (beacon-probe -docker-host): a Docker host is never a
// Unix socket, so that whoever changes the configuration cannot have a probe open a socket on its host.
type DockerHost struct {
	Name       string `yaml:"name" json:"name"`
	Address    string `yaml:"address" json:"address"`
	TLS        bool   `yaml:"tls,omitempty" json:"tls,omitempty"`
	IgnoreTLS  bool   `yaml:"ignore_tls,omitempty" json:"ignore_tls,omitempty"`
	CAFile     string `yaml:"ca_file,omitempty" json:"ca_file,omitempty"`
	CertFile   string `yaml:"cert_file,omitempty" json:"cert_file,omitempty"`
	KeyFile    string `yaml:"key_file,omitempty" json:"key_file,omitempty"`
	ServerName string `yaml:"server_name,omitempty" json:"server_name,omitempty"`
}

// Module is what a probe needs to ask the host's Engine: the docker module's part the host gives (the
// monitor gives the address family).
func (h DockerHost) Module() probe.DockerModule {
	d := probe.DockerModule{Host: h.Address, TLS: h.TLS}
	if h.TLS && (h.IgnoreTLS || h.CAFile != "" || h.CertFile != "" || h.KeyFile != "" || h.ServerName != "") {
		d.TLSConfig = &probe.TLSConfig{InsecureSkipVerify: h.IgnoreTLS, CAFile: h.CAFile, CertFile: h.CertFile, KeyFile: h.KeyFile,
			ServerName: h.ServerName}
	}
	return d
}

// DockerHost returns the Docker host called name.
func (c *Catalog) DockerHost(name string) (DockerHost, bool) {
	for _, h := range c.DockerHosts {
		if h.Name == name {
			return h, true
		}
	}
	return DockerHost{}, false
}

// validateDockerHosts checks each Docker host as a probe would check the module it gives, in the words
// of the catalogue's fields.
func (c *Catalog) validateDockerHosts(bad func(string, ...any), seen map[string]bool) {
	for _, h := range c.DockerHosts {
		if !idRe.MatchString(h.Name) {
			bad("docker host %q: the name must be lower case letters, digits and dashes", h.Name)
		}
		if seen["d:"+h.Name] {
			bad("docker host %q is listed twice", h.Name)
		}
		seen["d:"+h.Name] = true
		if network, _, err := probe.DockerEndpoint(h.Address); err != nil || network != "tcp" || !strings.HasPrefix(h.Address, "tcp://") ||
			strings.ContainsFunc(h.Address, unicode.IsSpace) {
			bad("docker host %q: the address is tcp://host:port, such as tcp://docker.example.com:2376; a monitor that names no Docker host "+
				"asks the Engine on each location's own host instead", h.Name)
			continue
		}
		if !h.TLS && (h.IgnoreTLS || h.CAFile != "" || h.CertFile != "" || h.KeyFile != "" || h.ServerName != "") {
			bad("docker host %q: ca_file, cert_file, key_file, server_name and ignore_tls go with tls", h.Name)
			continue
		}
		for _, f := range [][2]string{{"ca_file", h.CAFile}, {"cert_file", h.CertFile}, {"key_file", h.KeyFile}} {
			if err := probe.SecretName(f[0], f[1]); err != nil {
				bad("docker host %q: %v", h.Name, err)
			}
		}
		if h.IgnoreTLS && h.CAFile != "" {
			bad("docker host %q: ignore_tls checks no certificate, so it takes no ca_file", h.Name)
		}
		m := probe.Module{Prober: "docker", Docker: h.Module()}
		if err := m.Check(); err != nil {
			bad("docker host %q: %v", h.Name, err)
		}
	}
}
