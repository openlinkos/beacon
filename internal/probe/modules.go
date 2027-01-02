// Package probe checks targets from a probe location, the way the Prometheus Blackbox Exporter does
// and with the same metric names (probe_success, probe_duration_seconds, probe_http_status_code,
// probe_ssl_earliest_cert_expiry), so that alert rules work with either. It adds what a status service
// needs: every failure says why (probe_failure_info{reason}), and multi-step checks for a container
// registry (token, then manifest), a Git repository over HTTP, a domain's expiry (RDAP), the
// services people run beside their websites: Redis, PostgreSQL, MySQL, MongoDB, MQTT and SMTP, each
// spoken with the standard library alone (services.go and a file per service), a gRPC server's
// standard health service (grpc.go), a container on the probe's own host (docker.go), and RabbitMQ,
// Kafka, Microsoft SQL Server, SNMP, RADIUS and game servers (a file each), again by hand; a page
// loaded in a real browser the probe is given, driven over the DevTools protocol (browser.go, cdp.go);
// and a node of the tailnet the probe's host is in, pinged through its Tailscale (tailscale.go).
//
// The module file is the Blackbox Exporter's format for the http, tcp and icmp probers (the subset this
// package implements; anything else is an error rather than silently ignored), plus Beacon's dns,
// registry, git, rdap, service, grpc, docker, rabbitmq, kafka, sqlserver, snmp, radius, game, browser
// and tailscale probers and a few fields of its own (json_query, max_redirects).
//
// Monitors compile to modules (package monitor). A module that uses a prober or a field added after the
// first probe protocol is of a later protocol (Module.Protocol): 2 for ping, DNS and the HTTP and TCP
// options, 3 for the service probers, 4 for grpc and docker, 5 for HTTP through a proxy, with a client
// certificate or a CA of its own, with OAuth 2 and with NTLM (transport.go, oauth2.go, ntlm.go), for a
// MongoDB sign-in or command of its own, and for the rabbitmq, kafka, sqlserver, snmp, radius and game
// probers, 6 for browser, 7 for a docker module that names a Docker Engine on TCP (DockerModule), for
// tailscale and for the game protocols bedrock, quake3 and fivem. The gateway hands it, and the targets
// that use it, only to a probe that asks with that protocol or a later one (?protocol=7), so that an
// older probe, which refuses a module file with fields it does not know or skips a module of a prober
// (or a game protocol) it does not know, keeps checking everything else and reports no failure for what
// it cannot check. A probe of this version reads each module on its own (ParseModulesLenient) and skips
// one it cannot read.
package probe

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Probers are the kinds of check.
var Probers = []string{"http", "tcp", "icmp", "dns", "registry", "git", "rdap", "redis", "postgres", "mysql", "mongodb", "mqtt", "smtp",
	"grpc", "docker", "rabbitmq", "kafka", "sqlserver", "snmp", "radius", "game", "browser", "tailscale"}

// LegacyProbers are the probers of the first probe protocol, which every probe understands.
var LegacyProbers = []string{"http", "tcp", "registry", "git", "rdap"}

// ServiceProbers are the probers of the third probe protocol: services spoken in their own protocol.
var ServiceProbers = []string{"redis", "postgres", "mysql", "mongodb", "mqtt", "smtp"}

// FourthProbers are the probers of the fourth probe protocol: a gRPC server's health, and a container
// on the probe's own host.
var FourthProbers = []string{"grpc", "docker"}

// FifthProbers are the probers of the fifth probe protocol: a RabbitMQ node's management API, Kafka
// brokers, Microsoft SQL Server, an SNMP agent, a RADIUS server and a game server.
var FifthProbers = []string{"rabbitmq", "kafka", "sqlserver", "snmp", "radius", "game"}

// SixthProbers are the probers of the sixth probe protocol: a page in a real browser.
var SixthProbers = []string{"browser"}

// SeventhProbers are the probers of the seventh probe protocol: a node of the tailnet, pinged through
// the probe's host's Tailscale.
var SeventhProbers = []string{"tailscale"}

// Protocol is the newest probe protocol this package speaks: a probe asks the gateway for its modules
// and targets with ?protocol=Protocol. The eighth has no module of its own: it is the collection
// configuration in the settings (targets.Collection) and the route for security events
// (targets.EventsPath), which a machine's token may use besides a probe location's.
const Protocol = 8

// Modules are the named ways to probe a target.
type Modules struct {
	Modules map[string]*Module `yaml:"modules"`
}

// Module is one way to probe a target.
type Module struct {
	Prober   string         `yaml:"prober"`
	Timeout  Duration       `yaml:"timeout,omitempty"`
	HTTP     HTTPModule     `yaml:"http,omitempty"`
	TCP      TCPModule      `yaml:"tcp,omitempty"`
	ICMP     ICMPModule     `yaml:"icmp,omitempty"`
	DNS      DNSModule      `yaml:"dns,omitempty"`
	Registry RegistryModule `yaml:"registry,omitempty"`
	Git      GitModule      `yaml:"git,omitempty"`
	RDAP     RDAPModule     `yaml:"rdap,omitempty"`

	// Protocol 3: the service probers.
	Redis    RedisModule   `yaml:"redis,omitempty"`
	Postgres SQLModule     `yaml:"postgres,omitempty"`
	MySQL    SQLModule     `yaml:"mysql,omitempty"`
	MongoDB  MongoDBModule `yaml:"mongodb,omitempty"`
	MQTT     MQTTModule    `yaml:"mqtt,omitempty"`
	SMTP     SMTPModule    `yaml:"smtp,omitempty"`

	// Protocol 4: gRPC health. The docker prober needs no settings: the target names the container, and
	// the probe asks the Docker Engine its operator gave it (Prober.DockerHost); from protocol 7, Docker
	// may name an Engine on TCP to ask instead.
	GRPC GRPCModule `yaml:"grpc,omitempty"`

	// Protocol 5: further services.
	RabbitMQ  RabbitMQModule `yaml:"rabbitmq,omitempty"`
	Kafka     KafkaModule    `yaml:"kafka,omitempty"`
	SQLServer SQLModule      `yaml:"sqlserver,omitempty"`
	SNMP      SNMPModule     `yaml:"snmp,omitempty"`
	RADIUS    RADIUSModule   `yaml:"radius,omitempty"`
	Game      GameModule     `yaml:"game,omitempty"`

	// Protocol 6: a page in a real browser. Which browser the probe drives is its operator's choice
	// (Prober.Browser), never a module's.
	Browser BrowserModule `yaml:"browser,omitempty"`

	// Protocol 7: a Docker Engine on TCP, with TLS, for the docker prober.
	Docker DockerModule `yaml:"docker,omitempty"`
}

// IPConfig chooses the address family: ip4 or ip6 (default ip6, as in the Blackbox Exporter), with or
// without falling back to the other one.
type IPConfig struct {
	PreferredIPProtocol string `yaml:"preferred_ip_protocol,omitempty"`
	IPProtocolFallback  *bool  `yaml:"ip_protocol_fallback,omitempty"`
}

// HTTPModule is an HTTP request and what its answer must look like. Without valid_status_codes any
// 2xx is success.
type HTTPModule struct {
	IPConfig                   `yaml:",inline"`
	Method                     string            `yaml:"method,omitempty"`
	ValidStatusCodes           []int             `yaml:"valid_status_codes,omitempty"`
	FollowRedirects            *bool             `yaml:"follow_redirects,omitempty"`
	FailIfNotSSL               bool              `yaml:"fail_if_not_ssl,omitempty"`
	FailIfBodyNotMatchesRegexp []string          `yaml:"fail_if_body_not_matches_regexp,omitempty"`
	Headers                    map[string]string `yaml:"headers,omitempty"`

	// Protocol 2. Body is sent with the request; FailIfBodyMatchesRegexp fails a body that matches (a
	// keyword that must be absent); BasicAuth and BearerTokenFile authenticate with a secret read from
	// the probe's secrets directory; TLSConfig can skip certificate verification; MaxRedirects bounds
	// the redirects followed (0: 10); JSONQuery checks one value of a JSON body.
	Body                    string     `yaml:"body,omitempty"`
	FailIfBodyMatchesRegexp []string   `yaml:"fail_if_body_matches_regexp,omitempty"`
	BasicAuth               *BasicAuth `yaml:"basic_auth,omitempty"`
	BearerTokenFile         string     `yaml:"bearer_token_file,omitempty"`
	TLSConfig               *TLSConfig `yaml:"tls_config,omitempty"`
	MaxRedirects            int        `yaml:"max_redirects,omitempty"`
	JSONQuery               *JSONQuery `yaml:"json_query,omitempty"`

	// Protocol 5, with TLSConfig's files and server name. ProxyURL sends the requests through an HTTP,
	// HTTPS or SOCKS 5 proxy (http://, https://, socks5:// or socks5h://, the proxy resolving the
	// target's name with either), signing in to it with ProxyAuth, whose password is a file in the
	// probe's secrets directory, never in the URL; OAuth2 gets a token with the client-credentials grant
	// and sends it as the bearer token; NTLM signs in with NTLMv2 (ntlm.go).
	ProxyURL  string     `yaml:"proxy_url,omitempty"`
	ProxyAuth *BasicAuth `yaml:"proxy_auth,omitempty"`
	OAuth2    *OAuth2    `yaml:"oauth2,omitempty"`
	NTLM      *NTLM      `yaml:"ntlm,omitempty"`

	bodyRe, bodyNotRe []*regexp.Regexp
}

// BasicAuth is HTTP basic authentication with a password from the probe's secrets directory.
type BasicAuth struct {
	Username     string `yaml:"username"`
	PasswordFile string `yaml:"password_file,omitempty"`
}

// TLSConfig changes how a server's certificate is checked. The files and the server name are of the
// fifth protocol and for the http prober only (and, from the seventh, a docker module's Engine): CAFile
// is the CA the server's certificate must chain to (in place of the system's), CertFile and KeyFile the
// client certificate the probe presents (both, in PEM), all three files in the probe's secrets
// directory; ServerName is the name the certificate must carry, sent in SNI, in place of the URL's host.
type TLSConfig struct {
	InsecureSkipVerify bool   `yaml:"insecure_skip_verify,omitempty"`
	CAFile             string `yaml:"ca_file,omitempty"`
	CertFile           string `yaml:"cert_file,omitempty"`
	KeyFile            string `yaml:"key_file,omitempty"`
	ServerName         string `yaml:"server_name,omitempty"`
}

// fifth reports whether c uses a field of the fifth protocol.
func (c *TLSConfig) fifth() bool {
	return c != nil && (c.CAFile != "" || c.CertFile != "" || c.KeyFile != "" || c.ServerName != "")
}

// OAuth2 is the client-credentials grant (RFC 6749, section 4.4): the probe asks TokenURL for a token
// as ClientID, with the secret in ClientSecretFile (a file in the probe's secrets directory; without
// one, the client is known by its certificate or by its id alone), for Scopes and with EndpointParams
// added to the request, and keeps the token until shortly before it expires.
type OAuth2 struct {
	ClientID         string            `yaml:"client_id"`
	ClientSecretFile string            `yaml:"client_secret_file,omitempty"`
	TokenURL         string            `yaml:"token_url"`
	Scopes           []string          `yaml:"scopes,omitempty"`
	EndpointParams   map[string]string `yaml:"endpoint_params,omitempty"`
}

// JSONQuery reads one value from a JSON body by a path such as data.items[0].status ($ or "" is the
// whole document) and compares it with Value: ==, !=, <, <=, >, >= (as numbers when both are numbers)
// or contains.
type JSONQuery struct {
	Path     string `yaml:"path"`
	Operator string `yaml:"operator,omitempty"`
	Value    string `yaml:"value"`
}

// JSONOperators are the comparisons a JSON query may make.
var JSONOperators = []string{"==", "!=", "<", "<=", ">", ">=", "contains"}

// TCPModule connects, optionally over TLS, and checks what the server says.
type TCPModule struct {
	IPConfig      `yaml:",inline"`
	TLS           bool            `yaml:"tls,omitempty"`
	QueryResponse []QueryResponse `yaml:"query_response,omitempty"`
	// TLSConfig (protocol 2) can skip certificate verification.
	TLSConfig *TLSConfig `yaml:"tls_config,omitempty"`
}

// QueryResponse sends a line, or waits for a line matching Expect.
type QueryResponse struct {
	Expect string `yaml:"expect,omitempty"`
	Send   string `yaml:"send,omitempty"`

	re *regexp.Regexp
}

// ICMPModule sends echo requests (ping) to the target, a host name or an address. Packets is how many
// (default 1, at most 10), a second apart; the probe succeeds when one is answered.
type ICMPModule struct {
	IPConfig `yaml:",inline"`
	Packets  int `yaml:"packets,omitempty"`
}

// DNSModule resolves the target, a name, with the probe's resolver or Server (host or host:port), and
// checks that there is an answer of QueryType (A, AAAA, CNAME, MX, NS, TXT, SRV or PTR; PTR takes an
// address) and, with Expect, that one answer is one of those listed (compared without case and the
// final dot).
type DNSModule struct {
	Server    string   `yaml:"server,omitempty"`
	QueryType string   `yaml:"query_type,omitempty"`
	Expect    []string `yaml:"expect,omitempty"`
}

// DNSTypes are the record types a DNS probe asks for.
var DNSTypes = []string{"A", "AAAA", "CNAME", "MX", "NS", "TXT", "SRV", "PTR", "CAA", "SOA"}

// RegistryModule pulls a manifest the way a container client does: /v2/, then a token from the
// realm the registry names (anonymously, or with the credentials), then HEAD the manifest. Nothing
// is downloaded. The target is the registry's base URL.
type RegistryModule struct {
	IPConfig     `yaml:",inline"`
	Repository   string `yaml:"repository,omitempty"` // such as library/busybox
	Reference    string `yaml:"reference,omitempty"`  // a tag or digest; default latest
	Username     string `yaml:"username,omitempty"`
	PasswordFile string `yaml:"password_file,omitempty"`
}

// GitModule asks a repository for its refs over smart HTTP (what git clone does first). The target is
// the repository URL.
type GitModule struct {
	IPConfig     `yaml:",inline"`
	Username     string `yaml:"username,omitempty"`
	PasswordFile string `yaml:"password_file,omitempty"`
}

// RDAPModule looks up a domain's expiry. The target is the domain.
type RDAPModule struct {
	IPConfig `yaml:",inline"`
	Server   string `yaml:"server,omitempty"` // default https://rdap.org, which redirects to the registry's server
}

// ServiceTLS is how a service prober uses TLS: with TLS it connects over TLS (PostgreSQL and MySQL ask
// for it in their own protocol first, as their clients do) and fails when the server does not offer
// it; TLSConfig can skip the certificate check. The certificate's expiry is a result, as for HTTPS.
type ServiceTLS struct {
	TLS       bool       `yaml:"tls,omitempty"`
	TLSConfig *TLSConfig `yaml:"tls_config,omitempty"`
}

// RedisModule sends PING and wants PONG, first signing in with AUTH when PasswordFile is set (as
// Username, an ACL user, when set). The target is host:port (6379 when left out).
type RedisModule struct {
	IPConfig     `yaml:",inline"`
	ServiceTLS   `yaml:",inline"`
	Username     string `yaml:"username,omitempty"`
	PasswordFile string `yaml:"password_file,omitempty"`
}

// SQLModule is a PostgreSQL, MySQL or Microsoft SQL Server check. Without Username the probe reads the
// server's greeting only: a PostgreSQL server that asks the probe to authenticate, a MySQL server's
// handshake, or a SQL Server's answer to PRELOGIN, is up. With Username it signs in (with the password
// from PasswordFile when the server asks for one) to Database, runs Query (PostgreSQL: SELECT 1 when
// empty; MySQL pings when it is empty; for SQL Server the sign-in is enough when it is empty, and
// SELECT 1 runs when only Expect is set) and, with
// Expect, wants the first value of the first row to be Expect. The target is host:port (5432, 3306 or
// 1433 when left out).
type SQLModule struct {
	IPConfig     `yaml:",inline"`
	ServiceTLS   `yaml:",inline"`
	Username     string `yaml:"username,omitempty"`
	Database     string `yaml:"database,omitempty"`
	PasswordFile string `yaml:"password_file,omitempty"`
	Query        string `yaml:"query,omitempty"`
	Expect       string `yaml:"expect,omitempty"`
}

// MongoDBModule sends the hello command, which needs no sign-in, and wants ok: 1; with RequirePrimary,
// also a writable primary. The target is host:port (27017 when left out).
//
// Protocol 5: with Username the probe then signs in, with SCRAM-SHA-256 or SCRAM-SHA-1 as the server
// offers for the user, against AuthSource (admin when empty) with the password from PasswordFile. With
// Command, a JSON object such as {"ping": 1} (its first key the command's name), it runs the command on
// Database (admin when empty) and wants ok: 1. JSONQuery must hold of the command's reply, or of
// hello's without a command, as a JSON query of an HTTP body does.
type MongoDBModule struct {
	IPConfig       `yaml:",inline"`
	ServiceTLS     `yaml:",inline"`
	RequirePrimary bool `yaml:"require_primary,omitempty"`

	Username     string     `yaml:"username,omitempty"`
	PasswordFile string     `yaml:"password_file,omitempty"`
	AuthSource   string     `yaml:"auth_source,omitempty"`
	Database     string     `yaml:"database,omitempty"`
	Command      string     `yaml:"command,omitempty"`
	JSONQuery    *JSONQuery `yaml:"json_query,omitempty"`

	command []byte // Command in BSON, made by check
}

// fifth reports whether m uses a field of the fifth protocol.
func (m *MongoDBModule) fifth() bool {
	return m.Username != "" || m.PasswordFile != "" || m.AuthSource != "" || m.Database != "" || m.Command != "" || m.JSONQuery != nil
}

// MQTTModule connects with MQTT 3.1.1 (as Username, with the password from PasswordFile, when set) and
// wants the broker to accept the connection. The target is host:port (1883, or 8883 over TLS, when
// left out).
type MQTTModule struct {
	IPConfig     `yaml:",inline"`
	ServiceTLS   `yaml:",inline"`
	Username     string `yaml:"username,omitempty"`
	PasswordFile string `yaml:"password_file,omitempty"`

	// Protocol 5: with Topic, the probe also subscribes to it (a filter, wildcards allowed) and waits,
	// within the timeout, for a message, as Uptime Kuma's MQTT monitor does: a retained one comes at once.
	// Keyword must then be in the message; JSONQuery must hold of it.
	Topic     string     `yaml:"topic,omitempty"`
	Keyword   string     `yaml:"keyword,omitempty"`
	JSONQuery *JSONQuery `yaml:"json_query,omitempty"`
}

// SMTPModule reads a mail server's greeting (220) and says EHLO; with StartTLS it then upgrades the
// connection and says EHLO again; with TLS it speaks TLS from the start (port 465). The target is
// host:port (25, or 465 with TLS, when left out).
type SMTPModule struct {
	IPConfig   `yaml:",inline"`
	ServiceTLS `yaml:",inline"`
	StartTLS   bool `yaml:"starttls,omitempty"`
}

// GRPCModule asks a gRPC server's standard health service (grpc.health.v1.Health/Check) about Service,
// the server as a whole when empty, and wants SERVING. With TLS it speaks HTTP/2 over TLS (the
// certificate's expiry is a result, and TLSConfig can skip its check); without, HTTP/2 in clear text
// (h2c, with prior knowledge), as the Blackbox Exporter's grpc prober does. Metadata are sent as
// request headers. The target is host:port.
type GRPCModule struct {
	IPConfig   `yaml:",inline"`
	ServiceTLS `yaml:",inline"`
	Service    string            `yaml:"service,omitempty"`
	Metadata   map[string]string `yaml:"metadata,omitempty"`
}

// RabbitMQModule asks a RabbitMQ node's management API (the management plugin, port 15672) whether
// an alarm is in effect in the cluster (/api/health/checks/alarms) or on the node itself
// (/api/health/checks/local-alarms), as Username with the password from PasswordFile; the user needs
// the management plugin's monitoring tag. The target is the first node's management URL, such as
// https://rabbit-1.example.com:15672; Nodes are the URLs of further nodes, asked in turn while those
// before them fail. Up when a node answers ok to both. TLSConfig can skip the certificate check.
type RabbitMQModule struct {
	IPConfig     `yaml:",inline"`
	Nodes        []string   `yaml:"nodes,omitempty"`
	Username     string     `yaml:"username,omitempty"`
	PasswordFile string     `yaml:"password_file,omitempty"`
	TLSConfig    *TLSConfig `yaml:"tls_config,omitempty"`
}

// KafkaModule asks Kafka brokers for their API versions and the cluster's metadata, in Kafka's own
// protocol. The target is a broker, host:port (9092 when left out); Brokers are further ones, asked in
// turn while those before them fail. Up when a broker answers; with Topic, the topic must exist with a
// leader for every partition; with Produce, a record holding Message is also written to the topic's
// first partition, whose leader must take it. Username signs in with SASL, with the password from
// PasswordFile, by Mechanism: plain (the default), scram-sha-256 or scram-sha-512.
type KafkaModule struct {
	IPConfig     `yaml:",inline"`
	ServiceTLS   `yaml:",inline"`
	Brokers      []string `yaml:"brokers,omitempty"`
	Topic        string   `yaml:"topic,omitempty"`
	Username     string   `yaml:"username,omitempty"`
	PasswordFile string   `yaml:"password_file,omitempty"`
	Mechanism    string   `yaml:"mechanism,omitempty"`
	Produce      bool     `yaml:"produce,omitempty"`
	Message      string   `yaml:"message,omitempty"`
}

// KafkaMechanisms are the SASL mechanisms a Kafka probe signs in with.
var KafkaMechanisms = []string{"plain", "scram-sha-256", "scram-sha-512"}

// SNMPModule gets one OID's value from an SNMP agent with SNMP v1, v2c or v3 (Version "1", "2c", the
// default, or "3"), and with Operator compares the value with Expect: ==, !=, <, <=, >, >= (as numbers
// when both are numbers) or contains, as a JSON query does; Expect alone is ==. With v1 and v2c the
// community is read from CommunityFile (public when empty). The target is host or host:port (UDP 161
// when left out).
//
// With v3 the probe signs in as Username with the User-based Security Model: AuthProtocol (MD5, SHA,
// SHA224, SHA256, SHA384 or SHA512) with the password from AuthPasswordFile authenticates each message
// (authNoPriv), and PrivProtocol (DES, or AES for AES-128) with the password from PrivPasswordFile also
// encrypts it (authPriv); without either, noAuthNoPriv. ContextName names the context, the agent's
// default when empty.
type SNMPModule struct {
	IPConfig      `yaml:",inline"`
	Version       string `yaml:"version,omitempty"`
	CommunityFile string `yaml:"community_file,omitempty"`
	OID           string `yaml:"oid,omitempty"`
	Operator      string `yaml:"operator,omitempty"`
	Expect        string `yaml:"expect,omitempty"`

	Username         string `yaml:"username,omitempty"`
	AuthProtocol     string `yaml:"auth_protocol,omitempty"`
	AuthPasswordFile string `yaml:"auth_password_file,omitempty"`
	PrivProtocol     string `yaml:"priv_protocol,omitempty"`
	PrivPasswordFile string `yaml:"priv_password_file,omitempty"`
	ContextName      string `yaml:"context_name,omitempty"`
}

// SNMPVersions are the SNMP versions an SNMP probe speaks.
var SNMPVersions = []string{"1", "2c", "3"}

// SNMPAuthProtocols are the SNMP v3 authentication protocols: HMAC-MD5-96 and HMAC-SHA-96 (RFC 3414),
// and the HMAC-SHA-2 ones of RFC 7860.
var SNMPAuthProtocols = []string{"MD5", "SHA", "SHA224", "SHA256", "SHA384", "SHA512"}

// SNMPPrivProtocols are the SNMP v3 privacy protocols: CBC-DES (RFC 3414) and CFB128-AES-128 (RFC 3826).
var SNMPPrivProtocols = []string{"DES", "AES"}

// RADIUSModule sends an Access-Request (RFC 2865) for Username with the password from PasswordFile
// (PAP), signed with the shared secret from SecretFile, naming the probe NASIdentifier when set, and
// with CalledStationID and CallingStationID when set; up on Access-Accept. The target is host or
// host:port (UDP 1812 when left out).
type RADIUSModule struct {
	IPConfig         `yaml:",inline"`
	Username         string `yaml:"username,omitempty"`
	PasswordFile     string `yaml:"password_file,omitempty"`
	SecretFile       string `yaml:"secret_file,omitempty"`
	NASIdentifier    string `yaml:"nas_identifier,omitempty"`
	CalledStationID  string `yaml:"called_station_id,omitempty"`
	CallingStationID string `yaml:"calling_station_id,omitempty"`
}

// DockerModule names a Docker Engine on TCP that the docker prober asks in place of the probe's own:
// Host is tcp://host:port, as a Docker host in Beacon's catalogue gives it. With TLS the probe speaks TLS
// to it, as docker --tlsverify does: the Engine's certificate is checked against TLSConfig's CAFile (the
// probe's roots without one) for ServerName (the host's name without one), or not at all with
// InsecureSkipVerify, and the probe presents the client certificate in CertFile and KeyFile; the files
// are in the probe's secrets directory. Without Host, the probe asks its operator's Engine
// (Prober.DockerHost): a module never names a Unix socket, so that whoever changes the configuration
// cannot have a probe open a socket on its host.
type DockerModule struct {
	IPConfig  `yaml:",inline"`
	Host      string     `yaml:"host,omitempty"`
	TLS       bool       `yaml:"tls,omitempty"`
	TLSConfig *TLSConfig `yaml:"tls_config,omitempty"`
}

// check checks a docker module's Engine. Its errors name the fields as the module file does.
func (d *DockerModule) check() error {
	if d.Host == "" {
		if *d != (DockerModule{}) {
			return errors.New("docker: tls, tls_config and the IP version go with docker.host, an Engine on TCP")
		}
		return nil
	}
	if network, _, err := DockerEndpoint(d.Host); err != nil || network != "tcp" {
		return fmt.Errorf("docker.host %q: tcp://host:port, an Engine on TCP; the probe's own Engine, on its socket, is its operator's "+
			"(beacon-probe -docker-host), never a module's", d.Host)
	}
	if p := d.PreferredIPProtocol; p != "" && p != "ip4" && p != "ip6" {
		return fmt.Errorf("preferred_ip_protocol must be ip4 or ip6, not %q", p)
	}
	if c := d.TLSConfig; c != nil {
		switch {
		case !d.TLS:
			return errors.New("docker.tls_config needs docker.tls")
		case (c.CertFile == "") != (c.KeyFile == ""):
			return errors.New("docker.tls_config: cert_file and key_file go together (they may name the same file)")
		case c.ServerName != "" && !validServerName(c.ServerName):
			return fmt.Errorf("docker.tls_config.server_name %q: a host name such as docker.example.com", c.ServerName)
		}
	}
	return nil
}

// GameModule asks a game server for its status in the game's own protocol: minecraft, Minecraft Java
// edition's server list ping (TCP 25565 when the target names no port), or source, the Source engine's
// A2S_INFO query (UDP 27015); from the seventh protocol also bedrock, Minecraft Bedrock edition's
// unconnected ping (UDP 19132), quake3, id Tech 3's getstatus (UDP 27960), or fivem, a FiveM or RedM
// server's info.json and players.json (HTTP on TCP 30120). Up when the server answers; the players
// online and the most it takes are results (probe_game_players, probe_game_max_players).
type GameModule struct {
	IPConfig `yaml:",inline"`
	Protocol string `yaml:"protocol,omitempty"`
}

// GameProtocols are the game query protocols a game probe speaks.
var GameProtocols = []string{"minecraft", "source", "bedrock", "quake3", "fivem"}

// SeventhGameProtocols are the game query protocols of the seventh probe protocol.
var SeventhGameProtocols = []string{"bedrock", "quake3", "fivem"}

// BrowserModule loads the target, an http:// or https:// URL, in a real browser (browser.go) and
// wants the main document's status to be one of ValidStatusCodes (any 2xx without them), the page to
// load within the timeout and, with Keyword (a regular expression), the page's text once its scripts
// ran to match it (with KeywordAbsent, not to). ViewportWidth and ViewportHeight size the page (1280 by
// 720 when left out); TLSConfig can skip the certificate check (insecure_skip_verify alone).
type BrowserModule struct {
	ValidStatusCodes []int      `yaml:"valid_status_codes,omitempty"`
	Keyword          string     `yaml:"keyword,omitempty"`
	KeywordAbsent    bool       `yaml:"keyword_absent,omitempty"`
	ViewportWidth    int        `yaml:"viewport_width,omitempty"`
	ViewportHeight   int        `yaml:"viewport_height,omitempty"`
	TLSConfig        *TLSConfig `yaml:"tls_config,omitempty"`

	keyword *regexp.Regexp
}

// The viewport a browser probe gives a page: its size when the module names none, and the bounds.
const (
	DefaultViewportWidth  = 1280
	DefaultViewportHeight = 720
	MinViewport           = 200
	MaxViewportWidth      = 1920
	MaxViewportHeight     = 1080
)

// check checks a browser module and compiles its keyword.
func (b *BrowserModule) check() error {
	b.keyword = nil
	if b.Keyword != "" {
		re, err := regexp.Compile(b.Keyword)
		if err != nil {
			return fmt.Errorf("browser.keyword %q: %w", b.Keyword, err)
		}
		b.keyword = re
	} else if b.KeywordAbsent {
		return errors.New("browser.keyword_absent needs browser.keyword")
	}
	for _, c := range b.ValidStatusCodes {
		if c < 100 || c > 599 {
			return fmt.Errorf("browser.valid_status_codes: %d is not an HTTP status", c)
		}
	}
	if w := b.ViewportWidth; w != 0 && (w < MinViewport || w > MaxViewportWidth) {
		return fmt.Errorf("browser.viewport_width: between %d and %d", MinViewport, MaxViewportWidth)
	}
	if h := b.ViewportHeight; h != 0 && (h < MinViewport || h > MaxViewportHeight) {
		return fmt.Errorf("browser.viewport_height: between %d and %d", MinViewport, MaxViewportHeight)
	}
	if b.TLSConfig.fifth() {
		return errors.New("browser.tls_config: insecure_skip_verify alone; the browser checks certificates against its own roots")
	}
	return nil
}

// Duration is a time.Duration written as "20s" in YAML.
type Duration time.Duration

// UnmarshalYAML reads "20s".
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %q is not a duration such as 20s", n.Line, n.Value)
	}
	*d = Duration(v)
	return nil
}

// MarshalYAML writes "20s".
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// IsZero lets omitempty leave out a zero duration.
func (d Duration) IsZero() bool { return d == 0 }

// Protocol is the probe protocol a probe needs to run the module: 1 for what every probe knows, 2 for a
// prober or a field added with ping and DNS, 3 for a service prober, 4 for grpc and docker, 5 for an
// HTTP proxy, client certificate, CA, server name, OAuth 2 or NTLM, an MQTT topic, a MongoDB sign-in,
// command or JSON query, and for the fifth protocol's probers, 6 for the browser prober, 7 for a Docker
// Engine on TCP, the tailscale prober and the game protocols bedrock, quake3 and fivem.
func (m *Module) Protocol() int {
	h := m.HTTP
	switch {
	case m.Docker != (DockerModule{}), slices.Contains(SeventhProbers, m.Prober), slices.Contains(SeventhGameProtocols, m.Game.Protocol):
		return 7
	case slices.Contains(SixthProbers, m.Prober):
		return 6
	case h.ProxyURL != "", h.ProxyAuth != nil, h.OAuth2 != nil, h.NTLM != nil, h.TLSConfig.fifth(), slices.Contains(FifthProbers, m.Prober), m.MQTT.Topic != "", m.MongoDB.fifth(),
		m.DNS.QueryType == "CAA", m.DNS.QueryType == "SOA":
		return 5
	case slices.Contains(FourthProbers, m.Prober):
		return 4
	case slices.Contains(ServiceProbers, m.Prober):
		return 3
	case !slices.Contains(LegacyProbers, m.Prober),
		h.Body != "", len(h.FailIfBodyMatchesRegexp) > 0, h.BasicAuth != nil, h.BearerTokenFile != "",
		h.TLSConfig != nil, h.MaxRedirects != 0, h.JSONQuery != nil,
		m.TCP.TLSConfig != nil, m.ICMP != (ICMPModule{}), len(m.DNS.Expect) > 0 || m.DNS.Server != "" || m.DNS.QueryType != "":
		return 2
	}
	return 1
}

// LoadModules reads and checks a module file.
func LoadModules(path string) (*Modules, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err != nil {
		return nil, err
	}
	return ParseModules(b)
}

// ParseModules is LoadModules without the file.
func ParseModules(b []byte) (*Modules, error) {
	ms := &Modules{}
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(ms); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("modules: %w", err)
	}
	var errs []error
	for name, m := range ms.Modules {
		if m == nil {
			errs = append(errs, fmt.Errorf("module %s is empty", name))
			continue
		}
		if err := m.check(); err != nil {
			errs = append(errs, fmt.Errorf("module %s: %w", name, err))
		}
	}
	return ms, errors.Join(errs...)
}

// ParseModulesLenient reads a module file a module at a time, as a probe does: a module it cannot read
// (a newer gateway's prober or field) is left out, and said in the errors, while the others are kept.
// Only a file that is not a module file at all is an error with no modules.
func ParseModulesLenient(b []byte) (*Modules, []error) {
	var doc struct {
		Modules map[string]yaml.Node `yaml:"modules"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, []error{fmt.Errorf("modules: %w", err)}
	}
	ms := &Modules{Modules: map[string]*Module{}}
	var errs []error
	for name, node := range doc.Modules {
		out, err := yaml.Marshal(&node)
		if err != nil {
			errs = append(errs, fmt.Errorf("module %s: %w", name, err))
			continue
		}
		m := &Module{}
		dec := yaml.NewDecoder(strings.NewReader(string(out)))
		dec.KnownFields(true)
		if err := dec.Decode(m); err != nil && !errors.Is(err, io.EOF) {
			errs = append(errs, fmt.Errorf("module %s: %w", name, err))
			continue
		}
		if err := m.check(); err != nil {
			errs = append(errs, fmt.Errorf("module %s: %w", name, err))
			continue
		}
		ms.Modules[name] = m
	}
	return ms, errs
}

// Check checks a module made in code (package monitor compiles them) as ParseModules checks a file's.
func (m *Module) Check() error { return m.check() }

func (m *Module) check() error {
	if !slices.Contains(Probers, m.Prober) {
		return fmt.Errorf("prober must be one of %s, not %q", strings.Join(Probers, ", "), m.Prober)
	}
	if m.Timeout == 0 {
		m.Timeout = Duration(10 * time.Second)
	}
	for _, ip := range []IPConfig{m.HTTP.IPConfig, m.TCP.IPConfig, m.ICMP.IPConfig, m.Registry.IPConfig, m.Git.IPConfig, m.RDAP.IPConfig,
		m.Redis.IPConfig, m.Postgres.IPConfig, m.MySQL.IPConfig, m.MongoDB.IPConfig, m.MQTT.IPConfig, m.SMTP.IPConfig, m.GRPC.IPConfig,
		m.RabbitMQ.IPConfig, m.Kafka.IPConfig, m.SQLServer.IPConfig, m.SNMP.IPConfig, m.RADIUS.IPConfig, m.Game.IPConfig} {
		if p := ip.PreferredIPProtocol; p != "" && p != "ip4" && p != "ip6" {
			return fmt.Errorf("preferred_ip_protocol must be ip4 or ip6, not %q", p)
		}
	}
	m.HTTP.bodyRe, m.HTTP.bodyNotRe = nil, nil
	for _, s := range m.HTTP.FailIfBodyNotMatchesRegexp {
		re, err := regexp.Compile(s)
		if err != nil {
			return fmt.Errorf("fail_if_body_not_matches_regexp %q: %w", s, err)
		}
		m.HTTP.bodyRe = append(m.HTTP.bodyRe, re)
	}
	for _, s := range m.HTTP.FailIfBodyMatchesRegexp {
		re, err := regexp.Compile(s)
		if err != nil {
			return fmt.Errorf("fail_if_body_matches_regexp %q: %w", s, err)
		}
		m.HTTP.bodyNotRe = append(m.HTTP.bodyNotRe, re)
	}
	if q := m.HTTP.JSONQuery; q != nil {
		if q.Operator == "" {
			q.Operator = "=="
		}
		if !slices.Contains(JSONOperators, q.Operator) {
			return fmt.Errorf("json_query.operator must be one of %s, not %q", strings.Join(JSONOperators, " "), q.Operator)
		}
		if _, err := parseJSONPath(q.Path); err != nil {
			return fmt.Errorf("json_query.path %q: %w", q.Path, err)
		}
	}
	if q := m.MQTT; q.Topic == "" && (q.Keyword != "" || q.JSONQuery != nil) {
		return errors.New("mqtt.keyword and mqtt.json_query check a message: they need mqtt.topic")
	} else if len(q.Topic) > 1024 || strings.ContainsAny(q.Topic, "\x00") {
		return errors.New("mqtt.topic is a topic filter of at most 1024 bytes")
	}
	if q := m.MQTT.JSONQuery; q != nil {
		if q.Operator == "" {
			q.Operator = "=="
		}
		if !slices.Contains(JSONOperators, q.Operator) {
			return fmt.Errorf("mqtt.json_query.operator must be one of %s, not %q", strings.Join(JSONOperators, " "), q.Operator)
		}
		if _, err := parseJSONPath(q.Path); err != nil {
			return fmt.Errorf("mqtt.json_query.path %q: %w", q.Path, err)
		}
	}
	if m.HTTP.MaxRedirects < 0 || m.HTTP.MaxRedirects > 30 {
		return errors.New("max_redirects must be between 0 and 30")
	}
	if m.HTTP.BasicAuth != nil && m.HTTP.BasicAuth.Username == "" {
		return errors.New("basic_auth needs a username")
	}
	if err := m.HTTP.checkFifth(); err != nil {
		return err
	}
	for _, c := range []*TLSConfig{m.TCP.TLSConfig, m.Redis.TLSConfig, m.Postgres.TLSConfig, m.MySQL.TLSConfig, m.MongoDB.TLSConfig,
		m.MQTT.TLSConfig, m.SMTP.TLSConfig, m.GRPC.TLSConfig, m.RabbitMQ.TLSConfig, m.Kafka.TLSConfig, m.SQLServer.TLSConfig} {
		if c.fifth() {
			return errors.New("tls_config: ca_file, cert_file, key_file and server_name are for the http prober only, and docker.tls_config")
		}
	}
	for i := range m.TCP.QueryResponse {
		q := &m.TCP.QueryResponse[i]
		if q.Expect != "" {
			re, err := regexp.Compile(q.Expect)
			if err != nil {
				return fmt.Errorf("query_response expect %q: %w", q.Expect, err)
			}
			q.re = re
		}
	}
	if m.ICMP.Packets < 0 || m.ICMP.Packets > 10 {
		return errors.New("icmp.packets must be between 1 and 10")
	}
	if m.Prober == "dns" {
		if m.DNS.QueryType == "" {
			m.DNS.QueryType = "A"
		}
		m.DNS.QueryType = strings.ToUpper(m.DNS.QueryType)
		if !slices.Contains(DNSTypes, m.DNS.QueryType) {
			return fmt.Errorf("dns.query_type must be one of %s, not %q", strings.Join(DNSTypes, ", "), m.DNS.QueryType)
		}
	}
	if m.Prober == "registry" && m.Registry.Repository == "" {
		return errors.New("a registry probe needs registry.repository")
	}
	if err := m.checkServices(); err != nil {
		return err
	}
	if err := m.GRPC.check(); err != nil {
		return err
	}
	if err := m.checkFifthProbers(); err != nil {
		return err
	}
	if err := m.Browser.check(); err != nil {
		return err
	}
	if m.Prober != "docker" && m.Docker != (DockerModule{}) {
		return errors.New("docker: the settings of the docker prober alone")
	}
	if err := m.Docker.check(); err != nil {
		return err
	}
	if m.HTTP.Method == "" {
		m.HTTP.Method = "GET"
	}
	if m.Registry.Reference == "" {
		m.Registry.Reference = "latest"
	}
	if m.RDAP.Server == "" {
		m.RDAP.Server = "https://rdap.org"
	}
	return nil
}
