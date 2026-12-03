package vault

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // the HIBP range API is keyed by SHA-1
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/store"
)

// ReportItem names an item in a report.
type ReportItem struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Type          string   `json:"type"`
	Owner         string   `json:"owner,omitempty"`
	CollectionIDs []string `json:"collection_ids"`
}

// WeakItem is an item whose password is easy to guess: a score of 0 to 2 of 4.
type WeakItem struct {
	ReportItem
	Score int `json:"score"`
}

// ReusedGroup is items sharing one password.
type ReusedGroup struct {
	Count int          `json:"count"`
	Items []ReportItem `json:"items"`
}

// UnsecuredItem is a login with addresses that are not https.
type UnsecuredItem struct {
	ReportItem
	URIs []string `json:"uris"`
}

// OldItem is an item whose password has not changed for a long time.
type OldItem struct {
	ReportItem
	ChangedAt time.Time `json:"changed_at"`
	Days      int       `json:"days"`
}

// ExposedItem is an item whose password appears in known breaches, and how often.
type ExposedItem struct {
	ReportItem
	Count int `json:"count"`
}

// InactiveTwoFactorItem is a login for a site that offers two-step login with an authenticator app,
// where the item keeps no TOTP secret: turn it on at the site, and keep the secret in the item.
type InactiveTwoFactorItem struct {
	ReportItem
	Domain string `json:"domain"`
	// Documentation is the site's page on turning it on, as 2fa.directory lists it.
	Documentation string `json:"documentation,omitempty"`
}

// Report is the vault's health: of the items the caller may see the secrets of.
type Report struct {
	Checked        int             `json:"checked"`
	Weak           []WeakItem      `json:"weak"`
	Reused         []ReusedGroup   `json:"reused"`
	Unsecured      []UnsecuredItem `json:"unsecured"`
	Old            []OldItem       `json:"old"`
	OldDays        int             `json:"old_days"`
	ExposedEnabled bool            `json:"exposed_enabled"`
	Exposed        []ExposedItem   `json:"exposed,omitempty"`
	// TwoFactorEnabled says an owner switched the inactive two-step login report on; InactiveTwoFactor
	// is that report, and TwoFactorUnavailable says 2fa.directory could not be read just now.
	TwoFactorEnabled     bool                    `json:"two_factor_enabled"`
	InactiveTwoFactor    []InactiveTwoFactorItem `json:"inactive_two_factor,omitempty"`
	TwoFactorUnavailable bool                    `json:"two_factor_unavailable,omitempty"`
}

// ReportInput says how old is old, and whether to check for exposed passwords (only when the
// owner switched the check on in the settings).
type ReportInput struct {
	OldDays int  `json:"old_days,omitempty"`
	Exposed bool `json:"exposed,omitempty"`
}

// Reports reads the health of the items whose secrets p may see. Passwords are compared and scored
// on the server and never returned. The exposed-password check sends the first five hexadecimal digits
// of each password's SHA-1 to the Have I Been Pwned range API, and only if switched on.
func (s *Service) Reports(ctx context.Context, p store.Principal, via string, in ReportInput) (Report, error) {
	if in.OldDays == 0 {
		in.OldDays = 365
	}
	if in.OldDays < 1 || in.OldDays > 3650 {
		return Report{}, inputErr("old_days is 1 to 3650")
	}
	_, _, exposedOn := s.settings()
	if in.Exposed && !exposedOn {
		return Report{}, ErrExposedOff
	}
	if !p.Person() {
		return Report{}, ErrDenied
	}
	type entry struct {
		ref    ReportItem
		row    itemRow
		user   string
		uris   []URI
		secret bool
		totp   bool
	}
	var es []entry
	err := s.read(p, func(st *state, w who) error {
		st.eachItem(func(it *itemRow) {
			a := st.itemAccess(w, it)
			if !it.Deleted.IsZero() || !a.sees() || st.borrowed(w, it) {
				return
			}
			ref := ReportItem{ID: it.ID, Name: it.Name, Type: it.Type, Owner: it.Owner, CollectionIDs: slices.Clone(it.Collections)}
			if ref.CollectionIDs == nil {
				ref.CollectionIDs = []string{}
			}
			es = append(es, entry{ref: ref, row: *it, user: it.Summary.Username, uris: it.Summary.URIs, secret: a.canSecrets() && it.Summary.HasPassword,
				totp: it.Summary.HasTOTP})
		})
		return nil
	})
	if err != nil {
		return Report{}, err
	}
	out := Report{Weak: []WeakItem{}, Reused: []ReusedGroup{}, Unsecured: []UnsecuredItem{}, Old: []OldItem{}, OldDays: in.OldDays,
		ExposedEnabled: exposedOn, TwoFactorEnabled: s.TwoFactorCheckOn()}
	if out.TwoFactorEnabled {
		if sites, ok := s.twoFactorSites(ctx); !ok {
			out.TwoFactorUnavailable = true
		} else {
			out.InactiveTwoFactor = []InactiveTwoFactorItem{}
			for _, e := range es {
				if e.row.Type != TypeLogin || e.totp {
					continue
				}
				if domain, doc, ok := sites.match(e.uris); ok {
					out.InactiveTwoFactor = append(out.InactiveTwoFactor, InactiveTwoFactorItem{ReportItem: e.ref, Domain: domain, Documentation: doc})
				}
			}
		}
	}
	now := s.d.Now()
	byPassword := map[string][]ReportItem{}
	var secrets []struct {
		ref    ReportItem
		secret string
	}
	for _, e := range es {
		var http []string
		for _, u := range e.uris {
			if strings.HasPrefix(strings.ToLower(u.URI), "http://") {
				http = append(http, u.URI)
			}
		}
		if len(http) > 0 {
			out.Unsecured = append(out.Unsecured, UnsecuredItem{ReportItem: e.ref, URIs: http})
		}
		if !e.secret {
			continue
		}
		out.Checked++
		c, err := s.unseal(&e.row)
		if err != nil {
			return Report{}, err
		}
		secret := secretOf(&c)
		if secret == "" {
			continue
		}
		hints := []string{e.user, e.row.Name}
		for _, u := range e.uris {
			hints = append(hints, u.URI)
		}
		if score := Strength(secret, hints...); score <= 2 && e.row.Type == TypeLogin {
			out.Weak = append(out.Weak, WeakItem{ReportItem: e.ref, Score: score})
		}
		sum := sha1.Sum([]byte(secret)) //nolint:gosec // a key to group equal passwords, never stored
		byPassword[hex.EncodeToString(sum[:])] = append(byPassword[hex.EncodeToString(sum[:])], e.ref)
		changed := e.row.PasswordChanged
		if changed.IsZero() {
			changed = e.row.Created
		}
		if days := int(now.Sub(changed).Hours() / 24); days >= in.OldDays {
			out.Old = append(out.Old, OldItem{ReportItem: e.ref, ChangedAt: changed, Days: days})
		}
		if in.Exposed {
			secrets = append(secrets, struct {
				ref    ReportItem
				secret string
			}{e.ref, secret})
		}
	}
	for _, refs := range byPassword {
		if len(refs) > 1 {
			out.Reused = append(out.Reused, ReusedGroup{Count: len(refs), Items: refs})
		}
	}
	slices.SortFunc(out.Reused, func(a, b ReusedGroup) int { return b.Count - a.Count })
	if in.Exposed {
		out.Exposed = []ExposedItem{}
		for _, x := range secrets {
			n, err := s.pwned(ctx, x.secret)
			if err != nil {
				return Report{}, err
			}
			if n > 0 {
				out.Exposed = append(out.Exposed, ExposedItem{ReportItem: x.ref, Count: n})
			}
		}
		err := s.write(ctx, &p, func(st *state, w who) error {
			st.record(w.event(via, "vault.report.exposed", "", itoa(len(secrets))+" passwords checked, "+itoa(len(out.Exposed))+" exposed"))
			return nil
		})
		if err != nil {
			return Report{}, err
		}
	}
	return out, nil
}

type hibpCache struct {
	at     time.Time
	counts map[string]int
}

// pwned asks the range API how often a password appears in breaches: only the first five hex digits
// of its SHA-1 leave Beacon, with padding asked for so the answer's size says nothing.
func (s *Service) pwned(ctx context.Context, password string) (int, error) {
	sum := sha1.Sum([]byte(password)) //nolint:gosec // the range API is keyed by SHA-1
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	prefix, suffix := h[:5], h[5:]
	if c, ok := s.hibp.Load(prefix); ok && s.d.Now().Sub(c.(hibpCache).at) < time.Hour {
		return c.(hibpCache).counts[suffix], nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(s.d.HIBP, "/")+"/range/"+prefix, nil)
	if err != nil {
		return 0, ErrUpstream
	}
	req.Header.Set("Add-Padding", "true")
	req.Header.Set("User-Agent", "Beacon")
	res, err := s.http.Do(req)
	if err != nil {
		return 0, ErrUpstream
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return 0, ErrUpstream
	}
	counts := map[string]int{}
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		suf, n, ok := strings.Cut(strings.TrimSpace(sc.Text()), ":")
		if !ok {
			continue
		}
		if v, err := strconv.Atoi(n); err == nil && v > 0 {
			counts[strings.ToUpper(suf)] = v
		}
	}
	s.hibp.Store(prefix, hibpCache{at: s.d.Now(), counts: counts})
	return counts[suffix], nil
}

// ---- strength

var commonPasswords = sync.OnceValue(func() map[string]bool {
	m := map[string]bool{}
	for _, p := range strings.Fields(`123456 123456789 12345678 password qwerty 12345 qwerty123 1q2w3e 1234567 111111
		1234567890 123123 abc123 password1 iloveyou 000000 qwertyuiop 654321 666666 dragon monkey letmein football
		baseball welcome admin login master sunshine princess shadow superman michael trustno1 starwars passw0rd
		zaq12wsx asdfghjkl asdf1234 hello123 freedom whatever qazwsx changeme secret root toor default guest
		administrator p@ssw0rd p@ssword summer winter spring autumn hunter2 computer internet mustang jordan23
		killer charlie batman access flower hottie loveme zxcvbnm 987654321 123321 112233 121212 7777777 1qaz2wsx`) {
		m[p] = true
	}
	return m
})

var effSet = sync.OnceValue(func() map[string]bool {
	m := map[string]bool{}
	for _, w := range words() {
		m[w] = true
	}
	return m
})

// Strength scores a password from 0 (guessed at once) to 4 (strong), estimating the guesses an attacker
// with a dictionary and the common patterns needs; hints (username, item name, addresses) count as
// known words.
func Strength(password string, hints ...string) int {
	bits := guessBits(password, hints)
	switch {
	case bits < 20:
		return 0
	case bits < 30:
		return 1
	case bits < 45:
		return 2
	case bits < 64:
		return 3
	}
	return 4
}

func guessBits(password string, hints []string) float64 {
	lower := strings.ToLower(password)
	if commonPasswords()[lower] || len(password) < 4 {
		return 0
	}
	known := map[string]bool{}
	for _, h := range hints {
		for _, w := range strings.FieldsFunc(strings.ToLower(h), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			if len(w) >= 3 {
				known[w] = true
			}
		}
	}
	// split into runs of letters, digits and the rest; score each run by the cheapest way to guess it
	var tokens []string
	var kinds []int
	kindOf := func(r rune) int {
		switch {
		case unicode.IsLetter(r):
			return 0
		case unicode.IsDigit(r):
			return 1
		}
		return 2
	}
	for _, r := range password {
		k := kindOf(r)
		if n := len(tokens); n > 0 && kinds[n-1] == k {
			tokens[n-1] += string(r)
		} else {
			tokens, kinds = append(tokens, string(r)), append(kinds, k)
		}
	}
	bits := math.Log2(float64(len(tokens)) + 1) // where the parts go
	for i, tok := range tokens {
		bits += tokenBits(tok, kinds[i], known)
	}
	return bits
}

func tokenBits(tok string, kind int, known map[string]bool) float64 {
	low := strings.ToLower(tok)
	n := float64(len([]rune(tok)))
	if repeated(low) {
		return math.Log2(n*20 + 1)
	}
	if sequential(low) {
		return math.Log2(n * 40)
	}
	switch kind {
	case 0:
		caps := 0.0
		if tok != low {
			caps = 1
			if strings.ToUpper(tok) != tok && strings.ToUpper(tok[:1])+low[1:] != tok {
				caps = n / 2
			}
		}
		switch {
		case known[low] || commonPasswords()[low]:
			return 4 + caps
		case effSet()[low]:
			return math.Log2(float64(len(words()))) + caps
		case leetWord(low):
			return math.Log2(float64(len(words()))) + 2 + caps
		}
		return n*math.Log2(26) + caps
	case 1:
		if v, err := strconv.Atoi(tok); err == nil && len(tok) == 4 && v >= 1900 && v <= 2099 {
			return math.Log2(200)
		}
		if known[low] {
			return 4
		}
		return n * math.Log2(10)
	}
	return n * math.Log2(33)
}

func repeated(s string) bool {
	if len(s) < 3 {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] != s[0] {
			return false
		}
	}
	return true
}

func sequential(s string) bool {
	if len(s) < 3 {
		return false
	}
	for _, row := range []string{"abcdefghijklmnopqrstuvwxyz", "0123456789", "qwertyuiop", "asdfghjkl", "zxcvbnm", "1qaz2wsx3edc"} {
		if strings.Contains(row, s) || strings.Contains(reverse(row), s) {
			return true
		}
	}
	return false
}

func reverse(s string) string {
	r := []rune(s)
	slices.Reverse(r)
	return string(r)
}

func leetWord(s string) bool {
	plain := strings.NewReplacer("0", "o", "1", "l", "3", "e", "4", "a", "5", "s", "7", "t", "@", "a", "$", "s").Replace(s)
	return plain != s && (effSet()[plain] || commonPasswords()[plain])
}

// ---- inactive two-step login

// tfaSites are the sites 2fa.directory lists as offering two-step login with an authenticator app, by
// domain (its additional domains included), with the page on turning it on.
type tfaSites map[string]string

// tfaCache keeps 2fa.directory's list for a day.
type tfaCache struct {
	mu    sync.Mutex
	at    time.Time
	sites tfaSites
}

// tfaDirectoryMax is the most of 2fa.directory's list Beacon reads.
const tfaDirectoryMax = 8 << 20

// twoFactorSites reads 2fa.directory's list of sites that offer TOTP, at most once a day; ok is false
// when it cannot be read and there is no earlier copy. Nothing of the vault leaves Beacon: the list is
// fetched whole and matched here.
func (s *Service) twoFactorSites(ctx context.Context) (tfaSites, bool) {
	s.tfa.mu.Lock()
	defer s.tfa.mu.Unlock()
	now := s.d.Now()
	if s.tfa.sites != nil && now.Sub(s.tfa.at) < 24*time.Hour {
		return s.tfa.sites, true
	}
	sites, err := s.fetchTwoFactorSites(ctx)
	if err != nil {
		s.d.Log.Warn("2fa.directory could not be read", "err", err)
		return s.tfa.sites, s.tfa.sites != nil
	}
	s.tfa.sites, s.tfa.at = sites, now
	return sites, true
}

func (s *Service) fetchTwoFactorSites(ctx context.Context) (tfaSites, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.d.TwoFactorDirectory, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Beacon")
	res, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("2fa.directory answered %d", res.StatusCode)
	}
	// [["Site", {"domain": "example.com", "additional-domains": [...], "documentation": "https://..."}], ...]
	var list [][2]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(res.Body, tfaDirectoryMax)).Decode(&list); err != nil {
		return nil, fmt.Errorf("2fa.directory's list: %w", err)
	}
	sites := tfaSites{}
	for _, e := range list {
		var site struct {
			Domain        string   `json:"domain"`
			Additional    []string `json:"additional-domains"`
			Documentation string   `json:"documentation"`
		}
		if json.Unmarshal(e[1], &site) != nil || site.Domain == "" {
			continue
		}
		doc := site.Documentation
		if u, err := url.Parse(doc); err != nil || u.Scheme != "https" || u.Host == "" {
			doc = ""
		}
		for _, d := range append([]string{site.Domain}, site.Additional...) {
			if d = strings.ToLower(strings.TrimSpace(d)); d != "" && len(d) <= 253 {
				sites[d] = doc
			}
		}
	}
	if len(sites) == 0 {
		return nil, errors.New("2fa.directory's list is empty")
	}
	return sites, nil
}

// match finds the first of a login's addresses whose host, or whose base domain, the list names.
func (t tfaSites) match(uris []URI) (domain, doc string, ok bool) {
	for _, u := range uris {
		host, base := hostOf(strings.TrimSpace(u.URI))
		if host == "" {
			continue
		}
		for _, d := range []string{strings.TrimPrefix(host, "www."), base} {
			if doc, ok := t[d]; ok {
				return d, doc, true
			}
		}
	}
	return "", "", false
}

// ---- breaches of an account

// Breach is a breach Have I Been Pwned knows an account was in.
type Breach struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Domain      string   `json:"domain,omitempty"`
	BreachDate  string   `json:"breach_date"` // YYYY-MM-DD
	PwnCount    int      `json:"pwn_count"`
	DataClasses []string `json:"data_classes"`
	Verified    bool     `json:"verified"`
	// Items are the caller's logins for the breached site under this account whose password has not
	// changed since the breach: the ones to change first.
	Items []ReportItem `json:"items"`
}

// BreachReport is what Have I Been Pwned knows of one account's breaches.
type BreachReport struct {
	Account  string   `json:"account"`
	Breaches []Breach `json:"breaches"`
}

// MaxBreachAccount is the longest account (an email address or a username) the breach report takes.
const MaxBreachAccount = 254

// Breaches asks Have I Been Pwned which breaches an account (an email address or a username) was in,
// as Bitwarden's data breach report does, with the owner's API key, and finds the caller's logins under
// that account for each breached site whose password is older than the breach. Only the account leaves
// Beacon. People only; recorded in the vault's audit without the account itself.
func (s *Service) Breaches(ctx context.Context, p store.Principal, via, account string) (BreachReport, error) {
	if !p.Person() {
		return BreachReport{}, ErrDenied
	}
	key := s.breachKey()
	if key == "" {
		return BreachReport{}, ErrBreachOff
	}
	account = strings.TrimSpace(account)
	if account == "" || len(account) > MaxBreachAccount || strings.ContainsFunc(account, func(r rune) bool { return r <= ' ' || r == 0x7f || r == '/' }) {
		return BreachReport{}, inputErr("account is an email address or a username, at most 254 characters")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimSuffix(s.d.BreachAPI, "/")+"/breachedaccount/"+url.PathEscape(account)+"?truncateResponse=false", nil)
	if err != nil {
		return BreachReport{}, ErrUpstream
	}
	req.Header.Set("hibp-api-key", key)
	req.Header.Set("User-Agent", "Beacon")
	res, err := s.http.Do(req)
	if err != nil {
		return BreachReport{}, ErrUpstream
	}
	defer func() { _ = res.Body.Close() }()
	out := BreachReport{Account: account, Breaches: []Breach{}}
	var found []struct {
		Name, Title, Domain, BreachDate string
		PwnCount                        int
		DataClasses                     []string
		IsVerified, IsFabricated        bool
	}
	switch res.StatusCode {
	case http.StatusNotFound: // in no breach
	case http.StatusOK:
		if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&found); err != nil {
			return BreachReport{}, ErrUpstream
		}
	default:
		s.d.Log.Warn("Have I Been Pwned refused the breach report", "status", res.StatusCode)
		return BreachReport{}, ErrUpstream
	}
	type login struct {
		ref     ReportItem
		domains []string
		changed time.Time
	}
	var mine []login
	err = s.read(p, func(st *state, w who) error {
		st.eachItem(func(it *itemRow) {
			a := st.itemAccess(w, it)
			if !it.Deleted.IsZero() || !a.sees() || st.borrowed(w, it) || it.Type != TypeLogin || !strings.EqualFold(it.Summary.Username, account) {
				return
			}
			l := login{ref: ReportItem{ID: it.ID, Name: it.Name, Type: it.Type, Owner: it.Owner, CollectionIDs: slices.Clone(it.Collections)}, changed: it.PasswordChanged}
			if l.ref.CollectionIDs == nil {
				l.ref.CollectionIDs = []string{}
			}
			if l.changed.IsZero() {
				l.changed = it.Created
			}
			for _, u := range it.Summary.URIs {
				if _, base := hostOf(strings.TrimSpace(u.URI)); base != "" {
					l.domains = append(l.domains, base)
				}
			}
			mine = append(mine, l)
		})
		return nil
	})
	if err != nil {
		return BreachReport{}, err
	}
	for _, f := range found {
		if f.IsFabricated {
			continue
		}
		b := Breach{Name: f.Name, Title: f.Title, Domain: strings.ToLower(f.Domain), BreachDate: f.BreachDate, PwnCount: f.PwnCount,
			DataClasses: f.DataClasses, Verified: f.IsVerified, Items: []ReportItem{}}
		if b.DataClasses == nil {
			b.DataClasses = []string{}
		}
		when, _ := time.Parse(time.DateOnly, f.BreachDate)
		if b.Domain != "" && !when.IsZero() {
			_, base := hostOf(b.Domain)
			for _, l := range mine {
				if slices.Contains(l.domains, base) && l.changed.Before(when.AddDate(0, 0, 1)) {
					b.Items = append(b.Items, l.ref)
				}
			}
		}
		out.Breaches = append(out.Breaches, b)
	}
	slices.SortFunc(out.Breaches, func(a, b Breach) int { return strings.Compare(b.BreachDate, a.BreachDate) })
	err = s.write(ctx, &p, func(st *state, w who) error {
		st.record(w.event(via, "vault.report.breaches", "", itoa(len(out.Breaches))+" breaches found for an account"))
		return nil
	})
	return out, err
}
