package vault

import (
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

// HoldsPersonal reports whether the agent holds a grant that has not ended, whatever it allows, on its
// person's own vault or on an item in one. Whoever signs in as that agent opens what nobody but that person
// may, whatever their role is, so the bridge lets nobody else give it a credential (bridge.SetPersonal). A
// grant is its agent's alone: one that was deleted and made again under the name, or that is another
// person's now, holds none of it (Grant.matches).
//
// It takes no lock, as the store asks it inside a transaction of its own, which the vault may be waiting for.
// An error means that the vault cannot say: it is unavailable, or cannot be verified.
func (s *Service) HoldsPersonal(a store.Agent) (bool, error) {
	if s == nil {
		return false, ErrState
	}
	holds := false
	err := s.d.Store.Storage().View(func(tx kv.Tx) error {
		st, err := s.newState(tx)
		if err != nil {
			return err
		}
		for _, g := range st.grants {
			if !g.matches(&a) || !st.now.Before(g.Until) {
				continue
			}
			if it := st.item(g.Item); g.Personal || it != nil && it.Owner != "" {
				holds = true
				return nil
			}
		}
		return nil
	})
	return holds, err
}
