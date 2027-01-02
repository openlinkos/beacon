// Package vault is Beacon's password vault: logins, notes, cards, identities, SSH keys and API
// credentials in personal vaults and shared collections, with folders, favourites, a trash, a
// generator, TOTP codes, Send links encrypted in the browser, import, export and health reports.
//
// Items are sealed with AES-256-GCM under a key derived from master.key; the server can decrypt them,
// because an agent's "use" of a secret needs the server to send it. The rows that decide who may do
// what (items, collections and agents' grants) sit under a signed head anchored in a file beside the
// database, so editing or rolling back the database file cannot widen anyone's access. Every reveal,
// read, use, export and grant commits its audit record before the secret is unsealed.
package vault

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/passwords"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/signedhead"
	"github.com/openlinkos/beacon/internal/store"
)

// UseScope is the scope an agent needs to use or read a secret it has been granted.
const UseScope = "secrets:use"

// Permissions in a collection, weakest first: each gives what the one before it gives, and more. The
// checks ask for what they need (access), not for a rank.
const (
	PermViewWithoutSecrets = "view_without_secrets"
	PermView               = "view"
	PermEdit               = "edit"
	PermManage             = "manage"
)

// Permissions lists the collection permissions, weakest first.
var Permissions = []string{PermViewWithoutSecrets, PermView, PermEdit, PermManage}

// Modes of an agent's grant, weakest first: the four permissions, each by its own name.
const (
	ModeUse    = "use"    // view without secrets: the server sends the secret in an API item's request, and the agent never sees it
	ModeRead   = "read"   // view: the agent may read the item's secrets, giving a reason each time
	ModeEdit   = "edit"   // edit: it also adds, changes, trashes and restores items
	ModeManage = "manage" // manage: it also deletes for good, changes the collection and gives grants to other agents
)

// Modes lists the grants' modes, weakest first.
var Modes = []string{ModeUse, ModeRead, ModeEdit, ModeManage}

var modePerm = map[string]string{ModeUse: PermViewWithoutSecrets, ModeRead: PermView, ModeEdit: PermEdit, ModeManage: PermManage}

// modeAccess is what a grant of mode gives; none for an unknown mode.
func modeAccess(mode string) access { return accessOf(modePerm[mode]) }

// modeOf is the mode that gives exactly a; "" for none.
func modeOf(a access) string {
	for _, m := range Modes {
		if modeAccess(m) == a {
			return m
		}
	}
	return ""
}

// access is what a person or an agent may do with an item or in a collection: the capabilities their
// permission gives, joined over every collection that gives them one, so the strongest of them. Each
// permission holds the ones below it, so a greater access is a stronger one.
type access uint8

const (
	accessSee     access = 1 << iota // sees the item, without its secrets
	accessSecrets                    // reveals and copies its secrets, sees its TOTP codes, downloads its files
	accessEdit                       // adds, changes, trashes and restores items
	accessManage                     // deletes items for good, changes the collection and its members, grants agents

	accessNone access = 0
)

var permAccess = map[string]access{
	PermViewWithoutSecrets: accessSee,
	PermView:               accessSee | accessSecrets,
	PermEdit:               accessSee | accessSecrets | accessEdit,
	PermManage:             accessSee | accessSecrets | accessEdit | accessManage,
}

// accessOf is what perm gives; none for an unknown permission.
func accessOf(perm string) access { return permAccess[perm] }

func (a access) sees() bool       { return a&accessSee != 0 }
func (a access) canSecrets() bool { return a&accessSecrets != 0 }
func (a access) canEdit() bool    { return a&accessEdit != 0 }
func (a access) canManage() bool  { return a&accessManage != 0 }

// permName is the permission that gives exactly a, as people read it; "" for none.
func permName(a access) string {
	switch {
	case a.canManage():
		return PermManage
	case a.canEdit():
		return PermEdit
	case a.canSecrets():
		return PermView
	case a.sees():
		return PermViewWithoutSecrets
	}
	return ""
}

// Limits and windows.
const (
	RecentWindow  = 15 * time.Minute    // how recently a person must have signed in or re-entered their password
	TrashKeep     = 30 * 24 * time.Hour // trashed items are purged after this
	MaxGrant      = 365 * 24 * time.Hour
	historyKeep   = 5
	checkContext  = "beacon/team-credential/key-check/v1"
	tableName     = "team-credentials"
	collectionKey = "c/"
	grantKey      = "g/"
	emergencyKey  = "e/"
	linkKey       = "l/"
)

var (
	ErrNotFound      = errors.New("no such vault item, collection, folder or grant, or it is not shared with you")
	ErrDenied        = errors.New("your permission does not allow this")
	ErrInput         = errors.New("the vault request is invalid")
	ErrConflict      = errors.New("it changed meanwhile; reload it and try again")
	ErrReauth        = errors.New("enter your password again: this needs a recent sign-in")
	ErrPassword      = errors.New("the password is not right")
	ErrRateLimited   = errors.New("too many attempts; wait a few minutes and try again")
	ErrState         = errors.New("the vault cannot be verified or is unavailable")
	ErrAnchorPending = errors.New("the vault change was written to the database; its rollback anchor is awaiting verification")
	ErrUpstream      = errors.New("the configured service could not be reached")
	ErrNotEmpty      = errors.New("items are only in this collection; move or delete them first")
	ErrExposedOff    = errors.New("the exposed-password check is switched off in settings")
	ErrBreachOff     = errors.New("the breach report needs a Have I Been Pwned API key in the vault's settings")
	ErrTooLarge      = errors.New("the file is larger than the vault allows for one attachment")
	ErrStorageFull   = errors.New("the vault's room for attachments is used up; delete some first")
	ErrEmergency     = errors.New("the emergency access is not in a state that allows this; reload it")
	ErrUseOnly       = errors.New("this item is granted to you for use only; reading its secrets needs a read grant")

	bucket      = []byte("team_credentials")
	personal    = []byte("vault_personal")
	grantUsed   = []byte("vault_grant_used") // when each grant was last used, by its id; outside the signed head
	checkKeyRow = []byte("key-check")
	headKey     = []byte("signed-head")
	idRE        = regexp.MustCompile(`^[a-f0-9]{32}$`)
	headerRE    = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]{1,64}$")
	methods     = []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
)

type inputError struct{ msg string }

func (e inputError) Error() string        { return e.msg }
func (e inputError) Is(target error) bool { return target == ErrInput }

// inputErr is ErrInput with a message that says what to put right; it never carries a secret.
func inputErr(msg string) error { return inputError{msg} }

// Refusal is a refusal that tells an agent how to get what it asked for: it is the error Kind (Is),
// and Text says, without a secret, what the agent may do instead and what it would take.
type Refusal struct {
	Kind error
	Text string
}

func (r Refusal) Error() string        { return r.Text }
func (r Refusal) Is(target error) bool { return target == r.Kind }

// notFound is how w is told that an item is not there for it: an agent, with how to get a grant, the same whether
// the item exists or not.
func (w who) notFound() error {
	if w.agent == nil {
		return ErrNotFound
	}
	text := "no item with this id is granted to you: list_secrets (GET /api/v1/vault/items) lists the items you may use or read"
	if w.agent.Directory {
		text += ", and with directory those to ask for, by id, with request_access (POST /api/v1/access-requests)"
	} else {
		text += "; ask for another, by its id or its name, with request_access (POST /api/v1/access-requests), or with directory for the names of what " + w.user + " has"
	}
	return Refusal{Kind: ErrNotFound, Text: text}
}

// lacks refuses w, who holds less than perm on what they asked to change: an agent hears which grant
// that takes.
func (w who) lacks(perm string) error {
	if w.agent == nil {
		return ErrDenied
	}
	return Refusal{Kind: ErrDenied, Text: "this needs " + modeArticle[perm] + " grant there, from whoever manages it, and that your owner, " +
		w.user + ", may do as much there themselves" + w.p.RequestHint()}
}

// lacksVault refuses w, who holds less than perm in the personal vault it takes: an agent hears that its
// owner alone opens it.
func (w who) lacksVault(perm string) error {
	if w.agent == nil {
		return ErrDenied
	}
	return Refusal{Kind: ErrDenied, Text: "this is in the personal vault of your owner, " + w.user + ", its folders and archive included, and needs " +
		modeArticle[perm] + " grant on that vault, from them; an item for a collection you may edit names it in collection_ids" + w.p.RequestHint()}
}

var modeArticle = map[string]string{PermViewWithoutSecrets: "a use", PermView: "a read", PermEdit: "an edit", PermManage: "a manage"}

// personOnly refuses an agent what stays a person's own (store.ErrPersonOnly), as the vault refuses.
func personOnly(p store.Principal) error {
	if err := p.PersonOnly(); err != nil {
		return fmt.Errorf("%w: %w", ErrDenied, err)
	}
	return nil
}

// unreadable refuses w the secrets of an item they see: an agent hears what its grant lets it do with the
// item, and what reading it would take.
func (st *state) unreadable(w who, it *itemRow) error {
	if w.agent == nil {
		return ErrDenied
	}
	text := "this item is granted to you for use only: run_command and write_file put its secrets into a command or a file on a machine " +
		"with secrets, and beacon vault run into a program on your own computer"
	if it.usable() {
		text = "this item is granted to you for use only: use_secret (POST /api/v1/vault/items/" + it.ID + "/use) sends a request with it, also in the body of a sign-in, " +
			"run_command and write_file put it into a command or a file on a machine with secrets, and beacon vault run into a program on your own computer"
	}
	if owner := st.ownerOf(w.agent); owner != nil && !st.itemAccess(*owner, it).canSecrets() {
		return Refusal{Kind: ErrUseOnly, Text: text + "; reading its secrets needs your owner, " + w.user +
			", to see them in the vault, and a read grant from a person who manages the item" + w.p.RequestHint()}
	}
	return Refusal{Kind: ErrUseOnly, Text: text + "; reading its secrets needs a read grant from a person who manages the item" + w.p.RequestHint()}
}

// Bot echoes vault actions to the alert chat.
type Bot interface {
	Send(context.Context, string) error
}

// Groups is where the vault learns people's groups, for collections shared with a group.
type Groups interface {
	GroupsOf(username string) []string
	GroupExists(name string) bool
}

// Deps is what the vault needs.
type Deps struct {
	Store        *store.Store
	AnchorDir    string
	AllowedHosts []string
	ExposedCheck bool // the HIBP range check; off unless an owner switches it on
	Groups       Groups
	Bot          Bot
	Lang         i18n.Lang
	Log          *slog.Logger
	Now          func() time.Time
	RootCAs      *x509.CertPool // nil uses the system trust store
	HIBP         string         // the range API's base address; tests set it
	// TwoFactorCheck lets the reports read 2fa.directory's list of sites that offer two-step login with
	// an authenticator app (TwoFactorDirectory, its address; tests set it); off unless an owner switches
	// it on.
	TwoFactorCheck     bool
	TwoFactorDirectory string
	// BreachKey is Have I Been Pwned's API key for the breach report (none: the report is off);
	// BreachAPI its address (tests set it).
	BreachKey string
	BreachAPI string

	// AttachmentDir holds the attachments' encrypted files; none: "attachments" in AnchorDir.
	AttachmentDir string
	// AttachmentMax is the most one attachment may hold, in bytes (none: DefaultAttachmentMax);
	// AttachmentVaultMax the most a vault's attachments, and its owner's file Sends, may hold together
	// (none: no limit).
	AttachmentMax, AttachmentVaultMax int64

	// SendDir holds file Sends' encrypted files; none: "sends" in AnchorDir. SendFileMax is the largest
	// file a Send may share (none: DefaultSendFileMax).
	SendDir     string
	SendFileMax int64

	// ForwarderBase is the API address of an email forwarding service, by its name, in place of the
	// service's own (forward.go); tests set them.
	ForwarderBase map[string]string

	// OnEmergency, when set, is told of each step of emergency access the people in it hear of by email
	// (emergency.go), once the step is committed, with the context of the request that took it.
	OnEmergency func(ctx context.Context, e EmergencyEvent)
}

// Service is the vault.
type Service struct {
	d    Deps
	aead cipher.AEAD
	head signedhead.Table
	http *http.Client // to the addresses people and agents name in items (use.go)
	web  *http.Client // to the services Beacon knows

	mu            sync.Mutex // serialises the signed head and its anchor
	pendingAnchor signedhead.Head

	smu     sync.RWMutex // guards the settings below and those in d
	allowed map[string]bool

	// lent, when set, is told of the secrets given to a command or a file on a machine (OnLend).
	lent atomic.Pointer[func(machine string, secrets []mask.Secret)]

	limits    *limiter
	verified  sync.Map            // console proof -> time.Time of the last Verify
	totpSeen  sync.Map            // principal key + item -> time.Time of the last audited TOTP look
	emergSeen sync.Map            // principal key + emergency access -> time.Time of the last audited look
	breaches  *passwords.Breaches // the exposed-password check, its answers kept an hour
	tfa       tfaCache            // 2fa.directory's sites, read at most once a day
	admins    []string            // the vault's admins besides the owners (admins.go), under smu
	since     time.Time           // from when the rows of removed people are told apart (names.go)

	places     map[string]LinkPlace // what items may be linked to, by its kind (links.go), under smu
	placeLocks sync.Map             // kind and id of a place -> chan struct{}, full while it is locked (lockPlace)
	placeTime  time.Duration        // the longest anybody waits for a place
	linkMAC    []byte               // of the links' digests
}

// Open opens the vault in Deps.Store, checks the key against the database, migrates the team
// credentials of earlier versions into items, and moves members off permissions earlier builds had.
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
	if d.Groups == nil {
		d.Groups = StoreGroups{Store: d.Store}
	}
	if d.HIBP == "" {
		d.HIBP = "https://api.pwnedpasswords.com"
	}
	if d.BreachAPI == "" {
		d.BreachAPI = "https://haveibeenpwned.com/api/v3"
	}
	if d.TwoFactorDirectory == "" {
		d.TwoFactorDirectory = "https://api.2fa.directory/v3/totp.json"
	}
	if d.AttachmentDir == "" {
		d.AttachmentDir = filepath.Join(d.AnchorDir, "attachments")
	}
	if d.AttachmentMax <= 0 {
		d.AttachmentMax = DefaultAttachmentMax
	}
	if d.SendDir == "" {
		d.SendDir = filepath.Join(d.AnchorDir, "sends")
	}
	if d.SendFileMax <= 0 {
		d.SendFileMax = DefaultSendFileMax
	}
	a, err := secrets.DeriveAEAD(key, "beacon/team-credential/encryption/v1")
	if err != nil {
		return nil, err
	}
	mac, err := secrets.DeriveKey(key, "beacon/team-credential/policy/v1")
	if err != nil {
		return nil, err
	}
	linkMAC, err := secrets.DeriveKey(key, "beacon/vault/link-digest/v1")
	if err != nil {
		return nil, err
	}
	allowed, err := parseAllowedHosts(d.AllowedHosts)
	if err != nil {
		return nil, err
	}
	s := &Service{linkMAC: linkMAC, placeTime: placeTime, d: d, aead: a, allowed: allowed, web: httpClient(d.RootCAs), limits: newLimiter(d.Now)}
	s.http = s.useClient(d.RootCAs)
	s.breaches = &passwords.Breaches{Base: d.HIBP, Client: s.web, Keep: time.Hour, Now: d.Now}
	s.head = signedhead.Table{
		Name: tableName, Bucket: bucket, HeadKey: headKey, SK: func() []byte { return mac },
		Anchor: signedhead.FileAnchor{Dir: d.AnchorDir},
		Alert:  func(msg string) { d.Log.Error("the vault cannot be verified", "reason", msg) },
	}
	if err := s.checkKey(); err != nil {
		return nil, err
	}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	if err := s.migratePermissions(); err != nil {
		return nil, err
	}
	if err := s.markNames(); err != nil {
		return nil, err
	}
	d.Store.KeepNames(s.forgetNames)
	return s, nil
}

// UpdateSettings applies settings saved at run time.
func (s *Service) UpdateSettings(allowedHosts []string, exposedCheck bool, lang i18n.Lang, bot Bot) {
	if s == nil {
		return
	}
	allowed, err := parseAllowedHosts(allowedHosts)
	if err != nil {
		return
	}
	s.smu.Lock()
	s.allowed, s.d.ExposedCheck, s.d.Lang, s.d.Bot = allowed, exposedCheck, lang, bot
	s.smu.Unlock()
}

func (s *Service) groups() Groups {
	s.smu.RLock()
	defer s.smu.RUnlock()
	return s.d.Groups
}

// groupsOf names the groups username is in, read in tx when the Groups can (the store's do): a vault
// transaction holds one of the database's connections, and four requests each waiting there for
// another would wait for ever, and every reader of the database with them.
func (s *Service) groupsOf(tx kv.Tx, username string) []string {
	g := s.groups()
	if in, ok := g.(interface {
		GroupsOfIn(tx kv.ROTx, username string) []string
	}); ok {
		return in.GroupsOfIn(tx, username)
	}
	if g == nil {
		return nil
	}
	return g.GroupsOf(username)
}

func (s *Service) settings() (lang i18n.Lang, bot Bot, exposed bool) {
	s.smu.RLock()
	defer s.smu.RUnlock()
	return s.d.Lang, s.d.Bot, s.d.ExposedCheck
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
		if box := tx.Get(bucket, checkKeyRow); len(box) != 0 {
			p, err := secrets.UnsealValue(s.aead, box, checkContext)
			clear(p)
			if err != nil {
				return ErrState
			}
			return nil
		}
		if h.Status != signedhead.StatusEmpty {
			return ErrState
		}
		box, err := secrets.SealValue(s.aead, []byte(checkContext), checkContext)
		if err != nil {
			return err
		}
		return tx.Put(bucket, checkKeyRow, box)
	})
}

func (s *Service) loadHead(tx kv.Tx) signedhead.LoadResult {
	if tracked, err := s.head.Anchor.Tracks(s.head.Name); err != nil || !tracked {
		s.d.Log.Error("the vault's rollback anchor is absent or unreadable")
		return signedhead.LoadResult{Status: signedhead.StatusFailsafe}
	}
	return s.head.Load(tx)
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

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- who is asking

// who is the principal as revalidated in the transaction that acts.
type who struct {
	cli    string // the command line's actor
	p      store.Principal
	user   string       // the person, or the agent's owner
	agent  *store.Agent // set for an agent
	owner  bool         // administers the vault (administers): manages every collection, and nobody's personal vault
	groups []string
	// direct is a person asking for themselves, who may read the vaults their emergency access opens;
	// never a person measured for their agent or for a grant.
	direct bool
}

func (w who) name() string {
	if w.cli != "" {
		return w.cli
	}
	return w.p.Name()
}

func (w who) person() bool { return w.agent == nil }

func (w who) event(via, action, object, detail string) events.Event {
	if w.cli != "" {
		via = "cli"
	}
	e := events.Event{Actor: w.name(), Via: via, Action: action, Object: object, Detail: detail}
	if w.agent != nil {
		e.OnBehalf = w.user
	}
	return e
}

// resolve revalidates p in tx: a person signed in to the console, or an agent with its token or OAuth
// grant and the secrets:use scope. Anyone else has no vault.
func (s *Service) resolve(tx kv.Tx, p store.Principal) (who, error) {
	current, a, ok := s.d.Store.TeamPrincipal(tx, p)
	if !ok {
		return who{}, ErrDenied
	}
	if current.Agent == "" {
		w := who{p: current, user: current.User, direct: true}
		w.groups = s.groupsOf(tx, current.User)
		w.owner = s.administers(current, w.groups)
		return w, nil
	}
	if !current.Has(UseScope) || !p.Has(UseScope) {
		return who{}, Refusal{Kind: ErrDenied, Text: "your credential does not hold the secrets:use scope, which the vault needs: " +
			"every role but auditor gives it, a custom agent has it when its owner chooses it, and an OAuth sign-in when its consent includes it" + current.RequestHint()}
	}
	return who{p: current, user: current.User, agent: &a, owner: s.administers(current, s.groupsOf(tx, current.User))}, nil
}

// personWho is username as a person, for measuring an agent's access against its owner's.
func (s *Service) personWho(tx kv.Tx, username string) (who, bool) {
	p, ok := s.d.Store.TeamPerson(tx, username)
	if !ok {
		return who{}, false
	}
	w := who{p: p, user: username}
	w.groups = s.groupsOf(tx, username)
	w.owner = s.administers(p, w.groups)
	return w, true
}

// ---- the state a transaction sees

type state struct {
	s      *Service
	tx     kv.Tx
	h      signedhead.LoadResult
	now    time.Time
	lang   i18n.Lang
	items  map[string]*itemRow
	colls  map[string]*Collection
	grants map[string]*Grant
	emerg  map[string]*emergencyRow
	links  map[string]*linkRow
	owners map[string]*who // agents' owners, as people
	people map[string]*store.Account
	ghosts map[string][]string // the people a collection's row names who are not its members (names.go)

	saved []string // the items saved, whose links may be behind now
	put   map[string][]byte
	del   []string
	audit []events.Event
	uses  bool   // the audit records also go to the uses log
	run   string // the agent run the request was for, and why (WithRun)
	why   string
	tells []string
	batch map[string][]string // a bulk action's shared items by action, to echo in one line each (bulk.go)
	notes []EmergencyEvent    // to tell the people of an emergency access by email, once committed (Deps.OnEmergency)
	after []func()            // once the transaction has committed: files to remove
}

func (s *Service) newState(tx kv.Tx) (*state, error) {
	h := s.loadHead(tx)
	if h.Status == signedhead.StatusFailsafe {
		return nil, ErrState
	}
	lang, _, _ := s.settings()
	st := &state{s: s, tx: tx, h: h, now: s.d.Now().UTC(), lang: lang, items: map[string]*itemRow{}, colls: map[string]*Collection{},
		grants: map[string]*Grant{}, emerg: map[string]*emergencyRow{}, links: map[string]*linkRow{}, owners: map[string]*who{}, people: map[string]*store.Account{},
		ghosts: map[string][]string{}, put: map[string][]byte{}}
	for key := range h.Head.Entries {
		switch {
		case strings.HasPrefix(key, collectionKey):
			var c Collection
			if st.verified(key, &c) && c.ID == key[len(collectionKey):] {
				st.members(&c)
				st.colls[c.ID] = &c
			}
		case strings.HasPrefix(key, grantKey):
			var g Grant
			if st.verified(key, &g) && g.ID == key[len(grantKey):] {
				st.grants[g.ID] = &g
			}
		case strings.HasPrefix(key, emergencyKey):
			var r emergencyRow
			if st.verified(key, &r) && r.ID == key[len(emergencyKey):] {
				st.emerg[r.ID] = &r
			}
		case strings.HasPrefix(key, linkKey):
			var l linkRow
			if st.verified(key, &l) && l.ID == key[len(linkKey):] {
				st.links[l.ID] = &l
			}
		}
	}
	return st, nil
}

func (st *state) verified(key string, v any) bool {
	b := st.tx.Get(bucket, []byte(key))
	if !signedhead.Accept(st.h, key, b) || json.Unmarshal(b, v) != nil {
		st.s.d.Log.Warn("ignored an unverified vault row")
		return false
	}
	return true
}

// item loads an item row verified against the head; nil when there is none.
func (st *state) item(id string) *itemRow {
	if it, ok := st.items[id]; ok {
		return it
	}
	if !idRE.MatchString(id) {
		return nil
	}
	if _, named := st.h.Head.Entries[id]; !named {
		return nil
	}
	var it itemRow
	if !st.verified(id, &it) || it.ID != id || it.Schema != schema {
		return nil
	}
	it.Owner = st.bearer(it.Owner, it.Created, it.Updated)
	st.items[id] = &it
	return &it
}

func (st *state) eachItem(fn func(*itemRow)) {
	ids := make([]string, 0, len(st.h.Head.Entries))
	for key := range st.h.Head.Entries {
		if idRE.MatchString(key) {
			ids = append(ids, key)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		if it := st.item(id); it != nil {
			fn(it)
		}
	}
}

func (st *state) save(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	st.put[key] = b
	return nil
}

func (st *state) saveItem(it *itemRow) error {
	st.items[it.ID] = it
	st.saved = append(st.saved, it.ID)
	return st.save(it.ID, it)
}

func (st *state) drop(key string) {
	delete(st.put, key)
	st.del = append(st.del, key)
	if id, ok := strings.CutPrefix(key, grantKey); ok {
		_ = st.tx.Delete(grantUsed, []byte(id))
	}
}

func (st *state) record(e events.Event) { st.audit = append(st.audit, e) }

func (st *state) tell(text string) { st.tells = append(st.tells, text) }

// collAccess is what w may do in collection id: whoever administers the vault manages every collection; a
// member gets what their permissions there give, as a person and through their groups; an agent what its
// grants on the collection give (collHold).
func (st *state) collAccess(w who, id string) access {
	a, _ := st.collHold(w, id)
	return a
}

// collHold is collAccess, with the grant an agent holds it by.
func (st *state) collHold(w who, id string) (access, *Grant) {
	c := st.colls[id]
	if c == nil {
		return accessNone, nil
	}
	if w.agent != nil {
		owner := st.ownerOf(w.agent)
		if owner == nil {
			return accessNone, nil
		}
		return st.byGrants(w, st.collAccess(*owner, id), w.owner, func(g *Grant) bool { return g.Collection == id })
	}
	if w.owner {
		return accessOf(PermManage), nil
	}
	a := accessNone
	for _, m := range c.Members {
		if m.Kind == MemberPerson && m.Name == w.user || m.Kind == MemberGroup && slices.Contains(w.groups, m.Name) {
			a |= accessOf(m.Permission)
		}
	}
	return a, nil
}

// itemAccess is what w may do with an item: the owner of a personal item manages it, and an emergency
// contact whose access is granted may view it; a shared item gives what its collections give together; an
// agent has what its grants give (itemHold).
func (st *state) itemAccess(w who, it *itemRow) access {
	a, _ := st.itemHold(w, it)
	return a
}

// itemHold is itemAccess, with the grant an agent holds it by. An agent that may not edit an item loses it
// with the item's move to the trash, at once.
func (st *state) itemHold(w who, it *itemRow) (access, *Grant) {
	if w.agent != nil {
		owner := st.ownerOf(w.agent)
		if owner == nil {
			return accessNone, nil
		}
		a, g := st.byGrants(w, st.itemAccess(*owner, it), w.owner && it.Owner == "", func(g *Grant) bool {
			switch {
			case g.Personal:
				return it.Owner == g.Owner
			case g.Collection != "":
				return slices.Contains(it.Collections, g.Collection)
			}
			return g.Item == it.ID
		})
		if !it.Deleted.IsZero() && !a.canEdit() {
			return accessNone, nil
		}
		return a, g
	}
	if it.Owner != "" {
		if it.Owner == w.user {
			return accessOf(PermManage), nil
		}
		if w.direct && st.emergencyFor(w.user, it.Owner) != nil {
			return accessOf(PermView), nil
		}
		return accessNone, nil
	}
	a := accessNone
	for _, c := range it.Collections {
		a |= st.collAccess(w, c)
	}
	return a, nil
}

// vaultAccess is what w may do in the personal vault of w.user, its folders and archive included: all, as
// its person; what a grant on it gives, as their agent, whatever its role; nothing, as the command line.
func (st *state) vaultAccess(w who) access {
	a, _ := st.vaultHold(w)
	return a
}

// vaultHold is vaultAccess, with the grant an agent holds it by.
func (st *state) vaultHold(w who) (access, *Grant) {
	switch {
	case w.agent != nil && st.ownerOf(w.agent) != nil:
		return st.byGrants(w, accessOf(PermManage), false, func(g *Grant) bool { return g.Personal })
	case w.agent != nil || w.user == "":
		return accessNone, nil
	}
	return accessOf(PermManage), nil
}

// ownerOf is an agent's owner as a person, measured for the agent; nil when their account is disabled or
// gone, and their agents hold nothing.
func (st *state) ownerOf(a *store.Agent) *who {
	if w, ok := st.owners[a.Owner]; ok {
		return w
	}
	var out *who
	if w, ok := st.s.personWho(st.tx, a.Owner); ok {
		out = &w
	}
	st.owners[a.Owner] = out
	return out
}

// byGrants is what agent w holds where its owner's own permission is within: its live grants that cover the
// place, joined and each capped at within, now. An agent that administers the vault for its owner holds
// within itself, by its role (byRole), with no grant. The grant is the strongest of them, in the mode it
// gives now, and of two as strong the one that lasts longer.
func (st *state) byGrants(w who, within access, byRole bool, covers func(*Grant) bool) (access, *Grant) {
	if byRole {
		return within, nil
	}
	held := accessNone
	var by *Grant
	for _, g := range st.grants {
		if !g.matches(w.agent) || !st.now.Before(g.Until) || !covers(g) {
			continue
		}
		a := modeAccess(g.Mode) & within
		if a == accessNone {
			continue
		}
		if a > held || a == held && g.Until.After(by.Until) {
			best := *g
			best.Mode = modeOf(a)
			held, by = a, &best
		}
	}
	return held, by
}

// ---- transactions

// write runs fn in one transaction with the caller revalidated (nil: Beacon itself), then commits the
// head, the audit records and the anchor, and echoes to the chat.
func (s *Service) write(ctx context.Context, p *store.Principal, fn func(*state, who) error) error {
	return s.writeWith(ctx, func(st *state) (who, error) {
		if p == nil {
			return who{}, nil
		}
		return s.resolve(st.tx, *p)
	}, fn)
}

// writeAs runs fn for the command line: an operator on the server, who manages every collection and
// sees no personal vault.
func (s *Service) writeAs(ctx context.Context, actor string, fn func(*state, who) error) error {
	return s.writeWith(ctx, func(*state) (who, error) { return who{cli: actor, owner: true}, nil }, fn)
}

func (s *Service) writeWith(ctx context.Context, resolve func(*state) (who, error), fn func(*state, who) error) error {
	s.mu.Lock()
	if err := s.repairAnchor(); err != nil {
		s.mu.Unlock()
		return err
	}
	var d done
	err := s.d.Store.Storage().UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		st, err := s.newState(tx)
		if err != nil {
			return err
		}
		w, err := resolve(st)
		if err != nil {
			return err
		}
		if err := st.expected(ctx); err != nil {
			return err
		}
		st.run, st.why = runOf(ctx)
		if err := fn(st, w); err != nil {
			return err
		}
		if err := st.touchGrants(w); err != nil {
			return err
		}
		d, err = st.commit(raw)
		return err
	})
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if err := s.finish(ctx, d); err != nil {
		return err
	}
	s.pushAll(ctx, d.links, d.by)
	return nil
}

// done is what is left to do of a change once its transaction has committed.
type done struct {
	head  signedhead.Head
	tells []string
	notes []EmergencyEvent
	after []func()
	links []string // that the change left behind (links_push.go)
	by    doer     // who made it, as its records say
}

// commit writes the state's changed rows under a new signed head, and its audit records, in the
// transaction it was read in.
func (st *state) commit(raw *sql.Tx) (done, error) {
	s, d := st.s, done{tells: st.tells, notes: st.notes, after: st.after}
	d.links, d.by = st.behind()
	if len(st.put) > 0 || len(st.del) > 0 {
		for k, v := range st.put {
			if err := st.tx.Put(bucket, []byte(k), v); err != nil {
				return done{}, err
			}
		}
		for _, k := range st.del {
			if err := st.tx.Delete(bucket, []byte(k)); err != nil {
				return done{}, err
			}
		}
		var err error
		if d.head, err = s.head.CommitFrom(st.tx, st.h, st.put, st.del); err != nil {
			return done{}, ErrState
		}
	}
	for _, e := range st.audit {
		e.Time, e.Context = st.now, store.VaultRun(e.Context, st.run, st.why)
		if err := s.d.Store.AppendAuditTx(raw, e); err != nil {
			return done{}, err
		}
		if st.uses {
			if err := s.d.Store.UsesLog().AppendTx(raw, &e); err != nil {
				return done{}, err
			}
		}
	}
	return d, nil
}

// finish does what is left of a committed change: files, emails, the anchor and the chat. The caller holds
// s.mu, which finish lets go of.
func (s *Service) finish(ctx context.Context, d done) error {
	for _, fn := range d.after {
		fn()
	}
	if s.d.OnEmergency != nil {
		for _, e := range d.notes {
			s.d.OnEmergency(ctx, e)
		}
	}
	if d.head.Epoch != 0 {
		if err := s.head.AfterCommit(d.head); err != nil {
			s.d.Log.ErrorContext(ctx, "could not anchor the vault change", "err", err)
			s.pendingAnchor = d.head
			s.mu.Unlock()
			return ErrAnchorPending
		}
	}
	s.mu.Unlock()
	s.tellChat(ctx, d.tells)
	return nil
}

// read runs fn in a read-only transaction with the caller revalidated.
func (s *Service) read(p store.Principal, fn func(*state, who) error) error {
	s.mu.Lock()
	err := s.repairAnchor()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.d.Store.Storage().View(func(tx kv.Tx) error {
		// first, as a transaction sees the database as it is when it first reads it: one that began to read before
		// a change was anchored would find the head older than its anchor
		st, err := s.newState(tx)
		if err != nil {
			return err
		}
		w, err := s.resolve(tx, p)
		if err != nil {
			return err
		}
		return fn(st, w)
	})
}

// echo is the chat line for an action on a shared item; personal vaults stay out of the chat. In a
// bulk action (bulk.go) the items' names are gathered by action, for a line each.
func (st *state) echo(w who, action string, it *itemRow, via string) {
	if it != nil && it.Owner != "" {
		return
	}
	name := ""
	if it != nil {
		name = it.Name
	}
	if st.batch != nil {
		st.batch[action] = append(st.batch[action], name)
		return
	}
	st.tell(didWords(st.lang, action, w.name(), name, via))
}

// SetTwoFactorCheck switches the inactive two-step login report on or off, as an owner saved it.
func (s *Service) SetTwoFactorCheck(on bool) {
	if s == nil {
		return
	}
	s.smu.Lock()
	s.d.TwoFactorCheck = on
	s.smu.Unlock()
}

// SetBreachKey sets Have I Been Pwned's API key for the breach report, as an owner saved it.
func (s *Service) SetBreachKey(key string) {
	if s == nil {
		return
	}
	s.smu.Lock()
	s.d.BreachKey = key
	s.smu.Unlock()
}

func (s *Service) breachKey() string {
	s.smu.RLock()
	defer s.smu.RUnlock()
	return s.d.BreachKey
}

// BreachCheckOn reports whether an owner saved a Have I Been Pwned API key for the breach report.
func (s *Service) BreachCheckOn() bool { return s.breachKey() != "" }

// TwoFactorCheckOn reports whether an owner switched the inactive two-step login report on.
func (s *Service) TwoFactorCheckOn() bool {
	s.smu.RLock()
	defer s.smu.RUnlock()
	return s.d.TwoFactorCheck
}

// ExposedCheckOn reports whether an owner switched the exposed-password check on.
func (s *Service) ExposedCheckOn() bool {
	_, _, on := s.settings()
	return on
}
