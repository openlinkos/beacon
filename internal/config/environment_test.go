package config

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// restarts is a Beacon started again and again on one database, each time with an environment.
func restarts(t *testing.T) (start func(Seed) (*Manager, []string)) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key := make([]byte, 32)
	return func(s Seed) (*Manager, []string) {
		t.Helper()
		m, err := OpenManager(st, key, s)
		if err != nil {
			t.Fatal(err)
		}
		changed, err := m.FollowEnvironment(context.Background(), s)
		if err != nil {
			t.Fatal(err)
		}
		return m, changed
	}
}

func set(t *testing.T, m *Manager, change func(*Config)) {
	t.Helper()
	cur, v := m.Current()
	next := *cur
	change(&next)
	if _, _, err := m.Update(context.Background(), "ann", "console", SettingsInput{Settings: &next, IfVersion: v}); err != nil {
		t.Fatal(err)
	}
}

func TestEnvironmentChangedLater(t *testing.T) {
	start := restarts(t)
	local := Seed{PublicURL: "http://localhost:17001", TrustedProxies: []string{"docker"}, SSHPort: "17002"}
	m, changed := start(local)
	c, _ := m.Current()
	if len(changed) != 0 || c.PublicURL != local.PublicURL || c.SSH.PublicAddress != "localhost:17002" || !slices.Equal(c.TrustedProxies, []string{"docker"}) {
		t.Fatalf("the first start: changed %v, %q, %q, %v", changed, c.PublicURL, c.SSH.PublicAddress, c.TrustedProxies)
	}

	server := local
	server.PublicURL = "https://beacon.example.com"
	m, changed = start(server)
	c, version := m.Current()
	if !slices.Equal(changed, []string{"BEACON_PUBLIC_URL"}) || c.PublicURL != server.PublicURL || c.SSH.PublicAddress != "beacon.example.com:17002" {
		t.Fatalf("a host name came: changed %v, %q, %q", changed, c.PublicURL, c.SSH.PublicAddress)
	}
	m, changed = start(server)
	if _, v := m.Current(); len(changed) != 0 || v != version {
		t.Fatalf("the same again changes nothing: %v, version %d after %d", changed, v, version)
	}

	// what the console says stays, until the variable says something new
	set(t, m, func(c *Config) { c.PublicURL, c.SSH.PublicAddress = "https://status.example.com", "ssh.example.com:22" })
	m, changed = start(server)
	if c, _ = m.Current(); len(changed) != 0 || c.PublicURL != "https://status.example.com" {
		t.Fatalf("the console's address: changed %v, %q", changed, c.PublicURL)
	}
	if _, changed = start(Seed{}); len(changed) != 0 {
		t.Fatalf("no variables: %v", changed)
	}
	m, changed = start(server)
	if c, _ = m.Current(); len(changed) != 0 || c.PublicURL != "https://status.example.com" {
		t.Fatalf("the variable came back as it was: %v, %q", changed, c.PublicURL)
	}
	server.PublicURL, server.TrustedProxies = "https://ops.example.com", []string{"192.0.2.7"}
	m, changed = start(server)
	if c, _ = m.Current(); !slices.Equal(changed, []string{"BEACON_PUBLIC_URL", "BEACON_TRUSTED_PROXIES"}) || c.PublicURL != "https://ops.example.com" ||
		c.SSH.PublicAddress != "ssh.example.com:22" || !slices.Equal(c.Proxies, []netip.Prefix{netip.MustParsePrefix("192.0.2.7/32")}) {
		t.Fatalf("new values: changed %v, %q, %q, %v", changed, c.PublicURL, c.SSH.PublicAddress, c.Proxies)
	}
}

// An install from before Beacon looked at the variables again keeps its settings, whatever its old .env
// says; the compose file's own word for its networks is new, and is taken.
func TestEnvironmentOfAnOlderInstall(t *testing.T) {
	start := restarts(t)
	m, _ := start(Seed{})
	set(t, m, func(c *Config) {
		c.PublicURL, c.TrustedProxies = "https://beacon.example.com", []string{"172.30.17.10"}
	})
	if _, err := m.store.SwapString(environmentSeen, ""); err != nil {
		t.Fatal(err)
	}
	m, changed := start(Seed{PublicURL: "https://was.example.com", SSHPublicAddress: "was.example.com:22", TrustedProxies: []string{ContainerNetworks}, SSHPort: "17002"})
	c, _ := m.Current()
	if !slices.Equal(changed, []string{"BEACON_TRUSTED_PROXIES"}) || c.PublicURL != "https://beacon.example.com" || c.SSH.PublicAddress != "" ||
		!slices.Equal(c.TrustedProxies, []string{ContainerNetworks}) {
		t.Fatalf("changed %v: %q, %q, %v", changed, c.PublicURL, c.SSH.PublicAddress, c.TrustedProxies)
	}
}

func TestContainerNetworksAreTrusted(t *testing.T) {
	was := containerNetworks
	defer func() { containerNetworks = was }()
	network := netip.MustParsePrefix("172.18.0.0/16")
	containerNetworks = func() []netip.Prefix { return []netip.Prefix{network} }
	c := Defaults()
	c.TrustedProxies = []string{"docker", "192.0.2.1"}
	out, err := Compile(c, Secrets{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []netip.Prefix{network, netip.MustParsePrefix("192.0.2.1/32")}; !slices.Equal(out.Proxies, want) {
		t.Fatalf("trusted %v, want %v", out.Proxies, want)
	}
	if !slices.Equal(out.TrustedProxies, c.TrustedProxies) {
		t.Fatalf("the setting says %v", out.TrustedProxies)
	}
	c.TrustedProxies = []string{"podman"}
	if _, err := Compile(c, Secrets{}); err == nil {
		t.Fatal("another word is an address that is none")
	}
}

func TestBridgedInterfaces(t *testing.T) {
	sys := t.TempDir()
	for name, files := range map[string]map[string]string{
		"eth0":  {"ifindex": "12\n", "iflink": "13\n", "uevent": "INTERFACE=eth0\nIFINDEX=12\n"},                 // a container's
		"eno1":  {"ifindex": "2\n", "iflink": "2\n", "uevent": "INTERFACE=eno1\nIFINDEX=2\n"},                    // the host's card
		"mac0":  {"ifindex": "7\n", "iflink": "2\n", "uevent": "DEVTYPE=macvlan\nINTERFACE=mac0\nIFINDEX=7\n"},   // on the LAN
		"wlan0": {"ifindex": "3\n", "iflink": "3\n", "uevent": "DEVTYPE=wlan\nINTERFACE=wlan0\nIFINDEX=3\n"},     // the host's
		"br0":   {"ifindex": "5\n", "iflink": "5\n", "uevent": "DEVTYPE=bridge\nINTERFACE=docker0\nIFINDEX=5\n"}, // the host's
	} {
		if err := os.MkdirAll(filepath.Join(sys, name), 0o700); err != nil {
			t.Fatal(err)
		}
		for file, text := range files {
			if err := os.WriteFile(filepath.Join(sys, name, file), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, want := range map[string]bool{"eth0": true, "eno1": false, "mac0": false, "wlan0": false, "br0": false, "gone": false} {
		if got := bridged(os.DirFS(sys), name); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

func TestNoContainerTrustsNoNetwork(t *testing.T) {
	if inContainer() {
		t.Skip("the tests run in a container")
	}
	if got := containerNetworks(); got != nil {
		t.Fatalf("outside a container the word trusts %v", got)
	}
}

func TestRuleEngineExpected(t *testing.T) {
	start := restarts(t)
	m, _ := start(Seed{})
	if c, _ := m.Current(); c.RuleEngine.InUse() {
		t.Fatal("a new install has no rule engine")
	}
	if found, err := m.ExpectRuleEngine(context.Background()); !found || err != nil {
		t.Fatalf("the first Watchdog: %v, %v", found, err)
	}
	if found, err := m.ExpectRuleEngine(context.Background()); found || err != nil {
		t.Fatalf("the second: %v, %v", found, err)
	}
	set(t, m, func(c *Config) { c.RuleEngine.Expected = nil; c.Language = "en" })
	if c, _ := m.Current(); !c.RuleEngine.InUse() {
		t.Fatal("a client that does not know the setting leaves it")
	}
	m, _ = start(Seed{})
	if c, _ := m.Current(); !c.RuleEngine.InUse() {
		t.Fatal("kept over a restart")
	}
	set(t, m, func(c *Config) { no := false; c.RuleEngine.Expected = &no })
	set(t, m, func(c *Config) { c.RuleEngine.Expected = nil })
	if c, _ := m.Current(); c.RuleEngine.InUse() {
		t.Fatal("a client that does not know the setting leaves it off")
	}

	// settings stored before there was the question
	old := Config{}
	if !old.RuleEngine.InUse() {
		t.Fatal("an older install is taken to have one")
	}
}

func TestMachineURL(t *testing.T) {
	c := &Config{}
	if got := c.MachineURL(); got != "" {
		t.Fatalf("unknown: %q", got)
	}
	c.PublicURL = "https://beacon.example.com/"
	if got := c.MachineURL(); got != "https://beacon.example.com" {
		t.Fatalf("Beacon's own: %q", got)
	}
	c.Gateway.PublicURL = "https://metrics.example.com"
	if got := c.MachineURL(); got != "https://metrics.example.com" {
		t.Fatalf("the gateway's: %q", got)
	}
}
