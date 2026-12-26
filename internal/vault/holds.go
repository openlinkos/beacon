package vault

import "github.com/openlinkos/beacon/internal/store"

// Holds reports whether anything is kept in the vault, by whoever: an item that is not in the trash. It is
// for p, who may use the vault, and says nothing of whose it is.
func (s *Service) Holds(p store.Principal) (bool, error) {
	found := false
	err := s.read(p, func(st *state, _ who) error {
		st.eachItem(func(it *itemRow) { found = found || it.Deleted.IsZero() })
		return nil
	})
	return found, err
}
