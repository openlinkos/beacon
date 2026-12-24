package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

// ---- docker

// Docker: whether a container runs, asked of the Docker Engine's API with one
// GET /containers/{name}/json. The target names the container. The Engine is the probe's own unless the
// module names one (DockerModule, protocol 7): which Engine the probe asks of its own, a Unix socket or
// a TCP address such as a socket proxy's, is its operator's choice (beacon-probe -docker-host), never
// the centre's; a module names only an Engine on TCP, a Docker host of Beacon's catalogue, perhaps over
// TLS with a client certificate from the secrets directory. The probe only reads: it sends no other
// request. Up when the container is running (not paused or restarting) and, when it has a health
// check, healthy. Failures: not_found (no such container), not_running (its state in the detail and in
// probe_docker_container_state), unhealthy (starting or unhealthy), dns, connect and timeout (no Engine
// at the address), tls (the Engine's certificate, or the probe's, refused), config (the probe may not
// open the socket, the address is wrong, or the TLS files are missing), auth (the Engine or a proxy
// refused the request), http_status and protocol for other answers.

// DefaultDockerHost is the Docker Engine a probe asks unless its operator names another.
const DefaultDockerHost = "unix:///var/run/docker.sock"

// maxDockerAnswer bounds the container's description the probe reads.
const maxDockerAnswer = 1 << 20

// ValidContainer reports whether s may name a container, as the Engine allows names and ids: a letter
// or digit, then letters, digits, dots, dashes and underscores, at most 255 in all (after an optional
// slash). Checked by hand: a regular expression with such a bound costs the probe memory to compile.
func ValidContainer(s string) bool {
	s = strings.TrimPrefix(s, "/")
	if s == "" || len(s) > 255 || !isAlnum(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !isAlnum(c) && c != '_' && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// DockerEndpoint reads the address of a Docker Engine as an operator gives it: unix:///path (or the
// path alone) for its Unix socket; tcp://host:port or http://host:port for one that listens on TCP
// without TLS, such as a socket proxy on the same host. An Engine behind TLS with client certificates
// is not supported.
func DockerEndpoint(host string) (network, addr string, err error) {
	if filepath.IsAbs(host) || strings.HasPrefix(host, "/") {
		return "unix", host, nil
	}
	u, err := url.Parse(host)
	if err != nil {
		return "", "", fmt.Errorf("docker host %q: %w", host, err)
	}
	switch u.Scheme {
	case "unix":
		if u.Path == "" || u.Host != "" {
			return "", "", fmt.Errorf("docker host %q: unix:///path/to/docker.sock", host)
		}
		return "unix", u.Path, nil
	case "tcp", "http":
		if _, port, err := net.SplitHostPort(u.Host); err != nil || port == "" || u.Path != "" && u.Path != "/" {
			return "", "", fmt.Errorf("docker host %q: tcp://host:port", host)
		}
		return "tcp", u.Host, nil
	}
	return "", "", fmt.Errorf("docker host %q: unix:///path/to/docker.sock or tcp://host:port (TLS is not supported; use a socket proxy)", host)
}

// dockerContainer is what the probe reads of a container's description.
type dockerContainer struct {
	State *struct {
		Status     string
		Running    bool
		Paused     bool
		Restarting bool
		ExitCode   int
		Health     *struct{ Status string }
	}
}

func (p *Prober) docker(ctx context.Context, m DockerModule, target string) Result {
	if !ValidContainer(target) {
		return fail(ReasonConfig, fmt.Errorf("%q is not a container's name or id", target))
	}
	tr, base, err := p.dockerEngine(m)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	defer tr.CloseIdleConnections()
	req, err := p.request(ctx, http.MethodGet, base+"/containers/"+url.PathEscape(strings.TrimPrefix(target, "/"))+"/json", nil)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	resp, err := (&http.Client{Transport: tr}).Do(req) //nolint:bodyclose // drain closes the body
	if err != nil {
		return fail(classify(ctx, err), err)
	}
	body := drain(resp.Body, maxDockerAnswer+1)
	r := dockerAnswer(resp.StatusCode, resp.Status, body, target)
	if v, ok := certExpiry(resp.TLS); ok { // an Engine behind TLS: its certificate expires too
		r.Samples = append(r.Samples, Sample{Name: "probe_ssl_earliest_cert_expiry", Value: v})
	}
	return r
}

// dockerEngine is the transport to the Engine the module names, or else to the probe's own, and the
// base of its API's URLs. Its error is the module's or the operator's (reason config).
func (p *Prober) dockerEngine(m DockerModule) (*http.Transport, string, error) {
	if m.Host != "" { // a Docker host of the catalogue, on TCP: dialled as any target is, perhaps over TLS
		network, addr, err := DockerEndpoint(m.Host)
		if err != nil || network != "tcp" {
			return nil, "", fmt.Errorf("docker.host %q: tcp://host:port", m.Host)
		}
		dial := p.dial(m.IPConfig)
		tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dial(ctx, network, addr)
			if se := (*stepError)(nil); errors.As(err, &se) && se.reason == ReasonConnect {
				return nil, &stepError{ReasonConnect, fmt.Errorf("no Docker Engine at %s: %w", m.Host, se.err)}
			}
			return c, err
		}}
		if !m.TLS {
			return tr, "http://" + addr, nil
		}
		files, err := p.readTLSFiles("docker.tls_config", m.TLSConfig)
		if err != nil {
			return nil, "", err
		}
		tr.TLSClientConfig = p.targetTLS(m.TLSConfig, files)
		return newCertTransport(tr).Transport, "https://" + addr, nil // over HTTP/1.1, whose errors are the connection's own
	}
	host := p.DockerHost
	if host == "" {
		host = DefaultDockerHost
	}
	network, addr, err := DockerEndpoint(host)
	if err != nil {
		return nil, "", err
	}
	base := "http://" + addr
	if network == "unix" {
		base = "http://docker"
	}
	return &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		c, err := d.DialContext(ctx, network, addr)
		switch {
		case err == nil:
			return c, nil
		case ctx.Err() != nil:
			return nil, &stepError{ReasonTimeout, err}
		case errors.Is(err, fs.ErrPermission):
			return nil, &stepError{ReasonConfig, fmt.Errorf("the probe may not open the Docker socket %s: %w", addr, err)}
		}
		return nil, &stepError{ReasonConnect, fmt.Errorf("no Docker Engine at %s: %w", host, err)}
	}}, base, nil
}

// dockerAnswer judges the Engine's answer about the container.
func dockerAnswer(code int, status string, body []byte, target string) Result {
	switch code {
	case http.StatusOK:
	case http.StatusNotFound:
		return fail(ReasonNotFound, fmt.Errorf("no container %s: %s", target, dockerMessage(body)))
	case http.StatusUnauthorized, http.StatusForbidden:
		return fail(ReasonAuth, fmt.Errorf("the Docker Engine refused to describe %s (%s): %s", target, status, dockerMessage(body)))
	default:
		return fail(ReasonHTTPStatus, fmt.Errorf("the Docker Engine answered %s: %s", status, dockerMessage(body)))
	}
	if len(body) > maxDockerAnswer {
		return fail(ReasonProtocol, fmt.Errorf("a description of the container longer than %d bytes", maxDockerAnswer))
	}
	var c dockerContainer
	if err := json.Unmarshal(body, &c); err != nil {
		return fail(ReasonProtocol, fmt.Errorf("not a container's description: %w", err))
	}
	if c.State == nil {
		return fail(ReasonProtocol, errors.New("a container's description without its state"))
	}
	s := c.State
	state := s.Status
	if state == "" { // an Engine older than API 1.21 says only whether it runs
		state = "exited"
		if s.Running {
			state = "running"
		}
	}
	var r Result
	r.Samples = append(r.Samples, Sample{Name: "probe_docker_container_state", Labels: `state="` + labelWord(state) + `"`, Value: 1})
	if !s.Running || s.Paused || s.Restarting || state != "running" {
		r.Reason, r.Detail = ReasonNotRunning, "the container is "+state
		if state == "exited" || state == "dead" {
			r.Detail += " (exit code " + strconv.Itoa(s.ExitCode) + ")"
		}
		return r
	}
	if h := s.Health; h != nil && h.Status != "" && h.Status != "none" && h.Status != "healthy" {
		r.Reason, r.Detail = ReasonUnhealthy, "the container's health check says "+h.Status
		return r
	}
	r.Success = true
	return r
}

// dockerMessage is the message of the Engine's error answer, or its start.
func dockerMessage(body []byte) string {
	var e struct{ Message string }
	if json.Unmarshal(body, &e) == nil && e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("%.200q", body)
}

// labelWord is s as a label value when it is a lower-case word, as the Engine's states are; unknown
// otherwise, so that an Engine cannot put anything in a label.
func labelWord(s string) string {
	if s == "" || len(s) > 32 || strings.ContainsFunc(s, func(r rune) bool { return r < 'a' || r > 'z' }) {
		return "unknown"
	}
	return s
}
