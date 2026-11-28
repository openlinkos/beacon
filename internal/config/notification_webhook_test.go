package config

import (
	"strings"
	"testing"
	"time"
)

func TestNotificationWebhookRouting(t *testing.T) {
	const endpoint = "http://notifications:8080/receiver?token=fixture"
	const key = "webhook-signing-fixture"

	tests := []struct {
		name                    string
		tweak                   func(*Config, *Secrets)
		critical, warning, info string
		buzz, push              time.Duration
	}{
		{"only channel", nil, NotificationWebhookChannel, NotificationWebhookChannel, NotificationWebhookChannel, 0, 0},
		{"with Pushover", func(_ *Config, s *Secrets) {
			s.PushoverToken, s.PushoverUserKey = "token", "user"
		}, NotificationWebhookChannel, NotificationWebhookChannel, NotificationWebhookChannel, 0, 15 * time.Minute},
		{"app takes priority", func(c *Config, s *Secrets) {
			s.FeishuAppID, s.FeishuAppSecret = "cli_x", "feishu-app-fixture"
			c.Feishu.ChatID = "oc_1"
			c.Feishu.OnCall = []OnCaller{{OpenID: "ou_a", Name: "A"}}
		}, "app", "app", "app", 10 * time.Minute, 0},
		{"bot takes priority", func(_ *Config, s *Secrets) {
			s.FeishuWebhookURL = "https://open.feishu.cn/example"
		}, "webhook", "webhook", "webhook", 0, 0},
		{"app and bot keep priority", func(c *Config, s *Secrets) {
			s.FeishuAppID, s.FeishuAppSecret = "cli_x", "feishu-app-fixture"
			c.Feishu.ChatID = "oc_1"
			c.Feishu.OnCall = []OnCaller{{OpenID: "ou_a", Name: "A"}}
			s.FeishuWebhookURL = "https://open.feishu.cn/example"
		}, "app", "app", "webhook", 10 * time.Minute, 0},
		{"explicit override", func(c *Config, s *Secrets) {
			s.FeishuAppID, s.FeishuAppSecret = "cli_x", "feishu-app-fixture"
			c.Feishu.ChatID = "oc_1"
			c.Feishu.OnCall = []OnCaller{{OpenID: "ou_a", Name: "A"}}
			c.Escalation = map[string]Policy{
				"critical": {Channel: "app"},
				"warning":  {Channel: NotificationWebhookChannel},
				"info":     {Channel: "none"},
			}
		}, "app", NotificationWebhookChannel, "none", 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Defaults()
			cfg.Escalation = nil
			sec := Secrets{
				NotificationWebhookURL:    endpoint,
				NotificationWebhookSecret: key,
			}
			if tc.tweak != nil {
				tc.tweak(&cfg, &sec)
			}
			c, err := Compile(cfg, sec)
			if err != nil {
				t.Fatal(err)
			}
			wantCritical := Policy{Channel: tc.critical, Buzz: Duration(tc.buzz), Pushover: Duration(tc.push)}
			if c.Policy("critical") != wantCritical || c.Policy("warning").Channel != tc.warning || c.Policy("info").Channel != tc.info {
				t.Errorf("wrong escalation policy: %+v", c.Escalation)
			}
		})
	}
}

func TestNotificationWebhookInvalidConfiguration(t *testing.T) {
	const marker = "do-not-print-this-marker"
	tests := []struct {
		name, field string
		tweak       func(*Config, *Secrets)
	}{
		{"url only", "go together", func(_ *Config, s *Secrets) {
			s.NotificationWebhookURL = "https://notify.example.com/receiver?token=" + marker
		}},
		{"secret only", "go together", func(_ *Config, s *Secrets) {
			s.NotificationWebhookSecret = marker
		}},
		{"unconfigured escalation", "escalation.warning", func(c *Config, _ *Secrets) {
			c.Escalation = map[string]Policy{"warning": {Channel: NotificationWebhookChannel}}
		}},
		{"invalid URL content", "notification_webhook.url", func(_ *Config, s *Secrets) {
			s.NotificationWebhookURL = marker
			s.NotificationWebhookSecret = marker
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Defaults()
			cfg.Escalation = nil
			var sec Secrets
			tc.tweak(&cfg, &sec)
			_, err := Compile(cfg, sec)
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("expected error mentioning %s, got %v", tc.field, err)
			}
			if strings.Contains(err.Error(), marker) {
				t.Error("configuration error contains a secret value")
			}
		})
	}
}
