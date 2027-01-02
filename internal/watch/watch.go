// Package watch judges what Beacon knows without any monitor: a probe location that has stopped
// reporting (ProbeLocationDown), a resource of the catalogue about to expire (ResourceExpiring), and what its
// own accounts and records show (records.go).
//
// Up to v0.3.0-rc.66 Beacon shipped rules for vmalert that judged the first two, and an installation may
// still run its copy of them beside this. So the alerts here are theirs: the same names, labels,
// severities, thresholds and waits, which keeps groups, silences, notification rules and history as they
// were. An alert that both raise is one alert, which fires while either says so (Adopt, and
// router.Postable.Own): nothing is told twice, a rule somebody changed still counts, and a rule engine may
// come or go at any time without either having to know of the other.
//
// How long a location has been silent counts only the time Beacon was there to hear it. What it last
// heard, and when it last listened, is kept in the database, so that a restart, or the standby that takes
// over, goes on counting where the count stood.
package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// The alerts, by name.
const (
	AlertLocation = "ProbeLocationDown"
	AlertResource = "ResourceExpiring"
)

const (
	silence  = 10 * time.Minute // a location that sends nothing for this long is silent
	waitDown = 5 * time.Minute  // and down once it has been silent for this long more

	warnBefore     = 30 * 24 * time.Hour
	criticalBefore = 7 * 24 * time.Hour

	alertLife = 3 * time.Minute // a firing alert not posted again within this resolves

	// settling is how long after Beacon begins to listen no location is called down that was not already:
	// every probe pushes once a minute, and first has to notice that Beacon is back.
	settling = 2 * time.Minute
	// away is a gap between two looks at the clock that is no slow tick: the machine slept, or the process
	// was stopped, and heard nobody meanwhile.
	away = time.Minute

	lately = 3 * time.Minute // a location heard within this reports (Reporting)

	saveEvery = time.Minute
)

// Store keeps the state; *store.Store has it.
type Store interface {
	WatchState() ([]byte, error)
	PutWatchState([]byte) error
	Groups() []store.Group

	Accounts() []store.Account
	Agents(owner string) []store.Agent
	Recorded() (store.Place, error)
	SignInsWhere(f events.Filter) ([]store.SignIn, error)
	AuditWhere(f events.Filter) ([]store.AuditEntry, error)
}

// Deps are what the watch needs. Post takes the alerts (the router's Ingest as the rule engine). Store,
// Now and Log may be nil.
type Deps struct {
	Catalog func() *catalog.Catalog
	Post    func(sender string, alerts []router.Postable) error
	Store   Store
	Now     func() time.Time
	Log     *slog.Logger
	// Off are the alerts of records.go that the settings switch off (config.OwnAlerts); nil: none.
	Off func() []string
	// Machines are the machines whose collectors are judged (machines.go); nil: none.
	Machines func() []Collected
}

// location is what is known of a probe location: when it was first expected, and when it last reported.
type location struct {
	Since time.Time `json:"since"`
	Heard time.Time `json:"heard,omitzero"`
}

// silentFrom is when the location counts as silent if nothing more is heard of it.
func (l *location) silentFrom() time.Time {
	if l.Heard.IsZero() {
		return l.Since // it never reported, so there is nothing to look back on
	}
	return l.Heard.Add(silence)
}

// raised is an alert that fires.
type raised struct {
	Labels map[string]string `json:"labels"`
	Starts time.Time         `json:"starts"`
}

type state struct {
	At        time.Time            `json:"at"` // when Beacon last listened
	Locations map[string]*location `json:"locations"`
	Machines  map[string]*machine  `json:"machines,omitempty"` // by name (machines.go)
	Alerts    map[string]*raised   `json:"alerts"`             // by key
	Records   recordState          `json:"records"`
}

// Watch judges the probe locations and the resources.
type Watch struct {
	d     Deps
	mu    sync.Mutex
	s     state
	from  time.Time // when it began to listen
	saved time.Time

	counted counts // for look alone, which runs on Tick's goroutine
}

// New makes a watch; Run reads its state.
func New(d Deps) *Watch {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	return &Watch{d: d, s: state{Locations: map[string]*location{}, Alerts: map[string]*raised{}}}
}

// now is the wall clock's time: the monotonic clock stands still while the machine sleeps, and what a
// location sends is dated by the wall clock.
func (w *Watch) now() time.Time { return w.d.Now().Round(0) }

// Heard takes that a probe location reported something it measured at a time (gateway.Deps.Heard).
func (w *Watch) Heard(id string, at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	l := w.s.Locations[id]
	if l == nil {
		l = &location{Since: w.now()}
		w.s.Locations[id] = l
	}
	if at.After(l.Heard) {
		l.Heard = at.Round(0)
	}
}

// Reporting reports whether a probe location is being heard: each pushes once a minute, and may miss one.
func (w *Watch) Reporting(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	l := w.s.Locations[id]
	return l != nil && w.now().Sub(l.Heard) <= lately
}

// Run judges every tick, posts the alerts and keeps the state, until ctx ends. The leading instance runs it.
func (w *Watch) Run(ctx context.Context, tick time.Duration) {
	w.load()
	t := time.NewTicker(tick)
	defer t.Stop()
	defer w.save()
	for {
		w.Tick()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// load takes up the count where it stood when Beacon last listened. Without a state of its own (the first
// start of a Beacon that judges these itself) the alerts that were firing go on: the rule engine raised
// them, and may be gone.
func (w *Watch) load() {
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	heard := w.s.Locations // since the gateway opened, before this
	machines := w.s.Machines
	w.counted = counts{}
	w.s, w.from, w.saved = state{At: now, Locations: map[string]*location{}, Alerts: map[string]*raised{}}, now, now
	if w.d.Store != nil {
		raw, err := w.d.Store.WatchState()
		var s state
		switch {
		case err != nil:
			w.d.Log.Error("what the probe locations last sent could not be read; the count of their silence begins again", "err", err)
		case len(raw) == 0:
			w.adoptFiring(w.d.Store.Groups())
		default:
			if err := json.Unmarshal(raw, &s); err != nil {
				w.d.Log.Error("what the probe locations last sent could not be read; the count of their silence begins again", "err", err)
				break
			}
			if s.Locations != nil {
				w.s.Locations = s.Locations
			}
			if s.Alerts != nil {
				w.s.Alerts = s.Alerts
			}
			w.s.Records = s.Records
			if s.Machines != nil {
				w.s.Machines = s.Machines
			}
			w.absent(now.Sub(s.At))
		}
	}
	for id, l := range heard {
		if had := w.s.Locations[id]; had == nil || l.Heard.After(had.Heard) {
			if had != nil {
				l.Since = had.Since
			}
			w.s.Locations[id] = l
		}
	}
	for name, m := range machines {
		had := w.s.Machines[name]
		if had == nil {
			if w.s.Machines == nil {
				w.s.Machines = map[string]*machine{}
			}
			w.s.Machines[name] = m
			continue
		}
		if m.Seen.After(had.Seen) {
			had.Seen = m.Seen
		}
		if m.Heard.After(had.Heard) {
			had.Heard = m.Heard
		}
	}
}

// absent takes the time Beacon heard nobody out of every location's silence; w.mu is held. A location that
// is down already stays down until it reports.
func (w *Watch) absent(gap time.Duration) {
	if gap <= 0 {
		return
	}
	w.absentMachines(gap)
	for id, l := range w.s.Locations {
		if w.s.Alerts[key(AlertLocation, id, "")] != nil {
			continue
		}
		l.Since = l.Since.Add(gap)
		if !l.Heard.IsZero() {
			l.Heard = l.Heard.Add(gap)
		}
	}
}

// adoptFiring takes the rule engine's alerts that fire in groups as its own; w.mu is held.
func (w *Watch) adoptFiring(groups []store.Group) {
	for _, g := range groups {
		for _, a := range g.Alerts {
			if a.Status != "firing" || !g.Firing() || a.Labels[router.SenderLabel] != "" {
				continue
			}
			own, k := w.own(a.Labels)
			if own == nil {
				continue
			}
			w.s.Alerts[k] = &raised{Labels: own, Starts: a.StartsAt}
			if own["alertname"] == AlertLocation {
				w.s.Locations[own["location"]] = &location{Since: a.StartsAt.Add(-waitDown)}
			}
		}
	}
}

func (w *Watch) save() {
	if w.d.Store == nil {
		return
	}
	w.mu.Lock()
	raw, err := json.Marshal(w.s)
	w.mu.Unlock()
	if err == nil {
		err = w.d.Store.PutWatchState(raw)
	}
	if err != nil {
		w.d.Log.Warn("what the probe locations last sent could not be stored", "err", err)
	}
}

// key names an alert: a location's, or a resource's of one severity.
func key(alert, of, severity string) string { return alert + "\x00" + of + "\x00" + severity }

func locationLabels(l catalog.Location) map[string]string {
	out := map[string]string{"alertname": AlertLocation, "severity": "warning", "location": l.ID, "region": l.Region, "network": l.Network,
		"service": "probe-" + l.ID, "failure_domain": "probe-" + l.ID}
	maps.DeleteFunc(out, func(_, v string) bool { return v == "" }) // a label without a value is none
	return out
}

func resourceLabels(r catalog.Resource, severity string) map[string]string {
	return map[string]string{"alertname": AlertResource, "severity": severity, "resource": r.Name, "kind": r.Kind,
		"service": r.Name, "failure_domain": r.Name}
}

// about is the key of the alert here that the labels of another's are about: the same location, or resource of
// its kind, at the same severity. Empty when nothing here has such an alert.
func about(labels map[string]string) string {
	switch severity := labels["severity"]; {
	case labels["alertname"] == AlertLocation && severity == "warning":
		return key(AlertLocation, labels["location"], "")
	case labels["alertname"] == AlertResource && (severity == "warning" || severity == "critical"):
		return key(AlertResource, labels["resource"]+"\x00"+labels["kind"], severity)
	}
	return ""
}

// own is the alert here that the labels of another's are about, with its key. nil when it is about none:
// another severity, or something the catalogue does not have, is an alert of its own.
func (w *Watch) own(labels map[string]string) (map[string]string, string) {
	k := about(labels)
	switch {
	case k == "":
	case labels["alertname"] == AlertLocation:
		if l, ok := w.d.Catalog().Location(labels["location"]); ok {
			return locationLabels(l), k
		}
	default:
		for _, r := range w.d.Catalog().Resources {
			if r.Name == labels["resource"] && r.Kind == labels["kind"] {
				return resourceLabels(r, labels["severity"]), k
			}
		}
	}
	return nil, ""
}

// lost is own for a location or a resource that was taken out of the catalogue while its alert fired, for as
// long as that alert does. The rule engine finds the metric for some minutes more and says so: with the labels
// it writes itself that would be another alert, of which people are told anew.
func (w *Watch) lost(labels map[string]string) map[string]string {
	k := about(labels)
	if k == "" || w.d.Store == nil {
		return nil
	}
	for _, g := range w.d.Store.Groups() {
		for _, a := range g.Alerts {
			if g.Firing() && a.Status == "firing" && about(a.Labels) == k && asHere(a.Labels) {
				return a.Labels
			}
		}
	}
	return nil
}

// asHere reports whether an alert's labels are those it has here, with none that another added.
func asHere(labels map[string]string) bool {
	if labels["alertname"] == AlertLocation {
		return maps.Equal(labels, locationLabels(catalog.Location{ID: labels["location"], Region: labels["region"], Network: labels["network"]}))
	}
	return maps.Equal(labels, resourceLabels(catalog.Resource{Name: labels["resource"], Kind: labels["kind"]}, labels["severity"]))
}

// Adopt gives the rule engine's alerts about what is judged here, or was until the catalogue lost it, the
// labels they have here, whatever a vmalert set up another way adds to them (its rule group, an external
// label), so that the router knows them for the same.
func (w *Watch) Adopt(alerts []router.Postable) {
	for i := range alerts {
		own, _ := w.own(alerts[i].Labels)
		if own == nil {
			own = w.lost(alerts[i].Labels)
		}
		if own != nil {
			alerts[i].Labels = own
		}
	}
}

// AdoptGroups is Adopt for the groups that fired before a restart: an alert the rule engine raised with a
// label of its own goes on as the alert it is here, rather than being joined by it as another one.
func (w *Watch) AdoptGroups(groups []store.Group) []store.Group {
	out := slices.Clone(groups)
	for i := range out {
		out[i].Alerts = slices.Clone(out[i].Alerts)
		for j, a := range out[i].Alerts {
			if a.Labels[router.SenderLabel] != "" {
				continue
			}
			if own, _ := w.own(a.Labels); own != nil {
				out[i].Alerts[j].Labels = own
			}
		}
	}
	return out
}

// Tick judges every location, every resource and the records now, and posts the alerts that fire and those that end.
func (w *Watch) Tick() {
	now, cat := w.now(), w.d.Catalog()
	var records looked
	if w.d.Store != nil {
		records = w.look(now)
	}
	w.mu.Lock()
	if gap := now.Sub(w.s.At); gap > away {
		w.absent(gap)
		w.from = now
	}
	w.s.At = now
	want := map[string]router.Postable{}
	expected := map[string]bool{}
	for _, l := range cat.Locations {
		if !cat.Expected(l, now) {
			continue
		}
		expected[l.ID] = true
		at := w.s.Locations[l.ID]
		if at == nil {
			at = &location{Since: now}
			w.s.Locations[l.ID] = at
		}
		k := key(AlertLocation, l.ID, "")
		silent := !now.Before(at.silentFrom())
		down := w.s.Alerts[k] != nil || !now.Before(at.silentFrom().Add(waitDown)) && now.Sub(w.from) >= settling
		if silent && down {
			want[k] = w.locationDown(l)
		}
	}
	for id := range w.s.Locations {
		if !expected[id] {
			delete(w.s.Locations, id)
		}
	}
	for _, r := range cat.Resources {
		left := r.ExpiresAt().Sub(now)
		if left >= warnBefore {
			continue
		}
		severity := "warning"
		if left < criticalBefore {
			severity = "critical"
		}
		want[key(AlertResource, r.Name+"\x00"+r.Kind, severity)] = w.resourceExpiring(r, severity)
	}
	w.judgeMachines(now, want)
	if w.d.Store != nil {
		w.judgeRecords(records, now, want)
	}
	out := w.settle(want, now)
	due := now.Sub(w.saved) >= saveEvery
	if due {
		w.saved = now
	}
	w.mu.Unlock()
	if len(out) > 0 && w.d.Post != nil {
		if err := w.d.Post("", out); err != nil {
			w.d.Log.Error("Beacon's own alerts could not be posted", "err", err)
		}
	}
	if due || w.changed(out, now) {
		w.save()
	}
}

// changed reports whether out begins or ends an alert, which is worth keeping at once.
func (w *Watch) changed(out []router.Postable, now time.Time) bool {
	for _, a := range out {
		if a.StartsAt.Equal(now) || a.EndsAt.Equal(now) {
			return true
		}
	}
	return false
}

// settle makes want the alerts that fire, and says what to post: those, and the end of those that fired
// before and do not any more, or whose labels the catalogue changed; w.mu is held.
func (w *Watch) settle(want map[string]router.Postable, now time.Time) []router.Postable {
	var out []router.Postable
	for k, was := range w.s.Alerts {
		if a, fires := want[k]; !fires || !maps.Equal(a.Labels, was.Labels) {
			out = append(out, router.Postable{Labels: was.Labels, StartsAt: was.Starts, EndsAt: now, Own: true})
			if !fires {
				delete(w.s.Alerts, k)
			}
		}
	}
	for k, a := range want {
		was := w.s.Alerts[k]
		if was == nil {
			was = &raised{Starts: now}
			w.s.Alerts[k] = was
		}
		was.Labels = a.Labels
		a.StartsAt, a.EndsAt, a.Own = was.Starts, now.Add(alertLife), true
		out = append(out, a)
	}
	return out
}

// Beacon's own titles for these alerts (internal/bridge/own_alerts.go) go by the summaries as they are
// written here, and nothing in the words changes while an alert fires.

func (w *Watch) locationDown(l catalog.Location) router.Postable {
	where := l.ID
	if l.Network != "" {
		where += " (" + l.Network + ")"
	}
	return router.Postable{Labels: locationLabels(l), Annotations: map[string]string{
		"summary": "Probe location " + l.ID + " stopped reporting",
		"description": fmt.Sprintf("No probe results from %s for more than 10 minutes. The machine, its beacon-probe or its path to the "+
			"gateway is down; the agent queues results on disk and fills the gap when it is back.", where),
	}}
}

func (w *Watch) resourceExpiring(r catalog.Resource, severity string) router.Postable {
	when := "expires within 30 days"
	if severity == "critical" {
		when = "expires within 7 days, or has expired"
	}
	return router.Postable{Labels: resourceLabels(r, severity), Annotations: map[string]string{
		"summary": fmt.Sprintf("%s %s %s", r.Kind, r.Name, when),
		"description": fmt.Sprintf("Renew %[1]s and put its new date in the catalogue (on this alert's page, or with PUT "+
			"/api/v1/config/resources/%[1]s), or remove it from there. This alert then ends.", r.Name),
	}}
}
