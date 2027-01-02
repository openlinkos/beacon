// Package store keeps the service's state in one SQL database (a single SQLite file by default):
// alert groups (card, acknowledgement, silence, escalation progress), people's accounts (an
// argon2id hash of each password) and their agents, tokens and OAuth grants (only their SHA-256),
// the machines the SSH channel reaches, the index of SSH sessions, small counters — all in a
// key-value space (internal/kv) with the buckets and keys they always had — and the audit log in
// event tables with a hash chain (internal/events).
// A single process holds the lock file beside the database, which also guarantees a single Feishu
// connection.
package store

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// The buckets, with the names they have had since the bbolt file; the migration copies them as
// they are.
var (
	bucketGroups   = []byte("groups")
	bucketTokens   = []byte("tokens")
	bucketAudit    = []byte("audit") // the events tables replaced it; kept for the migration to read
	bucketMeta     = []byte("meta")
	bucketSilences = []byte("silences")
	bucketMachines = []byte("machines")
	bucketSessions = []byte("sessions")
)

// ErrLocked means another process holds the database (the service is running).
var ErrLocked = errors.New("another process has the database open")

// ErrNotFound is returned for an unknown token or group.
var ErrNotFound = errors.New("not found")

// Group is one alert group and what was done about it.
type Group struct {
	ID                   string                       `json:"id"`
	Key                  string                       `json:"key"`
	Status               string                       `json:"status"` // firing or resolved
	Severity             string                       `json:"severity"`
	OpeningSeverity      string                       `json:"opening_severity,omitempty"`
	Origin               string                       `json:"origin,omitempty"`
	ExerciseRun          string                       `json:"exercise_run,omitempty"`
	Labels               map[string]string            `json:"labels"`
	Common               map[string]string            `json:"common"`
	Annotations          map[string]string            `json:"annotations"`
	Alerts               []Alert                      `json:"alerts"`
	StartsAt             time.Time                    `json:"starts_at"`
	Opened               time.Time                    `json:"opened,omitzero"` // when Beacon began this episode, which can be after it started
	ResolvedAt           time.Time                    `json:"resolved_at,omitzero"`
	Channel              string                       `json:"channel"`                 // the initial chat route that accepted the alert
	ChatRouteID          string                       `json:"chat_route_id,omitempty"` // the destination that accepted the initial chat notification
	ChatRecoveries       []ChatRecovery               `json:"chat_recoveries,omitempty"`
	MessageID            string                       `json:"message_id,omitempty"`
	NotifiedAt           time.Time                    `json:"notified_at,omitzero"` // the escalation clock starts here
	ChannelAt            time.Time                    `json:"channel_at,omitzero"`  // acceptance of the first chat notification
	CardAt               time.Time                    `json:"card_at,omitzero"`
	CardHash             string                       `json:"card_hash,omitempty"`
	Cards                []Card                       `json:"cards,omitempty"` // the recipients' own, without an alert chat; MessageID and Card… are the alert chat's one
	Ack                  *Ack                         `json:"ack,omitempty"`
	PriorAcks            []Ack                        `json:"prior_acks,omitempty"`
	Rises                []Rise                       `json:"rises,omitempty"`         // of this episode
	Joins                []Join                       `json:"joins,omitempty"`         // of this episode
	EscalatesFrom        time.Time                    `json:"escalates_from,omitzero"` // the escalation clock's start, when people were told again without starting it over
	Quiet                bool                         `json:"quiet,omitempty"`         // it fires, or fired, under a silence or inhibited, and nobody was told
	Inhibited            []Inhibited                  `json:"inhibited,omitempty"`     // its firing alerts that another alert inhibits now; with Quiet, all of them
	Repeats              int                          `json:"repeats,omitempty"`       // the notifications of this episode that its notification rule counts (the first, and each repeat)
	RepeatedAt           time.Time                    `json:"repeated_at,omitzero"`    // when the last of them went
	Silence              *Silence                     `json:"silence,omitempty"`
	Buzzed               time.Time                    `json:"buzzed,omitzero"`
	Pushed               time.Time                    `json:"pushed,omitzero"`
	Receipt              string                       `json:"receipt,omitempty"`
	ReceiptAt            time.Time                    `json:"receipt_at,omitzero"`
	Barked               time.Time                    `json:"barked,omitzero"`
	Notifications        []Notification               `json:"notifications,omitempty"`
	Telling              string                       `json:"telling,omitempty"`        // what recipients are told since NotifiedAt: empty for the firing, else a bridge event
	OlderWebhook         bool                         `json:"notify_webhook,omitempty"` // this and the next: only for MoveOlderNotices (older_notices.go)
	OlderNotices         []OlderNotice                `json:"webhook_notices,omitempty"`
	Notes                []Note                       `json:"notes,omitempty"`  // see agents.go
	Agents               []AgentCall                  `json:"agents,omitempty"` // the hooks called to wake agents
	ProbeRuns            []ProbeRun                   `json:"probe_runs,omitempty"`
	PassingCheck         *Verification                `json:"passing_check,omitempty"` // retained independently of the recent probe runs
	Episode              string                       `json:"episode,omitempty"`
	Participation        []Participation              `json:"participation,omitempty"`
	HumanAcknowledgement *OutcomeHumanAcknowledgement `json:"human_acknowledgement,omitempty"`
	Updated              time.Time                    `json:"updated"`

	// MonitorMachines pin the designated enrolments at the start of this episode.
	MonitorMachines []MonitorMachine `json:"monitor_machines,omitempty"`

	// Receipt routing lasts as long as this emergency; pending cancellations also survive refiring.
	ReceiptRouteID        string                 `json:"receipt_route_id,omitempty"`
	ReceiptExpiresAt      time.Time              `json:"receipt_expires_at,omitzero"`
	PushoverCancelID      string                 `json:"pushover_cancel_id,omitempty"`
	PushoverCancelStatus  string                 `json:"pushover_cancel_status,omitempty"`
	PushoverCancellations []PushoverCancellation `json:"pushover_cancellations,omitempty"`
}

// PushoverCancellation stops retries for one accepted emergency on its original route.
type PushoverCancellation struct {
	ID        string    `json:"id"`
	Episode   string    `json:"episode,omitempty"`
	Receipt   string    `json:"receipt"`
	RouteID   string    `json:"route_id"`
	ExpiresAt time.Time `json:"expires_at"`
	RetryAt   time.Time `json:"retry_at,omitzero"`
}

// Card is a group's Feishu card in one recipient's own chat with the app.
type Card struct {
	To        string    `json:"to"`                   // the recipient's open_id
	MessageID string    `json:"message_id,omitempty"` // empty: none of this episode reached them
	RouteID   string    `json:"route_id,omitempty"`   // the app that sent it
	Told      time.Time `json:"told,omitzero"`        // the Group.NotifiedAt it told them of
	At        time.Time `json:"at,omitzero"`          // it was drawn last
	Hash      string    `json:"hash,omitempty"`
	Buzzed    time.Time `json:"buzzed,omitzero"`
	Failed    int       `json:"failed,omitempty"` // tries at sending it, or at buzzing them, that failed in a row
	RetryAt   time.Time `json:"retry_at,omitzero"`
}

// ChatRecovery holds the original Feishu destination and content for a resolved episode.
type ChatRecovery struct {
	At        time.Time       `json:"at"`
	RetryAt   time.Time       `json:"retry_at,omitzero"`
	Episode   string          `json:"episode,omitempty"`
	Channel   string          `json:"channel"`
	RouteID   string          `json:"route_id"`
	To        string          `json:"to,omitempty"`     // the open_id of the recipient whose own card it is
	Failed    int             `json:"failed,omitempty"` // of such a card: tries that failed in a row
	MessageID string          `json:"message_id,omitempty"`
	Card      json.RawMessage `json:"card,omitempty"`
	Text      string          `json:"text,omitempty"`
}

// Alert is one alert in a group.
type Alert struct {
	Fingerprint  string            `json:"fingerprint"`
	Status       string            `json:"status"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     time.Time         `json:"starts_at"`
	GeneratorURL string            `json:"generator_url,omitempty"`
}

// Ack records who acknowledged a group, how and when.
type Ack struct {
	By   string    `json:"by"`
	Via  string    `json:"via"` // feishu, pushover, api, mcp
	Note string    `json:"note,omitempty"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind,omitempty"` // person, agent or unattributed; absent on older records
	From string    `json:"from,omitempty"` // whose acknowledgement it took over, when it replaced someone else's
	// Severity is the alert's when it was acknowledged: a rise above it ends the acknowledgement. Silence is
	// the silence that made it, and ends it too; none for one made by itself. Older records have neither.
	Severity string `json:"severity,omitempty"`
	Silence  string `json:"silence,omitempty"`
	// Run and Reason are the agent run the caller said it acted for, and why (run.go).
	Run    string `json:"run,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// StopsEscalation reports whether the acknowledgement pauses notifications to people (PausesPeople).
func (a *Ack) StopsEscalation() bool { return a != nil && PausesPeople(a.Kind) }

// PausesPeople reports whether an acknowledgement or a silence made by an actor of this kind pauses
// notifications to people. A person's and an agent's do alike. A standalone token's does not, since it says
// of nobody that they have the alert: it is recorded and shown, and people are still notified. An older
// record that names no kind keeps the behaviour it had.
func PausesPeople(kind string) bool { return kind != "unattributed" }

// Notification records a provider submission outcome, independently of human acknowledgement.
type Notification struct {
	At      time.Time `json:"at"`
	Channel string    `json:"channel"`
	Event   string    `json:"event,omitempty"`    // resolved for a recovery update, cancel for an emergency cancellation
	Result  string    `json:"result"`             // ok or failed
	RouteID string    `json:"route_id,omitempty"` // keyed identity of the configuration used for this attempt
}

// Rise is a firing group's severity rising.
type Rise struct {
	At   time.Time `json:"at"`
	From string    `json:"from"`
	To   string    `json:"to"`
}

// Join is other alerts beginning to fire in a firing group: the titles of the first few, and how many.
type Join struct {
	At     time.Time `json:"at"`
	Alerts []string  `json:"alerts"`
	Count  int       `json:"count"`
}

// Inhibited is an alert of a group that another firing alert inhibits (an inhibit rule): nobody is told of it
// while that one fires. By is the fingerprint of the alert that inhibits it, ByLabels its labels and ByGroup
// the alert group it is in.
type Inhibited struct {
	Fingerprint string            `json:"fingerprint"`
	Labels      map[string]string `json:"labels"`
	StartsAt    time.Time         `json:"starts_at"`
	By          string            `json:"by"`
	ByLabels    map[string]string `json:"by_labels"`
	ByGroup     string            `json:"by_group,omitempty"`
}

// SilenceNoEnd is when a silence that lasts until somebody ends it is said to end.
var SilenceNoEnd = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// Silence is the silence created for a group. Kind is who made it, as for an acknowledgement. One
// UntilResolved ends when the alert does, and Until is then the latest it lasts. One that lasts until
// somebody ends it has SilenceNoEnd as its Until.
type Silence struct {
	ID            string    `json:"id"`
	By            string    `json:"by"`
	Until         time.Time `json:"until"`
	UntilResolved bool      `json:"until_resolved,omitempty"`
	Kind          string    `json:"kind,omitempty"` // person, agent or unattributed; absent on older records
}

// Pauses reports whether the silence holds at now and pauses notifications to people (PausesPeople).
func (s *Silence) Pauses(now time.Time) bool {
	return s != nil && PausesPeople(s.Kind) && now.Before(s.Until)
}

// Firing reports whether the group is firing.
func (g *Group) Firing() bool { return g.Status == "firing" }

// Token is an API token. Only the SHA-256 of the secret is kept. Subject is who a machine token speaks
// for: the probe location of a probe:write token, the host of a host:write token, the heartbeat of a
// heartbeat:write token.
//
// SSHKeys are the public keys its holder signs in to the SSH channel with, and MachineAccess the machines
// it may reach there (machine_access.go): all of them, or the ones it names.
//
// Lifetime is how long it was made to last; a renewal (renew.go) gives it a new secret that expires
// Lifetime from now, and the old secret (OldHash) stays valid until OldUntil, so that a client can swap
// its token file without a race. Tokens from before Lifetime was kept get Expires - Created when loaded.
// With the lifetime NoEnd it does not expire (Expired, which alone tells whether it has).
//
// Agent names the agent (principals.go) whose credential the token is: then it has no scopes, machines
// or keys of its own, and may do what the agent may. Via is the OAuth sign-in it was issued through, if any
// (minted.go): the token ends with it, and is held to it.
type Token struct {
	Name      string    `json:"name"`
	Hash      string    `json:"hash"`
	Scopes    []string  `json:"scopes"`
	Subject   string    `json:"subject,omitempty"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"created_by,omitempty"`
	Expires   time.Time `json:"expires"`
	SSHKeys   []SSHKey  `json:"ssh_keys,omitempty"`
	MachineAccess
	Lifetime time.Duration `json:"lifetime,omitempty"`
	Renewed  time.Time     `json:"renewed,omitzero"`
	OldHash  string        `json:"old_hash,omitempty"`
	OldUntil time.Time     `json:"old_until,omitzero"`
	Agent    string        `json:"agent,omitempty"`
	Via      string        `json:"via,omitempty"`
}

// SSHKey is a public key in the authorized_keys form (without its comment) and its SHA256 fingerprint;
// Comment is what whoever added it said it is, and Added when.
type SSHKey struct {
	Key         string    `json:"key"`
	Fingerprint string    `json:"fingerprint"`
	Comment     string    `json:"comment,omitempty"`
	Added       time.Time `json:"added,omitzero"`
	// Via is the credential an agent added its own key with (Principal.Cred), or for a key of another agent
	// the OAuth sign-in it was added through (Store.GrantOf): the key works while that does, and goes with
	// it. None when a person or the command line added it.
	Via string `json:"via,omitempty"`
}

// Has reports whether the token carries scope.
func (t Token) Has(scope string) bool { return slices.Contains(t.Scopes, scope) }

// AuditEntry is one write made through the API, MCP, a card or the command line.
type AuditEntry struct {
	// Seq is the entry's place in the log's hash chain; set on entries read back.
	Seq    uint64    `json:"seq,omitempty"`
	Time   time.Time `json:"time"`
	Actor  string    `json:"actor"`
	Via    string    `json:"via"`
	Action string    `json:"action"`
	Target string    `json:"target,omitempty"`
	// TargetName is what a target that is only an id names now, for whoever may know it: filled in for a
	// reader (bridge.AuditPage), never kept.
	TargetName string `json:"target_name,omitempty"`
	Detail     string `json:"detail,omitempty"`
	// Kube is a request to a Kubernetes cluster through Beacon's proxy, field by field (kube_record.go).
	Kube *KubeRequest `json:"kube,omitempty"`
	// Run is the agent run the caller said it acted for, and Reason why, as given (run.go).
	Run    string `json:"run,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Vault says of an entry about the vault what its detail holds: VaultShared, VaultPersonal or VaultOpen.
	Vault string `json:"-"`
	// Machine and Session are where a secret of the vault was used: the machine a command or a file had it
	// on, and the session that did.
	Machine string `json:"machine,omitempty"`
	Session string `json:"session,omitempty"`
}

// Store is the state in the SQL database.
type Store struct {
	db      kv.SQL
	audit   *events.Log
	uses    *events.Log
	cmds    *events.Log // commands run on machines (ssh_records.go)
	moves   *events.Log // files moved to and from machines (ssh_records.go)
	now     func() time.Time
	dialect events.Dialect

	mu      sync.RWMutex         // the token cache
	tokenMu sync.Mutex           // token mutations versus RefreshTokens; VerifyToken does not take it
	tokens  map[string]Token     // by hash
	retired map[string]time.Time // hashes of revoked and replaced secrets, until when (retired.go)
	recheck func() bool          // read a cached token again before accepting it (recheck.go)

	auditFailed    atomic.Pointer[func(AuditEntry, error)] // audit_failure.go
	twoFactor      atomic.Pointer[twoFactorKey]            // twofactor.go
	machineLogins  atomic.Pointer[machineLoginKey]         // machine_logins.go
	inputKey       atomic.Pointer[cipher.AEAD]             // inputs.go
	holdMu         sync.Mutex
	holds          map[string]int              // what may not move now, by how often it is held (holds.go)
	signIns        *events.Log                 // signins.go
	securityEvents *events.Log                 // security_events.go
	ceremonies     atomic.Int64                // when ended WebAuthn ceremonies were last cleared (webauthn.go)
	keptMu         sync.Mutex                  // one write at a time of an alert's records (kept.go)
	kept           atomic.Pointer[keptChanges] // what the database refused of them
	pruned         atomic.Bool                 // the database's log holds what a retention run deleted (Forget)
	keepers        []NameKeeper                // who else keeps records under names (names.go)
}

// Options is how the database is opened: SQLite at Path, or PostgreSQL at DSN.
type Options struct {
	// Driver is "sqlite" (the default) or "postgres".
	Driver string
	// Path is the SQLite database file.
	Path string
	// DSN is the PostgreSQL connection string, read from the file the configuration names
	// (storage.dsn_file); it never appears in logs or errors.
	DSN string
	// StatementTimeout bounds each PostgreSQL statement; 15s by default, zero turns it off.
	StatementTimeout time.Duration
}

// Open opens or creates the SQLite database at path; it fails with ErrLocked when another process
// holds it.
func Open(path string) (*Store, error) {
	return OpenWith(Options{Path: path})
}

// OpenWith opens or creates the database the options name: SQLite at Path (the default) or
// PostgreSQL at DSN.
func OpenWith(o Options) (*Store, error) {
	s, db, err := openBackend(o, false)
	if err != nil {
		return nil, err
	}
	if err := s.load(db, o); err != nil {
		return nil, err
	}
	if err := s.seedAccessRules(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.dropCommandRules(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.SimplifyAccessRules(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// OpenReadWith is OpenRead with the options named.
func OpenReadWith(o Options) (*Store, error) {
	s, db, err := openBackend(o, true)
	if err != nil {
		return nil, err
	}
	if err := s.load(db, o); err != nil {
		return nil, err
	}
	return s, nil
}

// openBackend opens the database the options name and the store that will sit on it, with its
// event logs open (read-only logs read the tables the service made).
func openBackend(o Options, ro bool) (*Store, kv.SQL, error) {
	var db kv.SQL
	var dialect events.Dialect
	switch strings.ToLower(strings.TrimSpace(o.Driver)) {
	case "", "sqlite":
		if o.Path == "" {
			return nil, nil, errors.New("no database path")
		}
		if err := os.MkdirAll(filepath.Dir(o.Path), 0o700); err != nil {
			return nil, nil, err
		}
		sq, err := kv.OpenSQLite(kv.SQLiteOptions{Path: o.Path, ReadOnly: ro})
		if err != nil {
			if errors.Is(err, kv.ErrLocked) {
				return nil, nil, fmt.Errorf("open %s: %w", o.Path, ErrLocked)
			}
			return nil, nil, fmt.Errorf("open %s: %w", o.Path, err)
		}
		db, dialect = sq, events.SQLite
	case "postgres":
		pg, err := kv.OpenPostgres(kv.PostgresOptions{DSN: o.DSN, StatementTimeout: o.StatementTimeout, ReadOnly: ro})
		if err != nil {
			return nil, nil, err
		}
		db, dialect = pg, events.PostgreSQL
	default:
		return nil, nil, fmt.Errorf("storage driver %q: sqlite or postgres", o.Driver)
	}
	s := &Store{db: db, now: time.Now, tokens: map[string]Token{}, retired: map[string]time.Time{}, dialect: dialect}
	var write *sql.DB
	if !ro {
		write = db.WriteHandle()
	}
	eo := events.Options{Dialect: dialect, Now: s.now}
	audit, err := events.Open(db.Handle(), write, "audit_events", eo)
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	uses, err := events.Open(db.Handle(), write, "secret_uses", eo)
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	lo := eo
	lo.Listed = true
	if s.cmds, err = events.Open(db.Handle(), write, "ssh_commands", lo); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	if s.moves, err = events.Open(db.Handle(), write, "ssh_transfers", eo); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	signIns, err := events.Open(db.Handle(), write, "sign_ins", eo)
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	s.audit, s.uses, s.signIns = audit, uses, signIns
	if s.securityEvents, err = events.Open(db.Handle(), write, "security_events", lo); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	return s, db, nil
}

// load reads the tokens into memory, as every open does.
func (s *Store) load(db kv.SQL, _ Options) error {
	s.pruned.Store(true) // by a run before this start, for all that is known: Forget looks once
	return db.View(func(tx kv.Tx) error {
		tx.Range(bucketTokens, kv.Range{}, func(_, v []byte) bool {
			var t Token
			if json.Unmarshal(v, &t) == nil {
				if t.Lifetime == 0 { // from before the lifetime was kept
					t.Lifetime = t.Expires.Sub(t.Created)
				}
				s.tokens[t.Hash] = t
			}
			return true
		})
		fillTokens(tx, s.tokens)
		s.retired = readRetired(tx)
		return nil
	})
}

// Storage is the SQL database under the store, for the checks the command line runs.
func (s *Store) Storage() kv.SQL { return s.db }

// Forget ends a retention run: what the run deleted, or one before it, leaves the database's
// write-ahead log too. It reports whether nothing of it is left there; the next run tries again.
func (s *Store) Forget(ctx context.Context) (bool, error) {
	if !s.pruned.Swap(false) {
		return true, nil
	}
	done, err := s.db.EmptyLog(ctx)
	if !done {
		s.pruned.Store(true)
	}
	return done, err
}

// deleted notes that a retention run deleted n records.
func (s *Store) deleted(n int, err error) (int, error) {
	if n > 0 {
		s.pruned.Store(true)
	}
	return n, err
}

// Close closes the database, folding the WAL into the file.
func (s *Store) Close() error { return s.db.Close() }

// SetClock sets the store's clock, which stamps what it writes; a nil clock is the real one.
// Tests that hold an environment's time still give the store that environment's clock, so what
// it stamps matches the rest.
func (s *Store) SetClock(now func() time.Time) {
	if now == nil {
		now = time.Now
	}
	s.now = now
	s.audit.SetClock(now)
	s.uses.SetClock(now)
	s.cmds.SetClock(now)
	s.moves.SetClock(now)
	s.signIns.SetClock(now)
	s.securityEvents.SetClock(now)
}

// SetCheckpointInterval sets how often each log's chain is signed, from the next record on; 24h when d is
// not above 0.
func (s *Store) SetCheckpointInterval(d time.Duration) {
	for _, l := range []*events.Log{s.audit, s.uses, s.cmds, s.moves, s.signIns, s.securityEvents} {
		l.SetCheckpointInterval(d)
	}
}

// RefreshTokens re-reads every token from the database into the in-memory cache, replacing what it
// held. The cache is what open filled: a single process owns it, but the two instances of a
// primary/standby pair share the database, and the standby's snapshot would not know the tokens
// the primary made while it held the lead — so the service refreshes when it takes over, and on a
// schedule while it waits. A failed read leaves the table it held, so a blip does not refuse every
// token.
func (s *Store) RefreshTokens() error {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	tokens := map[string]Token{}
	var retired map[string]time.Time
	err := s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketTokens, kv.Range{}, func(_, v []byte) bool {
			var t Token
			if json.Unmarshal(v, &t) == nil {
				if t.Lifetime == 0 { // from before the lifetime was kept
					t.Lifetime = t.Expires.Sub(t.Created)
				}
				tokens[t.Hash] = t
			}
			return true
		})
		fillTokens(tx, tokens)
		retired = readRetired(tx)
		return nil
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.tokens, s.retired = tokens, retired
	s.mu.Unlock()
	return nil
}

// SetWriteGuard runs fn at the start of every write transaction (the HA lease check). SQLite
// ignores it; PostgreSQL and the event logs take it.
func (s *Store) SetWriteGuard(fn func(context.Context, *sql.Tx) error) {
	fn = guardErrors(fn)
	type guarded interface {
		SetWriteGuard(func(context.Context, *sql.Tx) error)
	}
	if g, ok := s.db.(guarded); ok {
		g.SetWriteGuard(fn)
	}
	s.audit.SetGuard(fn)
	s.uses.SetGuard(fn)
	s.cmds.SetGuard(fn)
	s.moves.SetGuard(fn)
	s.signIns.SetGuard(fn)
	s.securityEvents.SetGuard(fn)
}

// ---- Groups

// Group returns the group with id.
func (s *Store) Group(id string) (Group, bool) {
	var g Group
	var ok bool
	_ = s.view(func(tx kv.Tx) error {
		if v := tx.Get(bucketGroups, []byte(id)); v != nil {
			ok = json.Unmarshal(v, &g) == nil
		}
		return nil
	})
	return g, ok
}

// PutGroup saves g.
func (s *Store) PutGroup(g Group) error {
	return s.PutGroupWithOutcome(g, nil)
}

// PutGroupWithOutcome updates the alert group and its current or preceding outcome in one transaction.
func (s *Store) PutGroupWithOutcome(g Group, outcome *IncidentOutcome) error {
	return s.update(func(tx kv.Tx) error {
		return s.putGroupWithOutcome(tx, g, outcome)
	})
}

func (s *Store) putGroupWithOutcome(tx kv.Tx, g Group, outcome *IncidentOutcome) error {
	if outcome != nil {
		if err := putOutcome(tx, *outcome); err != nil {
			return err
		}
	}
	return s.putGroup(tx, g)
}

func (s *Store) putGroup(tx kv.Tx, g Group) error {
	g.Updated = s.now().UTC()
	b, err := json.Marshal(g)
	if err != nil {
		return err
	}
	return tx.Put(bucketGroups, []byte(g.ID), b)
}

// PutGroupAndAudit saves a group change, its resolved outcome if present, and its audit entry.
func (s *Store) PutGroupAndAudit(g Group, outcome *IncidentOutcome, e AuditEntry) error {
	return s.updateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if err := s.putGroupWithOutcome(tx, g, outcome); err != nil {
			return err
		}
		return s.AppendAuditTx(raw, events.Event{
			Time: e.Time, Actor: e.Actor, Via: e.Via, Action: e.Action, Object: e.Target, Detail: e.Detail,
		})
	})
}

// Groups returns every group, firing ones first, then the newest first.
func (s *Store) Groups() []Group {
	var out []Group
	_ = s.view(func(tx kv.Tx) error {
		tx.Range(bucketGroups, kv.Range{}, func(_, v []byte) bool {
			var g Group
			if json.Unmarshal(v, &g) == nil {
				out = append(out, g)
			}
			return true
		})
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Firing() != out[j].Firing() {
			return out[i].Firing()
		}
		return out[i].StartsAt.After(out[j].StartsAt)
	})
	return out
}

// ---- Tokens

// Scopes are the token scopes. PeopleScopes also work through human and delegated identities.
var Scopes = []string{"status:read", "alerts:write", "incidents:write", "maintenance:write",
	"machines:ssh", "machines:write", "sessions:read", "config:write", "accounts:write", "secrets:use", "alerts:report", "kubernetes:access",
	AuditScope, RaiseScope,
	"probe:write", "host:write", "heartbeat:write", "metrics:read", "alerts:send", "changes:write"}

// SubjectScopes need a subject: the gateway labels everything written with it, and a heartbeat token
// writes only its own heartbeat.
var SubjectScopes = []string{"probe:write", "host:write", "heartbeat:write"}

var (
	tokenNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	subjectRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
)

// TokenPrefix starts every token, the mark of a Beacon token, so a leaked one is easy to recognise and to
// search for. It outlived the old command names on purpose: tokens already issued keep working.
const TokenPrefix = "lbt_"

// secretBytes is the random part of a secret: 32 bytes (256 bits), 52 base32 characters after the
// prefix, 56 in all.
const secretBytes = 32

// newSecret makes a secret: the prefix, then the random bytes in lower-case base32 without padding.
func newSecret(prefix string) (string, error) {
	raw := make([]byte, secretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)), nil
}

func hashToken(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// CreateToken makes a token and returns its secret, which is not stored and cannot be shown again.
func (s *Store) CreateToken(name string, scopes []string, ttl time.Duration, by string) (string, Token, error) {
	return s.CreateSubjectToken(name, "", scopes, ttl, by)
}

// CreateSubjectToken is CreateToken for a token that speaks for subject (see Token).
func (s *Store) CreateSubjectToken(name, subject string, scopes []string, ttl time.Duration, by string) (string, Token, error) {
	return s.createToken(name, subject, scopes, ttl, by, false, nil)
}

// createToken makes a token, replacing one of the same name with replace (as RevokeToken would, in the
// same transaction: the secrets replaced are retired), and writes what record gives in that transaction.
func (s *Store) createToken(name, subject string, scopes []string, ttl time.Duration, by string, replace bool,
	record func(old *Token, t Token) []AuditEntry) (string, Token, error) {
	if !tokenNameRe.MatchString(name) {
		return "", Token{}, fmt.Errorf("token name %q: use lower case letters, digits, dots, dashes and underscores", name)
	}
	if len(scopes) == 0 {
		return "", Token{}, errors.New("a token needs at least one scope")
	}
	for _, sc := range scopes {
		if !slices.Contains(Scopes, sc) {
			return "", Token{}, fmt.Errorf("unknown scope %q; scopes are %s", sc, strings.Join(Scopes, ", "))
		}
		if slices.Contains(SubjectScopes, sc) && subject == "" {
			return "", Token{}, fmt.Errorf("scope %s needs a subject (the location, host or heartbeat the token writes as; beacon enroll makes such tokens)", sc)
		}
	}
	if subject != "" && !subjectRe.MatchString(subject) {
		return "", Token{}, fmt.Errorf("subject %q: use lower case letters, digits and dashes", subject)
	}
	if err := checkTTL(ttl); err != nil {
		return "", Token{}, err
	}
	secret, err := newSecret(TokenPrefix)
	if err != nil {
		return "", Token{}, err
	}
	now := s.now().UTC()
	t := Token{Name: name, Hash: hashToken(secret), Scopes: slices.Clone(scopes), Subject: subject, Created: now, CreatedBy: by, Lifetime: ttl,
		MachineAccess: NamedAccess()} // no machine until it is given some
	t.Expires = t.lasts(now)
	b, _ := json.Marshal(t)
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	var old *Token
	var gone []string
	until := now.Add(RetiredFor)
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		old, gone = nil, nil
		if v := tx.Get(bucketTokens, []byte(name)); v != nil {
			if !replace {
				return fmt.Errorf("a token named %q exists; revoke it first", name)
			}
			var was Token
			if err := json.Unmarshal(v, &was); err != nil {
				return err
			}
			old, gone = &was, retiredHashes(was, now)
			// the machine may still send the secret it had until it takes the new one (retired.go)
			if err := retire(tx, now, until, gone...); err != nil {
				return err
			}
			if err := deleteLinks(tx, func(l AccountLink) bool { return l.Maker == "token:"+name }); err != nil {
				return err
			}
			if err := dropKeys(tx, "token:"+name); err != nil {
				return err
			}
			if _, err := dropSubject(tx, "token:"+name); err != nil { // the new token reaches no machine until given some
				return err
			}
		}
		if err := tx.Put(bucketTokens, []byte(name), b); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(old, t))
		}
		return nil
	})
	if err != nil {
		return "", Token{}, err
	}
	s.mu.Lock()
	if old != nil {
		delete(s.tokens, old.Hash)
	}
	s.tokens[t.Hash] = t
	s.mu.Unlock()
	s.noteRetired(until, gone...)
	return secret, t, nil
}

// Tokens lists the tokens by name, without those whose OAuth sign-in ended (minted.go).
func (s *Store) Tokens() []Token {
	s.mu.RLock()
	out := make([]Token, 0, len(s.tokens))
	minted := false
	for _, t := range s.tokens {
		out = append(out, t)
		minted = minted || t.Via != ""
	}
	s.mu.RUnlock()
	if minted {
		out = s.withSignIn(out)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// RevokeToken deletes the token called name, with the links it made.
func (s *Store) RevokeToken(name string) error {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	var hash string
	var gone []string
	now := s.now()
	until := now.Add(RetiredFor)
	err := s.db.Update(func(tx kv.Tx) error {
		v := tx.Get(bucketTokens, []byte(name))
		if v == nil {
			return ErrNotFound
		}
		var t Token
		if err := json.Unmarshal(v, &t); err != nil {
			return err
		}
		hash, gone = t.Hash, retiredHashes(t, now)
		return deleteToken(tx, t, now)
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.tokens, hash)
	s.mu.Unlock()
	s.noteRetired(until, gone...)
	return nil
}

// deleteToken takes a token out of the store with what it made and what goes with it.
func deleteToken(tx kv.Tx, t Token, now time.Time) error {
	if err := tx.Delete(bucketTokens, []byte(t.Name)); err != nil {
		return err
	}
	if err := retire(tx, now, now.Add(RetiredFor), retiredHashes(t, now)...); err != nil { // its holder may still send it (retired.go)
		return err
	}
	// the invitations and reset links it made go with it, so that a later token of the same name
	// does not inherit them
	if err := deleteLinks(tx, func(l AccountLink) bool { return l.Maker == "token:"+t.Name }); err != nil {
		return err
	}
	if _, err := dropSubject(tx, "token:"+t.Name); err != nil { // so that a later token of the same name does not inherit its rules
		return err
	}
	return dropKeys(tx, "token:"+t.Name) // the keys an agent added with this token go with it
}

// UpdateToken changes the token called name with change, which cannot alter its name, hash or expiry.
// The token is read from the database inside the write, so a revoke that landed on another instance
// of a pair is not written back from a stale cache.
func (s *Store) UpdateToken(name string, change func(*Token) error) (Token, error) {
	return s.updateToken(name, func(_ kv.Tx, t *Token) error { return change(t) })
}

func (s *Store) updateToken(name string, change func(kv.Tx, *Token) error) (Token, error) {
	return s.updateTokenRecorded(name, change, nil)
}

func (s *Store) updateTokenRecorded(name string, change func(kv.Tx, *Token) error, record Record[Token]) (Token, error) {
	return s.changeToken(name, func(tx kv.Tx, t *Token) error {
		lifetime, expires := t.Lifetime, t.Expires
		err := change(tx, t)
		t.Lifetime, t.Expires = lifetime, expires
		return err
	}, record)
}

// changeToken is updateTokenRecorded for a change that may alter the token's expiry too (SetTokenLifetimeRecorded).
func (s *Store) changeToken(name string, change func(kv.Tx, *Token) error, record Record[Token]) (Token, error) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	var t Token
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		v := tx.Get(bucketTokens, []byte(name))
		if v == nil {
			return ErrNotFound
		}
		if err := json.Unmarshal(v, &t); err != nil {
			return err
		}
		var before Token
		if err := json.Unmarshal(v, &before); err != nil {
			return err
		}
		if t.Agent == "" { // its machine access is its own rule's (access_rules.go)
			t.MachineAccess = directAccess(tx, "token:"+name)
			before.MachineAccess = t.clone()
		}
		if t.Lifetime == 0 {
			t.Lifetime = t.Expires.Sub(t.Created)
		}
		hash := t.Hash
		if err := change(tx, &t); err != nil {
			return err
		}
		t.Name, t.Hash = name, hash
		if t.Agent == "" { // an agent's token reaches what its agent does
			t.MachineAccess = t.normal()
			if err := t.check(); err != nil {
				return err
			}
			if !sameAccess(before.MachineAccess, t.MachineAccess) {
				if err := putDirectAccess(tx, "token:"+name, t.MachineAccess, s.now().UTC()); err != nil {
					return err
				}
			}
		}
		stored := t
		stored.MachineAccess = MachineAccess{}
		b, err := json.Marshal(stored)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketTokens, []byte(name), b); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(before, t))
		}
		return nil
	})
	if err != nil {
		return Token{}, err
	}
	s.mu.Lock()
	s.tokens[t.Hash] = t
	s.mu.Unlock()
	return t, nil
}

// TokenBySSHKey returns the unexpired token holding the key with this SHA256 fingerprint.
func (s *Store) TokenBySSHKey(fingerprint string) (Token, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.tokens {
		for _, k := range t.SSHKeys {
			if k.Fingerprint == fingerprint && !t.Expired(s.now()) {
				return t, true
			}
		}
	}
	return Token{}, false
}

// VerifyToken returns the token whose secret this is, if it exists and has not expired. The secret a
// renewal replaced is still accepted during its grace period (renew.go).
func (s *Store) VerifyToken(secret string) (Token, bool) {
	if !strings.HasPrefix(secret, TokenPrefix) {
		return Token{}, false
	}
	h := hashToken(secret)
	s.mu.RLock()
	t, ok := s.tokens[h]
	if !ok {
		t, ok = s.byOldHash(h)
	}
	recheck := s.recheck
	s.mu.RUnlock()
	if ok && recheck != nil && recheck() {
		t, ok = s.rechecked(t, h)
	}
	if !ok || t.Expired(s.now()) || t.Via != "" && len(s.withSignIn([]Token{t})) == 0 {
		return Token{}, false
	}
	return t, true
}

// ---- Silences

// Matcher matches a label: equal (or, with IsEqual false, not equal) to Value, or matching it as a regular
// expression (anchored) when IsRegex.
type Matcher struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	IsRegex bool   `json:"isRegex"`
	IsEqual bool   `json:"isEqual"`
}

// Matches reports whether a label's value v matches m.
func (m Matcher) Matches(v string) bool {
	ok := v == m.Value
	if m.IsRegex {
		re := matcherRe(m.Value)
		ok = re != nil && re.MatchString(v)
	}
	return ok == m.IsEqual
}

// matcherRes are the matchers' regular expressions, compiled once: the router asks of every alert and
// every silence every few seconds.
var matcherRes sync.Map

func matcherRe(value string) *regexp.Regexp {
	if re, ok := matcherRes.Load(value); ok {
		return re.(*regexp.Regexp)
	}
	re, err := regexp.Compile("^(?:" + value + ")$")
	if err != nil {
		re = nil
	}
	matcherRes.Store(value, re)
	return re
}

// SilenceRecord is a silence: alerts matching every matcher are not delivered between StartsAt and EndsAt.
type SilenceRecord struct {
	ID        string    `json:"id"`
	Matchers  []Matcher `json:"matchers"`
	StartsAt  time.Time `json:"startsAt"`
	EndsAt    time.Time `json:"endsAt"`
	CreatedBy string    `json:"createdBy"`
	Comment   string    `json:"comment"`
	// Kind is who made one that mutes: person or agent; none on older records, which were a person's.
	Kind string `json:"kind,omitempty"`
	// RecordOnly marks a silence that is kept and listed but mutes nothing, so that people are still notified
	// of what it matches: a token's (PausesPeople), and those of maintenance no person planned. An agent's was
	// one too until agents' silences muted, hence its name in the record.
	RecordOnly bool `json:"byAgent,omitempty"`
	// UntilResolved is the id of the alert group whose end ends the silence; EndsAt is then the latest it lasts.
	// Empty for one that lasts a set time.
	UntilResolved string `json:"untilResolved,omitempty"`
}

// Endless reports whether the silence lasts until somebody ends it (SilenceNoEnd).
func (s SilenceRecord) Endless() bool { return !s.EndsAt.Before(SilenceNoEnd) }

// Persons reports whether a person made the silence.
func (s SilenceRecord) Persons() bool { return !s.RecordOnly && s.Kind != "agent" }

// Covers reports whether every matcher of s matches labels, as the router decides; a silence without
// matchers covers nothing.
func (s SilenceRecord) Covers(labels map[string]string) bool {
	for _, m := range s.Matchers {
		if !m.Matches(labels[m.Name]) {
			return false
		}
	}
	return len(s.Matchers) > 0
}

// keepSilences is how long an ended silence stays listed.
const keepSilences = 7 * 24 * time.Hour

// PutSilence stores a silence (new or changed) and forgets silences that ended long ago.
func (s *Store) PutSilence(r SilenceRecord) error {
	b, _ := json.Marshal(r)
	cutoff := s.now().Add(-keepSilences)
	return s.db.Update(func(tx kv.Tx) error {
		if _, err := tx.NextSequence(bucketMaintenanceRevision); err != nil {
			return err
		}
		var old [][]byte
		tx.Range(bucketSilences, kv.Range{}, func(k, v []byte) bool {
			var x SilenceRecord
			if json.Unmarshal(v, &x) == nil && x.EndsAt.Before(cutoff) {
				old = append(old, bytesClone(k))
			}
			return true
		})
		for _, k := range old {
			_ = tx.Delete(bucketSilences, k)
		}
		return tx.Put(bucketSilences, []byte(r.ID), b)
	})
}

// SilenceRecords lists the stored silences, the newest first.
func (s *Store) SilenceRecords() []SilenceRecord {
	var out []SilenceRecord
	_ = s.db.View(func(tx kv.Tx) error {
		out = statusRecords[SilenceRecord](tx, bucketSilences)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].StartsAt.After(out[j].StartsAt) })
	return out
}

// ---- Machines

// Machine is a machine the SSH channel reaches. Address is host:port, or ConnectorAddress for a machine
// that connects out to the channel itself (see connector.go); User is the account there, which is also
// the principal of the certificates Beacon signs; HostKey is the key pinned when the machine was added,
// in the authorized_keys form (empty for a connector machine whose key is not learned yet). HostKeys are
// all the host keys the machine offered when Beacon asked it for one of each kind, HostKey among them, in
// the authorized_keys form one a line, so that no other record is made for the machine with another of
// its keys (machine_alias.go); empty for a machine registered before Beacon asked for them all, and for a
// connector machine until its connector has carried the question. ConnectorKey is the public key a
// connector machine signs in with, and ConnectorFingerprint its SHA256 fingerprint. Gateway, when set, is
// the machine Beacon reaches it through (machine_gateway.go): Address is then where the gateway connects
// to, in the gateway's own network. Protocol is ProtocolTelnet for a Telnet device, which has no host key
// (machine_protocol.go); none for a machine reached over SSH.
type Machine struct {
	Name                 string    `json:"name"`
	Address              string    `json:"address"`
	Gateway              string    `json:"gateway,omitempty"`
	Protocol             string    `json:"protocol,omitempty"`
	User                 string    `json:"user"`
	HostKey              string    `json:"host_key"`
	HostKeys             string    `json:"host_keys,omitempty"`
	Critical             bool      `json:"critical,omitempty"`
	Note                 string    `json:"note,omitempty"`
	Added                time.Time `json:"added"`
	AddedBy              string    `json:"added_by,omitempty"`
	ConnectorKey         string    `json:"connector_key,omitempty"`
	ConnectorFingerprint string    `json:"connector_fingerprint,omitempty"`
	MetadataVersion      int64     `json:"metadata_version,omitempty"`
	HistoryStart         int64     `json:"history_start,omitempty"`
	LegacyHistory        bool      `json:"legacy_history,omitempty"` // history began after the enrolment

	// Accounts, Platform, Labels and Groups are the machine's assets (assets.go): its accounts, User
	// first; linux or other; labels; the machine groups it sits in.
	Accounts []MachineAccount  `json:"accounts,omitempty"`
	Platform string            `json:"platform,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	Groups   []string          `json:"groups,omitempty"`
	// Databases are the ports behind the machine that speak a database's protocol, whose forwards have
	// their statements recorded (assets.go); none declared, the well-known ports are.
	Databases []MachineDatabase `json:"databases,omitempty"`
}

// MachineName is what a machine may be called: its host name, as probe locations are.
var MachineName = subjectRe

// PutMachine adds or replaces a machine as given, for fixtures: unlike RegisterMachine it does not refuse
// another machine's second record.
func (s *Store) PutMachine(m Machine) error {
	return s.db.Update(func(tx kv.Tx) error {
		return s.startMachineHistory(tx, &m, "registered", "")
	})
}

// Machine returns the machine called name.
func (s *Store) Machine(name string) (Machine, bool) {
	m, err := s.FindMachine(name)
	return m, err == nil
}

// FindMachine is Machine for whoever has to tell a machine that is not there (ErrNotFound) from one that could not
// be read.
func (s *Store) FindMachine(name string) (Machine, error) {
	var m Machine
	err := s.db.View(func(tx kv.Tx) (err error) {
		m, err = machineIn(tx, name)
		return err
	})
	return m, err
}

// Machines lists the machines by name.
func (s *Store) Machines() []Machine {
	out, _ := s.FindMachines()
	return out
}

// FindMachines is Machines for whoever has to tell that there are none from that they could not be read.
func (s *Store) FindMachines() ([]Machine, error) {
	var out []Machine
	err := s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketMachines, kv.Range{}, func(_, v []byte) bool {
			var m Machine
			if json.Unmarshal(v, &m) == nil {
				out = append(out, m)
			}
			return true
		})
		return nil
	})
	return out, err
}

// DeleteMachine removes the machine called name.
func (s *Store) DeleteMachine(name string) error { return s.DeleteMachineIf(name, nil) }

// DeleteMachineIf removes the machine called name when check, given the machine as it is in the same
// transaction, says it may be: its error is returned and nothing is removed. A machine other machines go
// through is not removed (ErrGatewayInUse).
func (s *Store) DeleteMachineIf(name string, check func(Machine) error) error {
	return s.db.Update(func(tx kv.Tx) error {
		m, err := machineIn(tx, name)
		if err != nil {
			return err
		}
		if check != nil {
			if err := check(m); err != nil {
				return err
			}
		}
		if err := s.unheld(MachineHold(name)); err != nil {
			return err
		}
		if err := checkGatewayInUse(tx, name); err != nil {
			return err
		}
		if _, err := dropMachineLogins(tx, name, nil); err != nil {
			return err
		}
		if err := tx.Delete(bucketMachineConnectivity, []byte(name)); err != nil {
			return err
		}
		// its collector's record and its own collection configuration go with it; its host token is the
		// caller's to revoke (sshgate)
		if err := tx.Delete(bucketMachineCollectors, []byte(name)); err != nil {
			return err
		}
		if err := tx.Delete(bucketCollection, collectionKey(CollectionMachine, name)); err != nil {
			return err
		}
		return tx.Delete(bucketMachines, []byte(name))
	})
}

// ---- SSH sessions

// EvidenceState describes the evidence Beacon captured for a session. A missing value means the
// session predates evidence tracking.
type EvidenceState string

const (
	EvidenceCapturing    EvidenceState = "capturing"
	EvidenceComplete     EvidenceState = "complete"
	EvidenceTruncated    EvidenceState = "truncated"
	EvidenceUnavailable  EvidenceState = "unavailable"
	EvidenceMetadataOnly EvidenceState = "metadata_only"
)

// SessionRecord indexes one session on a machine: a command, a shell, a file transfer or a forwarded
// port, through the SSH channel or a tool. Its recording and transcript are files; Recording names them
// relative to the recordings directory, without the extension.
type SessionRecord struct {
	ID         string    `json:"id"`
	Agent      string    `json:"agent"`                // display name of the actor (historical field name)
	Principal  string    `json:"principal,omitempty"`  // user:NAME, agent:NAME or token:NAME
	Credential string    `json:"credential,omitempty"` // key:FINGERPRINT, token:NAME, grant:ID or connect:ID (a connection token)
	Via        string    `json:"via"`                  // ssh, mcp or api
	Address    string    `json:"address,omitempty"`    // where the client connected to Beacon from, an IP; none for what Beacon starts itself
	Machine    string    `json:"machine"`
	Kind       string    `json:"kind"` // exec, shell, sftp, subsystem, forward or file
	Command    string    `json:"command,omitempty"`
	Started    time.Time `json:"started"`
	Ended      time.Time `json:"ended,omitzero"`
	Exit       *int      `json:"exit,omitempty"`
	Commands   int       `json:"commands,omitempty"`
	BytesIn    int64     `json:"bytes_in"`
	BytesOut   int64     `json:"bytes_out"`
	Recording  string    `json:"recording,omitempty"`
	// PTY says whether the session had a terminal; nil on sessions recorded before Beacon kept it.
	PTY *bool `json:"pty,omitempty"`
	// Registration is the machine's enrolment at capture. It is absent on older recordings.
	MachineRegistration string `json:"machine_registration,omitempty"`
	// Gateway is the machine the session reached its machine through (Machine.Gateway); none when Beacon
	// reached it at its address or through its connector.
	Gateway string `json:"gateway,omitempty"`
	// Protocol is telnet for a session on a Telnet device (a shell, or a command run at its prompt);
	// none for SSH. SignedInAs is the device's user Beacon signed in to it as, with the login it keeps
	// for the account (machine_logins.go); none when Beacon typed no login (a person typed it, or the
	// device asked for none).
	Protocol   string `json:"protocol,omitempty"`
	SignedInAs string `json:"signed_in_as,omitempty"`
	// Critical says the machine was critical (core) when the session started.
	Critical bool `json:"critical,omitempty"`
	// Cluster, Namespace, Pod and Container say where a session in a Kubernetes pod ran: an exec, an
	// attach or a port-forward through Beacon's proxy (package kube), whose Machine is then
	// ClusterTarget(Cluster) and whose Kind is kube_exec, kube_attach or kube_port_forward.
	Cluster   string `json:"cluster,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Pod       string `json:"pod,omitempty"`
	Container string `json:"container,omitempty"`

	RecordingState  EvidenceState `json:"recording_state,omitempty"`
	TranscriptState EvidenceState `json:"transcript_state,omitempty"`
	// Stopped says Beacon closed the session itself, and why: StoppedRecordingLimit,
	// StoppedRecordingFailed, StoppedUnread, StoppedInterrupted or StoppedTerminated (by StoppedBy, for StopReason);
	// blocked on sessions whose command a command rule refused, before command rules were removed.
	Stopped    string `json:"stopped,omitempty"`
	StoppedBy  string `json:"stopped_by,omitempty"`
	StopReason string `json:"stop_reason,omitempty"`

	// Account is the machine's account the session signed in as; empty on sessions from before
	// machines had several. Job is the job it ran for; Risk is high when a command rule flagged one
	// of its commands, before command rules were removed.
	Account string `json:"account,omitempty"`
	Job     string `json:"job,omitempty"`
	Risk    string `json:"risk,omitempty"`

	// Participants are the people who joined the session through a share while it ran, each time they
	// joined.
	Participants []SessionParticipant `json:"participants,omitempty"`

	// Database is what Beacon read of a forwarded port's database protocol, on a forward to a database
	// port: set as the forward ends.
	Database *ForwardDatabase `json:"database,omitempty"`

	// Run is the agent run the client said the session was for, and Reason why, as given (run.go).
	Run    string `json:"run,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Diffs counts the file diffs sealed beside the recording (DiffName), for the files the session
	// changed.
	Diffs int `json:"diffs,omitempty"`
}

// DiffName is the name of the session's nth file diff (from 1), beside its recording.
func (r SessionRecord) DiffName(n int) string {
	if r.Recording == "" || n < 1 {
		return ""
	}
	return r.Recording + "." + strconv.Itoa(n) + ".diff"
}

// ForwardDatabase is what Beacon read of a forward to a database: the protocol it read it as, the user
// and the database the client signed in to, how many statements it recorded, and why that is not all of
// them (Unrecorded): it stopped reading before the forward ended, and the statements after that point are
// not recorded, or it could not write some down.
type ForwardDatabase struct {
	Kind       string `json:"kind"` // the engine: postgres, mysql, sqlserver, mongodb or redis
	User       string `json:"user,omitempty"`
	Name       string `json:"name,omitempty"`
	Statements int    `json:"statements"`
	Unrecorded string `json:"unrecorded,omitempty"`
}

// Why not all of a forward's statements are recorded (ForwardDatabase.Unrecorded).
const (
	// UnrecordedEncrypted: the client and the server agreed on TLS (or GSSAPI encryption).
	UnrecordedEncrypted = "encrypted"
	// UnrecordedCompressed: a MySQL client and server agreed on the compressed protocol.
	UnrecordedCompressed = "compressed"
	// UnrecordedUnknown: the bytes were not the protocol expected on that port.
	UnrecordedUnknown = "unknown_protocol"
	// UnrecordedTooLarge: a message to read whole was over the inspector's limit (1 MiB; a statement is
	// recorded cut instead).
	UnrecordedTooLarge = "too_large"
	// UnrecordedDropped: the inspector fell behind the connection and was dropped.
	UnrecordedDropped = "dropped"
	// UnrecordedWriteFailed: some statements could not be written to the store, twice in a row; those
	// before and after are recorded.
	UnrecordedWriteFailed = "write_failed"
)

// SessionParticipant is a person who joined a shared live session: through which share, whether they
// could type in it (Mode type) or only watch it (watch), and when they joined and left.
type SessionParticipant struct {
	Name      string    `json:"name"`
	Principal string    `json:"principal"`
	Share     string    `json:"share"`
	Mode      string    `json:"mode"`
	Joined    time.Time `json:"joined"`
	Left      time.Time `json:"left,omitzero"`
}

// StoppedTerminated is the Stopped of a session someone ended (Gate.Terminate).
const StoppedTerminated = "terminated"

// StoppedInterrupted is the Stopped of a session that was open when Beacon stopped: closed by it, or,
// when it was killed, ended by its next start.
const StoppedInterrupted = "interrupted"

// StoppedRecordingLimit is the Stopped of a session closed when its recording reached its cap.
const StoppedRecordingLimit = "recording_limit"

// StoppedRecordingFailed is the Stopped of a session closed when its recording could not be written.
const StoppedRecordingFailed = "recording_failed"

// StoppedUnread is the Stopped of a connection to a database whose login Beacon keeps, closed when Beacon
// could not read what came next (ForwardDatabase.Unrecorded says why): nothing on it runs unrecorded.
const StoppedUnread = "unread"

// PutSession stores a session record. IDs begin with the start time, so they sort by it.
func (s *Store) PutSession(r SessionRecord) error {
	b, _ := json.Marshal(r)
	return s.db.Update(func(tx kv.Tx) error {
		if tx.Get(bucketSessions, []byte(r.ID)) == nil {
			if err := inSessionOrder(tx, r.ID, r.Started); err != nil {
				return err
			}
		}
		return tx.Put(bucketSessions, []byte(r.ID), b)
	})
}

// Session returns the session with id.
func (s *Store) Session(id string) (SessionRecord, bool) {
	var r SessionRecord
	var ok bool
	_ = s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketSessions, []byte(id)); v != nil {
			ok = json.Unmarshal(v, &r) == nil
		}
		return nil
	})
	return r, ok
}

// SessionsOf returns the sessions with these ids that are there, by id, in one read.
func (s *Store) SessionsOf(ids []string) map[string]SessionRecord {
	out := make(map[string]SessionRecord, len(ids))
	_ = s.db.View(func(tx kv.Tx) error {
		for _, id := range ids {
			if _, had := out[id]; had {
				continue
			}
			var r SessionRecord
			if v := tx.Get(bucketSessions, []byte(id)); v != nil && json.Unmarshal(v, &r) == nil {
				out[id] = r
			}
		}
		return nil
	})
	return out
}

// Sessions returns up to limit sessions for which keep returns true (nil keeps all), the newest first.
func (s *Store) Sessions(limit int, keep func(SessionRecord) bool) []SessionRecord {
	var out []SessionRecord
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketSessions, kv.Range{Reverse: true}, func(_, v []byte) bool {
			if len(out) >= limit {
				return false
			}
			var r SessionRecord
			if json.Unmarshal(v, &r) == nil && (keep == nil || keep(r)) {
				out = append(out, r)
			}
			return true
		})
		return nil
	})
	return out
}

// SessionsStartedBefore lists sessions that started before t, oldest first, without deleting them.
func (s *Store) SessionsStartedBefore(t time.Time) []SessionRecord {
	var out []SessionRecord
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketSessions, kv.Range{}, func(_, v []byte) bool {
			var r SessionRecord
			if err := json.Unmarshal(v, &r); err != nil {
				return true
			}
			if !r.Started.Before(t) {
				return false
			}
			out = append(out, r)
			return true
		})
		return nil
	})
	return out
}

// DeleteSession removes the session with id.
func (s *Store) DeleteSession(id string) error {
	err := s.db.Update(func(tx kv.Tx) error {
		return tx.Delete(bucketSessions, []byte(id))
	})
	if err == nil {
		s.pruned.Store(true)
	}
	return err
}

// ---- Audit

// Audit records an entry; the oldest beyond the retention are pruned by PruneAudit, which the
// service runs on a schedule (the old cap of 10,000 is gone).
func (s *Store) Audit(e AuditEntry) error {
	if e.Time.IsZero() {
		e.Time = s.now().UTC()
	}
	_, err := s.audit.Append(events.Event{
		Time: e.Time, Actor: e.Actor, Via: e.Via, Action: e.Action, Object: e.Target, Detail: e.Detail, Context: contextOf(e),
	})
	if err != nil {
		s.reportAuditFailure(e, err)
	}
	return err
}

// AppendAuditTx appends an audit event in the same write transaction as the recorded change.
func (s *Store) AppendAuditTx(tx *sql.Tx, e events.Event) error {
	return s.audit.AppendTx(tx, &e)
}

// AuditLog returns the latest entries, newest first.
func (s *Store) AuditLog(limit int) []AuditEntry {
	if limit <= 0 {
		limit = 100
	}
	out, _, _ := s.AuditQuery(AuditFilter{Limit: limit})
	return out
}

// AuditFilter narrows an AuditQuery: empty strings and zero times leave that part open.
type AuditFilter struct {
	Actor, Action, Target string
	Exclude               []string // actions to leave out
	From, To              time.Time
	Limit, Offset         int
	Run, Alert            string // the entries of one agent run, and of every run for an alert group (run.go)
	// Machine is a machine's name, or ClusterTarget or DatabaseTarget: the entries about it and those of what
	// was done on it, as onMachine tells them.
	Machine string
	// Person is a person, with their agents. Text is a part of the target or of the detail, where Hides
	// does not hide the detail; entries whose target is one of Targets match it too.
	Person, Text string
	Targets      []string
	Hides        []events.Hidden
	Seqs         []uint64 // entries that match the text all the same
	// Resume reads the entries written after the one with the sequence After, in the order they were
	// written: what a reader that comes back has not seen.
	Resume bool
	After  uint64
	MaxSeq uint64 // none written after it (0: any)
}

func (f AuditFilter) events() events.Filter {
	out := events.Filter{
		Actor: f.Actor, Action: f.Action, Object: f.Target, From: f.From, To: f.To,
		Limit: f.Limit, Offset: f.Offset, NotActions: f.Exclude,
		Person: f.Person, Text: f.Text, TextObjects: f.Targets, TextHides: f.Hides, TextSeqs: f.Seqs, MaxSeq: f.MaxSeq,
	}
	if out.ContextHolds = ofRun(f.Run, f.Alert); len(out.ContextHolds) > 0 {
		out.ContextEnd = kubeBody
	}
	if f.Machine != "" {
		out.Any = onMachine(f.Machine)
	}
	if f.Resume {
		out.Recorded, out.MinSeq = true, f.After+1
	}
	return out
}

// kubeBody begins the body of a request to a cluster in its entry's context. It is what someone sent, an
// object with a field or a label called run perhaps, which is not the entry's, and not for every reader.
const kubeBody = `"body":`

// onMachine selects the entries about a machine and those of what was done on it: with an action of the
// bastion's whose target is a machine, since an agent, a person or a token may have the same name, and the
// uses of a secret of the vault there. A cluster's and a database's target is nobody else's name.
func onMachine(name string) []events.Filter {
	there := []events.Filter{{ActionPrefix: "vault.", ContextHolds: []string{contextField("machine", name)}}}
	if strings.Contains(name, ":") {
		return append(there, events.Filter{Object: name})
	}
	for _, prefix := range []string{"machine_", "ssh_", "telnet_", "connection_token_"} {
		there = append(there, events.Filter{Object: name, ActionPrefix: prefix, NotActions: []string{"ssh_key_add", "ssh_key_remove"}})
	}
	return there
}

// AuditTargets returns the targets of the entries f selects with one of actions, each once with each
// action (only Action and Target are set).
func (s *Store) AuditTargets(ctx context.Context, f AuditFilter, actions []string) ([]AuditEntry, error) {
	q := f.events()
	q.Actions = actions
	got, err := s.audit.Objects(ctx, q)
	out := make([]AuditEntry, 0, len(got))
	for _, e := range got {
		out = append(out, AuditEntry{Action: e.Action, Target: e.Object})
	}
	return out, err
}

// AuditQuery returns the entries matching f, newest first, and how many match in all.
func (s *Store) AuditQuery(f AuditFilter) ([]AuditEntry, int, error) {
	got, total, err := s.audit.Query(f.events())
	if err != nil {
		return nil, 0, err
	}
	out := make([]AuditEntry, 0, len(got))
	for _, e := range got {
		out = append(out, entryOf(e))
	}
	return out, total, nil
}

// AuditEvents returns the audit log's records as the chain keeps them, with their hashes, for f
// (newest first unless f.Ascending): what a reader needs to check the chain.
func (s *Store) AuditEvents(f events.Filter) ([]events.Event, int, error) { return s.audit.Query(f) }

// AuditWhere returns the audit entries f selects (Object is the target), in f's order, as far as
// f's limit.
func (s *Store) AuditWhere(f events.Filter) ([]AuditEntry, error) {
	f.Uncounted = true
	got, _, err := s.audit.Query(f)
	if err != nil {
		return nil, err
	}
	out := make([]AuditEntry, 0, len(got))
	for _, e := range got {
		out = append(out, entryOf(e))
	}
	return out, nil
}

// AuditDetails returns the entries whose action begins with prefix and whose detail holds f.Text, of those
// that f selects otherwise: the newest first, from before the entry with the number before (0: from the
// newest), at most limit.
func (s *Store) AuditDetails(f AuditFilter, prefix string, before uint64, limit int) ([]AuditEntry, error) {
	q := f.events()
	q.DetailContains, q.Text, q.TextObjects, q.TextHides, q.TextSeqs = f.Text, "", nil, nil, nil
	q.ActionPrefix, q.Recorded, q.Limit, q.Offset = prefix, false, limit, 0
	if before > 0 {
		q.MaxSeq = before - 1
	}
	return s.AuditWhere(q)
}

// SessionsStarted returns the sessions that started at from or after and before to, for which keep
// returns true (nil keeps all), in the order of their start and then their id, at most limit. A list cut
// at limit holds every session that started in the same second as its last one.
func (s *Store) SessionsStarted(from, to time.Time, limit int, keep func(SessionRecord) bool) []SessionRecord {
	var out []SessionRecord
	_ = s.db.View(func(tx kv.Tx) error {
		// ids begin with the second their connection opened, which can be a second before the session's
		// start
		start := []byte(from.Add(-2 * time.Second).UTC().Format("20060102-150405"))
		stop := ""
		tx.Range(bucketSessions, kv.Range{Start: start}, func(k, v []byte) bool {
			second := string(k[:min(len(k), 15)])
			if stop != "" && second > stop {
				return false
			}
			var r SessionRecord
			if json.Unmarshal(v, &r) != nil {
				return true
			}
			if !r.Started.Before(to) && second > to.UTC().Format("20060102-150405") {
				return false // keys sort by the second they began
			}
			if r.Started.Before(from) || !r.Started.Before(to) || keep != nil && !keep(r) {
				return true
			}
			out = append(out, r)
			if len(out) >= limit && stop == "" {
				stop = r.Started.UTC().Add(2 * time.Second).Format("20060102-150405")
			}
			return true
		})
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Started.Equal(out[j].Started) {
			return out[i].Started.Before(out[j].Started)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Result is what a chain verification found (events.Result): how much it walked, where it got
// to, and — with an error — where the chain broke.
type Result = events.Result

// VerifyAudit walks the audit chain from the checkpoint that anchors the records still present
// and checks every hash and checkpoint signature; PruneAudit keeps that possible.
func (s *Store) VerifyAudit() (events.Result, error) { return s.audit.Verify() }

// VerifyAuditSince verifies from the checkpoint at seq onwards.
func (s *Store) VerifyAuditSince(seq uint64) (events.Result, error) { return s.audit.VerifySince(seq) }

// AuditCheckpoints lists the audit chain's checkpoints, oldest first.
func (s *Store) AuditCheckpoints() ([]events.Checkpoint, error) { return s.audit.Checkpoints() }

// CheckpointAudit writes a checkpoint of the audit chain now (one is written on the interval as
// records arrive, and before the backup takes its copy).
func (s *Store) CheckpointAudit() (events.Checkpoint, error) { return s.audit.Checkpoint() }

// PruneAudit removes the audit entries older than retention, keeping the chain verifiable, and
// reports how many went.
func (s *Store) PruneAudit(retention time.Duration) (int, error) {
	return s.deleted(s.audit.Prune(retention))
}

// UsesLog is the event log the secret uses will go in (the vault's packages); the table and its
// chain are made here so the storage is one piece.
func (s *Store) UsesLog() *events.Log { return s.uses }

// ---- Counters and settings

// Add adds n to the counter key and returns the new value.
func (s *Store) Add(key string, n int64) int64 {
	var v int64
	_ = s.db.Update(func(tx kv.Tx) error {
		if cur := tx.Get(bucketMeta, []byte(key)); len(cur) == 8 {
			v = int64(binary.BigEndian.Uint64(cur))
		}
		v += n
		buf := make([]byte, 8)
		binary.BigEndian.PutUint64(buf, uint64(v))
		return tx.Put(bucketMeta, []byte(key), buf)
	})
	return v
}

// Counter returns the counter key.
func (s *Store) Counter(key string) int64 { return s.Add(key, 0) }

// SetTime stores a time under key; the zero time deletes it.
func (s *Store) SetTime(key string, t time.Time) error {
	return s.db.Update(func(tx kv.Tx) error {
		if t.IsZero() {
			return tx.Delete(bucketMeta, []byte("t:"+key))
		}
		return tx.Put(bucketMeta, []byte("t:"+key), []byte(t.UTC().Format(time.RFC3339Nano)))
	})
}

// Time returns the time stored under key, or the zero time.
func (s *Store) Time(key string) time.Time {
	var t time.Time
	_ = s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketMeta, []byte("t:"+key)); v != nil {
			t, _ = time.Parse(time.RFC3339Nano, string(v))
		}
		return nil
	})
	return t
}

// SwapString stores v under key and returns what was there before ("" for nothing).
func (s *Store) SwapString(key, v string) (string, error) {
	var old string
	err := s.db.Update(func(tx kv.Tx) error {
		old = string(tx.Get(bucketMeta, []byte("s:"+key)))
		return tx.Put(bucketMeta, []byte("s:"+key), []byte(v))
	})
	return old, err
}

// bytesClone keeps a key a Range walk handed out, for use after the walk.
func bytesClone(b []byte) []byte { return append([]byte(nil), b...) }
