package channels

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

// Before there were channels the settings held a signed webhook and a Slack webhook, which the notification
// rules named as the chat of a severity. TakeOver makes a channel of each, once, so that every alert goes
// on to where it went: from every monitor, of the severities whose rule named it, in the same words of the
// webhook's payload (version 1). One that no rule named was told nothing, and is a channel that is off.
//
// Earlier versions made channels of the two already (store.NotificationChannel.Twin), which kept quiet
// while the settings were there. Such a channel takes over when it sends to the same place, or when nobody
// has touched it since; another is somebody's own, and is switched off as it was quiet until now.

// older is one of the two.
type older struct {
	name, typ, id, title string // its name in the settings; the channel's type, id and name
	settings, secrets    map[string]string
	severities           []string // whose rule named it
}

func olderOnes(o config.Older) []older {
	var out []older
	if o.WebhookURL != "" && o.WebhookSecret != "" {
		out = append(out, older{store.OlderWebhook, "webhook", "notification-webhook", "Notification webhook", map[string]string{"version": "1"},
			map[string]string{"url": o.WebhookURL, "signing_secret": o.WebhookSecret}, o.Webhook})
	}
	if o.SlackURL != "" {
		out = append(out, older{store.OlderSlack, "slack", "slack", "Slack", nil, map[string]string{"webhook_url": o.SlackURL}, o.Slack})
	}
	return out
}

const takeOverTries = 5

// TakeOver makes channels of the webhook and Slack destinations the settings may still hold, gives them
// what waits, and then clears the settings. The instance that leads calls it before it handles any alert;
// with nothing to do it changes nothing, and after it was interrupted it goes on where it was.
//
// A database that takes no writes stops none of it: the channels, what waits for them and the settings
// without the two are then kept in memory, as alerts are (store.KeepGroup), so that every alert goes where
// it went, and are stored with the first write the database takes. Until then it has the older settings as
// they were, for the next start.
func (s *Service) TakeOver(ctx context.Context, settings *config.Manager) error {
	for n := 1; ; n++ {
		o := settings.Older()
		if o == nil {
			return nil
		}
		err := s.takeOver(*o)
		if err == nil {
			err = settings.ForgetOlder(ctx)
		}
		if err == nil {
			if refused := s.d.Store.Unsaved(); refused != nil {
				s.d.Log.Error("the older notification settings could not be stored as notification channels, as the database takes no writes; "+
					"their alerts go out all the same, and storing them is tried until it succeeds", "err", refused)
			}
		}
		if !errors.Is(err, store.ErrConflict) && !errors.Is(err, config.ErrSettingsConflict) || n == takeOverTries {
			return err
		}
		if err := settings.Reload(); err != nil { // another instance was faster
			return err
		}
	}
}

func (s *Service) takeOver(o config.Older) error {
	made := map[string]store.NotificationChannel{}
	for _, d := range olderOnes(o) {
		c, err := s.successor(d)
		if err != nil {
			return fmt.Errorf("the %s setting could not become a notification channel: %w", d.name, err)
		}
		made[d.name] = c
		s.d.Log.Info("an older notification setting is a notification channel now", "setting", d.name, "channel", c.ID, "severities", strings.Join(d.severities, ","))
	}
	n, err := s.d.Store.MoveOlderNotices(made, func(from, event string, g store.Group, n store.OlderNotice) json.RawMessage {
		return asJSON(olderMessage(from, event, g, n))
	})
	if err != nil {
		return fmt.Errorf("what waits for the older notification settings could not be moved: %w", err)
	}
	if n > 0 {
		s.d.Log.Info("what waited for the older notification settings waits for their channels now", "notices", n)
	}
	return nil
}

// successor is the channel of one of the two, stored.
func (s *Service) successor(d older) (store.NotificationChannel, error) {
	var c, untouched store.NotificationChannel
	var twins []store.NotificationChannel
	taken := map[string]bool{}
	for _, x := range s.d.Store.Channels() {
		taken[x.ID] = true
		if x.Twin != d.name {
			continue
		}
		twins = append(twins, x)
		sec, err := s.unseal(x)
		switch {
		case err == nil && x.Type == d.typ && maps.Equal(sec, d.secrets) && c.ID == "":
			c = x
		case x.Type == d.typ && x.By == olderActor && x.Created.Equal(x.Updated):
			untouched = x // of what the setting was before somebody changed it
		}
	}
	if c.ID == "" {
		c = untouched
	}
	for _, x := range twins {
		if x.ID != c.ID && !x.Disabled {
			x.Disabled = true
			if err := s.putOlder(x, "channel_change", d, "switched off, as it was quiet beside the "+d.name+" setting"); err != nil {
				return c, err
			}
		}
	}
	if c.ID == "" {
		// an id free in the same reading: a twin made since has it, and storing this one is a conflict
		c = store.NotificationChannel{ID: d.id, Name: d.title, Type: d.typ, Twin: d.name, Created: s.d.Now()}
		for n := 2; taken[c.ID]; n++ {
			c.ID = d.id + "-" + strconv.Itoa(n)
		}
	}
	return s.settle(c, d)
}

// olderActor is who the audit log and the channels name for what TakeOver does.
const olderActor = "beacon"

// settle stores c, which may be new, as the setting's: where it sent, and what it was told.
func (s *Service) settle(c store.NotificationChannel, d older) (store.NotificationChannel, error) {
	was, action := c, "channel_change"
	if c.Updated.IsZero() {
		action = "channel_add"
	}
	settings := maps.Clone(d.settings)
	for k, v := range c.Settings {
		if settings == nil {
			settings = map[string]string{}
		}
		settings[k] = v
	}
	c.Settings = settings
	if sec, err := s.unseal(c); err != nil || !maps.Equal(sec, d.secrets) {
		if c.Secrets, c.SecretFields, err = s.seal(c.ID, maps.Clone(d.secrets)); err != nil {
			return c, err
		}
		c.Sources = nil // they came from the settings, whatever they came from before
	}
	c.Disabled = len(d.severities) == 0
	if !c.Disabled {
		var err error
		if c.Severities, _, err = checkLimits(d.severities, nil); err != nil {
			return c, err
		}
		c.Default, c.Every, c.TookOver, c.Hours = true, true, true, nil
	}
	if reflect.DeepEqual(was, c) {
		return c, nil
	}
	what := "takes the alerts that went to the " + d.name + " setting: " + strings.Join(d.severities, ", ")
	if c.Disabled {
		what = "made from the " + d.name + " setting, and off: no notification rule sent to it"
	}
	return c, s.putOlder(c, action, d, what)
}

func (s *Service) putOlder(c store.NotificationChannel, action string, d older, detail string) error {
	version := c.Version // 0 of a new one: nobody else may have made it meanwhile
	c.Updated, c.By = s.d.Now(), olderActor
	return s.d.Store.KeepChannel(c, &version, store.AuditEntry{Time: c.Updated, Actor: olderActor, Via: "start", Action: action, Target: c.ID, Detail: d.typ + ": " + detail})
}

// olderMessage says a notice that waited for one of the two as a channel's message: the webhook's body is
// made again from the same words, and Slack's text and link are read out of its blocks.
func olderMessage(from, event string, g store.Group, n store.OlderNotice) Message {
	m := Message{Event: event, Alert: g.ID, Episode: n.Episode, Severity: g.Severity, At: n.At, Delivery: n.Delivery}
	switch from {
	case store.OlderWebhook:
		var was webhookNotice
		if json.Unmarshal(n.Body, &was) == nil {
			m.Alert, m.Episode, m.Severity, m.URL = was.Alert.ID, was.Alert.Episode, was.Alert.Severity, was.Alert.URL
			m.Title, m.Subject, m.At, m.Delivery = was.Alert.Title, was.Alert.Title, was.At, was.Delivery
		}
	case store.OlderSlack:
		var was struct {
			Text   string `json:"text"`
			Blocks []struct {
				Text struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"text"`
			} `json:"blocks"`
		}
		_ = json.Unmarshal(n.Body, &was)
		m.Title, m.Text, _ = strings.Cut(was.Text, "\n")
		for _, b := range was.Blocks {
			if link, ok := strings.CutPrefix(b.Text.Text, "<"); ok && b.Text.Type == "mrkdwn" {
				m.URL, _, _ = strings.Cut(link, "|")
			}
		}
	}
	m.Title = cmp.Or(m.Title, g.Common["alertname"], g.ID)
	return m
}
