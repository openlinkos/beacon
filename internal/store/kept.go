package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// Alerts go to people whether or not the database can be written. What a full disk refuses of an alert
// and of the notices about it is kept in memory: whoever reads them reads the memory first, so that
// nobody is told twice, and the next write that succeeds, of whichever of them, takes it along. A
// restart loses it: the rule engine sends the alert again then, and people are told of it once more.

// maxKept is how much is kept in memory, in bytes; what does not fit is refused.
const maxKept = 64 << 20

type keptChanges struct {
	changes kv.Changes
	err     error        // why the database refused them
	entries []AuditEntry // the audit entries of what is kept, written once it is saved
}

// errGuard marks a refusal of the write guard: another instance leads, and its records are the ones
// that count.
type errGuard struct{ error }

func (e errGuard) Unwrap() error { return e.error }

func guardErrors(fn func(context.Context, *sql.Tx) error) func(context.Context, *sql.Tx) error {
	if fn == nil {
		return nil
	}
	return func(ctx context.Context, tx *sql.Tx) error {
		if err := fn(ctx, tx); err != nil {
			return errGuard{err}
		}
		return nil
	}
}

// view reads the database with what is kept in memory over it.
func (s *Store) view(fn func(tx kv.Tx) error) error {
	return s.db.View(func(tx kv.Tx) error {
		if k := s.kept.Load(); k != nil {
			tx = k.changes.Over(tx)
		}
		return fn(tx)
	})
}

// update writes what is kept in memory and then what fn does, or neither.
func (s *Store) update(fn func(tx kv.Tx) error) error {
	return s.updateBoth(func(tx kv.Tx, _ *sql.Tx) error { return fn(tx) })
}

// updateBoth is update for a change that is written with its audit entry.
func (s *Store) updateBoth(fn func(tx kv.Tx, raw *sql.Tx) error) error {
	s.keptMu.Lock()
	defer s.keptMu.Unlock()
	return s.writeKept(fn)
}

func (s *Store) writeKept(fn func(tx kv.Tx, raw *sql.Tx) error) error {
	k := s.kept.Load()
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if k != nil {
			if err := k.changes.Write(tx); err != nil {
				return err
			}
			for _, e := range k.entries {
				if err := s.AppendAuditTx(raw, events.Event{Time: e.Time, Actor: e.Actor, Via: e.Via, Action: e.Action, Object: e.Target, Detail: e.Detail, Context: contextOf(e)}); err != nil {
					return err
				}
			}
		}
		return fn(tx, raw)
	})
	if err == nil && k != nil {
		s.kept.Store(nil)
	}
	return err
}

// keep is update for what must hold even when the database refuses it: then fn's changes are kept in
// memory. An error means that they are not, and that nothing changed. The audit entries are written after
// the changes: at once, or when what is kept is saved.
func (s *Store) keep(fn func(tx kv.Tx) error, entries ...AuditEntry) error {
	s.keptMu.Lock()
	defer s.keptMu.Unlock()
	refused := s.writeKept(func(tx kv.Tx, _ *sql.Tx) error { return fn(tx) })
	if refused == nil {
		for _, e := range entries {
			_ = s.Audit(e)
		}
		return nil
	}
	if errors.As(refused, new(errGuard)) {
		return refused
	}
	changes := kv.Changes{}
	if k := s.kept.Load(); k != nil {
		changes, entries = k.changes.Clone(), append(slices.Clone(k.entries), entries...)
	}
	if err := s.db.View(func(tx kv.Tx) error { return fn(changes.Over(tx)) }); err != nil {
		return refused
	}
	if changes.Size() > maxKept {
		return refused
	}
	s.kept.Store(&keptChanges{changes: changes, err: refused, entries: entries})
	return nil
}

// SaveKept writes what is kept in memory. Its error is why the database still refuses it.
func (s *Store) SaveKept() error {
	if s.kept.Load() == nil {
		return nil
	}
	return s.update(func(kv.Tx) error { return nil })
}

// Unsaved is why something is kept in memory only, or nil when nothing is.
func (s *Store) Unsaved() error {
	if k := s.kept.Load(); k != nil {
		return k.err
	}
	return nil
}

// ForgetKept drops what is kept in memory: another instance may have led since, and what it wrote counts.
func (s *Store) ForgetKept() {
	s.keptMu.Lock()
	defer s.keptMu.Unlock()
	s.kept.Store(nil)
}

// ChannelQueue is what the notification channels are to be told, and the rows and reminders that say so.
type ChannelQueue struct {
	Notices   []ChannelNotice
	Rows      []NotificationRecord
	Reminders map[string]Reminders // by alert; a zero Last forgets them
}

func (q ChannelQueue) put(tx kv.Tx) error {
	for _, r := range q.Rows {
		if err := putNotice(tx, r); err != nil {
			return err
		}
	}
	for _, n := range q.Notices {
		b, err := json.Marshal(n)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketChannelQueue, []byte(n.ID), b); err != nil {
			return err
		}
	}
	for group, r := range q.Reminders {
		if err := putReminders(tx, group, r); err != nil {
			return err
		}
	}
	return nil
}

// KeepGroup saves an alert group with its current or preceding outcome and with what its channels are to
// be told of it, all of it or nothing: in the database, or in memory while that refuses it. The alerts
// that fire in it wait no longer to be told (WaitingAlert).
func (s *Store) KeepGroup(g Group, outcome *IncidentOutcome, qs ...ChannelQueue) error {
	return s.keep(func(tx kv.Tx) error {
		if err := s.putGroupWithOutcome(tx, g, outcome); err != nil {
			return err
		}
		if err := toldOf(tx, g); err != nil {
			return err
		}
		for _, q := range qs {
			if err := q.put(tx); err != nil {
				return err
			}
		}
		return nil
	})
}
