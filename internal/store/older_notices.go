package store

import (
	"encoding/json"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Before there were notification channels the settings held a webhook and a Slack destination, whose notices
// waited with the alert's group, the webhook's in its JSON and Slack's in a bucket of their own. Whoever
// makes channels of the two (channels.TakeOver) moves here what waits to them. Nothing else reads these.
var bucketSlackNotices = []byte("slack-notices")

// OlderNotice is a notice that waited for one of the two.
type OlderNotice struct {
	Delivery string          `json:"delivery"`
	Event    string          `json:"event"`
	Episode  string          `json:"episode"`
	At       time.Time       `json:"at"`
	RetryAt  time.Time       `json:"retry_at,omitzero"`
	Body     json.RawMessage `json:"body"`
}

// The names of the two, in the settings, in the alerts and in the record of notifications.
const (
	OlderWebhook = "notification_webhook"
	OlderSlack   = "slack"
)

// MoveOlderNotices gives each of the two's waiting notices to the channel made of it (to, by the name of
// the two), in the order they had, and says how many there were. The rows of what waits, and of the alerts
// that fire, become the channel's too, so that a recovery goes where its alert went. say makes the
// channel's message of a notice, whose row says it was about event. It changes nothing the second time. What
// the database refuses is kept in memory (kept.go).
func (s *Store) MoveOlderNotices(to map[string]NotificationChannel, say func(from, event string, g Group, n OlderNotice) json.RawMessage) (int, error) {
	moved := 0
	err := s.keep(func(tx kv.Tx) error {
		moved = 0
		var groups []Group
		known := map[string]bool{}
		slack := map[string][]OlderNotice{}
		tx.Range(bucketGroups, kv.Range{}, func(_, v []byte) bool {
			var g Group
			if json.Unmarshal(v, &g) == nil {
				groups, known[g.ID] = append(groups, g), true
			}
			return true
		})
		tx.Range(bucketSlackNotices, kv.Range{}, func(k, v []byte) bool {
			var state struct {
				Queue []OlderNotice `json:"queue"`
			}
			_ = json.Unmarshal(v, &state)
			slack[string(k)] = state.Queue
			if !known[string(k)] {
				groups = append(groups, Group{ID: string(k)})
			}
			return true
		})
		for _, g := range groups {
			waiting := map[string][]OlderNotice{OlderWebhook: g.OlderNotices, OlderSlack: slack[g.ID]}
			for from, c := range to {
				if err := moveNotices(tx, g, from, c, waiting[from], say); err != nil {
					return err
				}
				moved += len(waiting[from])
			}
			if _, ok := to[OlderSlack]; ok {
				if err := tx.Delete(bucketSlackNotices, []byte(g.ID)); err != nil {
					return err
				}
			}
			_, hook := to[OlderWebhook]
			_, sent := to[g.Channel]
			if !known[g.ID] || !sent && (!hook || !g.OlderWebhook && len(g.OlderNotices) == 0) {
				continue
			}
			if hook {
				g.OlderWebhook, g.OlderNotices = false, nil
			}
			if sent {
				g.Channel = "none" // no chat of the notification rules
			}
			b, err := json.Marshal(g)
			if err != nil {
				return err
			}
			if err := tx.Put(bucketGroups, []byte(g.ID), b); err != nil {
				return err
			}
		}
		return nil
	})
	return moved, err
}

// moveNotices is MoveOlderNotices for one alert and one of the two.
func moveNotices(tx kv.Tx, g Group, from string, c NotificationChannel, waiting []OlderNotice, say func(from, event string, g Group, n OlderNotice) json.RawMessage) error {
	queued := map[string]bool{}
	for _, n := range waiting {
		queued[NoticeID(n.At, n.Delivery)] = true
	}
	rows := map[string]NotificationRecord{}
	tx.Range(bucketNotificationRecords, kv.Range{Prefix: noticeKey(g.ID, "")}, func(_, v []byte) bool {
		var r NotificationRecord
		if json.Unmarshal(v, &r) == nil && r.To == NoticeToRecipients && r.Channel == from && (queued[r.ID] || g.Firing() && r.Episode == g.Episode) {
			r.To, r.Channel, r.Name, r.Type = NoticeToChannel, c.ID, c.Name, c.Type
			rows[r.ID] = r
		}
		return true
	})
	for _, r := range rows {
		if err := putNotice(tx, r); err != nil {
			return err
		}
	}
	for _, old := range waiting {
		n := ChannelNotice{ID: NoticeID(old.At, old.Delivery), Channel: c.ID, Event: old.Event, Group: g.ID, Created: old.At, NextAt: old.At}
		if r, ok := rows[n.ID]; ok {
			n.Event, n.Attempts, n.TriedAt, n.LastErr = r.Event, r.Attempts, r.TriedAt, r.Error
		}
		if !old.RetryAt.IsZero() {
			n.NextAt, n.Attempts = old.RetryAt, max(n.Attempts, 1)
		}
		n.Body = say(from, n.Event, g, old)
		b, err := json.Marshal(n)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketChannelQueue, []byte(n.ID), b); err != nil {
			return err
		}
	}
	return nil
}
