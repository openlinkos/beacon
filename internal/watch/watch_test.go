package watch

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

type env struct {
	t   *testing.T
	w   *Watch
	st  *store.Store
	cat *catalog.Catalog
	now time.Time
	out []router.Postable
}

func newEnv(t *testing.T, cat string) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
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
	e.w = New(Deps{Catalog: func() *catalog.Catalog { return e.cat }, Store: e.st, Now: func() time.Time { return e.now },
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
func (e *env) run(d time.Duration, reporting ...string) {
	for end := e.now.Add(d); e.now.Before(end); {
		e.now = e.now.Add(10 * time.Second)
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
		t.Fatalf("labels %v, want the rule's %v", a.Labels, want)
	}
	if !strings.Contains(a.Annotations["description"], "tokyo-1 (AS64500)") || !strings.HasSuffix(a.Annotations["runbook"], "/ProbeLocationDown.md") {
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
		t.Fatalf("labels %v, want the rule's %v", a.Labels, want)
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

// What Beacon says of the two alerts is what the rules it ships say, to the letter, so that its own titles
// (internal/bridge/own_alerts.go) know them either way.
func TestWordsAreTheRules(t *testing.T) {
	e := newEnv(t, twoPlaces+`resources: [{name: example.com, kind: domain, expires: "2027-12-01"}]`)
	tokyo, _ := e.cat.Location("tokyo-1")
	mine := map[string]router.Postable{
		AlertLocation + " warning":  e.w.locationDown(tokyo),
		AlertResource + " warning":  e.w.resourceExpiring(e.cat.Resources[0], "warning"),
		AlertResource + " critical": e.w.resourceExpiring(e.cat.Resources[0], "critical"),
	}
	label := regexp.MustCompile(`\{\{ *\$labels\.([a-z]+) *\}\}`)
	for _, file := range []string{"probes.yml", "expiry.yml"} {
		text, err := os.ReadFile("../../deploy/rules/" + file)
		if err != nil {
			t.Fatal(err)
		}
		var rules struct {
			Groups []struct {
				Rules []struct {
					Alert       string            `yaml:"alert"`
					Labels      map[string]string `yaml:"labels"`
					Annotations map[string]string `yaml:"annotations"`
				} `yaml:"rules"`
			} `yaml:"groups"`
		}
		if err := yaml.Unmarshal(text, &rules); err != nil {
			t.Fatal(err)
		}
		for _, g := range rules.Groups {
			for _, r := range g.Rules {
				key := r.Alert + " " + r.Labels["severity"]
				a, ok := mine[key]
				if !ok {
					t.Errorf("%s: a rule of these files that Beacon does not judge itself", key)
					continue
				}
				delete(mine, key)
				fill := func(in map[string]string) map[string]string {
					out := map[string]string{}
					for k, v := range in {
						out[k] = label.ReplaceAllStringFunc(v, func(m string) string { return a.Labels[label.FindStringSubmatch(m)[1]] })
					}
					return out
				}
				if want := fill(r.Annotations); !maps.Equal(a.Annotations, want) {
					t.Errorf("%s says %v, its rule %v", key, a.Annotations, want)
				}
				for k, v := range fill(r.Labels) {
					if a.Labels[k] != v {
						t.Errorf("%s: label %s is %q, its rule's %q", key, k, a.Labels[k], v)
					}
				}
			}
		}
	}
	if len(mine) > 0 {
		t.Errorf("no rule for %v", slices.Collect(maps.Keys(mine)))
	}
}

// told counts what the router would tell people.
type told struct{ hooks []alertmanager.Webhook }

func (s *told) HandleWebhook(_ context.Context, w alertmanager.Webhook) error {
	s.hooks = append(s.hooks, w)
	return nil
}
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
	e.w = New(Deps{Catalog: func() *catalog.Catalog { return e.cat }, Store: e.st, Now: func() time.Time { return e.now }, Post: rt.Ingest})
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
