package config

import (
	"errors"

	"github.com/openlinkos/beacon/internal/notify"
)

// NotificationWebhookChannel selects the team's signed notification webhook.
const NotificationWebhookChannel = "notification_webhook"

// NotificationWebhook marks the signed notification webhook section in settings.
type NotificationWebhook struct{}

func (c *Config) validateNotificationWebhook() error {
	url, secret := c.Secrets.NotificationWebhookURL, c.Secrets.NotificationWebhookSecret
	if url == "" && secret == "" {
		return nil
	}
	if (url == "") != (secret == "") {
		return errors.New("notification_webhook url and secret go together")
	}
	if !notify.ValidWebhookURL(url) {
		return errors.New("notification_webhook.url must be an absolute HTTP(S) URL without userinfo or a fragment")
	}
	return nil
}
