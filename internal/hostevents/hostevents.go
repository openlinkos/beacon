// Package hostevents is the security collection of a machine's collector: it turns what the machine
// itself records into the security events of package targets, as they happen. Logins come from the
// systemd journal's files or the auth log; process starts from the kernel's proc connector or, where the
// collector may not use it, from /proc each cycle; listening ports from /proc/net each cycle, changes
// only; changes to watched files from inotify with a periodic re-check. Everything is read by hand with
// the standard library and golang.org/x/sys: no journal library, no kernel module, no program run.
//
// Each kind fails soft and on its own. A machine without a journal the collector can read, without
// leave for the proc connector or without room for inotify watches keeps sending its metrics and the
// other kinds; the collector says once in its log what it cannot collect and how it collects instead,
// and Status says the same for a metric.
//
// What it sends is bounded: a command line is cut at targets.MaxCmdline bytes, a file's content is
// never read into an event (only its SHA-256), process starts are limited to processRate a second, and
// at most maxWatchedFiles files are watched.
package hostevents

import (
	"context"
	"log/slog"
	"os/user"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/targets"
)

// Collector collects security events and hands each to Emit. ProcRoot is /proc; JournalDirs and
// AuthLogs are where logins are looked for (nil: the usual places). Apply starts and stops the kinds as
// the collection configuration says, and Cycle does the work that is done once a collection cycle.
type Collector struct {
	ProcRoot    string
	JournalDirs []string
	AuthLogs    []string
	Emit        func(targets.Event)
	Log         *slog.Logger
	Now         func() time.Time
	// Recheck is how often watched files are read again whatever inotify said (0: 5 minutes, or a minute
	// without inotify), and Poll how often the journal or the auth log is read for new lines (0: a second).
	Recheck time.Duration
	Poll    time.Duration

	mu        sync.Mutex
	cfg       targets.Security
	stopLogin context.CancelFunc
	stopProcs context.CancelFunc
	stopFiles context.CancelFunc
	wg        sync.WaitGroup
	status    map[string]Status
	said      map[string]bool // what was logged once

	connector atomic.Bool // the proc connector delivers process starts: no scan of /proc
	ports     portState
	scan      procScan
	users     sync.Map // uid → name
	dropped   atomic.Int64
	limit     rate
}

// Status is how one kind of security event is collected: its source, and whether it is collected at all.
type Status struct {
	Kind   string // logins, processes, ports, files
	Source string // journal, authlog, connector, proc, inotify, recheck, none
	OK     bool
}

// The kinds, as Status names them.
const (
	KindLogins    = "logins"
	KindProcesses = "processes"
	KindPorts     = "ports"
	KindFiles     = "files"
)

func (c *Collector) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Collector) log() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.New(slog.DiscardHandler)
}

func (c *Collector) emit(e targets.Event) {
	if e.At.IsZero() {
		e.At = c.now()
	}
	e.At = e.At.UTC()
	if c.Emit != nil {
		c.Emit(e)
	}
}

// setStatus records how a kind is collected and says it in the log the first time it is so: a warning
// when the kind is not collected, or collected the lesser way.
func (c *Collector) setStatus(kind, source string, ok bool, lesser bool, msg string, args ...any) {
	c.mu.Lock()
	if c.status == nil {
		c.status, c.said = map[string]Status{}, map[string]bool{}
	}
	c.status[kind] = Status{Kind: kind, Source: source, OK: ok}
	first := !c.said[kind+"\x00"+source]
	c.said[kind+"\x00"+source] = true
	c.mu.Unlock()
	if !first || msg == "" {
		return
	}
	args = append([]any{"kind", kind, "source", source}, args...)
	if !ok || lesser {
		c.log().Warn(msg, args...)
	} else {
		c.log().Info(msg, args...)
	}
}

func (c *Collector) clearStatus(kind string) {
	c.mu.Lock()
	delete(c.status, kind)
	for k := range c.said {
		if len(k) > len(kind) && k[:len(kind)+1] == kind+"\x00" {
			delete(c.said, k)
		}
	}
	c.mu.Unlock()
}

// Status is how each kind that is switched on is collected, in the order of the kinds.
func (c *Collector) Status() []Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []Status
	for _, k := range []string{KindLogins, KindProcesses, KindPorts, KindFiles} {
		if s, ok := c.status[k]; ok {
			out = append(out, s)
		}
	}
	return out
}

// Dropped is how many events were not sent because they came faster than the collector sends them.
func (c *Collector) Dropped() int64 { return c.dropped.Load() }

// Apply makes the collection what sec says (nil: nothing), starting and stopping only what changed.
// ctx ends everything it started.
func (c *Collector) Apply(ctx context.Context, sec *targets.Security) {
	var want targets.Security
	if sec != nil {
		want = *sec
		want.Files = watchedPaths(sec.Files)
	}
	c.mu.Lock()
	had := c.cfg
	c.cfg = want
	var stop []context.CancelFunc
	reconcile := func(on, same bool, cancel *context.CancelFunc, run func(context.Context)) {
		running := *cancel != nil
		if running && on && same {
			return
		}
		if running {
			stop = append(stop, *cancel)
			*cancel = nil
		}
		if on {
			kctx, kcancel := context.WithCancel(ctx)
			*cancel = kcancel
			c.wg.Go(func() { run(kctx) })
		}
	}
	reconcile(want.Logins, true, &c.stopLogin, c.runLogins)
	reconcile(want.Processes, true, &c.stopProcs, c.runProcesses)
	files := want.Files
	reconcile(len(files) > 0, slices.Equal(files, had.Files), &c.stopFiles, func(ctx context.Context) { c.runFiles(ctx, files) })
	c.mu.Unlock()
	for _, cancel := range stop {
		cancel()
	}
	if !want.Logins {
		c.clearStatus(KindLogins)
	}
	if !want.Processes {
		c.clearStatus(KindProcesses)
		c.connector.Store(false)
		c.scan = procScan{}
	}
	if !want.Ports {
		c.clearStatus(KindPorts)
		c.ports = portState{}
	}
	if len(want.Files) == 0 {
		c.clearStatus(KindFiles)
	}
}

// Stop ends the collection and waits for it.
func (c *Collector) Stop() {
	c.Apply(context.Background(), nil)
	c.wg.Wait()
}

// Cycle does what is done once a collection cycle: the listening ports, and the process starts when
// the proc connector does not deliver them. One goroutine calls Apply and Cycle.
func (c *Collector) Cycle() {
	c.mu.Lock()
	cfg := c.cfg
	c.mu.Unlock()
	if cfg.Ports {
		c.cyclePorts()
	}
	if cfg.Processes && !c.connector.Load() {
		c.cycleProcesses()
	}
}

// watchedPaths are the paths of a configuration the collector watches: absolute, each once, at most
// targets.MaxWatchedPaths.
func watchedPaths(in []string) []string {
	var out []string
	for _, p := range in {
		if len(p) > 1 && p[0] == '/' && !slices.Contains(out, p) && len(out) < targets.MaxWatchedPaths {
			out = append(out, p)
		}
	}
	return out
}

// userName is the account of a user id, as /etc/passwd names it, or the number.
func (c *Collector) userName(uid string) string {
	if uid == "" {
		return ""
	}
	if v, ok := c.users.Load(uid); ok {
		return v.(string)
	}
	name := uid
	if u, err := user.LookupId(uid); err == nil && u.Username != "" {
		name = u.Username
	}
	c.users.Store(uid, name)
	return name
}

func (c *Collector) uidName(uid uint32) string {
	return c.userName(strconv.FormatUint(uint64(uid), 10))
}

// rate lets at most n events a second through, with a burst of as many seconds as burstSeconds.
type rate struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
}

const (
	processRate  = 50 // process starts sent a second, over time
	burstSeconds = 10
)

func (r *rate) allow(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last.IsZero() {
		r.tokens = processRate * burstSeconds
	} else {
		r.tokens = min(r.tokens+now.Sub(r.last).Seconds()*processRate, processRate*burstSeconds)
	}
	r.last = now
	if r.tokens < 1 {
		return false
	}
	r.tokens--
	return true
}
