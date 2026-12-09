package monitor

import (
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/probe"
)

// The types of the fifth probe protocol: RabbitMQ, Kafka, Microsoft SQL Server, SNMP, RADIUS and game
// servers. Their settings are tidied and checked here; what a probe would refuse of the modules they
// compile to (package probe) is refused here too, in the probe's words.

// RabbitMQ asks the management API of the node at the target (its management URL, such as
// https://rabbit.example.com:15672), then of Nodes in turn, whether an alarm is in effect, as Username
// (a user with the monitoring tag) with the password in PasswordFile.
type RabbitMQ struct {
	Nodes        []string `json:"nodes,omitempty" yaml:"nodes,omitempty"`
	Username     string   `json:"username,omitempty" yaml:"username,omitempty"`
	PasswordFile string   `json:"password_file,omitempty" yaml:"password_file,omitempty"`
	IgnoreTLS    bool     `json:"ignore_tls,omitempty" yaml:"ignore_tls,omitempty"`
}

// Kafka asks the broker at the target, then Brokers in turn, for the cluster's metadata: with Topic,
// the topic must exist with a leader for every partition; with Produce, a record holding Message is
// written to it. Username signs in with SASL with the password in PasswordFile, by Mechanism: plain
// (when empty), scram-sha-256 or scram-sha-512; TLS speaks TLS.
type Kafka struct {
	Brokers      []string `json:"brokers,omitempty" yaml:"brokers,omitempty"`
	Topic        string   `json:"topic,omitempty" yaml:"topic,omitempty"`
	TLS          bool     `json:"tls,omitempty" yaml:"tls,omitempty"`
	IgnoreTLS    bool     `json:"ignore_tls,omitempty" yaml:"ignore_tls,omitempty"`
	Username     string   `json:"username,omitempty" yaml:"username,omitempty"`
	PasswordFile string   `json:"password_file,omitempty" yaml:"password_file,omitempty"`
	Mechanism    string   `json:"mechanism,omitempty" yaml:"mechanism,omitempty"`
	Produce      bool     `json:"produce,omitempty" yaml:"produce,omitempty"`
	Message      string   `json:"message,omitempty" yaml:"message,omitempty"`
}

// SNMP gets OID from the agent at the target with Version (1, 3, or 2c when empty); with Operator it
// compares the value with Expected (Expected alone is ==). Versions 1 and 2c send the community in
// CommunityFile (public when empty). Version 3 signs in as Username: with AuthProtocol and the password
// in AuthPasswordFile (authNoPriv), and also PrivProtocol and the password in PrivPasswordFile
// (authPriv), or with neither (noAuthNoPriv); ContextName names the context.
type SNMP struct {
	Version       string `json:"version,omitempty" yaml:"version,omitempty"`
	CommunityFile string `json:"community_file,omitempty" yaml:"community_file,omitempty"`
	OID           string `json:"oid,omitempty" yaml:"oid,omitempty"`
	Operator      string `json:"operator,omitempty" yaml:"operator,omitempty"`
	Expected      string `json:"expected,omitempty" yaml:"expected,omitempty"`

	Username         string `json:"username,omitempty" yaml:"username,omitempty"`
	AuthProtocol     string `json:"auth_protocol,omitempty" yaml:"auth_protocol,omitempty"`
	AuthPasswordFile string `json:"auth_password_file,omitempty" yaml:"auth_password_file,omitempty"`
	PrivProtocol     string `json:"priv_protocol,omitempty" yaml:"priv_protocol,omitempty"`
	PrivPasswordFile string `json:"priv_password_file,omitempty" yaml:"priv_password_file,omitempty"`
	ContextName      string `json:"context_name,omitempty" yaml:"context_name,omitempty"`
}

// RADIUS signs Username in at the server at the target with the password in PasswordFile (PAP), as a
// client known by the shared secret in SecretFile and named NASIdentifier (beacon-probe when empty),
// sending CalledStationID and CallingStationID when set.
type RADIUS struct {
	Username         string `json:"username,omitempty" yaml:"username,omitempty"`
	PasswordFile     string `json:"password_file,omitempty" yaml:"password_file,omitempty"`
	SecretFile       string `json:"secret_file,omitempty" yaml:"secret_file,omitempty"`
	NASIdentifier    string `json:"nas_identifier,omitempty" yaml:"nas_identifier,omitempty"`
	CalledStationID  string `json:"called_station_id,omitempty" yaml:"called_station_id,omitempty"`
	CallingStationID string `json:"calling_station_id,omitempty" yaml:"calling_station_id,omitempty"`
}

// Game asks the game server at the target for its status in Protocol: minecraft (Java edition's server
// list ping), source (the Source engine's A2S_INFO), and from the seventh probe protocol bedrock
// (Minecraft Bedrock edition's unconnected ping), quake3 (id Tech 3's getstatus) or fivem (a FiveM or
// RedM server's info.json and players.json).
type Game struct {
	Protocol string `json:"protocol,omitempty" yaml:"protocol,omitempty"`
}

// fifthTypes are the types this file handles.
var fifthTypes = []string{TypeRabbitMQ, TypeKafka, TypeSQLServer, TypeSNMP, TypeRADIUS, TypeGame}

// normalizeFifth drops the settings of the fifth protocol's types other than m's own, and tidies its
// own.
func (m *Monitor) normalizeFifth() {
	if m.Type != TypeRabbitMQ {
		m.RabbitMQ = nil
	}
	if m.Type != TypeKafka {
		m.Kafka = nil
	}
	if m.Type != TypeSQLServer {
		m.SQLServer = nil
	}
	if m.Type != TypeSNMP {
		m.SNMP = nil
	}
	if m.Type != TypeRADIUS {
		m.RADIUS = nil
	}
	if m.Type != TypeGame {
		m.Game = nil
	}
	if r := m.RabbitMQ; r != nil {
		r.Username, r.Nodes = strings.TrimSpace(r.Username), tidyOrdered(r.Nodes, m.Target)
	}
	if k := m.Kafka; k != nil {
		k.Topic, k.Username = strings.TrimSpace(k.Topic), strings.TrimSpace(k.Username)
		k.Brokers = tidyOrdered(k.Brokers, m.Target)
		k.IgnoreTLS = k.IgnoreTLS && k.TLS
		if k.Mechanism = strings.ToLower(strings.TrimSpace(k.Mechanism)); k.Mechanism == "plain" {
			k.Mechanism = ""
		}
		if !k.Produce {
			k.Message = ""
		}
	}
	if s := m.SNMP; s != nil {
		s.Version = strings.ToLower(strings.TrimSpace(s.Version))
		if s.Version == "2c" {
			s.Version = ""
		}
		s.OID = strings.TrimPrefix(strings.TrimSpace(s.OID), ".")
		s.Operator = strings.TrimSpace(s.Operator)
		if s.Operator == "" && s.Expected != "" {
			s.Operator = "=="
		}
		s.Username, s.ContextName = strings.TrimSpace(s.Username), strings.TrimSpace(s.ContextName)
		s.AuthProtocol = strings.ToUpper(strings.TrimSpace(s.AuthProtocol))
		s.PrivProtocol = strings.ToUpper(strings.TrimSpace(s.PrivProtocol))
	}
	if r := m.RADIUS; r != nil {
		r.Username, r.NASIdentifier = strings.TrimSpace(r.Username), strings.TrimSpace(r.NASIdentifier)
		r.CalledStationID, r.CallingStationID = strings.TrimSpace(r.CalledStationID), strings.TrimSpace(r.CallingStationID)
	}
	if g := m.Game; g != nil {
		g.Protocol = strings.ToLower(strings.TrimSpace(g.Protocol))
	}
}

// tidyOrdered trims each of in and drops the empty ones, those named before and the target, keeping
// the order: the order in which they are asked.
func tidyOrdered(in []string, target string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && s != target && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// checkFifth checks the settings of the fifth protocol's types, other than SQL Server's (checked with
// PostgreSQL's and MySQL's): what the probes would refuse of the module the monitor compiles to.
func (m *Monitor) checkFifth(bad func(string, ...any)) {
	if !slices.Contains(fifthTypes, m.Type) || m.Type == TypeSQLServer {
		return
	}
	if _, err := m.Module(); err != nil {
		bad("%v", err)
	}
}

// moduleFifth fills in the module of a type of the fifth protocol; false for another type.
func (m *Monitor) moduleFifth(mod *probe.Module, ip probe.IPConfig) bool {
	switch m.Type {
	case TypeRabbitMQ:
		r := orZero(m.RabbitMQ)
		mod.RabbitMQ = probe.RabbitMQModule{IPConfig: ip, Nodes: slices.Clone(r.Nodes), Username: r.Username, PasswordFile: r.PasswordFile}
		if r.IgnoreTLS {
			mod.RabbitMQ.TLSConfig = &probe.TLSConfig{InsecureSkipVerify: true}
		}
	case TypeKafka:
		k := orZero(m.Kafka)
		mod.Kafka = probe.KafkaModule{IPConfig: ip, ServiceTLS: serviceTLS(k.TLS, k.IgnoreTLS), Brokers: slices.Clone(k.Brokers), Topic: k.Topic,
			Username: k.Username, PasswordFile: k.PasswordFile, Mechanism: k.Mechanism, Produce: k.Produce, Message: k.Message}
	case TypeSQLServer:
		mod.SQLServer = sqlModule(ip, m.SQLServer)
	case TypeSNMP:
		s := orZero(m.SNMP)
		mod.SNMP = probe.SNMPModule{IPConfig: ip, Version: s.Version, CommunityFile: s.CommunityFile, OID: s.OID, Operator: s.Operator,
			Expect: s.Expected, Username: s.Username, AuthProtocol: s.AuthProtocol, AuthPasswordFile: s.AuthPasswordFile,
			PrivProtocol: s.PrivProtocol, PrivPasswordFile: s.PrivPasswordFile, ContextName: s.ContextName}
	case TypeRADIUS:
		r := orZero(m.RADIUS)
		mod.RADIUS = probe.RADIUSModule{IPConfig: ip, Username: r.Username, PasswordFile: r.PasswordFile, SecretFile: r.SecretFile,
			NASIdentifier: r.NASIdentifier, CalledStationID: r.CalledStationID, CallingStationID: r.CallingStationID}
	case TypeGame:
		mod.Game = probe.GameModule{IPConfig: ip, Protocol: orZero(m.Game).Protocol}
	default:
		return false
	}
	return true
}

// cloneFifth deep-copies the fifth protocol's settings into c.
func (m *Monitor) cloneFifth(c *Monitor) {
	c.SQLServer, c.SNMP, c.RADIUS, c.Game = clonePtr(m.SQLServer), clonePtr(m.SNMP), clonePtr(m.RADIUS), clonePtr(m.Game)
	if m.RabbitMQ != nil {
		r := *m.RabbitMQ
		r.Nodes = slices.Clone(m.RabbitMQ.Nodes)
		c.RabbitMQ = &r
	}
	if m.Kafka != nil {
		k := *m.Kafka
		k.Brokers = slices.Clone(m.Kafka.Brokers)
		c.Kafka = &k
	}
}
