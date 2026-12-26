package store

import (
	"fmt"

	"github.com/openlinkos/beacon/internal/kv"
)

// While what a person filled in is on its way (package api, inputs.go), what the call changes stays as the person was
// shown it: the value goes there or nowhere. A call that takes a version is held to it in its own transaction, and
// only what a version does not tell is held for it: what is removed and added again under the same name counts its
// versions from the start. What has none for the call, such as a login given to a machine or a database, is held whole.

// MachineHold is what Hold takes for the machine called name; a database is held by its DatabaseTarget, a cluster by
// its ClusterTarget.
func MachineHold(name string) string { return "machine:" + name }

// ChannelHold is what Hold takes for the notification channel id.
func ChannelHold(id string) string { return "channel:" + id }

// AgentHold is what Hold takes for the agent called name, with its activity callback.
func AgentHold(name string) string { return "agent:" + name }

// Versioned has Hold keep target from being removed, replaced, and changed in what its version does not count, and
// lets the changes through that move its version on.
func Versioned(target string) string { return target + " by its version" }

// Hold keeps what targets name as it is until release, a machine by its address, its route and its host key: a change
// is refused with ErrConflict, and so is removing it or putting another under its name. A change that was being
// written is done when Hold returns, so that what is read from then on stays. It holds within this process, the one
// that writes.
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
	if err := s.unheldVersion(target); err != nil {
		return err
	}
	return s.unheldVersion(Versioned(target))
}

// unheldVersion is unheld for a change that moves the version of target on.
func (s *Store) unheldVersion(target string) error {
	s.holdMu.Lock()
	defer s.holdMu.Unlock()
	if s.holds[target] > 0 {
		return fmt.Errorf("%w: a person is giving a value for it now; try again in a moment", ErrConflict)
	}
	return nil
}
