package rules

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vm"
)

// Evaluation is Prometheus' (rules/alerting.go), per rule and per label set:
//
//   - Each series the expression returns is an alert, whose labels are the series' own (without the
//     metric's name), then the rule's, then alertname, severity and rule. A new one is pending; it fires
//     at the first evaluation at which it has been pending for the rule's for, which with no for is the
//     evaluation that found it.
//   - An evaluation that does not return a pending alert's series forgets it: for counts anew when the
//     series comes back.
//   - A firing alert whose series is gone resolves at that evaluation, or with keep_firing_for once the
//     series has been gone for that long; when the series comes back meanwhile, nothing happened.
//   - An evaluation that fails (VictoriaMetrics is down, or refuses the expression) changes nothing:
//     nothing fires, nothing resolves, what fires is posted again so that the router keeps it, and the
//     rule says since when it could not be evaluated.
//
// Time that nobody evaluated does not count towards for. After a restart, a hand-over to a standby or an
// outage of VictoriaMetrics of more than a minute (and three intervals), a pending alert has been pending
// only for as long as evaluations saw it: Prometheus has its outage tolerance and grace period for the
// same, and package watch counts a location's silence so.
//
// The state is kept in the database (Store), at once when an alert fires or resolves, so that a restart
// or the standby that takes over goes on from it.

// The states of an alert of a rule.
const (
	StatePending = "pending"
	StateFiring  = "firing"
)

const (
	alertLife = 3 * time.Minute // a firing alert not posted again within this, or four intervals, resolves
	away      = time.Minute     // a gap between evaluations that is no slow one
	saveDirty = 15 * time.Second
	saveEvery = time.Minute
	workers   = 8
	queryTime = 10 * time.Second
	maxError  = 300
	// MaxTried is the most series a test of a rule answers.
	MaxTried = 200
)

// atOnce marks an alert to be notified without the group wait, for a rule with notify_at_once. It is the
// one place where this package meets router.Postable.GroupWait, a field the router gets in another
// change: until then it does nothing, and after it sets the field to a pointer to zero.
var atOnce = func(p *router.Postable) {
	p.GroupWait = new(time.Duration)
}

// StateStore keeps the evaluator's state; *store.Store has it.
type StateStore interface {
	RuleStates() ([]byte, error)
	PutRuleStates([]byte) error
}

// Deps are what the evaluator needs. Rules are the rules in force. Query evaluates an expression at a
// time, each selector of it narrowed by filters (VictoriaMetrics' extra_filters[]; none: not narrowed),
// and sees samples as soon as VictoriaMetrics has them (vm.Opts.Fresh). Hosts are the host labels of the
// machines and machine groups a rule names now. Post takes the alerts (the router's Ingest as the rule
// engine). Hosts, Post, Store, Now and Log may be nil.
type Deps struct {
	Rules func() []Rule
	Query func(ctx context.Context, expr string, at time.Time, filters []string) ([]vm.Sample, error)
	Hosts func(machines, groups []string) []string
	Post  func(sender string, alerts []router.Postable) error
	Store StateStore
	Now   func() time.Time
	Log   *slog.Logger
}

// Instance is one alert of a rule: a series that meets its expression, or with NoData the lack of any.
type Instance struct {
	State       string            `json:"state"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations,omitempty"`
	// Value is what the expression gave at the last evaluation that returned the series, as Prometheus
	// writes a sample's value: a number, NaN, +Inf or -Inf.
	Value string `json:"value,omitempty"`
	// ActiveAt is when an evaluation first found it, FiredAt when it began to fire, and KeepSince since
	// when it fires without its series (keep_firing_for).
	ActiveAt  time.Time `json:"active_at"`
	FiredAt   time.Time `json:"fired_at,omitzero"`
	KeepSince time.Time `json:"keep_since,omitzero"`
	NoData    bool      `json:"no_data,omitempty"`
}

type ruleState struct {
	Hash      string               `json:"hash"`
	Instances map[string]*Instance `json:"instances,omitempty"` // by the fingerprint of their labels
	// Evaluated is the last evaluation that succeeded and Tried the last one; FailingSince is the first
	// of those that failed since, with the last one's Error.
	Evaluated    time.Time `json:"evaluated,omitzero"`
	Tried        time.Time `json:"tried,omitzero"`
	Seconds      float64   `json:"seconds,omitempty"`
	FailingSince time.Time `json:"failing_since,omitzero"`
	Error        string    `json:"error,omitempty"`
	Outside      bool      `json:"outside,omitempty"` // outside its effective time

	next time.Time // when it is evaluated next
	seen time.Time // the last successful evaluation of this process
	busy bool      // an evaluation is under way
}

type state struct {
	At    time.Time             `json:"at"` // when Beacon last evaluated
	Rules map[string]*ruleState `json:"rules"`
}

// Evaluator evaluates the rules and holds their alerts.
type Evaluator struct {
	d  Deps
	mu sync.Mutex
	s  state

	saved   time.Time
	dirty   bool // something worth keeping changed
	urgent  bool // an alert fired or resolved: keep it at once
	failing bool // the last evaluations failed, which was logged
}

// New makes an evaluator; Run reads its state.
func New(d Deps) *Evaluator {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	return &Evaluator{d: d, s: state{Rules: map[string]*ruleState{}}}
}

func (e *Evaluator) now() time.Time { return e.d.Now().Round(0) }

// Run evaluates every rule on its own interval, posts the alerts and keeps the state, until ctx ends. The
// leading instance runs it.
func (e *Evaluator) Run(ctx context.Context) {
	e.Load()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	defer e.save()
	for {
		e.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Load takes the state up from the store, as a new leader does. The time since Beacon last evaluated is
// taken out of what every pending alert has waited.
func (e *Evaluator) Load() {
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.s, e.saved, e.dirty, e.urgent = state{At: now, Rules: map[string]*ruleState{}}, now, false, false
	if e.d.Store == nil {
		return
	}
	raw, err := e.d.Store.RuleStates()
	if err != nil {
		e.d.Log.Error("the alert rules' state could not be read; pending alerts begin to wait again", "err", err)
		return
	}
	if len(raw) == 0 {
		return
	}
	var s state
	if err := json.Unmarshal(raw, &s); err != nil {
		e.d.Log.Error("the alert rules' state could not be read; pending alerts begin to wait again", "err", err)
		return
	}
	gap := now.Sub(s.At)
	for id, rs := range s.Rules {
		if rs == nil {
			continue
		}
		if rs.Instances == nil {
			rs.Instances = map[string]*Instance{}
		}
		for fp, in := range rs.Instances {
			if in == nil || in.Labels == nil {
				delete(rs.Instances, fp)
				continue
			}
			if in.State == StatePending && gap > 0 {
				in.ActiveAt = in.ActiveAt.Add(gap)
			}
		}
		e.s.Rules[id] = rs
	}
}

func (e *Evaluator) save() {
	if e.d.Store == nil {
		return
	}
	e.mu.Lock()
	e.s.At = e.now()
	raw, err := json.Marshal(e.s)
	e.dirty, e.urgent, e.saved = false, false, e.s.At
	e.mu.Unlock()
	if err == nil {
		err = e.d.Store.PutRuleStates(raw)
	}
	if err != nil {
		e.d.Log.Warn("the alert rules' state could not be stored", "err", err)
	}
}

// life is how long a firing alert of a rule lasts in the router unless it is posted again.
func life(r Rule) time.Duration { return max(alertLife, 4*r.Every()) }

// Tick evaluates the rules that are due now, and resolves the alerts of those that are gone, switched off
// or changed. It returns when every evaluation it began has ended.
func (e *Evaluator) Tick(ctx context.Context) {
	now := e.now()
	rules := e.d.Rules()
	on := map[string]Rule{}
	for _, r := range rules {
		if r.On() {
			on[r.ID] = r
		}
	}
	var out []router.Postable
	var due []Rule
	e.mu.Lock()
	for id, rs := range e.s.Rules {
		if _, ok := on[id]; !ok && !rs.busy {
			out = append(out, e.resolveAll(rs, now)...)
			delete(e.s.Rules, id)
			e.dirty = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(on)) {
		r := on[id]
		rs := e.s.Rules[id]
		if rs == nil {
			rs = &ruleState{Hash: r.Hash(), Instances: map[string]*Instance{}}
			e.s.Rules[id] = rs
		}
		if rs.busy {
			continue
		}
		if h := r.Hash(); rs.Hash != h { // another rule now: its alerts begin anew
			out = append(out, e.resolveAll(rs, now)...)
			rs.Hash, rs.next, rs.seen = h, time.Time{}, time.Time{}
			e.dirty = true
		}
		if !now.Before(rs.next) {
			rs.next, rs.busy = now.Add(r.Every()), true
			due = append(due, r)
		}
	}
	e.mu.Unlock()
	e.post(out)

	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, r := range due {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			e.evaluate(ctx, r, now)
		}()
	}
	wg.Wait()

	e.mu.Lock()
	keep := e.urgent || e.dirty && now.Sub(e.saved) >= saveDirty || now.Sub(e.saved) >= saveEvery
	e.mu.Unlock()
	if keep {
		e.save()
	}
}

func (e *Evaluator) post(out []router.Postable) {
	if len(out) == 0 || e.d.Post == nil {
		return
	}
	if err := e.d.Post("", out); err != nil {
		e.d.Log.Error("the alert rules' alerts could not be posted", "err", err)
	}
}

// resolveAll ends every firing alert of a rule and forgets the pending ones; e.mu is held.
func (e *Evaluator) resolveAll(rs *ruleState, now time.Time) []router.Postable {
	var out []router.Postable
	for fp, in := range rs.Instances {
		if in.State == StateFiring {
			out = append(out, router.Postable{Labels: in.Labels, StartsAt: in.ActiveAt, EndsAt: now})
			e.urgent = true
		}
		delete(rs.Instances, fp)
		e.dirty = true
	}
	return out
}

// HostFilter is the series selector that narrows a query to the series whose host label is one of hosts,
// for VictoriaMetrics' extra_filters[].
func HostFilter(hosts []string) string {
	quoted := make([]string, len(hosts))
	for i, h := range hosts {
		quoted[i] = regexp.QuoteMeta(h)
	}
	return `{host=~` + strconv.Quote(strings.Join(quoted, "|")) + `}`
}

// narrowing is how a rule's queries are narrowed: the hosts its machines and groups are now, and
// whether it names any. A rule that names some, none of which exists, evaluates nothing.
func (e *Evaluator) narrowing(r Rule) (hosts []string, narrowed bool) {
	if len(r.Machines)+len(r.Groups) == 0 {
		return nil, false
	}
	if e.d.Hosts == nil {
		return r.Machines, true
	}
	hosts = slices.Clone(e.d.Hosts(r.Machines, r.Groups))
	slices.Sort(hosts)
	return slices.Compact(hosts), true
}

// candidate is an alert an evaluation found.
type candidate struct {
	labels, annotations map[string]string
	value               string
}

// alertOf is the alert a series of a rule's expression is.
func alertOf(r Rule, s vm.Sample) candidate {
	labels := make(map[string]string, len(s.Labels)+len(r.Labels)+4)
	for k, v := range s.Labels {
		// a label's value is what a machine wrote: one clean line, as everything of it an alert carries
		if v = store.CleanText(v, maxLabelValue, false); k != "__name__" && k != router.SenderLabel && v != "" {
			labels[k] = v
		}
	}
	for k, t := range r.Labels {
		if v := store.CleanText(Expand(t, s.Labels, s.Value), maxLabelValue, false); v != "" {
			labels[k] = v
		} else {
			delete(labels, k)
		}
	}
	// the series of a machine carry its name as host; what a probe location measured carries the location
	if host := labels["host"]; host != "" && labels["machine"] == "" && labels["job"] != "probe" {
		labels["machine"] = host
	}
	delete(labels, NoDataLabel)
	labels["alertname"], labels["severity"], labels[RuleLabel] = r.Name, r.Severity, r.ID
	value := FormatValue(s.Value)
	summary, description := Words(r.Summary, r.Description, s.Labels, s.Value)
	ann := map[string]string{"summary": summary, "expr": r.Expr, "value": value,
		"for": r.For.String()} // what a call to an agent reads as the rule's for
	if r.Description != "" {
		ann["description"] = description
	}
	return candidate{labels: labels, annotations: ann, value: value}
}

// Words fills a rule's summary and description for one series, as its alert carries them: the summary one
// clean line, the description clean with its lines. Whoever says a built-in rule's alert in another
// language fills that language's templates the same way.
func Words(summary, description string, labels map[string]string, value float64) (string, string) {
	return store.CleanText(Expand(summary, labels, value), 300, false), store.CleanText(Expand(description, labels, value), maxText, true)
}

// noDataOf is a rule's no-data alert: of a machine, or with none of the rule as a whole.
func noDataOf(r Rule, machine string, missing []string) candidate {
	labels := map[string]string{"alertname": r.Name, "severity": r.NoData.Severity, RuleLabel: r.ID, NoDataLabel: "true"}
	summary := r.Name + ": no data"
	what := "No series of " + strings.Join(missing, ", ")
	if machine != "" {
		labels["machine"], labels["host"] = machine, machine
		summary = r.Name + ": no data from " + machine
		what += " from " + machine
	}
	return candidate{labels: labels, annotations: map[string]string{"summary": summary, "expr": r.Expr, "for": r.NoData.After.String(),
		"description": what + " for " + r.NoData.After.String() + ": the rule cannot tell whether its expression is met."}}
}

// presence is the query that tells which of the metrics have series, by host when each host is asked of.
func presence(metrics []string, byHost bool) string {
	quoted := make([]string, len(metrics))
	for i, m := range metrics {
		quoted[i] = regexp.QuoteMeta(m)
	}
	by := "__name__"
	if byHost {
		by = "__name__, host"
	}
	return "count by (" + by + ") ({__name__=~" + strconv.Quote(strings.Join(quoted, "|")) + "})"
}

// found is what an evaluation found.
type found struct {
	alerts map[string]candidate
	noData map[string]candidate // nil: not asked
}

// query evaluates a rule at a time and answers the alerts it would have, without touching any state.
func (e *Evaluator) query(ctx context.Context, r Rule, at time.Time) (found, []vm.Sample, error) {
	hosts, narrowed := e.narrowing(r)
	var filters []string
	if narrowed {
		filters = []string{HostFilter(hosts)}
	}
	ctx, cancel := context.WithTimeout(ctx, queryTime)
	defer cancel()
	out := found{alerts: map[string]candidate{}}
	var samples []vm.Sample
	if !narrowed || len(hosts) > 0 {
		var err error
		if samples, err = e.d.Query(ctx, r.Expr, at, filters); err != nil {
			return found{}, nil, err
		}
	}
	for _, s := range samples {
		c := alertOf(r, s)
		fp := router.Fingerprint(c.labels)
		if _, dup := out.alerts[fp]; dup {
			return found{}, nil, errors.New("two series of the expression give alerts with the same labels; keep a label that tells them apart")
		}
		out.alerts[fp] = c
	}
	if r.NoData == nil || narrowed && len(hosts) == 0 {
		return out, samples, nil
	}
	metrics, _, err := Scan(r.Expr)
	if err != nil || len(metrics) == 0 {
		return out, samples, nil
	}
	have, err := e.d.Query(ctx, presence(metrics, narrowed), at, filters)
	if err != nil {
		return found{}, nil, err
	}
	out.noData = map[string]candidate{}
	present := map[string]map[string]bool{} // by host, "" when not narrowed
	for _, s := range have {
		host := ""
		if narrowed {
			host = s.Labels["host"]
		}
		if present[host] == nil {
			present[host] = map[string]bool{}
		}
		present[host][s.Labels["__name__"]] = true
	}
	of := []string{""}
	if narrowed {
		of = hosts
	}
	for _, host := range of {
		var missing []string
		for _, m := range metrics {
			if !present[host][m] {
				missing = append(missing, m)
			}
		}
		if len(missing) > 0 {
			c := noDataOf(r, host, missing)
			out.noData[router.Fingerprint(c.labels)] = c
		}
	}
	return out, samples, nil
}

// evaluate evaluates one rule at now and settles its alerts.
func (e *Evaluator) evaluate(ctx context.Context, r Rule, now time.Time) {
	var f found
	var err error
	began := time.Now()
	effective := r.Effective.At(now)
	if effective {
		f, _, err = e.query(ctx, r, now)
	}
	took := time.Since(began).Seconds()

	var out []router.Postable
	e.mu.Lock()
	rs := e.s.Rules[r.ID]
	if rs == nil { // cannot be: Tick keeps a busy rule's state
		e.mu.Unlock()
		return
	}
	rs.busy = false
	rs.Tried, rs.Seconds = now, took
	switch {
	case ctx.Err() != nil: // Beacon stops, or leads no more: whoever evaluates next decides
		rs.next = now
	case !effective:
		out = e.resolveAll(rs, now)
		if !rs.Outside || rs.Error != "" {
			e.dirty = true
		}
		rs.Outside, rs.FailingSince, rs.Error, rs.seen = true, time.Time{}, "", time.Time{}
	case err != nil:
		if rs.FailingSince.IsZero() {
			rs.FailingSince = now
			e.dirty = true
		}
		rs.Outside, rs.Error = false, store.CleanText(err.Error(), maxError, false)
		out = e.firing(r, rs, now)
	default:
		if !rs.seen.IsZero() {
			if gap := now.Sub(rs.seen); gap > max(away, 3*r.Every()) { // nobody evaluated meanwhile
				for _, in := range rs.Instances {
					if in.State == StatePending {
						in.ActiveAt = in.ActiveAt.Add(gap - r.Every())
					}
				}
			}
		}
		if !rs.FailingSince.IsZero() || rs.Outside {
			e.dirty = true
		}
		rs.seen, rs.Evaluated, rs.FailingSince, rs.Error, rs.Outside = now, now, time.Time{}, "", false
		out = e.settle(rs, false, f.alerts, r.For.D(), r.KeepFiringFor.D(), now)
		var after time.Duration
		if r.NoData != nil {
			after = r.NoData.After.D()
		}
		out = append(out, e.settle(rs, true, f.noData, after, 0, now)...) // not asked: none
		out = append(out, e.firing(r, rs, now)...)
	}
	failing := e.anyFailing()
	logged := e.failing
	e.failing = failing
	e.mu.Unlock()

	switch {
	case err != nil && !logged && ctx.Err() == nil:
		e.d.Log.Warn("an alert rule could not be evaluated; nothing fires and nothing resolves until it can", "rule", r.ID, "err", err)
	case !failing && logged:
		e.d.Log.Info("the alert rules are evaluated again")
	}
	e.post(out)
}

// anyFailing reports whether some rule could not be evaluated; e.mu is held.
func (e *Evaluator) anyFailing() bool {
	for _, rs := range e.s.Rules {
		if !rs.FailingSince.IsZero() {
			return true
		}
	}
	return false
}

// settle makes want the alerts of a rule (its no-data alerts with noData, the others without) and
// answers the end of those that resolve; e.mu is held. What fires is posted by firing.
func (e *Evaluator) settle(rs *ruleState, noData bool, want map[string]candidate, wait, keep time.Duration, now time.Time) []router.Postable {
	var out []router.Postable
	for fp, c := range want {
		in := rs.Instances[fp]
		if in == nil {
			in = &Instance{State: StatePending, ActiveAt: now, NoData: noData}
			rs.Instances[fp] = in
			e.dirty = true
		}
		in.Labels, in.Annotations, in.Value, in.KeepSince = c.labels, c.annotations, c.value, time.Time{}
	}
	for fp, in := range rs.Instances {
		if in.NoData != noData {
			continue
		}
		if _, ok := want[fp]; ok {
			if in.State == StatePending && now.Sub(in.ActiveAt) >= wait {
				in.State, in.FiredAt = StateFiring, now
				e.urgent = true
			}
			continue
		}
		if in.State == StateFiring && keep > 0 {
			if in.KeepSince.IsZero() {
				in.KeepSince = now
				e.dirty = true
			}
			if now.Sub(in.KeepSince) < keep {
				continue
			}
		}
		if in.State == StateFiring {
			out = append(out, router.Postable{Labels: in.Labels, StartsAt: in.ActiveAt, EndsAt: now})
			e.urgent = true
		}
		delete(rs.Instances, fp)
		e.dirty = true
	}
	return out
}

// firing are a rule's firing alerts, to post: each lasts until it is posted again; e.mu is held.
func (e *Evaluator) firing(r Rule, rs *ruleState, now time.Time) []router.Postable {
	var out []router.Postable
	for _, fp := range slices.Sorted(maps.Keys(rs.Instances)) {
		in := rs.Instances[fp]
		if in.State != StateFiring {
			continue
		}
		p := router.Postable{Labels: in.Labels, Annotations: in.Annotations, StartsAt: in.ActiveAt, EndsAt: now.Add(life(r))}
		if r.NotifyAtOnce {
			atOnce(&p)
		}
		out = append(out, p)
	}
	return out
}

// Status is how a rule stands: whether it can be evaluated, and its alerts.
type Status struct {
	// Health is ok, error (it could not be evaluated: Error says why and FailingSince since when),
	// outside (outside its effective time), off (switched off) or waiting (not evaluated yet, as on an
	// instance that does not lead).
	Health            string     `json:"health"`
	LastEvaluation    *time.Time `json:"last_evaluation,omitempty"` // the last one that succeeded
	EvaluationSeconds float64    `json:"evaluation_seconds,omitempty"`
	Error             string     `json:"error,omitempty"`
	FailingSince      *time.Time `json:"failing_since,omitempty"`
	Pending           int        `json:"pending"`
	Firing            int        `json:"firing"`
	Instances         []Instance `json:"instances"`
}

// The healths of a rule.
const (
	HealthOK      = "ok"
	HealthError   = "error"
	HealthOutside = "outside"
	HealthOff     = "off"
	HealthWaiting = "waiting"
)

// Status is how the rule stands now.
func (e *Evaluator) Status(r Rule) Status {
	out := Status{Health: HealthWaiting, Instances: []Instance{}}
	if !r.On() {
		out.Health = HealthOff
		return out
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	rs := e.s.Rules[r.ID]
	if rs == nil {
		return out
	}
	switch {
	case !rs.FailingSince.IsZero():
		out.Health, out.Error = HealthError, rs.Error
		at := rs.FailingSince
		out.FailingSince = &at
	case rs.Outside:
		out.Health = HealthOutside
	case !rs.Evaluated.IsZero():
		out.Health = HealthOK
	}
	if !rs.Evaluated.IsZero() {
		at := rs.Evaluated
		out.LastEvaluation = &at
	}
	out.EvaluationSeconds = rs.Seconds
	for _, in := range rs.Instances {
		c := *in
		c.Labels, c.Annotations = maps.Clone(in.Labels), maps.Clone(in.Annotations)
		out.Instances = append(out.Instances, c)
		if in.State == StateFiring {
			out.Firing++
		} else {
			out.Pending++
		}
	}
	slices.SortFunc(out.Instances, func(a, b Instance) int {
		if a.State != b.State {
			if a.State == StateFiring {
				return -1
			}
			return 1
		}
		if c := a.ActiveAt.Compare(b.ActiveAt); c != 0 {
			return c
		}
		return strings.Compare(router.Fingerprint(a.Labels), router.Fingerprint(b.Labels))
	})
	return out
}

// Tried is one series a test of a rule found: its labels and value, and the alert it would be.
type Tried struct {
	Series      map[string]string `json:"series"`
	Value       string            `json:"value"`
	Labels      map[string]string `json:"labels"`
	Summary     string            `json:"summary"`
	Description string            `json:"description,omitempty"`
}

// Try evaluates a rule now, as an evaluation would, and answers the series it returns with the alert each
// would be, at most MaxTried of them (more says whether there were more), and the no-data alerts it
// would have. It changes nothing and posts nothing. A rule outside its effective time is evaluated all
// the same.
func (e *Evaluator) Try(ctx context.Context, r Rule) (series []Tried, noData []Tried, more bool, err error) {
	f, samples, err := e.query(ctx, r, e.now())
	if err != nil {
		return nil, nil, false, err
	}
	series = []Tried{}
	for _, s := range samples {
		if len(series) == MaxTried {
			more = true
			break
		}
		c := alertOf(r, s)
		shown := make(map[string]string, len(s.Labels))
		for k, v := range s.Labels {
			shown[k] = store.CleanText(v, maxLabelValue, false)
		}
		series = append(series, Tried{Series: shown, Value: c.value, Labels: c.labels, Summary: c.annotations["summary"], Description: c.annotations["description"]})
	}
	slices.SortFunc(series, func(a, b Tried) int {
		return strings.Compare(router.Fingerprint(a.Labels), router.Fingerprint(b.Labels))
	})
	noData = []Tried{}
	for _, fp := range slices.Sorted(maps.Keys(f.noData)) {
		c := f.noData[fp]
		noData = append(noData, Tried{Labels: c.labels, Summary: c.annotations["summary"], Description: c.annotations["description"]})
	}
	return series, noData, more, nil
}
