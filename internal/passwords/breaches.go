package passwords

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // the range API is keyed by SHA-1
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultRangeAPI is Have I Been Pwned's range API for passwords.
const DefaultRangeAPI = "https://api.pwnedpasswords.com"

// maxRangeAnswer bounds what is read of one answer: a padded one is some tens of kilobytes.
const maxRangeAnswer = 4 << 20

// ErrUnavailable means the range API could not be asked, or did not answer as it should.
var ErrUnavailable = errors.New("the breach check could not reach Have I Been Pwned")

// Breaches asks Have I Been Pwned's range API how often a password appears in known breaches. Only the
// first five hexadecimal digits of the password's SHA-1 leave Beacon, with padding asked for, so that the
// size of the answer says nothing of the rest; the answer, every breached password under that prefix,
// is matched here. With Keep, answers are kept that long by prefix.
type Breaches struct {
	Base   string        // the range API's address; none: DefaultRangeAPI (tests set it)
	Client *http.Client  // none: a client with a 10-second timeout
	Keep   time.Duration // how long an answer is kept; none: not kept
	Now    func() time.Time

	cache sync.Map // prefix -> rangeAnswer
}

type rangeAnswer struct {
	at     time.Time
	counts map[string]int
}

func (b *Breaches) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

var defaultClient = &http.Client{Timeout: 10 * time.Second}

// Count says how often password appears in known breaches: 0 when it does not, ErrUnavailable when the
// range API could not be asked.
func (b *Breaches) Count(ctx context.Context, password string) (int, error) {
	sum := sha1.Sum([]byte(password)) //nolint:gosec // the range API is keyed by SHA-1
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	prefix, suffix := h[:5], h[5:]
	if b.Keep > 0 {
		if c, ok := b.cache.Load(prefix); ok && b.now().Sub(c.(rangeAnswer).at) < b.Keep {
			return c.(rangeAnswer).counts[suffix], nil
		}
	}
	base := b.Base
	if base == "" {
		base = DefaultRangeAPI
	}
	client := b.Client
	if client == nil {
		client = defaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(base, "/")+"/range/"+prefix, nil)
	if err != nil {
		return 0, ErrUnavailable
	}
	req.Header.Set("Add-Padding", "true")
	req.Header.Set("User-Agent", "Beacon")
	res, err := client.Do(req)
	if err != nil {
		return 0, ErrUnavailable
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return 0, ErrUnavailable
	}
	counts := map[string]int{}
	sc := bufio.NewScanner(io.LimitReader(res.Body, maxRangeAnswer))
	for sc.Scan() {
		suf, n, ok := strings.Cut(strings.TrimSpace(sc.Text()), ":")
		if !ok {
			continue
		}
		if v, err := strconv.Atoi(n); err == nil && v > 0 { // padding comes with a count of 0
			counts[strings.ToUpper(suf)] = v
		}
	}
	if sc.Err() != nil {
		return 0, ErrUnavailable
	}
	if b.Keep > 0 {
		b.cache.Store(prefix, rangeAnswer{at: b.now(), counts: counts})
	}
	return counts[suffix], nil
}
