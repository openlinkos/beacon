package vault

import (
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

var kvRangeAll = kv.Range{}

// inConsole reports whether p is a person signed in to the console: the vault is open to them there for
// as long as they are.
func inConsole(p store.Principal) bool { return p.Person() && !p.Device() && p.SessionProof() != "" }

// checkPassword checks a person's password, a few failures at most per quarter hour, and counts a
// right one as a re-authentication of the console session.
func (s *Service) checkPassword(p store.Principal, password string) (time.Time, error) {
	if !p.Person() {
		return time.Time{}, ErrDenied
	}
	key := "password:" + p.User
	if s.limits.over(key, 5, 15*time.Minute) {
		return time.Time{}, ErrRateLimited
	}
	a, ok := s.d.Store.Account(p.User)
	if !ok || a.Disabled {
		return time.Time{}, ErrDenied
	}
	if good, _ := store.VerifyPassword(a.PasswordHash, password); !good {
		s.limits.add(key)
		return time.Time{}, ErrPassword
	}
	now := s.d.Now()
	if proof := p.SessionProof(); proof != "" {
		s.verified.Store(proof, now)
	}
	return now, nil
}

// Verify takes a person's password again, for the sensitive actions that need a recent sign-in, and
// says until when it counts.
func (s *Service) Verify(p store.Principal, password string) (time.Time, error) {
	if p.SessionProof() == "" {
		return time.Time{}, ErrDenied
	}
	at, err := s.checkPassword(p, password)
	if err != nil {
		return time.Time{}, err
	}
	return at.Add(RecentWindow).UTC(), nil
}

// VerifiedUntil is until when p's sign-in or re-entered password counts as recent; zero when it
// does not now.
func (s *Service) VerifiedUntil(p store.Principal) time.Time {
	if s.d.Reauth != nil {
		if s.d.Reauth.Recent(p, RecentWindow) {
			return s.d.Now().Add(time.Minute).UTC() // the platform's own window; at least a minute
		}
		return time.Time{}
	}
	proof := p.SessionProof()
	if proof == "" {
		return time.Time{}
	}
	var last time.Time
	if t, ok := s.verified.Load(proof); ok {
		last = t.(time.Time)
	}
	_ = s.d.Store.Storage().View(func(tx kv.Tx) error {
		if at := s.d.Store.SignedInAt(tx, p); at.After(last) {
			last = at
		}
		return nil
	})
	if until := last.Add(RecentWindow); !last.IsZero() && s.d.Now().Before(until) {
		return until.UTC()
	}
	return time.Time{}
}

func (s *Service) recent(p store.Principal) bool {
	if s.d.Reauth != nil {
		return s.d.Reauth.Recent(p, RecentWindow)
	}
	return !s.VerifiedUntil(p).IsZero()
}

// limiter counts events per key in a sliding window, in memory.
type limiter struct {
	mu   sync.Mutex
	now  func() time.Time
	hits map[string][]time.Time
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, hits: map[string][]time.Time{}}
}

func (l *limiter) recentHits(key string, per time.Duration) []time.Time {
	cut := l.now().Add(-per)
	hs := l.hits[key]
	i := 0
	for i < len(hs) && !hs[i].After(cut) {
		i++
	}
	hs = hs[i:]
	if len(hs) == 0 {
		delete(l.hits, key)
	} else {
		l.hits[key] = hs
	}
	return hs
}

// over reports whether key has had n events within per.
func (l *limiter) over(key string, n int, per time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recentHits(key, per)) >= n
}

func (l *limiter) add(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hits) > 20000 { // forget everyone when the table grows; the windows are short
		clear(l.hits)
	}
	l.hits[key] = append(l.hits[key], l.now())
}

// take counts an event for key, refusing it when n were already counted within per.
func (l *limiter) take(key string, n int, per time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.recentHits(key, per)) >= n {
		return ErrRateLimited
	}
	if len(l.hits) > 20000 {
		clear(l.hits)
	}
	l.hits[key] = append(l.hits[key], l.now())
	return nil
}
