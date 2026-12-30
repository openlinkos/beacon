package status

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/testutil/quick"
	"github.com/openlinkos/beacon/internal/vm"
)

func TestMain(m *testing.M) { quick.Main(m) }

// fakeVM answers the agreement query from a model: the state of each service at each minute (the
// minute that ends at t), as VictoriaMetrics would have computed it from the probes; and the query of
// what Beacon judged of push monitors and groups from another (judged), nothing without one.
type fakeVM struct {
	mu      sync.Mutex
	calls   int
	queries []string
	state   func(svc string, t time.Time) byte
	judged  func(svc string, t time.Time) byte
}

var servicesRe = regexp.MustCompile(`service=~?"([^"]*)"`)

// servicesIn reads the services a selector of the agreement query names.
func servicesIn(q string) []string {
	m := servicesRe.FindStringSubmatch(q)
	if m == nil {
		return nil
	}
	var out []string
	for _, s := range strings.Split(m[1], "|") {
		out = append(out, strings.ReplaceAll(s, `\\`, ""))
	}
	return out
}

func (f *fakeVM) QueryRange(_ context.Context, q string, start, end time.Time, step time.Duration) ([]vm.Series, error) {
	f.mu.Lock()
	f.calls++
	f.queries = append(f.queries, q)
	f.mu.Unlock()
	state := f.state
	if strings.Contains(q, monitor.JudgedMetric) {
		state = f.judged
	}
	var out []vm.Series
	for _, svc := range servicesIn(q) {
		s := vm.Series{Labels: map[string]string{"service": svc}}
		for t := start; state != nil && !t.After(end); t = t.Add(step) {
			if v := state(svc, t); v != minNone {
				s.Points = append(s.Points, vm.Point{T: t, V: float64(v)})
			}
		}
		if len(s.Points) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeVM) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

const catalogue = `locations:
  - {id: edge-1, name: United States - Los Angeles, region: overseas, network: CN2 GIA}
  - {id: edge-2, name: Germany - Frankfurt, region: overseas}
  - {id: edge-3, name: Mainland China - Shanghai, region: mainland}
status_pages:
  - name: public
    title: {en: Example Status, zh: Example Status ZH}
    description: Whether Example's public services work.
    host: uptime.example.com
    languages: [en, zh]
    components:
      - {name: mirrors, title: Mirrors, page: mirrors}
      - {name: api, title: API, description: The public API, services: [api.example.com]}
    groups:
      - {title: Registries, components: [mirrors]}
  - name: all-notes
    title: Everything
    notes: all
    components:
      - {name: api, title: API, services: [api.example.com]}
`

const webTargets = `- targets: [https://docker.example.com/v2/]
  labels: {module: http_head, service: docker.example.com, page: mirrors}
- targets: [https://ghcr.example.com/v2/]
  labels: {module: http_head, service: ghcr.example.com, page: mirrors}
- targets: [https://mirror-origin.example.net/healthz]
  labels: {module: http_head, service: mirror-origin, page: mirrors, visibility: internal}
- targets: [https://api.example.com/healthz]
  labels: {module: http_head, service: api.example.com, severity: critical}
`

type env struct {
	t   *testing.T
	now time.Time
	st  *store.Store
	cdb *configdb.Service
	b   *bridge.Bridge
	am  *testutil.AM
	vm  *fakeVM
	s   *Service
	// state is what the probes say of a service at t; operational everywhere by default
	state map[string]func(t time.Time) byte
	// judged is what Beacon wrote of a push monitor or a group at t; nothing by default
	judged map[string]func(t time.Time) byte
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, now: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC), am: &testutil.AM{}, state: map[string]func(time.Time) byte{},
		judged: map[string]func(time.Time) byte{}}
	st, _ := quick.Store(t)
	e.st = st
	now := func() time.Time { return e.now }
	e.cdb = configdb.Open(configdb.Deps{Store: st, Lang: i18n.EN, Now: now})
	if _, err := e.cdb.Import(context.Background(), configdb.Actor{Name: "test", Via: "cli"},
		configdb.Files{"catalog/catalog.yaml": catalogue, "targets/all-web.yaml": webTargets}, "", false); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Language: "en", Location: time.UTC, AckTTL: config.Duration(4 * time.Hour), Feishu: config.Feishu{MonthlyBudget: 1000},
		OnCallByID: map[string]config.OnCaller{}, Escalation: map[string]config.Policy{"critical": {Channel: "webhook"}, "warning": {Channel: "webhook"}}}
	e.b = bridge.New(bridge.Deps{Config: cfg, Store: st, AM: e.am, Bot: &testutil.Bot{}, Now: now})
	e.vm = &fakeVM{state: func(svc string, t time.Time) byte {
		if f, ok := e.state[svc]; ok {
			return f(t)
		}
		return minOK
	}, judged: func(svc string, t time.Time) byte {
		if f, ok := e.judged[svc]; ok {
			return f(t)
		}
		return minNone
	}}
	e.s = New(Deps{Config: e.cdb, Bridge: e.b, Store: st, VM: e.vm, PublicURL: "https://beacon.example.com", Location: time.UTC, Now: now})
	return e
}

// fire posts an alert group for the services, as the router would.
func (e *env) fire(alertname, severity string, starts time.Time, svcs ...string) string {
	e.t.Helper()
	key := "{}:{alertname=\"" + alertname + "\",services=\"" + strings.Join(svcs, ",") + "\"}"
	w := alertmanager.Webhook{Version: "4", GroupKey: key, Status: "firing",
		GroupLabels:  map[string]string{"alertname": alertname},
		CommonLabels: map[string]string{"alertname": alertname, "severity": severity}}
	if len(svcs) == 1 {
		w.GroupLabels["service"], w.CommonLabels["service"] = svcs[0], svcs[0]
	}
	for i, s := range svcs {
		w.Alerts = append(w.Alerts, alertmanager.Alert{Status: "firing", Fingerprint: s + string(rune('a'+i)), StartsAt: starts,
			Labels: map[string]string{"alertname": alertname, "service": s, "severity": severity}})
	}
	if err := e.b.HandleWebhook(context.Background(), w); err != nil {
		e.t.Fatal(err)
	}
	return bridge.GroupID(key)
}

// incident is the incident of the group's episode now.
func (e *env) incident(group string) string {
	e.t.Helper()
	g, ok := e.st.Group(group)
	if !ok {
		e.t.Fatalf("no group %s", group)
	}
	return store.IncidentID(group, g.Episode)
}

func (e *env) resolve(alertname string, svcs ...string) {
	e.t.Helper()
	key := "{}:{alertname=\"" + alertname + "\",services=\"" + strings.Join(svcs, ",") + "\"}"
	w := alertmanager.Webhook{Version: "4", GroupKey: key, Status: "resolved",
		GroupLabels: map[string]string{"alertname": alertname}, CommonLabels: map[string]string{"alertname": alertname}}
	for i, s := range svcs {
		w.Alerts = append(w.Alerts, alertmanager.Alert{Status: "resolved", Fingerprint: s + string(rune('a'+i)), Labels: map[string]string{"service": s}})
	}
	if err := e.b.HandleWebhook(context.Background(), w); err != nil {
		e.t.Fatal(err)
	}
}

// page computes a page afresh, the probes' minutes too, as it is after the caches have run out.
func (e *env) page(name, lang string) *Page {
	e.t.Helper()
	e.s.mu.Lock()
	clear(e.s.pages)
	e.s.mu.Unlock()
	e.s.hist = newHistory()
	p, err := e.s.Page(context.Background(), name, lang)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func component(t *testing.T, p *Page, name string) Component {
	t.Helper()
	c, ok := p.Component(name)
	if !ok {
		t.Fatalf("no component %s", name)
	}
	return c
}

// between is a state for [from, to), operational outside.
func between(from, to time.Time, state byte) func(time.Time) byte {
	return func(t time.Time) byte {
		minute := t.Add(-time.Minute) // the minute that ends at t
		if !minute.Before(from) && minute.Before(to) {
			return state
		}
		return minOK
	}
}

func TestAgreementQuery(t *testing.T) {
	q := agreement(selector([]string{"api.example.com", "docker.example.com"}))
	for _, want := range []string{
		`max by (service, location) (max_over_time(probe_success{job="probe",service=~"api\\.example\\.com|docker\\.example\\.com"}[3m])) == bool 0`,
		"sum by (service) ", "count by (service) ", ">= bool 2", "* 2 >= bool", "1 + (",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("the query lacks %s:\n%s", want, q)
		}
	}
	if s := selector([]string{"one"}); s != `service="one"` {
		t.Errorf("one service: %s", s)
	}
	// a label from the targets that could change the query is never put into one; many services take
	// several queries, so that none grows too long
	f := &fakeVM{state: func(string, time.Time) byte { return minOK }}
	svcs := []string{`bad"} or vector(1) #`}
	for i := range perQuery + 1 {
		svcs = append(svcs, fmt.Sprintf("svc-%d", i))
	}
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	mins, err := query(context.Background(), f, svcs, nil, dayStart(now, time.UTC, 0), now)
	if err != nil || f.calls != 2 || len(mins) != perQuery+2 || mins[svcs[0]][0] != minNone || mins["svc-0"][0] != minOK {
		t.Errorf("queries: %d, %v", f.calls, err)
	}
	for _, q := range f.queries {
		if strings.Contains(q, "vector(1)") {
			t.Errorf("an unsafe label reached a query: %s", q)
		}
	}
}

func TestComponentsFromTargets(t *testing.T) {
	e := newEnv(t)
	p := e.page("public", "")
	if got := component(t, p, "mirrors").services; !slices.Equal(got, []string{"docker.example.com", "ghcr.example.com"}) {
		t.Errorf("the mirrors component is backed by %v: a target labelled visibility: internal is never on a page", got)
	}
	if p.Title != "Example Status" || p.Language != "en" || !slices.Equal(p.Languages, []string{"en", "zh"}) {
		t.Errorf("page: %+v", p)
	}
	if p.URL != "https://uptime.example.com/" || p.Links.JSON != "https://uptime.example.com/status.json" || p.Links.Feed != "https://uptime.example.com/feed.atom" {
		t.Errorf("a page with its own host is linked there: %+v", p.Links)
	}
	if zh := e.page("public", "zh-CN"); zh.Title != "Example Status ZH" || zh.Language != "zh" || zh.Summary != i18n.T(i18n.ZH, "All systems operational") {
		t.Errorf("Chinese: %q %q %q", zh.Title, zh.Language, zh.Summary)
	}
	if fr := e.page("public", "fr"); fr.Language != "en" {
		t.Errorf("a language the page lacks: %s", fr.Language)
	}
	if len(p.Locations) != 3 || p.Locations[2] != "United States - Los Angeles (CN2 GIA)" {
		t.Errorf("locations: %v", p.Locations)
	}
	if len(p.Groups) != 1 || component(t, p, "mirrors").Group != "Registries" || component(t, p, "api").Group != "" {
		t.Errorf("groups: %+v", p.Groups)
	}
	if def, ok := e.s.Def(""); !ok || def.Name != "all-notes" {
		t.Errorf("without a default, /status is the first page by name: %v", def.Name)
	}
	if def, ok := e.s.ByHost("uptime.example.com"); !ok || def.Name != "public" {
		t.Errorf("by host: %v %v", def.Name, ok)
	}
	if _, err := e.s.Page(context.Background(), "nope", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown page: %v", err)
	}
}

func TestStateFromProbes(t *testing.T) {
	e := newEnv(t)
	p := e.page("public", "")
	if p.Status != Operational || p.Summary != "All systems operational" {
		t.Errorf("all up: %s %q", p.Status, p.Summary)
	}
	// the probes agree the API is down in the last minutes: the page says so before any alert fires
	e.state["api.example.com"] = between(e.now.Add(-4*time.Minute), e.now, minDown)
	e.state["docker.example.com"] = between(e.now.Add(-4*time.Minute), e.now, minDegraded)
	p = e.page("public", "")
	if c := component(t, p, "api"); c.Status != Down {
		t.Errorf("api: %s", c.Status)
	}
	if c := component(t, p, "mirrors"); c.Status != Degraded {
		t.Errorf("mirrors, one of whose services fails from some locations: %s", c.Status)
	}
	if p.Status != Down || p.Summary != "API is down" {
		t.Errorf("overall: %s %q", p.Status, p.Summary)
	}
	if len(p.Incidents) != 0 {
		t.Errorf("no alert, no incident: %+v", p.Incidents)
	}
	// nothing reports: no data
	e.state["api.example.com"] = func(time.Time) byte { return minNone }
	e.state["docker.example.com"] = func(time.Time) byte { return minNone }
	e.state["ghcr.example.com"] = func(time.Time) byte { return minNone }
	p = e.page("public", "")
	if p.Status != NoData || p.Summary != "No data yet" || component(t, p, "api").History[Days-1].Status != NoData {
		t.Errorf("no data: %s %q", p.Status, p.Summary)
	}
}

func TestIncidentsFromAlerts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	started := e.now.Add(-20 * time.Minute)
	group := e.fire("ServiceDown", "critical", started, "api.example.com")
	id := e.incident(group)
	e.fire("CertificateExpiring", "warning", started, "api.example.com") // not an availability alert
	e.fire("ServiceDegraded", "warning", started, "docker.example.com", "other.example.com")
	if _, err := e.b.AddNote(ctx, group, bridge.Actor{Name: "claude-oncall", Via: "mcp"}, "public: The API's database filled its disk; we are freeing space. <b>hi</b>"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.AddNote(ctx, group, bridge.Actor{Name: "alex", Via: "console"}, "restarted postgres on edge-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Ack(ctx, group, bridge.Actor{Name: "alex", Via: "console"}, ""); err != nil {
		t.Fatal(err)
	}
	p := e.page("public", "")
	// the probes are fine, but the alert fires: the page agrees with the alert
	if c := component(t, p, "api"); c.Status != Down {
		t.Errorf("api while ServiceDown fires: %s", c.Status)
	}
	if c := component(t, p, "mirrors"); c.Status != Degraded {
		t.Errorf("mirrors while ServiceDegraded fires for one of its services: %s", c.Status)
	}
	if len(p.Incidents) != 2 {
		t.Fatalf("incidents: %+v", p.Incidents)
	}
	in, ok := p.Incident(id)
	if !ok || in.Status != "active" || in.Impact != Down || in.Title != "Outage: API" || !slices.Equal(in.Components, []string{"api"}) ||
		in.URL != "https://uptime.example.com/incidents/"+id {
		t.Fatalf("the outage: %+v", in)
	}
	kinds := []string{}
	for _, u := range in.Updates {
		kinds = append(kinds, u.Kind)
	}
	if !slices.Equal(kinds, []string{"note", "acknowledged", "detected"}) {
		t.Errorf("updates, the newest first, only the note marked public: %v", kinds)
	}
	if u := in.Updates[0]; u.By != "agent" || u.Text != "The API's database filled its disk; we are freeing space. <b>hi</b>" {
		t.Errorf("the agent's public note: %+v", u)
	}
	for _, other := range p.Incidents {
		if other.ID != id && (other.Impact != Degraded || other.Title != "Partial outage: Mirrors" || !slices.Equal(other.Components, []string{"mirrors"})) {
			t.Errorf("the partial outage: %+v", other)
		}
	}
	// a page that publishes every note
	all := e.page("all-notes", "")
	if in, _ := all.Incident(id); len(in.Updates) != 4 || in.Updates[0].By != "person" || in.Updates[0].Text != "restarted postgres on edge-1" {
		t.Errorf("with notes: all: %+v", in.Updates)
	}
	if zh, _ := e.page("public", "zh").Incident(id); zh.Title != i18n.T(i18n.ZH, "Outage: %s", "API") {
		t.Errorf("Chinese title: %q", zh.Title)
	}

	// it resolves: the API is back, the incident is in the past with its end
	e.now = e.now.Add(10 * time.Minute)
	e.resolve("ServiceDown", "api.example.com")
	p = e.page("public", "")
	if c := component(t, p, "api"); c.Status != Operational {
		t.Errorf("api after the outage: %s", c.Status)
	}
	in, _ = p.Incident(id)
	if in.Status != "resolved" || in.Resolved == nil || !in.Resolved.Equal(e.now) || in.Updates[0].Kind != "resolved" {
		t.Errorf("resolved: %+v", in)
	}
	today := component(t, p, "api").History[Days-1]
	if today.Status != Down || !slices.Contains(today.Incidents, id) || today.DownMinutes != 30 {
		t.Errorf("today's history holds the outage, minute by minute: %+v", today)
	}

	// the alert group is forgotten after a week; the incident stays as long as the history
	gone := slices.DeleteFunc(e.st.Groups(), func(g store.Group) bool { return g.Firing() })
	if len(gone) != 1 {
		t.Fatalf("resolved groups: %+v", gone)
	}
	if err := e.st.DropResolvedGroup(gone[0], nil); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(8 * 24 * time.Hour)
	p = e.page("public", "")
	if in, ok := p.Incident(id); !ok || in.Status != "resolved" {
		t.Errorf("the incident outlives its group: %+v %v", in, ok)
	}
	day := component(t, p, "api").History[Days-1-8]
	if day.Status != Down {
		t.Errorf("eight days on, that day is down: %+v", day)
	}
}

// Each outage is an incident of its own, a group's as any monitor's: one that fires again does not fold
// the outages before it into its own, and they stay listed while it is active.
func TestEachOutageItsOwnIncident(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	who := configdb.Actor{Name: "test", Via: "cli"}
	if _, err := e.cdb.Put(ctx, who, configdb.KindMonitor, "shop", json.RawMessage(`{"type": "group"}`), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.cdb.Put(ctx, who, configdb.KindStatus, "shop", json.RawMessage(`{"title": "Shop", "components": [
		{"name": "shop", "title": "Shop", "services": ["shop"]}]}`), ""); err != nil {
		t.Fatal(err)
	}
	outage := func(from, to time.Duration) string {
		e.now = e.now.Add(from)
		group := e.fire("ServiceDown", "critical", e.now, "shop")
		id := e.incident(group)
		e.page("shop", "") // the incident is kept
		e.now = e.now.Add(to)
		e.resolve("ServiceDown", "shop")
		e.page("shop", "")
		return id
	}
	first := outage(0, 10*time.Minute)
	second := outage(time.Hour, 5*time.Minute)
	// the third resolves and the fourth begins before anything reads the incidents
	e.now = e.now.Add(time.Hour)
	group := e.fire("ServiceDown", "critical", e.now, "shop")
	third := e.incident(group)
	e.page("shop", "")
	e.now = e.now.Add(time.Minute)
	e.resolve("ServiceDown", "shop")
	e.now = e.now.Add(time.Minute)
	e.fire("ServiceDown", "critical", e.now, "shop")
	fourth := e.incident(group)
	p := e.page("shop", "")
	var got []string
	for _, in := range p.Incidents {
		end := "active"
		if in.Resolved != nil {
			end = in.Resolved.Sub(in.Started).String()
		}
		got = append(got, in.ID+" "+end)
	}
	if want := []string{fourth + " active", third + " 2m0s", second + " 5m0s", first + " 10m0s"}; !slices.Equal(got, want) {
		t.Errorf("each outage, the active first, then the newest; one whose end was not seen ends as the next begins:\n%v\nwant\n%v", got, want)
	}
}

func TestHistory(t *testing.T) {
	e := newEnv(t)
	day := func(d int) time.Time { return dayStart(e.now, time.UTC, d) }
	e.state["api.example.com"] = func(t time.Time) byte {
		m := t.Add(-time.Minute)
		switch {
		case m.Before(day(Days - 1)):
			return minNone
		case !m.Before(day(10)) && m.Before(day(9)): // ten days ago: nothing reported
			return minNone
		case !m.Before(day(4).Add(time.Hour)) && m.Before(day(4).Add(time.Hour+3*time.Minute)):
			return minDegraded // three minutes partly down
		case !m.Before(day(3).Add(2*time.Hour)) && m.Before(day(3).Add(2*time.Hour+5*time.Minute)):
			return minDown // five minutes down
		case m.Equal(day(2).Add(3 * time.Hour)):
			return minDown // a single minute: not enough to mark the day
		}
		return minOK
	}
	if err := e.s.refresh(context.Background(), 0); err != nil { // as Run does at the start
		t.Fatal(err)
	}
	p, err := e.s.Page(context.Background(), "public", "")
	if err != nil {
		t.Fatal(err)
	}
	h := component(t, p, "api").History
	if len(h) != Days || h[Days-1].Date != "2026-11-02" || h[0].Date != "2026-08-05" {
		t.Fatalf("history: %d days, %s to %s", len(h), h[0].Date, h[len(h)-1].Date)
	}
	at := func(d int) Day { return h[Days-1-d] }
	if d := at(3); d.Status != Down || d.DownMinutes != 5 || *d.Availability != 99.65 {
		t.Errorf("five minutes down: %+v %v", d, *d.Availability)
	}
	if d := at(4); d.Status != Degraded || d.DegradedMinutes != 3 || *d.Availability != 100 {
		t.Errorf("three minutes partly down: %+v", d)
	}
	if d := at(2); d.Status != Operational || d.DownMinutes != 1 || *d.Availability != 99.93 {
		t.Errorf("one minute down: %+v %v", d, *d.Availability)
	}
	if d := at(10); d.Status != NoData || d.Availability != nil {
		t.Errorf("no data: %+v", d)
	}
	if d := at(1); d.Status != Operational || *d.Availability != 100 {
		t.Errorf("a good day: %+v", d)
	}
	if d := at(0); d.Status != Operational {
		t.Errorf("today, partly: %+v", d)
	}
	if a := component(t, p, "api").Availability; a == nil || *a >= 100 || *a < 99.99 {
		t.Errorf("availability over 90 days: %v", a)
	}

	// the past days are kept; within the cache nothing is asked again, after it only today
	calls := e.vm.count()
	if calls != Days {
		t.Errorf("90 days took %d queries, one a day for every page's services", calls)
	}
	if _, err := e.s.Page(context.Background(), "public", ""); err != nil || e.vm.count() != calls {
		t.Errorf("within the cache: %d calls", e.vm.count()-calls)
	}
	e.now = e.now.Add(refreshToday + time.Second)
	if _, err := e.s.Page(context.Background(), "public", ""); err != nil || e.vm.count() != calls+1 {
		t.Errorf("after the cache, only today is asked again: %d calls", e.vm.count()-calls)
	}
}

// TestPushAndGroupComponents: no probe reports a push monitor or a group, so their components' state and
// days are what Beacon judged of them each minute; a probed component on the same page is as before.
func TestPushAndGroupComponents(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	who := configdb.Actor{Name: "test", Via: "cli"}
	for _, m := range [][2]string{{"backup", `{"type": "push", "interval": 3600}`}, {"shop", `{"type": "group"}`}} {
		if _, err := e.cdb.Put(ctx, who, configdb.KindMonitor, m[0], json.RawMessage(m[1]), ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.cdb.Put(ctx, who, configdb.KindStatus, "jobs", json.RawMessage(`{"title": "Jobs", "components": [
		{"name": "backup", "title": "Backup", "services": ["backup"]}, {"name": "shop", "title": "Shop", "services": ["shop"]},
		{"name": "api", "title": "API", "services": ["api.example.com"]}]}`), ""); err != nil {
		t.Fatal(err)
	}
	p := e.page("jobs", "")
	if c := component(t, p, "backup"); c.Status != NoData || c.History[Days-1].Status != NoData || len(c.Recent) != RecentMinutes || c.Recent[0].Status != NoData {
		t.Errorf("before Beacon judged it: %s %+v %+v", c.Status, c.History[Days-1], c.Recent)
	}
	if c := component(t, p, "api"); c.Status != Operational {
		t.Errorf("the probed component: %s", c.Status)
	}

	// the job was up for 30 days but for two hours three days ago; the group went down three minutes ago
	day := func(d int) time.Time { return dayStart(e.now, time.UTC, d) }
	e.judged["backup"] = func(t time.Time) byte {
		m := t.Add(-time.Minute)
		switch {
		case m.Before(day(29)):
			return minNone
		case !m.Before(day(3).Add(time.Hour)) && m.Before(day(3).Add(3*time.Hour)):
			return minDown
		}
		return minOK
	}
	e.judged["shop"] = between(e.now.Add(-3*time.Minute), e.now, minDown)
	e.s.hist = newHistory()
	clear(e.s.pages)
	if err := e.s.refresh(ctx, 0); err != nil { // as Run does at the start
		t.Fatal(err)
	}
	p, err := e.s.Page(ctx, "jobs", "")
	if err != nil {
		t.Fatal(err)
	}
	backup := component(t, p, "backup")
	at := func(d int) Day { return backup.History[Days-1-d] }
	if backup.Status != Operational {
		t.Errorf("the job now: %s", backup.Status)
	}
	if d := at(3); d.Status != Down || d.DownMinutes != 120 || *d.Availability != 91.66 {
		t.Errorf("two hours down: %+v %v", d, d.Availability)
	}
	if d := at(1); d.Status != Operational || *d.Availability != 100 {
		t.Errorf("a good day: %+v", d)
	}
	if d := at(30); d.Status != NoData || d.Availability != nil {
		t.Errorf("before it was judged: %+v", d)
	}
	if c := component(t, p, "shop"); c.Status != Down || c.History[Days-1].Status != Down {
		t.Errorf("the group now: %s %+v", c.Status, c.History[Days-1])
	}
	// its last minutes one by one, the oldest first, the minute just ended left out
	if r := component(t, p, "shop").Recent; len(r) != RecentMinutes || !r[0].At.Equal(e.now.Add(-31*time.Minute)) ||
		r[len(r)-1].Status != Down || r[len(r)-2].Status != Down || r[len(r)-3].Status != Operational {
		t.Errorf("the group's last minutes: %+v", r)
	}
	if p.Status != Down || p.Summary != "Shop is down" {
		t.Errorf("overall: %s %q", p.Status, p.Summary)
	}
	if c := component(t, p, "api"); c.Status != Operational || c.History[Days-2].Status != Operational {
		t.Errorf("the probed component, still from the probes: %s %+v", c.Status, c.History[Days-2])
	}
	for _, q := range e.vm.queries {
		judgedQuery := strings.Contains(q, monitor.JudgedMetric)
		if judgedQuery != (strings.Contains(q, `"backup`) || strings.Contains(q, "shop")) || judgedQuery == strings.Contains(q, "probe_success") {
			t.Errorf("push monitors and groups only from what Beacon judged, the rest only from the probes: %s", q)
		}
	}

	// their incidents say what found them, not the probes, which check neither; a probed one still says the probes
	for _, svc := range []string{"backup", "shop", "api.example.com"} {
		e.fire("ServiceDown", "critical", e.now.Add(-2*time.Minute), svc)
	}
	e.now = e.now.Add(time.Minute)
	for _, svc := range []string{"backup", "shop", "api.example.com"} {
		e.resolve("ServiceDown", svc)
	}
	texts := map[string]string{}
	for _, in := range e.page("jobs", "").Incidents {
		var steps []string
		for _, u := range in.Updates {
			steps = append(steps, u.Text)
		}
		texts[in.Components[0]] = strings.Join(steps, " | ")
	}
	for comp, want := range map[string]string{
		"backup": "Its scheduled job reports in again. | Its scheduled job has not reported in time, or reported a failure.",
		"shop":   "Its parts work again. | At least one of its parts is failing.",
		"api":    "The probes see it working again. | The probes see it failing from at least half of their locations.",
	} {
		if texts[comp] != want {
			t.Errorf("%s's incident: %q, want %q", comp, texts[comp], want)
		}
	}
}

func TestMaintenance(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	who := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"} // a person's window covers the work
	in := bridge.MaintenanceInput{Services: []string{"api.example.com"}, StartsAt: e.now.Add(time.Hour), EndsAt: e.now.Add(3 * time.Hour),
		Title: "Database upgrade", Description: "The API answers read-only."}
	m, err := e.b.ScheduleMaintenance(ctx, who, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.am.Created) != 1 || e.am.Created[0]["service"] != "api.example.com" || len(m.Silences) != 1 {
		t.Errorf("a silence per service: %v %v", e.am.Created, m.Silences)
	}
	p := e.page("public", "")
	if len(p.Maintenance) != 1 || p.Maintenance[0].Status != "scheduled" || p.Maintenance[0].Title != "Database upgrade" ||
		!slices.Equal(p.Maintenance[0].Components, []string{"api"}) {
		t.Fatalf("shown ahead of time: %+v", p.Maintenance)
	}
	if component(t, p, "api").Status != Operational {
		t.Error("not yet in maintenance")
	}
	// during the window the component is in maintenance, even when the work breaks it
	e.now = e.now.Add(90 * time.Minute)
	e.state["api.example.com"] = between(e.now.Add(-10*time.Minute), e.now, minDown)
	p = e.page("public", "")
	if c := component(t, p, "api"); c.Status != Maintenance || c.History[Days-1].Status != Maintenance || c.History[Days-1].DownMinutes != 0 {
		t.Errorf("during maintenance: %s %+v", c.Status, c.History[Days-1])
	}
	// its last minutes: operational before the window, then maintenance, the outage within it hidden
	if r := component(t, p, "api").Recent; r[0].Status != Operational || r[len(r)-1].Status != Maintenance || slices.ContainsFunc(r, func(m Minute) bool { return m.Status == Down }) {
		t.Errorf("the last minutes around the window: %+v", r)
	}
	if p.Status != Maintenance || p.Summary != "Maintenance in progress" || p.Maintenance[0].Status != "active" {
		t.Errorf("overall: %s %q %+v", p.Status, p.Summary, p.Maintenance)
	}
	// ended early: its silences end, and the window is completed
	if _, err := e.b.EndMaintenance(ctx, m.ID, who); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(e.am.Expired, m.Silences) {
		t.Errorf("silences ended: %v", e.am.Expired)
	}
	delete(e.state, "api.example.com")
	p = e.page("public", "")
	if len(p.Maintenance) != 1 || p.Maintenance[0].Status != "completed" || !p.Maintenance[0].Ends.Equal(e.now) {
		t.Errorf("ended: %+v", p.Maintenance)
	}
	if _, err := e.b.EndMaintenance(ctx, m.ID, who); !errors.Is(err, bridge.ErrMaintenanceEnded) {
		t.Errorf("ending it twice: %v", err)
	}

	// a silence made another way whose comment begins with maintenance: is a window too
	err = e.st.PutSilence(store.SilenceRecord{ID: "s1", Matchers: []store.Matcher{{Name: "service", Value: "docker.example.com|other", IsRegex: true, IsEqual: true}},
		StartsAt: e.now.Add(-time.Minute), EndsAt: e.now.Add(time.Hour), CreatedBy: "alex", Comment: "Maintenance: moving the mirror's DNS"})
	if err != nil {
		t.Fatal(err)
	}
	p = e.page("public", "")
	if c := component(t, p, "mirrors"); c.Status != Maintenance {
		t.Errorf("a maintenance silence: %s", c.Status)
	}
	if w := p.Maintenance[0]; w.ID != "s-s1" || w.Title != "moving the mirror's DNS" || w.Status != "active" {
		t.Errorf("the silence as a window: %+v", w)
	}
	// called off before it began: not on the pages
	later, err := e.b.ScheduleMaintenance(ctx, who, bridge.MaintenanceInput{Services: []string{"ghcr.example.com"}, StartsAt: e.now.Add(24 * time.Hour),
		EndsAt: e.now.Add(25 * time.Hour), Title: "Later"})
	if err != nil {
		t.Fatal(err)
	}
	if later, err = e.b.EndMaintenance(ctx, later.ID, who); err != nil || !later.Cancelled {
		t.Errorf("called off: %+v %v", later, err)
	}
	for _, w := range e.page("public", "").Maintenance {
		if w.ID == later.ID {
			t.Error("a window called off is not shown")
		}
	}
}

// TestManualMaintenance: maintenance that lasts until someone ends it says so, rather than naming the
// day a year on when it would stop on its own; once ended, it has an end like any other.
func TestManualMaintenance(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	who := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	m, err := e.b.ScheduleMaintenance(ctx, who, bridge.MaintenanceInput{Services: []string{"api.example.com"}, Title: "Moving the database",
		Schedule: &store.MaintenanceSchedule{Strategy: store.MaintenanceManual}})
	if err != nil {
		t.Fatal(err)
	}
	p := e.page("public", "")
	if len(p.Maintenance) != 1 || p.Maintenance[0].Status != "active" || !p.Maintenance[0].UntilEnded {
		t.Fatalf("in force until ended: %+v", p.Maintenance)
	}
	e.now = e.now.Add(time.Hour)
	if _, err := e.b.EndMaintenance(ctx, m.ID, who); err != nil {
		t.Fatal(err)
	}
	p = e.page("public", "")
	if len(p.Maintenance) != 1 || p.Maintenance[0].Status != "completed" || p.Maintenance[0].UntilEnded || !p.Maintenance[0].Ends.Equal(e.now) {
		t.Errorf("ended: %+v", p.Maintenance)
	}
}

// TestAgentMaintenanceHidesNothing: a window an agent or a token schedules is announced alone: its silences
// mute nothing, so people are still paged, and the pages announce it without covering an outage
// meanwhile. A silence an agent made is no window at all.
func TestAgentMaintenanceHidesNothing(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	agent := bridge.Actor{Name: "alice / claude", Via: "mcp", Key: "agent:claude"}
	m, err := e.b.ScheduleMaintenance(ctx, agent, bridge.MaintenanceInput{Services: []string{"api.example.com"},
		EndsAt: e.now.Add(7 * 24 * time.Hour), Title: "Database upgrade"})
	if err != nil {
		t.Fatal(err)
	}
	if !m.ByAgent || len(e.am.Created) != 0 || len(e.am.Recorded) != 1 || e.am.Recorded[0]["service"] != "api.example.com" {
		t.Fatalf("an agent's window: %+v, muting %v, agents' %v", m, e.am.Created, e.am.Recorded)
	}
	// so is a window a token schedules, the console's sign-in with a token included
	for _, token := range []bridge.Actor{{Name: "maint-bot", Via: "api", Key: "token:maint-bot"}, {Name: "maint-bot", Via: "console", Key: "token:maint-bot"}} {
		w, err := e.b.ScheduleMaintenance(ctx, token, bridge.MaintenanceInput{Services: []string{"ghcr.example.com"},
			StartsAt: e.now.Add(24 * time.Hour), EndsAt: e.now.Add(25 * time.Hour), Title: "Mirror move"})
		if err != nil {
			t.Fatal(err)
		}
		if !w.ByAgent || len(e.am.Created) != 0 {
			t.Fatalf("a token's window via %s: %+v, muting %v", token.Via, w, e.am.Created)
		}
		if _, err := e.b.EndMaintenance(ctx, w.ID, token); err != nil {
			t.Fatal(err)
		}
	}
	p := e.page("public", "")
	if c := component(t, p, "api"); c.Status != Maintenance || len(p.Maintenance) != 1 || p.Maintenance[0].Status != "active" {
		t.Fatalf("announced: %s %+v", c.Status, p.Maintenance)
	}
	e.now = e.now.Add(30 * time.Minute)
	e.state["api.example.com"] = between(e.now.Add(-10*time.Minute), e.now, minDown)
	p = e.page("public", "")
	if c := component(t, p, "api"); c.Status != Down || c.History[Days-1].Status != Down || c.History[Days-1].DownMinutes == 0 {
		t.Errorf("an outage during an agent's window: %s %+v", c.Status, c.History[Days-1])
	}
	if p.Status != Down {
		t.Errorf("overall: %s %q", p.Status, p.Summary)
	}

	// an agent's silence whose comment begins with maintenance: is not a window, nor is one that mutes nothing
	for _, sil := range []store.SilenceRecord{{ID: "s1", CreatedBy: "alice / claude", Kind: "agent"}, {ID: "s2", CreatedBy: "maint-bot", RecordOnly: true}} {
		sil.Matchers = []store.Matcher{{Name: "service", Value: "docker.example.com", IsEqual: true}}
		sil.StartsAt, sil.EndsAt, sil.Comment = e.now.Add(-time.Minute), e.now.Add(time.Hour), "maintenance: mirror move"
		if err := e.st.PutSilence(sil); err != nil {
			t.Fatal(err)
		}
	}
	e.state["docker.example.com"] = between(e.now.Add(-10*time.Minute), e.now, minDown)
	p = e.page("public", "")
	if c := component(t, p, "mirrors"); c.Status != Down {
		t.Errorf("under an agent's silence: %s", c.Status)
	}
	for _, w := range p.Maintenance {
		if w.ID == "s-s1" || w.ID == "s-s2" {
			t.Errorf("an agent's or a token's silence shown as a window: %+v", w)
		}
	}

	// a person's window still covers what the work breaks
	person := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	if _, err := e.b.ScheduleMaintenance(ctx, person, bridge.MaintenanceInput{Services: []string{"api.example.com"},
		EndsAt: e.now.Add(time.Hour), Title: "Failover"}); err != nil {
		t.Fatal(err)
	}
	if len(e.am.Created) != 1 {
		t.Errorf("a person's window mutes: %v", e.am.Created)
	}
	if c := component(t, e.page("public", ""), "api"); c.Status != Maintenance {
		t.Errorf("during a person's window: %s", c.Status)
	}
}

// Changed while in force, a window keeps its start and what it covered until then; a monitor taken out alerts
// again and one added is planned work only from now on, on the page's history too.
func TestMaintenanceChangedInForce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	who := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	begin := e.now
	m, err := e.b.ScheduleMaintenance(ctx, who, bridge.MaintenanceInput{Services: []string{"api.example.com"}, EndsAt: begin.Add(time.Hour), Title: "Database upgrade"})
	if err != nil || m.Version != 1 {
		t.Fatalf("planned: %+v %v", m, err)
	}
	// both are down for the ten minutes before the change
	e.now = begin.Add(30 * time.Minute)
	for _, svc := range []string{"api.example.com", "ghcr.example.com"} {
		e.state[svc] = between(e.now.Add(-10*time.Minute), e.now, minDown)
	}
	in := bridge.MaintenanceInput{Services: []string{"ghcr.example.com"}, StartsAt: begin.Add(-time.Hour), EndsAt: begin.Add(2 * time.Hour), Title: "Mirror upgrade"}
	if _, err := e.b.UpdateMaintenance(ctx, m.ID, who, in, 7); !errors.Is(err, bridge.ErrMaintenanceChanged) {
		t.Errorf("another version: %v", err)
	}
	token := bridge.Actor{Name: "maint-bot", Via: "api", Key: "token:maint-bot"}
	if _, err := e.b.UpdateMaintenance(ctx, m.ID, token, in, 0); !errors.Is(err, bridge.ErrPersonsMaintenance) {
		t.Errorf("a token of its own changes a person's: %v", err)
	}
	was := m.Silences
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, who, in, 1); err != nil {
		t.Fatal(err)
	}
	if !m.StartsAt.Equal(begin) || !m.EndsAt.Equal(begin.Add(2*time.Hour)) || m.Version != 2 || m.UpdatedBy != "alice" || !m.Updated.Equal(e.now) || m.CreatedBy != "alice" {
		t.Errorf("it keeps its start: %+v", m)
	}
	if n := len(e.am.Created); n != 2 || e.am.Created[1]["service"] != "ghcr.example.com" || !slices.Equal(e.am.Expired, was) || len(m.Silences) != 2 {
		t.Errorf("silences made %v, ended %v, its own %v", e.am.Created, e.am.Expired, m.Silences)
	}
	if e.b.InMaintenance("api.example.com", e.now) || !e.b.InMaintenance("ghcr.example.com", e.now) {
		t.Error("the monitor taken out alerts again, the one added is quiet")
	}
	e.now = e.now.Add(5 * time.Minute)
	p := e.page("public", "")
	if len(p.Maintenance) != 1 || p.Maintenance[0].Title != "Mirror upgrade" || !p.Maintenance[0].Starts.Equal(begin) || p.Maintenance[0].Status != "active" {
		t.Errorf("one window on the page: %+v", p.Maintenance)
	}
	down := func(name string) (n int) {
		for _, x := range component(t, p, name).Recent {
			if x.Status == Down {
				n++
			}
		}
		return n
	}
	if n := down("api"); n != 0 {
		t.Errorf("what was planned work then stays so: %d minutes down", n)
	}
	if n := down("mirrors"); n != 10 {
		t.Errorf("an outage before it was added stays an outage: %d minutes down", n)
	}
	if c := component(t, p, "mirrors"); c.Status != Maintenance {
		t.Errorf("in maintenance now: %s", c.Status)
	}

	// put off: it leaves force until then, and once called off its past stays planned work
	in.StartsAt, in.EndsAt = e.now.Add(time.Hour), e.now.Add(2*time.Hour)
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, who, in, 0); err != nil || !m.StartsAt.Equal(in.StartsAt) || e.b.InMaintenance("ghcr.example.com", e.now) || len(m.Covered) != 2 {
		t.Errorf("put off: %+v %v", m, err)
	}
	if m, err = e.b.EndMaintenance(ctx, m.ID, who); err != nil || !m.Cancelled || m.Version != 4 {
		t.Errorf("called off: %+v %v", m, err)
	}
	if p = e.page("public", ""); len(p.Maintenance) != 0 || down("api") != 0 {
		t.Errorf("called off, off the page: %+v, %d minutes down", p.Maintenance, down("api"))
	}
	if _, err := e.b.UpdateMaintenance(ctx, m.ID, who, in, 0); !errors.Is(err, bridge.ErrMaintenanceEnded) {
		t.Errorf("one that ended: %v", err)
	}
	if got := e.st.AuditLog(10); len(got) < 3 || got[2].Action != "maintenance_update" || !strings.Contains(got[2].Detail, `title "Database upgrade" -> "Mirror upgrade"; monitors api.example.com -> ghcr.example.com; ends `) {
		t.Errorf("audited: %+v", got)
	}
}

// An agent changes its own maintenance; once a person changes it, it is the person's and quiets its monitors.
// Recurring maintenance keeps the day it counts from, and may run a year on from the change.
func TestMaintenanceTakenOver(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	agent, person := bridge.Actor{Name: "alice / claude", Via: "mcp", Key: "agent:claude"}, bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	in := bridge.MaintenanceInput{Services: []string{"api.example.com"}, Title: "Backups",
		Schedule: &store.MaintenanceSchedule{Strategy: store.MaintenanceInterval, IntervalDays: 3, StartTime: "00:00", Minutes: 1440}}
	m, err := e.b.ScheduleMaintenance(ctx, agent, in)
	if err != nil {
		t.Fatal(err)
	}
	began := m.StartsAt
	e.now = e.now.Add(300 * 24 * time.Hour)
	in.Title = "Nightly backups"
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, agent, in, m.Version); err != nil || !m.ByAgent || !m.StartsAt.Equal(began) || !m.EndsAt.After(e.now.Add(365*24*time.Hour)) {
		t.Fatalf("an agent changes its own: %+v %v", m, err)
	}
	if e.b.InMaintenance("api.example.com", e.now) || !m.ActiveAt(e.now) {
		t.Fatal("announced only")
	}
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, person, in, m.Version); err != nil || m.ByAgent || !m.CoversFrom.Equal(e.now) || len(m.Covered) != 2 || !m.Covered[0].ByAgent || !m.Covered[1].ByAgent {
		t.Fatalf("a person's now, from now on: %+v %v", m, err)
	}
	if !e.b.InMaintenance("api.example.com", e.now) {
		t.Error("a person's quiets its monitors")
	}
	in.EndsAt = e.now.Add(-time.Hour)
	if _, err := e.b.UpdateMaintenance(ctx, m.ID, person, in, 0); !errors.Is(err, bridge.ErrBadInput) {
		t.Errorf("an end that has passed: %v", err)
	}
}

// An agent changes a person's maintenance and never makes more quiet of it: the monitors and the time that
// the person planned and the agent leaves in it stay quiet and cover what the work breaks, and what the
// agent adds is announced only, however often agents change it.
func TestMaintenanceAnAgentChanges(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	person := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	agent := bridge.Actor{Name: "alice / claude", Via: "mcp", Key: "agent:claude"}
	const api, mirror, docker = "api.example.com", "ghcr.example.com", "docker.example.com"
	begin := e.now
	quiet := func(what string, want ...string) {
		t.Helper()
		for _, svc := range []string{api, mirror, docker} {
			if got := e.b.InMaintenance(svc, e.now); got != slices.Contains(want, svc) {
				t.Errorf("%s: %s quiet is %v", what, svc, got)
			}
		}
	}
	m, err := e.b.ScheduleMaintenance(ctx, person, bridge.MaintenanceInput{Services: []string{api, docker}, EndsAt: begin.Add(2 * time.Hour), Title: "Database upgrade"})
	if err != nil {
		t.Fatal(err)
	}
	e.now = begin.Add(30 * time.Minute)
	quiet("as planned", api, docker)
	muting := len(e.am.Created)
	in := bridge.MaintenanceInput{Services: []string{api, mirror}, EndsAt: begin.Add(3 * time.Hour), Title: "Database and mirror upgrade"}
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, agent, in, m.Version); err != nil {
		t.Fatal(err)
	}
	if q := m.Quiet; !m.ByAgent || m.UpdatedBy != "alice / claude" || m.CreatedBy != "alice" || q == nil || !slices.Equal(q.Services, []string{api}) ||
		!q.From.Equal(begin) || !q.To.Equal(begin.Add(2*time.Hour)) {
		t.Fatalf("changed by an agent: %+v, quiet %+v", m, m.Quiet)
	}
	if len(e.am.Created) != muting {
		t.Errorf("an agent's change mutes: %v", e.am.Created)
	}
	quiet("changed by an agent", api)

	// both are down from here on: planned work for the one, an outage for the other
	e.state[api], e.state[mirror] = between(e.now, begin.Add(24*time.Hour), minDown), between(e.now, begin.Add(24*time.Hour), minDown)
	e.now = begin.Add(45 * time.Minute)
	p := e.page("public", "")
	if a, g := component(t, p, "api"), component(t, p, "mirrors"); a.Status != Maintenance || g.Status != Down {
		t.Errorf("the person's %s, the agent's %s", a.Status, g.Status)
	}
	if len(p.Maintenance) != 1 || p.Maintenance[0].Title != in.Title || p.Maintenance[0].Status != "active" {
		t.Errorf("one window on the page: %+v", p.Maintenance)
	}

	// what an agent took out it cannot put back, nor by a token's hand, nor make last longer
	token := bridge.Actor{Name: "maint-bot", Via: "api", Key: "token:maint-bot"}
	in.Services, in.EndsAt = []string{api, docker, mirror}, begin.Add(4*time.Hour)
	if _, err := e.b.UpdateMaintenance(ctx, m.ID, token, in, 0); !errors.Is(err, bridge.ErrPersonsMaintenance) {
		t.Errorf("a token changes what is a person's in part: %v", err)
	}
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, agent, in, 0); err != nil || !slices.Equal(m.Quiet.Services, []string{api}) || !m.Quiet.To.Equal(begin.Add(2*time.Hour)) {
		t.Fatalf("changed again: %+v %v", m.Quiet, err)
	}
	quiet("changed again", api)
	e.now = begin.Add(2*time.Hour + 10*time.Minute)
	quiet("past the person's end")
	p = e.page("public", "")
	c := component(t, p, "api")
	if c.Status != Down || !m.ActiveAt(e.now) {
		t.Errorf("past the person's end: %s", c.Status)
	}
	down := 0
	for _, x := range c.Recent {
		if x.Status == Down {
			down++
		}
	}
	if down < 9 || down > 11 {
		t.Errorf("only what came after the person's end is an outage: %d minutes", down)
	}

	// another time altogether is none of the person's
	in.StartsAt, in.EndsAt = begin.Add(24*time.Hour), begin.Add(25*time.Hour)
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, agent, in, 0); err != nil || m.Quiet != nil || !m.ByAgent {
		t.Errorf("put off beyond the person's: %+v %v", m, err)
	}
	if got := e.st.AuditLog(1); got[0].Action != "maintenance_update" || got[0].Actor != "alice / claude" || !strings.Contains(got[0].Detail, "announced only") {
		t.Errorf("audited: %+v", got)
	}
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, person, in, 0); err != nil || m.ByAgent || m.Quiet != nil {
		t.Errorf("a person's again: %+v %v", m, err)
	}
	e.now = begin.Add(24*time.Hour + time.Minute)
	quiet("a person's again", api, docker, mirror)
}

// Recurring maintenance an agent changes keeps the person's quiet for the monitors left in it while its
// schedule is the person's, and none of it under a schedule of the agent's.
func TestMaintenanceAnAgentReschedules(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	person := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	agent := bridge.Actor{Name: "alice / claude", Via: "mcp", Key: "agent:claude"}
	in := bridge.MaintenanceInput{Services: []string{"api.example.com"}, Title: "Backups",
		Schedule: &store.MaintenanceSchedule{Strategy: store.MaintenanceInterval, IntervalDays: 1, StartTime: "00:00", Minutes: 1440}}
	m, err := e.b.ScheduleMaintenance(ctx, person, in)
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(48 * time.Hour)
	in.Services, in.Title = []string{"api.example.com", "ghcr.example.com"}, "Nightly backups"
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, agent, in, 0); err != nil || m.Quiet == nil {
		t.Fatalf("a monitor added: %+v %v", m, err)
	}
	if !e.b.InMaintenance("api.example.com", e.now) || e.b.InMaintenance("ghcr.example.com", e.now) || !m.ActiveAt(e.now) {
		t.Error("the person's monitor stays quiet, the agent's is announced")
	}
	s := *in.Schedule
	s.IntervalDays = 2
	in.Schedule = &s
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, agent, in, 0); err != nil || m.Quiet != nil || e.b.InMaintenance("api.example.com", e.now) {
		t.Errorf("a schedule of the agent's: %+v %v", m, err)
	}
	if _, err = e.b.EndMaintenance(ctx, m.ID, agent); err != nil {
		t.Errorf("ended by the agent: %v", err)
	}
}

func TestMaintenanceChecks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	who := bridge.Actor{Name: "claude-oncall", Via: "api"}
	for name, in := range map[string]bridge.MaintenanceInput{
		"no title":       {Services: []string{"a"}, EndsAt: e.now.Add(time.Hour)},
		"no services":    {Title: "x", EndsAt: e.now.Add(time.Hour)},
		"unsafe service": {Title: "x", Services: []string{`a"} or vector(1) #`}, EndsAt: e.now.Add(time.Hour)},
		"no end":         {Title: "x", Services: []string{"a"}},
		"ended":          {Title: "x", Services: []string{"a"}, StartsAt: e.now.Add(-2 * time.Hour), EndsAt: e.now.Add(-time.Hour)},
		"too long":       {Title: "x", Services: []string{"a"}, EndsAt: e.now.Add(8 * 24 * time.Hour)},
		"too far ahead":  {Title: "x", Services: []string{"a"}, StartsAt: e.now.Add(100 * 24 * time.Hour), EndsAt: e.now.Add(101 * 24 * time.Hour)},
	} {
		if _, err := e.b.ScheduleMaintenance(ctx, who, in); !errors.Is(err, bridge.ErrBadInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a start in the past is now: a window cannot cover what already happened
	m, err := e.b.ScheduleMaintenance(ctx, who, bridge.MaintenanceInput{Title: "x", Services: []string{"a", "a", "b"}, StartsAt: e.now.Add(-time.Hour), EndsAt: e.now.Add(time.Hour)})
	if err != nil || !m.StartsAt.Equal(e.now) || !slices.Equal(m.Services, []string{"a", "b"}) {
		t.Errorf("from the past: %+v %v", m, err)
	}
	if _, err := e.b.EndMaintenance(ctx, "m-nope", who); !errors.Is(err, bridge.ErrNoMaintenance) {
		t.Errorf("unknown: %v", err)
	}
	if got := e.st.AuditLog(10); len(got) == 0 || got[0].Action != "maintenance" || got[0].Actor != "claude-oncall" {
		t.Errorf("audited: %+v", got)
	}
}

// Run keeps the history while pages are computed beside it (for the race detector).
func TestRunBesidePages(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.s.Run(ctx); close(done) }()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 5 {
				if _, err := e.s.Page(context.Background(), "public", "zh"); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	cancel()
	<-done
}

// TestRecurringMaintenanceInHistory: each time recurring maintenance was in force is in the history as a
// single window is, by the schedule and the monitors it had then, and stays there once it has ended.
func TestRecurringMaintenanceInHistory(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	who := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	planned := e.now // 2 November, 10:00
	daily := func(at string) bridge.MaintenanceInput {
		return bridge.MaintenanceInput{Services: []string{"api.example.com"}, Title: "Backup at " + at,
			Schedule: &store.MaintenanceSchedule{Strategy: store.MaintenanceInterval, IntervalDays: 1, StartTime: at, Minutes: 30}}
	}
	// the service is down for ten minutes at 02:00 and for seven at 05:00, every day
	down := func(ts time.Time) byte {
		if h, m := ts.Hour(), ts.Minute(); h == 2 && m > 0 && m <= 10 || h == 5 && m > 0 && m <= 7 {
			return minDown
		}
		return minOK
	}
	e.state["api.example.com"], e.state["ghcr.example.com"] = down, down
	history := func(name string) map[string]Day {
		out := map[string]Day{}
		if err := e.s.refresh(ctx, 0); err != nil { // as Run does at the start
			t.Fatal(err)
		}
		e.s.mu.Lock()
		clear(e.s.pages)
		e.s.mu.Unlock()
		p, err := e.s.Page(ctx, "public", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range component(t, p, name).History {
			out[d.Date] = d
		}
		return out
	}
	want := func(name string, minutes map[string]int) {
		t.Helper()
		h := history(name)
		for date, n := range minutes {
			if d := h[date]; d.DownMinutes != n || d.Maintenance != (n != 17) {
				t.Errorf("%s on %s: %d minutes down, maintenance %v; want %d", name, date, d.DownMinutes, d.Maintenance, n)
			}
		}
	}
	m, err := e.b.ScheduleMaintenance(ctx, who, daily("02:00"))
	if err != nil {
		t.Fatal(err)
	}
	e.now = planned.Add(10 * 24 * time.Hour) // 12 November
	want("api", map[string]int{"2026-11-02": 17, "2026-11-03": 7, "2026-11-12": 7})

	// at 05:00 from now on: the days before keep what they had
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, who, daily("05:00"), m.Version); err != nil || len(m.Covered) != 1 {
		t.Fatalf("changed: %+v %v", m, err)
	}
	e.now = e.now.Add(3 * 24 * time.Hour) // 15 November
	want("api", map[string]int{"2026-11-02": 17, "2026-11-03": 7, "2026-11-12": 7, "2026-11-13": 10, "2026-11-15": 10})

	// another monitor in its place, in the middle of an occurrence
	e.now = time.Date(2026, 11, 16, 5, 4, 0, 0, time.UTC)
	in := daily("05:00")
	in.Services = []string{"ghcr.example.com"}
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, who, in, m.Version); err != nil || len(m.Covered) != 3 {
		t.Fatalf("another monitor: %+v %v", m, err)
	}
	e.now = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	want("api", map[string]int{"2026-11-15": 10, "2026-11-17": 17})
	if d := history("api")["2026-11-16"]; !d.Maintenance || d.DownMinutes <= 10 || d.DownMinutes >= 17 {
		t.Errorf("covered until it was taken out: %+v", d)
	}
	want("mirrors", map[string]int{"2026-11-15": 17, "2026-11-17": 10, "2026-11-18": 10})

	// the next one, the first listed, is the same entry of the feed as once it has ended
	if w := e.page("public", "").Maintenance[0]; w.ID != m.ID || w.Status != "scheduled" || w.FeedID() != m.ID+"-20261119T0500Z" {
		t.Errorf("the next one: %+v, %s in the feed", w, w.FeedID())
	}

	// a new name alone changes nothing of the past, and an end leaves it as it was
	in.Title = "Mirror backup"
	if m, err = e.b.UpdateMaintenance(ctx, m.ID, who, in, m.Version); err != nil || len(m.Covered) != 3 {
		t.Fatalf("renamed: %+v %v", m, err)
	}
	if m, err = e.b.EndMaintenance(ctx, m.ID, who); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(2 * 24 * time.Hour) // 20 November
	want("mirrors", map[string]int{"2026-11-15": 17, "2026-11-17": 10, "2026-11-18": 10, "2026-11-19": 17})
	want("api", map[string]int{"2026-11-03": 7, "2026-11-12": 7, "2026-11-13": 10})

	// the page lists the latest of them, each once
	p, ids := e.page("public", ""), map[string]bool{}
	for _, w := range p.Maintenance {
		if ids[w.ID] || w.FeedID() != w.ID || w.Status != "completed" || !strings.HasPrefix(w.ID, m.ID+"-2026") {
			t.Errorf("listed: %+v", w)
		}
		ids[w.ID] = true
	}
	if w := p.Maintenance; len(w) != maxPastTimes || w[0].Title != "Mirror backup" || !w[0].Starts.Equal(time.Date(2026, 11, 18, 5, 0, 0, 0, time.UTC)) ||
		w[0].Ends.Sub(w[0].Starts) != 30*time.Minute || w[len(w)-1].Title != "Backup at 02:00" {
		t.Errorf("%d listed: %+v", len(w), w)
	}
	e.now = planned.Add(80 * 24 * time.Hour)
	if w := e.page("public", "").Maintenance; len(w) != 0 {
		t.Errorf("after 30 days: %+v", w)
	}
	want("api", map[string]int{"2026-11-03": 7})
}
