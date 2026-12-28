package vault

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// The vault's admins besides the owners, as Bitwarden's Admin role: people and groups an owner names in
// the vault's settings (credentials.admins), who manage every collection and export the organisation, as
// their agents with the owner preset do. They say who manages; they restrict nobody.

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

// administers reports whether p, whose person is in groups, administers the vault: manages every
// collection, makes them and exports the organisation. An owner does (store.Principal.Administers), and one
// of the vault's admins; so does their agent, when it was given the owner preset. An admin's agent signed in
// through OAuth does not: what its person consented to is not asked here. Nobody's personal vault opens to
// one who administers.
func (s *Service) administers(p store.Principal, groups []string) bool {
	if p.Administers() {
		return true
	}
	return (p.Person() || p.Agent != "" && p.Preset == store.PresetOwner && p.Grant == "") && s.admin(p.User, groups)
}

// notAdmin refuses w what takes administering the vault.
func (w who) notAdmin() error {
	if w.agent == nil {
		return ErrDenied
	}
	return Refusal{Kind: ErrDenied, Text: "this takes administering the vault: an owner or an admin of the vault does it, or their agent with the owner role" + w.p.RequestHint()}
}

// Manages reports whether p manages the whole vault (administers).
func (s *Service) Manages(p store.Principal) bool {
	if !p.ActsForPerson() {
		return false
	}
	var groups []string
	if g := s.groups(); g != nil {
		groups = g.GroupsOf(p.User)
	}
	return s.administers(p, groups)
}
