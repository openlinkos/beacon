package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/exercise"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/router"
)

// Beacon judges its monitors itself, from the results the probes push through the gateway (and the
// pushes of jobs), rather than leaving it to rules in the time-series database: a monitor's retries,
// interval, pause, upside-down mode and maintenance are its own, and no rule language says them well.
// Its alerts go to the router as the rule engine's do, so cards, escalation, agents' hooks, silences
// and the evidence work as they always have; the rule engine stays for host metrics and custom rules.
//
// One location's result counts as failing once it has failed more times in a row than the monitor's
// retries. The monitor is down when the locations failing are at least two and at least half of those
// reporting (one, when only one reports), as the reference rules always had it, so that one location's
// hiccup pages nobody; it is up again on the first success that breaks that, unless another location is
// retrying meanwhile: a retry (pending) neither begins an outage nor ends one. A location reporting
// nothing for three intervals (and at least two minutes) is not counted. A push monitor is down once
// its job has missed as many intervals as its retries allow.

// Result is one check of a monitor: from a probe location, or a push (Location empty).
type Result struct {
	Monitor      string
	Location     string
	At           time.Time
	OK           bool // as checked, before upside-down
	Reason       string
	Seen         string // what a failed check compared and did not take, as the server said it
	Latency      time.Duration
	HTTPStatus   int
	CertExpiry   time.Time
	DomainExpiry time.Time
	Message      string
	Players      *Players // a game server's
	Path         string   // a tailscale ping's: PathDirect or PathRelayed
}

// StateStore keeps the evaluator's state; *store.Store has it.
type StateStore interface {
	MonitorStates() (map[string][]byte, error)
	PutMonitorStates(map[string][]byte) error
}

// Deps are what the evaluator needs. Locations are the probe locations expected to report now, by id,
// with their region; Reporting says whether one is being heard, and without it a new monitor waits for
// none. Maintenance says whether a person's maintenance window covers a monitor at a time; Post takes the
// monitors' alerts (the router's Ingest as the rule engine). Store, Reporting, Maintenance, Post, Now and
// Log may be nil.
type Deps struct {
	Monitors    func() []Monitor
	Locations   func() map[string]string
	Reporting   func(location string) bool
	Maintenance func(id string, at time.Time) bool
	Post        func(sender string, alerts []router.Postable) error
	Store       StateStore
	Now         func() time.Time
	Log         *slog.Logger
	// Runbooks is where an alert's runbook lives: the alert's name and .md are added.
	Runbooks string
}

// away is a gap between two looks at the clock that is no slow tick: the machine slept, or the process was
// stopped, and heard nobody meanwhile.
const away = time.Minute

// Evaluator holds every monitor's state; seq is the last change of state's Seq. since is when it began to
// listen, and looked when it last looked at the clock.
type Evaluator struct {
	d             Deps
	mu            sync.Mutex
	states        map[string]*state
	dirty         map[string]bool
	seq           uint64
	since, looked time.Time

	loaded   chan struct{} // closed once Run has read the states (Loaded)
	loadOnce sync.Once
}

// New makes an evaluator with the states the store holds.
func New(d Deps) *Evaluator {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.Runbooks == "" {
		d.Runbooks = "https://github.com/openlinkos/beacon/blob/main/deploy/runbooks/"
	}
	e := &Evaluator{d: d, states: map[string]*state{}, dirty: map[string]bool{}, loaded: make(chan struct{})}
	e.Reload()
	return e
}

// Loaded is closed once Run has read the monitors' states from the store, as it does when it starts:
// results observed before then are lost to that reading, so a probe in Beacon's own process waits for it.
func (e *Evaluator) Loaded() <-chan struct{} { return e.loaded }

// Reload reads the states from the store, as a new leader does.
func (e *Evaluator) Reload() {
	now := e.d.Now().Round(0)
	e.mu.Lock()
	e.since, e.looked = now, now
	e.mu.Unlock()
	if e.d.Store == nil {
		return
	}
	raw, err := e.d.Store.MonitorStates()
	if err != nil {
		e.d.Log.Error("monitor states could not be read; starting from what is in memory", "err", err)
		return
	}
	states, seq := map[string]*state{}, uint64(0)
	for id, b := range raw {
		s := &state{}
		if err := json.Unmarshal(b, s); err != nil {
			e.d.Log.Warn("a monitor's stored state could not be read; it starts afresh", "monitor", id, "err", err)
			continue
		}
		if s.Locations == nil {
			s.Locations = map[string]*locState{}
		}
		if s.Alerts == nil {
			s.Alerts = map[string]*alertState{}
		}
		for _, ev := range s.Events {
			seq = max(seq, ev.Seq)
		}
		if n := len(s.Events); s.Status == StatusPending && s.Before == nil && n > 0 { // stored before Beacon kept it
			ev := s.Events[n-1]
			s.Before = &held{Status: ev.Status, Since: ev.At, Reason: ev.Reason, Facts: ev.Facts, Failing: ev.Locations}
		}
		states[id] = s
	}
	e.mu.Lock()
	e.states, e.dirty, e.seq = states, map[string]bool{}, max(e.seq, seq)
	e.mu.Unlock()
}

// listen notes that Beacon takes results at now, and since when: after a gap it begins anew. It goes by the
// wall clock, as the results do; the monotonic one stands still while the machine sleeps. e.mu is held.
func (e *Evaluator) listen(now time.Time) {
	now = now.Round(0)
	if now.Sub(e.looked) > away {
		e.since = now
	}
	e.looked = now
}

// Flush stores the states that changed.
func (e *Evaluator) Flush() {
	if e.d.Store == nil {
		return
	}
	e.mu.Lock()
	out := make(map[string][]byte, len(e.dirty))
	for id := range e.dirty {
		if s, ok := e.states[id]; ok {
			out[id], _ = json.Marshal(s)
		} else {
			out[id] = nil
		}
	}
	e.dirty = map[string]bool{}
	e.mu.Unlock()
	if err := e.d.Store.PutMonitorStates(out); err != nil {
		e.d.Log.Error("monitor states could not be stored", "err", err)
		e.mu.Lock()
		for id := range out {
			e.dirty[id] = true
		}
		e.mu.Unlock()
	}
}

// Run evaluates every tick, posts the alerts and stores what changed, until ctx ends. The leading
// instance runs it.
func (e *Evaluator) Run(ctx context.Context, tick time.Duration) {
	e.Reload()
	e.loadOnce.Do(func() { close(e.loaded) })
	t := time.NewTicker(tick)
	defer t.Stop()
	flush := time.NewTicker(30 * time.Second)
	defer flush.Stop()
	defer e.Flush()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.Tick()
		case <-flush.C:
			e.Flush()
		}
	}
}

func (e *Evaluator) monitors() map[string]Monitor {
	out := map[string]Monitor{}
	for _, m := range e.d.Monitors() {
		out[m.ID] = m
	}
	return out
}

// get is the state of m, made when there is none; e.mu is held.
func (e *Evaluator) get(id string, now time.Time) *state {
	s, ok := e.states[id]
	if !ok {
		s = newState(now)
		e.states[id] = s
	}
	return s
}

// Observe takes results as they arrive and judges their monitors at once.
func (e *Evaluator) Observe(results []Result) {
	if len(results) == 0 {
		return
	}
	ms := e.monitors()
	now := e.d.Now()
	locs := e.locations()
	slices.SortStableFunc(results, func(a, b Result) int { return a.At.Compare(b.At) })
	e.mu.Lock()
	defer e.mu.Unlock()
	e.listen(now)
	for _, r := range results {
		m, ok := ms[r.Monitor]
		if !ok || m.Paused || m.Type == TypeGroup {
			continue
		}
		s := e.get(m.ID, now)
		s.resume(false, now)
		if m.Type == TypePush {
			e.observePush(m, s, r, now)
			continue
		}
		if r.Location == "" || !m.CheckedFrom(r.Location, locs) {
			continue
		}
		l := s.Locations[r.Location]
		if l == nil {
			l = &locState{}
			s.Locations[r.Location] = l
		}
		if !r.At.After(l.At) {
			continue // a batch sent again, or one queued while a newer one went through
		}
		ok, reason := m.judge(r.OK, r.Reason)
		l.At, l.OK, l.Reason, l.HTTPStatus, l.Seen = r.At, ok, reason, r.HTTPStatus, cleanSeen(r.Seen)
		l.LatencyMS = float64(r.Latency) / float64(time.Millisecond)
		if !r.CertExpiry.IsZero() {
			l.CertExpiry = r.CertExpiry
		}
		if !r.DomainExpiry.IsZero() {
			l.DomainExpiry = r.DomainExpiry
		}
		if ok {
			l.Failures = 0
		} else {
			l.Failures++
		}
		e.settle(m, s, s.judgedAt(r.At, now), locs)
		b := Beat{At: r.At, Status: s.Status, OK: ok, Location: r.Location, Reason: reason, Players: r.Players, Path: r.Path}
		if r.Latency > 0 {
			ms := l.LatencyMS
			b.LatencyMS = &ms
		}
		s.addBeat(b, m.every())
		e.dirty[m.ID] = true
	}
}

// judge is a check's outcome as the monitor counts it: inverted when it is upside down.
func (m *Monitor) judge(ok bool, reason string) (bool, string) {
	if m.UpsideDown {
		if ok {
			return false, "upside_down"
		}
		return true, ""
	}
	if !ok && reason == "" {
		reason = "failed"
	}
	if ok {
		reason = ""
	}
	return ok, reason
}

// CheckedFrom reports whether the location (id to region in locs) checks the monitor and is expected to report.
func (m *Monitor) CheckedFrom(loc string, locs map[string]string) bool {
	region, ok := locs[loc]
	if !ok {
		return false
	}
	if len(m.Locations) == 0 && len(m.Regions) == 0 {
		return true
	}
	return slices.Contains(m.Locations, loc) || slices.Contains(m.Regions, region)
}

func (e *Evaluator) locations() map[string]string {
	if e.d.Locations == nil {
		return map[string]string{}
	}
	return e.d.Locations()
}

// every is the monitor's interval: the most time one of its checks speaks for.
func (m *Monitor) every() time.Duration {
	if m.Interval <= 0 {
		return DefaultInterval * time.Second
	}
	return time.Duration(m.Interval) * time.Second
}

// staleAfter is how long a location's last result counts.
func (m *Monitor) staleAfter() time.Duration {
	return max(3*time.Duration(m.RetryEvery())*time.Second, time.Duration(m.Interval)*time.Second+2*time.Minute)
}

// pickUp is how long a probe may take to learn of a monitor made or resumed: it asks once a minute.
const pickUp = time.Minute

// awaited reports whether a location that checks the monitor, and has no result that counts at time at, is
// still to be heard: Beacon was away and could not take its later ones, or the monitor was just made or
// resumed and the location is reporting, and it has not had the time to check once. That is the monitor's
// interval (a longer one for retries, or until it learns of the monitor) and as long as a check may take.
// e.mu is held.
func (e *Evaluator) awaited(m *Monitor, s *state, id string, at time.Time) bool {
	every, check := max(m.every(), time.Duration(m.RetryEvery())*time.Second), time.Duration(m.Timeout)*time.Second
	var last time.Time
	if l := s.Locations[id]; l != nil {
		last = l.At
		switch {
		case at.Sub(last) <= m.staleAfter():
			return false
		case last.Before(e.since) && at.Before(e.since.Add(every+check)):
			return true
		}
	}
	began := s.FirstSeen
	if s.Resumed.After(began) {
		began = s.Resumed
	}
	return last.Before(began) && at.Before(began.Add(max(every, pickUp)+check)) && e.d.Reporting != nil && e.d.Reporting(id)
}

func (e *Evaluator) observePush(m Monitor, s *state, r Result, now time.Time) {
	if r.At.IsZero() {
		r.At = now
	}
	ok, reason := m.judge(r.OK, r.Reason)
	if ok {
		if !r.At.After(s.LastPush) {
			return
		}
		s.LastPush = r.At
	}
	l := s.Locations[""]
	if l == nil {
		l = &locState{}
		s.Locations[""] = l
	}
	message, latency := clip(r.Message, 200), float64(r.Latency)/float64(time.Millisecond)
	if !r.At.Before(l.At) { // one overtaken by a later push is not the job's last word
		l.At, l.OK, l.Reason, l.Message, l.LatencyMS = r.At, ok, reason, message, latency
		if ok {
			l.Failures = 0
		} else {
			l.Failures++
		}
	}
	at := s.judgedAt(r.At, now)
	e.settle(m, s, at, nil)
	b := Beat{At: r.At, Status: s.Status, OK: ok, Reason: reason, Message: message}
	if r.Latency > 0 {
		b.LatencyMS = &latency
	}
	s.addBeat(b, m.every())
	// a push that waited on its way may have been followed by silence long enough to count
	for n := 1; n <= m.Retries+1; n++ {
		if due := s.LastPush.Add(time.Duration(n) * m.every()); due.After(at) && !due.After(now) {
			e.settle(m, s, due, nil)
		}
	}
	e.dirty[m.ID] = true
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// settle works out the monitor's state at time at from its locations (or pushes), and records a
// change; e.mu is held.
func (e *Evaluator) settle(m Monitor, s *state, at time.Time, locs map[string]string) {
	next, reason, failing := e.judgeState(m, s, at, locs)
	if next == "" {
		return
	}
	e.setState(s, next, reason, m.failingFacts(s, reason, failing), failing, at)
}

// judgeState is the state the monitor's results put it in at time at, why, and the locations failing;
// "" keeps the state it has: there is no fresh result to judge from, or the locations still to be heard
// (awaited) could change the answer, so that whichever reports first does not decide for all. One that
// passes does for a monitor that has no state yet: it is up, until enough of them fail.
func (e *Evaluator) judgeState(m Monitor, s *state, at time.Time, locs map[string]string) (string, string, []string) {
	switch {
	case m.Paused:
		return StatusPaused, "", nil
	case e.d.Maintenance != nil && e.d.Maintenance(m.ID, at):
		return StatusMaintenance, "", nil
	}
	if m.Type == TypePush {
		return e.judgePush(m, s, at)
	}
	reporting, awaited, failing, retrying := 0, 0, []string{}, false
	reasons := map[string]int{}
	for id, l := range s.Locations {
		if locs != nil && !m.CheckedFrom(id, locs) {
			continue
		}
		if at.Sub(l.At) > m.staleAfter() {
			if e.awaited(&m, s, id, at) {
				awaited++
			}
			continue
		}
		reporting++
		switch {
		case l.Failures > m.Retries:
			failing = append(failing, id)
			reasons[l.Reason]++
		case l.Failures > 0:
			retrying = true
		}
	}
	for id := range locs {
		if s.Locations[id] == nil && m.CheckedFrom(id, locs) && e.awaited(&m, s, id, at) {
			awaited++
		}
	}
	slices.Sort(failing)
	if reporting == 0 {
		return "", "", nil
	}
	n := len(failing)
	if awaited > 0 && (n < 2 || n*2 < reporting+awaited) && (n > 0 || !s.unjudged()) {
		return "", "", nil
	}
	reason := topReason(reasons)
	switch {
	case n > 0 && (reporting == 1 || n >= 2 && n*2 >= reporting):
		return StatusDown, reason, failing
	case n > 0:
		return StatusDegraded, reason, failing
	case retrying:
		return StatusPending, "", nil
	}
	return StatusUp, "", nil
}

// topReason is the most frequent reason, the first by name on a tie.
func topReason(reasons map[string]int) string {
	best, n := "", 0
	for _, r := range slices.Sorted(maps.Keys(reasons)) {
		if reasons[r] > n {
			best, n = r, reasons[r]
		}
	}
	return best
}

// judgePush is a push monitor's state at time at: down once its last push said down past the retries,
// or once it has missed more intervals than its retries allow.
func (e *Evaluator) judgePush(m Monitor, s *state, at time.Time) (string, string, []string) {
	every := time.Duration(m.Interval) * time.Second
	since := s.LastPush
	if since.IsZero() {
		since = s.FirstSeen
	}
	if s.Resumed.After(since) {
		since = s.Resumed
	}
	l := s.Locations[""]
	missed := int(at.Sub(since) / every)
	switch {
	case l != nil && !l.OK && l.Failures > m.Retries:
		return StatusDown, l.Reason, nil
	case missed > m.Retries:
		return StatusDown, "no_push", nil
	case l != nil && !l.OK, missed > 0:
		return StatusPending, "", nil
	case s.LastPush.IsZero():
		return StatusUnknown, "", nil
	}
	return StatusUp, "", nil
}

// Tick judges what time alone changes (push monitors that missed their interval, locations that went
// quiet, maintenance and pause, groups) and posts every monitor's alerts.
func (e *Evaluator) Tick() {
	ms := e.monitors()
	now := e.d.Now()
	locs := e.locations()
	var out []router.Postable
	e.mu.Lock()
	e.listen(now)
	for id := range e.states {
		if _, ok := ms[id]; !ok {
			out = append(out, e.resolveAll(e.states[id], now)...)
			delete(e.states, id)
			e.dirty[id] = true
		}
	}
	ids := slices.Sorted(maps.Keys(ms))
	// groups last, so that they see their members' states of this tick
	slices.SortStableFunc(ids, func(a, b string) int {
		ga, gb := ms[a].Type == TypeGroup, ms[b].Type == TypeGroup
		switch {
		case ga == gb:
			return 0
		case ga:
			return 1
		}
		return -1
	})
	for _, id := range ids {
		m := ms[id]
		s := e.get(id, now)
		before := s.Status
		s.resume(m.Paused, now)
		if m.Type == TypeGroup {
			e.settleGroup(m, s, ms, now)
		} else {
			e.settle(m, s, now, locs)
		}
		missed := e.missedBeats(m, s, now)
		beat := s.Status != before && (m.Type == TypeGroup || s.Status == StatusPaused || s.Status == StatusMaintenance) ||
			m.groupBeatDue(s, now)
		if beat {
			s.addBeat(Beat{At: now, Status: s.Status, OK: s.Status != StatusDown, Reason: s.Reason}, m.every())
		}
		if beat || missed || s.Status != before {
			e.dirty[id] = true
		}
		out = append(out, e.alerts(m, s, ms, now, locs)...)
	}
	e.mu.Unlock()
	if len(out) > 0 && e.d.Post != nil {
		if err := e.d.Post("", out); err != nil {
			e.d.Log.Error("monitor alerts could not be posted", "err", err)
		}
	}
}

// missedBeats gives a push monitor a beat for each interval its job lets pass without a push, as Uptime
// Kuma does, so that its bar and its uptime count the time it is silent rather than only the change: at
// the end of the interval, in the state it is in then. A gap in Beacon's own judging (it stopped, or the
// monitor was paused) has one beat, at the end of its last interval, as no job can report to a Beacon
// that is not listening. It reports whether it gave one; e.mu is held.
func (e *Evaluator) missedBeats(m Monitor, s *state, now time.Time) bool {
	every := time.Duration(m.Interval) * time.Second
	if m.Type != TypePush || m.Paused || every <= 0 {
		return false
	}
	last := s.FirstSeen
	if s.Resumed.After(last) {
		last = s.Resumed
	}
	if n := len(s.Beats); n > 0 && s.Beats[n-1].At.After(last) {
		last = s.Beats[n-1].At
	}
	if l := s.Locations[""]; l != nil && l.At.After(last) {
		last = l.At
	}
	n := now.Sub(last) / every
	if n < 1 {
		return false
	}
	at := last.Add(n * every)
	status, _, _ := e.judgeState(m, s, at, nil)
	s.addBeat(Beat{At: at, Status: status, Reason: "no_push"}, every)
	return true
}

// groupBeatDue says whether a group's next beat is due. A group checks nothing itself, so besides each
// change it beats every interval with the state its monitors give it, as Uptime Kuma's do, for its
// heartbeat bar and its uptime; not while paused, nor before anything is known.
func (m *Monitor) groupBeatDue(s *state, now time.Time) bool {
	if m.Type != TypeGroup || s.Status == StatusPaused || s.Status == StatusUnknown {
		return false
	}
	n := len(s.Beats)
	return n == 0 || now.Sub(s.Beats[n-1].At) >= time.Duration(m.Interval)*time.Second
}

// settleGroup gives a group the worst state of its members.
func (e *Evaluator) settleGroup(m Monitor, s *state, ms map[string]Monitor, now time.Time) {
	switch {
	case m.Paused:
		e.setState(s, StatusPaused, "", Facts{}, nil, now)
		return
	case e.d.Maintenance != nil && e.d.Maintenance(m.ID, now):
		e.setState(s, StatusMaintenance, "", Facts{}, nil, now)
		return
	}
	worst, members, reason, facts := StatusUnknown, []string{}, "", Facts{}
	rank := func(st string) int { return len(Statuses) - slices.Index(Statuses, st) }
	for _, c := range ms {
		if c.Parent != m.ID {
			continue
		}
		cs := e.states[c.ID]
		if cs == nil {
			continue
		}
		st := cs.Status
		if st == StatusMaintenance || st == StatusPaused {
			continue
		}
		if st == StatusDown || st == StatusDegraded {
			members = append(members, c.ID)
		}
		if worst == StatusUnknown || rank(st) > rank(worst) {
			worst, reason, facts = st, cs.Reason, cs.Facts
		}
	}
	slices.Sort(members)
	if worst == StatusDegraded {
		worst = StatusDown // a group is down when one of its monitors is
	}
	e.setState(s, worst, reason, facts, members, now)
}

// setState puts the monitor in the state next from at on, and records the change. A retry is not news, nor
// is coming back from one to the state it interrupted, which goes on as if there had been none. One that
// interrupted an outage did not end it: the change after it says how long the outage lasted, the retry
// included. e.mu is held.
func (e *Evaluator) setState(s *state, next, reason string, facts Facts, failing []string, at time.Time) {
	if at.Before(s.Since) {
		at = s.Since // changes follow each other, even when a clock was set back
	}
	was := held{Status: s.Status, Since: s.Since, Reason: s.Reason, Facts: s.Facts, Failing: s.Failing}
	s.Failing = failing
	switch next {
	case s.Status:
		if next == StatusDown || next == StatusDegraded {
			s.Reason, s.Facts = reason, facts
		}
		return
	case StatusPending:
		s.Before = &was
		s.Status, s.Since, s.Reason, s.Facts = next, at, reason, facts
		return
	}
	silent := false
	if before := s.Before; before != nil {
		s.Before = nil
		switch before.Status {
		case next:
			silent, at = true, before.Since
		case StatusDown, StatusDegraded:
			was = *before
		}
	}
	if !silent {
		ev := Event{At: at, Status: next, Previous: was.Status, Reason: reason, Facts: facts, Locations: failing}
		if !was.Since.IsZero() && was.Status != StatusUnknown {
			ev.DurationSeconds = at.Sub(was.Since).Seconds()
		}
		e.record(s, ev)
	}
	s.Status, s.Since, s.Reason, s.Facts = next, at, reason, facts
}

// record keeps a change of s's state, numbered in the order changes are recorded; e.mu is held.
func (e *Evaluator) record(s *state, ev Event) {
	e.seq++
	ev.Seq = e.seq
	s.addEvent(ev)
}

// The alerts a monitor raises, by name.
const (
	AlertDown       = "ServiceDown"
	AlertDegraded   = "ServiceDegraded"
	AlertMainland   = "MainlandPathDegraded"
	AlertCert       = "CertificateExpiring"
	AlertDomain     = "DomainExpiring"
	degradedFor     = 5 * time.Minute
	alertLife       = 3 * time.Minute // a firing alert not posted again within this resolves
	criticalExpiry  = 7 * 24 * time.Hour
	expiryFreshness = 2 * time.Hour // how recent a certificate's or domain's date must be
)

// alerts are what the monitor raises now, firing and those it resolves (ms are the monitors, for a
// group's); e.mu is held.
func (e *Evaluator) alerts(m Monitor, s *state, ms map[string]Monitor, now time.Time, locs map[string]string) []router.Postable {
	want := map[string]router.Postable{}
	base := m.ResultLabels()
	delete(base, "module")
	if m.Type == TypePush {
		base["heartbeat"] = m.ID
	}
	desc := m.Name
	if desc == "" {
		desc = m.ID
	}
	from := func(failing []string) string {
		if len(failing) == 0 || m.Type == TypeGroup {
			return ""
		}
		return " from " + strings.Join(failing, ", ")
	}
	quiet := s.Status == StatusMaintenance || s.Status == StatusPaused
	down := s.outage()
	if down != nil {
		a := router.Postable{Labels: withName(base, AlertDown), Annotations: map[string]string{
			"summary":     desc + " is down",
			"description": fmt.Sprintf("%s is down%s: %s.", desc, from(down.Failing), Why(i18n.EN, reasonOr(down.Reason), down.Facts)),
			"runbook":     e.d.Runbooks + AlertDown + ".md",
			"reason":      down.Reason,
			"monitor":     m.ID,
		}}
		down.annotate(a.Annotations)
		switch {
		case m.Type == TypeGroup && len(down.Failing) > 0:
			words, codes, statuses := e.members(down.Failing, ms)
			a.Annotations["description"] = fmt.Sprintf("%s is down: %s.", desc, words)
			a.Annotations["members"] = codes
			if statuses != "" {
				a.Annotations["members_http"] = statuses
			}
		case len(down.Failing) > 0:
			a.Annotations["locations"] = strings.Join(down.Failing, ", ")
		}
		if m.ID == "drill" {
			a.Annotations[exercise.ActiveAtAnnotation] = strconv.FormatInt(down.Since.UnixMilli(), 10)
		}
		want[AlertDown] = a
	}
	// partial failures, and the mainland's path: warnings, after five minutes
	failing := len(s.Failing)
	if s.Status == StatusDegraded && failing >= 2 && !quiet {
		if s.DegradedSince.IsZero() {
			s.DegradedSince = now
		}
		if now.Sub(s.DegradedSince) >= degradedFor {
			a := router.Postable{Labels: warning(base, AlertDegraded), Annotations: map[string]string{
				"summary":     desc + " fails from some probe locations",
				"description": fmt.Sprintf("%s fails%s, fewer than half of the locations that check it: %s.", desc, from(s.Failing), Why(i18n.EN, reasonOr(s.Reason), s.Facts)),
				"runbook":     e.d.Runbooks + AlertDegraded + ".md", "monitor": m.ID,
				"reason": s.Reason, "locations": strings.Join(s.Failing, ", "),
			}}
			s.annotate(a.Annotations)
			want[AlertDegraded] = a
		}
	} else {
		s.DegradedSince = time.Time{}
	}
	if m.Type != TypePush && m.Type != TypeGroup && !quiet && down == nil && e.mainlandOnly(m, s, now, locs) {
		if s.MainlandSince.IsZero() {
			s.MainlandSince = now
		}
		if now.Sub(s.MainlandSince) >= degradedFor {
			want[AlertMainland] = router.Postable{Labels: warning(base, AlertMainland), Annotations: map[string]string{
				"summary":     desc + " is unreachable from mainland China",
				"description": "Every mainland probe location fails " + desc + " while the overseas ones succeed: most likely the path from mainland China, not the service itself.",
				"runbook":     e.d.Runbooks + AlertMainland + ".md", "monitor": m.ID,
			}}
		}
	} else {
		s.MainlandSince = time.Time{}
	}
	if before := m.WarnDays(); before > 0 && !m.Paused {
		cert, domain := s.expiries(now)
		warn := time.Duration(before) * 24 * time.Hour
		for name, at := range map[string]time.Time{AlertCert: cert, AlertDomain: domain} {
			if at.IsZero() || at.Sub(now) >= warn {
				continue
			}
			sev := "warning"
			if at.Sub(now) < criticalExpiry {
				sev = "critical"
			}
			what := "certificate"
			if name == AlertDomain {
				what = "domain"
			}
			labels := withName(base, name)
			labels["severity"] = sev
			want[name] = router.Postable{Labels: labels, Annotations: map[string]string{
				"summary":     fmt.Sprintf("The %s of %s expires in %s", what, desc, days(at.Sub(now))),
				"description": fmt.Sprintf("The %s of %s expires on %s. Renew it, or say what renews it.", what, desc, at.UTC().Format(time.DateOnly)),
				"runbook":     e.d.Runbooks + map[string]string{AlertCert: "CertificateExpiring", AlertDomain: "ResourceExpiring"}[name] + ".md",
				"monitor":     m.ID,
			}}
		}
	}
	var out []router.Postable
	for name, a := range want {
		st := s.Alerts[name]
		if st == nil || !st.Resolved.IsZero() || !maps.Equal(st.Labels, a.Labels) {
			if st != nil && st.Resolved.IsZero() && !maps.Equal(st.Labels, a.Labels) {
				out = append(out, router.Postable{Labels: st.Labels, StartsAt: st.Starts, EndsAt: now})
			}
			start := now
			if name == AlertDown {
				start = down.Since
			}
			st = &alertState{Name: name, Labels: a.Labels, Starts: start, Judged: now}
			s.Alerts[name] = st
			e.dirty[m.ID] = true
		}
		if name == AlertDown && m.ID == "drill" && !st.Judged.IsZero() {
			a.Annotations[exercise.JudgedAtAnnotation] = strconv.FormatInt(st.Judged.UnixMilli(), 10)
		}
		a.StartsAt, a.EndsAt = st.Starts, now.Add(alertLife)
		out = append(out, a)
	}
	for name, st := range s.Alerts {
		if _, firing := want[name]; firing || !st.Resolved.IsZero() {
			continue
		}
		st.Resolved = now
		e.dirty[m.ID] = true
		out = append(out, router.Postable{Labels: st.Labels, StartsAt: st.Starts, EndsAt: now})
	}
	return out
}

// members are a group's monitors failing, as its alert says them: by name and why in words for people
// (Shop API (Connection failed), Shop web (HTTP 502, expected 2xx)), by id with the reason for agents and
// webhooks (shop-api: connect, shop-web: http_status), and by id with the HTTP status that reason saw
// (shop-web: 502); e.mu is held.
func (e *Evaluator) members(failing []string, ms map[string]Monitor) (words, codes, statuses string) {
	var w, c, h []string
	for _, id := range failing {
		name, reason, facts := id, "", Facts{}
		if m, ok := ms[id]; ok && m.Name != "" {
			name = m.Name
		}
		if st := e.states[id]; st != nil {
			if reason, facts = st.Reason, st.Facts; st.Before != nil {
				reason, facts = st.Before.Reason, st.Before.Facts // retrying; why it failed before
			}
		}
		w = append(w, fmt.Sprintf("%s (%s)", name, Why(i18n.EN, reasonOr(reason), facts)))
		c = append(c, strings.TrimSuffix(id+": "+reason, ": "))
		if _, err := strconv.Atoi(facts.Seen); err == nil && reason == "http_status" {
			h = append(h, id+": "+facts.Seen)
		}
	}
	return strings.Join(w, ", "), strings.Join(c, ", "), strings.Join(h, ", ")
}

// resolveAll resolves what a removed monitor still raised.
func (e *Evaluator) resolveAll(s *state, now time.Time) []router.Postable {
	var out []router.Postable
	for _, st := range s.Alerts {
		if st.Resolved.IsZero() {
			out = append(out, router.Postable{Labels: st.Labels, StartsAt: st.Starts, EndsAt: now})
		}
	}
	return out
}

func withName(base map[string]string, name string) map[string]string {
	l := maps.Clone(base)
	l["alertname"] = name
	return l
}

// warning is the labels of a partial-failure alert: always a warning, of the service and its failure
// domain, as the reference rules had them.
func warning(base map[string]string, name string) map[string]string {
	l := map[string]string{"alertname": name, "service": base["service"], "monitor": base["monitor"], "severity": "warning"}
	if fd := base["failure_domain"]; fd != "" {
		l["failure_domain"] = fd
	}
	return l
}

func reasonOr(r string) string {
	if r == "" {
		return "no reason given"
	}
	return r
}

func days(d time.Duration) string {
	n := int(d.Hours() / 24)
	if n == 1 {
		return "1 day"
	}
	return strconv.Itoa(n) + " days"
}

// expiries are the earliest certificate and domain expiry the locations saw lately.
func (s *state) expiries(now time.Time) (cert, domain time.Time) {
	for _, l := range s.Locations {
		if now.Sub(l.At) > expiryFreshness {
			continue
		}
		if !l.CertExpiry.IsZero() && (cert.IsZero() || l.CertExpiry.Before(cert)) {
			cert = l.CertExpiry
		}
		if !l.DomainExpiry.IsZero() && (domain.IsZero() || l.DomainExpiry.Before(domain)) {
			domain = l.DomainExpiry
		}
	}
	return cert, domain
}

// mainlandOnly reports whether every mainland location reporting fails the monitor while no overseas
// one does. While some are still to be heard (awaited), it is what it was. e.mu is held.
func (e *Evaluator) mainlandOnly(m Monitor, s *state, now time.Time, locs map[string]string) bool {
	mainland, failing, awaited := 0, 0, false
	for id, l := range s.Locations {
		if now.Sub(l.At) > m.staleAfter() {
			awaited = awaited || m.CheckedFrom(id, locs) && e.awaited(&m, s, id, now)
			continue
		}
		down := l.Failures > m.Retries
		switch locs[id] {
		case "mainland":
			mainland++
			if down {
				failing++
			}
		case "overseas":
			if down {
				return false
			}
		}
	}
	if awaited {
		a := s.Alerts[AlertMainland]
		return a != nil && a.Resolved.IsZero()
	}
	return mainland > 0 && failing == mainland
}
