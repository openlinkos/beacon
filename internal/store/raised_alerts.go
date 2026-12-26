package store

import (
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// bucketRaisedAlerts holds the alerts people and agents raised through the API and MCP (raise.go in
// package bridge), by fingerprint, until they end. Each is said once and stands for as long as it was given,
// which the router alone would forget at a restart.
var bucketRaisedAlerts = []byte("raised-alerts")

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

// ChangeRaisedAlerts keeps the alerts of add, forgets those with the fingerprints of drop and those that
// ended before now, and writes audits with them: what is raised is on the operation log, or is not raised.
func (s *Store) ChangeRaisedAlerts(add []RaisedAlert, drop []string, now time.Time, audits ...AuditEntry) error {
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
		}
		return s.appendRecords(raw, audits)
	})
}
