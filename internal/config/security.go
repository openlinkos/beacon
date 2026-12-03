package config

import (
	"errors"
	"fmt"
	"time"

	"github.com/openlinkos/beacon/internal/passwords"
)

// Security is how people sign in: whether every person must use two-factor sign-in, how long a sign-in
// to the console lasts, how long entering the password again unlocks sensitive actions, and the rules
// for new sign-in passwords.
type Security struct {
	// RequireTwoFactor asks every person without two-factor sign-in to set it up at their next sign-in,
	// and keeps anyone from turning it off.
	RequireTwoFactor bool `json:"require_two_factor"`
	// SessionLifetime is how long a console sign-in lasts: 1h to 30 days, 12h by default.
	SessionLifetime Duration `json:"session_lifetime"`
	// RecentSignIn is how long a sign-in, or entering the password again, counts as recent for
	// sensitive actions (revealing a secret, exporting, changing two-factor sign-in): 1m to 12h, 10m
	// by default.
	RecentSignIn Duration `json:"recent_sign_in"`
	// Password are the rules a new sign-in password meets when it is chosen with an invitation, the
	// setup link or a reset link, or changed: a least length (10 to 128, 10 by default), a least number
	// of the kinds of character (0 to 4), a least strength (0 to 4), and, with refuse_breached, none
	// found in known breaches through Have I Been Pwned's range API. Passwords already set stay; a person
	// whose password no longer meets them is told on My account after their next sign-in.
	Password passwords.Rules `json:"password"`
}

func (s *Security) defaults() {
	if s.SessionLifetime == 0 {
		s.SessionLifetime = Duration(12 * time.Hour)
	}
	if s.RecentSignIn == 0 {
		s.RecentSignIn = Duration(10 * time.Minute)
	}
	if s.Password.MinLength == 0 {
		s.Password.MinLength = passwords.MinLength
	}
}

func (s Security) validate() []error {
	var errs []error
	if d := s.SessionLifetime.D(); d < time.Hour || d > 30*24*time.Hour {
		errs = append(errs, errors.New("security.session_lifetime must be between 1h and 30 days (720h)"))
	}
	if d := s.RecentSignIn.D(); d < time.Minute || d > 12*time.Hour {
		errs = append(errs, errors.New("security.recent_sign_in must be between 1m and 12h"))
	}
	p := s.Password
	if p.MinLength < passwords.MinLength || p.MinLength > passwords.MaxLength {
		errs = append(errs, fmt.Errorf("security.password.min_length must be between %d and %d", passwords.MinLength, passwords.MaxLength))
	}
	if p.MinKinds < 0 || p.MinKinds > 4 {
		errs = append(errs, errors.New("security.password.min_character_kinds must be between 0 and 4: of lower case, upper case, digits and symbols"))
	}
	if p.MinStrength < 0 || p.MinStrength > 4 {
		errs = append(errs, errors.New("security.password.min_strength must be between 0 (any) and 4 (strong)"))
	}
	return errs
}
