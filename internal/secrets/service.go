// Package secrets stores encrypted credentials (passwords, API tokens, SSH keys, database secrets,
// notes and destination-bound HTTPS endpoints) for people and their delegated agents. Every secret is
// protected at rest with AES-256-GCM and a rollback-anchored signed head, and every use, reveal or
// delegated read commits an immutable audit record before plaintext is unsealed.
package secrets

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/signedhead"
	"github.com/openlinkos/beacon/internal/store"
)

const (
	UseScope             = "secrets:use"
	ManageScope          = "accounts:write"
	maxGrantLifetime     = 90 * 24 * time.Hour
	maxExtendedGrantTime = 365 * 24 * time.Hour
	checkContext         = "beacon/team-credential/key-check/v1"
)

// Credential kinds supported by Beacon's credential vault.
const (
	KindAPI      = "api"
	KindPassword = "password"
	KindToken    = "token"
	KindSSH      = "ssh"
	KindDatabase = "database"
	KindNote     = "note"
)

// Agent access policies per credential.
const (
	PolicyNever = "never" // human custody only; agents cannot see, use or read
	PolicyUse   = "use"   // granted agents may invoke server-side HTTPS use without seeing plaintext
	PolicyRead  = "read"  // granted agents with a read grant may unseal the value with an audited reason
)

// Grant modes for agent delegations.
const (
	GrantModeUse  = "use"
	GrantModeRead = "read"
)

var (
	Kinds    = []string{KindPassword, KindAPI, KindToken, KindSSH, KindDatabase, KindNote}
	Policies = []string{PolicyNever, PolicyUse, PolicyRead}

	ErrAccess        = errors.New("the current identity has no access to this team credential")
	ErrInput         = errors.New("the credential or grant details are invalid")
	ErrConflict      = errors.New("the credential changed; reload it and try again")
	ErrState         = errors.New("the team credential store cannot be verified")
	ErrAnchorPending = errors.New("the credential change was written to the database; its rollback anchor is awaiting verification")
	ErrUpstream      = errors.New("the configured service could not be reached")

	bucket    = []byte("team_credentials")
	checkKey  = []byte("key-check")
	headKey   = []byte("signed-head")
	idRE      = regexp.MustCompile(`^[a-f0-9]{32}$`)
	vaultRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)
	headerRE  = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]{1,64}$")
	methodsOK = []string{http.MethodGet, http.MethodHead, http.MethodPost}
)

type Bot interface {
	Send(context.Context, string) error
}

type Deps struct {
	Store        *store.Store
	AnchorDir    string
	AllowedHosts []string
	Bot          Bot
	Lang         i18n.Lang
	Log          *slog.Logger
	Now          func() time.Time
	RootCAs      *x509.CertPool // nil uses the system trust store
}

type Service struct {
	d       Deps
	aead    cipher.AEAD
	head    signedhead.Table
	allowed map[string]bool
	http    *http.Client

	mu            sync.Mutex // serialises the signed head and its filesystem anchor
	pendingAnchor signedhead.Head
}

// Grant identifies one specific Agent account and its delegated mode and expiry.
type Grant struct {
	Agent   string    `json:"agent"`
	Owner   string    `json:"owner"`
	Created time.Time `json:"agent_created"`
	Mode    string    `json:"mode,omitempty"` // use (default) or read
	Until   time.Time `json:"until"`
}

// EffectiveMode returns the grant's mode, defaulting to "use" for earlier records.
func (g Grant) EffectiveMode() string {
	if g.Mode == GrantModeRead {
		return GrantModeRead
	}
	return GrantModeUse
}

// Credential is the metadata a caller may see. Plaintext values are never included here.
type Credential struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind,omitempty"`
	Vault      string    `json:"vault,omitempty"`
	Username   string    `json:"username,omitempty"`
	URL        string    `json:"url,omitempty"`
	Endpoint   string    `json:"endpoint,omitempty"`
	Method     string    `json:"method,omitempty"`
	HeaderName string    `json:"header_name,omitempty"`
	Note       string    `json:"note,omitempty"`
	Policy     string    `json:"policy,omitempty"`
	Version    int64     `json:"version"`
	Updated    time.Time `json:"updated"`
	Grants     []Grant   `json:"grants,omitempty"`
}

// EffectiveKind returns the item's kind, defaulting to "api" for legacy HTTPS credentials.
func (c Credential) EffectiveKind() string {
	if c.Kind != "" {
		return c.Kind
	}
	if c.Endpoint != "" {
		return KindAPI
	}
	return KindPassword
}

// EffectivePolicy returns the item's agent policy, defaulting to "use" for "api" items and "never" otherwise.
func (c Credential) EffectivePolicy() string {
	if c.Policy != "" {
		return c.Policy
	}
	if c.EffectiveKind() == KindAPI {
		return PolicyUse
	}
	return PolicyNever
}

type row struct {
	Credential
	Ciphertext []byte `json:"ciphertext"`
}

// NewCredential creates a credential item in the vault.
type NewCredential struct {
	Name       string `json:"name"`
	Kind       string `json:"kind,omitempty"`
	Vault      string `json:"vault,omitempty"`
	Username   string `json:"username,omitempty"`
	URL        string `json:"url,omitempty"`
	Endpoint   string `json:"endpoint,omitempty"`
	Method     string `json:"method,omitempty"`
	HeaderName string `json:"header_name,omitempty"`
	Note       string `json:"note,omitempty"`
	Policy     string `json:"policy,omitempty"`
	Value      string `json:"value"`
}

// UpdateCredential modifies metadata, policy and optionally rotates the secret value.
type UpdateCredential struct {
	Name       *string `json:"name,omitempty"`
	Vault      *string `json:"vault,omitempty"`
	Username   *string `json:"username,omitempty"`
	URL        *string `json:"url,omitempty"`
	Endpoint   *string `json:"endpoint,omitempty"`
	Method     *string `json:"method,omitempty"`
	HeaderName *string `json:"header_name,omitempty"`
	Note       *string `json:"note,omitempty"`
	Policy     *string `json:"policy,omitempty"`
	Value      *string `json:"value,omitempty"`
}

// RevealedCredential carries an unsealed secret after its audit record has been durably committed.
type RevealedCredential struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Vault    string `json:"vault,omitempty"`
	Username string `json:"username,omitempty"`
	URL      string `json:"url,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	Note     string `json:"note,omitempty"`
	Value    string `json:"value"`
}

func Open(key []byte, d Deps) (*Service, error) {
	if d.Store == nil || d.AnchorDir == "" {
		return nil, ErrInput
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	a, mac, err := derives(key)
	if err != nil {
		return nil, err
	}
	allowed, err := parseAllowedHosts(d.AllowedHosts)
	if err != nil {
		clear(mac)
		return nil, err
	}
	s := &Service{d: d, aead: a, allowed: allowed, http: credentialClient(d.RootCAs)}
	s.head = signedhead.Table{
		Name: "team-credentials", Bucket: bucket, HeadKey: headKey, SK: func() []byte { return mac },
		Anchor: signedhead.FileAnchor{Dir: d.AnchorDir},
		Alert:  func(msg string) { d.Log.Error("team credential policy cannot be verified", "reason", msg) },
	}
	if err := s.checkKey(); err != nil {
		clear(mac)
		return nil, err
	}
	return s, nil
}

func parseAllowedHosts(hosts []string) (map[string]bool, error) {
	allowed := map[string]bool{}
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" {
			continue
		}
		u, err := url.Parse("https://" + host)
		if err != nil || u.Host != host || u.Hostname() == "" || u.User != nil || strings.ContainsAny(host, "/?#*%") {
			return nil, ErrInput
		}
		allowed[host] = true
	}
	return allowed, nil
}

// UpdateSettings updates the allowed outbound hosts, language and chat echo bot at runtime.
func (s *Service) UpdateSettings(allowedHosts []string, lang i18n.Lang, bot Bot) {
	if s == nil {
		return
	}
	allowed, err := parseAllowedHosts(allowedHosts)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.allowed = allowed
	s.d.Lang = lang
	s.d.Bot = bot
	s.mu.Unlock()
}

func (s *Service) checkKey() error {
	return s.d.Store.Storage().Update(func(tx kv.Tx) error {
		tracked, err := s.head.Anchor.Tracks(s.head.Name)
		if err != nil || !tracked && tx.Get(bucket, headKey) != nil {
			return ErrState
		}
		if !tracked {
			if err := s.head.Anchor.Record(s.head.Name, 0); err != nil {
				return ErrState
			}
		}
		h := s.loadHead(tx)
		if h.Status == signedhead.StatusFailsafe {
			return ErrState
		}
		box := tx.Get(bucket, checkKey)
		if len(box) != 0 {
			p, err := unseal(s.aead, box, checkContext)
			clear(p)
			return err
		}
		if h.Status != signedhead.StatusEmpty {
			return ErrState
		}
		box, err = seal(s.aead, []byte(checkContext), checkContext)
		if err != nil {
			return err
		}
		return tx.Put(bucket, checkKey, box)
	})
}

func (s *Service) loadHead(tx kv.Tx) signedhead.LoadResult {
	if tracked, err := s.head.Anchor.Tracks(s.head.Name); err != nil || !tracked {
		s.d.Log.Error("the team credential rollback anchor is absent or unreadable")
		return signedhead.LoadResult{Status: signedhead.StatusFailsafe}
	}
	return s.head.Load(tx)
}

// CanManage admits people signed in with owner accounts.
func CanManage(p store.Principal) bool { return p.Person() && p.Has(ManageScope) }

func (s *Service) target(endpoint string) (*url.URL, bool) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#") || len(endpoint) > 2000 {
		return nil, false
	}
	if len(s.allowed) > 0 {
		return u, s.allowed[strings.ToLower(u.Host)]
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return nil, false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return nil, false
		}
	}
	return u, true
}

func validSecretValue(kind, value string) bool {
	switch kind {
	case KindAPI:
		return len(value) >= 8 && len(value) <= 4096 && !strings.ContainsFunc(value, func(r rune) bool {
			return r < '!' || r > '~'
		})
	case KindSSH, KindNote:
		return len(strings.TrimSpace(value)) >= 1 && len(value) <= 32768 && utf8.ValidString(value) &&
			!strings.ContainsFunc(value, func(r rune) bool {
				return (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f
			})
	default:
		return len(value) >= 1 && len(value) <= 8192 && utf8.ValidString(value) &&
			!strings.ContainsFunc(value, unicode.IsControl)
	}
}

func validLineField(s string, maxRunes int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxRunes && !strings.ContainsFunc(s, unicode.IsControl)
}

func validMultilineNote(s string) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= 500 && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f
	})
}

func (s *Service) validateMetadata(c *Credential, secretVal string) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || !validLineField(c.Name, 100) {
		return ErrInput
	}
	if c.Kind == "" {
		if strings.TrimSpace(c.Endpoint) != "" {
			c.Kind = KindAPI
		} else {
			c.Kind = KindPassword
		}
	}
	if !slices.Contains(Kinds, c.Kind) {
		return ErrInput
	}
	c.Vault = strings.ToLower(strings.TrimSpace(c.Vault))
	if c.Vault != "" && !vaultRE.MatchString(c.Vault) {
		return ErrInput
	}
	c.Username = strings.TrimSpace(c.Username)
	if !validLineField(c.Username, 128) {
		return ErrInput
	}
	c.URL = strings.TrimSpace(c.URL)
	if c.URL != "" {
		if !validLineField(c.URL, 500) {
			return ErrInput
		}
		if u, err := url.Parse(c.URL); err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
			return ErrInput
		}
	}
	c.Note = strings.TrimSpace(c.Note)
	if !validMultilineNote(c.Note) {
		return ErrInput
	}
	c.Endpoint = strings.TrimSpace(c.Endpoint)
	c.Method = strings.ToUpper(strings.TrimSpace(c.Method))
	c.HeaderName = strings.TrimSpace(c.HeaderName)

	if c.Kind == KindAPI {
		if _, ok := s.target(c.Endpoint); !ok {
			return ErrInput
		}
		if c.Method != "" && !slices.Contains(methodsOK, c.Method) {
			return ErrInput
		}
		if c.HeaderName != "" {
			lower := strings.ToLower(c.HeaderName)
			if !headerRE.MatchString(c.HeaderName) || lower == "host" || lower == "content-length" || lower == "transfer-encoding" {
				return ErrInput
			}
		}
	} else if c.Endpoint != "" {
		if _, ok := s.target(c.Endpoint); !ok {
			return ErrInput
		}
	}

	if c.Policy == "" {
		if c.Kind == KindAPI {
			c.Policy = PolicyUse
		} else {
			c.Policy = PolicyNever
		}
	}
	if !slices.Contains(Policies, c.Policy) {
		return ErrInput
	}
	if c.Policy == PolicyUse && c.Kind != KindAPI && c.Endpoint == "" {
		return ErrInput
	}
	if secretVal != "" {
		if !validSecretValue(c.Kind, secretVal) {
			return ErrInput
		}
		if len(secretVal) >= 6 && (strings.Contains(c.Name, secretVal) || strings.Contains(c.Endpoint, secretVal) ||
			strings.Contains(c.URL, secretVal) || strings.Contains(c.Note, secretVal)) {
			return ErrInput
		}
	}
	return nil
}

func normalizeView(c Credential) Credential {
	c.Kind = c.EffectiveKind()
	c.Policy = c.EffectivePolicy()
	if len(c.Grants) > 0 {
		gs := make([]Grant, len(c.Grants))
		for i, g := range c.Grants {
			g.Mode = g.EffectiveMode()
			gs[i] = g
		}
		c.Grants = gs
	}
	return c
}

func (s *Service) Create(ctx context.Context, p store.Principal, via string, in NewCredential) (Credential, error) {
	meta := Credential{
		Name:       in.Name,
		Kind:       strings.ToLower(strings.TrimSpace(in.Kind)),
		Vault:      in.Vault,
		Username:   in.Username,
		URL:        in.URL,
		Endpoint:   in.Endpoint,
		Method:     in.Method,
		HeaderName: in.HeaderName,
		Note:       in.Note,
		Policy:     strings.ToLower(strings.TrimSpace(in.Policy)),
	}
	s.mu.Lock()
	err := s.validateMetadata(&meta, in.Value)
	s.mu.Unlock()
	if err != nil || in.Value == "" {
		return Credential{}, ErrInput
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return Credential{}, err
	}
	id := hex.EncodeToString(random)
	out, err := s.change(ctx, p, via, id, 0, "credential.create", func(_ kv.Tx, r *row) error {
		meta.ID = id
		r.Credential = meta
		return s.replaceValue(r, in.Value)
	}, meta.EffectiveKind())
	if err != nil {
		return Credential{}, err
	}
	return normalizeView(out), nil
}

// Update modifies credential metadata, agent policy and optionally rotates the stored secret.
func (s *Service) Update(ctx context.Context, p store.Principal, via, id string, version int64, in UpdateCredential) (Credential, error) {
	if version < 1 {
		return Credential{}, ErrInput
	}
	out, err := s.change(ctx, p, via, id, version, "credential.update", func(_ kv.Tx, r *row) error {
		plain, err := unseal(s.aead, r.Ciphertext, rowContext(r.Credential))
		if err != nil {
			return ErrState
		}
		defer clear(plain)
		secretVal := string(plain)
		if in.Value != nil && *in.Value != "" {
			secretVal = *in.Value
		}

		next := r.Credential
		next.Kind = next.EffectiveKind()
		next.Policy = next.EffectivePolicy()
		if in.Name != nil {
			next.Name = *in.Name
		}
		if in.Vault != nil {
			next.Vault = *in.Vault
		}
		if in.Username != nil {
			next.Username = *in.Username
		}
		if in.URL != nil {
			next.URL = *in.URL
		}
		if in.Endpoint != nil {
			next.Endpoint = *in.Endpoint
		}
		if in.Method != nil {
			next.Method = *in.Method
		}
		if in.HeaderName != nil {
			next.HeaderName = *in.HeaderName
		}
		if in.Note != nil {
			next.Note = *in.Note
		}
		if in.Policy != nil {
			next.Policy = strings.ToLower(strings.TrimSpace(*in.Policy))
		}
		if err := s.validateMetadata(&next, secretVal); err != nil {
			return err
		}
		// Enforce tightened policy against existing grants immediately.
		switch next.Policy {
		case PolicyNever:
			next.Grants = nil
		case PolicyUse:
			for i := range next.Grants {
				next.Grants[i].Mode = GrantModeUse
			}
		}
		r.Credential = next
		return s.replaceValue(r, secretVal)
	})
	if err != nil {
		return Credential{}, err
	}
	return normalizeView(out), nil
}

func (s *Service) Rotate(ctx context.Context, p store.Principal, via, id string, version int64, value string) (Credential, error) {
	if version < 1 || value == "" {
		return Credential{}, ErrInput
	}
	out, err := s.change(ctx, p, via, id, version, "credential.rotate", func(_ kv.Tx, r *row) error {
		kind := r.EffectiveKind()
		if !validSecretValue(kind, value) {
			return ErrInput
		}
		if strings.Contains(r.Name, value) || strings.Contains(r.Endpoint, value) ||
			strings.Contains(r.URL, value) || strings.Contains(r.Note, value) {
			return ErrInput
		}
		return s.replaceValue(r, value)
	})
	if err != nil {
		return Credential{}, err
	}
	return normalizeView(out), nil
}

// Delete removes a credential from the database and the signed rollback-anchored head.
func (s *Service) Delete(ctx context.Context, p store.Principal, via, id string, version int64) error {
	if !idRE.MatchString(id) || version < 1 {
		return ErrInput
	}
	if !CanManage(p) {
		return ErrAccess
	}
	s.mu.Lock()
	if err := s.repairAnchor(); err != nil {
		s.mu.Unlock()
		return err
	}
	var head signedhead.Head
	var removedName string
	err := s.d.Store.Storage().UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		current, _, ok := s.d.Store.TeamPrincipal(tx, p)
		if !ok || !CanManage(current) {
			return ErrAccess
		}
		h := s.loadHead(tx)
		if h.Status == signedhead.StatusFailsafe {
			return ErrState
		}
		b := tx.Get(bucket, []byte(id))
		var r row
		if !signedhead.Accept(h, id, b) || json.Unmarshal(b, &r) != nil || r.ID != id {
			return ErrAccess
		}
		if r.Version != version {
			return ErrConflict
		}
		removedName = r.Name
		if err := tx.Delete(bucket, []byte(id)); err != nil {
			return err
		}
		var err error
		head, err = s.head.CommitFrom(tx, h, nil, []string{id})
		if err != nil {
			return ErrState
		}
		return s.d.Store.AppendAuditTx(raw, events.Event{
			Actor:  current.Name(),
			Via:    via,
			Action: "credential.delete",
			Object: id,
			Detail: removedName,
		})
	})
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if err := s.head.AfterCommit(head); err != nil {
		s.d.Log.ErrorContext(ctx, "could not anchor the team credentials deletion", "err", err)
		s.pendingAnchor = head
		s.mu.Unlock()
		return ErrAnchorPending
	}
	s.mu.Unlock()
	s.tell(ctx, p, via, "credential.delete", removedName, id)
	return nil
}

func (s *Service) replaceValue(r *row, value string) error {
	bytes := []byte(value)
	defer clear(bytes)
	var err error
	r.Ciphertext, err = seal(s.aead, bytes, rowContext(r.Credential))
	return err
}

func rowContext(c Credential) string {
	return "beacon/team-credential/value/v1\x00" + c.ID + "\x00" + c.Endpoint
}

// SetGrant delegates "use" access to an agent for up to 90 days.
func (s *Service) SetGrant(ctx context.Context, p store.Principal, via, id string, version int64, agent string, until time.Time) (Credential, error) {
	return s.setGrantInternal(ctx, p, via, id, version, agent, GrantModeUse, until, maxGrantLifetime)
}

// SetGrantWithMode delegates "use" or "read" access to an agent for up to 365 days, subject to the credential's policy.
func (s *Service) SetGrantWithMode(ctx context.Context, p store.Principal, via, id string, version int64, agent, mode string, until time.Time) (Credential, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = GrantModeUse
	}
	if mode != GrantModeUse && mode != GrantModeRead {
		return Credential{}, ErrInput
	}
	return s.setGrantInternal(ctx, p, via, id, version, agent, mode, until, maxExtendedGrantTime)
}

func (s *Service) setGrantInternal(ctx context.Context, p store.Principal, via, id string, version int64, agent, mode string, until time.Time, maxTTL time.Duration) (Credential, error) {
	if version < 1 || store.ValidAgentName(agent) != nil {
		return Credential{}, ErrInput
	}
	out, err := s.change(ctx, p, via, id, version, "credential.grant", func(tx kv.Tx, r *row) error {
		pol := r.EffectivePolicy()
		switch {
		case pol == PolicyNever:
			return ErrInput
		case mode == GrantModeRead && pol != PolicyRead:
			return ErrInput
		case mode == GrantModeUse && r.EffectiveKind() != KindAPI && r.Endpoint == "":
			return ErrInput
		}
		now := s.d.Now()
		recipient, a, ok := s.d.Store.TeamAgent(tx, agent)
		if !ok || !recipient.Has(UseScope) || !until.After(now) || until.After(now.Add(maxTTL)) {
			return ErrInput
		}
		g := Grant{Agent: a.Name, Owner: a.Owner, Created: a.Created, Mode: mode, Until: until.UTC()}
		r.Grants = slices.DeleteFunc(r.Grants, func(held Grant) bool { return held.Agent == g.Agent })
		r.Grants = append(r.Grants, g)
		return nil
	}, agent+" ("+mode+" until "+until.UTC().Format(time.RFC3339)+")")
	if err != nil {
		return Credential{}, err
	}
	return normalizeView(out), nil
}

func (s *Service) Revoke(ctx context.Context, p store.Principal, via, id string, version int64, agent string) (Credential, error) {
	if version < 1 || store.ValidAgentName(agent) != nil {
		return Credential{}, ErrInput
	}
	out, err := s.change(ctx, p, via, id, version, "credential.revoke", func(_ kv.Tx, r *row) error {
		old := len(r.Grants)
		r.Grants = slices.DeleteFunc(r.Grants, func(g Grant) bool { return g.Agent == agent })
		if len(r.Grants) == old {
			return ErrAccess
		}
		return nil
	}, agent)
	if err != nil {
		return Credential{}, err
	}
	return normalizeView(out), nil
}

func (s *Service) change(ctx context.Context, p store.Principal, via, id string, version int64, action string,
	update func(kv.Tx, *row) error, targets ...string) (Credential, error) {
	if !idRE.MatchString(id) {
		return Credential{}, ErrInput
	}
	if !CanManage(p) {
		return Credential{}, ErrAccess
	}
	detail := strings.Join(targets, " ")
	result, err := s.commit(ctx, p, via, id, version, action, detail, update)
	if err != nil {
		return Credential{}, err
	}
	s.tell(ctx, p, via, action, detail, id)
	return result, nil
}

func (s *Service) commit(ctx context.Context, p store.Principal, via, id string, version int64, action, detail string,
	update func(kv.Tx, *row) error) (Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.repairAnchor(); err != nil {
		return Credential{}, err
	}
	var out Credential
	var head signedhead.Head
	err := s.d.Store.Storage().UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		current, _, ok := s.d.Store.TeamPrincipal(tx, p)
		if !ok || !CanManage(current) {
			return ErrAccess
		}
		h := s.loadHead(tx)
		if h.Status == signedhead.StatusFailsafe {
			return ErrState
		}
		r := row{Credential: Credential{ID: id}}
		b := tx.Get(bucket, []byte(id))
		switch {
		case version > 0 && !signedhead.Accept(h, id, b):
			return ErrAccess
		case version > 0:
			if json.Unmarshal(b, &r) != nil || r.ID != id {
				return ErrState
			}
			if r.Version != version {
				return ErrConflict
			}
		case len(b) != 0:
			return ErrConflict
		}
		if err := update(tx, &r); err != nil {
			return err
		}
		r.Version++
		r.Updated = s.d.Now().UTC()
		encoded, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if err := tx.Put(bucket, []byte(id), encoded); err != nil {
			return err
		}
		head, err = s.head.CommitFrom(tx, h, map[string][]byte{id: encoded}, nil)
		if err != nil {
			return ErrState
		}
		if err := s.d.Store.AppendAuditTx(raw, events.Event{Actor: current.Name(), Via: via, Action: action, Object: id, Detail: detail}); err != nil {
			return err
		}
		out = r.Credential
		return nil
	})
	if err != nil {
		return Credential{}, err
	}
	if err := s.head.AfterCommit(head); err != nil {
		s.d.Log.ErrorContext(ctx, "could not anchor the team credentials change", "err", err)
		s.pendingAnchor = head
		return Credential{}, ErrAnchorPending
	}
	return out, nil
}

func (s *Service) repairAnchor() error {
	if s.pendingAnchor.Epoch == 0 {
		return nil
	}
	if err := s.head.AfterCommit(s.pendingAnchor); err != nil {
		return ErrAnchorPending
	}
	s.pendingAnchor = signedhead.Head{}
	return nil
}

func (s *Service) tell(ctx context.Context, p store.Principal, via, action, detail, id string) {
	s.mu.Lock()
	bot := s.d.Bot
	lang := s.d.Lang
	s.mu.Unlock()
	if bot != nil {
		text := i18n.T(lang, "%s performed %s on team credential %s via %s", p.Name(), action, id, via)
		if detail != "" {
			text += " (" + detail + ")"
		}
		if err := bot.Send(ctx, text); err != nil {
			s.d.Log.WarnContext(ctx, "could not echo the team credential action")
		}
	}
}

func (s *Service) accessible(r row, a store.Agent) (Grant, bool) {
	for _, g := range r.Grants {
		if g.Agent == a.Name && g.Owner == a.Owner && g.Created.Equal(a.Created) && s.d.Now().Before(g.Until) {
			g.Mode = g.EffectiveMode()
			return g, true
		}
	}
	return Grant{}, false
}

// List returns all items to an owner, and only live, explicitly delegated items to an agent.
func (s *Service) List(p store.Principal) ([]Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.repairAnchor(); err != nil {
		return nil, err
	}
	out := []Credential{}
	err := s.d.Store.Storage().View(func(tx kv.Tx) error {
		current, a, ok := s.d.Store.TeamPrincipal(tx, p)
		manage := CanManage(p) && CanManage(current)
		if !ok || (!manage && (current.Agent == "" || !current.Has(UseScope) || !p.Has(UseScope))) {
			return ErrAccess
		}
		h := s.loadHead(tx)
		if h.Status == signedhead.StatusFailsafe {
			return ErrState
		}
		for id := range h.Head.Entries {
			b := tx.Get(bucket, []byte(id))
			var r row
			if !signedhead.Accept(h, id, b) || json.Unmarshal(b, &r) != nil || r.ID != id {
				s.d.Log.Warn("ignored an unverified team credential")
				continue
			}
			if manage {
				out = append(out, normalizeView(r.Credential))
			} else if grant, ok := s.accessible(r, a); ok {
				out = append(out, Credential{
					ID:       r.ID,
					Name:     r.Name,
					Kind:     r.EffectiveKind(),
					Vault:    r.Vault,
					Username: r.Username,
					URL:      r.URL,
					Note:     r.Note,
					Policy:   r.EffectivePolicy(),
					Version:  r.Version,
					Updated:  r.Updated,
					Grants:   []Grant{grant},
				})
			}
		}
		return nil
	})
	slices.SortFunc(out, func(a, b Credential) int {
		if n := strings.Compare(a.Name, b.Name); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, err
}

// Get returns one credential's metadata for an owner or an authorised agent.
func (s *Service) Get(p store.Principal, id string) (Credential, error) {
	if !idRE.MatchString(id) {
		return Credential{}, ErrInput
	}
	list, err := s.List(p)
	if err != nil {
		return Credential{}, err
	}
	for _, c := range list {
		if c.ID == id {
			return c, nil
		}
	}
	return Credential{}, ErrAccess
}

// History returns recent audited uses, reveals and delegated reads recorded in UsesLog.
func (s *Service) History(p store.Principal, id string, limit int) ([]events.Event, error) {
	if !CanManage(p) {
		return nil, ErrAccess
	}
	if id != "" && !idRE.MatchString(id) {
		return nil, ErrInput
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	f := events.Filter{Limit: limit}
	if id != "" {
		f.Object = id
	}
	es, _, err := s.d.Store.UsesLog().Query(f)
	if err != nil {
		return nil, err
	}
	if es == nil {
		es = []events.Event{}
	}
	return es, nil
}

func (s *Service) AgentChoices() []string {
	names := []string{}
	for _, a := range s.d.Store.Agents("") {
		p, ok := s.d.Store.AccountPrincipal(a.Owner)
		if ok && p.Has(ManageScope) && slices.Contains(a.Wanted(), UseScope) {
			names = append(names, a.Name)
		}
	}
	slices.Sort(names)
	return names
}
