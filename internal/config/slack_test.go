package config

import (
	"strings"
	"testing"
)

func TestSlackConfigAndDefaultRoute(t *testing.T) {
	const endpoint = "https://hooks.slack.com/services/T_DEMO/B_DEMO/another-secret"
	for _, tc := range []struct {
		name              string
		withWebhook       bool
		explicit          map[string]Policy
		critical, warning string
	}{
		{"only Slack", false, nil, SlackChannel, SlackChannel},
		{"preserve existing route", true, nil, NotificationWebhookChannel, NotificationWebhookChannel},
		{"route selected by severity", true, map[string]Policy{
			"critical": {Channel: SlackChannel},
			"warning":  {Channel: NotificationWebhookChannel},
		}, SlackChannel, NotificationWebhookChannel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Defaults()
			cfg.Escalation = tc.explicit
			sec := Secrets{SlackWebhookURL: endpoint}
			if tc.withWebhook {
				sec.NotificationWebhookURL = "https://relay.example.com/alerts"
				sec.NotificationWebhookSecret = "key"
			}
			c, err := Compile(cfg, sec)
			if err != nil {
				t.Fatal(err)
			}
			if c.Secrets.SlackWebhookURL != endpoint || c.Policy("critical").Channel != tc.critical || c.Policy("warning").Channel != tc.warning {
				t.Fatal("Slack endpoint or routes were not loaded")
			}
		})
	}

	// Unconfigured Slack escalation and non-Slack webhook URL are refused without leaking secret values.
	cfg1 := Defaults()
	cfg1.Escalation = map[string]Policy{"critical": {Channel: SlackChannel}}
	if _, err := Compile(cfg1, Secrets{}); err == nil || !strings.Contains(err.Error(), "slack_webhook_url") {
		t.Fatalf("expected unconfigured slack error, got %v", err)
	}
	cfg2 := Defaults()
	cfg2.Escalation = nil
	if _, err := Compile(cfg2, Secrets{SlackWebhookURL: "https://unrelated.example.com/another-secret"}); err == nil ||
		!strings.Contains(err.Error(), "slack_webhook_url") || strings.Contains(err.Error(), "another-secret") {
		t.Fatalf("wrong Slack validation result: %v", err)
	}
}
