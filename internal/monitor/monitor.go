// Package monitor is what a person adds and edits to watch a service: a monitor of one type (HTTP, a
// page in a real browser, TCP, ping, a Tailscale ping, DNS, push, a database, a message broker or a
// mail server, gRPC health, a Docker container, an SNMP agent, a RADIUS server, a game server,
// registry, git, RDAP, or a group of other monitors), how often it is checked and from which probe
// locations, when it counts as down, and which notification channels hear of it.
//
// Monitors live in Beacon's configuration (package configdb), with its versions, history and revert.
// They compile to what the probes read, target groups and modules (compile.go), so that the probe
// protocol stays as it was; and Beacon judges them itself from the results the probes push (eval.go):
// down after the monitor's retries, from enough locations to agree, back up on the first success.
package monitor

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/targets"
)

// The types of monitor.
const (
	TypeHTTP     = "http"     // an HTTP(S) request: status codes, keyword, JSON query
	TypeTCP      = "tcp"      // a TCP port answers (optionally over TLS)
	TypePing     = "ping"     // an ICMP echo is answered
	TypeDNS      = "dns"      // a name resolves (to what is expected)
	TypePush     = "push"     // a job reports in at least every interval
	TypePostgres = "postgres" // a PostgreSQL server answers (and runs a query)
	TypeMySQL    = "mysql"    // a MySQL or MariaDB server answers (and runs a query)
	TypeMongoDB  = "mongodb"  // a MongoDB server answers hello
	TypeRedis    = "redis"    // a Redis server answers PING
	TypeMQTT     = "mqtt"     // an MQTT broker accepts a connection
	TypeSMTP     = "smtp"     // a mail server greets and answers EHLO (and STARTTLS)
	TypeGRPC     = "grpc"     // a gRPC server's standard health service says SERVING
	TypeDocker   = "docker"   // a container on the probe location's own host runs (and is healthy)
	TypeRegistry = "registry" // a container registry serves a manifest
	TypeGit      = "git"      // a Git repository answers over HTTP
	TypeRDAP     = "rdap"     // a domain's registration, and its expiry
	TypeGroup    = "group"    // a group of monitors: down when one of them is

	TypeSQLServer = "sqlserver" // a Microsoft SQL Server answers (signs in, and runs a query)
	TypeRabbitMQ  = "rabbitmq"  // a RabbitMQ node's management API reports no alarm
	TypeKafka     = "kafka"     // Kafka brokers answer (the topic has leaders; a record is written)
	TypeSNMP      = "snmp"      // an SNMP agent gives an OID's value (that meets a condition)
	TypeRADIUS    = "radius"    // a RADIUS server accepts a sign-in
	TypeGame      = "game"      // a game server (Minecraft, Source engine, id Tech 3, FiveM) answers its status query
)

// Types lists the types of monitor, in the order the console offers them.
var Types = []string{TypeHTTP, TypeBrowser, TypeTCP, TypePing, TypeTailscale, TypeDNS, TypePush, TypePostgres, TypeMySQL, TypeSQLServer, TypeMongoDB, TypeRedis,
	TypeMQTT, TypeRabbitMQ, TypeKafka, TypeSMTP, TypeGRPC, TypeDocker, TypeSNMP, TypeRADIUS, TypeGame, TypeRegistry, TypeGit, TypeRDAP,
	TypeGroup}

// Severities are the alert levels a monitor may have.
var Severities = []string{"critical", "warning", "info"}

// Regions are the probe location regions a monitor may be scoped to.
var Regions = targets.Regions

// Limits and defaults.
const (
	DefaultInterval = 60
	DomainInterval  = 60 * 60 // RDAP's default: a registration seldom changes, and registries limit who asks often
	MinInterval     = 20
	MaxInterval     = 24 * 60 * 60
	MaxPushInterval = 31 * 24 * 60 * 60 // a job may report monthly
	DefaultTimeout  = 20
	MaxTimeout      = 120
	MaxRetries      = 10
	MaxResend       = 1000
	MaxCertDays     = 365
	maxName         = 150
	maxDescription  = 2000
	maxTags         = 20
	maxLabels       = 20
	maxHeaders      = 30
	maxBody         = 16 << 10
)

// Monitor is one thing Beacon watches. ID is its key and the service label of everything about it
// (probe results, alerts, status pages); Name is what people read.
type Monitor struct {
	ID          string `json:"id" yaml:"id"`
	Name        string `json:"name" yaml:"name"`
	Type        string `json:"type" yaml:"type"`
	Target      string `json:"target,omitempty" yaml:"target,omitempty"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	// Parent is a group monitor this one belongs to.
	Parent string `json:"parent,omitempty" yaml:"parent,omitempty"`

	// Interval is how often the monitor is checked, in seconds (for a push monitor, how often its job
	// must report); Timeout how long one check may take; Retries how many failed checks in a row are
	// retried before the monitor is down, RetryInterval how soon after a failure (0: the interval);
	// ResendInterval, when set, reminds the channels every so many checks while it is down.
	Interval       int `json:"interval" yaml:"interval"`
	Timeout        int `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	Retries        int `json:"retries" yaml:"retries"`
	RetryInterval  int `json:"retry_interval,omitempty" yaml:"retry_interval,omitempty"`
	ResendInterval int `json:"resend_interval,omitempty" yaml:"resend_interval,omitempty"`

	// Locations are the probe locations (by id) and Regions the regions that check it; neither: every
	// location.
	Locations []string `json:"locations,omitempty" yaml:"locations,omitempty"`
	Regions   []string `json:"regions,omitempty" yaml:"regions,omitempty"`

	Tags     []Tag    `json:"tags,omitempty" yaml:"tags,omitempty"`
	Channels []string `json:"channels,omitempty" yaml:"channels,omitempty"`

	Paused     bool `json:"paused,omitempty" yaml:"paused,omitempty"`
	UpsideDown bool `json:"upside_down,omitempty" yaml:"upside_down,omitempty"`
	// CertExpiryDays warns this many days before the certificate (or, for RDAP, the domain) expires; 0
	// does not warn, and nil is as WarnDays says (expiry.go).
	CertExpiryDays *int `json:"cert_expiry_days,omitempty" yaml:"cert_expiry_days,omitempty"`

	// Severity is the level of its alerts; FailureDomain names what fails together with it; Labels
	// are further labels on its results and alerts (page, visibility and the like).
	Severity      string            `json:"severity" yaml:"severity"`
	FailureDomain string            `json:"failure_domain,omitempty" yaml:"failure_domain,omitempty"`
	Labels        map[string]string `json:"labels,omitempty" yaml:"labels,omitempty"`
	// Machine is the enrolled machine people should open when it is down; for a push monitor, the
	// machine its job runs on, whose probe or host agent may then report for it.
	Machine *targets.MachineBinding `json:"machine,omitempty" yaml:"machine,omitempty"`
	// IPVersion is ip4 or ip6 alone; "" prefers IPv4 and falls back to IPv6.
	IPVersion string `json:"ip_version,omitempty" yaml:"ip_version,omitempty"`

	HTTP     *HTTP     `json:"http,omitempty" yaml:"http,omitempty"`
	TCP      *TCP      `json:"tcp,omitempty" yaml:"tcp,omitempty"`
	Ping     *Ping     `json:"ping,omitempty" yaml:"ping,omitempty"`
	DNS      *DNS      `json:"dns,omitempty" yaml:"dns,omitempty"`
	Registry *Registry `json:"registry,omitempty" yaml:"registry,omitempty"`
	Git      *Git      `json:"git,omitempty" yaml:"git,omitempty"`
	RDAP     *RDAP     `json:"rdap,omitempty" yaml:"rdap,omitempty"`
	Postgres *SQL      `json:"postgres,omitempty" yaml:"postgres,omitempty"`
	MySQL    *SQL      `json:"mysql,omitempty" yaml:"mysql,omitempty"`
	MongoDB  *MongoDB  `json:"mongodb,omitempty" yaml:"mongodb,omitempty"`
	Redis    *Login    `json:"redis,omitempty" yaml:"redis,omitempty"`
	MQTT     *MQTT     `json:"mqtt,omitempty" yaml:"mqtt,omitempty"`
	SMTP     *SMTP     `json:"smtp,omitempty" yaml:"smtp,omitempty"`
	GRPC     *GRPC     `json:"grpc,omitempty" yaml:"grpc,omitempty"`
	// Docker names the Docker host whose Engine a docker monitor asks (docker.go); without one, each
	// probe asks the Engine its operator gave it.
	Docker *Docker `json:"docker,omitempty" yaml:"docker,omitempty"`

	// The fifth probe protocol's types (fifth.go).
	SQLServer *SQL      `json:"sqlserver,omitempty" yaml:"sqlserver,omitempty"`
	RabbitMQ  *RabbitMQ `json:"rabbitmq,omitempty" yaml:"rabbitmq,omitempty"`
	Kafka     *Kafka    `json:"kafka,omitempty" yaml:"kafka,omitempty"`
	SNMP      *SNMP     `json:"snmp,omitempty" yaml:"snmp,omitempty"`
	RADIUS    *RADIUS   `json:"radius,omitempty" yaml:"radius,omitempty"`
	Game      *Game     `json:"game,omitempty" yaml:"game,omitempty"`

	// The sixth probe protocol's (browser.go).
	Browser *Browser `json:"browser,omitempty" yaml:"browser,omitempty"`
}

// Tag puts a monitor in a tag, with an optional value (env: production). The tag's colour is the
// tag's own (TagDef).
type Tag struct {
	Name  string `json:"name" yaml:"name"`
	Value string `json:"value,omitempty" yaml:"value,omitempty"`
}

// TagDef is a tag and its colour (#rrggbb).
type TagDef struct {
	Name  string `json:"name" yaml:"name"`
	Color string `json:"color" yaml:"color"`
}

// HTTP is how an HTTP monitor asks and what it accepts. Accepted are status codes and ranges such as
// 200-299 (the default); Keyword must be in the body (with KeywordAbsent, must not be; with
// KeywordRegex it is a regular expression); JSONQuery checks one value of a JSON body. Secrets
// (BasicAuth's, ProxyAuth's and NTLM's passwords, the bearer token, the client certificate's key, OAuth
// 2's client secret) are files in the probes' secrets directory, by name. ProxyURL, ProxyAuth, TLSConfig
// and OAuth2 take the Blackbox Exporter's names, and are of the fifth probe protocol, as NTLM is.
type HTTP struct {
	Method          string            `json:"method,omitempty" yaml:"method,omitempty"`
	Headers         map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	Body            string            `json:"body,omitempty" yaml:"body,omitempty"`
	Accepted        []string          `json:"accepted_status,omitempty" yaml:"accepted_status,omitempty"`
	Keyword         string            `json:"keyword,omitempty" yaml:"keyword,omitempty"`
	KeywordAbsent   bool              `json:"keyword_absent,omitempty" yaml:"keyword_absent,omitempty"`
	KeywordRegex    bool              `json:"keyword_regex,omitempty" yaml:"keyword_regex,omitempty"`
	JSONQuery       *JSONQuery        `json:"json_query,omitempty" yaml:"json_query,omitempty"`
	BasicAuth       *BasicAuth        `json:"basic_auth,omitempty" yaml:"basic_auth,omitempty"`
	BearerTokenFile string            `json:"bearer_token_file,omitempty" yaml:"bearer_token_file,omitempty"`
	// MaxRedirects is how many redirects are followed: nil for 10, 0 for none.
	MaxRedirects *int `json:"max_redirects,omitempty" yaml:"max_redirects,omitempty"`
	IgnoreTLS    bool `json:"ignore_tls,omitempty" yaml:"ignore_tls,omitempty"`
	// RequireTLS fails a plain-HTTP answer (after redirects).
	RequireTLS bool `json:"require_tls,omitempty" yaml:"require_tls,omitempty"`

	// ProxyURL sends the requests through an HTTP, HTTPS or SOCKS 5 proxy (http://, https://, socks5://
	// or socks5h://), without credentials in it: ProxyAuth signs in to the proxy.
	ProxyURL  string     `json:"proxy_url,omitempty" yaml:"proxy_url,omitempty"`
	ProxyAuth *BasicAuth `json:"proxy_auth,omitempty" yaml:"proxy_auth,omitempty"`
	// TLSConfig checks the server against a CA of its own and for another name, and presents a client
	// certificate.
	TLSConfig *TLSFiles `json:"tls_config,omitempty" yaml:"tls_config,omitempty"`
	// OAuth2 gets a bearer token with the client-credentials grant.
	OAuth2 *OAuth2 `json:"oauth2,omitempty" yaml:"oauth2,omitempty"`
	// NTLM signs in with NTLMv2, as Windows authentication asks; not with BasicAuth, BearerTokenFile or
	// OAuth2.
	NTLM *NTLM `json:"ntlm,omitempty" yaml:"ntlm,omitempty"`
}

// NTLM is NTLMv2 authentication: Username of Domain (or DOMAIN\user in Username), with the password in
// PasswordFile (a file in the probes' secrets directory), the probe naming its machine Workstation.
type NTLM struct {
	Username     string `json:"username" yaml:"username"`
	PasswordFile string `json:"password_file,omitempty" yaml:"password_file,omitempty"`
	Domain       string `json:"domain,omitempty" yaml:"domain,omitempty"`
	Workstation  string `json:"workstation,omitempty" yaml:"workstation,omitempty"`
}

// TLSFiles are an HTTP monitor's TLS files, in the probes' secrets directory: CAFile, the CA the
// server's certificate must chain to (in place of the system's); CertFile and KeyFile, the client
// certificate and its key, in PEM (they may name one file); and ServerName, the name the server's
// certificate must carry, sent in SNI, in place of the URL's host.
type TLSFiles struct {
	CAFile     string `json:"ca_file,omitempty" yaml:"ca_file,omitempty"`
	CertFile   string `json:"cert_file,omitempty" yaml:"cert_file,omitempty"`
	KeyFile    string `json:"key_file,omitempty" yaml:"key_file,omitempty"`
	ServerName string `json:"server_name,omitempty" yaml:"server_name,omitempty"`
}

// OAuth2 is the client-credentials grant: the probes ask TokenURL for a token as ClientID, with the
// secret in ClientSecretFile (a file in their secrets directory; without one, the client is known by
// its certificate or its id alone), for Scopes and with EndpointParams, and keep it until shortly
// before it expires.
type OAuth2 struct {
	ClientID         string            `json:"client_id" yaml:"client_id"`
	ClientSecretFile string            `json:"client_secret_file,omitempty" yaml:"client_secret_file,omitempty"`
	TokenURL         string            `json:"token_url" yaml:"token_url"`
	Scopes           []string          `json:"scopes,omitempty" yaml:"scopes,omitempty"`
	EndpointParams   map[string]string `json:"endpoint_params,omitempty" yaml:"endpoint_params,omitempty"`
}

// JSONQuery is a path into a JSON body, a comparison and a value: data.status == ok.
type JSONQuery struct {
	Path     string `json:"path" yaml:"path"`
	Operator string `json:"operator,omitempty" yaml:"operator,omitempty"`
	Value    string `json:"value" yaml:"value"`
}

// BasicAuth is HTTP basic authentication with a password file in the probes' secrets directory.
type BasicAuth struct {
	Username     string `json:"username" yaml:"username"`
	PasswordFile string `json:"password_file,omitempty" yaml:"password_file,omitempty"`
}

// TCP connects to host:port, over TLS when asked; QueryResponse are lines to send, or to wait for (a
// regular expression), in turn.
type TCP struct {
	TLS           bool   `json:"tls,omitempty" yaml:"tls,omitempty"`
	IgnoreTLS     bool   `json:"ignore_tls,omitempty" yaml:"ignore_tls,omitempty"`
	QueryResponse []Line `json:"query_response,omitempty" yaml:"query_response,omitempty"`
}

// Line is a line a TCP monitor sends, or waits for.
type Line struct {
	Expect string `json:"expect,omitempty" yaml:"expect,omitempty"`
	Send   string `json:"send,omitempty" yaml:"send,omitempty"`
}

// Ping sends Packets echo requests (default 1).
type Ping struct {
	Packets int `json:"packets,omitempty" yaml:"packets,omitempty"`
}

// DNS resolves the target for RecordType with Resolver (or each probe's own) and, with Expected,
// wants one answer to be one of them.
type DNS struct {
	RecordType string   `json:"record_type,omitempty" yaml:"record_type,omitempty"`
	Resolver   string   `json:"resolver,omitempty" yaml:"resolver,omitempty"`
	Expected   []string `json:"expected,omitempty" yaml:"expected,omitempty"`
}

// Registry pulls Repository:Reference's manifest from the registry at the target.
type Registry struct {
	Repository   string `json:"repository" yaml:"repository"`
	Reference    string `json:"reference,omitempty" yaml:"reference,omitempty"`
	Username     string `json:"username,omitempty" yaml:"username,omitempty"`
	PasswordFile string `json:"password_file,omitempty" yaml:"password_file,omitempty"`
}

// Git asks the repository at the target for its refs.
type Git struct {
	Username     string `json:"username,omitempty" yaml:"username,omitempty"`
	PasswordFile string `json:"password_file,omitempty" yaml:"password_file,omitempty"`
}

// RDAP looks the domain up at Server (default https://rdap.org).
type RDAP struct {
	Server string `json:"server,omitempty" yaml:"server,omitempty"`
}

// SQL is how a PostgreSQL or MySQL monitor signs in and what it asks. Without Username it reads the
// server's greeting only; with it, it signs in to Database with the password in PasswordFile (a file
// in the probes' secrets directory), runs Query (PostgreSQL: SELECT 1; MySQL: a ping, when empty) and,
// with Expected, wants the first value of the first row to be Expected.
type SQL struct {
	TLS          bool   `json:"tls,omitempty" yaml:"tls,omitempty"`
	IgnoreTLS    bool   `json:"ignore_tls,omitempty" yaml:"ignore_tls,omitempty"`
	Username     string `json:"username,omitempty" yaml:"username,omitempty"`
	Database     string `json:"database,omitempty" yaml:"database,omitempty"`
	PasswordFile string `json:"password_file,omitempty" yaml:"password_file,omitempty"`
	Query        string `json:"query,omitempty" yaml:"query,omitempty"`
	Expected     string `json:"expected,omitempty" yaml:"expected,omitempty"`
}

// MongoDB asks the server hello; with RequirePrimary it must be the writable primary. With Username it
// signs in (SCRAM-SHA-256 or SCRAM-SHA-1) to AuthSource (admin when empty) with the password in
// PasswordFile; with Command, a JSON object such as {"ping": 1}, it runs the command on Database (admin
// when empty), which must answer ok: 1. JSONQuery checks the command's reply, or hello's without one.
type MongoDB struct {
	TLS            bool `json:"tls,omitempty" yaml:"tls,omitempty"`
	IgnoreTLS      bool `json:"ignore_tls,omitempty" yaml:"ignore_tls,omitempty"`
	RequirePrimary bool `json:"require_primary,omitempty" yaml:"require_primary,omitempty"`

	Username     string     `json:"username,omitempty" yaml:"username,omitempty"`
	PasswordFile string     `json:"password_file,omitempty" yaml:"password_file,omitempty"`
	AuthSource   string     `json:"auth_source,omitempty" yaml:"auth_source,omitempty"`
	Database     string     `json:"database,omitempty" yaml:"database,omitempty"`
	Command      string     `json:"command,omitempty" yaml:"command,omitempty"`
	JSONQuery    *JSONQuery `json:"json_query,omitempty" yaml:"json_query,omitempty"`
}

// Login is how a Redis or MQTT monitor connects: over TLS when asked, as Username (a Redis ACL user)
// with the password in PasswordFile.
type Login struct {
	TLS          bool   `json:"tls,omitempty" yaml:"tls,omitempty"`
	IgnoreTLS    bool   `json:"ignore_tls,omitempty" yaml:"ignore_tls,omitempty"`
	Username     string `json:"username,omitempty" yaml:"username,omitempty"`
	PasswordFile string `json:"password_file,omitempty" yaml:"password_file,omitempty"`
}

// MQTT is how an MQTT monitor connects (Login) and, with Topic, the message it waits for, as Uptime
// Kuma's MQTT monitor: subscribed to Topic (a filter, wildcards allowed), the first message within the
// timeout must contain Keyword, or JSONQuery must hold of it; any message does without either.
type MQTT struct {
	Login     `yaml:",inline"`
	Topic     string     `json:"topic,omitempty" yaml:"topic,omitempty"`
	Keyword   string     `json:"keyword,omitempty" yaml:"keyword,omitempty"`
	JSONQuery *JSONQuery `json:"json_query,omitempty" yaml:"json_query,omitempty"`
}

// login is the MQTT monitor's way in, or nil.
func (q *MQTT) login() *Login {
	if q == nil {
		return nil
	}
	return &q.Login
}

// SMTP greets a mail server and says EHLO; StartTLS upgrades the connection, TLS speaks TLS from the
// start (port 465).
type SMTP struct {
	TLS       bool `json:"tls,omitempty" yaml:"tls,omitempty"`
	StartTLS  bool `json:"starttls,omitempty" yaml:"starttls,omitempty"`
	IgnoreTLS bool `json:"ignore_tls,omitempty" yaml:"ignore_tls,omitempty"`
}

// GRPC asks the standard health service (grpc.health.v1.Health/Check) of the server at the target
// about Service, the server as a whole when empty, over TLS unless Plaintext (HTTP/2 in clear text,
// h2c), sending Metadata as request headers.
type GRPC struct {
	Service   string            `json:"service,omitempty" yaml:"service,omitempty"`
	Plaintext bool              `json:"plaintext,omitempty" yaml:"plaintext,omitempty"`
	IgnoreTLS bool              `json:"ignore_tls,omitempty" yaml:"ignore_tls,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty" yaml:"metadata,omitempty"`
}

var (
	// idRe is a monitor's id: lower case letters, digits, dots, underscores and dashes, as service
	// labels have always been.
	idRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	labelRe  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,63}$`)
	colorRe  = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	statusRe = regexp.MustCompile(`^([1-5][0-9][0-9])(?:-([1-5][0-9][0-9]))?$`)
	headerRe = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]{1,128}$`)
)

// reservedLabels are labels a monitor may not set: Beacon and the gateway set them.
var reservedLabels = []string{"alertname", "module", "service", "monitor", "severity", "failure_domain", "instance", "job",
	"location", "region", "network", "host", "sender", "heartbeat", "__name__"}

// ReservedLabel reports whether Beacon, the gateway or the rule engine sets the label, whose value then says
// what an alert or a result is about: nobody else may, in any case of its letters.
func ReservedLabel(name string) bool {
	name = strings.ToLower(name)
	return strings.HasPrefix(name, "__") || slices.Contains(reservedLabels, name)
}

// ValidID reports whether s has the form of a monitor's id.
func ValidID(s string) bool { return idRe.MatchString(s) }

// ValidTagName reports whether s may be a tag's name: 1 to 40 printable characters.
func ValidTagName(s string) bool {
	n := utf8.RuneCountInString(s)
	return n > 0 && n <= 40 && s == strings.TrimSpace(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// ValidColor reports whether s is a colour #rrggbb.
func ValidColor(s string) bool { return colorRe.MatchString(s) }

// Slug makes an id from a name: lower case, with dashes for what an id may not hold.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_'):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-._")
	if len(s) > 63 {
		s = strings.TrimRight(s[:63], "-._")
	}
	if s == "" {
		s = "monitor"
	}
	return s
}

// Normalize fills in the defaults and tidies what people type; Check then checks what is left.
func (m *Monitor) Normalize() {
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	m.Type = strings.ToLower(strings.TrimSpace(m.Type))
	m.Target = strings.TrimSpace(m.Target)
	m.Description = strings.TrimSpace(m.Description)
	if m.Name == "" {
		m.Name = m.ID
	}
	if m.Interval == 0 {
		m.Interval = DefaultInterval
		if m.Type == TypeRDAP {
			m.Interval = DomainInterval
		}
	}
	if m.Timeout == 0 && m.Type != TypePush && m.Type != TypeGroup {
		m.Timeout = min(DefaultTimeout, max(m.Interval*4/5, 1))
	}
	if m.RetryInterval == m.Interval {
		m.RetryInterval = 0
	}
	if m.Severity == "" {
		m.Severity = "critical"
	}
	m.Locations = tidy(m.Locations)
	m.Regions = tidy(m.Regions)
	m.Channels = tidy(m.Channels)
	for i := range m.Tags {
		m.Tags[i].Name = strings.TrimSpace(m.Tags[i].Name)
		m.Tags[i].Value = strings.TrimSpace(m.Tags[i].Value)
	}
	if len(m.Labels) == 0 {
		m.Labels = nil
	}
	if h := m.HTTP; h != nil {
		h.Method = strings.ToUpper(strings.TrimSpace(h.Method))
		if h.Method == http.MethodGet {
			h.Method = ""
		}
		if len(h.Accepted) == 1 && h.Accepted[0] == "200-299" {
			h.Accepted = nil
		}
		if len(h.Headers) == 0 {
			h.Headers = nil
		}
		h.normalizeFifth()
	}
	if d := m.DNS; d != nil {
		d.RecordType = strings.ToUpper(strings.TrimSpace(d.RecordType))
		if d.RecordType == "A" {
			d.RecordType = ""
		}
	}
	// settings of another type are dropped, so that a type change leaves nothing behind
	keep := map[string]bool{TypeHTTP: m.Type == TypeHTTP, TypeTCP: m.Type == TypeTCP, TypePing: m.Type == TypePing,
		TypeDNS: m.Type == TypeDNS, TypeRegistry: m.Type == TypeRegistry, TypeGit: m.Type == TypeGit, TypeRDAP: m.Type == TypeRDAP}
	if !keep[TypeHTTP] {
		m.HTTP = nil
	}
	if !keep[TypeTCP] {
		m.TCP = nil
	}
	if !keep[TypePing] {
		m.Ping = nil
	}
	if !keep[TypeDNS] {
		m.DNS = nil
	}
	if !keep[TypeRegistry] {
		m.Registry = nil
	}
	if !keep[TypeGit] {
		m.Git = nil
	}
	if !keep[TypeRDAP] {
		m.RDAP = nil
	}
	if m.Type != TypePostgres {
		m.Postgres = nil
	}
	if m.Type != TypeMySQL {
		m.MySQL = nil
	}
	if m.Type != TypeMongoDB {
		m.MongoDB = nil
	}
	if m.Type != TypeRedis {
		m.Redis = nil
	}
	if m.Type != TypeMQTT {
		m.MQTT = nil
	}
	if m.Type != TypeSMTP {
		m.SMTP = nil
	}
	if m.Type != TypeGRPC {
		m.GRPC = nil
	}
	m.normalizeFifth()
	m.normalizeBrowser()
	// the certificate is checked unless TLS is on and asked not to be
	for _, s := range []*SQL{m.Postgres, m.MySQL, m.SQLServer} {
		if s != nil {
			s.Username, s.Database, s.Query = strings.TrimSpace(s.Username), strings.TrimSpace(s.Database), strings.TrimSpace(s.Query)
			s.IgnoreTLS = s.IgnoreTLS && s.TLS
		}
	}
	for _, l := range []*Login{m.Redis, m.MQTT.login()} {
		if l != nil {
			l.Username = strings.TrimSpace(l.Username)
			l.IgnoreTLS = l.IgnoreTLS && l.TLS
		}
	}
	if d := m.MongoDB; d != nil {
		d.IgnoreTLS = d.IgnoreTLS && d.TLS
		d.Username, d.AuthSource, d.Database = strings.TrimSpace(d.Username), strings.TrimSpace(d.AuthSource), strings.TrimSpace(d.Database)
		d.Command = strings.TrimSpace(d.Command)
	}
	if s := m.SMTP; s != nil {
		s.IgnoreTLS = s.IgnoreTLS && (s.TLS || s.StartTLS)
	}
	if g := m.GRPC; g != nil {
		g.Service = strings.TrimSpace(g.Service)
		g.IgnoreTLS = g.IgnoreTLS && !g.Plaintext
		if len(g.Metadata) == 0 {
			g.Metadata = nil
		}
	}
	m.normalizeDocker()
	m.normalizeTailscale()
	if m.Type == TypeGroup || m.Type == TypePush {
		m.Target = ""
		m.Timeout, m.Locations, m.Regions, m.IPVersion = 0, nil, nil, ""
	}
	if m.Type == TypeGroup {
		m.UpsideDown = false // a group takes its monitors' states (Refused says so to whoever sets it)
	}
}

// Refused says what a monitor asks for that its type cannot do, before Normalize drops it: a group's
// state is its monitors', so it has no upside-down mode of its own; set it on the monitors in it.
// Changes are refused with it; the configuration already stored and files imported are only
// normalised, so that a group saved with it before still loads.
func (m *Monitor) Refused() error {
	if strings.EqualFold(strings.TrimSpace(m.Type), TypeGroup) && m.UpsideDown {
		return errors.New("upside_down: a group takes the states of its monitors; set upside_down on the monitors in it")
	}
	return nil
}

func tidy(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

// Known is what a monitor's references are checked against: the probe locations (id to region), the
// other monitors (id to type) and the Docker hosts (name to what a probe needs to ask its Engine). A nil
// map is not checked; Compile needs the Docker hosts the monitors name.
type Known struct {
	Locations   map[string]string
	Monitors    map[string]string
	DockerHosts map[string]probe.DockerModule
}

// Check checks a normalised monitor. The error says what to put right, in words for whoever sent it.
func (m *Monitor) Check(k Known) error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	switch {
	case !idRe.MatchString(m.ID):
		bad("id %q: lower case letters, digits, dots, underscores and dashes, at most 63, starting with a letter or digit", m.ID)
	case utf8.RuneCountInString(m.Name) > maxName || strings.ContainsFunc(m.Name, unicode.IsControl):
		bad("name: at most %d characters, on one line", maxName)
	case utf8.RuneCountInString(m.Description) > maxDescription:
		bad("description: at most %d characters", maxDescription)
	}
	if !slices.Contains(Types, m.Type) {
		bad("type must be one of %s, not %q", strings.Join(Types, ", "), m.Type)
		return errors.Join(errs...)
	}
	maxInterval := MaxInterval
	if m.Type == TypePush {
		maxInterval = MaxPushInterval
	}
	if m.Interval < MinInterval || m.Interval > maxInterval {
		bad("interval: between %d and %d seconds", MinInterval, maxInterval)
	}
	if m.Type != TypePush && m.Type != TypeGroup {
		if m.Timeout < 1 || m.Timeout > MaxTimeout || m.Timeout >= m.Interval {
			bad("timeout: between 1 and %d seconds, and shorter than the interval", MaxTimeout)
		}
	}
	if m.Retries < 0 || m.Retries > MaxRetries {
		bad("retries: between 0 and %d", MaxRetries)
	}
	if m.RetryInterval != 0 && (m.RetryInterval < MinInterval || m.RetryInterval > MaxInterval) {
		bad("retry_interval: between %d and %d seconds", MinInterval, MaxInterval)
	}
	if m.ResendInterval < 0 || m.ResendInterval > MaxResend {
		bad("resend_interval: between 0 (off) and %d checks", MaxResend)
	}
	if n := m.CertExpiryDays; n != nil && (*n < 0 || *n > MaxCertDays) {
		bad("cert_expiry_days: between 0 (off) and %d", MaxCertDays)
	}
	if !slices.Contains(Severities, m.Severity) {
		bad("severity must be one of %s", strings.Join(Severities, ", "))
	}
	if m.FailureDomain != "" && !safeValue(m.FailureDomain) {
		bad("failure_domain: at most 128 characters, without quotes, backslashes or control characters")
	}
	if m.IPVersion != "" && m.IPVersion != "ip4" && m.IPVersion != "ip6" {
		bad("ip_version is ip4, ip6 or empty")
	}
	for _, l := range m.Locations {
		if _, ok := k.Locations[l]; !ok && k.Locations != nil {
			bad("location %q is not a probe location", l)
		}
	}
	for _, r := range m.Regions {
		if !slices.Contains(Regions, r) {
			bad("region %q: one of %s", r, strings.Join(Regions, ", "))
		}
	}
	if m.Parent != "" {
		switch t, ok := k.Monitors[m.Parent]; {
		case m.Parent == m.ID:
			bad("a monitor cannot be its own parent")
		case !ok && k.Monitors != nil:
			bad("parent %q is not a monitor", m.Parent)
		case ok && t != TypeGroup:
			bad("parent %q is not a group monitor", m.Parent)
		}
	}
	if len(m.Tags) > maxTags {
		bad("at most %d tags", maxTags)
	}
	for _, t := range m.Tags {
		if !ValidTagName(t.Name) || utf8.RuneCountInString(t.Value) > 100 || strings.ContainsFunc(t.Value, unicode.IsControl) {
			bad("tag %q: a name of 1 to 40 characters and a value of at most 100, on one line", t.Name)
		}
	}
	for _, c := range m.Channels {
		if !idRe.MatchString(c) {
			bad("channel %q is not a notification channel's id", c)
		}
	}
	if len(m.Labels) > maxLabels {
		bad("at most %d labels", maxLabels)
	}
	for _, name := range slices.Sorted(maps.Keys(m.Labels)) {
		switch {
		case !labelRe.MatchString(name) || strings.HasPrefix(name, "__"):
			bad("label %q: letters, digits and underscores, starting with a letter", name)
		case slices.Contains(reservedLabels, name):
			bad("label %q is set by Beacon", name)
		case !safeValue(m.Labels[name]):
			bad("label %q: a value of at most 128 characters, without quotes, backslashes or control characters", name)
		}
	}
	if b := m.Machine; b != nil {
		if b.Name == "" || !idRe.MatchString(b.Name) {
			bad("machine: name an enrolled machine")
		}
		if m.Type != TypePush && b.Registration == "" {
			bad("machine: give the machine's registration, as the machine list shows it")
		}
	}
	m.checkTarget(bad)
	m.checkSettings(bad)
	m.checkDocker(bad, k)
	m.checkTailscale(bad)
	return errors.Join(errs...)
}

// safeValue is a label value the rules and the alert queries can quote as it is.
func safeValue(s string) bool {
	return s != "" && len(s) <= 128 && !strings.ContainsAny(s, "\"\\`") && !strings.ContainsFunc(s, unicode.IsControl)
}

func (m *Monitor) checkTarget(bad func(string, ...any)) {
	t := m.Target
	switch m.Type {
	case TypePush, TypeGroup:
		return
	case TypeRabbitMQ:
		if probe.RabbitMQNode(t) != nil {
			bad("target: the node's management URL, such as https://rabbit.example.com:15672, without credentials")
		}
	case TypeHTTP, TypeBrowser, TypeRegistry, TypeGit:
		u, err := url.Parse(t)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" ||
			strings.ContainsFunc(t, unicode.IsSpace) {
			bad("target: an http:// or https:// URL without credentials or a fragment")
		}
	case TypeTCP, TypeGRPC:
		host, port, err := net.SplitHostPort(t)
		if n, perr := strconv.Atoi(port); err != nil || host == "" || perr != nil || n < 1 || n > 65535 || !hostOK(host) {
			bad("target: host:port, such as example.com:443")
		}
	case TypeDocker:
		if !probe.ValidContainer(t) {
			bad("target: the container's name or id, such as web: letters, digits, dots, dashes and underscores")
		}
	case TypePing:
		if !hostOK(t) {
			bad("target: a host name or an address")
		}
	case TypePostgres, TypeMySQL, TypeMongoDB, TypeRedis, TypeMQTT, TypeSMTP, TypeSQLServer, TypeKafka, TypeSNMP, TypeRADIUS, TypeGame:
		host, port, err := net.SplitHostPort(t)
		if err != nil {
			host, port = t, ""
		}
		if n, perr := strconv.Atoi(port); !hostOK(host) || port != "" && (perr != nil || n < 1 || n > 65535) {
			bad("target: a host, or host:port such as db.example.com:5432")
		}
	case TypeDNS:
		if !hostOK(t) || net.ParseIP(t) != nil && (m.DNS == nil || m.DNS.RecordType != "PTR") {
			bad("target: the name to resolve (an address only for PTR)")
		}
	case TypeRDAP:
		if !hostOK(t) || net.ParseIP(t) != nil || !strings.Contains(t, ".") {
			bad("target: a domain such as example.com")
		}
	}
	if len(t) > 2048 {
		bad("target: at most 2048 characters")
	}
}

func hostOK(h string) bool {
	h = strings.Trim(h, "[]")
	if net.ParseIP(h) != nil {
		return true
	}
	if h == "" || len(h) > 253 || strings.HasPrefix(h, "-") || strings.HasPrefix(h, ".") {
		return false
	}
	for _, r := range h {
		if r != '.' && r != '-' && r != '_' && (r >= utf8.RuneSelf || !unicode.IsLetter(r) && !unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}

func (m *Monitor) checkSettings(bad func(string, ...any)) {
	if h := m.HTTP; h != nil {
		if h.Method != "" && !slices.Contains([]string{"HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}, h.Method) {
			bad("http.method: GET, HEAD, POST, PUT, PATCH, DELETE or OPTIONS")
		}
		if len(h.Headers) > maxHeaders {
			bad("http.headers: at most %d", maxHeaders)
		}
		for k, v := range h.Headers {
			if !headerRe.MatchString(k) || strings.ContainsAny(v, "\r\n") || len(v) > 4096 {
				bad("http.headers: %q is not a header name with a one-line value", k)
			}
		}
		if len(h.Body) > maxBody {
			bad("http.body: at most %d bytes", maxBody)
		}
		for _, s := range h.Accepted {
			if _, _, ok := statusRange(s); !ok {
				bad("http.accepted_status: %q is not a status code or a range such as 200-299", s)
			}
		}
		if h.KeywordRegex {
			if _, err := regexp.Compile(h.Keyword); err != nil {
				bad("http.keyword: %v", err)
			}
		}
		if len(h.Keyword) > 1000 {
			bad("http.keyword: at most 1000 characters")
		}
		if q := h.JSONQuery; q != nil {
			pm := probe.Module{Prober: "http", HTTP: probe.HTTPModule{JSONQuery: &probe.JSONQuery{Path: q.Path, Operator: q.Operator, Value: q.Value}}}
			if err := pm.Check(); err != nil {
				bad("http.%v", err)
			}
		}
		if h.MaxRedirects != nil && (*h.MaxRedirects < 0 || *h.MaxRedirects > 30) {
			bad("http.max_redirects: between 0 and 30")
		}
		if a := h.BasicAuth; a != nil {
			if a.Username == "" {
				bad("http.basic_auth: give a username")
			}
			if err := probe.SecretName("http.basic_auth.password_file", a.PasswordFile); err != nil {
				bad("%v", err)
			}
		}
		if err := probe.SecretName("http.bearer_token_file", h.BearerTokenFile); err != nil {
			bad("%v", err)
		}
		h.checkFifth(bad)
	}
	if t := m.TCP; t != nil {
		for _, l := range t.QueryResponse {
			if _, err := regexp.Compile(l.Expect); err != nil {
				bad("tcp.query_response: %v", err)
			}
		}
	}
	if p := m.Ping; p != nil && (p.Packets < 0 || p.Packets > 10) {
		bad("ping.packets: between 1 and 10")
	}
	if d := m.DNS; d != nil {
		if d.RecordType != "" && !slices.Contains(probe.DNSTypes, d.RecordType) {
			bad("dns.record_type: one of %s", strings.Join(probe.DNSTypes, ", "))
		}
		if d.Resolver != "" {
			host, _, err := net.SplitHostPort(d.Resolver)
			if err != nil {
				host = d.Resolver
			}
			if !hostOK(host) {
				bad("dns.resolver: a host or host:port")
			}
		}
	}
	if m.Type == TypeRegistry && (m.Registry == nil || m.Registry.Repository == "") {
		bad("registry.repository: name the repository, such as library/busybox")
	}
	if r := m.Registry; r != nil {
		if err := probe.SecretName("registry.password_file", r.PasswordFile); err != nil {
			bad("%v", err)
		}
	}
	if g := m.Git; g != nil {
		if err := probe.SecretName("git.password_file", g.PasswordFile); err != nil {
			bad("%v", err)
		}
	}
	if r := m.RDAP; r != nil && r.Server != "" {
		if u, err := url.Parse(r.Server); err != nil || u.Scheme != "https" || u.Host == "" {
			bad("rdap.server: an https:// URL")
		}
	}
	m.checkServices(bad)
}

// checkServices checks the settings of the database, broker and mail server types and gRPC's.
func (m *Monitor) checkServices(bad func(string, ...any)) {
	oneLine := func(field, s string, n int) {
		if len(s) > n || strings.ContainsFunc(s, unicode.IsControl) {
			bad("%s: at most %d characters, on one line", field, n)
		}
	}
	for _, q := range []struct {
		name string
		s    *SQL
	}{{TypePostgres, m.Postgres}, {TypeMySQL, m.MySQL}, {TypeSQLServer, m.SQLServer}} {
		if q.s == nil {
			continue
		}
		oneLine(q.name+".username", q.s.Username, 128)
		oneLine(q.name+".database", q.s.Database, 128)
		oneLine(q.name+".expected", q.s.Expected, 1024)
		if len(q.s.Query) > 4096 || strings.ContainsRune(q.s.Query, 0) {
			bad("%s.query: at most 4096 characters", q.name)
		}
		if q.s.Username == "" && (q.s.PasswordFile != "" || q.s.Database != "" || q.s.Query != "" || q.s.Expected != "") {
			bad("%s.username: a password file, a database, a query or an expected value needs a user to sign in as", q.name)
		}
		if err := probe.SecretName(q.name+".password_file", q.s.PasswordFile); err != nil {
			bad("%v", err)
		}
	}
	for _, l := range []struct {
		name string
		l    *Login
	}{{TypeRedis, m.Redis}, {TypeMQTT, m.MQTT.login()}} {
		if l.l == nil {
			continue
		}
		oneLine(l.name+".username", l.l.Username, 128)
		if l.name == TypeRedis && strings.ContainsRune(l.l.Username, ' ') {
			bad("redis.username: without spaces")
		}
		if l.l.Username != "" && l.l.PasswordFile == "" && l.name == TypeRedis {
			bad("redis.username: name a password file too; Redis signs in with both")
		}
		if l.l.PasswordFile != "" && l.l.Username == "" && l.name == TypeMQTT {
			bad("mqtt.username: a password file needs a username")
		}
		if err := probe.SecretName(l.name+".password_file", l.l.PasswordFile); err != nil {
			bad("%v", err)
		}
	}
	if q := m.MQTT; q != nil {
		pm := probe.Module{Prober: "mqtt", MQTT: probe.MQTTModule{Topic: q.Topic, Keyword: q.Keyword}}
		if j := q.JSONQuery; j != nil {
			pm.MQTT.JSONQuery = &probe.JSONQuery{Path: j.Path, Operator: j.Operator, Value: j.Value}
		}
		if err := pm.Check(); err != nil {
			bad("%v", err)
		}
		oneLine("mqtt.keyword", q.Keyword, 500)
	}
	if m.MongoDB != nil {
		oneLine("mongodb.username", m.MongoDB.Username, 128)
		if _, err := m.Module(); err != nil { // the sign-in, the command and the JSON query, as a probe checks them
			bad("%v", err)
		}
	}
	if s := m.SMTP; s != nil && s.TLS && s.StartTLS {
		bad("smtp: tls (port 465) or starttls, not both")
	}
	if g := m.GRPC; g != nil {
		pm := probe.Module{Prober: "grpc", GRPC: probe.GRPCModule{Service: g.Service, Metadata: g.Metadata}}
		if err := pm.Check(); err != nil {
			bad("%v", err)
		}
	}
	m.checkFifth(bad)
	m.checkBrowser(bad)
}

// statusRange reads a status code or a range of them.
func statusRange(s string) (lo, hi int, ok bool) {
	g := statusRe.FindStringSubmatch(strings.TrimSpace(s))
	if g == nil {
		return 0, 0, false
	}
	lo, _ = strconv.Atoi(g[1])
	hi = lo
	if g[2] != "" {
		hi, _ = strconv.Atoi(g[2])
	}
	return lo, hi, hi >= lo
}

// Probed reports whether probes check the monitor (not a push or group monitor, and not paused).
func (m *Monitor) Probed() bool { return m.Type != TypePush && m.Type != TypeGroup && !m.Paused }

// Probes reports whether the monitor's type is checked by probes at all, paused or not.
func (m *Monitor) Probes() bool { return m.Type != TypePush && m.Type != TypeGroup }

// RetryEvery is the interval after a failed check.
func (m *Monitor) RetryEvery() int {
	if m.RetryInterval > 0 {
		return m.RetryInterval
	}
	return m.Interval
}

// HasTag reports whether the monitor has the tag called name.
func (m *Monitor) HasTag(name string) bool {
	return slices.ContainsFunc(m.Tags, func(t Tag) bool { return t.Name == name })
}

// Clone is a deep copy.
func (m Monitor) Clone() Monitor {
	c := m
	c.Locations = slices.Clone(m.Locations)
	c.Regions = slices.Clone(m.Regions)
	c.Tags = slices.Clone(m.Tags)
	c.Channels = slices.Clone(m.Channels)
	c.Labels = maps.Clone(m.Labels)
	c.CertExpiryDays = clonePtr(m.CertExpiryDays)
	if m.Machine != nil {
		b := *m.Machine
		c.Machine = &b
	}
	if m.HTTP != nil {
		h := *m.HTTP
		h.Headers = maps.Clone(m.HTTP.Headers)
		h.Accepted = slices.Clone(m.HTTP.Accepted)
		if m.HTTP.JSONQuery != nil {
			q := *m.HTTP.JSONQuery
			h.JSONQuery = &q
		}
		if m.HTTP.BasicAuth != nil {
			a := *m.HTTP.BasicAuth
			h.BasicAuth = &a
		}
		if m.HTTP.MaxRedirects != nil {
			n := *m.HTTP.MaxRedirects
			h.MaxRedirects = &n
		}
		h.ProxyAuth, h.TLSConfig, h.NTLM = clonePtr(m.HTTP.ProxyAuth), clonePtr(m.HTTP.TLSConfig), clonePtr(m.HTTP.NTLM)
		if o := m.HTTP.OAuth2; o != nil {
			a := *o
			a.Scopes, a.EndpointParams = slices.Clone(o.Scopes), maps.Clone(o.EndpointParams)
			h.OAuth2 = &a
		}
		c.HTTP = &h
	}
	if m.TCP != nil {
		t := *m.TCP
		t.QueryResponse = slices.Clone(m.TCP.QueryResponse)
		c.TCP = &t
	}
	if m.Ping != nil {
		p := *m.Ping
		c.Ping = &p
	}
	if m.DNS != nil {
		d := *m.DNS
		d.Expected = slices.Clone(m.DNS.Expected)
		c.DNS = &d
	}
	if m.Registry != nil {
		r := *m.Registry
		c.Registry = &r
	}
	if m.Git != nil {
		g := *m.Git
		c.Git = &g
	}
	if m.RDAP != nil {
		r := *m.RDAP
		c.RDAP = &r
	}
	c.Postgres, c.MySQL, c.MongoDB, c.Redis, c.MQTT, c.SMTP = clonePtr(m.Postgres), clonePtr(m.MySQL), clonePtr(m.MongoDB),
		clonePtr(m.Redis), clonePtr(m.MQTT), clonePtr(m.SMTP)
	if c.MQTT != nil && c.MQTT.JSONQuery != nil {
		q := *c.MQTT.JSONQuery
		c.MQTT.JSONQuery = &q
	}
	if c.MongoDB != nil {
		c.MongoDB.JSONQuery = clonePtr(c.MongoDB.JSONQuery)
	}
	if m.GRPC != nil {
		g := *m.GRPC
		g.Metadata = maps.Clone(m.GRPC.Metadata)
		c.GRPC = &g
	}
	c.Docker = clonePtr(m.Docker)
	m.cloneFifth(&c)
	m.cloneBrowser(&c)
	return c
}

// clonePtr copies what p points to, a struct of plain values.
func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
