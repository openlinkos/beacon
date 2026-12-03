package monitor

import (
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/probe"
)

// The database, broker and mail server types: their settings are checked, compile to the service
// probers' modules (protocol 3, so that older probes neither get them nor fail them), and leave
// nothing behind when the type changes.
func TestServiceTypes(t *testing.T) {
	check := func(m Monitor) error {
		t.Helper()
		m.Normalize()
		return m.Check(Known{})
	}
	good := []Monitor{
		{ID: "pg", Type: TypePostgres, Target: "db.example.com"},
		{ID: "pg-login", Type: TypePostgres, Target: "db.example.com:6432", Postgres: &SQL{TLS: true, IgnoreTLS: true, Username: "probe",
			Database: "shop", PasswordFile: "pg-password", Query: "SELECT count(*) > 0 FROM orders", Expected: "t"}},
		{ID: "my", Type: TypeMySQL, Target: "[2001:db8::1]:3306", MySQL: &SQL{Username: "probe", PasswordFile: "mysql"}},
		{ID: "mongo", Type: TypeMongoDB, Target: "mongo.example.com", MongoDB: &MongoDB{RequirePrimary: true}},
		{ID: "redis", Type: TypeRedis, Target: "cache.example.com:6380", Redis: &Login{TLS: true, Username: "probe", PasswordFile: "redis"}},
		{ID: "mqtt", Type: TypeMQTT, Target: "broker.example.com", MQTT: &MQTT{Login: Login{Username: "probe", PasswordFile: "mqtt"}}},
		{ID: "smtp", Type: TypeSMTP, Target: "mail.example.com:587", SMTP: &SMTP{StartTLS: true}},
	}
	for _, m := range good {
		if err := check(m); err != nil {
			t.Errorf("%s: %v", m.ID, err)
			continue
		}
		m.Normalize()
		mod, err := m.Module()
		if err != nil {
			t.Errorf("%s: %v", m.ID, err)
			continue
		}
		if mod.Prober != m.Type || mod.Protocol() != 3 {
			t.Errorf("%s: prober %s, protocol %d", m.ID, mod.Prober, mod.Protocol())
		}
	}
	m := good[1]
	m.Normalize()
	mod, _ := m.Module()
	if pg := mod.Postgres; pg.Username != "probe" || pg.Expect != "t" || !pg.TLS || pg.TLSConfig == nil || !pg.TLSConfig.InsecureSkipVerify {
		t.Errorf("postgres module: %+v", pg)
	}
	c := m.Clone()
	c.Postgres.Username = "other"
	if m.Postgres.Username != "probe" {
		t.Error("a clone shares the settings")
	}

	for want, m := range map[string]Monitor{
		"target":            {ID: "a", Type: TypeRedis, Target: "https://cache.example.com"},
		"target: a host":    {ID: "a", Type: TypeMySQL, Target: "db.example.com:99999"},
		"needs a user":      {ID: "a", Type: TypePostgres, Target: "db.example.com", Postgres: &SQL{Query: "SELECT 1"}},
		"password_file":     {ID: "a", Type: TypeMySQL, Target: "db.example.com", MySQL: &SQL{Username: "u", PasswordFile: "/etc/shadow"}},
		"mqtt.username":     {ID: "a", Type: TypeMQTT, Target: "broker.example.com", MQTT: &MQTT{Login: Login{PasswordFile: "mqtt"}}},
		"redis.username":    {ID: "a", Type: TypeRedis, Target: "cache.example.com", Redis: &Login{Username: "probe"}},
		"not both":          {ID: "a", Type: TypeSMTP, Target: "mail.example.com", SMTP: &SMTP{TLS: true, StartTLS: true}},
		"postgres.expected": {ID: "a", Type: TypePostgres, Target: "db.example.com", Postgres: &SQL{Username: "u", Expected: "a\nb"}},
	} {
		if err := check(m); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}

	// a type change drops the other type's settings; ignoring the certificate needs TLS
	changed := Monitor{ID: "x", Type: TypeMySQL, Target: "db.example.com", Postgres: &SQL{Username: "u"}, MySQL: &SQL{IgnoreTLS: true},
		Redis: &Login{}, SMTP: &SMTP{}}
	changed.Normalize()
	if changed.Postgres != nil || changed.Redis != nil || changed.SMTP != nil || changed.MySQL == nil || changed.MySQL.IgnoreTLS {
		t.Errorf("normalised: %+v", changed)
	}

	// every file the modules name is a file name in the secrets directory
	ms := &probe.Modules{Modules: map[string]*probe.Module{}}
	for _, m := range good {
		m.Normalize()
		mod, _ := m.Module()
		ms.Modules[ModuleName(m.ID)] = mod
	}
	if err := probe.CheckSecretFiles(ms); err != nil {
		t.Error(err)
	}
}

// gRPC health and Docker containers: their settings are checked and compile to the probers of protocol
// 4; a docker monitor names the locations whose hosts run the container.
func TestGRPCAndDockerTypes(t *testing.T) {
	check := func(m *Monitor) error {
		t.Helper()
		m.Normalize()
		return m.Check(Known{})
	}
	g := Monitor{ID: "orders", Type: TypeGRPC, Target: "orders.example.com:443", GRPC: &GRPC{Service: " shop.Orders ", IgnoreTLS: true,
		Metadata: map[string]string{"x-tenant": "blue"}}}
	if err := check(&g); err != nil {
		t.Fatal(err)
	}
	mod, err := g.Module()
	if err != nil || mod.Prober != "grpc" || mod.Protocol() != 4 {
		t.Fatalf("grpc module: %+v %v", mod, err)
	}
	if gm := mod.GRPC; !gm.TLS || gm.TLSConfig == nil || !gm.TLSConfig.InsecureSkipVerify || gm.Service != "shop.Orders" || gm.Metadata["x-tenant"] != "blue" {
		t.Errorf("grpc module: %+v", gm)
	}
	c := g.Clone()
	c.GRPC.Metadata["x-tenant"] = "red"
	if g.GRPC.Metadata["x-tenant"] != "blue" {
		t.Error("a clone shares the metadata")
	}
	plain := Monitor{ID: "local", Type: TypeGRPC, Target: "10.0.0.5:50051", GRPC: &GRPC{Plaintext: true, IgnoreTLS: true}}
	if err := check(&plain); err != nil || plain.GRPC.IgnoreTLS {
		t.Errorf("h2c: %v %+v", err, plain.GRPC)
	}
	if mod, _ := plain.Module(); mod.GRPC.TLS || mod.GRPC.TLSConfig != nil {
		t.Errorf("h2c module: %+v", mod.GRPC)
	}

	d := Monitor{ID: "web", Type: TypeDocker, Target: "/web", Locations: []string{"edge-a"}, IPVersion: "ip6"}
	if err := check(&d); err != nil {
		t.Fatal(err)
	}
	if d.Target != "web" || d.IPVersion != "" {
		t.Errorf("normalised: %q %q", d.Target, d.IPVersion)
	}
	if mod, err := d.Module(); err != nil || mod.Prober != "docker" || mod.Protocol() != 4 {
		t.Errorf("docker module: %+v %v", mod, err)
	}

	for want, m := range map[string]Monitor{
		"target: host:port":     {ID: "a", Type: TypeGRPC, Target: "orders.example.com"},
		"grpc.metadata":         {ID: "a", Type: TypeGRPC, Target: "orders.example.com:443", GRPC: &GRPC{Metadata: map[string]string{"grpc-timeout": "1S"}}},
		"grpc.service":          {ID: "a", Type: TypeGRPC, Target: "orders.example.com:443", GRPC: &GRPC{Service: "a\nb"}},
		"target: the container": {ID: "a", Type: TypeDocker, Target: "../images", Locations: []string{"edge-a"}},
		"locations: name the":   {ID: "a", Type: TypeDocker, Target: "web"},
		"and no region":         {ID: "a", Type: TypeDocker, Target: "web", Locations: []string{"edge-a"}, Regions: []string{"overseas"}},
	} {
		if err := check(&m); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	changed := Monitor{ID: "x", Type: TypeDocker, Target: "web", Locations: []string{"edge-a"}, GRPC: &GRPC{Service: "s"}}
	changed.Normalize()
	if changed.GRPC != nil {
		t.Error("a type change keeps the gRPC settings")
	}
}

// A group has no upside-down mode: changes asking for one are refused, and what was stored with it
// loads without it.
func TestGroupUpsideDownRefused(t *testing.T) {
	g := Monitor{ID: "site", Type: "Group", UpsideDown: true}
	if err := g.Refused(); err == nil || !strings.Contains(err.Error(), "upside_down") {
		t.Errorf("refused: %v", err)
	}
	g.Normalize()
	if g.UpsideDown || g.Refused() != nil || g.Check(Known{}) != nil {
		t.Errorf("normalised: %+v", g)
	}
	p := Monitor{ID: "job", Type: TypePush, UpsideDown: true}
	if p.Refused() != nil {
		t.Error("other types keep upside-down")
	}
}

// An MQTT monitor with a topic compiles to a module of the fifth protocol that subscribes and checks the
// message; a keyword without a topic, or a JSON query that does not parse, is refused.
func TestMQTTMessageMonitor(t *testing.T) {
	m := Monitor{ID: "lights", Name: "Lights", Type: TypeMQTT, Target: "broker.example.com",
		MQTT: &MQTT{Topic: "home/lights/#", JSONQuery: &JSONQuery{Path: "state", Value: "on"}}}
	m.Normalize()
	if err := m.Check(Known{}); err != nil {
		t.Fatalf("a good one: %v", err)
	}
	mod, err := m.Module()
	if err != nil || mod.MQTT.Topic != "home/lights/#" || mod.MQTT.JSONQuery == nil || mod.MQTT.JSONQuery.Path != "state" || mod.Protocol() != 5 {
		t.Fatalf("compiled: %+v %v", mod, err)
	}
	for name, q := range map[string]*MQTT{
		"a keyword without a topic": {Keyword: "on"},
		"a bad JSON path":           {Topic: "x", JSONQuery: &JSONQuery{Path: "a..b", Value: "1"}},
	} {
		bad := Monitor{ID: "x", Name: "X", Type: TypeMQTT, Target: "broker.example.com", MQTT: q}
		bad.Normalize()
		if bad.Check(Known{}) == nil {
			t.Errorf("%s passed", name)
		}
	}
}
