package config

import (
	"strings"
	"testing"
	"time"
)

// The exceptions of the detections over machines' security events are checked when they are saved, and a
// configuration from before them has none and keeps events for 30 days.
func TestSecurityEventSettings(t *testing.T) {
	older := Defaults()
	if err := older.validate(); err != nil {
		t.Fatal(err)
	}
	if older.Security.TrustedSources == nil || older.Security.IgnoreProcesses == nil || older.Security.AllowedPorts == nil ||
		older.Storage.SecurityEventRetention.D() != 30*24*time.Hour {
		t.Errorf("defaults: %+v, %v", older.Security, older.Storage.SecurityEventRetention)
	}
	set := func(change func(*Config)) error {
		c := Defaults()
		change(&c)
		return c.validate()
	}
	if err := set(func(c *Config) {
		c.OwnAlertsOff = []string{"UnexpectedLogin", "LoginBruteForce", "SuspiciousProcess", "ListeningPortOpened", "WatchedFileChanged"}
		c.Security.TrustedSources = []string{"198.51.100.0/24", "203.0.113.7", "2001:db8::/32", "2001:db8::1"}
		c.Security.IgnoreProcesses = []string{"cc1", "/tmp/go-build*/b001/exe/*", "/var/tmp/portage/"}
		c.Security.AllowedPorts = map[string][]string{"*": {"tcp/9100", "8080"}, "web-1": {"udp/53", "tcp/8000-8100"}}
		c.Storage.SecurityEventRetention = Duration(24 * time.Hour)
	}); err != nil {
		t.Errorf("what is allowed: %v", err)
	}
	for name, c := range map[string]struct {
		change func(*Config)
		says   string
	}{
		"a source that is no address": {func(c *Config) { c.Security.TrustedSources = []string{"office"} }, "security.trusted_sources"},
		"every address":               {func(c *Config) { c.Security.TrustedSources = []string{"0.0.0.0/0"} }, "own_alerts_off"},
		"every IPv6 address":          {func(c *Config) { c.Security.TrustedSources = []string{"::/0"} }, "own_alerts_off"},
		"an empty process":            {func(c *Config) { c.Security.IgnoreProcesses = []string{""} }, "security.ignore_processes"},
		"a bad pattern":               {func(c *Config) { c.Security.IgnoreProcesses = []string{"/tmp/[a"} }, "security.ignore_processes"},
		"a port of no protocol":       {func(c *Config) { c.Security.AllowedPorts = map[string][]string{"*": {"sctp/80"}} }, "tcp or udp"},
		"a port out of range":         {func(c *Config) { c.Security.AllowedPorts = map[string][]string{"*": {"tcp/70000"}} }, "security.allowed_ports.*"},
		"a range backwards":           {func(c *Config) { c.Security.AllowedPorts = map[string][]string{"web-1": {"tcp/90-80"}} }, "range"},
		"a machine that is no name":   {func(c *Config) { c.Security.AllowedPorts = map[string][]string{"web 1": {"tcp/80"}} }, "machine's name"},
		"too many sources": {func(c *Config) {
			for range maxExceptions + 1 {
				c.Security.TrustedSources = append(c.Security.TrustedSources, "192.0.2.1")
			}
		}, "at most 200"},
		"a retention too short": {func(c *Config) { c.Storage.SecurityEventRetention = Duration(time.Hour) }, "security_event_retention"},
		"a retention too long":  {func(c *Config) { c.Storage.SecurityEventRetention = Duration(400 * 24 * time.Hour) }, "security_event_retention"},
		"an alert nobody has":   {func(c *Config) { c.OwnAlertsOff = []string{"UnexpectedLogins"} }, "own_alerts_off"},
	} {
		if err := set(c.change); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a copy of the settings shares nothing with them
	c := Defaults()
	c.Security.AllowedPorts = map[string][]string{"*": {"tcp/80"}}
	c.Security.TrustedSources = []string{"192.0.2.1"}
	copied := stripRuntime(c)
	copied.Security.AllowedPorts["*"][0], copied.Security.TrustedSources[0] = "tcp/81", "192.0.2.2"
	if c.Security.AllowedPorts["*"][0] != "tcp/80" || c.Security.TrustedSources[0] != "192.0.2.1" {
		t.Error("a copy of the settings shares its exceptions with them")
	}
	for in, want := range map[string]PortRule{"tcp/8080": {"tcp", 8080, 8080}, "udp/53": {"udp", 53, 53}, "8000-8100": {"", 8000, 8100}} {
		if got, err := ParsePortRule(in); err != nil || got != want {
			t.Errorf("%s: %+v, %v", in, got, err)
		}
	}
	if r, _ := ParsePortRule("8080"); !r.Allows("tcp", 8080) || !r.Allows("udp", 8080) || r.Allows("tcp", 8081) {
		t.Error("a port alone is that port of both protocols")
	}
}
