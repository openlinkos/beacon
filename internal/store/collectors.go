package store

import (
	"encoding/json"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// A machine's collector is the beacon-probe Beacon installed on it over the bastion: which binary, with
// which token, when and by whom, and the installation or removal that runs now. It is kept for the enrolment
// it was installed on, so that a machine added again has none. It holds nothing secret: the token is named,
// never kept.
var bucketMachineCollectors = []byte("machine_collectors")

// What runs on a machine's collector now.
const (
	CollectorInstalling = "install"
	CollectorRemoving   = "remove"
)

// MachineCollector is a machine's collector. Installed is zero until an installation has succeeded; Pending
// is the installation or removal that runs now, of the job Job, since Since.
type MachineCollector struct {
	Registration string    `json:"registration"`
	Token        string    `json:"token,omitempty"` // the name of its host token
	Version      string    `json:"version,omitempty"`
	SHA256       string    `json:"sha256,omitempty"` // of the binary installed
	Arch         string    `json:"arch,omitempty"`
	Account      string    `json:"account,omitempty"` // the machine's account it was installed as
	Installed    time.Time `json:"installed,omitzero"`
	By           string    `json:"by,omitempty"`
	Pending      string    `json:"pending,omitempty"`
	Job          string    `json:"job,omitempty"`
	Since        time.Time `json:"since,omitzero"`
}

// Has reports whether a collector is installed.
func (c MachineCollector) Has() bool { return !c.Installed.IsZero() }

// MachineCollectors returns each machine's collector, by name, for the enrolments that stand.
func (s *Store) MachineCollectors() map[string]MachineCollector {
	out := map[string]MachineCollector{}
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketMachineCollectors, kv.Range{}, func(k, v []byte) bool {
			var c MachineCollector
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

// MachineCollector returns the collector of the machine called name, and whether it has a record of one.
func (s *Store) MachineCollector(name string) (MachineCollector, bool) {
	c, ok := s.MachineCollectors()[name]
	return c, ok
}

// UpdateMachineCollector changes the record of a machine's collector with change, which is given the record as
// it stands (the zero one when there is none, or when it is of an earlier enrolment) and reports whether to
// keep it: false removes the record. It returns the machine's error when the machine is not there.
func (s *Store) UpdateMachineCollector(name string, change func(c *MachineCollector) (keep bool)) error {
	return s.db.Update(func(tx kv.Tx) error {
		m, err := machineIn(tx, name)
		if err != nil {
			return err
		}
		var c MachineCollector
		if v := tx.Get(bucketMachineCollectors, []byte(name)); v != nil {
			_ = json.Unmarshal(v, &c)
		}
		if c.Registration != m.Registration() {
			c = MachineCollector{}
		}
		if !change(&c) {
			return tx.Delete(bucketMachineCollectors, []byte(name))
		}
		c.Registration = m.Registration()
		b, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return tx.Put(bucketMachineCollectors, []byte(name), b)
	})
}

// TokenNamed returns the token called name.
func (s *Store) TokenNamed(name string) (Token, bool) {
	for _, t := range s.Tokens() {
		if t.Name == name {
			return t, true
		}
	}
	return Token{}, false
}
