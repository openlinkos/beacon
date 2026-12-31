package monitor

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/router"
)

type memStore struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memStore) MonitorStates() (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.m), nil
}

func (s *memStore) PutMonitorStates(in map[string][]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string][]byte{}
	}
	for k, v := range in {
		if v == nil {
			delete(s.m, k)
		} else {
			s.m[k] = v
		}
	}
	return nil
}

type harness struct {
	t        *testing.T
	now      time.Time
	monitors []Monitor
	locs     map[string]string
	silent   map[string]bool // locations that do not report; nil: which do is not known
	maint    map[string]bool
	posted   []router.Postable
	store    *memStore
	e        *Evaluator
}

func newHarness(t *testing.T, ms ...Monitor) *harness {
	h := &harness{t: t, now: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), locs: map[string]string{"us": "overseas", "de": "overseas", "sg": "overseas", "cn": "mainland"},
		maint: map[string]bool{}, store: &memStore{}}
	for i := range ms {
		ms[i].Normalize()
	}
	h.monitors = ms
	h.e = h.evaluator()
	return h
}

func (h *harness) evaluator() *Evaluator {
	return New(Deps{
		Monitors:    func() []Monitor { return h.monitors },
		Locations:   func() map[string]string { return h.locs },
		Reporting:   func(id string) bool { return h.silent != nil && !h.silent[id] },
		Maintenance: func(id string, _ time.Time) bool { return h.maint[id] },
		Post: func(sender string, a []router.Postable) error {
			if sender != "" {
				h.t.Errorf("posted as %q, not as the rule engine", sender)
			}
			for _, x := range a {
				if x.Annotations["runbook"] != "" {
					h.t.Errorf("%s names a runbook: %v", x.Labels["alertname"], x.Annotations)
				}
			}
			h.posted = append(h.posted, a...)
			return nil
		},
		Store: h.store,
		Now:   func() time.Time { return h.now },
	})
}

// check sends one result from each location given (true: passes) and ticks.
func (h *harness) check(id string, results map[string]bool) {
	h.t.Helper()
	h.now = h.now.Add(time.Minute)
	var rs []Result
	for loc, ok := range results {
		r := Result{Monitor: id, Location: loc, At: h.now, OK: ok, Latency: 120 * time.Millisecond}
		if !ok {
			r.Reason = "timeout"
		}
		rs = append(rs, r)
	}
	h.e.Observe(rs)
	h.posted = nil
	h.e.Tick()
}

func (h *harness) status(id string) string {
	h.t.Helper()
	for _, m := range h.monitors {
		if m.ID == id {
			return h.e.Summary(m, 0).Status
		}
	}
	h.t.Fatalf("no monitor %s", id)
	return ""
}

// firing is the alert named name that the last tick posted as firing, if any.
func (h *harness) firing(name string) (router.Postable, bool) {
	for _, a := range h.posted {
		if a.Labels["alertname"] == name && a.EndsAt.After(h.now) {
			return a, true
		}
	}
	return router.Postable{}, false
}

func (h *harness) resolved(name string) bool {
	for _, a := range h.posted {
		if a.Labels["alertname"] == name && !a.EndsAt.After(h.now) {
			return true
		}
	}
	return false
}

func web(retries int) Monitor {
	return Monitor{ID: "web", Name: "Website", Type: TypeHTTP, Target: "https://example.com/", Retries: retries, Severity: "critical",
		FailureDomain: "origin-1", Labels: map[string]string{"page": "public"}}
}

// A game server's players come with its check, for the heartbeat bar to show.
func TestGamePlayersInBeats(t *testing.T) {
	h := newHarness(t, Monitor{ID: "mc", Type: TypeGame, Target: "mc.example.com", Game: &Game{Protocol: "minecraft"}, Severity: "warning"})
	h.now = h.now.Add(time.Minute)
	h.e.Observe([]Result{{Monitor: "mc", Location: "us", At: h.now, OK: true, Players: &Players{Online: 3, Max: 20}}})
	if b := h.e.Heartbeats("mc", "", 1); len(b) != 1 || b[0].Players == nil || *b[0].Players != (Players{Online: 3, Max: 20}) {
		t.Errorf("beats: %+v", b)
	}
}

// A tailscale ping's path comes with its check: direct, or relayed through DERP.
func TestTailscalePathInBeats(t *testing.T) {
	h := newHarness(t, Monitor{ID: "nas", Type: TypeTailscale, Target: "nas", Locations: []string{"us"}, Severity: "warning"})
	h.now = h.now.Add(time.Minute)
	h.e.Observe([]Result{{Monitor: "nas", Location: "us", At: h.now, OK: true, Latency: 31 * time.Millisecond, Path: PathRelayed}})
	if b := h.e.Heartbeats("nas", "", 1); len(b) != 1 || b[0].Path != PathRelayed || b[0].LatencyMS == nil || *b[0].LatencyMS != 31 {
		t.Errorf("beats: %+v", b)
	}
}

func TestDownAfterRetriesUpOnFirstSuccess(t *testing.T) {
	h := newHarness(t, web(1))
	h.check("web", map[string]bool{"us": true})
	if s := h.status("web"); s != StatusUp {
		t.Fatalf("first: %s", s)
	}
	h.check("web", map[string]bool{"us": false})
	if s := h.status("web"); s != StatusPending {
		t.Fatalf("a failure within the retries is pending: %s", s)
	}
	if _, ok := h.firing(AlertDown); ok {
		t.Fatal("no alert while retrying")
	}
	h.check("web", map[string]bool{"us": false})
	if s := h.status("web"); s != StatusDown {
		t.Fatalf("past the retries: %s", s)
	}
	a, ok := h.firing(AlertDown)
	if !ok || a.Labels["service"] != "web" || a.Labels["monitor"] != "web" || a.Labels["severity"] != "critical" ||
		a.Labels["failure_domain"] != "origin-1" || a.Labels["page"] != "public" || a.Labels["module"] != "" ||
		!strings.Contains(a.Annotations["description"], "from us: Timed out.") || a.Annotations["reason"] != "timeout" {
		t.Fatalf("ServiceDown: %+v", a)
	}
	down := a.StartsAt
	h.posted = nil
	h.now = h.now.Add(10 * time.Second)
	h.e.Tick()
	if again, ok := h.firing(AlertDown); !ok || !again.StartsAt.Equal(down) {
		t.Fatal("a firing alert is posted again every tick, with the same start")
	}
	h.check("web", map[string]bool{"us": true})
	if s := h.status("web"); s != StatusUp || !h.resolved(AlertDown) {
		t.Fatalf("up on the first success, the alert resolved: %s %+v", s, h.posted)
	}
	evs := h.e.Events("web", 10)
	if len(evs) != 3 || evs[0].Status != StatusUp || evs[0].Previous != StatusDown || evs[0].DurationSeconds != 70 || evs[2].Previous != StatusUnknown ||
		evs[1].Status != StatusDown || evs[1].Reason != "timeout" || strings.Join(evs[1].Locations, ",") != "us" {
		t.Fatalf("events: %+v", evs)
	}
	beats := h.e.Heartbeats("web", "", 10)
	if len(beats) != 4 || beats[0].Status != StatusUp || beats[1].Status != StatusDown || beats[2].Status != StatusPending || beats[1].OK {
		t.Fatalf("beats, newest first: %+v", beats)
	}
	// a batch sent again changes nothing
	h.e.Observe([]Result{{Monitor: "web", Location: "us", At: h.now.Add(-time.Minute), OK: false}})
	if s := h.status("web"); s != StatusUp || len(h.e.Heartbeats("web", "", 10)) != 4 {
		t.Fatal("an old result is not judged again")
	}
	st := h.e.Stats(h.monitors[0])
	if st.Uptime24h == nil || *st.Uptime24h != 0.75 || st.Checks24h != 4 || st.DownChecks24h != 1 || st.AvgLatency24hMS == nil {
		t.Errorf("stats: %+v", st)
	}
}

func TestQuorumOfLocations(t *testing.T) {
	h := newHarness(t, web(0))
	h.check("web", map[string]bool{"us": true, "de": true, "sg": true, "cn": true})
	h.check("web", map[string]bool{"us": false, "de": true, "sg": true, "cn": true})
	if s := h.status("web"); s != StatusDegraded {
		t.Fatalf("one location of four: %s", s)
	}
	if _, ok := h.firing(AlertDown); ok {
		t.Fatal("one location's failure pages nobody")
	}
	h.check("web", map[string]bool{"us": false, "de": false, "sg": true, "cn": true})
	if s := h.status("web"); s != StatusDown {
		t.Fatalf("two of four: %s", s)
	}
	// two locations failing for five minutes, but fewer than half: degraded, a warning
	h.check("web", map[string]bool{"us": true, "de": true, "sg": true, "cn": true})
	h.locs["jp"], h.locs["kr"] = "overseas", "overseas"
	for range 6 {
		h.check("web", map[string]bool{"us": false, "de": false, "sg": true, "cn": true, "jp": true, "kr": true})
	}
	if s := h.status("web"); s != StatusDegraded {
		t.Fatalf("two of six: %s", s)
	}
	if a, ok := h.firing(AlertDegraded); !ok || a.Labels["severity"] != "warning" || a.Labels["service"] != "web" {
		t.Fatalf("ServiceDegraded after five minutes: %+v", h.posted)
	}
	// every mainland location fails while the overseas ones pass
	for range 6 {
		h.check("web", map[string]bool{"us": true, "de": true, "sg": true, "cn": false, "jp": true, "kr": true})
	}
	if _, ok := h.firing(AlertMainland); !ok {
		t.Fatalf("MainlandPathDegraded: %+v", h.posted)
	}
	// a location that stops reporting stops counting
	h.check("web", map[string]bool{"us": true})
	for range 60 { // Beacon listens all the while
		h.now = h.now.Add(10 * time.Second)
		h.e.Tick()
	}
	h.check("web", map[string]bool{"us": false})
	if s := h.status("web"); s != StatusDown {
		t.Fatalf("the one location still reporting decides: %s", s)
	}
	locs := h.e.Locations(h.monitors[0])
	if len(locs) != 6 || locs[0].Location != "cn" || locs[0].Status != StatusStale {
		t.Errorf("locations: %+v", locs)
	}
}

// After Beacon was away for longer than a location's last result counts (it was upgraded, its machine slept),
// the location that happens to report first does not decide for all. What is guaranteed:
//
//   - A monitor keeps the state it had, and its alert, until every location that reported before has been
//     heard again, unless those failing are enough to call it down whatever the others say. So one location
//     that fails while the others pass raises no alarm, and one that passes ends no outage.
//   - That lasts at most one interval and as long as one check may take, counted from when Beacon listens
//     again. A real outage waits no longer, even for a location that is gone for good. It waits for nobody
//     when the monitor is checked from one location, and only for half of them when there are more.
func TestTheFirstToReportAfterBeaconWasAwayDoesNotDecide(t *testing.T) {
	const absence = 10 * time.Minute
	restarted := func(h *harness) { h.e.Flush(); h.now = h.now.Add(absence); h.e = h.evaluator() }
	slept := func(h *harness) { h.now = h.now.Add(absence) }
	for how, away := range map[string]func(*harness){"restarted": restarted, "slept": slept} {
		// back brings Beacon back to a monitor that had this state from these locations, and returns what
		// goes on from there: at each number of seconds since then, one location's result, or none.
		back := func(t *testing.T, state string, last map[string]bool) (*harness, func(sec int, loc string, ok bool)) {
			t.Helper()
			h := newHarness(t, web(0)) // every 60 seconds, a check takes at most 20
			all := map[string]bool{}
			for loc := range last {
				all[loc] = true
			}
			h.check("web", all)
			h.check("web", last)
			if s := h.status("web"); s != state {
				t.Fatalf("before: %s, want %s", s, state)
			}
			away(h)
			h.posted = nil
			h.e.Tick()
			start := h.now
			return h, func(sec int, loc string, ok bool) {
				t.Helper()
				for at := start.Add(time.Duration(sec) * time.Second); h.now.Before(at); {
					h.now = h.now.Add(min(10*time.Second, at.Sub(h.now)))
					if h.now.Equal(at) && loc != "" {
						h.e.Observe([]Result{{Monitor: "web", Location: loc, At: h.now, OK: ok, Reason: "timeout"}})
					}
					h.e.Tick()
				}
			}
		}
		// alarms is how often people were told that the monitor is down, or no longer is.
		alarms := func(h *harness) (fired, ended int) {
			on := h.changesSinceAway(absence)
			for _, ev := range on {
				if ev.Status == StatusDown {
					fired++
				} else if ev.Previous == StatusDown {
					ended++
				}
			}
			return fired, ended
		}
		t.Run(how+": one location fails, and reports first", func(t *testing.T) {
			h, at := back(t, StatusDegraded, map[string]bool{"us": true, "de": false})
			at(5, "de", false)
			at(50, "us", true)
			at(65, "de", false)
			at(110, "us", true)
			at(300, "", false)
			if fired, _ := alarms(h); fired != 0 || h.status("web") == StatusDown {
				t.Errorf("a false alarm: %s, %+v", h.status("web"), h.changesSinceAway(absence))
			}
		})
		t.Run(how+": a real outage, as soon as half of them see it", func(t *testing.T) {
			h, at := back(t, StatusUp, map[string]bool{"us": true, "de": true, "sg": true, "cn": true})
			at(5, "de", false)
			if s := h.status("web"); s != StatusUp {
				t.Errorf("one of four: %s", s)
			}
			at(20, "us", false)
			if _, ok := h.firing(AlertDown); !ok || h.status("web") != StatusDown {
				t.Errorf("two of four, the others not heard yet: %s", h.status("web"))
			}
		})
		t.Run(how+": a real outage, and the other location is gone", func(t *testing.T) {
			h, at := back(t, StatusUp, map[string]bool{"us": true, "de": true})
			at(5, "de", false)
			at(65, "de", false)
			at(79, "", false)
			if s := h.status("web"); s != StatusUp {
				t.Errorf("us may still be heard: %s", s)
			}
			at(90, "", false)
			if _, ok := h.firing(AlertDown); !ok || h.status("web") != StatusDown {
				t.Errorf("after an interval and a check's time it is down: %s", h.status("web"))
			}
		})
		t.Run(how+": a real outage, seen from the only location", func(t *testing.T) {
			h, at := back(t, StatusUp, map[string]bool{"us": true})
			at(5, "us", false)
			if _, ok := h.firing(AlertDown); !ok {
				t.Errorf("down at its first failed check: %s", h.status("web"))
			}
		})
		t.Run(how+": an outage goes on, and one location passes first", func(t *testing.T) {
			h, at := back(t, StatusDown, map[string]bool{"us": false, "de": false, "sg": false})
			at(5, "us", true)
			at(20, "de", false)
			at(40, "sg", false)
			if _, ended := alarms(h); ended != 0 || h.resolved(AlertDown) || h.status("web") != StatusDown {
				t.Errorf("a false recovery: %s, %+v", h.status("web"), h.changesSinceAway(absence))
			}
			at(65, "us", true)
			at(80, "de", true)
			at(100, "sg", true)
			if s := h.status("web"); s != StatusUp {
				t.Errorf("each passes: %s", s)
			}
		})
	}
}

// A monitor that was just made or resumed is not called down by the location that happens to report first.
// What is guaranteed:
//
//   - It goes down only once every location that is to check it has been heard, unless those failing are
//     enough whatever the others say. A location that is silent, or whose machine expired, is not waited for.
//   - That lasts at most one interval, or the minute a probe takes to learn of it when that is longer, and as
//     long as one check may take, counted from when it was made or resumed. A monitor checked from one
//     location waits for nobody.
//   - The first location that passes makes it up at once.
func TestTheFirstToReportOfANewOrResumedMonitorDoesNotDecide(t *testing.T) {
	never := func(*harness) {}
	for how, resumed := range map[string]bool{"made": false, "resumed": true} {
		// begin makes the monitor, or resumes it after ten minutes, and returns what goes on from there: at
		// each number of seconds since then, one location's result, or none.
		begin := func(t *testing.T, m Monitor, prepare func(*harness)) (*harness, func(sec int, loc string, ok bool)) {
			t.Helper()
			h := newHarness(t, m)
			delete(h.locs, "sg")
			h.silent = map[string]bool{}
			prepare(h)
			if resumed {
				all := map[string]bool{}
				for loc := range h.locs {
					all[loc] = true
				}
				h.check("web", all)
				h.monitors[0].Paused = true
				for range 60 {
					h.now = h.now.Add(10 * time.Second)
					h.e.Tick()
				}
				h.monitors[0].Paused = false
			}
			h.posted = nil
			start := h.now
			return h, func(sec int, loc string, ok bool) {
				t.Helper()
				for at := start.Add(time.Duration(sec) * time.Second); h.now.Before(at); {
					h.now = h.now.Add(min(10*time.Second, at.Sub(h.now)))
					if h.now.Equal(at) && loc != "" { // before the tick, as when it comes first
						h.e.Observe([]Result{{Monitor: "web", Location: loc, At: h.now, OK: ok, Reason: "timeout"}})
					}
					h.e.Tick()
				}
			}
		}
		down := func(h *harness) bool {
			_, fires := h.firing(AlertDown)
			return fires && h.status("web") == StatusDown
		}
		t.Run(how+": one location fails, and reports first", func(t *testing.T) {
			h, at := begin(t, web(0), never)
			at(5, "de", false)
			at(30, "us", true)
			at(50, "cn", true)
			at(65, "de", false)
			at(200, "", false)
			if len(h.posted) != 0 || strings.Contains(h.changes("web"), StatusDown) {
				t.Errorf("a false alarm: %s, %+v", h.changes("web"), h.posted)
			}
		})
		t.Run(how+": a real outage, as soon as the others cannot change it", func(t *testing.T) {
			h, at := begin(t, web(0), never)
			at(5, "de", false)
			if s := h.status("web"); s == StatusDown {
				t.Error("one of three")
			}
			if at(20, "us", false); !down(h) {
				t.Errorf("two of three: %s", h.status("web"))
			}
		})
		t.Run(how+": a real outage, and the others report, but not on it", func(t *testing.T) {
			h, at := begin(t, web(0), never) // every 60 seconds, a check takes at most 20
			at(5, "de", false)
			at(65, "de", false)
			if at(79, "", false); h.status("web") == StatusDown {
				t.Error("the others may still be heard")
			}
			if at(90, "", false); !down(h) {
				t.Errorf("after an interval and a check's time: %s", h.status("web"))
			}
		})
		t.Run(how+": a real outage, and the others are silent or expired", func(t *testing.T) {
			h, at := begin(t, web(0), func(h *harness) { h.silent["us"] = true; delete(h.locs, "cn") })
			if at(5, "de", false); !down(h) {
				t.Errorf("nobody to wait for: %s", h.status("web"))
			}
		})
		t.Run(how+": a real outage, checked from one location", func(t *testing.T) {
			m := web(0)
			m.Locations = []string{"de"}
			h, at := begin(t, m, never)
			if at(5, "de", false); !down(h) {
				t.Errorf("nobody to wait for: %s", h.status("web"))
			}
		})
		t.Run(how+": the first passes", func(t *testing.T) {
			h, at := begin(t, web(0), never)
			if at(5, "us", true); h.status("web") != StatusUp {
				t.Errorf("up at once: %s", h.status("web"))
			}
		})
		t.Run(how+": checked more often than probes learn of it", func(t *testing.T) {
			m := web(0)
			m.Interval = 20
			h, at := begin(t, m, func(h *harness) { delete(h.locs, "cn") })
			for sec := 5; sec < 60; sec += 20 {
				at(sec, "de", false)
			}
			at(62, "us", true) // it asked a minute after de
			if len(h.posted) != 0 || strings.Contains(h.changes("web"), StatusDown) {
				t.Errorf("a false alarm: %s, %+v", h.changes("web"), h.posted)
			}
		})
	}
}

// changesSinceAway are the changes recorded since Beacon was away for that long, the newest first.
func (h *harness) changesSinceAway(absence time.Duration) []Event {
	return slices.DeleteFunc(h.e.Events("web", 100), func(ev Event) bool {
		return ev.At.Before(time.Date(2026, 11, 30, 12, 2, 0, 0, time.UTC).Add(absence))
	})
}

// The same for the path from mainland China, whose alert comes after five minutes: with an hour between
// checks, the mainland's failure is known long before the overseas locations report again.
func TestMainlandPathWaitsForTheOverseasLocationsAfterBeaconWasAway(t *testing.T) {
	m := web(0)
	m.Interval = 3600
	h := newHarness(t, m)
	h.check("web", map[string]bool{"us": true, "cn": true})
	h.e.Flush()
	h.now = h.now.Add(3 * time.Hour)
	h.e = h.evaluator()
	h.now = h.now.Add(time.Minute)
	h.e.Observe([]Result{{Monitor: "web", Location: "cn", At: h.now, Reason: "timeout"}})
	pass := func(d time.Duration) {
		for end := h.now.Add(d); h.now.Before(end); {
			h.now = h.now.Add(10 * time.Second)
			h.posted = nil
			h.e.Tick()
			if _, ok := h.firing(AlertMainland); ok {
				return
			}
		}
	}
	if pass(50 * time.Minute); len(h.posted) != 0 {
		t.Fatalf("no overseas location was heard yet: %+v", h.posted)
	}
	h.e.Observe([]Result{{Monitor: "web", Location: "us", At: h.now, OK: true}})
	if pass(6 * time.Minute); len(h.posted) == 0 {
		t.Error("the overseas location passes: the path, after five minutes")
	}
}

func TestUpsideDownPauseMaintenance(t *testing.T) {
	m := web(0)
	m.UpsideDown = true
	h := newHarness(t, m)
	h.check("web", map[string]bool{"us": false})
	if s := h.status("web"); s != StatusUp {
		t.Fatalf("upside down, a failure is up: %s", s)
	}
	h.check("web", map[string]bool{"us": true})
	if s := h.status("web"); s != StatusDown {
		t.Fatalf("upside down, a success is down: %s", s)
	}
	if a, _ := h.firing(AlertDown); a.Annotations["reason"] != "upside_down" {
		t.Errorf("reason: %+v", a)
	}
	h.maint["web"] = true
	h.check("web", map[string]bool{"us": true})
	if s := h.status("web"); s != StatusMaintenance || !h.resolved(AlertDown) {
		t.Fatalf("maintenance quiets it: %s %+v", s, h.posted)
	}
	h.maint["web"] = false
	h.monitors[0].Paused = true
	h.check("web", map[string]bool{"us": true})
	if s := h.status("web"); s != StatusPaused || len(h.posted) != 0 {
		t.Fatalf("paused: %s %+v", s, h.posted)
	}
}

func TestPushMonitor(t *testing.T) {
	job := Monitor{ID: "backup", Type: TypePush, Interval: 3600, Severity: "warning"}
	h := newHarness(t, job)
	h.e.Tick()
	if s := h.status("backup"); s != StatusUnknown {
		t.Fatalf("before any push: %s", s)
	}
	h.now = h.now.Add(30 * time.Minute)
	h.e.Observe([]Result{{Monitor: "backup", At: h.now, OK: true, Message: "42 files"}})
	h.e.Tick()
	if s := h.status("backup"); s != StatusUp {
		t.Fatalf("pushed: %s", s)
	}
	if l := h.e.Locations(job); len(l) != 1 || l[0].Location != "" || l[0].Status != StatusUp || l[0].Message != "42 files" || !l[0].At.Equal(h.now) {
		t.Errorf("the last push, with what the job said: %+v", l)
	}
	h.now = h.now.Add(61 * time.Minute)
	h.posted = nil
	h.e.Tick()
	a, ok := h.firing(AlertDown)
	if s := h.status("backup"); s != StatusDown || !ok || a.Labels["heartbeat"] != "backup" || a.Annotations["reason"] != "no_push" {
		t.Fatalf("an hour without a push: %s %+v", s, a)
	}
	h.e.Observe([]Result{{Monitor: "backup", At: h.now, OK: true}})
	h.posted = nil
	h.e.Tick()
	if s := h.status("backup"); s != StatusUp || !h.resolved(AlertDown) {
		t.Fatalf("a push brings it back: %s", s)
	}
	h.e.Observe([]Result{{Monitor: "backup", At: h.now.Add(time.Second), OK: false, Reason: "disk full"}})
	if s := h.status("backup"); s != StatusDown {
		t.Fatalf("a push that says down: %s", s)
	}
	if b := h.e.Heartbeats("backup", "", 1); len(b) != 1 || b[0].Reason != "disk full" {
		t.Errorf("beats: %+v", b)
	}
}

// A push monitor resumed after a pause longer than its interval starts its interval again, as Uptime
// Kuma's does: pushes sent while it was paused were not heard, so it is not down for them.
func TestPushMonitorResumed(t *testing.T) {
	h := newHarness(t, Monitor{ID: "backup", Type: TypePush, Interval: 3600, Severity: "warning"})
	h.e.Observe([]Result{{Monitor: "backup", At: h.now, OK: true}})
	h.e.Tick()
	h.monitors[0].Paused = true
	h.now = h.now.Add(3 * time.Hour)
	h.e.Tick()
	h.monitors[0].Paused = false
	h.now = h.now.Add(time.Minute)
	h.posted = nil
	h.e.Tick()
	if _, ok := h.firing(AlertDown); ok || h.status("backup") == StatusDown {
		t.Fatalf("resumed: %s %+v", h.status("backup"), h.posted)
	}
	h.now = h.now.Add(time.Hour)
	h.e.Tick()
	if _, ok := h.firing(AlertDown); !ok || h.status("backup") != StatusDown {
		t.Fatalf("an interval after it was resumed, without a push: %s", h.status("backup"))
	}
}

// A push monitor beats for each interval its job misses, in the state it was in then, so that its bar
// and its uptime count the silence; a gap in Beacon's own judging has one beat.
func TestPushMonitorBeatsEachMissedInterval(t *testing.T) {
	h := newHarness(t, Monitor{ID: "job", Type: TypePush, Interval: 60, Retries: 1, Severity: "warning"})
	start := h.now
	h.e.Observe([]Result{{Monitor: "job", At: start, OK: true}})
	tick := func(d time.Duration) {
		for end := h.now.Add(d); h.now.Before(end); {
			h.now = h.now.Add(10 * time.Second)
			h.e.Tick()
		}
	}
	tick(5 * time.Minute)
	b := h.e.Heartbeats("job", "", 100)
	var got []string
	for i := len(b) - 1; i >= 0; i-- {
		got = append(got, b[i].At.Sub(start).String()+" "+b[i].Status+" "+b[i].Reason)
	}
	if want := "0s up |1m0s pending no_push|2m0s down no_push|3m0s down no_push|4m0s down no_push|5m0s down no_push"; strings.Join(got, "|") != want {
		t.Fatalf("a beat at the end of each interval missed, oldest first:\n%s\nwant\n%s", strings.Join(got, "|"), want)
	}
	m := h.monitors[0]
	if st := h.e.Stats(m); st.Checks24h != 6 || st.DownChecks24h != 4 || *st.Uptime24h != 2.0/6 {
		t.Errorf("uptime counts each interval missed: %+v", st)
	}
	h.e.Observe([]Result{{Monitor: "job", At: h.now, OK: true}})
	tick(50 * time.Second)
	if b := h.e.Heartbeats("job", "", 100); len(b) != 7 || b[0].Status != StatusUp {
		t.Errorf("a push brings it back, with no beat for the interval it ran in: %+v", b[0])
	}

	// Beacon stopped for a day: one beat, at the end of the last interval missed
	h.now = h.now.Add(24 * time.Hour)
	h.e.Tick()
	b = h.e.Heartbeats("job", "", 1000)
	if len(b) != 8 || b[0].Status != StatusDown || h.now.Sub(b[0].At) >= time.Minute {
		t.Errorf("after a day: %d beats, the newest %+v", len(b), b[0])
	}
	if st := h.e.Stats(m); st.Checks24h != 1 || st.DownChecks24h != 1 {
		t.Errorf("the day Beacon did not see counts once: %+v", st)
	}
	tick(time.Minute)
	if b := h.e.Heartbeats("job", "", 2); b[0].At.Sub(b[1].At) != time.Minute {
		t.Errorf("then one every interval: %+v", b)
	}

	// paused, nobody misses it
	h.monitors[0].Paused = true
	tick(5 * time.Minute)
	if b := h.e.Heartbeats("job", "", 2); b[0].Status != StatusPaused || b[1].Status != StatusDown {
		t.Errorf("paused: one beat for the change, then none: %+v", b)
	}
}

// A push monitor's uptime is a share of time, not of beats: a job pushing every 10 seconds on a minute's
// interval and silent for 10 minutes of an hour was up five sixths of it, not 300 beats of 310. Each
// beat speaks for the time since the one before it, at most an interval.
func TestPushUptimeCountsTime(t *testing.T) {
	h := newHarness(t, Monitor{ID: "job", Type: TypePush, Interval: 60, Severity: "warning"})
	push := func(d time.Duration) {
		for end := h.now.Add(d); h.now.Before(end); h.now = h.now.Add(10 * time.Second) {
			h.e.Observe([]Result{{Monitor: "job", At: h.now, OK: true}})
			h.e.Tick()
		}
	}
	push(25 * time.Minute)
	for end := h.now.Add(10 * time.Minute); h.now.Before(end); { // silent: a beat for each minute missed
		h.now = h.now.Add(10 * time.Second)
		h.e.Tick()
	}
	push(25 * time.Minute)
	st := h.e.Stats(h.monitors[0])
	if st.Checks24h != 310 || st.DownChecks24h != 10 {
		t.Fatalf("beats: %d, %d down", st.Checks24h, st.DownChecks24h)
	}
	near := func(got *float64, want float64) bool { return got != nil && math.Abs(*got-want) < 0.005 }
	if !near(st.Uptime24h, 5.0/6) || !near(st.Uptime7d, 5.0/6) || len(st.DailyUptime) != 1 || !near(&st.DailyUptime[0].Uptime, 5.0/6) {
		t.Errorf("uptime over 24 hours %v, 7 days %v, the day %+v; want about 5/6, not 300/310", *st.Uptime24h, *st.Uptime7d, st.DailyUptime)
	}
	if share, _, ok := h.e.Uptime(h.monitors[0], time.Hour); !ok || !near(&share, 5.0/6) {
		t.Errorf("a badge's own window: %v", share)
	}
}

// A probed monitor's uptime is a share of time too: a location that retries every 20 seconds while it
// fails does not weigh its failure three times over. Days counted before Beacon counted time take each
// check as an interval.
func TestProbedUptimeCountsTime(t *testing.T) {
	m := web(0)
	m.RetryInterval = 20
	h := newHarness(t, m)
	check := func(ok bool, n int, every time.Duration) {
		for range n {
			h.now = h.now.Add(every)
			h.e.Observe([]Result{{Monitor: "web", Location: "us", At: h.now, OK: ok, Reason: map[bool]string{false: "timeout"}[ok]}})
		}
	}
	start := h.now
	check(true, 50, time.Minute)
	check(false, 1, time.Minute) // fails at its interval, then retries sooner
	down := h.now
	check(false, 30, 20*time.Second)
	check(true, 1, 20*time.Second)
	st := h.e.Stats(h.monitors[0])
	want := down.Sub(start).Seconds() / h.now.Sub(start).Seconds() // up until it failed
	if st.Checks24h != 82 || st.Uptime24h == nil || math.Abs(*st.Uptime24h-want) > 0.02 {
		t.Errorf("uptime %v over %d checks; want about %.3f, not 51/82", *st.Uptime24h, st.Checks24h, want)
	}

	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	old := `{"status":"up","hours":[],"days":[{"s":` + strconv.FormatInt(day.Unix(), 10) + `,"u":3,"d":1}]}`
	if err := h.store.PutMonitorStates(map[string][]byte{"web": []byte(old)}); err != nil {
		t.Fatal(err)
	}
	if st := h.evaluator().Stats(h.monitors[0]); st.Uptime30d == nil || *st.Uptime30d != 0.75 || len(st.DailyUptime) != 1 || st.DailyUptime[0].Uptime != 0.75 {
		t.Errorf("a day counted before: %+v", st)
	}
}

// groupAlert is the down alert of the group site that the last tick posted.
func groupAlert(h *harness) router.Postable {
	for _, a := range h.posted {
		if a.Labels["service"] == "site" && a.Labels["alertname"] == AlertDown {
			return a
		}
	}
	return router.Postable{}
}

func TestGroupsCertificatesAndPersistence(t *testing.T) {
	child := web(0)
	child.Parent = "site"
	child.CertExpiryDays = new(int)
	*child.CertExpiryDays = 14
	h := newHarness(t, Monitor{ID: "site", Type: TypeGroup}, child, Monitor{ID: "drill", Type: TypeHTTP, Target: "https://example.com/drill"})
	h.now = h.now.Add(time.Minute)
	h.e.Observe([]Result{{Monitor: "web", Location: "us", At: h.now, OK: false, Reason: "http_status", CertExpiry: h.now.Add(10 * 24 * time.Hour)},
		{Monitor: "drill", Location: "us", At: h.now, OK: false, Reason: "http_status"}})
	h.posted = nil
	h.e.Tick()
	if s := h.status("site"); s != StatusDown {
		t.Fatalf("a group is down with its member: %s", s)
	}
	if a, ok := h.firing(AlertCert); !ok || a.Labels["severity"] != "warning" || !strings.Contains(a.Annotations["summary"], "10 days") {
		t.Fatalf("certificate: %+v", h.posted)
	}
	if a, ok := h.firing(AlertDown); !ok {
		t.Fatal("down")
	} else if g := groupAlert(h); g.Annotations["description"] != "site is down: Website (Unexpected HTTP status)." ||
		g.Annotations["members"] != "web: http_status" || g.Annotations["reason"] != "http_status" || g.Annotations["locations"] != "" {
		t.Errorf("a group's alert names its monitors and why in words, and by id and reason for agents: %v", g.Annotations)
	} else {
		for _, x := range h.posted {
			if x.Labels["service"] == "drill" && x.Labels["alertname"] == AlertDown && x.EndsAt.After(h.now) {
				active, judged := x.Annotations["beacon_rule_active_at"], x.Annotations["beacon_judged_at"]
				if active == "" || judged == "" || judged < active {
					t.Errorf("the drill's alert says when its deciding check ran and when Beacon judged it: %v", x.Annotations)
				}
			}
		}
		_ = a
	}
	h.e.Flush()
	again := h.evaluator()
	if s := again.Summary(h.monitors[1], 0); s.Status != StatusDown || s.CertDays == nil || *s.CertDays != 10 {
		t.Fatalf("a new leader carries on: %+v", s)
	}
	// a removed monitor's alerts resolve
	h.e = again
	h.monitors = h.monitors[:1]
	h.posted = nil
	h.e.Tick()
	if !h.resolved(AlertDown) || !h.resolved(AlertCert) {
		t.Fatalf("removed: %+v", h.posted)
	}
}

// Clearing a monitor's statistics forgets its checks, uptime and events, and stores that at once; its
// state and its alerts stay, so that clearing pages nobody and resolves nothing.
func TestClearStats(t *testing.T) {
	h := newHarness(t, web(0))
	h.check("web", map[string]bool{"us": true, "de": true})
	h.check("web", map[string]bool{"us": false, "de": false})
	if h.status("web") != StatusDown {
		t.Fatal("down first")
	}
	m := h.monitors[0]
	if st := h.e.Stats(m); st.Uptime24h == nil || st.Checks24h == 0 || len(h.e.Events("web", 10)) == 0 {
		t.Fatalf("figures before: %+v", st)
	}
	if !h.e.ClearStats("web") || h.e.ClearStats("nothing") {
		t.Error("cleared what there was")
	}
	st := h.e.Stats(m)
	if st.Uptime24h != nil || st.Uptime30d != nil || st.Checks24h != 0 || len(st.DailyUptime) != 0 || len(st.HourlyLatencyMS) != 0 ||
		len(h.e.Heartbeats("web", "", 100)) != 0 || len(h.e.Events("web", 10)) != 0 {
		t.Errorf("figures after: %+v", st)
	}
	if h.status("web") != StatusDown || len(h.e.Locations(m)) != 2 {
		t.Error("its state and locations stay")
	}
	h.posted = nil
	h.e.Tick()
	if _, ok := h.firing(AlertDown); !ok || h.resolved(AlertDown) {
		t.Errorf("its alert still fires: %+v", h.posted)
	}
	if again := h.evaluator(); len(again.Events("web", 10)) != 0 || again.Stats(m).Uptime24h != nil {
		t.Error("the clearing is stored at once, for the next leader")
	}
	h.check("web", map[string]bool{"us": true, "de": true})
	if st := h.e.Stats(m); st.Checks24h == 0 || len(h.e.Events("web", 10)) == 0 || h.e.Events("web", 10)[0].Status != StatusUp {
		t.Errorf("counting starts again: %+v %+v", st, h.e.Events("web", 10))
	}
}

// A group beats every interval with the state its monitors give it, besides each change, so that its
// heartbeat bar and its uptime count time, not changes; none before anything is known, nor while paused.
func TestGroupBeatsEveryInterval(t *testing.T) {
	child := web(0)
	child.Parent = "site"
	h := newHarness(t, Monitor{ID: "site", Type: TypeGroup, Interval: 60}, child)
	h.e.Tick()
	if b := h.e.Heartbeats("site", "", 100); len(b) != 0 {
		t.Fatalf("nothing known yet: %+v", b)
	}
	h.check("web", map[string]bool{"us": true}) // a minute on: up, its first beat
	for range 6 {                               // ticks every 10 seconds: one more beat once the interval has passed
		h.now = h.now.Add(10 * time.Second)
		h.e.Tick()
	}
	h.check("web", map[string]bool{"us": false}) // down: a beat for the change at once
	b := h.e.Heartbeats("site", "", 100)
	if len(b) != 3 || b[0].Status != StatusDown || b[0].OK || b[0].Reason != "timeout" || b[1].Status != StatusUp || b[2].Status != StatusUp {
		t.Fatalf("beats, the newest first: %+v", b)
	}
	if st := h.e.Stats(h.monitors[0]); st.Checks24h != 3 || st.DownChecks24h != 1 {
		t.Errorf("its uptime counts its beats: %+v", st)
	}
	h.monitors[0].Paused = true
	for range 12 {
		h.now = h.now.Add(10 * time.Second)
		h.e.Tick()
	}
	if b := h.e.Heartbeats("site", "", 100); len(b) != 4 || b[0].Status != StatusPaused {
		t.Errorf("paused: one beat for the change, then none: %+v", b)
	}
}

// Changes of state are numbered in the order they are recorded, across monitors and restarts: a group's
// change follows its monitor's in the same tick, whatever their ids, and the newest come first.
func TestEventsInTheOrderRecorded(t *testing.T) {
	child := web(0)
	child.Parent = "a-site" // sorts before its monitor
	h := newHarness(t, Monitor{ID: "a-site", Type: TypeGroup, Interval: 60}, child)
	h.check("web", map[string]bool{"us": true})
	h.check("web", map[string]bool{"us": false})
	h.e.Flush()
	h.e = h.evaluator() // a restart
	h.now = h.now.Add(time.Minute)
	h.e.Observe([]Result{{Monitor: "web", Location: "us", At: h.now, OK: true}})
	h.e.Tick() // the group recovers at the same moment as its monitor
	var got []string
	var last uint64
	for i, ev := range h.e.RecentEvents(time.Time{}, 100) {
		got = append(got, ev.Monitor+":"+ev.Status)
		if i > 0 && ev.Seq >= last {
			t.Errorf("not numbered in order: %+v", ev)
		}
		last = ev.Seq
	}
	if want := "a-site:up web:up a-site:down web:down a-site:up web:up"; strings.Join(got, " ") != want {
		t.Errorf("newest first: %v, want %s", got, want)
	}
}

// changes are the monitor's recorded changes of state, the oldest first, as "status<previous/seconds".
func (h *harness) changes(id string) string {
	var out []string
	for _, ev := range h.e.Events(id, 100) {
		out = append([]string{ev.Status + "<" + ev.Previous + "/" + strconv.Itoa(int(ev.DurationSeconds))}, out...)
	}
	return strings.Join(out, " ")
}

// A recovery that comes by way of a retry is news when the retry came after an outage, however short the
// outage: some locations failed past the retries, passed, and one more failed once in between.
func TestRecoveryThroughARetryIsRecorded(t *testing.T) {
	h := newHarness(t, web(1))
	h.check("web", map[string]bool{"us": true, "de": true, "sg": true})
	h.check("web", map[string]bool{"us": false})
	h.check("web", map[string]bool{"us": false})
	h.check("web", map[string]bool{"de": false})
	h.check("web", map[string]bool{"us": true}) // de still retrying
	if s := h.status("web"); s != StatusPending {
		t.Fatalf("us passes, de retries: %s", s)
	}
	h.check("web", map[string]bool{"de": true})
	if got, want := h.changes("web"), "up<unknown/0 degraded<pending/60 up<degraded/180"; got != want {
		t.Errorf("changes: %s, want %s", got, want)
	}
	// a mere retry stays silent
	h.check("web", map[string]bool{"us": false})
	h.check("web", map[string]bool{"us": true})
	if got := h.changes("web"); strings.Count(got, " ") != 2 {
		t.Errorf("a retry was recorded: %s", got)
	}
}

// A monitor that was down and retries before it is up was down until it is up: one outage, one alert and
// one recovery, in its changes, its history, its uptime and what the status pages read. So for a push
// monitor and for the group both are in.
func TestARetryDoesNotEndAnOutage(t *testing.T) {
	probed, job := web(1), Monitor{ID: "backup", Type: TypePush, Interval: 60, Severity: "warning", Parent: "site"}
	probed.Parent = "site"
	h := newHarness(t, Monitor{ID: "site", Type: TypeGroup, Interval: 60, Severity: "critical"}, probed, job)
	push := func(ok bool) { // at the minute check goes on to
		h.now = h.now.Add(time.Minute)
		h.e.Observe([]Result{{Monitor: "backup", At: h.now, OK: ok, Reason: "exit 1"}})
		h.now = h.now.Add(-time.Minute)
	}
	start := h.now
	push(true)
	h.check("web", map[string]bool{"us": true})
	push(true)
	h.check("web", map[string]bool{"us": false})
	push(false)
	h.check("web", map[string]bool{"us": false})
	began := map[string]time.Time{}
	for _, a := range h.posted {
		began[a.Labels["monitor"]] = a.StartsAt
	}
	if h.status("web") != StatusDown || h.status("backup") != StatusDown || h.status("site") != StatusDown || len(began) != 3 {
		t.Fatalf("down: web %s, backup %s, site %s; %+v", h.status("web"), h.status("backup"), h.status("site"), h.posted)
	}
	// someone allows more retries: neither has failed that often
	h.monitors[1].Retries, h.monitors[2].Retries = 5, 5
	retrying := func() {
		t.Helper()
		h.posted = nil
		h.now = h.now.Add(10 * time.Second)
		h.e.Tick()
		for _, id := range []string{"web", "backup", "site"} {
			if s := h.status(id); s != StatusPending {
				t.Fatalf("%s retries: %s", id, s)
			}
			if down := h.e.Histories(h.monitors)[id].Outages(start); len(down) != 1 || !down[0].To.IsZero() {
				t.Errorf("%s is in an outage: %+v", id, down)
			}
		}
		if len(h.posted) != 3 {
			t.Fatalf("each alert goes on: %+v", h.posted)
		}
		for _, a := range h.posted {
			if !a.EndsAt.After(h.now) || !a.StartsAt.Equal(began[a.Labels["monitor"]]) || strings.Contains(a.Annotations["description"], "no reason") {
				t.Errorf("the alert goes on, with its start and its reason: %+v", a)
			}
		}
		if j := string(h.e.Judged(h.now)); strings.Count(j, "} 0 ") != 2 {
			t.Errorf("for the status pages, down: %s", j)
		}
	}
	retrying()
	h.e.Flush()
	h.e = h.evaluator() // a restart in between
	retrying()
	// down again, within the outage
	h.monitors[1].Retries, h.monitors[2].Retries = 1, 0
	h.now = h.now.Add(10 * time.Second)
	h.e.Tick()
	if h.status("web") != StatusDown || !h.e.Summary(h.monitors[1], 0).Since.Equal(began["web"]) {
		t.Errorf("down since it went down: %+v", h.e.Summary(h.monitors[1], 0))
	}
	h.monitors[1].Retries, h.monitors[2].Retries = 5, 5
	retrying()
	h.now = start.Add(3 * time.Minute)
	push(true)
	h.check("web", map[string]bool{"us": true})
	if len(h.posted) != 3 {
		t.Errorf("each alert resolves once: %+v", h.posted)
	}
	for _, a := range h.posted {
		if a.EndsAt.After(h.now) {
			t.Errorf("resolved: %+v", a)
		}
	}
	h.now = h.now.Add(10 * time.Second)
	h.posted = nil
	h.e.Tick()
	if len(h.posted) != 0 {
		t.Errorf("nothing more to say: %+v", h.posted)
	}
	for id, want := range map[string]string{
		"web":    "up<unknown/0 down<pending/60 up<down/60",
		"backup": "up<unknown/0 down<up/120 up<down/60",
		"site":   "up<unknown/0 down<pending/60 up<down/60",
	} {
		if got := h.changes(id); got != want {
			t.Errorf("%s: %s, want %s", id, got, want)
		}
		if down := h.e.Histories(h.monitors)[id].Outages(start); len(down) != 1 || down[0].To.Sub(down[0].From) != time.Minute {
			t.Errorf("%s was down once, for a minute: %+v", id, down)
		}
	}
}

// Coming back from maintenance by way of a retry is news too: the record would say maintenance for ever.
func TestUpAfterMaintenanceThroughARetry(t *testing.T) {
	h := newHarness(t, web(1))
	h.check("web", map[string]bool{"us": true})
	h.maint["web"] = true
	h.check("web", map[string]bool{"us": true})
	h.maint["web"] = false
	h.check("web", map[string]bool{"us": false})
	h.check("web", map[string]bool{"us": true})
	if got, want := h.changes("web"), "up<unknown/0 maintenance<up/60 up<pending/60"; got != want {
		t.Errorf("changes: %s, want %s", got, want)
	}
}

// late is a result that arrives now with an earlier time of its own: a job's report that waited, or a
// batch a location kept while it could not reach Beacon.
func (h *harness) late(id, location string, ago time.Duration, ok bool) {
	h.t.Helper()
	r := Result{Monitor: id, Location: location, At: h.now.Add(-ago), OK: ok}
	if !ok {
		r.Reason = "timeout"
	}
	h.e.Observe([]Result{r})
}

// ordered fails the test unless the monitor's changes follow each other in time, each saying truly how
// long the state it left had lasted, and its beats and its counts by the hour do too.
func (h *harness) ordered(id string) {
	h.t.Helper()
	evs := h.e.Events(id, 100)
	for i, ev := range evs {
		if ev.DurationSeconds < 0 {
			h.t.Errorf("%s at %s says the state before it lasted %v seconds", ev.Status, ev.At.Format(time.TimeOnly), ev.DurationSeconds)
		}
		if i+1 < len(evs) && ev.At.Before(evs[i+1].At) {
			h.t.Errorf("%s at %s is recorded after %s at %s", ev.Status, ev.At.Format(time.TimeOnly), evs[i+1].Status, evs[i+1].At.Format(time.TimeOnly))
		}
	}
	bs := h.e.Heartbeats(id, "", 100)
	for i := range bs {
		if i > 0 && bs[i-1].At.Before(bs[i].At) {
			h.t.Errorf("a beat of %s stands after one of %s", bs[i-1].At.Format(time.TimeOnly), bs[i].At.Format(time.TimeOnly))
		}
	}
	for i, list := 0, h.e.states[id].Hours; i < len(list); i++ {
		if i > 0 && list[i].Start <= list[i-1].Start {
			h.t.Errorf("the hours are counted out of order: %+v", list)
		}
	}
}

// ticks judges every ten seconds for d.
func (h *harness) ticks(d time.Duration) {
	for end := h.now.Add(d); h.now.Before(end); {
		h.now = h.now.Add(10 * time.Second)
		h.posted = nil
		h.e.Tick()
	}
}

// A job's report that waited on its way: sent before Beacon called the job late, it ends the outage when
// it arrives, and not before the outage began.
func TestPushThatArrivesLate(t *testing.T) {
	job := func() Monitor {
		return Monitor{ID: "job", Type: TypePush, Interval: 60, Retries: 1, Severity: "warning"}
	}
	h := newHarness(t, job())
	h.late("job", "", 0, true)
	h.ticks(140 * time.Second) // down since the second minute
	h.late("job", "", 50*time.Second, true)
	h.ticks(10 * time.Second)
	if got, want := h.changes("job"), "up<unknown/0 down<pending/60 up<down/20"; got != want {
		t.Errorf("sent before the outage: %s, want %s", got, want)
	}
	h.ordered("job")
	if !h.resolved(AlertDown) {
		t.Error("the alert goes on")
	}

	// so old that the job is late all the same: the outage goes on
	h = newHarness(t, job())
	h.late("job", "", 0, true)
	h.ticks(5 * time.Minute)
	h.late("job", "", 4*time.Minute, true)
	h.ticks(time.Minute)
	if got, want := h.changes("job"), "up<unknown/0 down<pending/60"; got != want || h.resolved(AlertDown) {
		t.Errorf("an old report: %s, want %s, resolved %v", got, want, h.resolved(AlertDown))
	}
	h.ordered("job")

	// sent in the outage, and followed by silence: it ended then, and the next began when the job was late again
	h = newHarness(t, job())
	h.late("job", "", 0, true)
	h.ticks(10 * time.Minute)
	h.late("job", "", 5*time.Minute, true)
	h.ticks(time.Minute)
	if got, want := h.changes("job"), "up<unknown/0 down<pending/60 up<down/180 down<pending/60"; got != want {
		t.Errorf("sent in the outage: %s, want %s", got, want)
	}
	h.ordered("job")

	// overtaken by the job's own word that it failed
	h = newHarness(t, job())
	h.late("job", "", 0, true)
	h.ticks(30 * time.Second)
	h.late("job", "", 0, false)
	h.late("job", "", 0, false)
	h.late("job", "", 10*time.Second, true)
	if s := h.status("job"); s != StatusDown {
		t.Errorf("a report older than the failure: %s", s)
	}
	h.ordered("job")
}

// A location's results that waited: those from before the state the others put the monitor in do not
// date its next change before it.
func TestResultsThatArriveLate(t *testing.T) {
	h := newHarness(t, web(0))
	h.check("web", map[string]bool{"us": true, "de": true, "sg": true})
	h.now = h.now.Add(2 * time.Hour)
	h.check("web", map[string]bool{"de": false, "sg": false})
	h.check("web", map[string]bool{"de": false, "sg": false})
	if s := h.status("web"); s != StatusDown {
		t.Fatalf("two locations fail: %s", s)
	}
	h.late("web", "us", 90*time.Minute, true) // from before the outage, and of another hour
	h.late("web", "de", 2*time.Minute, true)  // older than its last: a batch sent again
	h.ordered("web")
	h.check("web", map[string]bool{"us": true, "de": true, "sg": true})
	h.ordered("web")
	if evs := h.e.Events("web", 1); evs[0].Status != StatusUp || evs[0].DurationSeconds != 60 && evs[0].Previous != StatusDegraded {
		t.Errorf("the end of the outage: %+v", evs[0])
	}

	// a location alone, whose results came late: the outage they tell of has its own times
	h = newHarness(t, Monitor{ID: "web", Type: TypeHTTP, Target: "https://example.com/", Locations: []string{"us"}, Severity: "critical"})
	h.check("web", map[string]bool{"us": true})
	h.now = h.now.Add(30 * time.Minute)
	h.e.Tick()
	h.late("web", "us", 20*time.Minute, false)
	h.late("web", "us", 19*time.Minute, false)
	h.late("web", "us", 10*time.Minute, true)
	if got, want := h.changes("web"), "up<unknown/0 down<up/600 up<down/600"; got != want {
		t.Errorf("an outage told afterwards: %s, want %s", got, want)
	}
	h.ordered("web")

	// a clock ahead of Beacon's does not date a change after the one that follows it
	h = newHarness(t, web(0))
	h.late("web", "us", -10*time.Minute, true)
	h.maint["web"] = true
	h.now = h.now.Add(time.Minute)
	h.e.Tick()
	h.ordered("web")
}
