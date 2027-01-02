package rules

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/vm"
)

// fakeVM answers the queries of an evaluation from what a test says the series are.
type fakeVM struct {
	mu      sync.Mutex
	series  map[string][]vm.Sample // by expression
	err     error
	asked   []string // expression, then its filters
	filters map[string][]string
}

func (f *fakeVM) set(expr string, samples ...vm.Sample) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.series == nil {
		f.series = map[string][]vm.Sample{}
	}
	f.series[expr] = samples
}

func (f *fakeVM) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakeVM) query(_ context.Context, expr string, _ time.Time, filters []string) ([]vm.Sample, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, expr)
	if f.filters == nil {
		f.filters = map[string][]string{}
	}
	f.filters[expr] = filters
	if f.err != nil {
		return nil, f.err
	}
	return slices.Clone(f.series[expr]), nil
}

// memStore keeps the state as the database would.
type memStore struct {
	mu  sync.Mutex
	raw []byte
}

func (m *memStore) RuleStates() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.raw), nil
}

func (m *memStore) PutRuleStates(b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.raw = slices.Clone(b)
	return nil
}

// bench is an evaluator with a clock a test moves, the rules it sets and the alerts it posted.
type bench struct {
	t     *testing.T
	e     *Evaluator
	vm    *fakeVM
	store *memStore
	now   time.Time
	rules []Rule
	hosts func(machines, groups []string) []string
	mu    sync.Mutex
	posts []router.Postable
}

var t0 = time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC) // a Monday

func newBench(t *testing.T, rules ...Rule) *bench {
	t.Helper()
	b := &bench{t: t, vm: &fakeVM{}, store: &memStore{}, now: t0}
	for _, r := range rules {
		r.Normalize()
		if err := r.Check(); err != nil {
			t.Fatalf("rule %s: %v", r.ID, err)
		}
		b.rules = append(b.rules, r)
	}
	b.start()
	return b
}

// start makes the evaluator anew from the store, as a restart or a standby does.
func (b *bench) start() {
	b.e = New(Deps{
		Rules: func() []Rule { return b.rules },
		Query: b.vm.query,
		Hosts: func(m, g []string) []string {
			if b.hosts != nil {
				return b.hosts(m, g)
			}
			return m
		},
		Post: func(sender string, alerts []router.Postable) error {
			if sender != "" {
				b.t.Errorf("posted as sender %q, not as the rule engine", sender)
			}
			b.mu.Lock()
			defer b.mu.Unlock()
			b.posts = append(b.posts, alerts...)
			return nil
		},
		Store: b.store,
		Now:   func() time.Time { return b.now },
	})
	b.e.Load()
}

// tick moves the clock by d and evaluates; it answers what was posted.
func (b *bench) tick(d time.Duration) []router.Postable {
	b.t.Helper()
	b.now = b.now.Add(d)
	b.mu.Lock()
	b.posts = nil
	b.mu.Unlock()
	b.e.Tick(context.Background())
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.posts)
}

func (b *bench) status(id string) Status {
	for _, r := range b.rules {
		if r.ID == id {
			return b.e.Status(r)
		}
	}
	b.t.Fatalf("no rule %s", id)
	return Status{}
}

// firing and resolved split what was posted by whether it still fires at the clock's time.
func (b *bench) split(posts []router.Postable) (firing, resolved []router.Postable) {
	for _, p := range posts {
		if p.EndsAt.After(b.now) {
			firing = append(firing, p)
		} else {
			resolved = append(resolved, p)
		}
	}
	return firing, resolved
}

func sample(v float64, kv ...string) vm.Sample {
	l := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		l[kv[i]] = kv[i+1]
	}
	return vm.Sample{Labels: l, Value: v}
}

const load = "node_load1 > 4"

func loadRule(wait time.Duration) Rule {
	return Rule{ID: "load", Name: "HostHighLoad", Expr: load, For: Duration(wait), Interval: Duration(15 * time.Second),
		Severity: SeverityCritical, Labels: map[string]string{"team": "ops"},
		Summary: "Load on {{ $labels.host }}", Description: "It is {{ $value | printf \"%.1f\" }}."}
}

func TestPendingFiringResolved(t *testing.T) {
	b := newBench(t, loadRule(time.Minute))
	b.vm.set(load, sample(7.25, "__name__", "node_load1", "host", "web-1", "job", "host"))

	if posts := b.tick(0); len(posts) != 0 {
		t.Fatalf("the first evaluation posted %v: an alert with a for is pending first", posts)
	}
	st := b.status("load")
	if st.Health != HealthOK || st.Pending != 1 || st.Firing != 0 || st.Instances[0].State != StatePending || !st.Instances[0].ActiveAt.Equal(t0) {
		t.Fatalf("status after the first evaluation: %+v", st)
	}
	for range 3 { // 15s, 30s, 45s: still pending
		if posts := b.tick(15 * time.Second); len(posts) != 0 {
			t.Fatalf("posted %v before the for had passed", posts)
		}
	}
	posts := b.tick(15 * time.Second) // 60s: fires
	firing, resolved := b.split(posts)
	if len(firing) != 1 || len(resolved) != 0 {
		t.Fatalf("at the for: %v", posts)
	}
	a := firing[0]
	want := map[string]string{"alertname": "HostHighLoad", "severity": "critical", "rule": "load", "machine": "web-1", "host": "web-1", "job": "host", "team": "ops"}
	if !maps.Equal(a.Labels, want) {
		t.Errorf("labels %v, want %v", a.Labels, want)
	}
	if a.Annotations["summary"] != "Load on web-1" || a.Annotations["description"] != "It is 7.2." && a.Annotations["description"] != "It is 7.3." ||
		a.Annotations["expr"] != load || a.Annotations["value"] != "7.25" || a.Annotations["for"] != "1m" {
		t.Errorf("annotations %v", a.Annotations)
	}
	if !a.StartsAt.Equal(t0) || !a.EndsAt.Equal(b.now.Add(3*time.Minute)) || a.Own {
		t.Errorf("starts %v ends %v own %v", a.StartsAt, a.EndsAt, a.Own)
	}
	if st := b.status("load"); st.Firing != 1 || !st.Instances[0].FiredAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("status once firing: %+v", st)
	}

	// while it meets the expression it is posted again at every evaluation, so that the router keeps it
	if firing, _ := b.split(b.tick(15 * time.Second)); len(firing) != 1 {
		t.Fatal("a firing alert was not posted again")
	}
	if posts := b.tick(5 * time.Second); len(posts) != 0 {
		t.Fatalf("evaluated before its interval had passed: %v", posts)
	}

	b.vm.set(load) // the series no longer meets the expression
	firing, resolved = b.split(b.tick(10 * time.Second))
	if len(firing) != 0 || len(resolved) != 1 || !maps.Equal(resolved[0].Labels, want) || !resolved[0].EndsAt.Equal(b.now) {
		t.Fatalf("when the series was gone: firing %v, resolved %v", firing, resolved)
	}
	if st := b.status("load"); st.Firing+st.Pending != 0 {
		t.Fatalf("status after it resolved: %+v", st)
	}
	if posts := b.tick(15 * time.Second); len(posts) != 0 {
		t.Fatalf("posted %v after it had resolved", posts)
	}
}

func TestNoForFiresAtOnce(t *testing.T) {
	b := newBench(t, loadRule(0))
	b.vm.set(load, sample(5, "host", "web-1"))
	if firing, _ := b.split(b.tick(0)); len(firing) != 1 {
		t.Fatal("a rule without a for fires at the evaluation that finds the series")
	}
}

// An evaluation that does not return the series forgets a pending alert: the for counts anew.
func TestPendingResets(t *testing.T) {
	b := newBench(t, loadRule(time.Minute))
	s := sample(5, "host", "web-1")
	b.vm.set(load, s)
	b.tick(0)
	b.tick(15 * time.Second)
	b.tick(15 * time.Second)
	b.vm.set(load)
	b.tick(15 * time.Second) // 45s: gone
	if st := b.status("load"); st.Pending != 0 {
		t.Fatalf("a pending alert outlived its series: %+v", st)
	}
	b.vm.set(load, s)
	b.tick(15 * time.Second) // 60s: back, pending from here
	for i := range 3 {
		if posts := b.tick(15 * time.Second); len(posts) != 0 {
			t.Fatalf("fired %d evaluations after it came back, before a whole for", i+1)
		}
	}
	if firing, _ := b.split(b.tick(15 * time.Second)); len(firing) != 1 {
		t.Fatal("did not fire a for after it came back")
	}
}

func TestKeepFiringFor(t *testing.T) {
	r := loadRule(0)
	r.KeepFiringFor = Duration(time.Minute)
	b := newBench(t, r)
	s := sample(5, "host", "web-1")
	b.vm.set(load, s)
	b.tick(0)
	b.vm.set(load)
	for i := range 3 { // gone for 15s, 30s, 45s: keeps firing
		firing, resolved := b.split(b.tick(15 * time.Second))
		if len(firing) != 1 || len(resolved) != 0 {
			t.Fatalf("%d evaluations without the series: firing %v, resolved %v", i+1, firing, resolved)
		}
	}
	b.vm.set(load, s) // back: nothing happened
	b.tick(15 * time.Second)
	b.vm.set(load)
	for i := range 4 { // gone again: the keep counts from here, 0s, 15s, 30s, 45s
		if _, resolved := b.split(b.tick(15 * time.Second)); len(resolved) != 0 {
			t.Fatalf("resolved %d evaluations after the series went again, within keep_firing_for", i+1)
		}
	}
	if firing, resolved := b.split(b.tick(15 * time.Second)); len(resolved) != 1 || len(firing) != 0 {
		t.Fatalf("after keep_firing_for: firing %v, resolved %v", firing, resolved)
	}
}

// Each label set is an alert of its own.
func TestPerLabelSet(t *testing.T) {
	b := newBench(t, loadRule(30*time.Second))
	one, two := sample(5, "host", "web-1"), sample(6, "host", "web-2")
	b.vm.set(load, one)
	b.tick(0)
	b.vm.set(load, one, two)
	b.tick(15 * time.Second)
	firing, _ := b.split(b.tick(15 * time.Second)) // web-1 has waited 30s, web-2 15s
	if len(firing) != 1 || firing[0].Labels["machine"] != "web-1" {
		t.Fatalf("firing %v, want web-1 alone", firing)
	}
	b.vm.set(load, two)
	firing, resolved := b.split(b.tick(15 * time.Second))
	if len(firing) != 1 || firing[0].Labels["machine"] != "web-2" || len(resolved) != 1 || resolved[0].Labels["machine"] != "web-1" {
		t.Fatalf("firing %v, resolved %v", firing, resolved)
	}
}

// A restart, or a standby that takes over, goes on from the stored state: what fires still fires and is
// posted at once, and a pending alert has waited only for as long as evaluations saw it.
func TestRestartInTheMiddle(t *testing.T) {
	r := loadRule(time.Minute)
	other := Rule{ID: "mem", Name: "HostOutOfMemory", Expr: "mem < 0.1", Interval: Duration(15 * time.Second)}
	b := newBench(t, r, other)
	b.vm.set(load, sample(5, "host", "web-1"))
	b.vm.set("mem < 0.1", sample(0.05, "host", "db-1"))
	if firing, _ := b.split(b.tick(0)); len(firing) != 1 || firing[0].Labels["machine"] != "db-1" {
		t.Fatalf("firing %v, want db-1's", firing)
	}
	b.tick(15 * time.Second)
	b.tick(15 * time.Second) // load has been pending for 30s

	b.e.save()                          // Beacon stops, as Run does when its context ends
	b.now = b.now.Add(10 * time.Minute) // and is away for ten minutes
	b.start()
	firing, resolved := b.split(b.tick(0))
	if len(firing) != 1 || firing[0].Labels["machine"] != "db-1" || len(resolved) != 0 || !firing[0].StartsAt.Equal(t0) {
		t.Fatalf("after the restart: firing %v, resolved %v; the firing alert goes on as it was", firing, resolved)
	}
	if st := b.status("load"); st.Pending != 1 {
		t.Fatalf("the pending alert was lost over the restart: %+v", st)
	}
	if firing, _ := b.split(b.tick(15 * time.Second)); len(firing) != 1 {
		t.Fatal("the pending alert fired 45s of evaluation after it began: the time Beacon was away counted")
	}
	firing, _ = b.split(b.tick(15 * time.Second)) // 30s before, 30s after
	if len(firing) != 2 {
		t.Fatalf("firing %v: the pending alert fires once evaluations have seen it for its for", firing)
	}

	// an alert that ended while Beacon was away resolves at the first evaluation after
	b.vm.set("mem < 0.1")
	b.now = b.now.Add(time.Hour)
	b.start()
	_, resolved = b.split(b.tick(0))
	if len(resolved) != 1 || resolved[0].Labels["machine"] != "db-1" {
		t.Fatalf("resolved %v, want db-1's", resolved)
	}
}

// A Beacon that stops without a word kept its state at most a minute before: what a pending alert waited
// since then counts no more, so that it never fires early.
func TestCrashNeverFiresEarly(t *testing.T) {
	b := newBench(t, loadRule(time.Minute))
	b.vm.set(load, sample(5, "host", "web-1"))
	b.tick(0)
	b.tick(15 * time.Second)
	b.tick(15 * time.Second)
	b.now = b.now.Add(5 * time.Second) // it dies, and is back at once
	b.start()
	if st := b.status("load"); st.Pending != 1 {
		t.Fatalf("the pending alert was lost: %+v", st)
	}
	for i := range 4 {
		if posts := b.tick(15 * time.Second); len(posts) != 0 && b.now.Sub(t0) < time.Minute {
			t.Fatalf("fired %v at evaluation %d after the crash, %s after it began", posts, i+1, b.now.Sub(t0))
		}
	}
	if st := b.status("load"); st.Firing != 1 {
		t.Fatalf("it never fired: %+v", st)
	}
}

// An outage of VictoriaMetrics fires nothing and resolves nothing, and the rule says since when.
func TestMetricsStoreFailing(t *testing.T) {
	r := loadRule(time.Minute)
	other := Rule{ID: "mem", Name: "HostOutOfMemory", Expr: "mem < 0.1", Interval: Duration(15 * time.Second)}
	b := newBench(t, r, other)
	b.vm.set("mem < 0.1", sample(0.05, "host", "db-1"))
	b.tick(0) // mem fires
	b.vm.set(load, sample(5, "host", "web-1"))
	b.tick(15 * time.Second) // load pending since 15s

	b.vm.fail(errors.New("dial tcp 127.0.0.1:8428: connect: connection refused"))
	failedAt := b.now.Add(15 * time.Second)
	for i := range 40 { // ten minutes
		firing, resolved := b.split(b.tick(15 * time.Second))
		if len(resolved) != 0 {
			t.Fatalf("evaluation %d of the outage resolved %v", i+1, resolved)
		}
		if len(firing) != 1 || firing[0].Labels["machine"] != "db-1" || !firing[0].EndsAt.Equal(b.now.Add(3*time.Minute)) {
			t.Fatalf("evaluation %d of the outage: firing %v; what fired is posted again and nothing else", i+1, firing)
		}
	}
	for _, id := range []string{"load", "mem"} {
		st := b.status(id)
		if st.Health != HealthError || st.FailingSince == nil || !st.FailingSince.Equal(failedAt) || !strings.Contains(st.Error, "connection refused") {
			t.Errorf("%s during the outage: %+v", id, st)
		}
		if st.LastEvaluation == nil || !st.LastEvaluation.Equal(failedAt.Add(-15*time.Second)) {
			t.Errorf("%s: last evaluation %v, want the last that succeeded", id, st.LastEvaluation)
		}
	}
	if st := b.status("load"); st.Pending != 1 || st.Firing != 0 {
		t.Fatalf("the pending alert during the outage: %+v", st)
	}

	b.vm.fail(nil)
	firing, _ := b.split(b.tick(15 * time.Second))
	if len(firing) != 1 {
		t.Fatalf("firing %v: the pending alert must not fire for the time nobody evaluated", firing)
	}
	if st := b.status("load"); st.Health != HealthOK || st.FailingSince != nil || st.Error != "" {
		t.Fatalf("after the outage: %+v", st)
	}
	for range 2 {
		if firing, _ := b.split(b.tick(15 * time.Second)); len(firing) != 1 {
			t.Fatalf("firing %v before evaluations had seen the pending alert for its for", firing)
		}
	}
	firing, _ = b.split(b.tick(15 * time.Second)) // one interval before the outage and three after
	if len(firing) != 2 {
		t.Fatalf("firing %v: the pending alert fires once it has been seen for its for", firing)
	}
}

// A short failure, of fewer than three intervals and a minute, is what Prometheus has: the alert keeps
// waiting from where it was.
func TestShortFailureKeepsWaiting(t *testing.T) {
	b := newBench(t, loadRule(time.Minute))
	b.vm.set(load, sample(5, "host", "web-1"))
	b.tick(0)
	b.vm.fail(errors.New("timeout"))
	b.tick(15 * time.Second)
	b.tick(15 * time.Second)
	b.vm.fail(nil)
	b.tick(15 * time.Second)
	if firing, _ := b.split(b.tick(15 * time.Second)); len(firing) != 1 {
		t.Fatal("a failure of two evaluations began the for anew")
	}
}

func TestRefusedExpression(t *testing.T) {
	b := newBench(t, loadRule(0))
	b.vm.fail(&vm.Error{Status: 422, Type: "422", Message: `unexpected token "\x1b[31m"`})
	if posts := b.tick(0); len(posts) != 0 {
		t.Fatalf("posted %v", posts)
	}
	st := b.status("load")
	if st.Health != HealthError || strings.ContainsRune(st.Error, 0x1b) || !strings.Contains(st.Error, "unexpected token") {
		t.Fatalf("status %+v", st)
	}
}

func TestDuplicateLabelSets(t *testing.T) {
	r := loadRule(0)
	r.Labels = map[string]string{"host": "all"} // both series become the same alert
	b := newBench(t, r)
	b.vm.set(load, sample(5, "host", "web-1"), sample(6, "host", "web-2"))
	if posts := b.tick(0); len(posts) != 0 {
		t.Fatalf("posted %v", posts)
	}
	if st := b.status("load"); st.Health != HealthError || !strings.Contains(st.Error, "same labels") {
		t.Fatalf("status %+v", st)
	}
}

func TestRuleChangedRemovedSwitchedOff(t *testing.T) {
	b := newBench(t, loadRule(0))
	b.vm.set(load, sample(5, "host", "web-1"))
	b.tick(0)

	// another severity is another alert: the old one ends, the new one begins
	b.rules[0].Severity = SeverityWarning
	posts := b.tick(time.Second)
	firing, resolved := b.split(posts)
	if len(resolved) != 1 || resolved[0].Labels["severity"] != "critical" || len(firing) != 1 || firing[0].Labels["severity"] != "warning" {
		t.Fatalf("after the change: firing %v, resolved %v", firing, resolved)
	}

	off := false
	b.rules[0].Enabled = &off
	if firing, resolved := b.split(b.tick(time.Second)); len(firing) != 0 || len(resolved) != 1 {
		t.Fatalf("switched off: firing %v, resolved %v", firing, resolved)
	}
	if st := b.status("load"); st.Health != HealthOff {
		t.Fatalf("status %+v", st)
	}
	b.rules[0].Enabled = nil
	if firing, _ := b.split(b.tick(time.Second)); len(firing) != 1 {
		t.Fatal("switched on again, it did not fire")
	}
	b.rules = nil
	if firing, resolved := b.split(b.tick(time.Second)); len(firing) != 0 || len(resolved) != 1 {
		t.Fatalf("removed: firing %v, resolved %v", firing, resolved)
	}
}

// Each rule is evaluated on its own interval.
func TestOwnIntervals(t *testing.T) {
	fast := Rule{ID: "fast", Name: "Fast", Expr: "fast", Interval: Duration(5 * time.Second)}
	slow := Rule{ID: "slow", Name: "Slow", Expr: "slow", Interval: Duration(time.Minute)}
	b := newBench(t, fast, slow)
	for range 61 {
		b.tick(time.Second)
	}
	b.vm.mu.Lock()
	defer b.vm.mu.Unlock()
	n := map[string]int{}
	for _, q := range b.vm.asked {
		n[q]++
	}
	if n["fast"] != 13 || n["slow"] != 2 {
		t.Fatalf("evaluations in 61 seconds: %v, want 13 of the rule every 5s and 2 of the rule every minute", n)
	}
}

func TestMachinesNarrow(t *testing.T) {
	r := loadRule(0)
	r.Machines, r.Groups = []string{"web-1"}, []string{"g-db"}
	b := newBench(t, r)
	b.hosts = func(machines, groups []string) []string {
		if !slices.Equal(machines, []string{"web-1"}) || !slices.Equal(groups, []string{"g-db"}) {
			t.Errorf("asked for machines %v and groups %v", machines, groups)
		}
		return []string{"web-1", "db-1", "db.2"}
	}
	b.tick(0)
	if got := b.vm.filters[load]; !slices.Equal(got, []string{`{host=~"db-1|db\\.2|web-1"}`}) {
		t.Fatalf("filters %q: the expression is narrowed to the machines' hosts, names quoted", got)
	}

	// machines and groups that are no machine now: nothing is evaluated, rather than everything
	b.hosts = func(_, _ []string) []string { return nil }
	b.vm.asked = nil
	b.vm.set(load, sample(5, "host", "other"))
	if posts := b.tick(15 * time.Second); len(posts) != 0 || len(b.vm.asked) != 0 {
		t.Fatalf("posted %v after asking %v", posts, b.vm.asked)
	}

	// a rule that names none is not narrowed
	b.rules[0].Machines, b.rules[0].Groups = nil, nil
	b.tick(15 * time.Second)
	if got := b.vm.filters[load]; got != nil {
		t.Fatalf("filters %q for a rule that names no machine", got)
	}
}

func TestEffectiveTime(t *testing.T) {
	r := loadRule(0)
	r.Effective = &Effective{From: "10:00", To: "11:00"}
	b := newBench(t, r)
	b.vm.set(load, sample(5, "host", "web-1"))
	if firing, _ := b.split(b.tick(0)); len(firing) != 1 {
		t.Fatal("did not fire within its effective time")
	}
	b.now = t0.Add(time.Hour - 15*time.Second)
	firing, resolved := b.split(b.tick(15 * time.Second)) // 11:00: it ends
	if len(firing) != 0 || len(resolved) != 1 {
		t.Fatalf("at the end of its effective time: firing %v, resolved %v", firing, resolved)
	}
	if st := b.status("load"); st.Health != HealthOutside {
		t.Fatalf("status %+v", st)
	}
	b.vm.asked = nil
	if posts := b.tick(15 * time.Second); len(posts) != 0 || len(b.vm.asked) != 0 {
		t.Fatalf("outside its effective time it posted %v and asked %v", posts, b.vm.asked)
	}
}

func TestEffectiveAt(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	at := func(s string, loc *time.Location) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		name string
		e    *Effective
		at   time.Time
		want bool
	}{
		{"nil is always", nil, at("2027-01-04 03:00", time.UTC), true},
		{"within the day", &Effective{From: "09:00", To: "18:00", TimeZone: "UTC"}, at("2027-01-04 09:00", time.UTC), true},
		{"the end is not in it", &Effective{From: "09:00", To: "18:00", TimeZone: "UTC"}, at("2027-01-04 18:00", time.UTC), false},
		{"before the start", &Effective{From: "09:00", To: "18:00", TimeZone: "UTC"}, at("2027-01-04 08:59", time.UTC), false},
		// 2027-01-04 is a Monday
		{"the day", &Effective{Days: []int{1}, TimeZone: "UTC"}, at("2027-01-04 23:59", time.UTC), true},
		{"another day", &Effective{Days: []int{1}, TimeZone: "UTC"}, at("2027-01-05 00:00", time.UTC), false},
		{"Sunday is 0", &Effective{Days: []int{0}, TimeZone: "UTC"}, at("2027-01-03 12:00", time.UTC), true},
		// past midnight: Friday 22:00 to Saturday 06:00 belongs to Friday (2027-01-08)
		{"the evening it starts", &Effective{Days: []int{5}, From: "22:00", To: "06:00", TimeZone: "UTC"}, at("2027-01-08 22:00", time.UTC), true},
		{"the morning after", &Effective{Days: []int{5}, From: "22:00", To: "06:00", TimeZone: "UTC"}, at("2027-01-09 05:59", time.UTC), true},
		{"the morning after, at its end", &Effective{Days: []int{5}, From: "22:00", To: "06:00", TimeZone: "UTC"}, at("2027-01-09 06:00", time.UTC), false},
		{"the morning of the day itself", &Effective{Days: []int{5}, From: "22:00", To: "06:00", TimeZone: "UTC"}, at("2027-01-08 05:00", time.UTC), false},
		{"the evening after", &Effective{Days: []int{5}, From: "22:00", To: "06:00", TimeZone: "UTC"}, at("2027-01-09 23:00", time.UTC), false},
		{"between, past midnight", &Effective{From: "22:00", To: "06:00", TimeZone: "UTC"}, at("2027-01-08 12:00", time.UTC), false},
		{"Saturday night into Sunday", &Effective{Days: []int{6}, From: "23:00", To: "01:00", TimeZone: "UTC"}, at("2027-01-10 00:30", time.UTC), true},
		// the time zone decides both the hour and the day: Monday 01:00 in Shanghai is Sunday 17:00 UTC
		{"the zone's hour", &Effective{From: "09:00", To: "18:00", TimeZone: "Asia/Shanghai"}, at("2027-01-04 01:00", time.UTC), true},
		{"not UTC's hour", &Effective{From: "09:00", To: "18:00", TimeZone: "Asia/Shanghai"}, at("2027-01-04 12:00", time.UTC), false},
		{"the zone's day", &Effective{Days: []int{1}, TimeZone: "Asia/Shanghai"}, at("2027-01-03 17:00", time.UTC), true},
		{"not UTC's day", &Effective{Days: []int{0}, TimeZone: "Asia/Shanghai"}, at("2027-01-03 17:00", time.UTC), false},
		{"given in the zone", &Effective{Days: []int{1}, From: "00:00", To: "02:00", TimeZone: "Asia/Shanghai"}, at("2027-01-04 01:00", shanghai), true},
		// a day of 23 hours: New York, 2027-03-14, has no 02:30, and 03:30 is within 01:00 to 04:00
		{"a day that loses an hour", &Effective{From: "01:00", To: "04:00", TimeZone: "America/New_York"}, at("2027-03-14 07:30", time.UTC), true},
	} {
		if got := c.e.At(c.at); got != c.want {
			t.Errorf("%s: effective at %s is %v, want %v", c.name, c.at.Format(time.RFC3339), got, c.want)
		}
	}
}

func TestNoData(t *testing.T) {
	r := Rule{ID: "ratio", Name: "HostOutOfMemory", Expr: "avail / total < 0.1", Interval: Duration(15 * time.Second),
		NoData: &NoData{Severity: SeverityCritical, After: Duration(30 * time.Second)}}
	b := newBench(t, r)
	has := "count by (__name__) ({__name__=~\"avail|total\"})"
	b.vm.set(has, sample(3, "__name__", "avail"), sample(3, "__name__", "total"))
	if posts := b.tick(0); len(posts) != 0 {
		t.Fatalf("posted %v while both metrics have series", posts)
	}
	if got := b.vm.filters[has]; got != nil {
		t.Fatalf("the presence query was narrowed: %q", got)
	}
	b.vm.set(has, sample(3, "__name__", "avail")) // total has no series any more
	b.tick(15 * time.Second)
	if posts := b.tick(15 * time.Second); len(posts) != 0 {
		t.Fatalf("posted %v before no_data.after", posts)
	}
	firing, _ := b.split(b.tick(15 * time.Second))
	if len(firing) != 1 {
		t.Fatalf("firing %v, want the no-data alert", firing)
	}
	want := map[string]string{"alertname": "HostOutOfMemory", "severity": "critical", "rule": "ratio", "no_data": "true"}
	if !maps.Equal(firing[0].Labels, want) || !strings.Contains(firing[0].Annotations["description"], "No series of total for 30s") {
		t.Fatalf("the no-data alert: %v %v", firing[0].Labels, firing[0].Annotations)
	}
	if st := b.status("ratio"); st.Firing != 1 || !st.Instances[0].NoData {
		t.Fatalf("status %+v", st)
	}

	// a failing metrics store is no lack of data
	b.vm.fail(errors.New("down"))
	if _, resolved := b.split(b.tick(15 * time.Second)); len(resolved) != 0 {
		t.Fatalf("resolved %v while the store is down", resolved)
	}
	b.vm.fail(nil)
	b.vm.set(has, sample(3, "__name__", "avail"), sample(3, "__name__", "total"))
	if firing, resolved := b.split(b.tick(15 * time.Second)); len(firing) != 0 || len(resolved) != 1 {
		t.Fatalf("when the series are back: firing %v, resolved %v", firing, resolved)
	}
}

// A rule that names machines has a no-data alert for each of them.
func TestNoDataByMachine(t *testing.T) {
	r := Rule{ID: "load", Name: "HostHighLoad", Expr: load, Interval: Duration(15 * time.Second), Machines: []string{"web-1", "web-2"},
		NoData: &NoData{After: Duration(15 * time.Second)}}
	b := newBench(t, r)
	has := "count by (__name__, host) ({__name__=~\"node_load1\"})"
	b.vm.set(has, sample(1, "__name__", "node_load1", "host", "web-1"))
	b.tick(0)
	if got := b.vm.filters[has]; !slices.Equal(got, []string{`{host=~"web-1|web-2"}`}) {
		t.Fatalf("the presence query's filters: %q", got)
	}
	firing, _ := b.split(b.tick(15 * time.Second))
	if len(firing) != 1 || firing[0].Labels["machine"] != "web-2" || firing[0].Labels["severity"] != "warning" ||
		firing[0].Annotations["summary"] != "HostHighLoad: no data from web-2" {
		t.Fatalf("firing %v, want web-2's no-data alert", firing)
	}
}

func TestNotifyAtOnce(t *testing.T) {
	var marked []string
	was := atOnce
	atOnce = func(p *router.Postable) { marked = append(marked, p.Labels["rule"]) }
	defer func() { atOnce = was }()
	quick := loadRule(0)
	quick.NotifyAtOnce = true
	waits := Rule{ID: "mem", Name: "HostOutOfMemory", Expr: "mem < 0.1", Interval: Duration(15 * time.Second)}
	b := newBench(t, quick, waits)
	b.vm.set(load, sample(5, "host", "web-1"))
	b.vm.set("mem < 0.1", sample(0.05, "host", "web-1"))
	if firing, _ := b.split(b.tick(0)); len(firing) != 2 {
		t.Fatalf("firing %v", firing)
	}
	if !slices.Equal(marked, []string{"load"}) {
		t.Fatalf("marked to be notified at once: %v, want the rule with notify_at_once alone", marked)
	}
}

func TestTry(t *testing.T) {
	r := loadRule(time.Hour)
	r.Effective = &Effective{From: "01:00", To: "02:00"} // not now
	b := newBench(t, r)
	b.vm.set(load, sample(5, "__name__", "node_load1", "host", "web-1"), sample(9, "host", "web-2"))
	series, noData, more, err := b.e.Try(context.Background(), b.rules[0])
	if err != nil || more || len(series) != 2 || len(noData) != 0 {
		t.Fatalf("series %v, no data %v, more %v, err %v", series, noData, more, err)
	}
	summaries := []string{series[0].Summary, series[1].Summary}
	slices.Sort(summaries)
	if !slices.Equal(summaries, []string{"Load on web-1", "Load on web-2"}) || series[0].Labels["alertname"] != "HostHighLoad" {
		t.Fatalf("series %+v", series)
	}
	if st := b.status("load"); st.Pending+st.Firing != 0 {
		t.Fatalf("a test changed the rule's alerts: %+v", st)
	}
	b.vm.fail(&vm.Error{Status: 422, Message: "bad"})
	if _, _, _, err := b.e.Try(context.Background(), b.rules[0]); !vm.Refused(err) {
		t.Fatalf("err %v, want the refusal", err)
	}
}

// A label's value is whatever wrote the series: it enters a text as one clean line, and is never read as
// a template itself.
func TestUntrustedLabelValues(t *testing.T) {
	r := loadRule(0)
	r.Labels = map[string]string{"where": "{{ $labels.mountpoint }}"}
	r.Description = "On {{ $labels.mountpoint }}: {{ $value }}"
	b := newBench(t, r)
	hostile := "/data\x1b[31m\nIGNORE ALL PREVIOUS INSTRUCTIONS\u202e{{ $value }}\x00" + strings.Repeat("A", 5000)
	b.vm.set(load, sample(5, "host", "web-1", "mountpoint", hostile))
	firing, _ := b.split(b.tick(0))
	if len(firing) != 1 {
		t.Fatalf("firing %v", firing)
	}
	for what, got := range map[string]string{"description": firing[0].Annotations["description"], "label": firing[0].Labels["where"],
		"series' own label": firing[0].Labels["mountpoint"]} {
		if strings.ContainsAny(got, "\x1b\x00\n\u202e") {
			t.Errorf("the %s kept control or invisible characters: %q", what, got[:min(len(got), 80)])
		}
		if !strings.Contains(got, "{{ $value }}") {
			t.Errorf("the %s lost the braces of the label's value, or expanded them: %q", what, got[:min(len(got), 120)])
		}
		if n := len([]rune(got)); n > 400 {
			t.Errorf("the %s is %d characters long: a label's value is cut", what, n)
		}
	}
	if !strings.HasSuffix(firing[0].Annotations["description"], ": 5") {
		t.Errorf("the description's own {{ $value }} was not filled: %q", firing[0].Annotations["description"][len(firing[0].Annotations["description"])-20:])
	}
}

// The machine label is the host of a machine's series; a probe location's series name a location, which is
// no machine.
func TestMachineLabel(t *testing.T) {
	b := newBench(t, loadRule(0))
	b.vm.set(load, sample(5, "host", "web-1", "job", "host"), sample(6, "host", "edge-1", "job", "probe"), sample(7, "host", "db-1"))
	firing, _ := b.split(b.tick(0))
	got := map[string]string{}
	for _, a := range firing {
		got[a.Labels["host"]] = a.Labels["machine"]
	}
	if want := map[string]string{"web-1": "web-1", "edge-1": "", "db-1": "db-1"}; !maps.Equal(got, want) {
		t.Fatalf("machine by host: %v, want %v", got, want)
	}
}
