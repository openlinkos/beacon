// Package agent is beacon-probe's push mode, the whole probe agent in one process: every interval it
// fetches what to check from the gateway (its targets and the module file, cached on disk for when the
// gateway cannot be reached), probes every target, reads the host's metrics and heartbeats, and pushes
// it all to the gateway in the Prometheus text format with timestamps. When a push fails, the batch
// waits in a queue on disk and goes first next time, so a probe that loses its path to the gateway
// fills the gap when the path comes back. The queue has a size limit; the oldest batches go first.
//
// On a machine it is the collector: once the gateway sends a collection configuration (collect.go) the
// host's metrics leave the probing cycle for a cycle of their own, at the configuration's interval, and
// the security events the configuration asks for are sent as they happen (events.go). With a machine's
// token (host:write) there is nothing to probe, and the agent asks for no targets or modules.
package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/exercise"
	"github.com/openlinkos/beacon/internal/hostevents"
	"github.com/openlinkos/beacon/internal/hostmetrics"
	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/version"
)

// Config is the agent's setup.
type Config struct {
	Gateway  string // such as https://metrics.example.com
	Token    string
	StateDir string // cache and queue
	Interval time.Duration
	Parallel int   // probes at once
	MaxQueue int64 // bytes on disk
	Prober   *probe.Prober
	Host     *hostmetrics.Collector
	Events   *hostevents.Collector // the security collection; nil for none
	HTTP     *http.Client
	Log      *slog.Logger
	Now      func() time.Time
}

// Agent runs the cycle, and beside it the poll for requests to probe on demand (requests.go).
type Agent struct {
	cfg Config

	mu       sync.RWMutex // guards mods and settings, which the request poller reads
	mods     *probe.Modules
	groups   []targets.Group // the cycle's alone
	settings targets.Settings
	due      map[string]time.Time // when each job is next due, by jobKey; the cycle's alone

	modsMu  sync.Mutex // one fetch of the modules at a time
	skipped string     // the modules last skipped as unreadable, so that they are logged once; under modsMu

	pushMu     sync.Mutex // one push and queue drain at a time
	pushing    bool       // the last push was accepted, and said so in the log; under pushMu
	pushErrors atomic.Int64
	lastPush   atomic.Int64 // unix seconds of the last successful push

	shots shots // screenshots of the pages checked in a browser (screenshots.go)

	machine    atomic.Bool  // the token is a machine's: the gateway has no targets or modules for it
	targetsN   atomic.Int64 // targets of the last fetch, for the agent's own metrics
	settingsMu sync.Mutex   // one fetch of the settings at a time
	settingsAt atomic.Int64 // when the settings were last asked for, unix nanoseconds
	settingsOK atomic.Bool  // the gateway answered for the settings, at least once
	collecting atomic.Bool  // a collection configuration is in force: the host's metrics have their own cycle
	applied    string       // the collection configuration in force, as JSON; the collection cycle's alone
	events     eventQueue   // security events waiting to be sent (events.go)
}

// New creates an agent with defaults for what is unset.
func New(cfg Config) *Agent {
	if cfg.Interval <= 0 {
		cfg.Interval = time.Minute
	}
	if cfg.Parallel <= 0 {
		cfg.Parallel = 16
	}
	if cfg.MaxQueue <= 0 {
		cfg.MaxQueue = 64 << 20
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Prober == nil {
		cfg.Prober = &probe.Prober{UserAgent: "beacon-probe/" + version.Version}
	}
	cfg.Gateway = strings.TrimSuffix(cfg.Gateway, "/")
	a := &Agent{cfg: cfg}
	a.events.wake = make(chan struct{}, 1)
	var word [8]byte
	_, _ = rand.Read(word[:])
	a.events.start = strconv.FormatInt(cfg.Now().Unix(), 36) + hex.EncodeToString(word[:])
	if cfg.Events != nil {
		cfg.Events.Emit = a.emit
	}
	return a
}

func (a *Agent) queueDir() string { return filepath.Join(a.cfg.StateDir, "queue") }

// Run runs a cycle every interval until ctx ends, starting at once, and polls for requests to probe on
// demand beside it; it returns once both have stopped. Between cycles it wakes for the targets whose
// groups ask to be checked more often than every cycle (Group.IntervalSeconds), probes those that are
// due and pushes what they found.
func (a *Agent) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { a.poll(ctx) })
	wg.Go(func() { a.collect(ctx) })
	wg.Go(func() { a.sendEvents(ctx) })
	defer wg.Wait()
	next := time.Time{}
	for {
		start := a.cfg.Now()
		full := !start.Before(next)
		if full {
			next = start.Add(a.cfg.Interval)
		}
		if err := a.step(ctx, full, false); err != nil && ctx.Err() == nil {
			a.cfg.Log.Warn("cycle", "err", err)
		}
		wake := next
		for _, at := range a.due {
			if at.Before(wake) {
				wake = at
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(max(wake.Sub(a.cfg.Now()), time.Second)):
		}
	}
}

// Cycle fetches, probes every target, collects and pushes once.
func (a *Agent) Cycle(ctx context.Context) error { return a.step(ctx, true, true) }

// step is one wake of the agent: with full, a cycle (fetch what to check, the host's and the agent's own
// metrics); then the targets that are due, or all of them; then a push of what there is.
func (a *Agent) step(ctx context.Context, full, all bool) error {
	if full {
		a.refresh(ctx)
	}
	at := a.cfg.Now()
	var b bytes.Buffer
	receipt := a.probeDue(ctx, &b, at, all) // sends the screenshots too
	if full && a.collection() == nil {      // else the collection cycle sends them, at its own interval
		a.host(&b, at)
		a.self(&b, at)
	}
	// The drill's receipt goes first: the centre judges a monitor as its results arrive, and checks then
	// that each failure of the drill was the rehearsal's.
	if receipt != "" {
		a.reportExercise(ctx, receipt)
	}
	if b.Len() == 0 {
		return nil
	}
	return a.push(ctx, b.Bytes())
}

// ---- What to check

func (a *Agent) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.Gateway+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.cfg.Token)
	req.Header.Set("User-Agent", "beacon-probe/"+version.Version)
	resp, err := a.cfg.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &httpError{path: path, code: resp.StatusCode, status: resp.Status, body: strings.TrimSpace(string(body))}
	}
	return body, nil
}

type httpError struct {
	path, status, body string
	code               int
}

// scope reports whether the gateway refused the request because the token lacks the scope for it: what
// a machine's token is answered where only a probe location's may ask.
func (e *httpError) scope() bool {
	var body struct {
		Code string `json:"code"`
	}
	return e.code == http.StatusForbidden && json.Unmarshal([]byte(e.body), &body) == nil && body.Code == "auth.scope"
}

func (e *httpError) Error() string { return fmt.Sprintf("%s: %s %s", e.path, e.status, e.body) }

// source is something the agent reads from the gateway, and where it keeps the last copy.
type source struct {
	path, cache string
	use         func([]byte) error
	have        func() bool // whether it has it already, and so needs no copy from the disk
	optional    bool        // a gateway older than the agent may not have it: then the defaults, quietly
	probes      bool        // only a probe location is given it: a machine's token is refused, and asks no more
}

// refresh fetches the settings, the targets and the modules, falling back to the cache on disk, then to
// what it had. The settings come first: they tell a machine's collector that it has nothing to probe,
// and so nothing else to ask for. The modules come after the targets: a monitor added in between has
// its module.
func (a *Agent) refresh(ctx context.Context) {
	a.refreshSettings(ctx)
	a.refreshTargets(ctx)
	a.refreshModules(ctx)
}

// refreshTargets fetches what to check, unless the token is a machine's, which checks nothing.
func (a *Agent) refreshTargets(ctx context.Context) {
	if a.machine.Load() {
		return
	}
	a.fetch(ctx, source{path: "/api/v1/targets?protocol=" + strconv.Itoa(probe.Protocol), cache: "targets.json", use: func(b []byte) error {
		var gs []targets.Group
		err := json.Unmarshal(b, &gs)
		if err == nil {
			a.groups = gs
			a.targetsN.Store(int64(countTargets(gs)))
		}
		return err
	}, have: func() bool { return a.groups != nil }, probes: true})
}

// refreshSettings fetches the settings, in the probing cycle and, for the collection configuration
// among them, at least every settingsEvery (collect.go).
func (a *Agent) refreshSettings(ctx context.Context) {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	a.settingsAt.Store(a.cfg.Now().UnixNano())
	location := "?"
	fetched := a.fetch(ctx, source{path: "/api/v1/agent", cache: "agent.json", use: func(b []byte) error {
		var s targets.Settings
		err := json.Unmarshal(b, &s)
		if err == nil {
			a.mu.Lock()
			a.settings = s
			a.mu.Unlock()
			a.settingsOK.Store(true)
			location = s.Location
		}
		return err
	}, have: func() bool { return true }, optional: true})
	if fetched && location == "" { // the gateway's own answer names no probe location: the token is a machine's
		a.machine.Store(true)
	}
}

// refreshModules fetches the modules, in the cycle and before a check on request.
func (a *Agent) refreshModules(ctx context.Context) {
	if a.machine.Load() {
		return
	}
	a.modsMu.Lock()
	defer a.modsMu.Unlock()
	a.fetch(ctx, source{path: "/api/v1/modules?protocol=" + strconv.Itoa(probe.Protocol), cache: "modules.yml", use: func(b []byte) error {
		m, errs := probe.ParseModulesLenient(b)
		if m == nil {
			return errors.Join(errs...)
		}
		if s := fmt.Sprint(errs); len(errs) > 0 && s != a.skipped {
			a.cfg.Log.Warn("skipping modules this probe cannot read; upgrade it to check their targets", "err", errors.Join(errs...))
			a.skipped = s
		}
		a.mu.Lock()
		a.mods = m
		a.mu.Unlock()
		return nil
	}, have: a.ready, probes: true})
}

// fetch reads a source from the gateway and reports whether the gateway's own answer is in use.
func (a *Agent) fetch(ctx context.Context, f source) bool {
	cache := filepath.Join(a.cfg.StateDir, f.cache)
	b, err := a.get(ctx, f.path)
	var he *httpError
	// A machine's token is refused what only a probe location is given, by an older gateway its settings
	// too: it has nothing to probe, and there is nothing to say of it.
	if errors.As(err, &he) && he.scope() && (f.optional || f.probes) {
		a.machine.Store(true)
		if f.optional {
			_ = f.use([]byte("{}"))
		}
		return false
	}
	// An older gateway has no settings (404): the defaults, quietly.
	if f.optional && errors.As(err, &he) && he.code == http.StatusNotFound {
		_ = f.use([]byte("{}"))
		return false
	}
	if err == nil {
		if err = f.use(b); err == nil {
			_ = writeAtomic(cache, b)
			return true
		}
	}
	a.cfg.Log.Warn("cannot fetch from the gateway; using the cached copy", "what", f.path, "err", err)
	if !f.have() {
		if b, err := os.ReadFile(cache); err == nil { //nolint:gosec // our own state directory
			_ = f.use(b)
		}
	}
	return false
}

func writeAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---- Probing

type job struct {
	labels map[string]string
	target string
}

func jobKey(g targets.Group, target string) string { return g.Labels["module"] + "\x00" + target }

// probeDue probes the targets that are due (all of them with all), writes their samples and works out
// when each is due next: its group's interval later, or its retry interval after a failure.
func (a *Agent) probeDue(ctx context.Context, w *bytes.Buffer, at time.Time, all bool) string {
	if a.due == nil {
		a.due = map[string]time.Time{}
	}
	var groups []targets.Group
	keep := map[string]bool{}
	for _, g := range a.groups {
		sel := g
		sel.Targets = nil
		for _, t := range g.Targets {
			k := jobKey(g, t)
			keep[k] = true
			if all || !at.Before(a.due[k]) {
				sel.Targets = append(sel.Targets, t)
			}
		}
		if len(sel.Targets) > 0 {
			groups = append(groups, sel)
		}
	}
	for k := range a.due {
		if !keep[k] {
			delete(a.due, k)
		}
	}
	a.shots.forget(keep)
	jobs, results, attempts := a.probeGroups(ctx, groups, at)
	a.writeResults(w, jobs, results, attempts, at)
	a.sendScreenshots(ctx, jobs, results, at)
	if ctx.Err() == nil { // else the agent stops: nothing is due any more, and results may be missing
		a.schedule(groups, results, at)
	}
	for _, r := range results {
		if r.ExerciseReceipt != "" {
			return r.ExerciseReceipt
		}
	}
	return ""
}

// schedule works out when each target of the groups is due next, from its result.
func (a *Agent) schedule(groups []targets.Group, results []probe.Result, at time.Time) {
	i := 0
	for _, g := range groups {
		every := secondsOr(g.IntervalSeconds, a.cfg.Interval)
		retry := secondsOr(g.RetryIntervalSeconds, every)
		for _, t := range g.Targets {
			wait := every
			if !results[i].Success {
				wait = retry
			}
			// a little early, so that a target due with the cycle is probed with it
			a.due[jobKey(g, t)] = at.Add(wait - time.Second)
			i++
		}
	}
}

// secondsOr is s seconds, or d when s is not positive; never under five seconds.
func secondsOr(s float64, d time.Duration) time.Duration {
	if s <= 0 {
		return d
	}
	return max(time.Duration(s*float64(time.Second)), 5*time.Second)
}

// probeGroups probes every target of the groups, up to Parallel at once, and returns the jobs with each
// one's result and attempts. The cycle and requests to probe on demand share it. A check that ctx breaks
// off, because the agent stops, found nothing out about its target: it is left out.
func (a *Agent) probeGroups(ctx context.Context, groups []targets.Group, at time.Time) ([]job, []probe.Result, []int) {
	var jobs []job
	for _, g := range groups {
		for _, t := range g.Targets {
			jobs = append(jobs, job{labels: g.Labels, target: t})
		}
	}
	results := make([]probe.Result, len(jobs))
	attempts := make([]int, len(jobs))
	broken := make([]bool, len(jobs)) // off, by ctx
	sem := make(chan struct{}, a.cfg.Parallel)
	var wg sync.WaitGroup
	a.mu.RLock()
	exerciseCheck := a.settings.Exercise
	a.mu.RUnlock()
	for i, j := range jobs {
		m := a.module(j.labels["module"])
		if m == nil {
			results[i] = probe.Result{Reason: probe.ReasonConfig, Detail: "no module " + j.labels["module"]}
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			var challenge *exercise.Challenge
			if exerciseCheck != nil && j.labels["module"] == exerciseCheck.Module {
				challenge = exerciseCheck
			}
			ctx := ctx
			if m.Prober == "browser" {
				ctx = probe.WithScreenshots(ctx, a.shots.policy(jobKey(targets.Group{Labels: j.labels}, j.target), at))
			}
			results[i], attempts[i] = a.run(ctx, m, j.target, challenge, at)
			broken[i] = !results[i].Success && ctx.Err() != nil
		}()
	}
	wg.Wait()
	n := 0
	for i := range jobs {
		if !broken[i] {
			jobs[n], results[n], attempts[n] = jobs[i], results[i], attempts[i]
			n++
		}
	}
	return jobs[:n], results[:n], attempts[:n]
}

// writeResults writes the samples of probed jobs, the same names and labels however the probe was asked
// for, and logs the failures.
func (a *Agent) writeResults(w *bytes.Buffer, jobs []job, results []probe.Result, attempts []int, at time.Time) {
	a.mu.RLock()
	tellSeen := a.settings.Seen
	a.mu.RUnlock()
	for i, j := range jobs {
		r := results[i]
		if !r.Success {
			a.cfg.Log.Info("probe failed", "module", j.labels["module"], "target", j.target, "reason", r.Reason, "detail", r.Detail)
		}
		base := maps.Clone(j.labels)
		base["instance"], base["job"] = j.target, "probe"
		ok := 0.0
		if r.Success {
			ok = 1
		}
		writeSample(w, "probe_success", base, "", ok, at)
		writeSample(w, "probe_duration_seconds", base, "", r.Duration.Seconds(), at)
		if attempts[i] > 0 {
			writeSample(w, "beacon_probe_attempts", base, "", float64(attempts[i]), at)
		}
		for _, s := range r.Samples {
			writeSample(w, s.Name, base, s.Labels, s.Value, at)
		}
		if !r.Success {
			writeSample(w, "probe_failure_info", base, `reason="`+r.Reason+`"`, 1, at)
			if r.Seen != "" && tellSeen {
				writeSample(w, targets.SeenMetric, base, targets.SeenLabel+`="`+labelEscaper.Replace(strings.ToValidUTF8(r.Seen, "\uFFFD"))+`"`, 1, at)
			}
		}
	}
}

// module is the named module as this location runs it: with the location's least timeout from the
// gateway, when that is longer than the module's own. nil when there is no such module.
func (a *Agent) module(name string) *probe.Module {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.mods == nil || a.mods.Modules[name] == nil {
		return nil
	}
	m := a.mods.Modules[name]
	least := time.Duration(a.settings.ProbeTimeoutSeconds * float64(time.Second))
	if least > time.Duration(m.Timeout) {
		c := *m
		c.Timeout = probe.Duration(least)
		m = &c
	}
	return m
}

// retries is the location's retries from the gateway.
func (a *Agent) retries() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.settings.ProbeRetries
}

// run probes target with m, trying again at once, up to the location's retries, while it fails without
// an answer: a dropped connection on a lossy path, not a service that answered wrongly.
func (a *Agent) run(ctx context.Context, m *probe.Module, target string, challenge *exercise.Challenge, at time.Time) (probe.Result, int) {
	r := a.cfg.Prober.RunExercise(ctx, m, target, challenge, at)
	n, retries := 1, a.retries()
	for n <= retries && !r.Success && ctx.Err() == nil &&
		(r.Reason == probe.ReasonDNS || r.Reason == probe.ReasonConnect || r.Reason == probe.ReasonTimeout) {
		r = a.cfg.Prober.RunExercise(ctx, m, target, challenge, at)
		n++
	}
	return r, n
}

// ---- Host, self

func (a *Agent) host(w *bytes.Buffer, at time.Time) {
	if a.cfg.Host == nil {
		return
	}
	base := map[string]string{"job": "node"}
	for _, s := range a.cfg.Host.Collect() {
		writeSample(w, s.Name, base, s.Labels, s.Value, at)
	}
	for _, l := range a.cfg.Host.Textfile() {
		writeTextLine(w, l, "node", at)
	}
}

func (a *Agent) self(w *bytes.Buffer, at time.Time) {
	base := map[string]string{"job": "probe-agent"}
	writeSample(w, "beacon_probe_build_info", base, `version="`+version.Version+`"`, 1, at)
	writeSample(w, "beacon_probe_targets", base, "", float64(a.targetsN.Load()), at)
	files, size := a.queued()
	writeSample(w, "beacon_probe_queue_batches", base, "", float64(len(files)), at)
	writeSample(w, "beacon_probe_queue_bytes", base, "", float64(size), at)
	writeSample(w, "beacon_probe_push_errors_total", base, "", float64(a.pushErrors.Load()), at)
	if lp := a.lastPush.Load(); lp > 0 {
		writeSample(w, "beacon_probe_last_push_timestamp_seconds", base, "", float64(lp), at)
	}
	if a.cfg.Host != nil {
		if rss, ok := a.cfg.Host.SelfRSS(); ok {
			writeSample(w, "process_resident_memory_bytes", base, "", rss, at)
		}
	}
}

// Status is the agent's own state for its local /metrics, a look by hand or an install check: when it
// last pushed, how many pushes failed since it started, and what waits in the queue.
func (a *Agent) Status() []probe.Sample {
	files, size := a.queued()
	out := []probe.Sample{
		{Name: "beacon_probe_push_errors_total", Help: "Pushes to the gateway that failed since the agent started", Type: "counter", Value: float64(a.pushErrors.Load())},
		{Name: "beacon_probe_queue_batches", Help: "Batches waiting on disk for the gateway", Type: "gauge", Value: float64(len(files))},
		{Name: "beacon_probe_queue_bytes", Help: "Bytes waiting on disk for the gateway", Type: "gauge", Value: float64(size)},
	}
	if lp := a.lastPush.Load(); lp > 0 {
		out = append(out, probe.Sample{Name: "beacon_probe_last_push_timestamp_seconds", Help: "When the gateway last accepted a push", Type: "gauge", Value: float64(lp)})
	}
	return out
}

func countTargets(gs []targets.Group) int {
	n := 0
	for _, g := range gs {
		n += len(g.Targets)
	}
	return n
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// writeSample writes name{base…,extra} value timestamp_ms.
func writeSample(w *bytes.Buffer, name string, base map[string]string, extra string, v float64, at time.Time) {
	w.WriteString(name)
	w.WriteByte('{')
	keys := slices.Sorted(maps.Keys(base))
	for i, k := range keys {
		if i > 0 {
			w.WriteByte(',')
		}
		w.WriteString(k + `="` + labelEscaper.Replace(base[k]) + `"`)
	}
	if extra != "" {
		if len(keys) > 0 {
			w.WriteByte(',')
		}
		w.WriteString(extra)
	}
	w.WriteString("} " + strconv.FormatFloat(v, 'g', -1, 64) + " " + strconv.FormatInt(at.UnixMilli(), 10) + "\n")
}

// writeTextLine writes a sample line from a textfile (hostmetrics.Textfile: a name, perhaps labels in
// braces, whose values hold no closing brace, a value and perhaps a timestamp) with the job label, unless
// the line gives one of its own, and the timestamp at in place of its own.
func writeTextLine(w *bytes.Buffer, line, job string, at time.Time) {
	series, rest := line, ""
	if i := strings.IndexAny(line, "{ "); i >= 0 {
		series, rest = line[:i], line[i:]
	}
	labels := ""
	if strings.HasPrefix(rest, "{") {
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return
		}
		labels, rest = strings.TrimSpace(rest[1:end]), rest[end+1:]
	}
	f := strings.Fields(rest)
	if len(f) == 0 {
		return
	}
	if !givesLabel(labels, "job") {
		if labels != "" && !strings.HasSuffix(labels, ",") {
			labels += ","
		}
		labels += `job="` + job + `"`
	}
	w.WriteString(series + "{" + labels + "} " + f[0] + " " + strconv.FormatInt(at.UnixMilli(), 10) + "\n")
}

// givesLabel reports whether labels, as they are inside a sample's braces (a="b",c="d"), give the label
// called name.
func givesLabel(labels, name string) bool {
	for s := labels; ; {
		s = strings.TrimLeft(s, " \t,")
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			return false
		}
		if strings.TrimSpace(s[:eq]) == name {
			return true
		}
		if s = strings.TrimLeft(s[eq+1:], " \t"); !strings.HasPrefix(s, `"`) {
			return false
		}
		i := 1
		for ; i < len(s) && s[i] != '"'; i++ {
			if s[i] == '\\' {
				i++
			}
		}
		if i >= len(s) {
			return false
		}
		s = s[i+1:]
	}
}

// ---- Pushing and the queue

func (a *Agent) send(ctx context.Context, gz []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Gateway+"/api/v1/import/prometheus", bytes.NewReader(gz))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.cfg.Token)
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("User-Agent", "beacon-probe/"+version.Version)
	resp, err := a.cfg.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 != 2 {
		return &pushError{code: resp.StatusCode, msg: strings.TrimSpace(string(body))}
	}
	return nil
}

type pushError struct {
	code int
	msg  string
}

func (e *pushError) Error() string { return fmt.Sprintf("push: %d %s", e.code, e.msg) }

// permanent reports a refusal that retrying cannot fix (the batch is dropped, not queued): the token
// is wrong or the machine has expired.
func permanent(err error) bool {
	var pe *pushError
	return errors.As(err, &pe) && (pe.code == http.StatusUnauthorized || pe.code == http.StatusForbidden || pe.code == http.StatusBadRequest)
}

// push sends the batch; on failure it queues it. Then it sends what was queued, oldest first. One push
// at a time: the cycle's and those of requests to probe on demand take turns.
func (a *Agent) push(ctx context.Context, batch []byte) error {
	a.pushMu.Lock()
	defer a.pushMu.Unlock()
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(batch)
	_ = zw.Close()
	err := a.send(ctx, gz.Bytes())
	if err != nil {
		a.pushErrors.Add(1)
		a.pushing = false
		if !permanent(err) {
			a.enqueue(gz.Bytes())
		}
		return err
	}
	a.lastPush.Store(a.cfg.Now().Unix())
	if !a.pushing { // the first push, or the first after failures: whoever runs the agent by hand sees it works
		a.pushing = true
		a.cfg.Log.Info("the gateway accepted the results; from now on only failures are logged", "gateway", a.cfg.Gateway)
	}
	files, _ := a.queued()
	for i, f := range files {
		if i >= 10 { // the rest next time, so a long outage does not delay a cycle much
			break
		}
		b, err := os.ReadFile(f) //nolint:gosec // our own queue
		if err == nil {
			err = a.send(ctx, b)
		}
		if err != nil && !permanent(err) {
			a.pushErrors.Add(1)
			return fmt.Errorf("queued batch: %w", err)
		}
		_ = os.Remove(f)
	}
	return nil
}

func (a *Agent) enqueue(gz []byte) {
	name := filepath.Join(a.queueDir(), strconv.FormatInt(a.cfg.Now().UnixNano(), 10)+".prom.gz")
	if err := writeAtomic(name, gz); err != nil {
		a.cfg.Log.Error("cannot queue a batch", "err", err)
		return
	}
	files, size := a.queued()
	for len(files) > 0 && size > a.cfg.MaxQueue {
		if st, err := os.Stat(files[0]); err == nil {
			size -= st.Size()
		}
		_ = os.Remove(files[0])
		files = files[1:]
		a.cfg.Log.Warn("queue full: dropped the oldest batch")
	}
}

// queued lists the queued batches, oldest first, and their total size.
func (a *Agent) queued() ([]string, int64) {
	files, _ := filepath.Glob(filepath.Join(a.queueDir(), "*.prom.gz"))
	sort.Strings(files) // names are unix nanoseconds of the same length for centuries
	var size int64
	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			size += st.Size()
		}
	}
	return files, size
}
