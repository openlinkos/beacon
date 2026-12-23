package store

import (
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Beacon's own email (package mail): the messages waiting for the mail server, each sealed with the
// master key by the mailer, kept until delivered or given up so that a restart loses none; and how the
// mailer last fared, for System settings › Email.

var (
	bucketMailQueue = []byte("mail-queue")
	bucketMailState = []byte("mail-state")
)

// ErrMailQueueFull means the queue holds as many messages as it may.
var ErrMailQueueFull = errors.New("too many messages are waiting for the mail server")

// QueuedMail is a message waiting for the mail server. Sealed is the message, recipient and all, sealed
// by the mailer; Kind says what it is (invitation, reset, verify, notice:…) for the log.
type QueuedMail struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Sealed   []byte    `json:"sealed"`
	Created  time.Time `json:"created"`
	NextAt   time.Time `json:"next_at"`
	Attempts int       `json:"attempts,omitempty"`
	LastErr  string    `json:"last_error,omitempty"`
	// Until is when the message is of no more use, such as a code that expires then: it is dropped
	// undelivered after. None: tried for a day.
	Until time.Time `json:"until,omitzero"`
}

// MailState is how the mailer last fared: when a message last went, and the last failure, without
// anything the server answered.
type MailState struct {
	LastSent    time.Time `json:"last_sent,omitzero"`
	LastError   string    `json:"last_error,omitempty"`
	LastErrorAt time.Time `json:"last_error_at,omitzero"`
}

var mailStateKey = []byte("state")

// QueueMail stores a message to send, unless max messages wait already (ErrMailQueueFull).
func (s *Store) QueueMail(m QueuedMail, maxQueued int) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx kv.Tx) error {
		if maxQueued > 0 && tx.Count(bucketMailQueue) >= maxQueued {
			return ErrMailQueueFull
		}
		return tx.Put(bucketMailQueue, []byte(m.ID), b)
	})
}

// QueuedMail lists the messages waiting, the oldest first.
func (s *Store) QueuedMail() []QueuedMail {
	var out []QueuedMail
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketMailQueue, kv.Range{}, func(_, v []byte) bool {
			var m QueuedMail
			if json.Unmarshal(v, &m) == nil {
				out = append(out, m)
			}
			return true
		})
		return nil
	})
	slices.SortFunc(out, func(a, b QueuedMail) int { return a.Created.Compare(b.Created) })
	return out
}

// FinishMail removes a delivered (or abandoned) message, or stores it for another try.
func (s *Store) FinishMail(m QueuedMail, done bool) error {
	return s.db.Update(func(tx kv.Tx) error {
		if done {
			return tx.Delete(bucketMailQueue, []byte(m.ID))
		}
		if tx.Get(bucketMailQueue, []byte(m.ID)) == nil {
			return nil // removed meanwhile
		}
		b, err := json.Marshal(m)
		if err != nil {
			return err
		}
		return tx.Put(bucketMailQueue, []byte(m.ID), b)
	})
}

// MailState is how the mailer last fared.
func (s *Store) MailState() MailState {
	var st MailState
	_ = s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketMailState, mailStateKey); v != nil {
			_ = json.Unmarshal(v, &st)
		}
		return nil
	})
	return st
}

// UpdateMailState changes how the mailer last fared.
func (s *Store) UpdateMailState(change func(*MailState)) error {
	return s.db.Update(func(tx kv.Tx) error {
		var st MailState
		if v := tx.Get(bucketMailState, mailStateKey); v != nil {
			_ = json.Unmarshal(v, &st)
		}
		change(&st)
		b, err := json.Marshal(st)
		if err != nil {
			return err
		}
		return tx.Put(bucketMailState, mailStateKey, b)
	})
}
