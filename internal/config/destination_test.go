package config

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// TestKeptSecretsStayWithTheirDestination: a password or a key the settings keep goes only where it was saved
// to go. A change of the server it is sent to gives it again; a path, a bucket or a name asks for nothing.
func TestKeptSecretsStayWithTheirDestination(t *testing.T) {
	ctx := context.Background()
	open := func(t *testing.T) *Manager {
		t.Helper()
		dir := t.TempDir()
		st, err := store.Open(filepath.Join(dir, "beacon.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		key, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
		if err != nil {
			t.Fatal(err)
		}
		m, err := OpenManager(st, key, Seed{PublicURL: "https://beacon.example.com"})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	const kept = "kept-secret-value"
	s := func(v string) *string { return &v }
	save := func(m *Manager, up *SecretUpdates, change func(*Config)) error {
		cfg := m.View().Settings
		change(&cfg)
		_, _, err := m.Update(ctx, "someone", "api", SettingsInput{Settings: &cfg, Secrets: up})
		return err
	}
	type step struct {
		what   string
		change func(*Config)
	}
	for name, c := range map[string]struct {
		first  func(*Config)
		give   *SecretUpdates
		keys   []string // of the secrets that are asked for again
		stays  []step
		moves  []step
		secret func(*Config) string
	}{
		"VictoriaMetrics": {
			first: func(c *Config) {
				c.VictoriaMetrics = VictoriaMetrics{URL: "https://metrics.example.com/select", Username: "beacon"}
			},
			give: &SecretUpdates{VictoriaMetricsPassword: s(kept)}, keys: []string{"victoriametrics_password"},
			stays: []step{
				{"a path", func(c *Config) { c.VictoriaMetrics.URL = "https://metrics.example.com/other" }},
				{"the user name", func(c *Config) { c.VictoriaMetrics.Username = "reader" }},
			},
			moves: []step{
				{"another host", func(c *Config) { c.VictoriaMetrics.URL = "https://metrics.example.net/other" }},
				{"another port", func(c *Config) { c.VictoriaMetrics.URL = "https://metrics.example.com:8428/other" }},
				{"no TLS", func(c *Config) { c.VictoriaMetrics.URL = "http://metrics.example.com:443/other" }},
			},
			secret: func(c *Config) string { return c.Secrets.VictoriaMetricsPassword },
		},
		"email": {
			first: func(c *Config) {
				c.Email = Email{Host: "smtp.example.com", Port: 587, Security: "starttls", Username: "beacon", From: "beacon@example.com"}
			},
			give: &SecretUpdates{EmailPassword: s(kept)}, keys: []string{"email_password"},
			stays: []step{
				{"the sender", func(c *Config) { c.Email.From, c.Email.FromName = "alerts@example.com", "Alerts" }},
				{"TLS from the start", func(c *Config) { c.Email.Security = "tls" }},
			},
			moves: []step{
				{"another server", func(c *Config) { c.Email.Host = "smtp.example.net" }},
				{"another port", func(c *Config) { c.Email.Port = 2525 }},
				{"no TLS", func(c *Config) { c.Email.Security = "none" }},
			},
			secret: func(c *Config) string { return c.Secrets.EmailPassword },
		},
		"S3": {
			first: func(c *Config) {
				c.SSH.Recordings = "s3"
				c.SSH.RecordingsS3 = RecordingsS3{Endpoint: "https://s3.example.com", Bucket: "recordings", Region: "eu"}
			},
			give: &SecretUpdates{S3AccessKeyID: s("key-id-of-beacon"), S3SecretAccessKey: s(kept)}, keys: []string{"s3_access_key_id", "s3_secret_access_key"},
			stays: []step{
				{"the bucket and the region", func(c *Config) { c.SSH.RecordingsS3.Bucket, c.SSH.RecordingsS3.Region = "other", "us" }},
				{"the machine's disk", func(c *Config) { c.SSH.Recordings = "dir" }},
			},
			moves:  []step{{"another endpoint", func(c *Config) { c.SSH.RecordingsS3.Endpoint = "https://s3.example.net" }}},
			secret: func(c *Config) string { return c.Secrets.S3SecretAccessKey },
		},
		"Pushover": {
			first: func(*Config) {},
			give:  &SecretUpdates{PushoverUserKey: s("user-key-of-the-team"), PushoverToken: s(kept)}, keys: []string{"pushover_user_key", "pushover_token"},
			stays:  []step{{"the default address written out", func(c *Config) { c.Pushover.API = "https://api.pushover.net/" }}},
			moves:  []step{{"another address", func(c *Config) { c.Pushover.API = "https://push.example.net" }}},
			secret: func(c *Config) string { return c.Secrets.PushoverToken },
		},
		"Feishu": {
			first: func(c *Config) {
				c.Feishu.ChatID, c.Feishu.OnCall = "oc_1", []OnCaller{{OpenID: "ou_1", Name: "Mei"}}
			},
			give: &SecretUpdates{FeishuAppID: s("cli_of_beacon"), FeishuAppSecret: s(kept)}, keys: []string{"feishu_app_id", "feishu_app_secret"},
			stays:  []step{{"the chat", func(c *Config) { c.Feishu.ChatID = "oc_2" }}},
			moves:  []step{{"Lark", func(c *Config) { c.Feishu.Domain = "lark" }}},
			secret: func(c *Config) string { return c.Secrets.FeishuAppSecret },
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := open(t)
			if err := save(m, c.give, c.first); err != nil {
				t.Fatal(err)
			}
			// what a person is told of where it goes moves with it, and only then
			goes := func(change func(*Config)) (out string) {
				cfg := m.View().Settings
				change(&cfg)
				for _, k := range c.keys {
					d, ok := cfg.SecretGoes(k)
					if !ok || d.Address == "" || d.Itself || d.Signs || len(d.Settings) == 0 {
						t.Errorf("%s goes to %+v, %v", k, d, ok)
					}
					server := d.Address
					if u, err := url.Parse(d.Address); err == nil && u.Host != "" {
						server = u.Host
					}
					out += fmt.Sprint(server, d.Clear, ";")
				}
				return out
			}
			now := goes(func(*Config) {})
			for _, x := range c.moves {
				if goes(x.change) == now {
					t.Errorf("%s: it is said to go to %s still", x.what, now)
				}
			}
			for _, x := range c.stays {
				if at := goes(x.change); at != now {
					t.Errorf("%s: it is said to go to %s, not to %s", x.what, at, now)
				}
				if err := save(m, nil, x.change); err != nil {
					t.Errorf("%s asks for the secret again: %v", x.what, err)
				}
			}
			for _, x := range c.moves {
				before := m.View().Version
				err := save(m, nil, x.change)
				if err == nil {
					t.Fatalf("%s takes the kept secret along", x.what)
				}
				for _, k := range c.keys {
					if !strings.Contains(err.Error(), k+": the destination changed: give it again") {
						t.Errorf("%s does not ask for %s: %v", x.what, k, err)
					}
				}
				for _, v := range []string{kept, "key-id-of-beacon", "user-key-of-the-team", "cli_of_beacon"} {
					if strings.Contains(err.Error(), v) {
						t.Errorf("%s: the refusal says the secret: %v", x.what, err)
					}
				}
				if m.View().Version != before {
					t.Errorf("%s was refused and kept", x.what)
				}
			}
			// given again, also as the same words, they go there
			if err := save(m, c.give, c.moves[0].change); err != nil {
				t.Errorf("%s with the secret given again: %v", c.moves[0].what, err)
			}
			if cfg, _ := m.Current(); c.secret(cfg) != kept {
				t.Error("the secret given again is not kept")
			}
		})
	}

	// an address taken away and put back is a new one: what is kept went to the old
	m := open(t)
	set := func(url string) func(*Config) {
		return func(c *Config) { c.VictoriaMetrics = VictoriaMetrics{URL: url, Username: "beacon"} }
	}
	if err := save(m, &SecretUpdates{VictoriaMetricsPassword: s(kept)}, set("https://metrics.example.com")); err != nil {
		t.Fatal(err)
	}
	if err := save(m, nil, set("")); err != nil {
		t.Fatalf("no address is refused: %v", err)
	}
	if err := save(m, nil, set("https://metrics.example.net")); err == nil {
		t.Error("the password goes to another address by way of none")
	}
	// clearing it needs no secret
	if err := save(m, &SecretUpdates{VictoriaMetricsPassword: s("")}, func(c *Config) { c.VictoriaMetrics = VictoriaMetrics{URL: "https://metrics.example.net"} }); err != nil {
		t.Errorf("a new address without a password: %v", err)
	}
}

// TestEverySecretSaysWhereItGoes: whoever is asked for a secret of the settings, or of a rule, is told where it goes. A
// new secret has to say so too.
func TestEverySecretSaysWhereItGoes(t *testing.T) {
	var none Config
	fields := reflect.TypeFor[SecretUpdates]()
	for i := range fields.NumField() {
		name, _, _ := strings.Cut(fields.Field(i).Tag.Get("json"), ",")
		if _, ok := none.SecretGoes(name); !ok && name != "agent_secrets" {
			t.Errorf("nothing says where %s goes", name)
		}
	}
	c := Config{Agents: []Agent{
		{ID: "hook", Name: "On call", Kind: RuleWebhook, URL: "http://hook.example.com/a"}, {ID: "flow", Name: "Flow", Kind: RuleGitHub}, {ID: "own", Name: "Own", Kind: RuleGitHub, API: "https://git.example.com/api"}}}
	for name, want := range map[string][2]Destination{ // the secret, and the headers
		"hook":    {{Signs: true, Address: "http://hook.example.com/a"}, {Address: "http://hook.example.com/a", Clear: true}},
		"On call": {{Signs: true, Address: "http://hook.example.com/a"}, {Address: "http://hook.example.com/a", Clear: true}},
		"flow":    {{Address: "https://api.github.com"}, {Address: "https://api.github.com"}},
		"own":     {{Address: "https://git.example.com/api"}, {Address: "https://git.example.com/api"}},
	} {
		for i, w := range want {
			w.Settings = []string{"agents"}
			if d, ok := c.RuleSecretGoes(name, i == 1); !ok || !reflect.DeepEqual(d, w) {
				t.Errorf("%s, headers %v: %+v %v", name, i == 1, d, ok)
			}
		}
	}
	if _, ok := c.RuleSecretGoes("none", false); ok {
		t.Error("a rule there is not has a server")
	}
}
