package router

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func TestMain(m *testing.M) { quick.Main(m) }

type sink struct {
	mu        sync.Mutex
	hooks     []alertmanager.Webhook
	silenced  []string               // what HandleSilenced took
	inhibited []alertmanager.Webhook // what HandleInhibited took
	watchdog  int
	fail      bool
}

func (s *sink) HandleWebhook(_ context.Context, w alertmanager.Webhook) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return context.DeadlineExceeded
	}
	s.hooks = append(s.hooks, w)
	return nil
}

func (s *sink) HandleSilenced(_ context.Context, w alertmanager.Webhook, by store.SilenceRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.silenced = append(s.silenced, w.Status+" by "+by.CreatedBy)
	return nil
}

func (s *sink) HandleInhibited(_ context.Context, w alertmanager.Webhook) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inhibited = append(s.inhibited, w)
	return nil
}

func (s *sink) Watchdog() { s.mu.Lock(); s.watchdog++; s.mu.Unlock() }

func (s *sink) take() []alertmanager.Webhook {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.hooks
	s.hooks = nil
	return out
}

type env struct {
	r   *Router
	s   *sink
	st  *store.Store
	now time.Time
}

func newEnv(t *testing.T, cfg Config) *env {
	t.Helper()
	st, _ := quick.Store(t)
	e := &env{s: &sink{}, st: st, now: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	e.r = New(cfg, st, e.s, func() time.Time { return e.now }, nil)
	return e
}

func (e *env) tick(d time.Duration) {
	e.now = e.now.Add(d)
	e.r.Flush(context.Background())
}

// fire posts alerts as vmalert does: firing ones with endsAt some evaluations ahead (tests resend before it).
func (e *env) fire(labels ...map[string]string) {
	var ps []Postable
	for _, l := range labels {
		ps = append(ps, Postable{Labels: l, Annotations: map[string]string{"summary": l["service"] + " is down"}, StartsAt: e.now, EndsAt: e.now.Add(4 * time.Minute)})
	}
	_ = e.r.Ingest("", ps)
}

func (e *env) resolve(labels map[string]string) {
	_ = e.r.Ingest("", []Postable{{Labels: labels, StartsAt: e.now.Add(-time.Hour), EndsAt: e.now.Add(-time.Second)}})
}

func down(svc string) map[string]string {
	return map[string]string{"alertname": "ServiceDown", "service": svc, "severity": "critical", "failure_domain": "pve-us1"}
}

var base = Config{GroupBy: []string{"alertname", "service", "failure_domain"}, GroupWait: 30 * time.Second, GroupInterval: 2 * time.Minute, ResolveTimeout: 5 * time.Minute}

func TestGroupWaitThenResolve(t *testing.T) {
	e := newEnv(t, base)
	e.fire(down("git"))
	e.tick(10 * time.Second)
	if len(e.s.take()) != 0 {
		t.Fatal("nothing before group_wait")
	}
	e.tick(25 * time.Second)
	hooks := e.s.take()
	if len(hooks) != 1 || hooks[0].Status != "firing" || len(hooks[0].Alerts) != 1 || hooks[0].CommonLabels["service"] != "git" ||
		hooks[0].GroupLabels["alertname"] != "ServiceDown" || !strings.Contains(hooks[0].GroupKey, `service="git"`) {
		t.Fatalf("firing: %+v", hooks)
	}
	// the rule engine keeps resending: no change, nothing sent
	e.fire(down("git"))
	e.tick(3 * time.Minute)
	if len(e.s.take()) != 0 {
		t.Fatal("no change, no notification")
	}
	e.resolve(down("git"))
	e.tick(5 * time.Second)
	hooks = e.s.take()
	// the resolution says nothing (Beacon's monitors resolve by labels): it keeps what it fired with
	if len(hooks) != 1 || hooks[0].Status != "resolved" || hooks[0].Alerts[0].Status != "resolved" || hooks[0].CommonAnnotations["summary"] != "git is down" {
		t.Fatalf("resolved: %+v", hooks)
	}
	e.tick(5 * time.Minute)
	if len(e.s.take()) != 0 || e.r.Firing() != 0 || len(e.r.groups) != 0 || len(e.r.alerts) != 0 {
		t.Fatal("a resolved group is forgotten")
	}
}

func TestRouteGroupsAcrossServicesAndIntervals(t *testing.T) {
	cfg := base
	m, _ := CompileLabels(map[string]string{"alertname": "MainlandPathDegraded|ServiceDegraded"})
	cfg.Routes = []Route{{Match: m, GroupBy: []string{"alertname", "severity"}}}
	e := newEnv(t, cfg)
	path := func(svc string) map[string]string {
		return map[string]string{"alertname": "MainlandPathDegraded", "service": svc, "severity": "warning"}
	}
	e.fire(path("a"), path("b"))
	e.tick(31 * time.Second)
	hooks := e.s.take()
	if len(hooks) != 1 || len(hooks[0].Alerts) != 2 || hooks[0].CommonLabels["service"] != "" {
		t.Fatalf("one card for both services: %+v", hooks)
	}
	// a third service joins: sent at the next group_interval, not before
	e.fire(path("a"), path("b"), path("c"))
	e.tick(30 * time.Second)
	if len(e.s.take()) != 0 {
		t.Fatal("changes wait for group_interval")
	}
	e.tick(2 * time.Minute)
	if hooks = e.s.take(); len(hooks) != 1 || len(hooks[0].Alerts) != 3 {
		t.Fatalf("after group_interval: %+v", hooks)
	}
}

func TestRouteGroupWaitKeepsIncidentIdentity(t *testing.T) {
	critical := down("git")
	warning := down("registry")
	warning["severity"] = "warning"
	plain := newEnv(t, base)
	key, _, _ := plain.r.groupOf(critical)

	cfg := base
	match, err := CompileLabels(map[string]string{"alertname": "ServiceDown", "severity": "critical"})
	if err != nil {
		t.Fatal(err)
	}
	wait := 5 * time.Second
	cfg.Routes = []Route{{Match: match, GroupWait: &wait}}
	e := newEnv(t, cfg)
	e.fire(critical, warning)
	e.tick(4 * time.Second)
	if hooks := e.s.take(); len(hooks) != 0 {
		t.Fatalf("received alerts before the shorter wait: %+v", hooks)
	}
	e.tick(time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].GroupKey != key || hooks[0].CommonLabels["severity"] != "critical" {
		t.Fatalf("expected only the critical alert with its original group key: %+v", hooks)
	}
	e.tick(25 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].CommonLabels["severity"] != "warning" {
		t.Fatalf("expected the warning after the configured default wait: %+v", hooks)
	}
	e.resolve(critical)
	e.tick(time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].GroupKey != key || hooks[0].Status != "resolved" {
		t.Fatalf("expected the same critical alert to resolve: %+v", hooks)
	}
}

func TestRouteGroupWaitIgnoresSilencedMember(t *testing.T) {
	match, err := CompileLabels(map[string]string{"severity": "critical"})
	if err != nil {
		t.Fatal(err)
	}
	zero := time.Duration(0)
	cfg := base
	cfg.Routes = []Route{{Match: match, GroupWait: &zero}}
	e := newEnv(t, cfg)
	critical, warning := down("git"), down("git")
	warning["severity"] = "warning"
	e.fire(critical, warning)
	if _, err := e.r.CreateSilence(context.Background(), map[string]string{"severity": "critical"}, e.now, e.now.Add(time.Hour), "alice", "person", "deploy", ""); err != nil {
		t.Fatal(err)
	}
	e.tick(5 * time.Second)
	if hooks := e.s.take(); len(hooks) != 0 {
		t.Fatalf("silenced critical alert shortened the wait: %+v", hooks)
	}
	e.tick(25 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].CommonLabels["severity"] != "warning" {
		t.Fatalf("expected only the warning after its wait: %+v", hooks)
	}
}

func TestInhibitAndSilence(t *testing.T) {
	cfg := base
	src, _ := Matchers(map[string]string{"alertname": "HostDown"})
	dst, _ := Matchers(map[string]string{"alertname": "ServiceDown|ServiceDegraded"})
	cfg.Inhibit = []Inhibit{{Source: src, Target: dst, Equal: []string{"failure_domain"}}}
	e := newEnv(t, cfg)
	host := map[string]string{"alertname": "HostDown", "service": "pve-us1", "severity": "critical", "failure_domain": "pve-us1"}
	e.fire(host, down("git"), down("hub"))
	e.tick(31 * time.Second)
	hooks := e.s.take()
	if len(hooks) != 1 || hooks[0].CommonLabels["alertname"] != "HostDown" {
		t.Fatalf("only HostDown, the services are inhibited: %+v", hooks)
	}
	// a silence matching the HostDown alert: no group left to send
	e2 := newEnv(t, base)
	if _, err := e2.r.CreateSilence(context.Background(), map[string]string{"service": "git"}, e2.now, e2.now.Add(time.Hour), "alice", "person", "deploy", ""); err != nil {
		t.Fatal(err)
	}
	e2.fire(down("git"), down("hub"))
	e2.tick(31 * time.Second)
	hooks = e2.s.take()
	if len(hooks) != 1 || hooks[0].CommonLabels["service"] != "hub" {
		t.Fatalf("git is silenced: %+v", hooks)
	}
	ss, _ := e2.r.Silences(context.Background())
	if len(ss) != 1 || ss[0].Status.State != "active" || ss[0].CreatedBy != "alice" || !ss[0].Matchers[0].IsEqual {
		t.Fatalf("silences %+v", ss)
	}
	if err := e2.r.ExpireSilence(context.Background(), ss[0].ID); err != nil {
		t.Fatal(err)
	}
	e2.fire(down("git"), down("hub"))
	e2.tick(5 * time.Second)
	hooks = e2.s.take()
	if len(hooks) != 1 || hooks[0].CommonLabels["service"] != "git" {
		t.Fatalf("after the silence ends, git is sent: %+v", hooks)
	}
	if err := e2.r.ExpireSilence(context.Background(), ss[0].ID); err == nil {
		t.Error("expiring twice must fail")
	}
}

func TestSilencedGroupStaysQuietAndResolvesAfterwards(t *testing.T) {
	e := newEnv(t, base)
	e.fire(down("git"))
	e.tick(31 * time.Second)
	e.s.take()
	id, _ := e.r.CreateSilence(context.Background(), map[string]string{"alertname": "ServiceDown", "service": "git"}, e.now, e.now.Add(time.Hour), "a", "person", "x", "")
	e.fire(down("git"))
	e.tick(3 * time.Minute)
	if len(e.s.take()) != 0 {
		t.Fatal("a silenced group sends nothing")
	}
	e.resolve(down("git"))
	e.tick(5 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].Status != "resolved" {
		t.Fatalf("the resolution still goes out, so the card turns green: %+v", hooks)
	}
	_ = id
}

func TestResolveTimeoutAndRestore(t *testing.T) {
	e := newEnv(t, base)
	// an alert without endsAt lasts resolve_timeout
	_ = e.r.Ingest("", []Postable{{Labels: down("git")}})
	e.tick(31 * time.Second)
	e.s.take()
	e.tick(5 * time.Minute)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].Status != "resolved" {
		t.Fatalf("resolved after resolve_timeout: %+v", hooks)
	}

	// restart: the bridge's firing group comes back; the rule engine does not resend it
	r2 := newEnv(t, base)
	fp := Fingerprint(down("hub"))
	key, _, _ := r2.r.groupOf(down("hub"))
	r2.r.Restore([]store.Group{{ID: "x", Key: key, Status: "firing", StartsAt: r2.now.Add(-time.Hour),
		Alerts: []store.Alert{{Fingerprint: fp, Status: "firing", Labels: down("hub"), StartsAt: r2.now.Add(-time.Hour)}}}})
	r2.tick(time.Minute)
	if len(r2.s.take()) != 0 {
		t.Fatal("a restored group is not sent again")
	}
	r2.fire(down("hub")) // still firing: the rule engine resends, nothing changes
	r2.tick(3 * time.Minute)
	if len(r2.s.take()) != 0 {
		t.Fatal("still nothing to send")
	}
	r2.tick(6 * time.Minute) // no resend since: it resolved while we were down
	if hooks := r2.s.take(); len(hooks) != 1 || hooks[0].Status != "resolved" || hooks[0].GroupKey != key {
		t.Fatalf("resolved after restore: %+v", hooks)
	}
}

func TestWatchdogAndFailures(t *testing.T) {
	e := newEnv(t, base)
	_ = e.r.Ingest("", []Postable{{Labels: map[string]string{"alertname": "Watchdog", "severity": "none"}, EndsAt: e.now.Add(time.Minute)}})
	if e.s.watchdog != 1 || len(e.r.alerts) != 0 {
		t.Fatalf("watchdog %d, alerts %d", e.s.watchdog, len(e.r.alerts))
	}
	// a failed delivery is retried, but not at every flush
	e.s.fail = true
	e.fire(down("git"))
	e.tick(31 * time.Second)
	e.s.fail = false
	e.tick(10 * time.Second)
	if len(e.s.take()) != 0 {
		t.Fatal("not within 30 seconds of the failure")
	}
	e.tick(25 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].Status != "firing" {
		t.Fatalf("retried: %+v", hooks)
	}
	if err := e.r.Ingest("", make([]Postable, MaxAlerts+1)); err == nil {
		t.Error("too many alerts accepted")
	}
}

// A group is described by what fires in it: a certificate's warning that ends as the critical alert
// takes its place leaves the group critical, with the critical alert's words, and still so once both
// have ended.
func TestSeverityRises(t *testing.T) {
	e := newEnv(t, base)
	cert := func(sev, summary string, starts, ends time.Time) {
		p := Postable{Labels: map[string]string{"alertname": "CertificateExpiring", "service": "shop", "severity": sev}, StartsAt: starts, EndsAt: ends}
		if summary != "" {
			p.Annotations = map[string]string{"summary": summary}
		}
		if err := e.r.Ingest("", []Postable{p}); err != nil {
			t.Fatal(err)
		}
	}
	began := e.now
	cert("warning", "The certificate of Shop expires in 7 d", began, e.now.Add(time.Hour))
	e.tick(35 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].CommonLabels["severity"] != "warning" {
		t.Fatalf("firing: %+v", hooks)
	}
	e.now = e.now.Add(10 * time.Minute)
	cert("warning", "", began, e.now)
	rose := e.now
	cert("critical", "The certificate of Shop expires in 6 d", rose, e.now.Add(time.Hour))
	e.tick(time.Second)
	hooks := e.s.take()
	if len(hooks) != 1 || hooks[0].Status != "firing" || hooks[0].CommonLabels["severity"] != "critical" ||
		hooks[0].CommonAnnotations["summary"] != "The certificate of Shop expires in 6 d" {
		t.Fatalf("a rise: %+v", hooks)
	}
	if len(hooks[0].Alerts) != 2 {
		t.Errorf("the ended alert is still told of: %+v", hooks[0].Alerts)
	}
	e.now = e.now.Add(10 * time.Minute)
	cert("critical", "", rose, e.now)
	e.tick(time.Second)
	hooks = e.s.take()
	if len(hooks) != 1 || hooks[0].Status != "resolved" || hooks[0].CommonLabels["severity"] != "critical" ||
		hooks[0].CommonAnnotations["summary"] != "The certificate of Shop expires in 6 d" {
		t.Fatalf("resolved: %+v", hooks)
	}
}

// A group that only silences keep from people is handed over once as silenced, and its end too; one that
// maintenance or another alert mutes is not.
func TestSilencedGroupsAreHandedOver(t *testing.T) {
	ctx := context.Background()
	cfg := base
	cfg.Maintenance = func(service string, _ time.Time) bool { return service == "moving" }
	e := newEnv(t, cfg)
	if _, err := e.r.RecordSilence(ctx, map[string]string{"service": "moving"}, e.now, e.now.Add(time.Hour), "bot", "known", ""); err != nil {
		t.Fatal(err)
	}
	// made last: the store forgets silences that ended a week ago by its own clock
	if _, err := e.r.CreateSilence(ctx, map[string]string{"service": "git"}, e.now, e.now.Add(time.Hour), "Alice", "person", "known", ""); err != nil {
		t.Fatal(err)
	}
	e.fire(down("git"), down("moving"))
	e.tick(10 * time.Second)
	if len(e.s.silenced) != 0 {
		t.Fatal("nothing before group_wait")
	}
	e.tick(25 * time.Second)
	e.tick(5 * time.Second)
	if got := strings.Join(e.s.silenced, ", "); got != "firing by Alice" || len(e.s.take()) != 0 {
		t.Fatalf("silenced: %q", got)
	}
	e.resolve(down("git"))
	e.resolve(down("moving"))
	e.tick(5 * time.Second)
	if got := strings.Join(e.s.silenced, ", "); got != "firing by Alice, resolved by " || len(e.s.take()) != 0 || len(e.r.groups) != 0 {
		t.Fatalf("recovered: %q, %d groups", got, len(e.r.groups))
	}
	// one that still fires when the silence ends is delivered as a new one
	e.fire(down("git"))
	e.tick(35 * time.Second)
	e.now = e.now.Add(time.Hour)
	e.fire(down("git"))
	e.tick(time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].Status != "firing" {
		t.Fatalf("after the silence: %+v", hooks)
	}
}

// An instance that leads again knows nothing of its earlier lead: what fired, was told and ended under
// another leader is told when it fires again. What was posted before Restore is kept.
func TestRestoreAfterAnotherLead(t *testing.T) {
	e := newEnv(t, base)
	e.fire(down("git"))
	e.tick(35 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 {
		t.Fatalf("firing: %+v", hooks)
	}
	ctx, end := context.WithCancel(context.Background())
	end()
	e.r.Run(ctx) // the lead ends; the next leader sees git recover, and nothing fires in the store
	e.now = e.now.Add(3 * time.Minute)
	e.fire(down("web")) // posted while this instance takes the lead again
	e.r.Restore(nil)
	e.fire(down("git"))
	e.tick(35 * time.Second)
	var got []string
	for _, h := range e.s.take() {
		got = append(got, h.Status+" "+h.CommonLabels["service"])
	}
	slices.Sort(got)
	if s := strings.Join(got, ", "); s != "firing git, firing web" {
		t.Fatalf("after leading again: %q", s)
	}
	e.r.Restore(nil) // a lead that ended without a word
	e.fire(down("git"))
	e.tick(35 * time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || hooks[0].Status != "firing" {
		t.Fatalf("after leading once more: %+v", hooks)
	}
}

// Two alerts that a rule could each mute by the other mute neither: one of them has to reach people.
func TestInhibitionLeavesOne(t *testing.T) {
	cfg := base
	both, _ := Matchers(map[string]string{"alertname": "ServiceDown|HostDown"})
	cfg.Inhibit = []Inhibit{{Source: both, Target: both, Equal: []string{"failure_domain"}}}
	e := newEnv(t, cfg)
	host := down("host")
	host["alertname"] = "HostDown"
	e.fire(down("git"), host)
	e.tick(35 * time.Second)
	if hooks := e.s.take(); len(hooks) != 2 {
		t.Fatalf("%d of 2 alerts were told", len(hooks))
	}
}

// Beacon and the rule engine may both judge the same thing: one alert, told once, which fires while either
// says so.
func TestTwoJudgesOneAlert(t *testing.T) {
	loc := map[string]string{"alertname": "ProbeLocationDown", "service": "probe-tokyo-1", "location": "tokyo-1", "severity": "warning"}
	say := func(e *env, own, fires bool, summary string) {
		t.Helper()
		until := e.now.Add(3 * time.Minute)
		if !fires {
			until = e.now
		}
		if err := e.r.Ingest("", []Postable{{Labels: loc, Annotations: map[string]string{"summary": summary}, StartsAt: e.now.Add(-time.Minute), EndsAt: until, Own: own}}); err != nil {
			t.Fatal(err)
		}
	}
	for name, first := range map[string]bool{"Beacon first": true, "the rule engine first": false} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, base)
			say(e, first, true, "down")
			e.tick(31 * time.Second)
			if h := e.s.take(); len(h) != 1 || len(h[0].Alerts) != 1 {
				t.Fatalf("told once: %+v", h)
			}
			say(e, !first, true, "down")
			e.tick(150 * time.Second)
			if h := e.s.take(); len(h) != 0 {
				t.Fatalf("told again when the other said it: %+v", h)
			}
			say(e, first, true, "down")
			say(e, !first, true, "down")
			say(e, first, false, "")
			e.tick(150 * time.Second)
			if h := e.s.take(); len(h) != 0 || e.r.Firing() != 1 {
				t.Fatalf("ended while the other says it fires: %+v", h)
			}
			say(e, !first, false, "")
			e.tick(5 * time.Second)
			if h := e.s.take(); len(h) != 1 || h[0].Status != "resolved" {
				t.Fatalf("ends when neither says it: %+v", h)
			}
		})
	}

	t.Run("one of them goes away", func(t *testing.T) {
		e := newEnv(t, base)
		say(e, false, true, "the words of the rule")
		say(e, true, true, "down")
		e.tick(31 * time.Second)
		if h := e.s.take(); len(h) != 1 || h[0].CommonAnnotations["summary"] != "the words of the rule" {
			t.Fatalf("the rule engine's words stand while it speaks: %+v", h)
		}
		for range 5 {
			e.tick(time.Minute)
			say(e, true, true, "down")
		}
		if h := e.s.take(); len(h) != 0 || e.r.Firing() != 1 {
			t.Fatalf("the alert outlives a rule engine that went away, in silence: %+v", h)
		}
		say(e, true, false, "")
		e.tick(5 * time.Second)
		if h := e.s.take(); len(h) != 1 || h[0].Status != "resolved" {
			t.Fatalf("and ends: %+v", h)
		}
	})
}
