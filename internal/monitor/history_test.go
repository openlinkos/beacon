package monitor

import (
	"math"
	"slices"
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// hoursFrom are hourly counts of a monitor checked every minute, up unless named in down (the minutes of
// the hour it was down).
func hoursFrom(from time.Time, n int, down map[int]float64) []bucket {
	var out []bucket
	for i := range n {
		out = append(out, bucket{Start: from.Add(time.Duration(i) * time.Hour).Unix(), Up: 60, UpTime: 3600 - 60*down[i], DownTime: 60 * down[i]})
	}
	return out
}

func history(t *testing.T, s *state, now string) History {
	t.Helper()
	return s.history(at(now))
}

func TestHistoryOfAMonitorFromItsFirstResult(t *testing.T) {
	h := newHarness(t, web(1))
	start := h.now
	h.check("web", map[string]bool{"us": true, "de": true, "sg": true})
	for range 3 {
		h.check("web", map[string]bool{"us": false, "de": false, "sg": false})
	}
	for range 6 {
		h.check("web", map[string]bool{"us": true, "de": true, "sg": true})
	}
	got := h.e.Histories(h.monitors)["web"]
	if got.Status != StatusUp || !got.Known.Equal(start.Add(time.Minute)) {
		t.Errorf("known since its first result: %q %v", got.Status, got.Known)
	}
	down := got.Outages(start)
	// the second failure in a row is past one retry: down from the third minute until the first success
	if len(down) != 1 || !down[0].From.Equal(start.Add(3*time.Minute)) || !down[0].To.Equal(start.Add(5*time.Minute)) || down[0].Reason != "timeout" {
		t.Fatalf("outages: %+v", down)
	}
	if got := h.e.Histories([]Monitor{{ID: "never"}})["never"]; got.Status != StatusUnknown || !got.Known.IsZero() || got.Stretches != nil {
		t.Errorf("a monitor never checked: %+v", got)
	}
}

// A retry is not recorded, nor a recovery from one: an outage that ended in one still ends.
func TestHistoryEndsAnOutageThatEndedInARetry(t *testing.T) {
	now := "2026-11-30T12:00:00Z"
	events := []Event{{At: at("2026-11-30T09:00:00Z"), Status: StatusDown, Previous: StatusUp, Reason: "timeout"}}
	s := &state{Status: StatusUp, Since: at("2026-11-30T09:30:00Z"), Days: []bucket{{Start: at("2026-11-29T00:00:00Z").Unix(), Up: 1440, UpTime: 86400}, {Start: at("2026-11-30T00:00:00Z").Unix(), Up: 700, UpTime: 42000}}, Events: events}
	down := history(t, s, now).Outages(at("2026-11-29T12:00:00Z"))
	if len(down) != 1 || !down[0].To.Equal(at("2026-11-30T09:30:00Z")) {
		t.Errorf("it is up now, since 09:30: %+v", down)
	}
	// the change after it says how long the state it left had lasted
	s.Events = append(events, Event{At: at("2026-11-30T11:00:00Z"), Status: StatusDown, Previous: StatusUp, DurationSeconds: 5400})
	s.Status, s.Since = StatusDown, at("2026-11-30T11:00:00Z")
	down = history(t, s, now).Outages(at("2026-11-29T12:00:00Z"))
	if len(down) != 2 || !down[0].To.Equal(at("2026-11-30T09:30:00Z")) || !down[1].To.IsZero() {
		t.Errorf("up for an hour and a half in between: %+v", down)
	}
}

func TestHistoryUnderMaintenance(t *testing.T) {
	h := newHarness(t, web(1))
	h.check("web", map[string]bool{"us": true})
	h.maint["web"] = true
	h.check("web", map[string]bool{"us": false})
	from := h.now
	h.check("web", map[string]bool{"us": false})
	h.maint["web"] = false
	h.check("web", map[string]bool{"us": true})
	got := h.e.Histories(h.monitors)["web"]
	if m := got.Maintenance(from); len(m) != 1 || !m[0].From.Equal(from) || !m[0].To.Equal(h.now) || len(got.Outages(from)) != 0 {
		t.Errorf("maintenance: %+v", got.Stretches)
	}
}

// Once older changes have gone, the outages before the oldest kept are not known.
func TestHistoryBeforeTheOldestChangeKept(t *testing.T) {
	s := &state{Status: StatusUp, FirstSeen: at("2026-11-01T08:00:00Z"), Days: []bucket{{Start: at("2026-11-01T00:00:00Z").Unix(), Up: 1}}}
	for i := range keepEvents {
		from := at("2026-11-29T00:00:00Z").Add(time.Duration(i) * 10 * time.Minute)
		s.addEvent(Event{At: from, Status: StatusDown, Previous: StatusUp})
		s.addEvent(Event{At: from.Add(time.Minute), Status: StatusUp, Previous: StatusDown})
	}
	h := history(t, s, "2026-11-30T12:59:00Z")
	if oldest := at("2026-11-29T00:00:00Z").Add(keepEvents / 2 * 10 * time.Minute); !h.Known.Equal(s.FirstSeen) || !h.Stretches[0].From.Equal(oldest) {
		t.Errorf("known %v, changes from %v", h.Known, h.Stretches[0].From)
	}
	if down := h.Outages(at("2026-11-01T00:00:00Z")); len(down) != keepEvents/2 {
		t.Errorf("%d outages in the changes kept", len(down))
	}
}

// The uptime over a day, a week and a month is the one lists and the monitor's page show.
func TestUptimeCoursesAreWhatThePageShows(t *testing.T) {
	h := newHarness(t, web(1), Monitor{ID: "seldom", Name: "Domain", Type: TypeRDAP, Target: "example.com", Interval: 86400})
	h.now = at("2026-11-30T12:20:00Z")
	s := newState(at("2026-08-01T08:00:00Z"))
	s.Status = StatusUp
	for d := range 122 { // from 1 August, each day down for as many minutes as its number
		s.Days = append(s.Days, bucket{Start: at("2026-08-01T00:00:00Z").AddDate(0, 0, d).Unix(), Up: 1440, UpTime: 86400 - 60*float64(d), DownTime: 60 * float64(d)})
	}
	s.Hours = hoursFrom(at("2026-11-28T13:00:00Z"), 48, map[int]float64{0: 60, 20: 15, 30: 30, 47: 6})
	s.Hours = slices.Delete(s.Hours, 40, 42) // no check from 5:00 to 7:00
	h.e.states["web"] = s
	seldom := newState(at("2026-11-20T08:00:00Z"))
	seldom.Status = StatusUp
	for d := range 11 {
		seldom.Days = append(seldom.Days, bucket{Start: at("2026-11-20T00:00:00Z").AddDate(0, 0, d).Unix(), Up: 1, UpTime: 86400})
		seldom.Hours = append(seldom.Hours, bucket{Start: at("2026-11-20T08:00:00Z").AddDate(0, 0, d).Unix(), Up: 1, UpTime: 86400})
	}
	h.e.states["seldom"] = seldom

	m := h.monitors[0]
	stats := h.e.Stats(m)
	for days, want := range map[int]*float64{1: stats.Uptime24h, 7: stats.Uptime7d, 30: stats.Uptime30d} {
		if got := h.e.UptimeCourses(h.monitors, days, h.now, time.Hour, 0)["web"].Value; got == nil || *got != *want {
			t.Errorf("over %d days: %v, on its page %v", days, got, *want)
		}
	}
	if list := h.e.Summary(m, 0).Uptime24h; *list != *stats.Uptime24h {
		t.Errorf("in the list %v, on its page %v", *list, *stats.Uptime24h)
	}

	value := func(v *float64) any {
		if v == nil {
			return "none"
		}
		return *v
	}
	near := func(what string, got *float64, want float64) {
		t.Helper()
		if (got == nil) != (want < 0) || got != nil && math.Abs(*got-want) > 1e-9 {
			t.Errorf("%s: %v, want %v (-1: none)", what, value(got), want)
		}
	}
	day := h.e.UptimeCourses(h.monitors, 1, h.now.Add(-24*time.Hour), 30*time.Minute, 48)["web"]
	near("the day before", day.Previous, 1-(60.0+15)/(24*60)) // the hours from 13:00 on the 28th to noon on the 29th
	near("two hours touched", day.Slots[13], 1-10.0/30)       // from 18:50: ten minutes up, and twenty of an hour half down
	near("no check then", day.Slots[34], -1)                  // from 5:20
	near("now", day.Slots[47], 1-2.0/30)
	week := h.e.UptimeCourses(h.monitors, 7, h.now.Add(-7*24*time.Hour), 3*time.Hour, 56)["web"]
	near("a day whose hours have gone", week.Slots[0], 1-114.0/1440) // the 23rd is the 114th after 1 August
	near("three hours of the last two days", week.Slots[55], 1-2.0/180)
	near("before the first result", h.e.UptimeCourses(h.monitors, 30, at("2026-07-30T00:00:00Z"), 12*time.Hour, 1)["web"].Slots[0], -1)
	near("checked once a day", h.e.UptimeCourses(h.monitors, 1, h.now.Add(-24*time.Hour), 30*time.Minute, 48)["seldom"].Slots[3], 1)
	if got := h.e.UptimeCourses([]Monitor{{ID: "never"}}, 1, h.now, time.Hour, 2)["never"]; got.Value != nil || got.Previous != nil || len(got.Slots) != 2 || got.Slots[0] != nil {
		t.Errorf("never checked: %+v", got)
	}
}

func TestHistoryAfterItsRecordWasCleared(t *testing.T) {
	s := &state{Status: StatusDown, Since: at("2026-11-30T03:00:00Z"), Reason: "dns", FirstSeen: at("2026-10-01T00:00:00Z"), Beats: []Beat{{At: at("2026-11-30T11:00:00Z")}}}
	h := history(t, s, "2026-11-30T12:00:00Z")
	if down := h.Outages(at("2026-11-29T00:00:00Z")); len(down) != 1 || !down[0].From.Equal(s.Since) || down[0].Reason != "dns" || !down[0].To.IsZero() {
		t.Errorf("down still, since 03:00: %+v", down)
	}
	if !h.Known.Equal(s.Since) {
		t.Errorf("known since %v", h.Known)
	}
}

func TestQuietLocations(t *testing.T) {
	h := newHarness(t, web(1), Monitor{ID: "job", Name: "Job", Type: TypePush})
	h.check("web", map[string]bool{"us": true, "de": true})
	seen := h.now
	h.now = h.now.Add(4 * time.Minute)
	h.check("web", map[string]bool{"us": true})
	if q := h.e.Quiet(h.monitors); len(q) != 0 {
		t.Errorf("five minutes are not enough: %v", q)
	}
	h.check("web", map[string]bool{"us": true})
	q := h.e.Quiet(h.monitors)
	if len(q) != 1 || !q["de"].Equal(seen) { // sg and cn never reported
		t.Errorf("quiet: %v", q)
	}
}
