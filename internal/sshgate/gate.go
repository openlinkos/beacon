// Package sshgate is the SSH channel: agents reach the machines Beacon knows with the tools they already
// use (ssh, scp, sftp, rsync, port forwarding) or with the MCP and REST tools, and never hold a key.
// Beacon signs a certificate valid for a few minutes for every connection to a machine, which trusts only
// Beacon's certificate authority, and records every session: asciicast v3 for replay, and a transcript
// that breaks an interactive shell into commands with their exit status.
//
// It does not judge what runs. Reviewing commands is the agents' business, done by their own harness;
// people see every session, echoed to the alert chat, and can pause the channel.
package sshgate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/metrics"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
	"github.com/openlinkos/beacon/internal/web/link"
)

// Poster sends a plain message to the alert chat.
type Poster interface {
	Send(ctx context.Context, text string) error
}

// Deps are what the channel needs. Bot and Metrics may be nil.
type Deps struct {
	Store   *store.Store
	HostKey ssh.Signer // the channel's own host key, which agents' ssh clients pin
	CA      ssh.Signer // signs the certificates machines accept
	// SourceAddresses, when set, go into every certificate as its source-address option (CIDRs), so a
	// certificate works only from Beacon's own addresses.
	SourceAddresses []string
	Dir             string        // where recordings and transcripts are kept (Files' default)
	Keep            time.Duration // how long sessions are kept
	// ConnectivityEvery is how often Beacon checks every machine's SSH on its own: zero for every five
	// minutes, negative for never (ssh.connectivity_check). ConnectivityAll has it check each of a
	// machine's accounts, not only its default (ssh.connectivity_accounts: all).
	ConnectivityEvery time.Duration
	ConnectivityAll   bool
	// Files is where recordings and transcripts are kept: DirFiles under Dir (the default), or an
	// S3-compatible bucket an HA pair shares (ssh.recordings: s3 in the configuration).
	Files   Files
	Bot     Poster
	Lang    i18n.Lang
	Metrics *metrics.Metrics
	Log     *slog.Logger
	Now     func() time.Time
	// Dial connects to machines; nil uses a net.Dialer. Tests replace it.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// LocalMachines lets whoever may add a machine add one at a loopback or link-local address, as
	// beacon on the host may (machine_writes.go). Tests whose machines listen on loopback set it; the
	// service never does.
	LocalMachines bool
	// PublicAddress (host:port) is where agents and connector machines reach the channel; it goes into
	// the setup machine add prints for a machine behind NAT. May be empty.
	PublicAddress string
	// Pages builds the signed links to sessions' pages, where people replay them; nil: no links.
	Pages *link.Pages
}

// Gate is the SSH channel.
type Gate struct {
	d   Deps
	key ssh.Signer // the throwaway key every certificate is issued for
	// testSetupScript stands in for what a setup runs as root (setup.go), so that tests never touch the
	// machine they run on.
	testSetupScript func(store.Machine) string
	// testCollector stands in for the commands a collector's installation runs on a machine (collector.go),
	// for the same reason.
	testCollector func(step string, args []string) string

	mu   sync.Mutex
	open map[uint64]tracked // what is open on the channel: agent connections, tool calls
	// parts are the sessions and forwarded ports inside an agent's connection, and whoever watches or
	// joined a live session, so that access that ends closes each while the rest goes on.
	parts map[uint64]tracked
	seq   atomic.Uint64
	adm   *admission // the SSH port's limits before sign-in, and the audit of refused connections
	echo  *echoer

	connectors *connectorSet // machines behind NAT connected out to the channel (connector.go)
	live       liveSet       // the sessions open now, for watchers (live.go)
	jobs       jobSet        // the jobs running now (jobs.go)
	// coll is what the machines' collectors need (collector.go); nil until SetCollectors.
	coll      atomic.Pointer[CollectorDeps]
	savedRuns sync.Mutex // starts one run of a saved job at a time (schedules.go, alertjobs.go)
	// itemNames are the names of the vault's items a reader sees (SetItemNames).
	itemNames atomic.Pointer[func(store.Principal) map[string]string]
	// vault is where kept logins may come from (login_links.go).
	vault  atomic.Pointer[vault.Service]
	visits visitSet // the file manager's visits open now (filevisit.go)
	filing filing   // the sessions open here, not on record as ended yet (ending.go)

	cfgMu    sync.RWMutex
	leaderMu sync.Mutex
	leader   func() bool // nil means always leader (no HA)
	diffMu   sync.Mutex  // counting the diffs of finished sessions on their records (filechange.go)
}

// Actor is who uses the channel: Name as the audit log names it (a person, "person / agent", or a token's
// name), how (ssh, mcp, api, console or cli), and Key, the principal (store.Principal.Key) whose access
// is checked afresh each time; none for the command line. Run and Reason are the agent run the caller
// said it acts for and why (store.ValidRun, store.CleanReason), which its sessions and records keep.
type Actor struct {
	Name   string
	Via    string
	Key    string
	Cred   string // the credential it came with: token:NAME, grant:ID, key:FINGERPRINT or connect:ID (a connection token); none for the console and the command line
	Run    string
	Reason string
	// Address is the IP the client connected to Beacon from, which the sessions it opens keep.
	Address string
	// As is the principal as it came with the request, with the credential the vault checks itself
	// (login_links.go); none for the command line and for what Beacon does later.
	As *store.Principal
}

// Errors the API and MCP turn into answers. They are wrapped with details.
var (
	ErrDisabled    = errors.New("the SSH channel is not configured")
	ErrPaused      = errors.New("access to machines is paused")
	ErrStandby     = errors.New("this instance is the standby; tools run on the primary")
	ErrNoMachine   = errors.New("no such machine")
	ErrForbidden   = errors.New("you may not reach the machine")
	ErrUnreachable = errors.New("the machine cannot be reached")
	// ErrAuthRefused is a machine that answered, with its pinned host key, but refused Beacon's
	// certificate for the account: the account does not exist there, or its sshd does not trust
	// Beacon's certificate authority for it.
	ErrAuthRefused = errors.New("the machine refused the account's certificate")
	ErrExists      = errors.New("a machine with this name exists")
	ErrBadInput    = errors.New("bad input")
	ErrNoFile      = errors.New("no such file")
	ErrNotRegular  = errors.New("not a regular file")
	ErrBinary      = errors.New("the file is binary")
	ErrTooLarge    = errors.New("the file is too large")
	ErrChanged     = errors.New("the file changed since it was read")
	ErrNoMatch     = errors.New("old_string is not in the file")
	ErrAmbiguous   = errors.New("old_string occurs more than once")
	ErrNoSession   = errors.New("no such session")
	// ErrDenied is work the access rules do not allow: an account on a machine the principal reaches
	// that no rule lets it use.
	ErrDenied = errors.New("access rules do not allow this")
	// ErrTelnet is work on a Telnet device other than its shell and commands: it has no files, and takes
	// no forwards (telnet.go).
	ErrTelnet = errors.New("the machine is a Telnet device, where only a shell and commands work")

	ErrEvidenceUnavailable = errors.New("cannot start an SSH session while its evidence cannot be stored")
	ErrRecordingLimit      = errors.New("the session reached its recording limit and Beacon closed it")
	ErrRecordingFailed     = errors.New("the session's recording could not be written, and Beacon closed it")
)

// AddMachineDocs is the guide's section on making a machine's accounts trust Beacon's certificates,
// which ErrAuthRefused points to.
const AddMachineDocs = "https://beacon.openlinkos.com/guide/machines#add-a-machine"

// PauseKey is where the start of a pause is stored; zero when the channel runs.
const PauseKey = "ssh_paused"

const certValidity = 5 * time.Minute

// New creates the channel.
func New(d Deps) (*Gate, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Dial == nil {
		var nd net.Dialer
		d.Dial = nd.DialContext
	}
	if d.Files == nil {
		d.Files = DirFiles{Dir: d.Dir}
	}
	k, err := newKey()
	if err != nil {
		return nil, err
	}
	g := &Gate{d: d, key: k, open: map[uint64]tracked{}, parts: map[uint64]tracked{}, adm: newAdmission(), connectors: &connectorSet{by: map[string]*connector{}},
		live: liveSet{by: map[string]*liveSession{}}, jobs: jobSet{by: map[string]*runningJob{}},
		visits: visitSet{by: map[visitKey]*fileVisit{}}}
	g.echo = &echoer{g: g, pending: map[string]*batch{}}
	if m := d.Metrics; m != nil {
		g.registerConnectorMetrics(m)
		m.Register("beacon_ssh_open", "Agent connections and tool calls open on the SSH channel", "gauge", func() []metrics.Sample {
			g.mu.Lock()
			defer g.mu.Unlock()
			return []metrics.Sample{{Value: float64(len(g.open))}}
		})
		m.Register("beacon_ssh_paused", "1 while access to machines is paused", "gauge", func() []metrics.Sample {
			return []metrics.Sample{{Value: map[bool]float64{true: 1, false: 0}[g.Paused()]}}
		})
		m.Register("beacon_ssh_machines", "Machines the SSH channel reaches", "gauge", func() []metrics.Sample {
			return []metrics.Sample{{Value: float64(len(d.Store.Machines()))}}
		})
	}
	return g, nil
}

func (g *Gate) now() time.Time { return g.d.Now() }

// UpdateSettings updates runtime SSH settings without interrupting active sessions.
// SetConnectivityEvery sets how often Beacon checks every machine's SSH on its own (ssh.connectivity_check):
// negative for never, zero for every five minutes.
func (g *Gate) SetConnectivityEvery(d time.Duration) {
	if g == nil {
		return
	}
	g.cfgMu.Lock()
	g.d.ConnectivityEvery = d
	g.cfgMu.Unlock()
}

// SetConnectivityAccounts sets whether Beacon's own checks check each of a machine's accounts (all) or
// only its default (ssh.connectivity_accounts).
func (g *Gate) SetConnectivityAccounts(all bool) {
	if g == nil {
		return
	}
	g.cfgMu.Lock()
	g.d.ConnectivityAll = all
	g.cfgMu.Unlock()
}

func (g *Gate) connectivityAll() bool {
	g.cfgMu.RLock()
	defer g.cfgMu.RUnlock()
	return g.d.ConnectivityAll
}

func (g *Gate) connectivityEvery() time.Duration {
	g.cfgMu.RLock()
	defer g.cfgMu.RUnlock()
	if g.d.ConnectivityEvery == 0 {
		return connectivityDefault
	}
	return g.d.ConnectivityEvery
}

func (g *Gate) UpdateSettings(publicAddr string, sourceAddrs []string, keep time.Duration, lang i18n.Lang, bot Poster) {
	if g == nil {
		return
	}
	g.cfgMu.Lock()
	g.d.PublicAddress = publicAddr
	g.d.SourceAddresses = slices.Clone(sourceAddrs)
	g.d.Keep = keep
	g.d.Lang = lang
	g.d.Bot = bot
	g.cfgMu.Unlock()
}

// PublicAddress returns the configured external host:port of the SSH channel.
func (g *Gate) PublicAddress() string {
	if g == nil {
		return ""
	}
	g.cfgMu.RLock()
	a := g.d.PublicAddress
	g.cfgMu.RUnlock()
	return a
}

func (g *Gate) sourceAddresses() []string {
	g.cfgMu.RLock()
	out := slices.Clone(g.d.SourceAddresses)
	g.cfgMu.RUnlock()
	return out
}

func (g *Gate) keepDuration() time.Duration {
	g.cfgMu.RLock()
	d := g.d.Keep
	g.cfgMu.RUnlock()
	return d
}

func (g *Gate) lang() i18n.Lang {
	g.cfgMu.RLock()
	l := g.d.Lang
	g.cfgMu.RUnlock()
	return l
}

func (g *Gate) bot() Poster {
	g.cfgMu.RLock()
	b := g.d.Bot
	g.cfgMu.RUnlock()
	return b
}

// SetItemNames gives the bastion the names of the vault's items whoever reads the command records sees, by
// their ids: a record keeps the id alone of an item in someone's own vault.
func (g *Gate) SetItemNames(names func(store.Principal) map[string]string) {
	if g != nil {
		g.itemNames.Store(&names)
	}
}

// nameItems names the items cs were given, for p.
func (g *Gate) nameItems(p store.Principal, cs []store.CommandRecord) {
	ask := g.itemNames.Load()
	unnamed := func(c store.CommandRecord) bool {
		return slices.ContainsFunc(c.Secrets, func(u store.UsedSecret) bool { return u.Name == "" })
	}
	if ask == nil || !slices.ContainsFunc(cs, unnamed) {
		return
	}
	names := (*ask)(p)
	for i := range cs {
		if !unnamed(cs[i]) {
			continue
		}
		cs[i].Secrets = slices.Clone(cs[i].Secrets) // a running command's are the session's own
		for j := range cs[i].Secrets {
			if u := &cs[i].Secrets[j]; u.Name == "" {
				u.Name = names[u.Item]
			}
		}
	}
}

// SetLeader sets how the channel tells whether this instance holds the HA lease. main calls it
// after the lease exists; newGate runs earlier. Nil means always leader (no HA).
func (g *Gate) SetLeader(fn func() bool) {
	if g == nil {
		return
	}
	g.leaderMu.Lock()
	g.leader = fn
	g.leaderMu.Unlock()
}

func (g *Gate) requireLeader() error {
	if g == nil {
		return ErrDisabled
	}
	g.leaderMu.Lock()
	fn := g.leader
	g.leaderMu.Unlock()
	if fn == nil || fn() {
		return nil
	}
	return ErrStandby
}

// CAPublicKey is the line machines put in their TrustedUserCAKeys file.
func (g *Gate) CAPublicKey() string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(g.d.CA.PublicKey()))) + " beacon-ca"
}

// HostKey is the channel's own host key, for agents' known_hosts.
func (g *Gate) HostKey() string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(g.d.HostKey.PublicKey())))
}

// newID makes a session or connection id that sorts by time.
func newID(t time.Time) string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return t.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

// tracked is something open on the channel: how to close it, who has it open and on which machine.
// Pinned is the machine as it was when the work began, which it must still be, its User the account
// signed in as; nil for a connection refused from the start, which only answers with its refusal.
// Actions are what the work does there, which the access rules must still allow (none: any of them, as
// for a connection that opens its sessions later).
type tracked struct {
	close   func()
	who     Actor
	machine string
	pinned  *store.Machine
	// check, when set, says whether it may stay open in place of the machine checks: a request or
	// stream through the Kubernetes proxy (kube.go).
	check func() bool
}

// track remembers how to close something who has open on machine, until the returned function is called.
func (g *Gate) track(closer func(), who Actor, machine string, pinned *store.Machine) func() {
	id := g.seq.Add(1)
	g.mu.Lock()
	g.open[id] = tracked{close: closer, who: who, machine: machine, pinned: pinned}
	g.mu.Unlock()
	return func() {
		g.mu.Lock()
		delete(g.open, id)
		g.mu.Unlock()
	}
}

// trackPart is track for a session or a forwarded port inside a connection that is tracked already.
func (g *Gate) trackPart(closer func(), who Actor, pinned *store.Machine) func() {
	id := g.seq.Add(1)
	g.mu.Lock()
	g.parts[id] = tracked{close: closer, who: who, machine: pinned.Name, pinned: pinned}
	g.mu.Unlock()
	return func() {
		g.mu.Lock()
		delete(g.parts, id)
		g.mu.Unlock()
	}
}

// trackWatcher is track for someone who watches a live session or joined one, for as long as still
// reports true.
func (g *Gate) trackWatcher(closer func(), who Actor, still func() bool) func() {
	id := g.seq.Add(1)
	untrack := func() {
		g.mu.Lock()
		delete(g.parts, id)
		g.mu.Unlock()
	}
	g.mu.Lock()
	g.parts[id] = tracked{close: func() { closer(); untrack() }, who: who, check: still}
	g.mu.Unlock()
	return untrack
}

// Recheck closes at once what is open on the channel (connections and tool calls) for whoever may no
// longer reach its machine: a token revoked or expired, an agent deleted or given fewer machines or a
// weaker preset, an OAuth grant revoked, an account disabled or demoted so that its agents lose
// machines:ssh, a key removed; and on a machine that is gone or no longer the one it was opened on (added
// again, another account, address or host key). Beacon calls it after each such change, and every minute
// (Tidy) for what expired. It reports how many it closed.
func (g *Gate) Recheck() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	items, parts := slices.Collect(maps.Values(g.open)), slices.Collect(maps.Values(g.parts))
	g.mu.Unlock()
	items, parts = slices.DeleteFunc(items, g.still), slices.DeleteFunc(parts, g.still)
	n := len(items)
	closeEach(slices.Concat(items, parts)) // the parts, whether or not their connection may go on
	if n > 0 {
		g.d.Log.Info("closed sessions on the SSH channel whose access ended", "count", n)
	}
	return n
}

// still reports whether what is open may stay open: the channel runs here, and who may still reach the
// machine, as it was, with the credential it came with.
func (g *Gate) still(t tracked) bool {
	if g.Paused() || g.requireLeader() != nil {
		return false
	}
	if t.check != nil {
		return t.check()
	}
	who := t.who
	if who.Key == "" { // the command line
		return true
	}
	if t.pinned != nil {
		return g.stillCheck(who, *t.pinned) == nil
	}
	p, ok := g.principal(who)
	if !ok || !p.Has("machines:ssh") || t.machine != "" && !p.Reaches(t.machine) { // no machine: the menu, on no machine yet
		return false
	}
	return who.Cred == "" || g.d.Store.CredentialLive(who.Cred, p)
}

// sameMachine reports whether cur is still the machine that was when work on it began: the same enrolment,
// account (both as admitted: User is the account signed in as, which admit checks is still listed),
// address, gateway, protocol, host key and connector key. A host key a connector machine's first
// connection pinned since counts as the same: only that can fill an empty one within an enrolment.
func sameMachine(was, cur store.Machine) bool {
	return cur.Registration() == was.Registration() && cur.User == was.User && cur.Address == was.Address && cur.Gateway == was.Gateway &&
		cur.Protocol == was.Protocol &&
		(cur.HostKey == was.HostKey || was.HostKey == "" && was.Connector()) &&
		cur.ConnectorFingerprint == was.ConnectorFingerprint
}

// closeAll closes everything open on the channel and reports how many.
func (g *Gate) closeAll() int {
	g.mu.Lock()
	items := slices.Collect(maps.Values(g.open))
	g.mu.Unlock()
	closeEach(items)
	return len(items)
}

// Paused reports whether access through the SSH channel is paused.
func (g *Gate) Paused() bool { return g != nil && !g.d.Store.Time(PauseKey).IsZero() }

// PausedSince is when the pause started; zero while the channel runs.
func (g *Gate) PausedSince() time.Time {
	if g == nil {
		return time.Time{}
	}
	return g.d.Store.Time(PauseKey)
}

// ErrResumeForbidden is the answer to whoever may not resume the channel.
var ErrResumeForbidden = errors.New("only an owner, or an agent that administers Beacon, resumes SSH access; beacon ssh resume on the host resumes it too")

// mayPause reports whether who may pause the channel or, when resume is set, resume it: one rule for people
// and agents. The pause is the brake, so whoever manages machines can pull it (machines:write, read afresh,
// a token of its own too), whichever machines they reach, or none. Letting it go takes whoever administers
// Beacon (store.Principal.Administers), so that what was stopped, an operator's agent too, cannot start
// itself again. Beacon on the host does both.
func (g *Gate) mayPause(who Actor, resume bool) error {
	if cli(who) {
		return nil
	}
	p, ok := g.livePrincipal(who)
	if ok && p.Has("machines:write") && (p.Administers() || !resume) {
		return nil
	}
	if resume {
		return fmt.Errorf("%w%s", ErrResumeForbidden, p.RequestHint())
	}
	return fmt.Errorf("%w: pausing SSH access requires the machines:write scope%s", ErrForbidden, p.RequestHint())
}

// SetPaused pauses or resumes access, for who may (mayPause). Pausing closes every open client connection
// and tool call.
func (g *Gate) SetPaused(ctx context.Context, who Actor, paused bool) error {
	if g == nil {
		return ErrDisabled
	}
	if err := g.mayPause(who, !paused); err != nil {
		return err
	}
	var t time.Time
	if paused {
		t = g.now()
	}
	if err := g.d.Store.SetTime(PauseKey, t); err != nil {
		return err
	}
	action := "ssh_resume"
	if paused {
		action = "ssh_pause"
		g.closeAll()
	}
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: action})
	if paused {
		g.post(ctx, i18n.T(g.lang(), "%s paused SSH access to machines", who.Name))
	} else {
		g.post(ctx, i18n.T(g.lang(), "%s resumed SSH access to machines", who.Name))
	}
	return nil
}

// post tells the chat text, with the agents in it by the names people read (store.CalledIn).
func (g *Gate) post(ctx context.Context, text string) { g.send(ctx, g.d.Store.CalledIn(text)) }

func (g *Gate) send(ctx context.Context, text string) {
	bot := g.bot()
	if bot == nil {
		return
	}
	if err := bot.Send(ctx, text); err != nil {
		g.d.Log.Warn("echo to the alert chat failed", "err", err)
	}
}

// principal resolves who, afresh: what it may do now.
func (g *Gate) principal(who Actor) (store.Principal, bool) {
	if who.Key == "" {
		return store.Principal{}, false
	}
	return g.d.Store.PrincipalWith(who.Key, who.Cred)
}

// reachable lists the machines the principal may reach.
func (g *Gate) reachable(t store.Principal) []string {
	var out []string
	for _, m := range g.d.Store.Machines() {
		if t.Reaches(m.Name) {
			out = append(out, m.Name)
		}
	}
	slices.Sort(out)
	return out
}

// machineFor checks that who may reach the machine now and returns it, with who as resolved now.
func (g *Gate) machineFor(who Actor, name string) (store.Machine, store.Principal, error) {
	if g == nil {
		return store.Machine{}, store.Principal{}, ErrDisabled
	}
	if g.Paused() {
		return store.Machine{}, store.Principal{}, fmt.Errorf("%w since %s; resume it in the console, or with beacon ssh resume", ErrPaused,
			g.PausedSince().Format(time.RFC3339))
	}
	t, ok := g.principal(who)
	if !ok || !t.Has("machines:ssh") {
		return store.Machine{}, store.Principal{}, fmt.Errorf("%w: access requires the machines:ssh scope%s", ErrForbidden, t.RequestHint())
	}
	if who.Cred != "" && !g.d.Store.CredentialLive(who.Cred, t) {
		return store.Machine{}, store.Principal{}, fmt.Errorf("%w: the SSH credential is no longer valid", ErrForbidden)
	}
	m, found := g.d.Store.Machine(name)
	if found && t.Reaches(name) && len(t.Grants(m)) == 0 { // reached, as none of its accounts
		return store.Machine{}, store.Principal{}, fmt.Errorf("%w: %s as any of its accounts (%s)%s", ErrDenied, m.Name, strings.Join(m.AccountNames(), ", "), t.RequestHint())
	}
	if !found || !t.Reaches(name) {
		list := strings.Join(g.reachable(t), ", ")
		if list == "" {
			list = "none"
		}
		if !found {
			return store.Machine{}, store.Principal{}, fmt.Errorf("%w called %q; machines you reach: %s", ErrNoMachine, name, list)
		}
		return store.Machine{}, store.Principal{}, fmt.Errorf("%w %s; machines you reach: %s%s", ErrForbidden, name, list, t.RequestHint())
	}
	return m, t, nil
}

// admit checks that who may use the machine now as account, and returns the machine with User the
// account to sign in as. No account is the machine's default account if the rules allow it, or else the
// first of its accounts they do. A Telnet device is refused (ErrTelnet): what admit lets in works over SSH (the file tools); a shell or a command reaches a
// Telnet device through admitAny (telnet.go).
func (g *Gate) admit(who Actor, name, account string) (store.Machine, error) {
	m, err := g.admitAny(who, name, account)
	if err == nil && m.Telnet() {
		return store.Machine{}, telnetError(m)
	}
	return m, err
}

// admitAny is admit for a machine of either protocol: shells, commands, Check SSH and the checks that
// what is open may stay open.
func (g *Gate) admitAny(who Actor, name, account string) (store.Machine, error) {
	m, p, err := g.machineFor(who, name)
	if err != nil {
		return store.Machine{}, err
	}
	allowed := func(acc string) bool { return p.Allows(m, acc) }
	if account == "" {
		account = m.User
		if !allowed(account) {
			for _, a := range m.AccountNames() {
				if allowed(a) {
					account = a
					break
				}
			}
		}
	}
	if !m.HasAccount(account) {
		return store.Machine{}, fmt.Errorf("%w: %s has no account %q; its accounts are %s", ErrDenied, m.Name, account, strings.Join(m.AccountNames(), ", "))
	}
	if !allowed(account) {
		return store.Machine{}, fmt.Errorf("%w: %s as %s; you may use it as: %s%s", ErrDenied, m.Name, account, grantWords(p.Grants(m)), p.RequestHint())
	}
	m.User = account
	return m, nil
}

// grantWords says the accounts a principal may use a machine as: deploy, beacon.
func grantWords(grants []store.AccountGrant) string {
	if len(grants) == 0 {
		return "no account"
	}
	parts := make([]string, 0, len(grants))
	for _, gr := range grants {
		parts = append(parts, gr.Account)
	}
	return strings.Join(parts, ", ")
}

// cert issues the certificate for one connection to a machine.
func (g *Gate) cert(m store.Machine, who Actor, conn string) (ssh.Signer, error) {
	return g.sign(m, fmt.Sprintf("beacon %s for %s via %s", conn, who.Name, who.Via),
		ssh.Permissions{Extensions: map[string]string{"permit-pty": "", "permit-port-forwarding": ""}})
}

// sign issues a certificate for m's account (m.User) with the key ID and permissions given, valid for
// certValidity. With source addresses configured it carries them, the loopback addresses too for a
// connector machine, whose sshd sees the connection come from the connector on the machine itself; a
// machine behind a gateway sees it come from the gateway, at an address in its own network that Beacon
// does not know, and its certificates carry none.
func (g *Gate) sign(m store.Machine, keyID string, perms ssh.Permissions) (ssh.Signer, error) {
	now := g.now()
	c := &ssh.Certificate{
		Key:             g.key.PublicKey(),
		Serial:          uint64(now.UnixNano()),
		CertType:        ssh.UserCert,
		KeyId:           keyID,
		ValidPrincipals: []string{m.User},
		ValidAfter:      uint64(now.Add(-time.Minute).Unix()),
		ValidBefore:     uint64(now.Add(certValidity).Unix()),
		Permissions:     perms,
	}
	if src := g.sourceAddresses(); len(src) > 0 && m.Gateway == "" {
		if m.Connector() {
			src = append(src, "127.0.0.1/32", "::1/128")
		}
		if c.CriticalOptions == nil {
			c.CriticalOptions = map[string]string{}
		}
		c.CriticalOptions["source-address"] = strings.Join(src, ",")
	}
	if err := c.SignCert(rand.Reader, g.d.CA); err != nil {
		return nil, err
	}
	return ssh.NewCertSigner(c, g.key)
}

// algorithms are the host key algorithms that match a pinned key, so the handshake offers that key.
func algorithms(k ssh.PublicKey) []string {
	if k.Type() == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{k.Type()}
}

func machineClientConfig(m store.Machine, key ssh.PublicKey, auth ssh.AuthMethod) *ssh.ClientConfig {
	return &ssh.ClientConfig{User: m.User, Auth: []ssh.AuthMethod{auth},
		HostKeyCallback: ssh.FixedHostKey(key), HostKeyAlgorithms: algorithms(key)}
}

// reach opens a connection to m's sshd, for the connection conn on behalf of who: at its address, through
// its connector for a machine behind NAT (learning its host key first if need be, into m), or through its
// gateway (gateway.go).
func (g *Gate) reach(ctx context.Context, m *store.Machine, who Actor, conn string) (net.Conn, error) {
	switch {
	case m.Telnet(): // its own way, with no SSH on it (telnet.go)
		return nil, telnetError(*m)
	case m.Connector():
		return g.connect(ctx, m) // fails fast when the connector is not connected
	case m.Gateway != "":
		return g.throughGateway(ctx, *m, who, conn)
	}
	nc, err := g.d.Dial(ctx, "tcp", m.Address)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrUnreachable, m.Name, err) //nolint:errorlint // one wrapped error is enough
	}
	return nc, nil
}

// where names m in an error about reaching it: with its gateway, for a machine behind one.
func where(m store.Machine) string {
	if m.Gateway != "" {
		return m.Name + " (through the gateway " + m.Gateway + ")"
	}
	return m.Name
}

// dial connects to a machine as who: to its address, through its connector for a machine behind NAT, or
// through its gateway. Getting in is kept as a check of the account that passed (keepConnectivity), so that
// a machine someone works on is not shown as the last check on the schedule found it.
func (g *Gate) dial(ctx context.Context, m store.Machine, who Actor, conn string) (*ssh.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	nc, err := g.reach(ctx, &m, who, conn)
	if err != nil {
		return nil, err
	}
	hk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(m.HostKey))
	if err != nil {
		_ = nc.Close()
		return nil, fmt.Errorf("%w: the pinned host key of %s does not parse: %v", ErrUnreachable, m.Name, err) //nolint:errorlint // one wrapped error is enough
	}
	signer, err := g.cert(m, who, conn)
	if err != nil {
		_ = nc.Close()
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = nc.SetDeadline(dl)
	}
	auth, asked := certAuth(signer)
	cfg := machineClientConfig(m, hk, auth)
	// Once the machine has shown its pinned host key, a handshake that fails without the connection
	// failing is the machine refusing the account's certificate, not the network.
	keyShown := false
	verify := cfg.HostKeyCallback
	cfg.HostKeyCallback = func(host string, addr net.Addr, key ssh.PublicKey) error {
		err := verify(host, addr, key)
		keyShown = err == nil
		return err
	}
	c, chans, reqs, err := ssh.NewClientConn(nc, m.Address, cfg)
	if err != nil {
		_ = nc.Close()
		if keyShown && !connectionFailed(err) {
			return nil, fmt.Errorf("%w: %s did not accept it for %s; check that the account exists there and that its sshd trusts Beacon's certificate authority (%s): %v",
				ErrAuthRefused, where(m), m.User, AddMachineDocs, err) //nolint:errorlint // one wrapped error is enough
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrUnreachable, where(m), err) //nolint:errorlint // one wrapped error is enough
	}
	_ = nc.SetDeadline(time.Time{})
	if *asked {
		g.keepConnectivity(m, SSHCheckReady)
	}
	return ssh.NewClient(c, chans, reqs), nil
}

// certAuth signs in with signer's certificate, and says whether the machine asked for it: one that lets
// Beacon in without does not show that it takes the certificate.
func certAuth(signer ssh.Signer) (ssh.AuthMethod, *bool) {
	asked := false
	return ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
		asked = true
		return []ssh.Signer{signer}, nil
	}), &asked
}

// connectionFailed reports whether a handshake failed because the connection did: it broke, closed or
// timed out, rather than the machine answering no.
func connectionFailed(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// ---- the SSH listener for agents

func remoteIP(c net.Conn) string {
	host, _, err := net.SplitHostPort(c.RemoteAddr().String())
	if err != nil {
		return c.RemoteAddr().String()
	}
	return host
}

// Serve answers SSH connections on ln until ln is closed or ctx ends: people's and agents', whose user
// name is the machine they want, signed in with a key or a person's connection token (connect_tokens.go),
// and connector machines', which sign in as themselves (connector.go). Ctx is this instance's hold on
// the channel: when it ends (the HA lease is lost, or Beacon stops), ln is closed, and
// so is everything open on the channel here, connections and tool calls alike, so that none outlives the
// pause switch, revocation and the checks every minute that the instance holding the lease runs.
func (g *Gate) Serve(ctx context.Context, ln net.Listener) error {
	cfg := &ssh.ServerConfig{ // each connection takes connection tokens too (serveConn)
		PublicKeyCallback: g.publicKey,
		VerifiedPublicKeyCallback: func(_ ssh.ConnMetadata, _ ssh.PublicKey, p *ssh.Permissions, _ string) (*ssh.Permissions, error) {
			return p, nil
		},
		ServerVersion: "SSH-2.0-Beacon",
	}
	cfg.AddHostKey(g.d.HostKey)
	g.InterruptJobs() // this instance holds the channel now: what ran before it did, on any instance, ran no further
	context.AfterFunc(ctx, func() {
		_ = ln.Close()
		if n := g.interrupt(); n > 0 {
			g.d.Log.Info("closed what was open on the SSH channel: this instance stopped serving it", "count", n)
		}
	})
	for {
		nc, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go g.serveConn(ctx, nc, cfg)
	}
}

func (g *Gate) serveConn(ctx context.Context, nc net.Conn, cfg *ssh.ServerConfig) {
	defer func() { _ = nc.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer stop()
	if ctx.Err() != nil {
		return
	}
	addr := addressKey(remoteIP(nc))
	if g.blocked(addr) {
		g.turnedAway("blocked")
		return
	}
	release, ok := g.handshake(addr)
	if !ok {
		g.turnedAway("busy")
		return
	}
	defer release()
	rc := &readConn{Conn: nc}
	// The client has firstAuth to get as far as asking to sign in, which takes a few round trips; then
	// the rest of signIn in all, time enough to type a key's passphrase.
	start := g.now()
	firstAuth, signIn := g.adm.deadlines()
	_ = nc.SetDeadline(start.Add(firstAuth))
	conf := *cfg
	conf.BannerCallback = func(ssh.ConnMetadata) string { // called at the client's first request to sign in
		_ = nc.SetDeadline(start.Add(signIn))
		return ""
	}
	var refused *store.SignIn // the last key or connection token refused, for the sign-in log when none is accepted
	conf.AuthLogCallback = func(cm ssh.ConnMetadata, method string, err error) {
		if method == "publickey" && err != nil {
			refused = &store.SignIn{Username: cm.User(), Method: "public_key", Detail: "no key Beacon knows"}
		}
	}
	g.tokenSignIn(&conf, addr, &refused) // a person's own client with a connection token (connect_tokens.go)
	sc, chans, reqs, err := ssh.NewServerConn(rc, &conf)
	release()
	if err != nil {
		if failedHandshake(rc, err) {
			g.fail(addr)
		}
		var auth *ssh.ServerAuthError
		if refused != nil && errors.As(err, &auth) {
			e := *refused
			e.Result, e.Address = store.SignInRefused, remoteIP(nc)
			g.signedIn(e)
		}
		return
	}
	_ = nc.SetDeadline(time.Time{})
	defer func() { _ = sc.Close() }()
	if name := sc.Permissions.Extensions["connector"]; name != "" {
		g.serveConnector(sc, chans, reqs, name) // a machine's own connection: not an agent's, so not tracked for the pause switch
		return
	}
	who := Actor{Name: sc.Permissions.Extensions["name"], Via: "ssh", Key: sc.Permissions.Extensions["principal"], Cred: sc.Permissions.Extensions["cred"], Address: remoteIP(nc)}
	token := sc.Permissions.Extensions["connect"] != "" // signed in with a connection token: its user name alone, never the menu
	if token {
		if until := g.tokenUsed(sc, who, remoteIP(nc)); !until.IsZero() { // what it opened closes when it ends, if Recheck has not closed it already
			end := time.AfterFunc(until.Sub(g.now()), func() { _ = sc.Close() })
			defer end.Stop()
		}
	}
	if !token && g.menuTarget(who, sc.User()) {
		g.signedIn(sshSignIn(sc, remoteIP(nc), "menu", nil))
		g.serveMenu(ctx, sc, chans, reqs, who)
		return
	}
	account, machine := splitTarget(sc.User())
	m, merr := g.admitAny(who, machine, account) // a Telnet device takes a shell alone (conn.telnetSession)
	var pinned *store.Machine
	if merr == nil {
		pinned = &m
	}
	untrack := g.track(func() { _ = sc.Close() }, who, machine, pinned)
	defer untrack()
	if merr == nil { // again, now that a pause or a revocation closes it: either may have come in between
		merr = g.stillCheck(who, m)
	}
	if merr != nil {
		g.refuseAudit(who, machine, merr)
	}
	g.signedIn(sshSignIn(sc, remoteIP(nc), sc.User(), merr))

	go func() {
		for r := range reqs { // global requests: keepalives yes, remote forwarding never for agents (a token's key registers no forward)
			if r.WantReply {
				_ = r.Reply(r.Type == "keepalive@openssh.com", nil)
			}
		}
	}()
	c := &conn{g: g, ctx: ctx, who: who, machine: m, id: newID(g.now())}
	defer c.close()
	for ch := range chans {
		if merr == nil { // each channel may still use the machine as it was when the connection opened
			if merr = g.stillCheck(who, m); merr != nil {
				g.refuseAudit(who, machine, merr)
			}
		}
		if merr != nil {
			go refuse(ch, merr)
			continue
		}
		switch typ := ch.ChannelType(); {
		case typ == "session" && m.Telnet():
			go c.telnetSession(ch)
		case typ == "session":
			go c.session(ch)
		case typ == "direct-tcpip" && m.Telnet():
			go refuse(ch, telnetError(m))
		case typ == "direct-tcpip":
			go c.forward(ch)
		default:
			_ = ch.Reject(ssh.UnknownChannelType, "the SSH channel carries sessions and forwarded ports")
		}
	}
}

// refuse answers a channel on a connection that may not reach its machine: sessions get the reason on
// stderr and exit 1, so an agent's ssh prints it; forwarded ports are rejected with it.
func refuse(nc ssh.NewChannel, why error) {
	msg := "beacon: " + why.Error()
	if nc.ChannelType() != "session" {
		_ = nc.Reject(ssh.Prohibited, msg)
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		return
	}
	for r := range reqs {
		switch r.Type {
		case "exec", "shell", "subsystem":
			refuseSessionRequest(ch, r, why)
			return
		default:
			if r.WantReply {
				_ = r.Reply(r.Type == "pty-req" || r.Type == "env", nil)
			}
		}
	}
}

// refuseSessionRequest reports an admission error on an already accepted channel.
func refuseSessionRequest(ch ssh.Channel, r *ssh.Request, why error) {
	if r.WantReply {
		_ = r.Reply(true, nil)
	}
	_, _ = ch.Stderr().Write([]byte("beacon: " + why.Error() + "\n"))
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{1}))
	_ = ch.Close()
}

// splitTarget reads the user name an SSH client gives: MACHINE, or ACCOUNT@MACHINE to sign in to the
// machine as one of its accounts (ssh -l deploy@edge-1, or ssh deploy@edge-1@beacon.example.com).
func splitTarget(user string) (account, machine string) {
	if i := strings.LastIndexByte(user, '@'); i >= 0 {
		return user[:i], user[i+1:]
	}
	return "", user
}

// conn is one agent connection to one machine, which may carry several channels. The connection to
// the machine is opened with the first channel and shared by the rest.
type conn struct {
	g       *Gate
	ctx     context.Context // the instance's hold on the channel
	who     Actor
	machine store.Machine
	id      string

	mu     sync.Mutex
	client *ssh.Client
	n      int
	// run and reason are what the connection's session channels named last (run.go).
	run, reason string
}

func (c *conn) target() (*ssh.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client != nil {
		return c.client, nil
	}
	cl, err := c.g.dial(context.Background(), c.machine, c.who, c.id)
	if err != nil {
		return nil, err
	}
	c.client = cl
	return cl, nil
}

// next names the next session on this connection.
func (c *conn) next() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	return fmt.Sprintf("%s-%d", c.id, c.n)
}

func (c *conn) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client != nil {
		_ = c.client.Close()
	}
}
