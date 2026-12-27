package vault

import (
	"context"
	"crypto/sha1" //nolint:gosec // the HIBP range API is keyed by SHA-1
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/passwords"
	"github.com/openlinkos/beacon/internal/store"
)

// ReportItem names an item in a report.
type ReportItem struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Type          string   `json:"type"`
	Username      string   `json:"username,omitempty"` // a login's, to tell items of one name apart
	Owner         string   `json:"owner,omitempty"`
	CollectionIDs []string `json:"collection_ids"`
}

func reportItem(it *itemRow) ReportItem {
	ref := ReportItem{ID: it.ID, Name: it.Name, Type: it.Type, Username: it.Summary.Username, Owner: it.Owner, CollectionIDs: slices.Clone(it.Collections)}
	if ref.CollectionIDs == nil {
		ref.CollectionIDs = []string{}
	}
	return ref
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

// readsSome refuses an agent that may read no item's secrets a report on them. A person's report is empty
// then; an agent hears what it would take.
func (st *state) readsSome(w who) error {
	if w.agent == nil {
		return nil
	}
	found := false
	st.eachItem(func(it *itemRow) { found = found || st.reported(w, it) })
	if !found {
		return Refusal{Kind: ErrDenied, Text: "you may read no item's secrets: a report covers the items a read grant, or a stronger one, gives you"}
	}
	return nil
}

// reported says whether w's reports cover it: out of the trash, of their own lists, and for an agent one
// whose secrets it may read.
func (st *state) reported(w who, it *itemRow) bool {
	a := st.itemAccess(w, it)
	return it.Deleted.IsZero() && a.sees() && !st.borrowed(w, it) && (w.agent == nil || a.canSecrets())
}

// weakest is the highest score of a password that is weak: passwords.Strength gives it to one of fewer than some
// 2^45 guesses.
const weakest = 2

// strengthOf is how strong a secret of the item is, 0 to 4, to who knows the item's name, username and addresses.
func strengthOf(it *itemRow, secret string) int {
	hints := []string{it.Summary.Username, it.Name, it.Summary.Endpoint}
	for _, u := range it.Summary.URIs {
		hints = append(hints, u.URI)
	}
	return passwords.Strength(secret, hints...)
}

func weakPassword(it *itemRow, secret string) bool { return strengthOf(it, secret) <= weakest }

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
		if err := st.readsSome(w); err != nil {
			return err
		}
		st.eachItem(func(it *itemRow) {
			if !st.reported(w, it) {
				return
			}
			es = append(es, entry{ref: reportItem(it), row: *it, user: it.Summary.Username, uris: it.Summary.URIs, secret: st.itemAccess(w, it).canSecrets() && it.Summary.HasPassword,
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
		if score := strengthOf(&e.row, secret); score <= weakest && e.row.Type == TypeLogin {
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

// pwned asks the range API how often a password appears in breaches: only the first five hex digits
// of its SHA-1 leave Beacon, with padding asked for so the answer's size says nothing.
func (s *Service) pwned(ctx context.Context, password string) (int, error) {
	n, err := s.breaches.Count(ctx, password)
	if err != nil {
		return 0, ErrUpstream
	}
	return n, nil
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
	res, err := s.web.Do(req)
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
// Beacon. An agent asks when it may read some item. Recorded in the vault's audit without the account itself.
func (s *Service) Breaches(ctx context.Context, p store.Principal, via, account string) (BreachReport, error) {
	if err := s.read(p, func(st *state, w who) error { return st.readsSome(w) }); err != nil {
		return BreachReport{}, err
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
	res, err := s.web.Do(req)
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
			if !st.reported(w, it) || it.Type != TypeLogin || !strings.EqualFold(it.Summary.Username, account) {
				return
			}
			l := login{ref: reportItem(it), changed: it.PasswordChanged}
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
