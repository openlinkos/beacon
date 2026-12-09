package monitor

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/probe"
)

// RabbitMQ, Kafka, SQL Server, SNMP, RADIUS and game servers: their settings are tidied and checked,
// compile to the probers of the fifth protocol (so that a probe of protocol 4 neither gets them nor
// fails them), and leave nothing behind when the type changes.
func TestFifthTypes(t *testing.T) {
	check := func(m *Monitor) error {
		t.Helper()
		m.Normalize()
		return m.Check(Known{})
	}
	good := []Monitor{
		{ID: "rabbit", Type: TypeRabbitMQ, Target: "https://rabbit-1.example.com:15672", RabbitMQ: &RabbitMQ{Username: " probe ",
			PasswordFile: "rabbit-password", Nodes: []string{"https://rabbit-2.example.com:15672", " ", "https://rabbit-1.example.com:15672"}}},
		{ID: "kafka", Type: TypeKafka, Target: "kafka-1.example.com", Kafka: &Kafka{Brokers: []string{"kafka-2.example.com:9093"},
			Topic: "orders", TLS: true, Username: "probe", PasswordFile: "kafka-password", Produce: true, Message: "ping"}},
		{ID: "kafka-plain", Type: TypeKafka, Target: "10.0.0.7:9092"},
		{ID: "kafka-scram", Type: TypeKafka, Target: "kafka.example.com", Kafka: &Kafka{Username: "probe", PasswordFile: "kafka-password",
			Mechanism: " SCRAM-SHA-512 "}},
		{ID: "mssql", Type: TypeSQLServer, Target: "sql.example.com", SQLServer: &SQL{Username: "probe", PasswordFile: "mssql", Database: "shop"}},
		{ID: "mssql-greeting", Type: TypeSQLServer, Target: "sql.example.com:14330"},
		{ID: "switch", Type: TypeSNMP, Target: "192.0.2.10", SNMP: &SNMP{OID: ".1.3.6.1.2.1.1.3.0", Version: "2C", Expected: "0", Operator: ">"}},
		{ID: "printer", Type: TypeSNMP, Target: "printer.example.com:1161", SNMP: &SNMP{OID: "1.3.6.1.2.1.1.1.0", Version: "1",
			CommunityFile: "snmp-community", Expected: "LaserJet"}},
		{ID: "switch-v3", Type: TypeSNMP, Target: "192.0.2.11", SNMP: &SNMP{OID: "1.3.6.1.2.1.1.3.0", Version: "3", Username: " probe ",
			AuthProtocol: "sha256", AuthPasswordFile: "snmp-auth", PrivProtocol: " aes ", PrivPasswordFile: "snmp-priv", ContextName: "vlan-10"}},
		{ID: "radius", Type: TypeRADIUS, Target: "radius.example.com", RADIUS: &RADIUS{Username: "probe", PasswordFile: "radius-password",
			SecretFile: "radius-secret", NASIdentifier: "edge-a", CalledStationID: " AA-BB-CC-DD-EE-FF:corp ", CallingStationID: "11-22-33-44-55-66"}},
		{ID: "mc", Type: TypeGame, Target: "mc.example.com", Game: &Game{Protocol: " Minecraft "}},
		{ID: "cs", Type: TypeGame, Target: "cs.example.com:27016", Game: &Game{Protocol: "source"}},
	}
	ms := &probe.Modules{Modules: map[string]*probe.Module{}}
	for i := range good {
		m := &good[i]
		if err := check(m); err != nil {
			t.Errorf("%s: %v", m.ID, err)
			continue
		}
		mod, err := m.Module()
		if err != nil {
			t.Errorf("%s: %v", m.ID, err)
			continue
		}
		if mod.Prober != m.Type || mod.Protocol() != 5 {
			t.Errorf("%s: prober %s, protocol %d", m.ID, mod.Prober, mod.Protocol())
		}
		ms.Modules[ModuleName(m.ID)] = mod
	}
	// every file the modules name is a file name in the secrets directory, and a probe reads them back
	if err := probe.CheckSecretFiles(ms); err != nil {
		t.Error(err)
	}
	out, err := yaml.Marshal(ms)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := probe.ParseModules(out); err != nil || len(back.Modules) != len(good) {
		t.Fatalf("the modules read back: %v", err)
	}

	r := good[0]
	if r.RabbitMQ.Username != "probe" || len(r.RabbitMQ.Nodes) != 1 || r.RabbitMQ.Nodes[0] != "https://rabbit-2.example.com:15672" {
		t.Errorf("rabbitmq normalised: %+v", r.RabbitMQ)
	}
	k, _ := good[1].Module()
	if km := k.Kafka; !km.TLS || km.Topic != "orders" || !km.Produce || km.Message != "ping" || km.Brokers[0] != "kafka-2.example.com:9093" {
		t.Errorf("kafka module: %+v", km)
	}
	if k, _ := good[3].Module(); k.Kafka.Mechanism != "scram-sha-512" {
		t.Errorf("the mechanism normalised: %q", k.Kafka.Mechanism)
	}
	s := good[6]
	if s.SNMP.OID != "1.3.6.1.2.1.1.3.0" || s.SNMP.Version != "" {
		t.Errorf("snmp normalised: %+v", s.SNMP)
	}
	if p := good[7]; p.SNMP.Operator != "==" {
		t.Errorf("an expected value alone is ==: %+v", p.SNMP)
	}
	if v3, _ := good[8].Module(); v3.SNMP.Version != "3" || v3.SNMP.Username != "probe" || v3.SNMP.AuthProtocol != "SHA256" ||
		v3.SNMP.PrivProtocol != "AES" || v3.SNMP.PrivPasswordFile != "snmp-priv" || v3.SNMP.ContextName != "vlan-10" {
		t.Errorf("snmp v3 module: %+v", v3.SNMP)
	}
	if rm, _ := good[9].Module(); rm.RADIUS.CalledStationID != "AA-BB-CC-DD-EE-FF:corp" || rm.RADIUS.CallingStationID != "11-22-33-44-55-66" {
		t.Errorf("radius module: %+v", rm.RADIUS)
	}
	if g := good[10]; g.Game.Protocol != "minecraft" {
		t.Errorf("game normalised: %+v", g.Game)
	}
	c := good[1].Clone()
	c.Kafka.Brokers[0] = "other"
	if good[1].Kafka.Brokers[0] == "other" {
		t.Error("a clone shares the brokers")
	}

	for want, m := range map[string]Monitor{
		"target: the node's management URL": {ID: "a", Type: TypeRabbitMQ, Target: "rabbit.example.com:5672", RabbitMQ: &RabbitMQ{Username: "u"}},
		"rabbitmq: a username":              {ID: "a", Type: TypeRabbitMQ, Target: "https://rabbit.example.com:15672"},
		"rabbitmq.nodes":                    {ID: "a", Type: TypeRabbitMQ, Target: "https://r.example.com", RabbitMQ: &RabbitMQ{Username: "u", Nodes: []string{"amqp://r2"}}},
		"target: a host":                    {ID: "a", Type: TypeKafka, Target: "kafka://kafka.example.com"},
		"kafka.topic":                       {ID: "a", Type: TypeKafka, Target: "kafka.example.com", Kafka: &Kafka{Topic: "no spaces"}},
		"produce needs a topic":             {ID: "a", Type: TypeKafka, Target: "kafka.example.com", Kafka: &Kafka{Produce: true}},
		"kafka.password_file":               {ID: "a", Type: TypeKafka, Target: "kafka.example.com", Kafka: &Kafka{Username: "u", PasswordFile: "/etc/kafka/jaas.conf"}},
		"sqlserver.username":                {ID: "a", Type: TypeSQLServer, Target: "sql.example.com", SQLServer: &SQL{Query: "SELECT 1"}},
		"snmp: the oid":                     {ID: "a", Type: TypeSNMP, Target: "192.0.2.1"},
		"snmp.":                             {ID: "a", Type: TypeSNMP, Target: "192.0.2.1", SNMP: &SNMP{OID: "1.3.6.1", Version: "3"}},
		"oid":                               {ID: "a", Type: TypeSNMP, Target: "192.0.2.1", SNMP: &SNMP{OID: "iso.org.dod"}},
		"snmp.priv_protocol needs": {ID: "a", Type: TypeSNMP, Target: "192.0.2.1", SNMP: &SNMP{OID: "1.3.6.1", Version: "3", Username: "u",
			PrivProtocol: "AES", PrivPasswordFile: "p"}},
		"snmp.auth_password_file": {ID: "a", Type: TypeSNMP, Target: "192.0.2.1", SNMP: &SNMP{OID: "1.3.6.1", Version: "3", Username: "u",
			AuthProtocol: "SHA", AuthPasswordFile: "/etc/pw"}},
		"are for SNMP v3":                   {ID: "a", Type: TypeSNMP, Target: "192.0.2.1", SNMP: &SNMP{OID: "1.3.6.1", Username: "u"}},
		"kafka.mechanism":                   {ID: "a", Type: TypeKafka, Target: "kafka.example.com", Kafka: &Kafka{Username: "u", Mechanism: "gssapi"}},
		"radius: a username and the shared": {ID: "a", Type: TypeRADIUS, Target: "radius.example.com", RADIUS: &RADIUS{Username: "u"}},
		"radius.secret_file":                {ID: "a", Type: TypeRADIUS, Target: "radius.example.com", RADIUS: &RADIUS{Username: "u", SecretFile: "../secret"}},
		"game: the protocol":                {ID: "a", Type: TypeGame, Target: "mc.example.com"},
		"game.protocol must be":             {ID: "a", Type: TypeGame, Target: "mc.example.com", Game: &Game{Protocol: "quake2"}},
	} {
		if err := check(&m); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}

	// a type change drops the other types' settings; a message without produce is dropped
	changed := Monitor{ID: "x", Type: TypeKafka, Target: "kafka.example.com", RabbitMQ: &RabbitMQ{}, SNMP: &SNMP{}, RADIUS: &RADIUS{},
		Game: &Game{}, SQLServer: &SQL{}, Kafka: &Kafka{Message: "left", IgnoreTLS: true}}
	changed.Normalize()
	if changed.RabbitMQ != nil || changed.SNMP != nil || changed.RADIUS != nil || changed.Game != nil || changed.SQLServer != nil ||
		changed.Kafka == nil || changed.Kafka.Message != "" || changed.Kafka.IgnoreTLS {
		t.Errorf("normalised: %+v %+v", changed, changed.Kafka)
	}
	if err := changed.Check(Known{}); err != nil {
		t.Error(err)
	}
}
