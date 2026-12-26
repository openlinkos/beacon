package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// bucketRaisedAlerts holds the alerts people and agents raised through the API and MCP (raise.go in
// package bridge), by fingerprint, until they end. Each is said once and stands for as long as it was given,
// which the router alone would forget at a restart.
var bucketRaisedAlerts = []byte("raised-alerts")

// bucketRaisedTimes holds when each sender raised its alerts within the last hour, a JSON list by sender.
var bucketRaisedTimes = []byte("raised-times")

// RaisedAlert is an alert that Sender raised at Raised and that stands until Until.
type RaisedAlert struct {
	Fingerprint string            `json:"fingerprint"` // the router's, sender included
	Sender      string            `json:"sender"`
	Labels      map[string]string `json:"labels"` // without the sender
	Annotations map[string]string `json:"annotations,omitempty"`
	Raised      time.Time         `json:"raised"`
	Until       time.Time         `json:"until"`
}

// RaisedAlerts are the alerts raised that stand at now, the oldest first.
func (s *Store) RaisedAlerts(now time.Time) []RaisedAlert {
	var out []RaisedAlert
	_ = s.view(func(tx kv.Tx) error {
		tx.Range(bucketRaisedAlerts, kv.Range{}, func(_, v []byte) bool {
			var a RaisedAlert
			if json.Unmarshal(v, &a) == nil && now.Before(a.Until) {
				out = append(out, a)
			}
			return true
		})
		return nil
	})
	slices.SortStableFunc(out, func(a, b RaisedAlert) int { return a.Raised.Compare(b.Raised) })
	return out
}

// RaisedSince is how many alerts sender raised after since, at most an hour ago.
func (s *Store) RaisedSince(sender string, since time.Time) (n int) {
	_ = s.view(func(tx kv.Tx) error {
		n = len(raisedTimes(tx, sender, since))
		return nil
	})
	return n
}

func raisedTimes(tx kv.Tx, sender string, since time.Time) []time.Time {
	var times []time.Time
	_ = json.Unmarshal(tx.Get(bucketRaisedTimes, []byte(sender)), &times)
	return slices.DeleteFunc(times, func(t time.Time) bool { return !t.After(since) })
}

// ErrRaisedOften means a sender raised as many alerts within the hour as it may.
var ErrRaisedOften = errors.New("the sender raised as many alerts within the hour as it may")

// ChangeRaisedAlerts keeps the alerts of add, forgets those with the fingerprints of drop and those that
// ended before now, and writes audits with them: what is raised is on the operation log, or is not raised.
// With an hourly limit the alerts are new, not said anew: RaisedSince counts them, and once their sender has
// raised as many within the hour nothing is changed (ErrRaisedOften), however many are raised at once.
func (s *Store) ChangeRaisedAlerts(add []RaisedAlert, hourly int, drop []string, now time.Time, audits ...AuditEntry) error {
	return s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		var ended [][]byte
		tx.Range(bucketRaisedAlerts, kv.Range{}, func(k, v []byte) bool {
			var a RaisedAlert
			if json.Unmarshal(v, &a) != nil || !now.Before(a.Until) {
				ended = append(ended, slices.Clone(k))
			}
			return true
		})
		for _, fp := range drop {
			ended = append(ended, []byte(fp))
		}
		for _, k := range ended {
			if err := tx.Delete(bucketRaisedAlerts, k); err != nil {
				return err
			}
		}
		for _, a := range add {
			b, err := json.Marshal(a)
			if err != nil {
				return err
			}
			if err := tx.Put(bucketRaisedAlerts, []byte(a.Fingerprint), b); err != nil {
				return err
			}
			if hourly <= 0 {
				continue
			}
			times := raisedTimes(tx, a.Sender, now.Add(-time.Hour))
			if len(times) >= hourly {
				return ErrRaisedOften
			}
			if b, err = json.Marshal(append(times, now)); err != nil {
				return err
			}
			if err := tx.Put(bucketRaisedTimes, []byte(a.Sender), b); err != nil {
				return err
			}
		}
		return s.appendRecords(raw, audits)
	})
}
