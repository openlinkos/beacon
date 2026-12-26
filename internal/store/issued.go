package store

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Issued reports whether secret is a credential Beacon issued, whether or not its holder may act now: an
// agent's token whose owner is disabled is still one, and so is an OAuth access token on the machines'
// gateway, which takes only tokens. A token secret that was revoked, replaced by enroll -rotate or a
// renewal, or has expired still is for RetiredFor (retired.go): its holder may not have swapped it yet.
// So is an OAuth access or refresh token whose sign-in ended (revoked, ended by a new password or with its
// agent) or that expired: its client may still be retrying it. So is a browser extension's device
// credential Beacon still holds. The lockouts do not count such a secret as a guess; it is refused all
// the same.
func (s *Store) Issued(secret string) bool {
	switch {
	case strings.HasPrefix(secret, TokenPrefix):
		if _, ok := s.VerifyToken(secret); ok {
			return true
		}
		h := hashToken(secret)
		s.mu.RLock()
		defer s.mu.RUnlock()
		return s.retiredToken(h)
	case strings.HasPrefix(secret, AccessPrefix), strings.HasPrefix(secret, RefreshPrefix):
		h, now, ok := hashToken(secret), s.now(), false
		_ = s.db.View(func(tx kv.Tx) error {
			ok = issuedOAuth(tx, secret, h, now)
			return nil
		})
		return ok
	case IsDeviceSecret(secret):
		return s.issuedDevice(secret)
	}
	return false
}

// ErrAgentDisabled refuses a disabled agent, whatever it comes with: its credentials are genuine, and work
// again once someone who manages it enables it.
var ErrAgentDisabled = errors.New("this agent is disabled; its owner or an administrator can enable it again")

// DisabledAgent is the agent whose live token, or OAuth access or refresh token, secret is, when that agent
// is disabled: to say so to whoever holds the secret, instead of that it is unknown.
func (s *Store) DisabledAgent(secret string) (string, bool) {
	name, disabled := "", false
	if strings.HasPrefix(secret, TokenPrefix) {
		if t, ok := s.VerifyToken(secret); ok {
			name = t.Agent
		}
	}
	h, now := hashToken(secret), s.now()
	_ = s.db.View(func(tx kv.Tx) error {
		switch {
		case strings.HasPrefix(secret, AccessPrefix):
			var a accessRecord
			if decodeKey(tx, bucketAccess, []byte(h), &a) && now.Before(a.Expires) {
				for _, g := range grants(tx, func(g Grant) bool { return g.ID == a.Grant && now.Before(g.Expires) }) {
					name = g.Agent
				}
			}
		case strings.HasPrefix(secret, RefreshPrefix):
			for _, g := range grants(tx, func(g Grant) bool { return g.Refresh == h && now.Before(g.Expires) }) {
				name = g.Agent
			}
		}
		if name != "" {
			a, ok := getAgent(tx, name)
			disabled = ok && a.Disabled
		}
		return nil
	})
	return name, disabled
}

// issuedOAuth reports whether the OAuth token secret, whose hash is h, is one Beacon issued that is live,
// or that ended or expired within RetiredFor.
func issuedOAuth(tx kv.Tx, secret, h string, now time.Time) bool {
	if v := tx.Get(bucketRetired, []byte(h)); v != nil {
		if at, err := time.Parse(time.RFC3339Nano, string(v)); err == nil && now.Before(at) {
			return true
		}
	}
	if strings.HasPrefix(secret, AccessPrefix) {
		var a accessRecord
		return decodeKey(tx, bucketAccess, []byte(h), &a) && now.Before(a.Expires.Add(RetiredFor))
	}
	return len(grants(tx, func(g Grant) bool {
		return (g.Refresh == h || slices.Contains(g.Spent, h)) && now.Before(g.Expires.Add(RetiredFor))
	})) > 0
}
