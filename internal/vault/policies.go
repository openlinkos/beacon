package vault

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// Policies are the rules owners set for everyone's vault, as Bitwarden's organisation policies are, and
// Beacon holds to them on the server: an item never lands in a personal vault while NoPersonalVault holds,
// whatever a client sends. They live in the vault's settings (credentials.policies). Requiring two-step
// sign-in is the people's policy (security.require_two_factor), not one of these.
type Policies struct {
	// Generator is the least the password generator makes: the console's generator, and the browser
	// extension's, hold to it.
	Generator *GeneratorPolicy `json:"generator,omitempty"`
	// NoPersonalVault keeps new items in collections, as Bitwarden's "Remove individual vault": nobody
	// creates, clones or imports an item into a personal vault. Items already there stay.
	NoPersonalVault bool `json:"no_personal_vault,omitempty"`
	// NoSend turns Send off, as Bitwarden's "Remove Send": no new Sends and no changes to the ones there
	// are, which keep working until they expire, or are deleted.
	NoSend bool `json:"no_send,omitempty"`
	// MaxLockTimeout is the longest vault timeout anyone may choose (one of LockTimeouts but "restart");
	// a longer one counts as this. Empty: no limit.
	MaxLockTimeout string `json:"max_lock_timeout,omitempty"`
	// RemovedTypes are the item types nobody may create any more, as Bitwarden's "Remove card item type";
	// the items there are keep working.
	RemovedTypes []string `json:"removed_types,omitempty"`
	// DefaultMatch is how a login's address that does not say matches a page, as Bitwarden's "Default URI
	// match detection": domain (the base domain, as when it is empty), host, starts_with, exact or never.
	DefaultMatch string `json:"default_match,omitempty"`
}

// GeneratorPolicy is the least the password generator makes, as Bitwarden's "Password generator" policy.
type GeneratorPolicy struct {
	MinLength  int  `json:"min_length,omitempty"`
	Uppercase  bool `json:"uppercase,omitempty"`
	Lowercase  bool `json:"lowercase,omitempty"`
	Digits     bool `json:"digits,omitempty"`
	Symbols    bool `json:"symbols,omitempty"`
	MinDigits  int  `json:"min_digits,omitempty"`
	MinSymbols int  `json:"min_symbols,omitempty"`
}

// DefaultMatches are the match types a policy may make the default.
var DefaultMatches = []string{"domain", "host", "starts_with", "exact", "never"}

// ErrPolicy is an action an owner's policy forbids.
var ErrPolicy = errors.New("a vault policy forbids it")

// policyErr is ErrPolicy, saying which policy.
type policyErr string

func (e policyErr) Error() string { return string(e) }
func (e policyErr) Unwrap() error { return ErrPolicy }

// Check says what is wrong with the policies, if anything.
func (p Policies) Check() error {
	var bad []string
	if g := p.Generator; g != nil {
		if g.MinLength < 0 || g.MinLength > 128 {
			bad = append(bad, "generator.min_length is 0 to 128")
		}
		if g.MinDigits < 0 || g.MinDigits > 9 || g.MinSymbols < 0 || g.MinSymbols > 9 {
			bad = append(bad, "generator.min_digits and min_symbols are 0 to 9")
		}
	}
	if t := p.MaxLockTimeout; t != "" && (t == LockOnRestart || !slices.Contains(LockTimeouts, t)) {
		bad = append(bad, "max_lock_timeout is one of "+strings.Join(LockTimeouts[:len(LockTimeouts)-1], ", "))
	}
	for _, t := range p.RemovedTypes {
		if !slices.Contains(Types, t) {
			bad = append(bad, fmt.Sprintf("removed_types: %q is not an item type", t))
		}
	}
	if len(p.RemovedTypes) >= len(Types) {
		bad = append(bad, "removed_types leaves no item type")
	}
	if p.DefaultMatch != "" && !slices.Contains(DefaultMatches, p.DefaultMatch) {
		bad = append(bad, "default_match is one of "+strings.Join(DefaultMatches, ", "))
	}
	if len(bad) > 0 {
		return errors.New(strings.Join(bad, "; "))
	}
	return nil
}

// SetPolicies applies the policies an owner saved.
func (s *Service) SetPolicies(p Policies) {
	if s == nil {
		return
	}
	p.RemovedTypes = slices.Clone(p.RemovedTypes)
	if p.Generator != nil {
		g := *p.Generator
		p.Generator = &g
	}
	s.smu.Lock()
	s.policies = p
	s.smu.Unlock()
}

// Policies are the policies in force.
func (s *Service) Policies() Policies {
	s.smu.RLock()
	defer s.smu.RUnlock()
	return s.policies
}

// allowType refuses an item type a policy removed.
func (p Policies) allowType(t string) error {
	if slices.Contains(p.RemovedTypes, t) {
		return policyErr("an owner's policy removed the item type " + t)
	}
	return nil
}

// capLock is the timeout t, made no longer than the policy's longest.
func (p Policies) capLock(t string) string {
	if p.MaxLockTimeout == "" {
		return t
	}
	if t == LockOnRestart || lockDuration(t) > lockDuration(p.MaxLockTimeout) {
		return p.MaxLockTimeout
	}
	return t
}

// ApplyGenerator raises a password request to the generator policy: at least its length, the kinds of
// character it asks for, and its least digits and symbols. Passphrases and usernames are as asked.
func (p Policies) ApplyGenerator(in GeneratorInput) GeneratorInput {
	g := p.Generator
	if g == nil || in.Type != "" && in.Type != "password" {
		return in
	}
	yes := true
	if in.Length == 0 {
		in.Length = 20
	}
	in.Length = max(in.Length, g.MinLength)
	for _, f := range []struct {
		want bool
		set  **bool
	}{{g.Uppercase, &in.Uppercase}, {g.Lowercase, &in.Lowercase}, {g.Digits || g.MinDigits > 0, &in.Digits}, {g.Symbols || g.MinSymbols > 0, &in.Symbols}} {
		if f.want {
			*f.set = &yes
		}
	}
	in.MinDigits, in.MinSymbols = max(in.MinDigits, g.MinDigits), max(in.MinSymbols, g.MinSymbols)
	return in
}

// ---- vault admins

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
