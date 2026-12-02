package store

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Notification channels (package channels): where alerts are told besides the on-call people, each with
// its provider's settings and its secrets sealed with the master key; and the notices waiting to be
// delivered to them, kept until delivered or given up, so that a restart loses none.
var (
	bucketChannels      = []byte("notification-channels")
	bucketChannelQueue  = []byte("notification-queue")
	bucketChannelMarked = []byte("notification-reminders")
)

// NotificationChannel is one channel. Secrets is the sealed JSON of its secret fields; SecretFields
// names them, so that a reader knows which are set without seeing any. Twin names an older
// single-purpose setting (notification_webhook, slack) the channel was made from: while that setting is
// still in force, the channel stays quiet so that nothing is sent twice.
type NotificationChannel struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Type         string            `json:"type"`
	Settings     map[string]string `json:"settings,omitempty"`
	Secrets      []byte            `json:"secrets,omitempty"`
	SecretFields []string          `json:"secret_fields,omitempty"`
	Default      bool              `json:"default,omitempty"`
	Disabled     bool              `json:"disabled,omitempty"`
	Twin         string            `json:"twin,omitempty"`
	// TitleTemplate and BodyTemplate are the channel's own wording, Go templates (package channels);
	// empty: Beacon's.
	TitleTemplate string    `json:"title_template,omitempty"`
	BodyTemplate  string    `json:"body_template,omitempty"`
	Created       time.Time `json:"created"`
	Updated       time.Time `json:"updated"`
	By            string    `json:"by,omitempty"`
}

// ChannelNotice is a message waiting for a channel.
type ChannelNotice struct {
	ID       string          `json:"id"`
	Channel  string          `json:"channel"`
	Event    string          `json:"event"` // firing, resolved, reminder
	Group    string          `json:"group,omitempty"`
	Body     json.RawMessage `json:"body"` // what to say (package channels)
	Created  time.Time       `json:"created"`
	NextAt   time.Time       `json:"next_at"`
	Attempts int             `json:"attempts,omitempty"`
	LastErr  string          `json:"last_error,omitempty"`
}

// Channels lists the channels, by name.
func (s *Store) Channels() []NotificationChannel {
	var out []NotificationChannel
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketChannels, kv.Range{}, func(_, v []byte) bool {
			var c NotificationChannel
			if json.Unmarshal(v, &c) == nil {
				out = append(out, c)
			}
			return true
		})
		return nil
	})
	slices.SortFunc(out, func(a, b NotificationChannel) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// Channel returns the channel with id.
func (s *Store) Channel(id string) (NotificationChannel, bool) {
	var c NotificationChannel
	found := false
	_ = s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketChannels, []byte(id)); v != nil {
			found = json.Unmarshal(v, &c) == nil
		}
		return nil
	})
	return c, found
}

// PutChannel stores a channel and its audit entry together.
func (s *Store) PutChannel(c NotificationChannel, entry AuditEntry) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Put(bucketChannels, []byte(c.ID), b) }); err != nil {
		return err
	}
	return s.Audit(entry)
}

// DeleteChannel removes a channel, and what waits for it.
func (s *Store) DeleteChannel(id string, entry AuditEntry) error {
	err := s.db.Update(func(tx kv.Tx) error {
		var gone [][]byte
		tx.Range(bucketChannelQueue, kv.Range{}, func(k, v []byte) bool {
			var n ChannelNotice
			if json.Unmarshal(v, &n) == nil && n.Channel == id {
				gone = append(gone, append([]byte(nil), k...))
			}
			return true
		})
		for _, k := range gone {
			if err := tx.Delete(bucketChannelQueue, k); err != nil {
				return err
			}
		}
		return tx.Delete(bucketChannels, []byte(id))
	})
	if err != nil {
		return err
	}
	return s.Audit(entry)
}

// QueueNotices stores notices to deliver.
func (s *Store) QueueNotices(ns []ChannelNotice) error {
	if len(ns) == 0 {
		return nil
	}
	return s.db.Update(func(tx kv.Tx) error {
		for _, n := range ns {
			b, err := json.Marshal(n)
			if err != nil {
				return err
			}
			if err := tx.Put(bucketChannelQueue, []byte(n.ID), b); err != nil {
				return err
			}
		}
		return nil
	})
}

// Notices lists the notices waiting, the oldest first.
func (s *Store) Notices() []ChannelNotice {
	var out []ChannelNotice
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketChannelQueue, kv.Range{}, func(_, v []byte) bool {
			var n ChannelNotice
			if json.Unmarshal(v, &n) == nil {
				out = append(out, n)
			}
			return true
		})
		return nil
	})
	slices.SortFunc(out, func(a, b ChannelNotice) int { return a.Created.Compare(b.Created) })
	return out
}

// FinishNotice removes a delivered (or abandoned) notice, or stores it for another try.
func (s *Store) FinishNotice(n ChannelNotice, done bool) error {
	return s.db.Update(func(tx kv.Tx) error {
		if done {
			return tx.Delete(bucketChannelQueue, []byte(n.ID))
		}
		b, err := json.Marshal(n)
		if err != nil {
			return err
		}
		return tx.Put(bucketChannelQueue, []byte(n.ID), b)
	})
}

// Reminded is when a firing group's channels were last told of it (its firing, or a reminder).
func (s *Store) Reminded(group string) time.Time {
	var t time.Time
	_ = s.db.View(func(tx kv.Tx) error {
		t, _ = time.Parse(time.RFC3339Nano, string(tx.Get(bucketChannelMarked, []byte(group))))
		return nil
	})
	return t
}

// SetReminded records when a group's channels were told of it; a zero time forgets it.
func (s *Store) SetReminded(group string, at time.Time) error {
	return s.db.Update(func(tx kv.Tx) error {
		if at.IsZero() {
			return tx.Delete(bucketChannelMarked, []byte(group))
		}
		return tx.Put(bucketChannelMarked, []byte(group), []byte(at.UTC().Format(time.RFC3339Nano)))
	})
}
