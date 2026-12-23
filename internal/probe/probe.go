package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/exercise"
	"github.com/openlinkos/beacon/internal/mongowire"
	"github.com/openlinkos/beacon/internal/resp"
	"github.com/openlinkos/beacon/internal/scram"
	"github.com/openlinkos/beacon/internal/tds"
)

// Failure reasons, the reason label of probe_failure_info.
const (
	ReasonDNS        = "dns"            // the name did not resolve
	ReasonConnect    = "connect"        // the connection was refused or reset
	ReasonTimeout    = "timeout"        // no answer in time
	ReasonTLS        = "tls"            // the TLS handshake or the certificate failed
	ReasonNotSSL     = "not_ssl"        // plain HTTP where HTTPS was required
	ReasonHTTPStatus = "http_status"    // an unexpected status code
	ReasonBody       = "body"           // the body did not match
	ReasonBanner     = "banner"         // a server did not say what was expected (a TCP line, an error, another value)
	ReasonProtocol   = "protocol"       // an answer of the wrong kind (content type, JSON, not the service's protocol)
	ReasonAuth       = "auth"           // the credentials were refused, or a registry token could not be obtained
	ReasonManifest   = "manifest"       // the registry has no such manifest
	ReasonConfig     = "config"         // the module or target is wrong
	ReasonKeyword    = "keyword"        // a keyword that must be absent is in the body
	ReasonJSON       = "json_query"     // the JSON query did not hold
	ReasonNoReply    = "no_reply"       // no echo reply to a ping
	ReasonDNSAnswer  = "dns_answer"     // the name resolved, but not to what was expected
	ReasonRedirects  = "redirects"      // more redirects than allowed
	ReasonNotServing = "not_serving"    // a gRPC health service answered, but not SERVING
	ReasonNotFound   = "not_found"      // the Docker Engine has no such container
	ReasonNotRunning = "not_running"    // the container is not running (exited, paused, restarting, …)
	ReasonUnhealthy  = "unhealthy"      // the container runs, but its health check does not say healthy
	ReasonProxy      = "proxy"          // the proxy could not be reached, or refused the probe
	ReasonOAuth2     = "oauth2"         // the OAuth 2 token endpoint gave no token
	ReasonAlarm      = "alarm"          // a RabbitMQ node has a resource alarm (memory, disk) in effect
	ReasonTopic      = "topic"          // a Kafka topic is missing, has a partition without a leader, or refused a record
	ReasonNoSuch     = "no_such_object" // an SNMP agent has no such OID
	ReasonValue      = "value"          // an SNMP value did not meet the condition
	ReasonBrowser    = "browser"        // the probe has no browser, or cannot reach or drive the one it was given
	ReasonTailscale  = "tailscale"      // the probe's host has no Tailscale, it is not running, or it refused the probe
)

// Reasons lists every failure reason, for the console's filters and the documentation: a gRPC
// server's status other than OK is one of its own (GRPCReason).
var Reasons = append([]string{ReasonDNS, ReasonConnect, ReasonTimeout, ReasonTLS, ReasonNotSSL, ReasonHTTPStatus, ReasonBody,
	ReasonBanner, ReasonProtocol, ReasonAuth, ReasonManifest, ReasonConfig, ReasonKeyword, ReasonJSON, ReasonNoReply,
	ReasonDNSAnswer, ReasonRedirects, ReasonNotServing, ReasonNotFound, ReasonNotRunning, ReasonUnhealthy, ReasonProxy, ReasonOAuth2,
	ReasonAlarm, ReasonTopic, ReasonNoSuch, ReasonValue, ReasonBrowser, ReasonTailscale},
	grpcReasons()...)

// Sample is one line of the result: name{labels} value. Type is gauge unless set (counter).
type Sample struct {
	Name, Help, Labels, Type string
	Value                    float64
}

// Result is what a probe found. Screenshot is a browser check's JPEG of the page, when it was asked
// for one (WithScreenshots).
type Result struct {
	Success         bool
	Reason          string // why it failed
	Detail          string // the error, for the log; never in metrics (it may hold anything a server said)
	Seen            string // what the check compared and did not take: a DNS answer, a value (evidence); as untrusted as Detail
	Duration        time.Duration
	Samples         []Sample
	ExerciseReceipt string `json:"-"`
	Screenshot      []byte `json:"-"`
}

// Prober runs probes. RootCAs is nil for the system's roots and Resolver nil for the system's resolver
// (tests set their own). SecretsDir is the one directory the files modules name (password_file) are read
// from (secrets.go); empty for DefaultSecretsDir. DockerHost is the Docker Engine the docker prober asks
// (docker.go) when a module names none on TCP, as the probe's operator configured it; empty for
// DefaultDockerHost. Browser is the DevTools address of the Chromium the browser prober drives
// (browser.go), as the operator configured it; empty for none. TailscaleSocket is tailscaled's local
// API socket the tailscale prober asks (tailscale.go), as the operator configured it; empty for the
// usual sockets, then the tailscale command. A Prober keeps the OAuth 2 tokens it gets between probes
// (oauth2.go) and the browser's turns, so one is meant to run them all; use it by pointer.
type Prober struct {
	RootCAs         *x509.CertPool
	Resolver        *net.Resolver
	UserAgent       string
	SecretsDir      string
	DockerHost      string
	Browser         string
	TailscaleSocket string

	tailscaleCLI string // the tailscale command, found when empty (tests set their own)
	tokens       tokens
	browserOnce  sync.Once
	browserSlots chan struct{}
}

// Run probes target with module m, within the module's timeout and ctx.
func (p *Prober) Run(ctx context.Context, m *Module, target string) Result {
	return p.run(ctx, m, target, "", time.Time{})
}

// RunExercise collects an optional receipt from the gateway-designated built-in drill target.
func (p *Prober) RunExercise(ctx context.Context, m *Module, target string, challenge *exercise.Challenge, at time.Time) Result {
	if challenge == nil || challenge.Target != target || at.IsZero() {
		return p.Run(ctx, m, target)
	}
	return p.run(ctx, m, target, challenge.Token, at)
}

func (p *Prober) run(ctx context.Context, m *Module, target, challenge string, at time.Time) Result {
	if m.Prober == "browser" { // the browser loads a few pages at a time; the wait for a turn is not the page's
		release, err := p.browserSlot(ctx)
		if err != nil {
			return Result{Reason: ReasonTimeout, Detail: "waiting for a turn at the browser: " + err.Error()}
		}
		defer release()
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(m.Timeout))
	defer cancel()
	start := time.Now()
	var r Result
	switch m.Prober {
	case "http":
		r = p.http(ctx, m.HTTP, target, challenge, at)
	case "tcp":
		r = p.tcp(ctx, m.TCP, target)
	case "icmp":
		r = p.icmp(ctx, m.ICMP, target)
	case "dns":
		r = p.dns(ctx, m.DNS, target)
	case "registry":
		r = p.registry(ctx, m.Registry, target)
	case "git":
		r = p.git(ctx, m.Git, target)
	case "rdap":
		r = p.rdap(ctx, m.RDAP, target)
	case "redis":
		r = p.redis(ctx, m.Redis, target)
	case "postgres":
		r = p.postgres(ctx, m.Postgres, target)
	case "mysql":
		r = p.mysql(ctx, m.MySQL, target)
	case "mongodb":
		r = p.mongodb(ctx, m.MongoDB, target)
	case "mqtt":
		r = p.mqtt(ctx, m.MQTT, target)
	case "smtp":
		r = p.smtp(ctx, m.SMTP, target)
	case "grpc":
		r = p.grpc(ctx, m.GRPC, target)
	case "docker":
		r = p.docker(ctx, m.Docker, target)
	case "rabbitmq":
		r = p.rabbitmq(ctx, m.RabbitMQ, target)
	case "kafka":
		r = p.kafka(ctx, m.Kafka, target)
	case "sqlserver":
		r = p.sqlserver(ctx, m.SQLServer, target)
	case "snmp":
		r = p.snmp(ctx, m.SNMP, target)
	case "radius":
		r = p.radius(ctx, m.RADIUS, target)
	case "game":
		r = p.game(ctx, m.Game, target)
	case "browser":
		r = p.browser(ctx, m.Browser, target)
	case "tailscale":
		r = p.tailscale(ctx, target)
	default:
		r = Result{Reason: ReasonConfig, Detail: "unknown prober " + m.Prober}
	}
	if r.Duration == 0 { // the browser's is the page's load time, the tailnet's ping its pong's, not the check's
		r.Duration = time.Since(start)
	}
	if !r.Success && r.Reason == "" {
		r.Reason = ReasonProtocol
	}
	return r
}

// stepError carries the reason of a failure through the standard library's error wrapping.
type stepError struct {
	reason string
	err    error
}

func (e *stepError) Error() string { return e.reason + ": " + e.err.Error() }
func (e *stepError) Unwrap() error { return e.err }

// classify turns an error from dialling or a request into a reason.
func classify(ctx context.Context, err error) string {
	var se *stepError
	var op *net.OpError
	var certErr *tls.CertificateVerificationError
	var recErr tls.RecordHeaderError
	var unknownAuth x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalid x509.CertificateInvalidError
	var alert tls.AlertError
	switch {
	case errors.As(err, &se):
		return se.reason
	case errors.Is(err, mongowire.ErrAuth), errors.Is(err, scram.ErrAuth):
		return ReasonAuth // refused credentials, or a server that could not prove it knows the password
	case errors.Is(err, tds.ErrProtocol), errors.Is(err, bson.ErrInvalid), errors.Is(err, resp.ErrProtocol), errors.Is(err, mongowire.ErrProtocol),
		errors.Is(err, scram.ErrProtocol):
		return ReasonProtocol // what answered does not speak the protocol a shared package reads
	case errors.Is(err, tds.ErrEncryption):
		return ReasonTLS
	case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || errors.Is(err, os.ErrDeadlineExceeded):
		return ReasonTimeout
	case errors.As(err, &op) && strings.HasPrefix(op.Op, "socks "):
		return socksReason(op.Err)
	case errors.As(err, &certErr), errors.As(err, &recErr), errors.As(err, &unknownAuth), errors.As(err, &hostErr),
		errors.As(err, &invalid), errors.As(err, &alert):
		return ReasonTLS
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return ReasonTimeout
	}
	if errors.Is(err, errTooManyRedirects) {
		return ReasonRedirects
	}
	if strings.Contains(err.Error(), "tls:") || strings.Contains(err.Error(), "x509:") {
		return ReasonTLS
	}
	return ReasonConnect
}

var errTooManyRedirects = errors.New("too many redirects")

// dial resolves host itself (to tell a DNS failure from a connection failure, and to keep to one
// address family) and connects.
func (p *Prober) dial(ip IPConfig) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, &stepError{ReasonConfig, err}
		}
		ips, err := p.resolve(ctx, ip, host)
		if err != nil {
			return nil, err
		}
		var d net.Dialer
		var last error
		for _, a := range ips {
			c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(a.String(), port))
			if err == nil {
				return c, nil
			}
			last = err
			if ctx.Err() != nil {
				break
			}
		}
		if ctx.Err() != nil {
			return nil, &stepError{ReasonTimeout, last}
		}
		return nil, &stepError{ReasonConnect, last}
	}
}

// resolve looks host up in the preferred address family, then (unless told not to) the other one; an
// address is itself. The error is a *stepError with the reason dns or timeout.
func (p *Prober) resolve(ctx context.Context, ip IPConfig, host string) ([]net.IP, error) {
	if a := net.ParseIP(host); a != nil {
		return []net.IP{a}, nil
	}
	res := p.Resolver
	if res == nil {
		res = net.DefaultResolver
	}
	first, second := "ip6", "ip4"
	if ip.PreferredIPProtocol == "ip4" {
		first, second = "ip4", "ip6"
	}
	fallback := ip.IPProtocolFallback == nil || *ip.IPProtocolFallback
	ips, err := res.LookupIP(ctx, first, host)
	if (err != nil || len(ips) == 0) && fallback {
		ips, err = res.LookupIP(ctx, second, host)
	}
	if err != nil || len(ips) == 0 {
		if ctx.Err() != nil {
			return nil, &stepError{ReasonTimeout, ctx.Err()}
		}
		if err == nil {
			err = errors.New("no address")
		}
		return nil, &stepError{ReasonDNS, err}
	}
	return ips, nil
}

// client is an HTTP client that connects through dial, verifies TLS against the prober's roots, and
// keeps no connection open between probes.
func (p *Prober) client(ip IPConfig, follow bool) *http.Client {
	return p.clientWith(ip, follow, 0, false)
}

// clientWith is client with at most maxRedirects redirects (0: 10) and, with insecure, no check of the
// server's certificate.
func (p *Prober) clientWith(ip IPConfig, follow bool, maxRedirects int, insecure bool) *http.Client {
	conf := &tls.Config{RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecure} //nolint:gosec // G402: only when the module asks for it
	return redirecting(p.transport(ip, conf, nil), follow, maxRedirects)
}

func (p *Prober) request(ctx context.Context, method, url string, headers map[string]string) (*http.Request, error) {
	return p.requestBody(ctx, method, url, headers, "")
}

func (p *Prober) requestBody(ctx context.Context, method, url string, headers map[string]string, body string) (*http.Request, error) {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, err
	}
	if p.UserAgent != "" {
		req.Header.Set("User-Agent", p.UserAgent)
	}
	for k, v := range headers {
		if strings.EqualFold(k, "Host") {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	return req, nil
}

func certExpiry(cs *tls.ConnectionState) (float64, bool) {
	if cs == nil || len(cs.PeerCertificates) == 0 {
		return 0, false
	}
	earliest := cs.PeerCertificates[0].NotAfter
	for _, c := range cs.PeerCertificates[1:] {
		if c.NotAfter.Before(earliest) {
			earliest = c.NotAfter
		}
	}
	return float64(earliest.Unix()), true
}

func fail(reason string, err error) Result {
	r := Result{Reason: reason}
	if err != nil {
		r.Detail = err.Error()
		r.evidence(err)
	}
	return r
}

// maxSeen is the most characters of what a check saw that it tells.
const maxSeen = 100

// clipSeen is s, cut to maxSeen characters.
func clipSeen(s string) string {
	n := 0
	for i := range s {
		if n++; n > maxSeen {
			return s[:i] + "…"
		}
	}
	return s
}

// seenError is a comparison that did not hold, with the value it was made with.
type seenError struct {
	seen string
	error
}

// evidence notes in r what err knows of what was seen: the value a comparison did not hold for, and the
// expiry of a certificate that was not taken, which may be why.
func (r *Result) evidence(err error) {
	var se *seenError
	if errors.As(err, &se) {
		r.Seen = clipSeen(se.seen)
	}
	var ce *tls.CertificateVerificationError
	if !errors.As(err, &ce) || slices.ContainsFunc(r.Samples, func(s Sample) bool { return s.Name == certExpirySample }) {
		return
	}
	if exp, ok := certExpiry(&tls.ConnectionState{PeerCertificates: ce.UnverifiedCertificates}); ok {
		r.Samples = append(r.Samples, Sample{Name: certExpirySample, Value: exp})
	}
}

const certExpirySample = "probe_ssl_earliest_cert_expiry"

// drain reads at most n bytes of a body and closes it.
func drain(rc io.ReadCloser, n int64) []byte {
	defer func() { _ = rc.Close() }()
	b, _ := io.ReadAll(io.LimitReader(rc, n))
	return b
}

// ---- Exposition

// help texts for the standard names.
var helps = map[string]string{
	"probe_success":                         "Whether the probe succeeded",
	"probe_duration_seconds":                "How long the probe took",
	"probe_http_status_code":                "The HTTP status code of the (last) response",
	"probe_ssl_earliest_cert_expiry":        "The earliest expiry of the certificates the server presented",
	"probe_failure_info":                    "Why the probe failed (1 for the reason)",
	"probe_domain_expiry_timestamp_seconds": "When the domain expires, from RDAP",
	"probe_grpc_status_code":                "The gRPC status code of the health check",
	"probe_grpc_healthcheck_response":       "What the gRPC health service answered (1 for its serving status)",
	"probe_docker_container_state":          "The container's state (1 for the one it is in)",
	"probe_game_players":                    "The players on the game server",
	"probe_game_max_players":                "The most players the game server takes",
	"probe_tailscale_latency_seconds":       "How long the tailnet node took to answer the ping",
	"probe_tailscale_direct":                "Whether the node answered directly (1) or through a relay, DERP or a peer relay (0)",
	"probe_snmp_value":                      "The value of the SNMP object, when it is a number",
}

// Write puts a result in the Prometheus text format.
func Write(w io.Writer, r Result) error {
	ok := 0.0
	if r.Success {
		ok = 1
	}
	all := append([]Sample{{Name: "probe_success", Value: ok}, {Name: "probe_duration_seconds", Value: r.Duration.Seconds()}}, r.Samples...)
	if !r.Success {
		all = append(all, Sample{Name: "probe_failure_info", Labels: `reason="` + r.Reason + `"`, Value: 1})
	}
	return WriteSamples(w, all)
}

// WriteSamples puts samples in the Prometheus text format, a HELP and TYPE line per name.
func WriteSamples(w io.Writer, samples []Sample) error {
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].Name < samples[j].Name })
	var b strings.Builder
	last := ""
	for _, s := range samples {
		if s.Name != last {
			help := s.Help
			if help == "" {
				help = helps[s.Name]
			}
			typ := s.Type
			if typ == "" {
				typ = "gauge"
			}
			fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", s.Name, help, s.Name, typ)
			last = s.Name
		}
		b.WriteString(s.Name)
		if s.Labels != "" {
			b.WriteString("{" + s.Labels + "}")
		}
		b.WriteString(" " + strconv.FormatFloat(s.Value, 'g', -1, 64) + "\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// Handler serves /probe?module=…&target=…, like the Blackbox Exporter. modules is read on every request,
// so a reload takes effect. A scrape's own timeout (X-Prometheus-Scrape-Timeout-Seconds) shortens the
// module's, leaving half a second to answer.
func Handler(p *Prober, modules func() *Modules, log func(module, target string, r Result)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, target := r.URL.Query().Get("module"), r.URL.Query().Get("target")
		m := modules().Modules[name]
		if m == nil || target == "" {
			http.Error(w, "need a known module and a target", http.StatusBadRequest)
			return
		}
		mod := *m
		if s, err := strconv.ParseFloat(r.Header.Get("X-Prometheus-Scrape-Timeout-Seconds"), 64); err == nil && s > 1 {
			if t := time.Duration((s - 0.5) * float64(time.Second)); t < time.Duration(mod.Timeout) {
				mod.Timeout = Duration(t)
			}
		}
		res := p.Run(r.Context(), &mod, target)
		if log != nil && !res.Success {
			log(name, target, res)
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_ = Write(w, res)
	})
}

// Reloadable holds the module file and swaps it on reload.
type Reloadable struct{ p atomic.Pointer[Modules] }

// Load returns the current modules.
func (r *Reloadable) Load() *Modules { return r.p.Load() }

// Store sets the modules.
func (r *Reloadable) Store(m *Modules) { r.p.Store(m) }
