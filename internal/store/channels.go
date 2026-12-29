package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Notification channels (package channels): where alerts are told besides the recipients, each with
// its provider's settings and its secrets sealed with the master key; and the notices waiting to be
// delivered to them, kept until delivered or given up, so that a restart loses none.
var (
	bucketChannels      = []byte("notification-channels")
	bucketChannelQueue  = []byte("notification-queue")
	bucketChannelMarked = []byte("notification-reminders")
	bucketChannelFailed = []byte("notification-failures")
)

// NotificationChannel is one channel. Secrets is the sealed JSON of its secret fields; SecretFields
// names them, so that a reader knows which are set without seeing any. Every has it take the alerts of
// every monitor, whichever channels each names. Twin names the setting from before there were channels
// (notification_webhook, slack) it was made from, so that it is made once (package channels: TakeOver), and
// TookOver has it send as that setting did: no reminders, and tried for a week.
type NotificationChannel struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Type         string            `json:"type"`
	Settings     map[string]string `json:"settings,omitempty"`
	Secrets      []byte            `json:"secrets,omitempty"`
	SecretFields []string          `json:"secret_fields,omitempty"`
	Default      bool              `json:"default,omitempty"`
	Every        bool              `json:"every,omitempty"`
	Disabled     bool              `json:"disabled,omitempty"`
	Twin         string            `json:"twin,omitempty"`
	TookOver     bool              `json:"took_over,omitempty"`
	// TitleTemplate and BodyTemplate are the channel's own wording, Go templates (package channels);
	// empty: Beacon's.
	TitleTemplate string    `json:"title_template,omitempty"`
	BodyTemplate  string    `json:"body_template,omitempty"`
	Created       time.Time `json:"created"`
	Updated       time.Time `json:"updated"`
	By            string    `json:"by,omitempty"`
	// Severities and Hours limit what the channel takes: alerts of these severities, that are told in
	// these hours. None: all.
	Severities []string       `json:"severities,omitempty"`
	Hours      []ChannelHours `json:"hours,omitempty"`
	Version    int64          `json:"version"` // moves with every save (versions.go)
	// Sources say of the secrets where each came from, by the field's name; none for those from before they were kept.
	Sources map[string]SecretSource `json:"secret_sources,omitempty"`
}

// SecretSource is kept beside a secret of Beacon's own use: who gave it and when, and of one that came from the
// vault the mark of its link (vault.LinkValue), without which the vault pushes nothing there.
type SecretSource struct {
	Link string `json:"link,omitempty"`
	// User says that the user name kept beside the secret came by the link as well.
	User bool      `json:"user,omitempty"`
	By   string    `json:"by,omitempty"`
	At   time.Time `json:"at,omitzero"`
}

// Unlinked is s once its link is over: the secret stays, as one that was typed.
func (s SecretSource) Unlinked() SecretSource {
	s.Link, s.User = "", false
	return s
}

// ChannelHours are hours of the week, in Beacon's time zone: from StartTime to EndTime (HH:MM) on each of
// Weekdays (0 Sunday to 6; none: every day), or to EndTime of the day after when it is not later than
// StartTime.
type ChannelHours struct {
	Weekdays  []int  `json:"weekdays,omitempty"`
	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"`
}

const (
	dayMinutes  = 24 * 60
	WeekMinutes = 7 * dayMinutes // a week begins on Sunday at 00:00
)

// Check says what is wrong with the hours, if anything.
func (h ChannelHours) Check() error {
	if !hhmm.MatchString(h.StartTime) || !hhmm.MatchString(h.EndTime) {
		return errors.New("start_time and end_time are HH:MM")
	}
	for i, d := range h.Weekdays {
		if d < 0 || d > 6 || slices.Contains(h.Weekdays[:i], d) {
			return errors.New("weekdays are 0 (Sunday) to 6, each once")
		}
	}
	return nil
}

// Each calls fn with every minute of the week that is in the hours.
func (h ChannelHours) Each(fn func(minute int)) {
	of := func(clock string) int {
		t, _ := time.Parse("15:04", clock)
		return t.Hour()*60 + t.Minute()
	}
	start, length := of(h.StartTime), of(h.EndTime)-of(h.StartTime)
	if length <= 0 {
		length += dayMinutes
	}
	for d := range 7 {
		if len(h.Weekdays) > 0 && !slices.Contains(h.Weekdays, d) {
			continue
		}
		for m := range length {
			fn((d*dayMinutes + start + m) % WeekMinutes)
		}
	}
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
	TriedAt  time.Time       `json:"tried_at,omitzero"`
	LastErr  string          `json:"last_error,omitempty"`
}

// Channels lists the channels, by name.
func (s *Store) Channels() []NotificationChannel {
	out, _ := s.FindChannels()
	return out
}

// FindChannels is Channels for whoever has to tell that there are none from that they could not be read.
func (s *Store) FindChannels() ([]NotificationChannel, error) {
	var out []NotificationChannel
	err := s.view(func(tx kv.Tx) error {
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
	return out, err
}

// Channel returns the channel with id.
func (s *Store) Channel(id string) (NotificationChannel, bool) {
	c, err := s.FindChannel(id)
	return c, err == nil
}

// FindChannel is Channel for whoever has to tell a channel that is not there (ErrNotFound) from one that could not
// be read.
func (s *Store) FindChannel(id string) (NotificationChannel, error) {
	var c NotificationChannel
	err := s.view(func(tx kv.Tx) error { return findKey(tx, bucketChannels, []byte(id), &c) })
	return c, err
}

// PutChannel stores a channel, and then its audit entry; ifVersion is the version it was read at, if it
// matters (CheckVersion).
func (s *Store) PutChannel(c NotificationChannel, ifVersion *int64, entry AuditEntry) error {
	if err := s.update(s.putChannel(c, ifVersion)); err != nil {
		return err
	}
	return s.Audit(entry)
}

// KeepChannel is PutChannel for a channel that alerts go to whether or not the database takes it: one it
// refuses is kept in memory (kept.go).
func (s *Store) KeepChannel(c NotificationChannel, ifVersion *int64, entry AuditEntry) error {
	return s.keep(s.putChannel(c, ifVersion), entry)
}

func (s *Store) putChannel(c NotificationChannel, ifVersion *int64) func(kv.Tx) error {
	return func(tx kv.Tx) error {
		var old NotificationChannel
		decodeKey(tx, bucketChannels, []byte(c.ID), &old)
		if err := CheckVersion(ifVersion, old.Version); err != nil {
			return err
		}
		if err := s.unheldVersion(ChannelHold(c.ID)); err != nil {
			return err
		}
		c.Version = old.Version + 1
		b, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return tx.Put(bucketChannels, []byte(c.ID), b)
	}
}

// DeleteChannel removes a channel, and what waits for it, whose rows in the record of notifications then
// say so.
func (s *Store) DeleteChannel(id string, entry AuditEntry) error {
	err := s.update(func(tx kv.Tx) error {
		if err := s.unheld(ChannelHold(id)); err != nil {
			return err
		}
		var gone [][]byte
		var rows []NotificationRecord
		tx.Range(bucketChannelQueue, kv.Range{}, func(k, v []byte) bool {
			var n ChannelNotice
			if json.Unmarshal(v, &n) == nil && n.Channel == id {
				gone = append(gone, append([]byte(nil), k...))
				rows = append(rows, NotificationRecord{ID: n.ID, Alert: n.Group})
			}
			return true
		})
		for _, r := range rows {
			v := tx.Get(bucketNotificationRecords, noticeKey(r.Alert, r.ID))
			if v == nil || json.Unmarshal(v, &r) != nil {
				continue
			}
			r.Result, r.NextAt = NoticeWithdrawn, time.Time{}
			if err := putNotice(tx, r); err != nil {
				return err
			}
		}
		for _, k := range gone {
			if err := tx.Delete(bucketChannelQueue, k); err != nil {
				return err
			}
		}
		if err := tx.Delete(bucketChannelFailed, []byte(id)); err != nil {
			return err
		}
		return tx.Delete(bucketChannels, []byte(id))
	})
	if err != nil {
		return err
	}
	return s.Audit(entry)
}

// QueueNotices stores notices to deliver, with their rows in the record of notifications.
func (s *Store) QueueNotices(q ChannelQueue) error {
	if len(q.Notices) == 0 && len(q.Rows) == 0 && len(q.Reminders) == 0 {
		return nil
	}
	return s.keep(q.put)
}

// Notices lists the notices waiting, the oldest first.
func (s *Store) Notices() []ChannelNotice {
	var out []ChannelNotice
	_ = s.view(func(tx kv.Tx) error {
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

// FinishNotice removes a delivered (or abandoned) notice, or stores it for another try, and writes its
// row in the record of notifications; a try that failed counts among the channel's failures, and one that
// arrived ends them.
func (s *Store) FinishNotice(n ChannelNotice, done bool, row NotificationRecord) error {
	return s.keep(func(tx kv.Tx) error {
		if err := putNotice(tx, row); err != nil {
			return err
		}
		if err := countFailure(tx, n.Channel, row); err != nil {
			return err
		}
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

// ChannelFailure is what a channel failed at since something last arrived by it: how many sends in a row,
// since when, and why the last one did. It outlives the notices, which are given up after a day.
type ChannelFailure struct {
	Tries int       `json:"tries"`
	Since time.Time `json:"since"`
	Error string    `json:"error,omitempty"`
}

func countFailure(tx kv.Tx, channel string, row NotificationRecord) error {
	switch row.Result {
	case NoticeDelivered:
		return tx.Delete(bucketChannelFailed, []byte(channel))
	case NoticeRetrying:
	default:
		return nil
	}
	f := ChannelFailure{Since: row.TriedAt}
	if v := tx.Get(bucketChannelFailed, []byte(channel)); v != nil {
		_ = json.Unmarshal(v, &f)
	}
	f.Tries++
	f.Error = row.Error
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return tx.Put(bucketChannelFailed, []byte(channel), b)
}

// PutTried writes a row of the record of notifications, and counts the try among the failures of whomever key
// names, as FinishNotice does a channel's: a recipient told in their own chat (bridge.Unreached).
func (s *Store) PutTried(key string, row NotificationRecord) error {
	return s.keep(func(tx kv.Tx) error {
		if err := putNotice(tx, row); err != nil {
			return err
		}
		return countFailure(tx, key, row)
	})
}

// ChannelFailures are the failures of the channels that have any, by the channel's id, and of the keys of PutTried.
func (s *Store) ChannelFailures() map[string]ChannelFailure {
	out := map[string]ChannelFailure{}
	_ = s.view(func(tx kv.Tx) error {
		tx.Range(bucketChannelFailed, kv.Range{}, func(k, v []byte) bool {
			var f ChannelFailure
			if json.Unmarshal(v, &f) == nil {
				out[string(k)] = f
			}
			return true
		})
		return nil
	})
	return out
}

// ClearChannelFailure forgets a channel's failures: a test arrived, or it sends elsewhere now.
func (s *Store) ClearChannelFailure(channel string) error {
	return s.update(func(tx kv.Tx) error { return tx.Delete(bucketChannelFailed, []byte(channel)) })
}

// Reminders is where the reminders of a firing group stand: when its channels were last told of it (its
// firing, a change or a reminder), how many reminders they had since the last that was not one, and
// whether someone holds the alert, so that none is sent.
type Reminders struct {
	Last time.Time
	Sent int
	Held bool
}

// Reminded reads where a group's reminders stand. Older versions kept only the time.
func (s *Store) Reminded(group string) Reminders {
	var r Reminders
	_ = s.view(func(tx kv.Tx) error {
		f := strings.Fields(string(tx.Get(bucketChannelMarked, []byte(group))))
		if len(f) > 0 {
			r.Last, _ = time.Parse(time.RFC3339Nano, f[0])
		}
		if len(f) > 1 {
			r.Sent, _ = strconv.Atoi(f[1])
		}
		r.Held = len(f) > 2 && f[2] == "held"
		return nil
	})
	return r
}

// SetReminded records where a group's reminders stand; a zero Last forgets them.
func (s *Store) SetReminded(group string, r Reminders) error {
	return s.keep(func(tx kv.Tx) error { return putReminders(tx, group, r) })
}

func putReminders(tx kv.Tx, group string, r Reminders) error {
	if r.Last.IsZero() {
		return tx.Delete(bucketChannelMarked, []byte(group))
	}
	v := r.Last.UTC().Format(time.RFC3339Nano)
	if r.Sent > 0 || r.Held {
		v += " " + strconv.Itoa(r.Sent)
	}
	if r.Held {
		v += " held"
	}
	return tx.Put(bucketChannelMarked, []byte(group), []byte(v))
}
