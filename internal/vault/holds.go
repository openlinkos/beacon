package vault

import "github.com/openlinkos/beacon/internal/store"

// Holds reports whether p sees anything kept in the vault: an item of its own person or in a collection it
// opens, that is not in the trash. Of what it does not see it learns nothing, not even that it is there.
func (s *Service) Holds(p store.Principal) (bool, error) {
	found := false
	err := s.read(p, func(st *state, w who) error {
		st.eachItem(func(it *itemRow) {
			found = found || it.Deleted.IsZero() && !st.borrowed(w, it) && st.visible(w, it)
		})
		return nil
	})
	return found, err
}
