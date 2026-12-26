package store

import (
	"fmt"

	"github.com/openlinkos/beacon/internal/kv"
)

// While what a person filled in is on its way to a machine or a database (package api, inputs.go), where that is
// does not change: the person was shown it, and the value goes there or nowhere. What has a version is held to it
// by the call itself; a login given to a machine or a database is not, so the machine or the database is held.

// MachineHold is what Hold takes for the machine called name; a database is held by its DatabaseTarget.
func MachineHold(name string) string { return "machine:" + name }

// Hold keeps the address, the route and the host key of what targets name as they are until release: a change of
// them is refused with ErrConflict. A change that was being written is done when Hold returns, so that what is read
// from then on stays. It holds within this process, the one that writes.
func (s *Store) Hold(targets ...string) (release func(), err error) {
	s.holdMu.Lock()
	if s.holds == nil {
		s.holds = map[string]int{}
	}
	for _, t := range targets {
		s.holds[t]++
	}
	s.holdMu.Unlock()
	release = func() {
		s.holdMu.Lock()
		defer s.holdMu.Unlock()
		for _, t := range targets {
			if s.holds[t]--; s.holds[t] <= 0 {
				delete(s.holds, t)
			}
		}
	}
	if err := s.db.Update(func(kv.Tx) error { return nil }); err != nil { // after whoever writes now
		release()
		return nil, err
	}
	return release, nil
}

// unheld is nil unless target is held; asked in the transaction that would change it.
func (s *Store) unheld(target string) error {
	s.holdMu.Lock()
	defer s.holdMu.Unlock()
	if s.holds[target] > 0 {
		return fmt.Errorf("%w: a person is giving it a login now; try again in a moment", ErrConflict)
	}
	return nil
}
