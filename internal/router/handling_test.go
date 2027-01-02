package router

import (
	"context"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/matcher"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func zero() *time.Duration { d := time.Duration(0); return &d }

// An alert of Beacon's own that asks for no wait is delivered by the next flush; the same asked by a token
// waits as the settings say.
func TestGroupWaitOfOneAlert(t *testing.T) {
	e := newEnv(t, base)
	login := map[string]string{"alertname": "UnexpectedLogin", "severity": "critical", "machine": "web-1"}
	_ = e.r.Ingest("", []Postable{{Labels: login, StartsAt: e.now, EndsAt: e.now.Add(4 * time.Minute), GroupWait: zero()}})
	select {
	case <-e.r.kick:
	default:
		t.Fatal("an alert that does not wait has the router flush at once")
	}
	e.tick(0)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].CommonLabels["machine"] != "web-1" {
		t.Fatalf("delivered without a wait: %+v", hooks)
	}
	// a second machine's joins the group people were told of: at once too, not after group_interval
	other := map[string]string{"alertname": "UnexpectedLogin", "severity": "critical", "machine": "web-2"}
	_ = e.r.Ingest("", []Postable{{Labels: other, StartsAt: e.now, EndsAt: e.now.Add(4 * time.Minute), GroupWait: zero()}})
	<-e.r.kick
	e.tick(time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || len(hooks[0].Alerts) != 2 {
		t.Fatalf("the alert that joined is told at once: %+v", hooks)
	}
	// said again, it is no news
	_ = e.r.Ingest("", []Postable{{Labels: other, StartsAt: e.now, EndsAt: e.now.Add(4 * time.Minute), GroupWait: zero()}})
	select {
	case <-e.r.kick:
		t.Fatal("an alert people were told of flushes nothing")
	default:
	}
	e.tick(time.Second)
	if hooks := e.s.take(); len(hooks) != 0 {
		t.Fatalf("nothing new: %+v", hooks)
	}

	// a token cannot shorten its wait
	e = newEnv(t, base)
	if err := e.r.Ingest("ci", []Postable{{Labels: map[string]string{"alertname": "Deploy", "severity": "warning"}, StartsAt: e.now, GroupWait: zero()}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.r.kick:
		t.Fatal("a token's alert waits")
	default:
	}
	e.tick(10 * time.Second)
	if hooks := e.s.take(); len(hooks) != 0 {
		t.Fatalf("a token's alert waits group_wait: %+v", hooks)
	}
	e.tick(25 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 {
		t.Fatalf("and is delivered after it: %+v", hooks)
	}
}

// Run flushes at once for an alert that does not wait, without its five seconds.
func TestRunFlushesAtOnce(t *testing.T) {
	st, _ := quick.Store(t)
	s := &sink{}
	r := New(base, st, s, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	_ = r.Ingest("", []Postable{{Labels: map[string]string{"alertname": "MachineDown", "severity": "warning", "machine": "web-1"}, GroupWait: zero()}})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(s.take()) == 1 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the alert was not delivered within two seconds")
}

// An inhibited alert is handed over as one nobody is told of, with the alert that inhibits it; when that
// one ends it is delivered as a new alert, and when it ends itself first, its end is.
func TestInhibitedIsKept(t *testing.T) {
	cfg := base
	src, _ := matcher.ParseAll([]string{`severity="critical"`})
	dst, _ := matcher.ParseAll([]string{`severity="warning"`})
	cfg.Inhibit = []Inhibit{{Source: src, Target: dst, Equal: []string{"machine"}}}
	cfg.GroupBy = []string{"alertname", "machine"}
	e := newEnv(t, cfg)
	crit := map[string]string{"alertname": "DiskFull", "severity": "critical", "machine": "web-1"}
	warn := map[string]string{"alertname": "DiskFilling", "severity": "warning", "machine": "web-1"}
	elsewhere := map[string]string{"alertname": "DiskFilling", "severity": "warning", "machine": "web-2"}
	e.fire(crit, warn, elsewhere)
	e.tick(31 * time.Second)
	hooks := e.s.take()
	if len(hooks) != 2 {
		t.Fatalf("the critical alert and the other machine's warning are delivered: %+v", hooks)
	}
	for _, h := range hooks {
		if h.CommonLabels["alertname"] == "DiskFilling" && h.CommonLabels["machine"] != "web-2" {
			t.Fatalf("web-1's warning is inhibited: %+v", h)
		}
	}
	if len(e.s.inhibited) != 1 {
		t.Fatalf("the inhibited warning is handed over once: %+v", e.s.inhibited)
	}
	in := e.s.inhibited[0]
	if in.Status != "firing" || len(in.Alerts) != 1 || len(in.Inhibited) != 1 || in.Inhibited[0].Alert.Labels["alertname"] != "DiskFilling" ||
		in.Inhibited[0].By.Labels["alertname"] != "DiskFull" || in.Inhibited[0].By.Fingerprint != Fingerprint(crit) || in.Inhibited[0].ByGroup == "" {
		t.Fatalf("it names the alert that inhibits it: %+v", in)
	}
	var found bool
	for _, a := range e.r.Alerts() {
		if a.Labels["alertname"] == "DiskFilling" && a.Labels["machine"] == "web-1" {
			found = a.State == "suppressed" && len(a.InhibitedBy) == 1 && a.InhibitedBy[0] == Fingerprint(crit)
		} else if a.State != "active" {
			t.Fatalf("only web-1's warning is suppressed: %+v", a)
		}
	}
	if !found {
		t.Fatalf("the router's alerts say what inhibits it: %+v", e.r.Alerts())
	}
	// nothing is handed over twice while nothing changes
	e.fire(crit, warn, elsewhere)
	e.tick(time.Minute)
	if len(e.s.take()) != 0 || len(e.s.inhibited) != 1 {
		t.Fatalf("no change, nothing delivered: %+v", e.s.inhibited)
	}
	// the critical one ends: the warning is delivered as a new alert
	e.resolve(crit)
	e.fire(warn, elsewhere)
	e.tick(5 * time.Second)
	hooks = e.s.take()
	var told, ended bool
	for _, h := range hooks {
		told = told || h.Status == "firing" && h.CommonLabels["alertname"] == "DiskFilling" && h.CommonLabels["machine"] == "web-1" && len(h.Inhibited) == 0
		ended = ended || h.Status == "resolved" && h.CommonLabels["alertname"] == "DiskFull"
	}
	if !told || !ended {
		t.Fatalf("the warning notifies once the critical alert ends: %+v", hooks)
	}

	// an inhibited alert that ends before the one that inhibits it: its end is handed over, to nobody
	e = newEnv(t, cfg)
	e.fire(crit, warn)
	e.tick(31 * time.Second)
	e.s.take()
	e.resolve(warn)
	e.fire(crit)
	e.tick(5 * time.Second)
	if hooks := e.s.take(); len(hooks) != 0 {
		t.Fatalf("nobody is told of the end of an alert nobody was told of: %+v", hooks)
	}
	if len(e.s.silenced) != 1 || e.s.silenced[0] != "resolved by " {
		t.Fatalf("its end is recorded: %+v", e.s.silenced)
	}
}

// Silences by matchers: a regular expression and a negation; one that would match every alert is refused.
func TestSilenceMatching(t *testing.T) {
	e := newEnv(t, base)
	ctx := context.Background()
	ms, _ := matcher.ParseAll([]string{`service=~"git|hub"`, `severity!="info"`})
	id, err := e.r.SilenceMatching(ctx, ms, e.now, store.SilenceNoEnd, "alice", "person", "migration", false)
	if err != nil {
		t.Fatal(err)
	}
	e.fire(down("git"), down("hub"), down("wiki"))
	e.tick(31 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].CommonLabels["service"] != "wiki" {
		t.Fatalf("git and hub are silenced: %+v", hooks)
	}
	ss, _ := e.r.Silences(ctx)
	if len(ss) != 1 || !ss[0].UntilEnded || ss[0].Status.State != "active" || len(ss[0].Matchers) != 2 || !ss[0].Matchers[0].IsRegex || ss[0].Matchers[1].IsEqual {
		t.Fatalf("silences %+v", ss)
	}
	covered := 0
	for _, a := range e.r.Alerts() {
		if len(a.SilencedBy) == 1 && a.SilencedBy[0] == id {
			covered++
		}
	}
	if covered != 2 {
		t.Fatalf("two alerts are silenced by it, not %d", covered)
	}
	// a year on it still holds, until somebody ends it
	e.now = e.now.Add(365 * 24 * time.Hour)
	e.fire(down("git"))
	e.tick(31 * time.Second)
	for _, h := range e.s.take() {
		if h.Status == "firing" && h.CommonLabels["service"] == "git" {
			t.Fatalf("still silenced: %+v", h)
		}
	}
	if err := e.r.ExpireSilence(ctx, id); err != nil {
		t.Fatal(err)
	}
	e.fire(down("git"))
	e.tick(5 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].CommonLabels["service"] != "git" {
		t.Fatalf("ended by hand, git notifies: %+v", hooks)
	}
	for _, text := range [][]string{{`service=~".*"`}, {`env!="prod"`}, {}} {
		all, _ := matcher.ParseAll(text)
		if _, err := e.r.SilenceMatching(ctx, all, e.now, e.now.Add(time.Hour), "alice", "person", "x", false); err == nil {
			t.Errorf("%v would silence every alert", text)
		}
	}
	// a token's is recorded and mutes nothing
	rec, _ := matcher.ParseAll([]string{`service="wiki"`})
	if _, err := e.r.SilenceMatching(ctx, rec, e.now, e.now.Add(time.Hour), "ci", "unattributed", "x", true); err != nil {
		t.Fatal(err)
	}
	for _, a := range e.r.Alerts() {
		if a.Labels["service"] == "wiki" && a.State != "active" {
			t.Fatalf("a recorded silence mutes nothing: %+v", a)
		}
	}
}

// In a group of which people are told, the alerts another alert inhibits are left out and named.
func TestInhibitedInATold(t *testing.T) {
	cfg := base
	src, _ := matcher.ParseAll([]string{`severity="critical"`})
	dst, _ := matcher.ParseAll([]string{`severity="warning"`})
	cfg.Inhibit = []Inhibit{{Source: src, Target: dst, Equal: []string{"machine"}}}
	e := newEnv(t, cfg)
	crit := map[string]string{"alertname": "DiskFull", "severity": "critical", "machine": "web-1"}
	e.fire(crit, map[string]string{"alertname": "DiskFilling", "severity": "warning", "machine": "web-1"},
		map[string]string{"alertname": "DiskFilling", "severity": "warning", "machine": "web-2"})
	e.tick(31 * time.Second)
	for _, h := range e.s.take() {
		if h.CommonLabels["alertname"] != "DiskFilling" {
			continue
		}
		if len(h.Alerts) != 1 || h.Alerts[0].Labels["machine"] != "web-2" || len(h.Inhibited) != 1 || h.Inhibited[0].Alert.Labels["machine"] != "web-1" ||
			h.Inhibited[0].By.Fingerprint != Fingerprint(crit) {
			t.Fatalf("web-2's is told, web-1's named as inhibited: %+v", h)
		}
		return
	}
	t.Fatal("the group of warnings was not delivered")
}

// A warning people were told of, which a critical alert inhibits later: the bridge is told what inhibits
// it, once, and again when that is over.
func TestInhibitedAfterItWasTold(t *testing.T) {
	cfg := base
	src, _ := matcher.ParseAll([]string{`severity="critical"`})
	dst, _ := matcher.ParseAll([]string{`severity="warning"`})
	cfg.Inhibit = []Inhibit{{Source: src, Target: dst, Equal: []string{"machine"}}}
	e := newEnv(t, cfg)
	crit := map[string]string{"alertname": "DiskFull", "severity": "critical", "machine": "web-1"}
	warn := map[string]string{"alertname": "DiskFilling", "severity": "warning", "machine": "web-1"}
	e.fire(warn)
	e.tick(31 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || len(hooks[0].Inhibited) != 0 {
		t.Fatalf("the warning is told: %+v", hooks)
	}
	e.fire(warn, crit)
	e.tick(31 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].CommonLabels["alertname"] != "DiskFull" {
		t.Fatalf("the critical alert is told: %+v", hooks)
	}
	if len(e.s.inhibited) != 1 || len(e.s.inhibited[0].Inhibited) != 1 || e.s.inhibited[0].Inhibited[0].By.Fingerprint != Fingerprint(crit) {
		t.Fatalf("the warning is marked inhibited: %+v", e.s.inhibited)
	}
	e.fire(warn, crit)
	e.tick(time.Minute)
	if len(e.s.take()) != 0 || len(e.s.inhibited) != 1 {
		t.Fatalf("marked once: %+v", e.s.inhibited)
	}
	// the critical one ends: the warning fires on, in the group people know, and the mark comes off
	e.resolve(crit)
	e.fire(warn)
	e.tick(5 * time.Second)
	if n := len(e.s.inhibited); n != 2 || len(e.s.inhibited[1].Inhibited) != 0 || len(e.s.inhibited[1].Alerts) != 1 {
		t.Fatalf("the mark comes off: %+v", e.s.inhibited)
	}
	for _, h := range e.s.take() {
		if h.CommonLabels["alertname"] == "DiskFilling" {
			t.Fatalf("people know the warning already: %+v", h)
		}
	}
	e.fire(warn)
	e.tick(time.Minute)
	if len(e.s.inhibited) != 2 {
		t.Fatalf("taken off once: %+v", e.s.inhibited)
	}
}
