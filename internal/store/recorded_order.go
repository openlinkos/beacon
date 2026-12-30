package store

import (
	"encoding/binary"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// The order things were recorded in, for a reader that comes back for what it has not seen: an agent's
// activity callback, or whoever reads a list with after. A record of the events logs has its sequence number;
// what a record says began can lie long before it was written, so a place in time is not enough. Sessions are
// rows, so the order they were recorded in is kept beside them.

// bucketSessionOrder has the ids of the sessions under the number each was recorded with, the newest
// maxSessionOrder of them.
var bucketSessionOrder = []byte("session_order")

const maxSessionOrder = 100000

func orderKey(n uint64) []byte { return binary.BigEndian.AppendUint64(nil, n) }

// inSessionOrder numbers the session id, recorded now. The first one numbered since an older version ran
// is preceded by the sessions of the week before it.
func inSessionOrder(tx kv.Tx, id string, started time.Time) error {
	number := func(id string) error {
		n, err := tx.NextSequence(bucketSessionOrder)
		if err != nil {
			return err
		}
		if n > maxSessionOrder {
			if err := tx.Delete(bucketSessionOrder, orderKey(n-maxSessionOrder)); err != nil {
				return err
			}
		}
		return tx.Put(bucketSessionOrder, orderKey(n), []byte(id))
	}
	if tx.Sequence(bucketSessionOrder) == 0 {
		var before []string
		tx.Range(bucketSessions, kv.Range{Start: []byte(started.Add(-7 * 24 * time.Hour).UTC().Format(sessionStamp))}, func(k, _ []byte) bool {
			before = append(before, string(k))
			return true
		})
		for _, id := range before {
			if err := number(id); err != nil {
				return err
			}
		}
	}
	return number(id)
}

// SessionsRecorded are the sessions recorded after the number after and up to max for which keep returns
// true, in that order, at most limit, with the number of each. looked is how far it read: max, or the last
// one's when there may be more.
func (s *Store) SessionsRecorded(after, max uint64, limit int, keep func(SessionRecord) bool) (out []SessionRecord, order []uint64, looked uint64) {
	looked = max
	err := s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketSessionOrder, kv.Range{Start: orderKey(after + 1)}, func(k, id []byte) bool {
			n := binary.BigEndian.Uint64(k)
			if n > max {
				return false
			}
			var r SessionRecord
			if decodeKey(tx, bucketSessions, id, &r) && keep(r) {
				out, order = append(out, r), append(order, n)
				if len(out) >= limit {
					looked = n
					return false
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		return nil, nil, after
	}
	return out, order, looked
}

// Place is a place in the order things were recorded in: how far a reader has read each log.
type Place struct {
	Commands, Transfers, Audit, SignIns, Sessions uint64
}

// Behind reports whether p has nothing after q in any log.
func (p Place) Behind(q Place) bool {
	return p.Commands <= q.Commands && p.Transfers <= q.Transfers && p.Audit <= q.Audit && p.SignIns <= q.SignIns && p.Sessions <= q.Sessions
}

// Recorded is the place after everything recorded so far.
func (s *Store) Recorded() (Place, error) {
	var p Place
	for _, l := range []struct {
		log *events.Log
		at  *uint64
	}{{s.cmds, &p.Commands}, {s.moves, &p.Transfers}, {s.audit, &p.Audit}, {s.signIns, &p.SignIns}} {
		head, err := l.log.Head()
		if err != nil {
			return Place{}, err
		}
		*l.at = head
	}
	var err error
	p.Sessions, err = s.SessionHead()
	return p, err
}

// RecordedBefore is the place before everything that began, or was done, at from or later. What began
// before and ended later is after it too, once something that began later was recorded before it, or when
// from is now.
func (s *Store) RecordedBefore(from time.Time) (Place, error) {
	var p Place
	for _, l := range []struct {
		log *events.Log
		at  *uint64
	}{{s.cmds, &p.Commands}, {s.moves, &p.Transfers}, {s.audit, &p.Audit}, {s.signIns, &p.SignIns}} {
		at, err := l.log.Before(from)
		if err != nil {
			return Place{}, err
		}
		*l.at = at
	}
	var err error
	p.Sessions, err = s.SessionBefore(from)
	return p, err
}

// AuditHead is the sequence number of the operation log's last entry; CommandHead, TransferHead, SignInHead
// and SessionHead are those of the last command record, file transfer, sign-in and session. AuditBefore and
// the others are the numbers before everything of from or later, as RecordedBefore says.
func (s *Store) AuditHead() (uint64, error)    { return s.audit.Head() }
func (s *Store) CommandHead() (uint64, error)  { return s.cmds.Head() }
func (s *Store) TransferHead() (uint64, error) { return s.moves.Head() }
func (s *Store) SignInHead() (uint64, error)   { return s.signIns.Head() }

func (s *Store) SessionHead() (n uint64, err error) {
	err = s.db.View(func(tx kv.Tx) error {
		n = tx.Sequence(bucketSessionOrder)
		return nil
	})
	return n, err
}

func (s *Store) AuditBefore(from time.Time) (uint64, error)    { return s.audit.Before(from) }
func (s *Store) CommandBefore(from time.Time) (uint64, error)  { return s.cmds.Before(from) }
func (s *Store) TransferBefore(from time.Time) (uint64, error) { return s.moves.Before(from) }
func (s *Store) SignInBefore(from time.Time) (uint64, error)   { return s.signIns.Before(from) }

func (s *Store) SessionBefore(from time.Time) (n uint64, err error) {
	err = s.db.View(func(tx kv.Tx) error {
		n = tx.Sequence(bucketSessionOrder)
		tx.Range(bucketSessionOrder, kv.Range{Reverse: true}, func(k, id []byte) bool {
			var r SessionRecord
			if decodeKey(tx, bucketSessions, id, &r) {
				if r.Started.Before(from.Add(-time.Minute)) { // they are recorded nearly in the order they start
					return false
				}
				if !r.Started.Before(from) {
					n = binary.BigEndian.Uint64(k) - 1
				}
			}
			return true
		})
		return nil
	})
	return n, err
}
