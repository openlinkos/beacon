package store

import (
	"encoding/json"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// bucketWaitingAlerts holds the alerts of alerts:send tokens that people were not told of yet, by
// fingerprint. Such a sender posts an alert once: a restart, or another leader, takes it up from here. The
// rule engine and Beacon's monitors send theirs again and are not kept.
var bucketWaitingAlerts = []byte("waiting-alerts")

// WaitingAlert is an alert that was accepted at Since and that people were not told of yet.
type WaitingAlert struct {
	Fingerprint  string            `json:"fingerprint"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations,omitempty"`
	StartsAt     time.Time         `json:"starts_at"`
	EndsAt       time.Time         `json:"ends_at"`
	GeneratorURL string            `json:"generator_url,omitempty"`
	Since        time.Time         `json:"since"`
}

// WaitingAlerts are the alerts that people were not told of yet.
func (s *Store) WaitingAlerts() []WaitingAlert {
	var out []WaitingAlert
	_ = s.view(func(tx kv.Tx) error {
		tx.Range(bucketWaitingAlerts, kv.Range{}, func(_, v []byte) bool {
			var a WaitingAlert
			if json.Unmarshal(v, &a) == nil {
				out = append(out, a)
			}
			return true
		})
		return nil
	})
	return out
}

// KeepWaiting keeps the alerts of add and forgets those with the fingerprints of drop, in memory while the
// database refuses it. An error means that nothing was kept.
func (s *Store) KeepWaiting(add []WaitingAlert, drop []string) error {
	if len(add) == 0 && !s.anyWaiting(drop) {
		return nil
	}
	return s.keep(func(tx kv.Tx) error {
		for _, a := range add {
			b, err := json.Marshal(a)
			if err != nil {
				return err
			}
			if err := tx.Put(bucketWaitingAlerts, []byte(a.Fingerprint), b); err != nil {
				return err
			}
		}
		for _, fp := range drop {
			if err := tx.Delete(bucketWaitingAlerts, []byte(fp)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) anyWaiting(fps []string) bool {
	found := false
	_ = s.view(func(tx kv.Tx) error {
		for _, fp := range fps {
			found = found || tx.Get(bucketWaitingAlerts, []byte(fp)) != nil
		}
		return nil
	})
	return found
}

// toldOf forgets the alerts of a group as waiting: the group has them from here on.
func toldOf(tx kv.Tx, g Group) error {
	if !g.Firing() {
		return nil
	}
	for _, a := range g.Alerts {
		if a.Status != "firing" || a.Labels["sender"] == "" || tx.Get(bucketWaitingAlerts, []byte(a.Fingerprint)) == nil {
			continue
		}
		if err := tx.Delete(bucketWaitingAlerts, []byte(a.Fingerprint)); err != nil {
			return err
		}
	}
	return nil
}
