package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Before there were notification channels the settings held two destinations of their own, a signed webhook
// and a Slack webhook, which the notification rules named as the chat of a severity. Settings that still
// hold one are read without it, and it waits in Older until it is a channel (channels.TakeOver).
const (
	olderWebhook = store.OlderWebhook
	olderSlack   = store.OlderSlack
)

// olderSecrets are the addresses and the signing secret of the two, among the stored secrets.
type olderSecrets struct {
	WebhookURL    string `json:"notification_webhook_url,omitempty"`
	WebhookSecret string `json:"notification_webhook_secret,omitempty"`
	SlackURL      string `json:"slack_webhook_url,omitempty"`
}

// Older are the two as stored settings have them, and the severities whose alerts went to each.
type Older struct {
	WebhookURL, WebhookSecret, SlackURL string
	Webhook, Slack                      []string
}

// OlderSetting says what became of one of the two's settings or secrets, or "" of any other key: who still
// sends one is told, as nothing would read it.
func OlderSetting(key string) string {
	typ := ""
	switch key {
	case olderWebhook, "notification_webhook_url", "notification_webhook_secret":
		typ = "webhook"
	case olderSlack, "slack_webhook_url":
		typ = "slack"
	default:
		return ""
	}
	return key + " is a notification channel now: add one of type " + typ + " at /api/v1/notification-channels"
}

// EmptyOlderSection reports whether a setting is the empty section an earlier version had for one of the
// two, which held secrets alone: settings read from that version and sent back have it, and it says nothing.
func EmptyOlderSection(key string, value json.RawMessage) bool {
	var fields map[string]json.RawMessage
	return (key == olderWebhook || key == olderSlack) && json.Unmarshal(value, &fields) == nil && len(fields) == 0
}

// UnmarshalJSON reads a change of the settings, which names no setting there is not.
func (in *SettingsInput) UnmarshalJSON(b []byte) error {
	var all map[string]json.RawMessage
	var given struct{ Settings, Secrets map[string]json.RawMessage }
	if json.Unmarshal(b, &all) == nil && json.Unmarshal(b, &given) == nil {
		n := len(given.Settings)
		maps.DeleteFunc(given.Settings, EmptyOlderSection)
		if len(given.Settings) < n {
			all["settings"], _ = json.Marshal(given.Settings)
			b, _ = json.Marshal(all)
		}
	}
	for _, keys := range []map[string]json.RawMessage{given.Settings, given.Secrets} {
		for _, k := range slices.Sorted(maps.Keys(keys)) {
			if gone := OlderSetting(k); gone != "" {
				return errors.New(gone)
			}
		}
	}
	type plain SettingsInput
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode((*plain)(in))
}

var errOlderPending = fmt.Errorf("%w: the webhook and Slack settings are becoming notification channels; try again in a moment", ErrSettingsConflict)

// takeOlder takes the two out of settings read from the database, and gives them, or nil when there are
// none. A severity that named one has no chat any more, and keeps when it goes to a phone.
func takeOlder(c *Config, sec storedSecrets) *Older {
	o := &Older{WebhookURL: sec.WebhookURL, WebhookSecret: sec.WebhookSecret, SlackURL: sec.SlackURL}
	chosen := "" // the one that no rules at all meant, for every severity
	if c.Escalation == nil && (sec.FeishuAppID == "" || sec.FeishuAppSecret == "") && sec.FeishuWebhookURL == "" {
		switch {
		case o.WebhookURL != "" && o.WebhookSecret != "":
			chosen = olderWebhook
		case o.SlackURL != "":
			chosen = olderSlack
		}
	}
	for _, sev := range Severities {
		ch := chosen
		if c.Escalation != nil {
			ch = c.Policy(sev).Channel
		}
		switch ch {
		case olderWebhook:
			o.Webhook = append(o.Webhook, sev)
		case olderSlack:
			o.Slack = append(o.Slack, sev)
		}
	}
	named := false
	for sev, p := range c.Escalation {
		if p.Channel == olderWebhook || p.Channel == olderSlack {
			p.Channel, named = "none", true
			c.Escalation[sev] = p
		}
	}
	if chosen != "" && sec.PushoverUserKey != "" && sec.PushoverToken != "" {
		// no rules and no chat would mean Pushover at once: it comes when nobody acknowledged, as before
		c.Escalation = map[string]Policy{"critical": {Channel: "none", Pushover: Duration(15 * time.Minute)},
			"warning": {Channel: "none"}, "info": {Channel: "none"}}
	}
	if !named && sec.olderSecrets == (olderSecrets{}) {
		return nil
	}
	return o
}

// Older are the older destinations that are not channels yet, or nil. Nothing else can be saved meanwhile.
func (m *Manager) Older() *Older {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.older == nil {
		return nil
	}
	o := *m.older
	o.Webhook, o.Slack = slices.Clone(o.Webhook), slices.Clone(o.Slack)
	return &o
}

// ForgetOlder stores the settings without the older destinations, once they are channels. While the database
// takes no writes they are without them in memory, as the channels are.
func (m *Manager) ForgetOlder(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.older == nil {
		return nil
	}
	cfg, err := json.Marshal(m.raw)
	if err != nil {
		return err
	}
	sec, err := m.sealSecrets(fromSecrets(m.sec))
	if err != nil {
		return err
	}
	ver, err := m.store.KeepSettings(m.version, cfg, sec, store.AuditEntry{Actor: "beacon", Via: "start", Action: "settings.update", Target: "system",
		Detail: "settings; the webhook and Slack settings are notification channels now"})
	if errors.Is(err, store.ErrConflict) {
		return ErrSettingsConflict
	}
	if err != nil {
		return err
	}
	m.version, m.older, m.kept = ver, nil, m.store.Unsaved() != nil
	return nil
}
