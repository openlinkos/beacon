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
		{ID: "mqtt", Type: TypeMQTT, Target: "broker.example.com", MQTT: &Login{Username: "probe", PasswordFile: "mqtt"}},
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
		"mqtt.username":     {ID: "a", Type: TypeMQTT, Target: "broker.example.com", MQTT: &Login{PasswordFile: "mqtt"}},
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
