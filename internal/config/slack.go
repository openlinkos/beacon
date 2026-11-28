package config

import (
	"errors"

	"github.com/openlinkos/beacon/internal/notify"
)

// SlackChannel routes alerts to Slack's incoming webhook.
const SlackChannel = "slack"

// Slack marks the Slack incoming webhook section in settings.
type Slack struct{}

func (c *Config) validateSlack() error {
	if c.Secrets.SlackWebhookURL == "" {
		return nil
	}
	if !notify.ValidSlackWebhookURL(c.Secrets.SlackWebhookURL) {
		return errors.New("slack_webhook_url must be a Slack or GovSlack incoming webhook URL")
	}
	return nil
}
