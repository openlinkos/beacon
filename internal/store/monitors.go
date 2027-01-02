package store

import (
	"github.com/openlinkos/beacon/internal/kv"
)

// What Beacon judged of each monitor (package monitor keeps its shape): its state, its locations'
// latest results, its recent checks and events and its uptime counters, by monitor id, so that a
// restart or a new leader carries on where the last one stopped.
var bucketMonitorState = []byte("monitor-state")

// MonitorStates reads every monitor's stored state, by id.
func (s *Store) MonitorStates() (map[string][]byte, error) {
	out := map[string][]byte{}
	err := s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketMonitorState, kv.Range{}, func(k, v []byte) bool {
			out[string(k)] = append([]byte(nil), v...)
			return true
		})
		return nil
	})
	return out, err
}

// PutMonitorStates stores monitors' states in one transaction; a nil value removes one.
func (s *Store) PutMonitorStates(states map[string][]byte) error {
	if len(states) == 0 {
		return nil
	}
	return s.db.Update(func(tx kv.Tx) error {
		for id, v := range states {
			var err error
			if v == nil {
				err = tx.Delete(bucketMonitorState, []byte(id))
			} else {
				err = tx.Put(bucketMonitorState, []byte(id), v)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// keyWatch is what package watch keeps: what each probe location last sent, and the alerts it raised.
var keyWatch = []byte("watch")

// WatchState reads the state of package watch, nil when there is none yet.
func (s *Store) WatchState() ([]byte, error) {
	var out []byte
	err := s.db.View(func(tx kv.Tx) error {
		out = append(out, tx.Get(bucketMeta, keyWatch)...)
		return nil
	})
	return out, err
}

// PutWatchState stores the state of package watch.
func (s *Store) PutWatchState(b []byte) error {
	return s.db.Update(func(tx kv.Tx) error { return tx.Put(bucketMeta, keyWatch, b) })
}

var keyRules = []byte("rules")

// RuleStates reads the state of the alert rules' evaluation (package rules), nil when there is none yet.
func (s *Store) RuleStates() ([]byte, error) {
	var out []byte
	err := s.db.View(func(tx kv.Tx) error {
		out = append(out, tx.Get(bucketMeta, keyRules)...)
		return nil
	})
	return out, err
}

// PutRuleStates stores the state of the alert rules' evaluation.
func (s *Store) PutRuleStates(b []byte) error {
	return s.db.Update(func(tx kv.Tx) error { return tx.Put(bucketMeta, keyRules, b) })
}
