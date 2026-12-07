package store

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// A machine's connectivity is the checks of its SSH (or of a Telnet device's answer), by Beacon on its
// schedule or by someone's Check SSH, account by account: for each account, its checks in runs of the
// same outcome, so that its last outcome and when its state changed are both kept, bounded by count and
// age. They are kept for the enrolment they were made on, so that a machine added again starts
// unchecked. They hold nothing secret.

var bucketMachineConnectivity = []byte("machine_connectivity")

// How much of an account's history is kept: at most ConnectivityRuns runs, and none that ended more than
// ConnectivityKeep ago but its last.
const (
	ConnectivityRuns = 50
	ConnectivityKeep = 30 * 24 * time.Hour
)

// ConnectivityRun is checks of one account in a row with the same outcome: its status (sshgate's
// SSHCheckStatus), the first check's time and the last's, and how many there were.
type ConnectivityRun struct {
	Status string    `json:"status"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	Checks int       `json:"checks"`
}

// MachineConnectivity is a machine's checks: each account's runs, oldest first, for the enrolment
// (Machine.Registration) they were made on. Status and CheckedAt are a check kept before checks were kept
// account by account, which did not say of which account; the first check kept by account replaces it.
type MachineConnectivity struct {
	Status       string                       `json:"status,omitempty"`
	CheckedAt    time.Time                    `json:"checked_at,omitzero"`
	Registration string                       `json:"registration"`
	Accounts     map[string][]ConnectivityRun `json:"accounts,omitempty"`
}

// Last is account's last outcome: the last of its runs, and false when it was never checked.
func (c MachineConnectivity) Last(account string) (ConnectivityRun, bool) {
	runs := c.Accounts[account]
	if len(runs) == 0 {
		return ConnectivityRun{}, false
	}
	return runs[len(runs)-1], true
}

// SetMachineConnectivity keeps a check of machine as account, ended at at with status, while the machine
// is enrolled as registration (as it was when the check began), and returns the account's outcome before
// it (false: never checked). Runs that ended more than ConnectivityKeep ago, all but the last
// ConnectivityRuns of an account, and the accounts the machine no longer has, go.
func (s *Store) SetMachineConnectivity(machine, registration, account, status string, at time.Time) (ConnectivityRun, bool, error) {
	var was ConnectivityRun
	checked := false
	err := s.db.Update(func(tx kv.Tx) error {
		m, err := machineIn(tx, machine)
		if err != nil || m.Registration() != registration {
			return nil //nolint:nilerr // gone, or added again since: the check is of a machine no longer there
		}
		var c MachineConnectivity
		if v := tx.Get(bucketMachineConnectivity, []byte(machine)); v != nil {
			_ = json.Unmarshal(v, &c)
		}
		if c.Registration != registration {
			c = MachineConnectivity{}
		}
		was, checked = c.Last(account)
		c.Registration, c.Status, c.CheckedAt = registration, "", time.Time{}
		if c.Accounts == nil {
			c.Accounts = map[string][]ConnectivityRun{}
		}
		runs := c.Accounts[account]
		if n := len(runs); n > 0 && runs[n-1].Status == status {
			runs[n-1].To = at
			runs[n-1].Checks++
		} else {
			runs = append(runs, ConnectivityRun{Status: status, From: at, To: at, Checks: 1})
		}
		c.Accounts[account] = runs
		for a, runs := range c.Accounts {
			if !m.HasAccount(a) || len(runs) == 0 {
				delete(c.Accounts, a)
				continue
			}
			latest := runs[len(runs)-1]
			runs = slices.DeleteFunc(slices.Clone(runs[:len(runs)-1]), func(r ConnectivityRun) bool { return at.Sub(r.To) > ConnectivityKeep })
			runs = append(runs, latest)
			c.Accounts[a] = runs[max(0, len(runs)-ConnectivityRuns):]
		}
		b, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return tx.Put(bucketMachineConnectivity, []byte(machine), b)
	})
	return was, checked, err
}

// MachineConnectivity returns each machine's checks, by name, for the enrolments that stand.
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
