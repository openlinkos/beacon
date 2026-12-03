package vault

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// The vault's admins besides the owners, as Bitwarden's Admin role: people and groups an owner names in
// the vault's settings (credentials.admins), who manage every collection and export the organisation.
// They say who manages; they restrict nobody.

var adminNameRe = regexp.MustCompile(`^(group:)?[a-z0-9][a-z0-9._-]{0,63}$`)

// MaxAdmins is how many people and groups may be the vault's admins.
const MaxAdmins = 100

// CheckAdmins says what is wrong with a list of vault admins, if anything: people's usernames and
// groups as group:NAME.
func CheckAdmins(admins []string) error {
	if len(admins) > MaxAdmins {
		return fmt.Errorf("at most %d people and groups", MaxAdmins)
	}
	for _, a := range admins {
		if !adminNameRe.MatchString(a) {
			return fmt.Errorf("%q is not a username or group:NAME", a)
		}
	}
	return nil
}

// SetAdmins sets the vault's admins besides the owners, as an owner saved them.
func (s *Service) SetAdmins(admins []string) {
	if s == nil {
		return
	}
	s.smu.Lock()
	s.admins = slices.Clone(admins)
	s.smu.Unlock()
}

// admin reports whether a person, with their groups, is one of the vault's admins besides the owners.
func (s *Service) admin(user string, groups []string) bool {
	s.smu.RLock()
	defer s.smu.RUnlock()
	for _, a := range s.admins {
		if g, ok := strings.CutPrefix(a, "group:"); ok && slices.Contains(groups, g) || a == user {
			return true
		}
	}
	return false
}

// Manages reports whether p manages the whole vault: an owner, or one of its admins.
func (s *Service) Manages(p store.Principal) bool {
	if !p.Person() {
		return false
	}
	if p.Owner() {
		return true
	}
	var groups []string
	if g := s.groups(); g != nil {
		groups = g.GroupsOf(p.User)
	}
	return s.admin(p.User, groups)
}
