package store

import (
	"encoding/json"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// A machine's connectivity is the last check of its SSH (or of a Telnet device's answer), by Beacon on
// its schedule or by someone's Check SSH: how it ended and when, for the enrolment it was made on, so
// that a machine added again starts unchecked. It holds nothing secret.

var bucketMachineConnectivity = []byte("machine_connectivity")

// MachineConnectivity is a machine's last check: its status (sshgate's SSHCheckStatus), when, and the
// enrolment (Machine.Registration) it was made on.
type MachineConnectivity struct {
	Status       string    `json:"status"`
	CheckedAt    time.Time `json:"checked_at"`
	Registration string    `json:"registration"`
}

// SetMachineConnectivity keeps c as machine's last check, while the machine is enrolled as it was when
// the check began, and returns the check it replaces (none: the zero value).
func (s *Store) SetMachineConnectivity(machine string, c MachineConnectivity) (MachineConnectivity, error) {
	var was MachineConnectivity
	b, err := json.Marshal(c)
	if err != nil {
		return was, err
	}
	err = s.db.Update(func(tx kv.Tx) error {
		m, err := machineIn(tx, machine)
		if err != nil || m.Registration() != c.Registration {
			return nil //nolint:nilerr // gone, or added again since: the check is of a machine no longer there
		}
		if v := tx.Get(bucketMachineConnectivity, []byte(machine)); v != nil && json.Unmarshal(v, &was) == nil && was.Registration != c.Registration {
			was = MachineConnectivity{}
		}
		return tx.Put(bucketMachineConnectivity, []byte(machine), b)
	})
	return was, err
}

// MachineConnectivity returns each machine's last check, by name, for the enrolments that stand.
func (s *Store) MachineConnectivity() map[string]MachineConnectivity {
	out := map[string]MachineConnectivity{}
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketMachineConnectivity, kv.Range{}, func(k, v []byte) bool {
			var c MachineConnectivity
			if json.Unmarshal(v, &c) == nil {
				if m, err := machineIn(tx, string(k)); err == nil && m.Registration() == c.Registration {
					out[string(k)] = c
				}
			}
			return true
		})
		return nil
	})
	return out
}
