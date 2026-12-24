package config

import (
	"testing"
	"time"
)

// Settings that name no notification rules send every severity to the first chat there is, and critical
// alerts to a phone when nobody acknowledges them; with a phone alone they go there at once.
func TestAutomaticEscalation(t *testing.T) {
	app := func(c *Config, s *Secrets) {
		s.FeishuAppID, s.FeishuAppSecret = "cli_x", "feishu-app-fixture"
		c.Feishu.ChatID = "oc_1"
		c.Feishu.OnCall = []OnCaller{{OpenID: "ou_a", Name: "A"}}
	}
	bot := func(_ *Config, s *Secrets) { s.FeishuWebhookURL = "https://open.feishu.cn/example" }
	pushover := func(_ *Config, s *Secrets) { s.PushoverToken, s.PushoverUserKey = "token", "user" }
	for _, tc := range []struct {
		name          string
		set           []func(*Config, *Secrets)
		critical      Policy
		warning, info string
	}{
		{"nothing", nil, Policy{Channel: "none"}, "none", "none"},
		{"the app", []func(*Config, *Secrets){app}, Policy{Channel: "app", Buzz: Duration(10 * time.Minute)}, "app", "app"},
		{"the bot", []func(*Config, *Secrets){bot}, Policy{Channel: "webhook"}, "webhook", "webhook"},
		{"the app and the bot", []func(*Config, *Secrets){app, bot}, Policy{Channel: "app", Buzz: Duration(10 * time.Minute)}, "app", "webhook"},
		{"the bot and Pushover", []func(*Config, *Secrets){bot, pushover}, Policy{Channel: "webhook", Pushover: Duration(15 * time.Minute)}, "webhook", "webhook"},
		{"Pushover", []func(*Config, *Secrets){pushover}, Policy{Channel: "none", Pushover: Duration(15 * time.Minute), InitialPushover: true}, "none", "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, sec := Defaults(), Secrets{}
			cfg.Escalation = nil
			for _, set := range tc.set {
				set(&cfg, &sec)
			}
			c, err := Compile(cfg, sec)
			if err != nil {
				t.Fatal(err)
			}
			if c.Policy("critical") != tc.critical || c.Policy("warning").Channel != tc.warning || c.Policy("info").Channel != tc.info {
				t.Errorf("the rules: %+v", c.Escalation)
			}
		})
	}
}
