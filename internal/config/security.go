package config

import (
	"errors"
	"time"
)

// Security is how people sign in: whether every person must use two-factor sign-in, how long a sign-in
// to the console lasts, and how long entering the password again unlocks sensitive actions. A new
// sign-in password has at least ten characters, is not the username and is not one of the commonest
// (store.CheckPassword); there are no settings for it.
type Security struct {
	// RequireTwoFactor asks every person without two-factor sign-in to set it up at their next sign-in,
	// and keeps anyone from turning it off.
	RequireTwoFactor bool `json:"require_two_factor"`
	// SessionLifetime is how long a console sign-in lasts: 1h to 30 days, 12h by default.
	SessionLifetime Duration `json:"session_lifetime"`
	// RecentSignIn is how long a sign-in, or entering the password again, counts as recent for
	// sensitive actions (changing two-factor sign-in, passkeys or an email
	// address, issuing a kubeconfig or a connection token): 1m to 12h, 10m
	// by default.
	RecentSignIn Duration `json:"recent_sign_in"`
}

func (s *Security) defaults() {
	if s.SessionLifetime == 0 {
		s.SessionLifetime = Duration(12 * time.Hour)
	}
	if s.RecentSignIn == 0 {
		s.RecentSignIn = Duration(10 * time.Minute)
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
	return errs
}
