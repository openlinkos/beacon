package monitor

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func TestWarnByDefault(t *testing.T) {
	const unset = -1
	for name, c := range map[string]struct {
		m               Monitor
		dockerTLS       bool
		fresh, asBefore int // the days a new monitor gets, and those one that has none goes on with
	}{
		"a domain":           {Monitor{Type: TypeRDAP, Target: "example.com"}, false, 30, 30},
		"https":              {Monitor{Type: TypeHTTP, Target: "https://example.com/"}, false, 14, 0},
		"http":               {Monitor{Type: TypeHTTP, Target: "http://example.com/"}, false, unset, 0},
		"a registry":         {Monitor{Type: TypeRegistry, Target: "https://registry.example.com"}, false, 14, 0},
		"a repository":       {Monitor{Type: TypeGit, Target: "https://git.example.com/a.git"}, false, 14, 0},
		"tcp":                {Monitor{Type: TypeTCP, Target: "example.com:22"}, false, unset, 0},
		"tcp over TLS":       {Monitor{Type: TypeTCP, Target: "example.com:443", TCP: &TCP{TLS: true}}, false, 14, 0},
		"grpc":               {Monitor{Type: TypeGRPC, Target: "example.com:443"}, false, 14, 0},
		"grpc in the clear":  {Monitor{Type: TypeGRPC, Target: "example.com:80", GRPC: &GRPC{Plaintext: true}}, false, unset, 0},
		"mail with STARTTLS": {Monitor{Type: TypeSMTP, Target: "mail.example.com:587", SMTP: &SMTP{StartTLS: true}}, false, 14, 0},
		"a second node":      {Monitor{Type: TypeRabbitMQ, Target: "http://a:15672", RabbitMQ: &RabbitMQ{Nodes: []string{"https://b:15671"}}}, false, 14, 0},
		"mqtt over TLS":      {Monitor{Type: TypeMQTT, Target: "example.com:8883", MQTT: &MQTT{Login: Login{TLS: true}}}, false, 14, 0},
		"docker over TLS":    {Monitor{Type: TypeDocker, Target: "web", Docker: &Docker{Host: "a"}}, true, 14, 0},
		"docker":             {Monitor{Type: TypeDocker, Target: "web"}, false, unset, 0},
		"push":               {Monitor{Type: TypePush}, false, unset, 0},
	} {
		if got := c.m.WarnDays(); got != c.asBefore {
			t.Errorf("%s, with nothing set, warns %d days ahead, want %d", name, got, c.asBefore)
		}
		for _, days := range []int{0, 45} {
			m := c.m.Clone()
			m.CertExpiryDays = &days
			if m.WarnByDefault(c.dockerTLS); m.WarnDays() != days {
				t.Errorf("%s: %d was set, and it warns %d days ahead", name, days, m.WarnDays())
			}
		}
		m := c.m.Clone()
		m.WarnByDefault(c.dockerTLS)
		if got := m.CertExpiryDays; c.fresh == unset && got != nil || c.fresh != unset && (got == nil || *got != c.fresh) {
			t.Errorf("%s: a new monitor gets %v, want %d", name, got, c.fresh)
		}
	}
}

// What was exported before the days could be off by name reads as it did, and off is written so that an older
// Beacon reads it too.
func TestExpiryDaysInFiles(t *testing.T) {
	var old Monitor
	if err := yaml.Unmarshal([]byte("id: web\ntype: http\ntarget: https://example.com/\ninterval: 60\nretries: 1\nseverity: critical\n"), &old); err != nil || old.CertExpiryDays != nil {
		t.Fatalf("%v %v", old.CertExpiryDays, err)
	}
	for days, want := range map[int]string{0: "cert_expiry_days: 0", 14: "cert_expiry_days: 14"} {
		m := old.Clone()
		m.CertExpiryDays = &days
		b, err := yaml.Marshal(m)
		var before struct {
			Days int `yaml:"cert_expiry_days"`
		}
		if err != nil || !strings.Contains(string(b), want) || yaml.Unmarshal(b, &before) != nil || before.Days != days {
			t.Errorf("%d days are written %s (%v)", days, b, err)
		}
	}
	if b, _ := json.Marshal(old); strings.Contains(string(b), "cert_expiry_days") {
		t.Errorf("nothing set is written: %s", b)
	}
}

// A domain monitor that never said when to warn does so 30 days ahead, and one that says 0 does not.
func TestADomainWarnsUnlessOff(t *testing.T) {
	off := 0
	for name, c := range map[string]struct {
		days *int
		left time.Duration
		want bool
	}{
		"nothing set, 20 days left": {nil, 20 * 24 * time.Hour, true}, "nothing set, 40 days left": {nil, 40 * 24 * time.Hour, false}, "off": {&off, 20 * 24 * time.Hour, false},
	} {
		m := Monitor{ID: "web", Name: "example.com", Type: TypeRDAP, Target: "example.com", Interval: 3600, Severity: "critical", CertExpiryDays: c.days}
		h := newHarness(t, m)
		h.e.Observe([]Result{{Monitor: "web", Location: "us", At: h.now, OK: true, DomainExpiry: h.now.Add(c.left)}})
		h.e.Tick()
		if _, got := h.firing(AlertDomain); got != c.want {
			t.Errorf("%s: an alert %v, want %v", name, got, c.want)
		}
	}
}

// A domain is looked up every hour unless the monitor says otherwise: registries limit who asks often.
func TestADomainIsLookedUpHourly(t *testing.T) {
	for typ, want := range map[string]int{TypeRDAP: DomainInterval, TypeHTTP: DefaultInterval} {
		m := Monitor{ID: "web", Type: typ, Target: "example.com"}
		m.Normalize()
		if m.Interval != want {
			t.Errorf("%s: every %d seconds, want %d", typ, m.Interval, want)
		}
	}
	m := Monitor{ID: "web", Type: TypeRDAP, Target: "example.com", Interval: 120}
	if m.Normalize(); m.Interval != 120 {
		t.Errorf("an interval of 120 became %d", m.Interval)
	}
}
