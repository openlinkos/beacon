package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

const (
	olderHookURL  = "https://relay.example.com/alerts?token=hook-marker"
	olderSlackURL = "https://hooks.slack.com/services/T0/B0/slack-marker"
)

// olderSettings are stored settings as a version from before notification channels wrote them, with
// escalation as given and change made to the secrets, opened by this one.
func olderSettings(t *testing.T, escalation string, change func(*storedSecrets)) (*Manager, *store.Store, func() (*Manager, error)) {
	t.Helper()
	st, _ := quick.Store(t)
	key := bytes.Repeat([]byte{0x5a}, 32)
	open := func() (*Manager, error) { return OpenManager(st, key, Seed{PublicURL: "https://beacon.example.com"}) }
	first, err := open()
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(mustJSON(first.raw), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["notification_webhook"], cfg["slack"], cfg["escalation"] = json.RawMessage("{}"), json.RawMessage("{}"), json.RawMessage(escalation)
	sec := fromSecrets(first.sec)
	change(&sec)
	box, err := first.sealSecrets(sec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CommitSettings("alice", "console", "an older version", first.version, mustJSON(cfg), box); err != nil {
		t.Fatal(err)
	}
	m, err := open()
	if err != nil {
		t.Fatal(err)
	}
	return m, st, open
}

func policies(m *Manager) map[string]Policy {
	c, _ := m.Current()
	return map[string]Policy{"critical": c.Policy("critical"), "warning": c.Policy("warning"), "info": c.Policy("info")}
}

// TestOlderDestinationsAreRead: settings that still hold the webhook or the Slack destination load without
// it, say which severities went to it, and keep every other way to people as it was: neither more nor less.
func TestOlderDestinationsAreRead(t *testing.T) {
	hook := func(s *storedSecrets) { s.WebhookURL, s.WebhookSecret = olderHookURL, "hook-secret-marker" }
	slack := func(s *storedSecrets) { s.SlackURL = olderSlackURL }
	pushover := func(s *storedSecrets) { s.PushoverUserKey, s.PushoverToken = "user", "token" }
	bot := func(s *storedSecrets) { s.FeishuWebhookURL = "https://open.feishu.cn/example" }
	all := Severities
	none := Policy{Channel: "none"}
	quarter := Duration(15 * time.Minute)
	for _, tc := range []struct {
		name        string
		escalation  string
		secrets     []func(*storedSecrets)
		hook, slack []string
		critical    Policy
		warning     Policy
		automatic   bool // the rules stay nobody's: what is added later is chosen by itself
	}{
		{"the webhook alone", "null", []func(*storedSecrets){hook}, all, nil, none, none, true},
		{"Slack alone", "null", []func(*storedSecrets){slack}, nil, all, none, none, true},
		{"both: the webhook came first", "null", []func(*storedSecrets){hook, slack}, all, nil, none, none, true},
		{"Pushover comes later, not at once", "null", []func(*storedSecrets){slack, pushover}, nil, all, Policy{Channel: "none", Pushover: quarter}, none, false},
		{"beside the group bot neither was used", "null", []func(*storedSecrets){hook, slack, bot}, nil, nil, Policy{Channel: "webhook"}, Policy{Channel: "webhook"}, true},
		{"by rules", `{"critical":{"channel":"slack","pushover":"5m"},"warning":{"channel":"notification_webhook"},"info":{"channel":"none"}}`,
			[]func(*storedSecrets){hook, slack, pushover}, []string{"warning"}, []string{"critical"}, Policy{Channel: "none", Pushover: Duration(5 * time.Minute)}, none, false},
		{"a severity without a rule goes as a warning", `{"critical":{"channel":"webhook"},"warning":{"channel":"slack"}}`,
			[]func(*storedSecrets){slack, bot}, nil, []string{"warning", "info"}, Policy{Channel: "webhook"}, none, false},
		{"rules that name neither", `{"critical":{"channel":"webhook"},"warning":{"channel":"none"}}`, []func(*storedSecrets){slack, bot}, nil, nil, Policy{Channel: "webhook"}, none, false},
		{"a webhook without its secret, which sent nothing", "null", []func(*storedSecrets){func(s *storedSecrets) { s.WebhookURL = olderHookURL }}, nil, nil, none, none, true},
		{"a rule whose destination is gone", `{"critical":{"channel":"slack"},"warning":{"channel":"none"}}`, nil, nil, []string{"critical"}, none, none, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			m, st, open := olderSettings(t, tc.escalation, func(s *storedSecrets) {
				for _, set := range tc.secrets {
					set(s)
				}
			})
			o := m.Older()
			if o == nil || !slices.Equal(o.Webhook, tc.hook) || !slices.Equal(o.Slack, tc.slack) {
				t.Fatalf("what went where: %+v", o)
			}
			got := policies(m)
			if got["critical"] != tc.critical || got["warning"] != tc.warning {
				t.Errorf("the rules without them: %+v", got)
			}
			if m.raw.Escalation == nil != tc.automatic {
				t.Errorf("rules written down: %+v", m.raw.Escalation)
			}

			// nothing is saved over them until they are channels
			next := m.View().Settings
			if _, _, err := m.Update(ctx, "alice", "api", SettingsInput{Settings: &next}); !errors.Is(err, ErrSettingsConflict) {
				t.Errorf("a save meanwhile: %v", err)
			}
			if again, err := open(); err != nil || !reflect.DeepEqual(again.Older(), o) {
				t.Errorf("another start meanwhile: %+v %v", again.Older(), err)
			}

			if err := m.ForgetOlder(ctx); err != nil {
				t.Fatal(err)
			}
			if m.Older() != nil {
				t.Error("still there")
			}
			stored, _ := st.LoadSettings()
			if s := string(stored.Config); strings.Contains(s, "notification_webhook") || strings.Contains(s, "slack") {
				t.Errorf("the stored settings: %s", s)
			}
			if e := st.AuditLog(1); len(e) != 1 || e[0].Action != "settings.update" || e[0].Actor != "beacon" || strings.Contains(e[0].Detail, "marker") {
				t.Errorf("the operation log: %+v", e)
			}
			// nothing is left of them, and nothing else changed
			later, err := open()
			if err != nil {
				t.Fatal(err)
			}
			if later.Older() != nil || !reflect.DeepEqual(policies(later), got) || later.sec.PushoverToken != m.sec.PushoverToken || later.RulesToken() != m.RulesToken() {
				t.Errorf("the next start: %+v %+v", later.Older(), policies(later))
			}
			version := later.version
			if err := later.ForgetOlder(ctx); err != nil || later.version != version {
				t.Errorf("a second time: version %d, was %d: %v", later.version, version, err)
			}
			if _, _, err := m.Update(ctx, "alice", "api", SettingsInput{Settings: &next}); err != nil {
				t.Errorf("a save afterwards: %v", err)
			}
		})
	}
}

func TestNoOlderDestinations(t *testing.T) {
	m, st, _ := olderSettings(t, "null", func(*storedSecrets) {})
	if m.Older() != nil {
		t.Errorf("empty sections alone: %+v", m.Older())
	}
	before, _ := st.LoadSettings()
	if err := m.ForgetOlder(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after, _ := st.LoadSettings(); after.Version != before.Version {
		t.Error("nothing to forget, and the settings were stored")
	}
}

// TestOlderDestinationsOnAStandby: another instance's change is read with them, and once it has made
// channels of them, without.
func TestOlderDestinationsOnAStandby(t *testing.T) {
	ctx := context.Background()
	leader, st, open := olderSettings(t, "null", func(s *storedSecrets) { s.SlackURL = olderSlackURL })
	standby, err := open()
	if err != nil {
		t.Fatal(err)
	}
	if err := leader.ForgetOlder(ctx); err != nil {
		t.Fatal(err)
	}
	if err := standby.ForgetOlder(ctx); !errors.Is(err, ErrSettingsConflict) {
		t.Errorf("the slower of two: %v", err)
	}
	if err := standby.Reload(); err != nil || standby.Older() != nil {
		t.Errorf("read again: %+v %v", standby.Older(), err)
	}
	// an older version leads for a while, and somebody sets one again
	sec := fromSecrets(leader.sec)
	sec.SlackURL = olderSlackURL
	box, err := leader.sealSecrets(sec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CommitSettings("alice", "console", "again", 0, mustJSON(leader.raw), box); err != nil {
		t.Fatal(err)
	}
	if err := standby.Reload(); err != nil || standby.Older() == nil || standby.Older().SlackURL != olderSlackURL {
		t.Errorf("set again: %+v %v", standby.Older(), err)
	}
}

// TestRulesTokenKeepsOlderDestinations: the start that gives older settings a rules token of their own
// leaves the destinations and the rules that name them for the takeover.
func TestRulesTokenKeepsOlderDestinations(t *testing.T) {
	m, _, open := olderSettings(t, `{"critical":{"channel":"slack"},"warning":{"channel":"none"}}`, func(s *storedSecrets) { s.SlackURL, s.RulesToken = olderSlackURL, "" })
	if m.RulesToken() == "" {
		t.Fatal("no rules token")
	}
	for _, m := range []func() (*Manager, error){func() (*Manager, error) { return m, nil }, open} {
		m, err := m()
		if err != nil || m.Older() == nil || m.Older().SlackURL != olderSlackURL || !slices.Equal(m.Older().Slack, []string{"critical"}) {
			t.Errorf("what is left to take over: %+v %v", m.Older(), err)
		}
	}
}

// TestRetiredLinksAreIgnored: settings from before rc.82 may hold the addresses of a runbook and of a dashboard. They
// load as they are, everything else in them counts, and the next change is stored without the two.
func TestRetiredLinksAreIgnored(t *testing.T) {
	st, _ := quick.Store(t)
	key := bytes.Repeat([]byte{0x5a}, 32)
	open := func() *Manager {
		t.Helper()
		m, err := OpenManager(st, key, Seed{PublicURL: "https://beacon.example.com"})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	first := open()
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(mustJSON(first.raw), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["links"] = json.RawMessage(`{"grafana_service":"https://dash.example.com/d/x?var-service={service}","runbook":"https://ops.example.com/{alertname}.md"}`)
	cfg["timezone"] = json.RawMessage(`"Asia/Shanghai"`)
	box, err := first.sealSecrets(fromSecrets(first.sec))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CommitSettings("alice", "console", "an older version", first.version, mustJSON(cfg), box); err != nil {
		t.Fatal(err)
	}
	if err := first.Reload(); err != nil { // a standby reads them while it runs
		t.Fatal(err)
	}
	for _, m := range []*Manager{first, open()} {
		if c, _ := m.Current(); c.Timezone != "Asia/Shanghai" || c.PublicURL != "https://beacon.example.com" {
			t.Errorf("the rest of the settings: %q %q", c.Timezone, c.PublicURL)
		}
	}
	m := open()
	next := m.View().Settings
	next.Language = "en"
	if _, _, err := m.Update(t.Context(), "alice", "api", SettingsInput{Settings: &next}); err != nil {
		t.Fatal(err)
	}
	if stored, _ := st.LoadSettings(); strings.Contains(string(stored.Config), "example.com/d/x") || strings.Contains(string(stored.Config), `"links"`) {
		t.Errorf("the stored settings: %s", stored.Config)
	}
}

func TestOlderSettingsAreRefused(t *testing.T) {
	for body, want := range map[string]string{
		`{"settings":{"notification_webhook":{"url":"marker"}}}`: "notification_webhook is a notification channel now: add one of type webhook",
		`{"settings":{"slack":{"x":{}}}}`:                        "slack is a notification channel now: add one of type slack",
		`{"settings":{"slack":"marker"}}`:                        "slack is a notification channel now: add one of type slack",
		`{"settings":{"slack":{},"colour":"red"}}`:               `unknown field "colour"`,
		`{"secrets":{"slack_webhook_url":"marker"}}`:             "slack_webhook_url is a notification channel now",
		`{"secrets":{"notification_webhook_url":""}}`:            "notification_webhook_url is a notification channel now",
		`{"secrets":{"notification_webhook_secret":"marker"}}`:   "notification_webhook_secret is a notification channel now",
		`{"settings":{"colour":"red"}}`:                          `unknown field "colour"`,
		`{"colour":"red"}`:                                       `unknown field "colour"`,
		`{"settings":{"links":{"runbook":"marker"}}}`:            `unknown field "links"`,
	} {
		var in SettingsInput
		if err := json.Unmarshal([]byte(body), &in); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "marker") {
			t.Errorf("%s: %v", body, err)
		}
	}
	var in SettingsInput
	if err := json.Unmarshal([]byte(`{"if_version":3,"settings":{"language":"en"},"secrets":{"bark_url":"x"},"note":"n"}`), &in); err != nil ||
		in.IfVersion != 3 || in.Settings.Language != "en" || *in.Secrets.BarkURL != "x" || in.Note != "n" {
		t.Errorf("a change: %+v %v", in, err)
	}
	// settings read from an earlier version and sent back have its two sections, which held nothing but secrets
	in = SettingsInput{}
	if err := json.Unmarshal([]byte(`{"if_version":3,"settings":{"slack":{},"notification_webhook": { },"language":"en"},"secrets":{"bark_url":"x"}}`), &in); err != nil ||
		in.IfVersion != 3 || in.Settings.Language != "en" || *in.Secrets.BarkURL != "x" {
		t.Errorf("with the empty sections: %+v %v", in, err)
	}
	cfg := Defaults()
	cfg.Escalation = map[string]Policy{"critical": {Channel: "slack"}}
	if _, err := Compile(cfg, Secrets{}); err == nil || !strings.Contains(err.Error(), "escalation.critical.channel: slack is a notification channel now") {
		t.Errorf("a rule that names one: %v", err)
	}
}
