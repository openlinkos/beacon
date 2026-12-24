package store

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// The record of notifications: one row for everything a notification channel or a recipient was told of
// an alert, or was to be told and why it was not. A row is written when the notice is queued and holds
// the last try's result, so that a delivery that took ten tries is one row. Rows outlive the episode they
// belong to and go with the incidents' history (PruneNotifications).
var bucketNotificationRecords = []byte("notification-records")

// How a notification went.
const (
	NoticeWaiting   = "waiting"   // queued, not tried yet
	NoticeRetrying  = "retrying"  // the last try failed; another follows
	NoticeDelivered = "delivered" // the provider took it
	NoticeGivenUp   = "given_up"  // it failed and is not tried again
	NoticeWithdrawn = "withdrawn" // its channel was removed before it was sent
	NoticeSkipped   = "skipped"   // the channel does not take it; Error says which of its limits
)

// Whom a notification was for.
const (
	NoticeToChannel    = "channel"    // a notification channel
	NoticeToRecipients = "recipients" // the notification rules' recipients
)

// NotificationRecord is one row. Channel is a notification channel's id, or for the recipients the
// provider they were told by (app, webhook, feishu-buzz, pushover, bark; notification_webhook and slack in
// rows from before those two became channels); Name and Type are a notification channel's as they were
// then, and Names the people a recipients' notification named, where it names any. Error is why the last
// try failed, without any address or secret in it.
type NotificationRecord struct {
	ID       string    `json:"id"` // begins with the time, so that the rows of an alert are in order
	Alert    string    `json:"alert"`
	Episode  string    `json:"episode,omitempty"`
	Event    string    `json:"event"`
	To       string    `json:"to"`
	Channel  string    `json:"channel"`
	Name     string    `json:"name,omitempty"`
	Type     string    `json:"type,omitempty"`
	Names    []string  `json:"names,omitempty"`
	At       time.Time `json:"at"`
	Severity string    `json:"severity,omitempty"` // the alert's then, of a notification channel's rows
	// Incident is which of an episode's incidents in an incident tool the row is about, from 1; 0 of any
	// other channel, of a recovery, which is about all of them, and before the first try.
	Incident int       `json:"incident,omitempty"`
	Result   string    `json:"result"`
	Attempts int       `json:"attempts"`
	TriedAt  time.Time `json:"tried_at,omitzero"`
	NextAt   time.Time `json:"next_at,omitzero"` // when it is tried again, while retrying
	Error    string    `json:"error,omitempty"`
}

const noticeIDTime = "20060102T150405.000000000"

// NoticeID is the id of a notification made at a time; tail tells apart those of one moment.
func NoticeID(at time.Time, tail string) string { return at.UTC().Format(noticeIDTime) + "-" + tail }

func noticeKey(alert, id string) []byte { return []byte(alert + "\x00" + id) }

func putNotice(tx kv.Tx, r NotificationRecord) error {
	if r.Alert == "" || r.ID == "" {
		return nil
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return tx.Put(bucketNotificationRecords, noticeKey(r.Alert, r.ID), b)
}

// PutNotification writes rows, each in the place of the one with its id.
func (s *Store) PutNotification(rs ...NotificationRecord) error {
	if len(rs) == 0 {
		return nil
	}
	return s.keep(func(tx kv.Tx) error {
		for _, r := range rs {
			if err := putNotice(tx, r); err != nil {
				return err
			}
		}
		return nil
	})
}

// Notification reads one row.
func (s *Store) Notification(alert, id string) (NotificationRecord, bool) {
	var r NotificationRecord
	found := false
	_ = s.view(func(tx kv.Tx) error {
		if v := tx.Get(bucketNotificationRecords, noticeKey(alert, id)); v != nil {
			found = json.Unmarshal(v, &r) == nil
		}
		return nil
	})
	return r, found
}

// ChannelNotifications lists what an alert's channels were told of an episode, the newest first. It reads
// no further back than that: a channel hears of an episode only after all there was to say of the last.
func (s *Store) ChannelNotifications(alert, episode string) ([]NotificationRecord, error) {
	var out []NotificationRecord
	err := s.view(func(tx kv.Tx) error {
		tx.Range(bucketNotificationRecords, kv.Range{Prefix: noticeKey(alert, ""), Reverse: true}, func(_, v []byte) bool {
			var r NotificationRecord
			if json.Unmarshal(v, &r) != nil || r.To != NoticeToChannel {
				return true
			}
			if r.Episode != episode {
				return false
			}
			out = append(out, r)
			return true
		})
		return nil
	})
	return out, err
}

// Notifications lists an alert's rows, the newest first: those of one episode, or with "" of all; those
// before the row with an id, when one is given; at most limit, when it is above 0.
func (s *Store) Notifications(alert, episode, before string, limit int) ([]NotificationRecord, error) {
	out := []NotificationRecord{}
	rng := kv.Range{Prefix: noticeKey(alert, ""), Reverse: true}
	if before != "" {
		rng.Start = noticeKey(alert, before)
	}
	err := s.view(func(tx kv.Tx) error {
		tx.Range(bucketNotificationRecords, rng, func(_, v []byte) bool {
			var r NotificationRecord
			if json.Unmarshal(v, &r) == nil && (episode == "" || r.Episode == episode) {
				out = append(out, r)
			}
			return limit <= 0 || len(out) < limit
		})
		return nil
	})
	return out, err
}

// PruneNotifications drops the rows made before a time, and says how many.
func (s *Store) PruneNotifications(before time.Time) (int, error) {
	n, cut := 0, before.UTC().Format(noticeIDTime)
	err := s.update(func(tx kv.Tx) error {
		var gone [][]byte
		tx.Range(bucketNotificationRecords, kv.Range{}, func(k, _ []byte) bool {
			if _, id, ok := strings.Cut(string(k), "\x00"); ok && id < cut {
				gone = append(gone, []byte(string(k)))
			}
			return true
		})
		for _, k := range gone {
			if err := tx.Delete(bucketNotificationRecords, k); err != nil {
				return err
			}
		}
		n = len(gone)
		return nil
	})
	return s.deleted(n, err)
}
