package watch

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func TestMain(m *testing.M) { quick.Main(m) }

type env struct {
	t   *testing.T
	w   *Watch
	st  *store.Store
	cat *catalog.Catalog
	now time.Time
	out []posted
	off []string // the alerts switched off
}

type posted = router.Postable

func newEnv(t *testing.T, cat string) *env {
	t.Helper()
	st, _ := quick.Store(t)
	e := &env{t: t, st: st, now: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	e.catalogue(cat)
	e.start()
	return e
}

func (e *env) catalogue(y string) {
	e.t.Helper()
	c, err := catalog.Parse(map[string][]byte{"catalog.yaml": []byte(y)})
	if err != nil {
		e.t.Fatal(err)
	}
	e.cat = c
}

// start is a Beacon that begins to lead: another process on the same database.
func (e *env) start() {
	e.w = New(Deps{Catalog: func() *catalog.Catalog { return e.cat }, Off: func() []string { return e.off }, Store: e.st, Now: func() time.Time { return e.now },
		Post: func(sender string, in []router.Postable) error {
			if sender != "" {
				e.t.Errorf("posted as %q", sender)
			}
			e.out = append(e.out, in...)
			return nil
		}})
	e.w.load()
}

// run lets d pass, judging every ten seconds, with the locations that report every minute.
func (e *env) run(d time.Duration, reporting ...string) { e.step(d, 10*time.Second, reporting...) }

// pass lets hours pass in which nothing is measured to the second: it judges once a minute, the longest pause that is
// not taken for an absence.
func (e *env) pass(d time.Duration) { e.step(d, away) }

func (e *env) step(d, every time.Duration, reporting ...string) {
	for end := e.now.Add(d); e.now.Before(end); {
		e.now = e.now.Add(every)
		if e.now.Second() == 0 {
			for _, id := range reporting {
				e.w.Heard(id, e.now)
			}
		}
		e.w.Tick()
	}
}

// take says what was posted since: "+" an alert that fires, once, "-" one that ended, which says no words.
func (e *env) take() []string {
	var out []string
	for _, a := range e.out {
		what := a.Labels["alertname"] + " " + a.Labels["service"] + " " + a.Labels["severity"]
		if !a.Own {
			e.t.Errorf("%s is not marked as Beacon's", what)
		}
		if len(a.Annotations) > 0 {
			what = "+" + what
		} else {
			what = "-" + what
		}
		if !slices.Contains(out, what) {
			out = append(out, what)
		}
	}
	e.out = nil
	return out
}

func (e *env) want(why string, want ...string) {
	e.t.Helper()
	got := e.take()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		e.t.Fatalf("%s: %v, want %v", why, got, want)
	}
}

const twoPlaces = `
locations:
  - {id: tokyo-1, name: Tokyo, region: overseas, network: AS64500}
  - {id: paris-1, name: Paris, region: overseas}
`

const tokyoDown, parisDown = "ProbeLocationDown probe-tokyo-1 warning", "ProbeLocationDown probe-paris-1 warning"

func TestLocationGoesSilentAndComesBack(t *testing.T) {
	e := newEnv(t, twoPlaces)
	e.run(20*time.Minute, "tokyo-1", "paris-1")
	e.want("both report")
	e.run(14*time.Minute+50*time.Second, "paris-1")
	e.want("silent for less than a quarter of an hour")
	e.run(20*time.Second, "paris-1")
	if len(e.out) == 0 {
		t.Fatal("ten minutes of silence and five more are down")
	}
	a := e.out[0]
	if want := map[string]string{"alertname": "ProbeLocationDown", "severity": "warning", "location": "tokyo-1", "region": "overseas", "network": "AS64500",
		"service": "probe-tokyo-1", "failure_domain": "probe-tokyo-1"}; !maps.Equal(a.Labels, want) {
		t.Fatalf("labels %v, want %v", a.Labels, want)
	}
	if !strings.Contains(a.Annotations["description"], "tokyo-1 (AS64500)") || a.Annotations["runbook"] != "" {
		t.Fatalf("annotations %v", a.Annotations)
	}
	e.want("tokyo-1 is down", "+"+tokyoDown)
	e.run(2*time.Minute, "tokyo-1", "paris-1")
	e.want("back", "+"+tokyoDown, "-"+tokyoDown)
	e.run(time.Hour, "tokyo-1", "paris-1")
	e.want("well")
}

// A queue sent late says what was measured then: a location is heard when what it measured is recent.
func TestOldResultsAreNoSignOfLife(t *testing.T) {
	e := newEnv(t, twoPlaces)
	e.run(time.Minute, "tokyo-1", "paris-1")
	silentSince := e.now
	for range 30 {
		e.run(time.Minute, "paris-1")
		e.w.Heard("tokyo-1", silentSince.Add(-time.Hour))
	}
	e.want("only what was measured long ago", "+"+tokyoDown)
}

func TestNeverHeardLocation(t *testing.T) {
	e := newEnv(t, twoPlaces)
	e.run(4*time.Minute+50*time.Second, "paris-1")
	e.want("added less than five minutes ago")
	e.run(20*time.Second, "paris-1")
	e.want("never reported", "+"+tokyoDown)
	e.catalogue(`locations: [{id: paris-1, name: Paris, region: overseas}]`)
	e.run(10*time.Second, "paris-1")
	e.want("removed from the catalogue", "-"+tokyoDown)
}

func TestSilenceIsCountedOverRestarts(t *testing.T) {
	e := newEnv(t, twoPlaces)
	e.run(10*time.Minute, "tokyo-1", "paris-1")
	e.run(8*time.Minute, "paris-1")

	// Beacon is away for an hour: nobody was silent, there was nobody to hear them
	e.now = e.now.Add(time.Hour)
	e.start()
	e.run(6*time.Minute, "paris-1")
	e.want("eight minutes and six")
	e.run(2*time.Minute, "paris-1")
	e.want("eight minutes and eight", "+"+tokyoDown)

	// away again, with tokyo-1 down: the alert goes on, its beginning kept
	var before raised
	for _, a := range e.w.s.Alerts {
		before = *a
	}
	e.now = e.now.Add(time.Hour)
	e.start()
	e.run(10*time.Second, "paris-1")
	if len(e.out) != 1 || !e.out[0].StartsAt.Equal(before.Starts) || !e.out[0].EndsAt.After(e.now) {
		t.Fatalf("the alert goes on at once and as it was: %+v, began %s", e.out, before.Starts)
	}
	e.out = nil
	e.run(time.Minute, "tokyo-1", "paris-1")
	e.want("and ends when the location reports", "+"+tokyoDown, "-"+tokyoDown)
}

// A machine that slept heard nobody either.
func TestAGapInTheClock(t *testing.T) {
	e := newEnv(t, twoPlaces)
	e.run(5*time.Minute, "tokyo-1", "paris-1")
	e.now = e.now.Add(9 * time.Hour)
	e.run(3*time.Minute, "tokyo-1", "paris-1")
	e.want("both were silent for nine hours of sleep")
}

// The first Beacon that judges these itself finds what the rule engine raised, and goes on with it.
func TestTakesOverFromTheRuleEngine(t *testing.T) {
	e := newEnv(t, twoPlaces+`resources: [{name: example.com, kind: domain, expires: "2026-11-20"}]`)
	since := e.now.Add(-3 * time.Hour)
	for _, labels := range []map[string]string{
		{"alertname": "ProbeLocationDown", "severity": "warning", "location": "tokyo-1", "region": "overseas", "network": "AS64500",
			"service": "probe-tokyo-1", "failure_domain": "probe-tokyo-1", "alertgroup": "probes"},
		{"alertname": "ServiceDown", "severity": "critical", "service": "web"},
	} {
		if err := e.st.PutGroup(store.Group{ID: labels["alertname"], Key: labels["alertname"], Status: "firing", StartsAt: since,
			Alerts: []store.Alert{{Fingerprint: labels["alertname"], Status: "firing", Labels: labels, StartsAt: since}}}); err != nil {
			t.Fatal(err)
		}
	}
	e.start()
	e.run(10*time.Second, "paris-1")
	e.want("fires on, with no grace", "+"+tokyoDown, "+ResourceExpiring example.com warning")
	if n := len(e.w.s.Alerts); n != 2 {
		t.Fatalf("%d alerts, want the location's and the resource's: %v", n, e.w.s.Alerts)
	}
	e.run(time.Minute, "tokyo-1", "paris-1")
	if got := e.take(); !slices.Contains(got, "-"+tokyoDown) {
		t.Fatalf("ends when it reports: %v", got)
	}
}

func TestResources(t *testing.T) {
	e := newEnv(t, `resources: [{name: example.com, kind: domain, expires: "2026-12-01"}]`)
	const name = "ResourceExpiring example.com "
	e.run(time.Minute) // thirty days, less a minute
	if len(e.out) == 0 {
		t.Fatal("within thirty days")
	}
	a := e.out[0]
	if want := map[string]string{"alertname": "ResourceExpiring", "severity": "warning", "resource": "example.com", "kind": "domain",
		"service": "example.com", "failure_domain": "example.com"}; !maps.Equal(a.Labels, want) {
		t.Fatalf("labels %v, want %v", a.Labels, want)
	}
	if a.Annotations["summary"] != "domain example.com expires within 30 days" {
		t.Fatalf("summary %q", a.Annotations["summary"])
	}
	e.want("within thirty days", "+"+name+"warning")
	e.now = time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	e.run(10 * time.Second)
	e.want("within seven", "-"+name+"warning", "+"+name+"critical")
	e.now = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	e.run(10 * time.Second)
	if s := e.out[len(e.out)-1].Annotations["summary"]; s != "domain example.com expires within 7 days, or has expired" {
		t.Fatalf("summary %q", s)
	}
	e.want("past it", "+"+name+"critical")
	e.catalogue(`resources: [{name: example.com, kind: domain, expires: "2027-12-01"}]`)
	e.run(10 * time.Second)
	e.want("renewed", "-"+name+"critical")

	e.catalogue(`resources: [{name: example.com, kind: domain, expires: "2026-12-01"}, {name: nas, kind: vps, expires: "2026-12-01"}]`)
	e.run(10 * time.Second)
	e.want("two that expired", "+"+name+"critical", "+ResourceExpiring nas critical")
	e.catalogue(`resources: [{name: nas, kind: vps, expires: "2026-12-01"}]`)
	e.run(10 * time.Second)
	e.want("one removed: over at the next look", "-"+name+"critical", "+ResourceExpiring nas critical")
}

// A location that pushes reports, one that missed several of its pushes or was never heard does not.
func TestReporting(t *testing.T) {
	e := newEnv(t, twoPlaces)
	e.run(5*time.Minute, "tokyo-1")
	if !e.w.Reporting("tokyo-1") || e.w.Reporting("paris-1") || e.w.Reporting("nowhere") {
		t.Error("only tokyo-1 reports")
	}
	e.run(2 * time.Minute)
	if !e.w.Reporting("tokyo-1") {
		t.Error("one push missed")
	}
	e.run(2 * time.Minute)
	if e.w.Reporting("tokyo-1") {
		t.Error("silent for four minutes")
	}
}

func TestAdopt(t *testing.T) {
	e := newEnv(t, twoPlaces+`resources: [{name: example.com, kind: domain, expires: "2027-12-01"}]`)
	in := []router.Postable{
		{Labels: map[string]string{"alertname": "ProbeLocationDown", "severity": "warning", "location": "tokyo-1", "alertgroup": "probes", "cluster": "a"}},
		{Labels: map[string]string{"alertname": "ProbeLocationDown", "severity": "critical", "location": "tokyo-1"}},
		{Labels: map[string]string{"alertname": "ProbeLocationDown", "severity": "warning", "location": "gone-1"}},
		{Labels: map[string]string{"alertname": "ResourceExpiring", "severity": "critical", "resource": "example.com", "kind": "domain", "alertgroup": "expiry"}},
		{Labels: map[string]string{"alertname": "HostDiskFull", "severity": "warning", "location": "tokyo-1"}},
	}
	e.w.Adopt(in)
	tokyo, _ := e.cat.Location("tokyo-1")
	for i, want := range []map[string]string{
		locationLabels(tokyo),
		{"alertname": "ProbeLocationDown", "severity": "critical", "location": "tokyo-1"},
		{"alertname": "ProbeLocationDown", "severity": "warning", "location": "gone-1"},
		resourceLabels(e.cat.Resources[0], "critical"),
		{"alertname": "HostDiskFull", "severity": "warning", "location": "tokyo-1"},
	} {
		if !maps.Equal(in[i].Labels, want) {
			t.Errorf("%d: %v, want %v", i, in[i].Labels, want)
		}
	}
}

// What the rule engine says of a thing the catalogue has lost is still the alert it was here while that fires: not
// an alert that fires no more, nor one that was never Beacon's.
func TestAdoptWhatTheCatalogueLost(t *testing.T) {
	e := newEnv(t, twoPlaces)
	place := locationLabels(catalog.Location{ID: "oslo-1", Region: "overseas", Network: "AS64501"})
	nas := resourceLabels(catalog.Resource{Name: "nas", Kind: "vps"}, "critical")
	domain := resourceLabels(catalog.Resource{Name: "example.com", Kind: "domain"}, "warning")
	of := func(labels map[string]string, more ...string) map[string]string {
		out := maps.Clone(labels)
		for i := 0; i < len(more); i += 2 {
			out[more[i]] = more[i+1]
		}
		return out
	}
	theirs := of(resourceLabels(catalog.Resource{Name: "rack", Kind: "vps"}, "critical"), "cluster", "a")
	sent := of(resourceLabels(catalog.Resource{Name: "key", Kind: "token"}, "critical"), router.SenderLabel, "ci")
	for i, a := range []struct {
		labels map[string]string
		status string
	}{{place, "firing"}, {nas, "firing"}, {domain, "resolved"}, {theirs, "firing"}, {sent, "firing"}} {
		id := strconv.Itoa(i)
		if err := e.st.PutGroup(store.Group{ID: id, Key: id, Status: a.status, StartsAt: e.now,
			Alerts: []store.Alert{{Fingerprint: id, Status: a.status, Labels: a.labels, StartsAt: e.now}}}); err != nil {
			t.Fatal(err)
		}
	}
	raw := func(labels map[string]string) map[string]string { return of(labels, "alertgroup", "expiry") }
	for name, c := range map[string]struct{ in, want map[string]string }{
		"a location":         {raw(place), place},
		"a resource":         {raw(nas), nas},
		"another severity":   {raw(of(nas, "severity", "warning")), raw(of(nas, "severity", "warning"))},
		"another kind":       {raw(of(nas, "kind", "token")), raw(of(nas, "kind", "token"))},
		"one that is over":   {raw(domain), raw(domain)},
		"never Beacon's":     {of(theirs, "cluster", "b"), of(theirs, "cluster", "b")},
		"a sender's":         {raw(of(sent, router.SenderLabel, "")), raw(of(sent, router.SenderLabel, ""))},
		"an alert of others": {raw(of(nas, "alertname", "Renewals")), raw(of(nas, "alertname", "Renewals"))},
	} {
		in := []router.Postable{{Labels: c.in}}
		e.w.Adopt(in)
		if !maps.Equal(in[0].Labels, c.want) {
			t.Errorf("%s: %v, want %v", name, in[0].Labels, c.want)
		}
	}
}

// told counts what the router would tell people.
type told struct{ hooks []alertmanager.Webhook }

func (s *told) HandleWebhook(_ context.Context, w alertmanager.Webhook) error {
	s.hooks = append(s.hooks, w)
	return nil
}
func (s *told) HandleInhibited(context.Context, alertmanager.Webhook) error { return nil }
func (s *told) HandleSilenced(context.Context, alertmanager.Webhook, store.SilenceRecord) error {
	return nil
}
func (s *told) Watchdog() {}

// An installation whose own copy of the rules adds a label to these alerts and writes older words, and
// where some fire as Beacon begins to judge them itself: people hear nothing of the upgrade, one alert of
// each stays, with the rule's words, and it ends once when the rule engine and Beacon both say so.
func TestUpgradeUnderAnotherRuleEngineTellsNothingTwice(t *testing.T) {
	e := newEnv(t, twoPlaces+`resources: [{name: edge-9, kind: vps, expires: "2026-10-20"}]`)
	since := e.now.Add(-72 * time.Hour)
	theirs := []router.Postable{
		{Labels: map[string]string{"alertname": AlertLocation, "severity": "warning", "location": "tokyo-1", "region": "overseas", "network": "AS64500",
			"service": "probe-tokyo-1", "failure_domain": "probe-tokyo-1", "visibility": "internal"},
			Annotations: map[string]string{"summary": "Probe location tokyo-1 has sent no results for 10 minutes"}, StartsAt: since},
		{Labels: map[string]string{"alertname": AlertResource, "severity": "critical", "resource": "edge-9", "kind": "vps",
			"service": "edge-9", "failure_domain": "edge-9", "visibility": "internal"},
			Annotations: map[string]string{"summary": "vps edge-9 expires in -11d 0h 0m 0s"}, StartsAt: since},
	}
	var before []store.Group
	for _, a := range theirs {
		g := store.Group{ID: a.Labels["alertname"], Key: a.Labels["alertname"], Status: "firing", StartsAt: since,
			Alerts: []store.Alert{{Fingerprint: router.Fingerprint(a.Labels), Status: "firing", Labels: a.Labels, Annotations: a.Annotations, StartsAt: since}}}
		if err := e.st.PutGroup(g); err != nil {
			t.Fatal(err)
		}
		before = append(before, g)
	}
	people := &told{}
	rt := router.New(router.Config{GroupBy: []string{"alertname", "service"}, GroupInterval: time.Minute, ResolveTimeout: 5 * time.Minute}, e.st, people,
		func() time.Time { return e.now }, nil)
	e.w = New(Deps{Catalog: func() *catalog.Catalog { return e.cat }, Off: func() []string { return e.off }, Store: e.st, Now: func() time.Time { return e.now }, Post: rt.Ingest})
	rt.Restore(e.w.AdoptGroups(before))
	e.w.load()
	pass := func(d time.Duration, firing bool, reporting ...string) {
		for end := e.now.Add(d); e.now.Before(end); {
			if firing && e.now.Second() == 0 { // vmalert sends all that fires, again and again
				in := make([]router.Postable, 0, len(theirs))
				for _, a := range theirs {
					a.Labels, a.EndsAt = maps.Clone(a.Labels), e.now.Add(2*time.Minute)
					in = append(in, a)
				}
				e.w.Adopt(in)
				if err := rt.Ingest("", in); err != nil {
					t.Fatal(err)
				}
			}
			e.run(10*time.Second, reporting...)
			rt.Flush(context.Background())
		}
	}
	pass(20*time.Minute, true, "paris-1")
	if len(people.hooks) != 0 {
		t.Fatalf("people are told %d times of the upgrade: %+v", len(people.hooks), people.hooks)
	}
	// vmalert is taken away; the two alerts are Beacon's alone.
	pass(20*time.Minute, false, "paris-1")
	if len(people.hooks) != 0 {
		t.Fatalf("people are told %d times that vmalert went: %+v", len(people.hooks), people.hooks)
	}
	e.catalogue(twoPlaces + `resources: [{name: edge-9, kind: vps, expires: "2027-10-20"}]`)
	pass(10*time.Minute, false, "tokyo-1", "paris-1")
	if len(people.hooks) != 2 || people.hooks[0].Status != "resolved" || people.hooks[1].Status != "resolved" {
		t.Fatalf("each ends once: %+v", people.hooks)
	}
	for _, h := range people.hooks {
		if len(h.Alerts) != 1 || !h.Alerts[0].StartsAt.Equal(since) {
			t.Errorf("one alert, from when it began: %+v", h.Alerts)
		}
	}
}

// The state one version writes, the next reads.
func TestStateIsReadable(t *testing.T) {
	e := newEnv(t, twoPlaces)
	e.run(6*time.Minute, "paris-1")
	raw, err := e.st.WatchState()
	if err != nil {
		t.Fatal(err)
	}
	var s state
	if err := json.Unmarshal(raw, &s); err != nil || len(s.Locations) != 2 || len(s.Alerts) != 1 || s.At.IsZero() {
		t.Fatalf("%v: %s", err, raw)
	}
}
