package channels

import (
	"context"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

// The signed notification webhook and the Slack incoming webhook were settings of their own before
// channels. Each becomes a default channel of its kind, once, with the same address and secret. While
// the older setting is still in force the bridge keeps sending through it, as the critical chat the
// escalation policy may name, so the channel made from it (its twin) stays quiet; once an owner clears
// the setting, the channel takes over.

// Older are the older settings a twin may be made from.
type Older struct {
	WebhookURL, WebhookSecret, SlackURL string
}

// TwinWebhook and TwinSlack name the older settings.
const (
	TwinWebhook = "notification_webhook"
	TwinSlack   = "slack"
)

// Twins says which of the older settings are in force.
func Twins(c *config.Config) map[string]bool {
	return map[string]bool{TwinWebhook: c.Secrets.NotificationWebhookURL != "", TwinSlack: c.Secrets.SlackWebhookURL != ""}
}

// MigrateSettings makes the channels of the older settings that have none yet. It changes nothing the
// second time.
func (s *Service) MigrateSettings(ctx context.Context, o Older) {
	have := map[string]bool{}
	for _, c := range s.d.Store.Channels() {
		if c.Twin != "" {
			have[c.Twin] = true
		}
	}
	who := Actor{Name: "beacon", Via: "start"}
	make1 := func(twin, id, name, typ string, sec map[string]string) {
		if have[twin] {
			return
		}
		if _, taken := s.d.Store.Channel(id); taken {
			return
		}
		box, names, err := s.seal(id, sec)
		if err != nil {
			s.d.Log.Error("an older notification setting could not become a channel", "setting", twin, "err", err)
			return
		}
		now := s.d.Now()
		c := store.NotificationChannel{ID: id, Name: name, Type: typ, Secrets: box, SecretFields: names, Default: true, Twin: twin,
			Created: now, Updated: now, By: who.Name}
		if err := s.d.Store.PutChannel(c, nil, store.AuditEntry{Time: now, Actor: who.Name, Via: who.Via, Action: "channel_add", Target: id,
			Detail: typ + ": made from the " + twin + " setting"}); err != nil {
			s.d.Log.Error("an older notification setting could not become a channel", "setting", twin, "err", err)
			return
		}
		s.d.Log.Info("an older notification setting is now a channel; it stays quiet until the setting is cleared", "setting", twin, "channel", id)
	}
	if o.WebhookURL != "" && o.WebhookSecret != "" {
		make1(TwinWebhook, "notification-webhook", "Notification webhook", "webhook", map[string]string{"url": o.WebhookURL, "signing_secret": o.WebhookSecret})
	}
	if o.SlackURL != "" {
		make1(TwinSlack, "slack", "Slack", "slack", map[string]string{"webhook_url": o.SlackURL})
	}
	_ = ctx
}
