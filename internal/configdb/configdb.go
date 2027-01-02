// Package configdb keeps what Beacon monitors in its database: the catalogue (probe locations,
// expiring resources, public status pages), the monitors and their tags. People and agents change it
// through the API, the console and the command line; every change is a version that records who made
// it, when, through what, and each item's value before and after, so the history can be listed and a
// change reverted. Files are for import and export.
//
// Every change is checked whole and takes effect at once: the monitors compile to the target groups
// and modules the probes read (package monitor), and the gateway, the catalogue's metrics and the
// monitors' evaluation read the state held here, so nothing needs a reload.
//
// A database from before monitors holds heartbeats, target sets and a module file instead. They are
// read as monitors (monitor.FromLegacy), and Migrate replaces them with those monitors as one change.
package configdb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// The kinds of item, in the order they are listed.
const (
	KindLocation = "location"
	KindResource = "resource"
	KindMonitor  = "monitor"
	KindTag      = "tag"
	KindStatus   = "status_page" // a public status page, in the catalogue (statuspages.go)
	KindDocker   = "docker_host" // a Docker Engine docker monitors may name, in the catalogue
	KindRule     = "alert_rule"  // an alert rule Beacon evaluates (package rules; rules.go)

	// What a database from before monitors holds, read only to become monitors.
	kindHeartbeat = "heartbeat"
	kindTargets   = "targets"
	kindModule    = "module"
)

var kinds = []string{KindLocation, KindResource, KindMonitor, KindTag, KindStatus, KindDocker, KindRule}

// Lists are the names of the kinds' lists in the files and the API.
var Lists = map[string]string{KindLocation: "locations", KindResource: "resources", KindMonitor: "monitors",
	KindTag: "tags", KindStatus: "status_pages", KindDocker: "docker_hosts", KindRule: "alert_rules"}

// kindsHint says what a kind may be, for the errors that refuse one.
const kindsHint = "kind is one of locations, resources, monitors, tags, status_pages, docker_hosts, alert_rules"

// Kind reads a kind as people write it, singular or plural: location or locations.
func Kind(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for k, l := range Lists {
		if s == k || s == l {
			return k, true
		}
	}
	return "", false
}

// Errors the API and the admin socket turn into answers. They are wrapped with details.
var (
	ErrBadInput = errors.New("bad input")
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("the configuration would not pass its checks")
	ErrConflict = errors.New("the configuration changed")
	// ErrMachineScope means the caller may not designate, or clear, a monitor's response machine.
	ErrMachineScope = errors.New("changing a monitor's response machine takes config:write, machines:write and access to the machine")
)

// Actor is who changes the configuration: a token's name or the person at the command line, and how
// (api, console, cli; start and signal when the service imports its files itself). Principal is what a
// change through the API or the console is held to: one that changes a monitor's response machine needs
// access to that machine. The command line and Beacon itself have none.
type Actor struct {
	Name        string
	Via         string
	Run, Reason string // the agent run it is for and why, for the record
	Principal   *store.Principal
}

// Poster sends a plain message to the alert chat.
type Poster interface {
	Send(ctx context.Context, text string) error
}

// Deps are what the configuration needs. Bot may be nil.
type Deps struct {
	Store *store.Store
	Bot   Poster
	Lang  i18n.Lang
	Log   *slog.Logger
	Now   func() time.Time
}

// State is the configuration in force.
type State struct {
	Version  int64
	Catalog  *catalog.Catalog
	Monitors []monitor.Monitor // by id
	Tags     []monitor.TagDef  // by name
	Targets  *targets.Set      // what the monitors compile to
	Modules  []byte            // the module file of every monitor, for probes of the newest protocol
	Builtin  string            // the id of Beacon's own probe location in Catalog, which is not stored (builtin.go)
	// AlertRules are the alert rules in force, by id: the built-in ones, each as its stored version when
	// somebody changed it, and the others (rules.go).
	AlertRules []rules.Rule

	entries        map[string][]byte // as stored, by key; never changed once built
	problem        error             // why the state does not pass the checks, if it does not
	monitorIdx     map[string]int
	moduleFiles    map[int][]byte // the modules a probe of each protocol reads, by protocol
	moduleProtocol map[string]int // by module name
	legacy         bool           // read from heartbeats, target sets and modules; Migrate stores it as monitors
	renamed        map[string][]string
	legacyNotes    []string
	storedRules    []rules.Rule // the alert rules as stored, by id
}

// Service holds the configuration.
type Service struct {
	d       Deps
	mu      sync.Mutex // serialises changes
	state   atomic.Pointer[State]
	builtin *catalog.Location // Beacon's own probe location, beside the stored ones; under mu (builtin.go)
	// monitorsCheck, when set, is a check a change of the monitors must pass besides the configuration's own.
	monitorsCheck atomic.Pointer[func(before, after []monitor.Monitor) error]
}

// CheckMonitors registers a check that a change of the monitors must pass besides their own, for what only
// another part of Beacon can judge: whether their alerts reach anybody at every hour, for one. Its error
// refuses the change as one of the configuration's own would.
func (s *Service) CheckMonitors(fn func(before, after []monitor.Monitor) error) {
	s.monitorsCheck.Store(&fn)
}

// Open loads the configuration from the store. One that no longer passes the checks (a newer Beacon
// may check more) is still served, so that monitoring goes on; the problem is logged and Check
// reports it, and every change is refused until it is put right.
func Open(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	s := &Service{d: d}
	entries, version, err := d.Store.Config()
	if err != nil {
		d.Log.Error("the configuration could not be read from the database", "err", err)
		st := build(map[string][]byte{}, nil)
		st.problem = err
		s.state.Store(st)
		return s
	}
	st := build(entries, nil)
	st.Version = version
	if st.problem != nil {
		d.Log.Error("the configuration in the database does not pass its checks; serving it until it is put right",
			"version", version, "err", st.problem)
	}
	s.state.Store(st)
	return s
}

// UpdateSettings updates the language and chat poster used for echo notifications.
func (s *Service) UpdateSettings(lang i18n.Lang, bot Poster) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.d.Lang = lang
	s.d.Bot = bot
	s.mu.Unlock()
}

// Reload reads the configuration from the database into memory, as a restart would. A standby
// that takes over, and a standby that waits, call this so they do not keep serving the catalogue
// they loaded at start. A read error keeps the catalogue already in memory and is said on the
// alert chat: an empty load would leave probes without targets until the next restart.
func (s *Service) Reload() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadLocked()
}

func (s *Service) reloadLocked() {
	entries, version, err := s.d.Store.Config()
	if err != nil {
		s.d.Log.Error("the configuration could not be reloaded from the database; keeping the catalogue in memory", "err", err)
		if s.d.Bot != nil {
			text := i18n.T(s.d.Lang, "Reloading the configuration from the database failed: the running configuration is unchanged.")
			if sendErr := s.d.Bot.Send(context.Background(), text); sendErr != nil {
				s.d.Log.Warn("echo to the alert chat failed", "err", sendErr)
			}
		}
		return
	}
	st := build(entries, s.builtin)
	st.Version = version
	if st.problem != nil {
		s.d.Log.Error("the configuration in the database does not pass its checks; serving it until it is put right",
			"version", version, "err", st.problem)
	}
	s.state.Store(st)
}

// Catalog is the catalogue in force.
func (s *Service) Catalog() *catalog.Catalog { return s.state.Load().Catalog }

// Builtin is the id of Beacon's own probe location while it is in the catalogue in force, or "".
func (s *Service) Builtin() string { return s.state.Load().Builtin }

// Targets are the probe targets in force: what the monitors compile to.
func (s *Service) Targets() *targets.Set { return s.state.Load().Targets }

// ModulesFor is the module file for a probe that speaks protocol (0 and 1: the first protocol; one
// newer than this Beacon's gets the newest): the modules it can read.
func (s *Service) ModulesFor(protocol int) []byte {
	return s.state.Load().moduleFiles[min(max(protocol, 1), probe.Protocol)]
}

// ModuleProtocol is the probe protocol a module needs (0: no such module).
func (s *Service) ModuleProtocol(name string) int { return s.state.Load().moduleProtocol[name] }

// Version is the version in force: 0 until the configuration is first changed.
func (s *Service) Version() int64 { return s.state.Load().Version }

// commitChecked makes next the configuration, if it passes the checks and changes anything, as one
// version. The caller holds s.mu. With dryRun, or when ctx only rehearses (store.Rehearsal), the change is
// worked out but not made. An import is exact.
// expectVersion (0: none) is the version the change must be made on; maintenance, when set, the status
// content revision a status page change was reviewed at.
func (s *Service) commitChecked(ctx context.Context, who Actor, action, note string, reverts int64,
	next map[string][]byte, dryRun bool, expectVersion int64, maintenance *uint64,
) (store.ConfigChange, error) {
	cur := s.state.Load()
	st := build(next, s.builtin)
	if st.problem != nil {
		return store.ConfigChange{}, fmt.Errorf("%w: %w", ErrInvalid, st.problem)
	}
	pin, err := s.checkMachines(who, cur, st)
	if err != nil {
		return store.ConfigChange{}, err
	}
	items := diff(cur.entries, next)
	ch := store.ConfigChange{Time: s.d.Now().UTC(), Actor: who.Name, Via: who.Via, Action: action, Reverts: reverts,
		Note: strings.TrimSpace(note), Items: items}
	warnings := append(s.unenrolled(st), pageWarnings(st)...)
	exact := action == "import"
	if len(items) == 0 && (!exact || maps.EqualFunc(cur.entries, next, bytes.Equal)) {
		return store.ConfigChange{Version: cur.Version, Action: action, Items: []store.ConfigItem{}, Unchanged: true, Warnings: warnings}, nil
	}
	if check := s.monitorsCheck.Load(); check != nil {
		if err := (*check)(cur.Monitors, st.Monitors); err != nil {
			return store.ConfigChange{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}
	if dryRun || store.Rehearsing(ctx) {
		ch.Warnings = warnings
		return ch, nil
	}
	var writes []store.ConfigWrite
	for k, v := range next {
		if was, ok := cur.entries[k]; !ok || string(was) != string(v) {
			writes = append(writes, store.ConfigWrite{Key: k, Was: cur.entries[k], Value: v})
		}
	}
	for k, was := range cur.entries {
		if _, ok := next[k]; !ok {
			writes = append(writes, store.ConfigWrite{Key: k, Was: was})
		}
	}
	switch {
	case maintenance != nil:
		ch, err = s.d.Store.CommitConfigWithMaintenance(ch, writes, expectVersion, *maintenance)
	case pin != nil:
		ch, err = s.d.Store.CommitConfigWithMachine(ch, writes, expectVersion, pin.Name, pin.Registration)
	default:
		ch, err = s.d.Store.CommitConfigAtVersion(ch, writes, expectVersion)
	}
	if errors.Is(err, store.ErrConflict) {
		if expectVersion > 0 {
			s.reloadLocked()
			if err := expect(s.state.Load(), expectVersion); err != nil {
				return store.ConfigChange{}, err
			}
		}
		return store.ConfigChange{}, fmt.Errorf("%w meanwhile; read it again and retry", ErrConflict)
	}
	if errors.Is(err, store.ErrConfigMachineChanged) {
		return store.ConfigChange{}, fmt.Errorf("%w: %w", ErrConflict, err)
	}
	if err != nil {
		return store.ConfigChange{}, err
	}
	st.Version = ch.Version
	s.state.Store(st)
	s.record(ctx, who, ch)
	for _, w := range warnings {
		s.d.Log.Warn("the configuration names what Beacon does not know", "version", ch.Version, "warning", w)
	}
	ch.Warnings = warnings
	return ch, nil
}

// unenrolled lists, as warnings, the monitors in st whose machine the SSH channel does not have.
func (s *Service) unenrolled(st *State) []string {
	var out []string
	for _, m := range st.Monitors {
		if m.Machine == nil {
			continue
		}
		if _, ok := s.d.Store.Machine(m.Machine.Name); !ok {
			out = append(out, fmt.Sprintf("monitor %q names machine %q, which is not enrolled on the SSH channel; "+
				"until it is, the evidence for its alerts names a machine no agent can reach", m.ID, m.Machine.Name))
		}
	}
	return out
}

// checkMachines refuses a change of a monitor's response machine that who may not make, or that names
// a machine not enrolled at the registration given; and returns the one newly designated machine whose
// registration the commit pins, if there is one. Changes by the command line and by Beacon itself (no
// principal) are only warned about (unenrolled), as files imported at the first start name machines
// enrolled later.
func (s *Service) checkMachines(who Actor, cur, next *State) (*targets.MachineBinding, error) {
	if who.Principal == nil {
		return nil, nil
	}
	p := *who.Principal
	var changed []*targets.MachineBinding
	var pin *targets.MachineBinding
	for _, m := range next.Monitors {
		was, _ := cur.Monitor(m.ID)
		if sameBinding(was.Machine, m.Machine) {
			continue
		}
		changed = append(changed, was.Machine, m.Machine)
		if b := m.Machine; b != nil && b.Registration != "" {
			if mc, ok := s.d.Store.Machine(b.Name); !ok || mc.Registration() != b.Registration {
				return nil, fmt.Errorf("%w: %w (%s)", ErrConflict, store.ErrConfigMachineChanged, b.Name)
			}
			pin = b
		}
	}
	for _, m := range cur.Monitors {
		if _, ok := next.Monitor(m.ID); !ok && m.Machine != nil {
			changed = append(changed, m.Machine)
		}
	}
	for _, b := range changed {
		if b == nil {
			continue
		}
		if !p.Has("config:write") || !p.Has("machines:write") || !p.Reaches(b.Name) {
			return nil, fmt.Errorf("%w: the change designates or clears machine %s", ErrMachineScope, b.Name)
		}
	}
	return pin, nil
}

func sameBinding(a, b *targets.MachineBinding) bool {
	switch {
	case a == nil || b == nil:
		return a == b
	}
	return *a == *b
}
