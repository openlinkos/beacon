package config

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func TestMain(m *testing.M) { quick.Main(m) }

func ptr[T any](v T) *T { return &v }

func fullConfig() (Config, Secrets) {
	c := Defaults()
	c.PublicURL = "https://status.example.com"
	c.TrustedProxies = []string{"172.16.0.0/12", "10.0.0.1"}
	c.VictoriaMetrics.URL = "http://vm:8428"
	c.Routing = Routing{
		GroupBy: []string{"alertname", "service", "failure_domain"},
		Routes: []RouteRule{
			{Match: map[string]string{"alertname": "MainlandPathDegraded|ServiceDegraded"}, GroupBy: []string{"alertname", "severity"}},
		},
		Inhibit: []Inhibit{
			{Source: map[string]string{"alertname": "HostDown"}, Target: map[string]string{"alertname": "ServiceDown"}, Equal: []string{"failure_domain"}},
		},
	}
	c.Feishu.ChatID = "oc_123"
	c.Feishu.OnCall = []OnCaller{{OpenID: "ou_aaa", Name: "Alice"}}
	c.Escalation = map[string]Policy{
		"critical": {Channel: "app", Buzz: Duration(10 * time.Minute), Pushover: Duration(15 * time.Minute)},
		"warning":  {Channel: "app"},
		"info":     {Channel: "webhook"},
	}
	sec := Secrets{
		RulesToken:       "0123456789abcdef0123456789",
		FeishuAppID:      "cli_x",
		FeishuAppSecret:  "s3cret",
		FeishuWebhookURL: "https://open.feishu.cn/open-apis/bot/v2/hook/x",
		PushoverUserKey:  "u",
		PushoverToken:    "t",
	}
	return c, sec
}

func TestCompileFull(t *testing.T) {
	raw, sec := fullConfig()
	c, err := Compile(raw, sec)
	if err != nil {
		t.Fatal(err)
	}
	if c.Language != "zh" || c.Location.String() != "Asia/Shanghai" {
		t.Errorf("defaults: %+v", c)
	}
	if c.Secrets.FeishuAppSecret != "s3cret" || c.Secrets.PushoverToken != "t" {
		t.Errorf("secrets not bound: %+v", c.Secrets)
	}
	if p := c.Policy("critical"); p.Buzz.D() != 10*time.Minute || p.Pushover.D() != 15*time.Minute {
		t.Errorf("critical policy: %+v", p)
	}
	if p := c.Policy("unknown"); p.Channel != "app" {
		t.Errorf("unknown severities fall back to warning: %+v", p)
	}
	if len(c.Proxies) != 2 || c.Proxies[1].String() != "10.0.0.1/32" {
		t.Errorf("proxies: %v", c.Proxies)
	}
	if c.OnCallByID["ou_aaa"].Name != "Alice" {
		t.Errorf("on-call index: %v", c.OnCallByID)
	}
	if len(c.Routing.Routes) != 1 || c.Routing.GroupWait.D() != 30*time.Second || c.Secrets.RulesToken == "" {
		t.Errorf("routing: %+v", c.Routing)
	}
}

func TestRoutingErrors(t *testing.T) {
	neg := Duration(-time.Second)
	for name, r := range map[string]Routing{
		"bad regexp":          {Routes: []RouteRule{{Match: map[string]string{"alertname": "("}}}},
		"route no match":      {Routes: []RouteRule{{GroupBy: []string{"a"}}}},
		"negative route wait": {Routes: []RouteRule{{Match: map[string]string{"alertname": "A"}, GroupWait: &neg}}},
		"inhibit target":      {Inhibit: []Inhibit{{Source: map[string]string{"alertname": "A"}}}},
	} {
		cfg := Defaults()
		cfg.Routing = r
		if _, err := Compile(cfg, Secrets{}); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestRouteGroupWaitOptional(t *testing.T) {
	zero := Duration(0)
	cfg := Defaults()
	cfg.Routing.Routes = []RouteRule{
		{Match: map[string]string{"severity": "critical"}, GroupWait: &zero},
		{Match: map[string]string{"severity": "warning"}},
	}
	c, err := Compile(cfg, Secrets{})
	if err != nil {
		t.Fatal(err)
	}
	if c.Routing.Routes[0].GroupWait == nil || c.Routing.Routes[0].GroupWait.D() != 0 || c.Routing.Routes[1].GroupWait != nil {
		t.Fatalf("expected immediate and inherited route waits: %+v", c.Routing.Routes)
	}
}

func TestValidationNeverLeaksSecrets(t *testing.T) {
	const marker = "secret-marker-0123456789abcdef"
	cases := map[string]func(*Config, *Secrets){
		"short rules token": func(_ *Config, s *Secrets) {
			s.RulesToken = "abc"
		},
		"app without a recipient": func(c *Config, s *Secrets) {
			s.FeishuAppID, s.FeishuAppSecret = marker, marker
			c.Feishu.ChatID = "oc_1"
		},
		"app without a recipient in Feishu": func(c *Config, s *Secrets) {
			s.FeishuAppID, s.FeishuAppSecret = marker, marker
			c.Feishu.OnCall = []OnCaller{{TelegramID: "1", Name: "A"}}
		},
		"bad open id": func(c *Config, s *Secrets) {
			s.FeishuAppID, s.FeishuAppSecret = marker, marker
			c.Feishu.ChatID = "oc_1"
			c.Feishu.OnCall = []OnCaller{{OpenID: "x", Name: "A"}}
		},
		"pushover not configured": func(c *Config, s *Secrets) {
			s.FeishuWebhookURL = "https://open.feishu.cn/hook/" + marker
			c.Escalation = map[string]Policy{"critical": {Channel: "webhook", Pushover: Duration(15 * time.Minute)}}
		},
		"buzz without app": func(c *Config, s *Secrets) {
			s.FeishuWebhookURL = "https://open.feishu.cn/hook/" + marker
			c.Escalation = map[string]Policy{"critical": {Channel: "webhook", Buzz: Duration(10 * time.Minute)}}
		},
		"bad severity": func(c *Config, s *Secrets) {
			s.FeishuWebhookURL = "https://open.feishu.cn/hook/" + marker
			c.Escalation = map[string]Policy{"page": {Channel: "webhook"}}
		},
		"http callback without token": func(c *Config, _ *Secrets) {
			c.Feishu.Callback = "http"
		},
		"http callback without encryption": func(c *Config, s *Secrets) {
			c.Feishu.Callback = "http"
			s.FeishuVerificationToken = marker
		},
		"vm credentials mismatch": func(c *Config, s *Secrets) {
			s.VictoriaMetricsPassword = marker
		},
		"vm embedded credentials": func(c *Config, _ *Secrets) {
			c.VictoriaMetrics.URL = "http://ops:" + marker + "@vm:8428"
		},
	}
	for name, fn := range cases {
		cfg := Defaults()
		cfg.Escalation = nil
		var sec Secrets
		fn(&cfg, &sec)
		_, err := Compile(cfg, sec)
		if err == nil {
			t.Errorf("%s: expected an error", name)
		} else if strings.Contains(err.Error(), marker) {
			t.Errorf("%s: error leaked secret: %v", name, err)
		}
	}
}

// TestAppWithoutAlertChat: the Feishu app needs somebody to tell, not a group.
func TestAppWithoutAlertChat(t *testing.T) {
	raw, sec := fullConfig()
	raw.Feishu.ChatID = ""
	raw.Escalation = nil
	c, err := Compile(raw, sec)
	if err != nil {
		t.Fatal(err)
	}
	if p := c.Policy("critical"); p.Channel != "app" || p.Buzz == 0 {
		t.Errorf("critical alerts: %+v", p)
	}
}

func TestBrandingAndAutomaticEscalation(t *testing.T) {
	c, err := Compile(Defaults(), Secrets{})
	if err != nil {
		t.Fatal(err)
	}
	if !c.Branding.Powered() || c.Branding.Name() != "Beacon" {
		t.Errorf("default branding: %+v", c.Branding)
	}
	for _, sev := range Severities {
		if p := c.Escalation[sev]; p.Channel != "none" || p.Buzz != 0 || p.Pushover != 0 {
			t.Errorf("%s: %+v", sev, p)
		}
	}

	// Automatic phone-only route when Pushover is configured without chat.
	raw := Defaults()
	raw.Escalation = nil
	c, err = Compile(raw, Secrets{PushoverToken: "tok", PushoverUserKey: "usr"})
	if err != nil {
		t.Fatal(err)
	}
	if p := c.Policy("critical"); p.Channel != "none" || !p.InitialPushover || p.Pushover.D() != 15*time.Minute {
		t.Errorf("automatic phone-only route: %+v", p)
	}
}

func TestManagerLifecycleAndEncryptionAtRest(t *testing.T) {
	st, path := quick.Store(t)
	dir := filepath.Dir(path)

	masterKey, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := OpenManager(st, masterKey, Seed{
		PublicURL: "https://status.example.com",
		Language:  "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, ver := mgr.Current()
	if ver != 1 || cfg.PublicURL != "https://status.example.com" || cfg.Language != "en" {
		t.Fatalf("seeded settings: ver=%d cfg=%+v", ver, cfg)
	}
	initialRulesToken := mgr.RulesToken()
	if len(initialRulesToken) < 48 {
		t.Fatalf("expected auto-generated rules token, got %q", initialRulesToken)
	}
	host, ca := mgr.SSHSigners()
	if host == nil || ca == nil {
		t.Fatal("expected auto-generated SSH host and CA signers")
	}

	var notified *Config
	mgr.OnChange(func(next *Config) { notified = next })

	// Update settings from View() without clearing Escalation: auto-selection still picks the group bot and survives restart.
	const secretBot = "https://open.feishu.cn/open-apis/bot/v2/hook/super-secret-token"
	nextSettings := mgr.View().Settings
	nextSettings.Timezone = "UTC"
	_, view, err := mgr.Update(context.Background(), "alice", "console", SettingsInput{
		IfVersion: 1,
		Settings:  &nextSettings,
		Secrets:   &SecretUpdates{FeishuWebhookURL: ptr(secretBot)},
		Note:      "configure the group bot",
	})
	if err != nil {
		t.Fatal(err)
	}
	if view.Version != 2 || !view.Configured.FeishuGroupBot || notified == nil || notified.Policy("critical").Channel != "webhook" {
		t.Fatalf("updated view: %+v", view)
	}
	viewJSON, _ := json.Marshal(view)
	if strings.Contains(string(viewJSON), "super-secret-token") || strings.Contains(string(viewJSON), initialRulesToken) {
		t.Fatal("redacted SettingsView leaked secret material")
	}
	stored, err := st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored.Secrets), "super-secret-token") || strings.Contains(string(stored.SSHKeys), "PRIVATE KEY") {
		t.Fatal("database stored unencrypted secrets")
	}

	// Optimistic concurrency check rejects stale IfVersion.
	if _, _, err := mgr.Update(context.Background(), "alice", "api", SettingsInput{IfVersion: 1, Settings: &nextSettings}); !errors.Is(err, ErrSettingsConflict) {
		t.Fatalf("expected ErrSettingsConflict, got %v", err)
	}

	// Reopening preserves settings, secrets and SSH keys.
	mgr2, err := OpenManager(st, masterKey, Seed{PublicURL: "https://ignored-on-reopen.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	cfg2, ver2 := mgr2.Current()
	if ver2 != 2 || cfg2.PublicURL != "https://status.example.com" || cfg2.Secrets.FeishuWebhookURL != secretBot {
		t.Fatalf("reopened manager lost state: ver=%d url=%s", ver2, cfg2.PublicURL)
	}
	host2, ca2 := mgr2.SSHSigners()
	if string(host2.PublicKey().Marshal()) != string(host.PublicKey().Marshal()) ||
		string(ca2.PublicKey().Marshal()) != string(ca.PublicKey().Marshal()) {
		t.Fatal("SSH signers changed across restart")
	}
}

func TestManagerPushoverEscalationAcrossRestart(t *testing.T) {
	st, path := quick.Store(t)
	dir := filepath.Dir(path)

	masterKey, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := OpenManager(st, masterKey, Seed{Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	next := mgr.View().Settings
	if _, _, err := mgr.Update(context.Background(), "alice", "console", SettingsInput{
		IfVersion: 1,
		Settings:  &next,
		Secrets: &SecretUpdates{
			PushoverToken:   ptr("push-token-123"),
			PushoverUserKey: ptr("push-user-456"),
		},
	}); err != nil {
		t.Fatal(err)
	}
	cur, _ := mgr.Current()
	if !cur.Policy("critical").InitialPushover {
		t.Fatalf("expected InitialPushover before restart: %+v", cur.Policy("critical"))
	}

	reopened, err := OpenManager(st, masterKey, Seed{})
	if err != nil {
		t.Fatal(err)
	}
	reopenedCfg, ver := reopened.Current()
	if ver != 2 || !reopenedCfg.Policy("critical").InitialPushover {
		t.Fatalf("expected InitialPushover after restart: ver=%d policy=%+v", ver, reopenedCfg.Policy("critical"))
	}
}

func TestOpenManagerSeedsExistingKeysAndTokens(t *testing.T) {
	st, path := quick.Store(t)
	dir := filepath.Dir(path)

	pair, err := generateSSHPair()
	if err != nil {
		t.Fatal(err)
	}
	masterKey, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := OpenManager(st, masterKey, Seed{
		VictoriaMetrics:         "http://127.0.0.1:17005",
		VictoriaMetricsUser:     "beacon",
		VictoriaMetricsPassword: "vm-secret-password",
		SSHHostKeyPEM:           pair.HostKey,
		SSHCAKeyPEM:             pair.CAKey,
		RulesToken:              "existing-rules-token-0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := mgr.Current()
	if cfg.VictoriaMetrics.Username != "beacon" || cfg.Secrets.VictoriaMetricsPassword != "vm-secret-password" {
		t.Fatalf("seeded VM auth mismatch: user=%q", cfg.VictoriaMetrics.Username)
	}
	if mgr.RulesToken() != "existing-rules-token-0123456789abcdef" {
		t.Fatalf("seeded rules token mismatch: %q", mgr.RulesToken())
	}
	wantHost, wantCA, _, err := parseSSHPair(pair)
	if err != nil {
		t.Fatal(err)
	}
	gotHost, gotCA := mgr.SSHSigners()
	if string(gotHost.PublicKey().Marshal()) != string(wantHost.PublicKey().Marshal()) ||
		string(gotCA.PublicKey().Marshal()) != string(wantCA.PublicKey().Marshal()) {
		t.Fatal("seeded SSH keys were not preserved")
	}
}

// TestRemovedSettingsIgnored: settings saved by an earlier build with keys Beacon no longer has (the
// vault's credentials.policies, the sign-in password rules security.password, the terminal's watermark
// ssh.watermark) still load, the keys ignored, and the next save drops them.
func TestRemovedSettingsIgnored(t *testing.T) {
	st, path := quick.Store(t)
	dir := filepath.Dir(path)
	masterKey, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenManager(st, masterKey, Seed{Language: "en"}); err != nil {
		t.Fatal(err)
	}
	stored, err := st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(stored.Config, &raw); err != nil {
		t.Fatal(err)
	}
	section := func(name string) map[string]any {
		m, _ := raw[name].(map[string]any)
		if m == nil {
			m = map[string]any{}
			raw[name] = m
		}
		return m
	}
	section("credentials")["policies"] = map[string]any{"no_personal_vault": true, "no_send": true, "max_lock_timeout": "1h", "removed_types": []string{"card"}}
	section("security")["password"] = map[string]any{"min_length": 16, "min_character_kinds": 3, "min_strength": 3, "refuse_breached": true}
	section("ssh")["watermark"] = "all"
	old, _ := json.Marshal(raw)
	if _, err := st.CommitSettings("beacon", "test", "an earlier build's settings", stored.Version, old, nil); err != nil {
		t.Fatal(err)
	}

	mgr, err := OpenManager(st, masterKey, Seed{})
	if err != nil {
		t.Fatal("settings with removed keys do not load:", err)
	}
	next := mgr.View().Settings
	_, ver := mgr.Current()
	if _, _, err := mgr.Update(context.Background(), "alice", "console", SettingsInput{IfVersion: ver, Settings: &next}); err != nil {
		t.Fatal(err)
	}
	stored, err = st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Credentials map[string]json.RawMessage `json:"credentials"`
		Security    map[string]json.RawMessage `json:"security"`
		SSH         map[string]json.RawMessage `json:"ssh"`
	}
	if err := json.Unmarshal(stored.Config, &saved); err != nil {
		t.Fatal(err)
	}
	if _, ok := saved.Credentials["policies"]; ok {
		t.Errorf("credentials.policies kept after a save: %s", saved.Credentials["policies"])
	}
	if _, ok := saved.Security["password"]; ok {
		t.Errorf("security.password kept after a save: %s", saved.Security["password"])
	}
	if _, ok := saved.SSH["watermark"]; ok {
		t.Errorf("ssh.watermark kept after a save: %s", saved.SSH["watermark"])
	}
}

// TestConnectivityCheck: how often Beacon checks every machine's SSH on its own is every five minutes
// unless set, 15m or 1h, or never (off); anything else is refused.
func TestConnectivityCheck(t *testing.T) {
	if d := Defaults().SSH.ConnectivityEvery(); d != 5*time.Minute {
		t.Errorf("by default: %v", d)
	}
	for v, want := range map[string]time.Duration{"5m": 5 * time.Minute, "15m": 15 * time.Minute, "1h": time.Hour, "off": -1} {
		cfg := Defaults()
		cfg.SSH.ConnectivityCheck = v
		if _, err := Compile(cfg, Secrets{}); err != nil {
			t.Errorf("%s: %v", v, err)
		}
		if d := cfg.SSH.ConnectivityEvery(); d != want {
			t.Errorf("%s: %v", v, d)
		}
	}
	cfg := Defaults()
	cfg.SSH.ConnectivityCheck = "2m"
	if _, err := Compile(cfg, Secrets{}); err == nil || !strings.Contains(err.Error(), "ssh.connectivity_check") {
		t.Errorf("2m: %v", err)
	}

	// as each machine's default account unless all are asked for
	if Defaults().SSH.ConnectivityAll() || Defaults().SSH.ConnectivityAccounts != "default" {
		t.Error("every account checked by default")
	}
	cfg = Defaults()
	cfg.SSH.ConnectivityAccounts = "all"
	if _, err := Compile(cfg, Secrets{}); err != nil || !cfg.SSH.ConnectivityAll() {
		t.Errorf("all: %v", err)
	}
	cfg.SSH.ConnectivityAccounts = "some"
	if _, err := Compile(cfg, Secrets{}); err == nil || !strings.Contains(err.Error(), "ssh.connectivity_accounts") {
		t.Errorf("some: %v", err)
	}
}

// TestPoweredByShown: "Powered by Beacon" is on unless switched off, and the settings say so rather than
// leaving it out, so that Settings shows it ticked as the public pages show it.
func TestPoweredByShown(t *testing.T) {
	c := Defaults()
	if c.Branding.PoweredBy == nil || !*c.Branding.PoweredBy || !c.Branding.Powered() {
		t.Fatalf("by default: %v", c.Branding.PoweredBy)
	}
	off := false
	c.Branding.PoweredBy = &off
	c.defaults(Secrets{})
	if c.Branding.Powered() {
		t.Fatal("switched off, it stays off")
	}
}

// TestBuiltinProbeSeed: a new install checks from Beacon itself unless BEACON_BUILTIN_PROBE=off seeded it,
// as the reference and try deployments do, their probes running beside the centre.
func TestBuiltinProbeSeed(t *testing.T) {
	for seed, want := range map[string]bool{"": true, "off": false, "0": false, "false": false, "on": true} {
		c := Defaults()
		applySeed(&c, Seed{BuiltinProbe: seed})
		if c.BuiltinProbe.Enabled != want {
			t.Errorf("BEACON_BUILTIN_PROBE=%q: enabled %v", seed, c.BuiltinProbe.Enabled)
		}
	}
}
