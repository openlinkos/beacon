package config

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/quick"
)

// rc83Settings is a configuration as v0.3.0-rc.83 stored it, of an installation with the Feishu app, two
// recipients without an alert chat, Pushover, an escalation somebody chose, a shorter acknowledgement, an
// alert of Beacon's own switched off and the inhibit rules as they came with one added: no notification
// rules, no ids on the inhibit rules, no matchers.
const rc83Settings = `{"public_url":"https://beacon.example.com","trusted_proxies":[],"language":"zh","timezone":"Asia/Shanghai",
"routing":{"group_by":["alertname","service"],"group_wait":"30s","group_interval":"2m","resolve_timeout":"5m",
 "routes":[{"match":{"alertname":"MainlandPathDegraded|ServiceDegraded"},"group_by":["alertname","severity"]},{"match":{"alertname":"ServiceDown","severity":"critical"},"group_wait":"5s"}],
 "inhibit":[{"source":{"alertname":"ServiceDown"},"target":{"alertname":"ServiceDegraded|MainlandPathDegraded"},"equal":["service"]},
  {"source":{"severity":"critical"},"target":{"severity":"warning"},"equal":["alertname","service","machine","host","instance"]},
  {"source":{"alertname":"HostDown"},"target":{"alertname":"Service.*","severity":"warning|info"},"equal":["host"]}]},
"victoriametrics":{"url":"http://127.0.0.1:8428","username":""},"gateway":{"public_url":"","exercise_target":""},"rule_engine":{"expected":false},
"builtin_probe":{"enabled":true,"name":"Beacon","region":"overseas"},"storage":{"audit":{"checkpoint_interval":"24h","retention":"8760h"},"incident_retention":"4320h"},
"ssh":{"public_address":"","source_addresses":[],"keep":"4320h","connectivity_check":"5m","connectivity_accounts":"default","recordings":"dir","recordings_s3":{"endpoint":"","region":"","bucket":""}},
"pages":{"link_ttl":"720h"},"branding":{"title":"","powered_by":true},"credentials":{"allowed_hosts":[]},"oauth":{},
"security":{"require_two_factor":false,"session_lifetime":"12h","recent_sign_in":"10m"},"email":{"host":"","port":587,"security":"starttls","username":"","from":"","from_name":""},
"feishu":{"domain":"feishu","callback":"websocket","chat_id":"","on_call":[{"open_id":"ou_alice","name":"Alice"},{"open_id":"ou_bob","name":"Bob","telegram_id":"4242"}],"monthly_budget":10000,"webhook_keyword":"Beacon"},
"pushover":{"retry":"1m","expire":"3h","api":"https://api.pushover.net"},"bark":{},"healthchecks":{},
"escalation":{"critical":{"channel":"app","buzz":"5m","pushover":"10m","bark":"0s"},"warning":{"channel":"app","buzz":"0s","pushover":"0s","bark":"0s"},"info":{"channel":"none","buzz":"0s","pushover":"0s","bark":"0s"}},
"ack_ttl":"2h","agents":[],"own_alerts_off":["SignInFailures"],"changes":{"keep":"720h"}}`

func rc83Manager(t *testing.T) (*Manager, func() *Manager) {
	t.Helper()
	return storedManager(t, rc83Settings)
}

// storedManager opens settings that an earlier version stored as body, with the secrets body needs.
func storedManager(t *testing.T, body string) (*Manager, func() *Manager) {
	t.Helper()
	st, _ := quick.Store(t)
	key := bytes.Repeat([]byte{0x5a}, 32)
	open := func() *Manager {
		m, err := OpenManager(st, key, Seed{PublicURL: "https://beacon.example.com"})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	first := open()
	sec := fromSecrets(first.sec)
	sec.FeishuAppID, sec.FeishuAppSecret, sec.PushoverUserKey, sec.PushoverToken = "cli_app", "app-secret", "user", "token"
	box, err := first.sealSecrets(sec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.store.CommitSettings("alice", "console", "as rc.83 stored it", first.version, []byte(body), box); err != nil {
		t.Fatal(err)
	}
	return open(), open
}

// TestRC83SettingsKeepTheirWays: settings stored by rc.83 load, and tell the same people in the same way as
// before: the recipients, the escalation and the acknowledgement's time are the default notification rule,
// without repeats; the inhibit rules mute what they muted, and have ids that stay. A save of something else
// changes none of it, and a client that writes the settings as rc.83 had them keeps working.
func TestRC83SettingsKeepTheirWays(t *testing.T) {
	m, open := rc83Manager(t)
	check := func(m *Manager, when string) {
		t.Helper()
		c, _ := m.Current()
		want := []OnCaller{{OpenID: "ou_alice", Name: "Alice"}, {OpenID: "ou_bob", Name: "Bob", TelegramID: "4242"}}
		if !reflect.DeepEqual(c.Feishu.OnCall, want) || len(c.OnCallByID) != 2 {
			t.Fatalf("%s: the recipients are %+v", when, c.Feishu.OnCall)
		}
		if p := c.Policy("critical"); p.Channel != "app" || p.Buzz.D() != 5*time.Minute || p.Pushover.D() != 10*time.Minute || p.Bark != 0 {
			t.Fatalf("%s: critical escalates as %+v", when, p)
		}
		if p := c.Policy("warning"); p.Channel != "app" || p.Buzz != 0 || p.Pushover != 0 {
			t.Fatalf("%s: warning escalates as %+v", when, p)
		}
		if p := c.Policy("info"); p.Channel != "none" {
			t.Fatalf("%s: info goes to %+v", when, p)
		}
		if c.AckTTL.D() != 2*time.Hour || !reflect.DeepEqual(c.OwnAlertsOff, []string{"SignInFailures"}) {
			t.Fatalf("%s: ack_ttl %s, own_alerts_off %v", when, c.AckTTL, c.OwnAlertsOff)
		}
		if len(c.NotificationRules) != 0 || c.DefaultNotification != (Repeat{}) {
			t.Fatalf("%s: there are rules nobody made: %+v %+v", when, c.NotificationRules, c.DefaultNotification)
		}
		for _, sev := range Severities {
			r := c.NotificationRule(sev, map[string]string{"alertname": "ServiceDown", "service": "shop"}, time.Now())
			if r.ID != DefaultRuleID || !r.Tells("Alice") || !r.Tells("Bob") || r.RepeatInterval != 0 || r.MaxNotifications != 0 {
				t.Fatalf("%s: a %s alert has the rule %+v", when, sev, r)
			}
		}
		if len(c.Routing.Inhibit) != 3 || len(c.Routing.Routes) != 2 || c.Routing.Routes[1].GroupWait.D() != 5*time.Second {
			t.Fatalf("%s: routing is %+v", when, c.Routing)
		}
		keys := []string{}
		for _, in := range c.Routing.Inhibit {
			keys = append(keys, in.Key())
		}
		if !reflect.DeepEqual(keys, []string{"ir-" + keys[0][3:], keys[1], keys[2]}) || keys[0] == keys[1] || keys[1] == keys[2] {
			t.Fatalf("%s: the inhibit rules' ids are %v", when, keys)
		}
		src, dst, err := c.Routing.Inhibit[2].Sets()
		if err != nil || src.String() != `alertname=~"HostDown"` || dst.String() != `alertname=~"Service.*",severity=~"warning|info"` {
			t.Fatalf("%s: the third inhibit rule reads %s -> %s (%v)", when, src, dst, err)
		}
		if !src.Matches(map[string]string{"alertname": "HostDown"}) || src.Matches(map[string]string{"alertname": "HostDownSoon"}) ||
			!dst.Matches(map[string]string{"alertname": "ServiceDegraded", "severity": "info"}) || dst.Matches(map[string]string{"alertname": "ServiceDegraded", "severity": "critical"}) {
			t.Fatalf("%s: the third inhibit rule matches otherwise than before", when)
		}
	}
	check(m, "as loaded")
	before := map[string]string{}
	for _, in := range m.View().Settings.Routing.Inhibit {
		before[in.Key()] = in.Equal[0]
	}

	// a save of something else, as the console makes it: the whole settings as it read them, one key changed
	next := m.View().Settings
	next.Language = "en"
	if _, _, err := m.Update(context.Background(), "alice", "console", SettingsInput{Settings: &next, IfVersion: m.View().Version}); err != nil {
		t.Fatal(err)
	}
	check(m, "after a save")
	again := open()
	check(again, "after a restart")
	for _, in := range again.View().Settings.Routing.Inhibit {
		if before[in.Key()] != in.Equal[0] {
			t.Fatalf("an inhibit rule's id changed over a save: %s", in.Key())
		}
	}

	// a client of rc.83 writes the settings without the keys it does not know: the rules made since stay, and
	// what it writes is taken
	withRule := again.View().Settings
	withRule.NotificationRules = []NotificationRule{{Name: "Shop", Labels: []string{`service="shop"`}, Recipients: []string{"Bob"}, Repeat: Repeat{RepeatInterval: Duration(time.Hour)}}}
	withRule.DefaultNotification = Repeat{MaxNotifications: 5}
	if _, _, err := again.Update(context.Background(), "alice", "console", SettingsInput{Settings: &withRule}); err != nil {
		t.Fatal(err)
	}
	var old map[string]json.RawMessage
	if err := json.Unmarshal([]byte(rc83Settings), &old); err != nil {
		t.Fatal(err)
	}
	old["ack_ttl"] = json.RawMessage(`"3h"`)
	var written Config
	if err := json.Unmarshal(mustJSON(old), &written); err != nil {
		t.Fatal(err)
	}
	if _, _, err := again.Update(context.Background(), "alice", "api", SettingsInput{Settings: &written}); err != nil {
		t.Fatal(err)
	}
	if c, _ := again.Current(); c.AckTTL.D() != 3*time.Hour || len(c.Feishu.OnCall) != 2 || c.Policy("critical").Pushover.D() != 10*time.Minute {
		t.Fatalf("what an rc.83 client wrote was not taken: %+v", c.AckTTL)
	}
	if c, _ := again.Current(); len(c.NotificationRules) != 1 || c.NotificationRules[0].Name != "Shop" || c.DefaultNotification.MaxNotifications != 5 {
		t.Fatalf("an rc.83 client's write took the notification rules away: %+v", c.NotificationRules)
	}
	none := again.View().Settings
	none.NotificationRules = []NotificationRule{}
	if _, _, err := again.Update(context.Background(), "alice", "console", SettingsInput{Settings: &none}); err != nil {
		t.Fatal(err)
	}
	if c, _ := again.Current(); len(c.NotificationRules) != 0 {
		t.Fatalf("an empty list of rules removes them: %+v", c.NotificationRules)
	}
}

// TestNotificationRulesDecide: the first rule that applies decides, by severity, labels and the time of the
// week in its time zone; one switched off is passed over; the default rule takes the rest.
func TestNotificationRulesDecide(t *testing.T) {
	m, _ := rc83Manager(t)
	next := m.View().Settings
	next.DefaultNotification = Repeat{RepeatInterval: Duration(time.Hour), MaxNotifications: 3}
	next.NotificationRules = []NotificationRule{
		{Name: "Nights", Severities: []string{"critical"}, Times: []TimeRange{{Days: []string{"fri", "sat"}, From: "22:00", To: "06:00"}}, Timezone: "Europe/Berlin",
			Recipients: []string{"Bob"}, Repeat: Repeat{RepeatInterval: Duration(5 * time.Minute)}},
		{Name: "Shop", Labels: []string{`service=~"shop-.*"`, `env!="test"`}, Recipients: []string{"Alice"}},
		{Name: "Off", Disabled: true, Labels: []string{`service="wiki"`}, Recipients: []string{"Alice"}},
	}
	if _, _, err := m.Update(context.Background(), "alice", "console", SettingsInput{Settings: &next}); err != nil {
		t.Fatal(err)
	}
	c, _ := m.Current()
	for _, r := range c.NotificationRules {
		if !strings.HasPrefix(r.ID, "nr-") {
			t.Fatalf("a rule has no id of its own: %+v", r)
		}
	}
	berlin, _ := time.LoadLocation("Europe/Berlin")
	at := func(day, hour int) time.Time { return time.Date(2027, 1, day, hour, 30, 0, 0, berlin) } // 1 January 2027 is a Friday
	shop := map[string]string{"alertname": "ServiceDown", "service": "shop-api"}
	for _, tc := range []struct {
		what     string
		severity string
		labels   map[string]string
		now      time.Time
		rule     string
	}{
		{"Friday night", "critical", shop, at(1, 23), "Nights"},
		{"the morning after Saturday night", "critical", shop, at(3, 5), "Nights"},
		{"Sunday night is not named", "critical", shop, at(3, 23), "Shop"},
		{"Friday morning belongs to Thursday night", "critical", shop, at(1, 5), "Shop"},
		{"a warning at night", "warning", shop, at(1, 23), "Shop"},
		{"the test environment", "warning", map[string]string{"service": "shop-api", "env": "test"}, at(1, 12), ""},
		{"a rule switched off", "warning", map[string]string{"service": "wiki"}, at(1, 12), ""},
	} {
		r := c.NotificationRule(tc.severity, tc.labels, tc.now)
		if r.Name != tc.rule || (tc.rule == "") != (r.ID == DefaultRuleID) {
			t.Errorf("%s: the rule is %q (%s), not %q", tc.what, r.Name, r.ID, tc.rule)
		}
		if tc.rule == "" && (r.RepeatInterval.D() != time.Hour || r.MaxNotifications != 3 || !r.Tells("Alice") || !r.Tells("Bob")) {
			t.Errorf("%s: the default rule is %+v", tc.what, r)
		}
		if tc.rule == "Nights" && (r.Tells("Alice") || !r.Tells("Bob") || r.RepeatInterval.D() != 5*time.Minute) {
			t.Errorf("%s: the rule is %+v", tc.what, r)
		}
	}

	for what, change := range map[string]func(*Config){
		"a recipient nobody is":     func(c *Config) { c.NotificationRules[0].Recipients = []string{"Carol"} },
		"a repeat under a minute":   func(c *Config) { c.NotificationRules[0].RepeatInterval = Duration(time.Second) },
		"a bad matcher":             func(c *Config) { c.NotificationRules[1].Labels = []string{`service=~"("`} },
		"a day that is none":        func(c *Config) { c.NotificationRules[0].Times[0].Days = []string{"friday"} },
		"a time that is none":       func(c *Config) { c.NotificationRules[0].Times[0].To = "25:00" },
		"two rules of one name":     func(c *Config) { c.NotificationRules[1].Name = "Nights" },
		"a severity that is none":   func(c *Config) { c.NotificationRules[0].Severities = []string{"fatal"} },
		"a time zone that is none":  func(c *Config) { c.NotificationRules[0].Timezone = "Mars/Olympus" },
		"a recipient still in use":  func(c *Config) { c.Feishu.OnCall = c.Feishu.OnCall[:1] },
		"too many notifications":    func(c *Config) { c.DefaultNotification.MaxNotifications = 5000 },
		"an inhibit rule's matcher": func(c *Config) { c.Routing.Inhibit[0].SourceMatchers = []string{"x"} },
	} {
		bad := m.View().Settings
		bad.NotificationRules = append([]NotificationRule(nil), bad.NotificationRules...)
		bad.NotificationRules[0].Times = append([]TimeRange(nil), bad.NotificationRules[0].Times...)
		bad.Routing.Inhibit = append([]Inhibit(nil), bad.Routing.Inhibit...)
		change(&bad)
		if _, _, err := m.Update(context.Background(), "alice", "console", SettingsInput{Settings: &bad}); err == nil {
			t.Errorf("%s was saved", what)
		}
	}
}
