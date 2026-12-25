package status

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

// publicPrefix marks a note for the public: on a page with notes: public (the default), only the notes
// that begin with it are its incidents' updates.
const publicPrefix = "public:"

// componentsOf are the names of the page's components that any of svcs backs.
func componentsOf(p *Page, svcs []string) []string {
	var out []string
	for _, c := range p.Components {
		if slices.ContainsFunc(c.services, func(s string) bool { return slices.Contains(svcs, s) }) {
			out = append(out, c.Name)
		}
	}
	return out
}

func (p *Page) servicesOf(names []string) []string {
	var out []string
	for _, c := range p.Components {
		if slices.Contains(names, c.Name) {
			out = append(out, c.services...)
		}
	}
	return out
}

func (p *Page) titles(names []string, l i18n.Lang) string {
	var out string
	for _, c := range p.Components {
		if !slices.Contains(names, c.Name) {
			continue
		}
		if out == "" {
			out = c.Title
		} else {
			out = i18n.T(l, "%s, %s", out, c.Title)
		}
	}
	return out
}

// incidents are the alert groups on the page's components that the page counts (its alerts), as far
// back as the history reaches: the active ones first, then the newest.
func (s *Service) incidents(def catalog.StatusPage, p *Page, l i18n.Lang, now time.Time) []Incident {
	if s.d.Store == nil {
		return []Incident{}
	}
	return s.incidentsFrom(def, p, l, now, s.d.Store.Incidents())
}

func (s *Service) incidentsFrom(def catalog.StatusPage, p *Page, l i18n.Lang, now time.Time, records []store.Incident) []Incident {
	oldest := dayStart(now, s.d.Location, Days-1)
	alerts := def.IncidentAlerts()
	st := s.d.Config.State()
	out := []Incident{}
	for _, rec := range records {
		if !slices.Contains(alerts, rec.AlertName) {
			continue
		}
		comps := componentsOf(p, rec.Services)
		if len(comps) == 0 {
			continue
		}
		active := rec.Status == "firing" && slices.ContainsFunc(rec.Firing, func(svc string) bool { return slices.Contains(p.servicesOf(comps), svc) })
		in := Incident{ID: rec.ID, Status: "resolved", Impact: Degraded, Components: comps, Started: rec.StartsAt.UTC(), URL: s.URL(def, "incidents/"+rec.ID)}
		if rec.AlertName == "ServiceDown" {
			in.Impact = Down
		}
		if active {
			in.Status = "active"
		} else if !rec.ResolvedAt.IsZero() {
			t := rec.ResolvedAt.UTC()
			in.Resolved = &t
		}
		if in.Resolved != nil && in.Resolved.Before(oldest) {
			continue
		}
		if in.Impact == Down {
			in.Title = i18n.T(l, "Outage: %s", p.titles(comps, l))
		} else {
			in.Title = i18n.T(l, "Partial outage: %s", p.titles(comps, l))
		}
		in.Updates = updates(def, rec, in, l, foundBy(st, rec.Services))
		out = append(out, in)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Status == "active") != (out[j].Status == "active") {
			return out[i].Status == "active"
		}
		if out[i].Started.Equal(out[j].Started) {
			return out[i].ID < out[j].ID
		}
		return out[i].Started.After(out[j].Started)
	})
	return out
}

// What found an incident, so that its updates say what is true of it: the probes' agreement, a push
// monitor's job (reported to, from no location), or a group's monitors (it follows them).
const (
	byProbes = iota
	byJob
	byParts
)

// foundBy is what found an incident on svcs: a job when every one is a push monitor, its parts when every
// one is a group, the probes otherwise.
func foundBy(st *configdb.State, svcs []string) int {
	by := byProbes
	for i, svc := range svcs {
		m, _ := st.Monitor(svc)
		k := byProbes
		switch m.Type {
		case monitor.TypePush:
			k = byJob
		case monitor.TypeGroup:
			k = byParts
		}
		if i > 0 && k != by {
			return byProbes
		}
		by = k
	}
	return by
}

// updates are an incident's steps, the newest first: when it was found (by), when someone took it on,
// the notes the page publishes, and when it resolved.
func updates(def catalog.StatusPage, rec store.Incident, in Incident, l i18n.Lang, by int) []Update {
	var out []Update
	detected, recovered := i18n.T(l, "The probes see it failing from some of their locations."), i18n.T(l, "The probes see it working again.")
	switch {
	case by == byJob:
		detected, recovered = i18n.T(l, "Its scheduled job has not reported in time, or reported a failure."), i18n.T(l, "Its scheduled job reports in again.")
	case by == byParts:
		detected, recovered = i18n.T(l, "At least one of its parts is failing."), i18n.T(l, "Its parts work again.")
	case in.Impact == Down:
		detected = i18n.T(l, "The probes see it failing from at least half of their locations.")
	}
	out = append(out, Update{At: rec.StartsAt.UTC(), Kind: "detected", Text: detected})
	if !rec.AckedAt.IsZero() {
		out = append(out, Update{At: rec.AckedAt.UTC(), Kind: "acknowledged", Text: i18n.T(l, "We are looking into it.")})
	}
	for _, n := range rec.Notes {
		text, marked := strings.TrimSpace(n.Text), false
		if len(text) >= len(publicPrefix) && strings.EqualFold(text[:len(publicPrefix)], publicPrefix) {
			text, marked = strings.TrimSpace(text[len(publicPrefix):]), true
		}
		if text == "" || (!marked && !def.AllNotes()) {
			continue
		}
		by := "person"
		if n.Agent {
			by = "agent"
		}
		out = append(out, Update{At: n.At.UTC(), Kind: "note", Text: text, By: by})
	}
	if in.Resolved != nil {
		out = append(out, Update{At: *in.Resolved, Kind: "resolved", Text: recovered})
	}
	// the oldest first, steps at the same time in the order they were taken; then turned round
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	slices.Reverse(out)
	return out
}

// window is a maintenance window on the page, with when it covers. A person's window covers what happens
// meanwhile (covers): the component shows maintenance, not an outage, and its minutes count for nothing.
// An agent's is announced alone: what the probes and the alerts say still shows.
// One that is unlisted only marks the history: what a window covered before it was changed while in force,
// or, at times, when recurring maintenance was in force, of which only the latest are listed.
type window struct {
	Window
	start, end time.Time
	times      []store.MaintenanceTime
	covers     bool
	unlisted   bool
}

// during are the times between from and to that the window was in force.
func (w *window) during(from, to time.Time) []store.MaintenanceTime {
	if !w.start.Before(to) || !w.end.After(from) {
		return nil
	}
	if w.times == nil {
		return []store.MaintenanceTime{{From: w.start, To: w.end}}
	}
	lo := sort.Search(len(w.times), func(i int) bool { return w.times[i].To.After(from) })
	hi := sort.Search(len(w.times), func(i int) bool { return !w.times[i].From.Before(to) })
	return w.times[lo:max(lo, hi)]
}

// maxPastTimes is how many of its times that ended recurring maintenance is listed with.
const maxPastTimes = 10

// windows are the maintenance windows on the page's components, as far back as the history reaches: the
// active ones, then those to come (the soonest first), then those that ended (the latest first). They
// are the windows planned through Beacon, and the silences people made whose comment begins with
// "maintenance:" (an agent's silence mutes nothing, and is no window).
func (s *Service) windows(p *Page, now time.Time, source store.MaintenanceSnapshot) []window {
	oldest := dayStart(now, s.d.Location, Days-1)
	var out []window
	add := func(id, title, desc string, comps []string, start, end time.Time, covers, open bool) bool {
		if len(comps) == 0 || end.Before(oldest) || !end.After(start) {
			return false
		}
		w := window{Window: Window{ID: id, Title: title, Description: desc, Components: comps, Starts: start.UTC(), Ends: end.UTC(), UntilEnded: open},
			start: start, end: end, covers: covers}
		switch {
		case now.Before(start):
			w.Status = "scheduled"
		case now.Before(end):
			w.Status = "active"
		default:
			w.Status = "completed"
		}
		out = append(out, w)
		return true
	}
	occurrence := func(m *store.Maintenance, start time.Time) string {
		return m.ID + "-" + start.UTC().Format("20060102T1504Z")
	}
	// recurred adds the times that recurring maintenance was in force to the history, and names those that
	// may be listed.
	recurred := func(past []window, m *store.Maintenance, title string, comps []string, times []store.MaintenanceTime, covers bool) []window {
		if len(comps) == 0 || len(times) == 0 {
			return past
		}
		out = append(out, window{Window: Window{Components: comps, Status: "completed"}, start: times[0].From, end: times[len(times)-1].To,
			times: times, covers: covers, unlisted: true})
		for _, x := range times[max(0, len(times)-maxPastTimes):] {
			past = append(past, window{Window: Window{Title: title, Components: comps, occurrence: occurrence(m, x.From)}, start: x.From, end: x.To, covers: covers})
		}
		return past
	}
	planned := map[string]bool{}
	for i := range source.Windows {
		m := &source.Windows[i]
		var past []window
		for _, id := range m.Silences {
			planned[id] = true
		}
		for _, c := range m.Covered {
			comps := componentsOf(p, c.Services)
			switch {
			case len(comps) == 0 || !c.To.After(oldest):
			case c.Schedule != nil:
				if named := recurred(past, m, c.Title, comps, c.Times(oldest), !c.ByAgent); c.Title != "" { // without one: what was a person's of the one before
					past = named
				}
			default:
				out = append(out, window{Window: Window{Components: comps, Status: "completed"}, start: c.From, end: c.To, covers: !c.ByAgent, unlisted: true})
			}
		}
		listed := len(out)
		switch {
		case m.Cancelled:
		case m.Schedule != nil && m.Schedule.Strategy != store.MaintenanceManual: // recurring: the times it was, and the occurrence now or the next one
			comps, from, to := componentsOf(p, m.Services), oldest, now
			start, end, ok := m.Occurrence(now)
			if ok && start.Before(now) {
				to = start
			}
			if m.CoversFrom.After(from) {
				from = m.CoversFrom
			}
			past = recurred(past, m, m.Title, comps, m.Times(from, to), !m.ByAgent)
			listed = len(out)
			if ok && add(m.ID, m.Title, m.Description, comps, start, end, !m.ByAgent, false) {
				out[listed].occurrence = occurrence(m, start)
			}
		default: // one window; manual maintenance's lasts until it is ended, and is then listed as one that ended
			open := m.Schedule != nil && m.Ended.IsZero()
			add(m.ID, m.Title, m.Description, componentsOf(p, m.Services), m.StartsAt, m.End(), !m.ByAgent, open)
		}
		if len(out) > listed && m.CoversFrom.After(out[listed].start) { // changed in force: these monitors since then
			out[listed].start = m.CoversFrom
		}
		if m.ByAgent && m.Quiet != nil { // what is a person's of it covers, until now
			from, to := m.Quiet.From, m.Quiet.To
			for _, t := range []time.Time{oldest, m.CoversFrom} {
				if t.After(from) {
					from = t
				}
			}
			if soon := now.Add(time.Minute); soon.Before(to) {
				to = soon
			}
			comps := componentsOf(p, m.Quiet.Services)
			if times := m.Times(from, to); len(comps) > 0 && len(times) > 0 {
				w := window{Window: Window{Components: comps, Status: "completed"}, start: times[0].From, end: times[len(times)-1].To, times: times, covers: true, unlisted: true}
				if !now.Before(times[len(times)-1].From) && now.Before(w.end) {
					w.Status = "active"
				}
				out = append(out, w)
			}
		}
		sort.SliceStable(past, func(a, b int) bool { return past[a].start.After(past[b].start) })
		for _, w := range past[:min(len(past), maxPastTimes)] {
			if add(w.occurrence, w.Title, m.Description, w.Components, w.start, w.end, w.covers, false) {
				out[len(out)-1].occurrence = w.occurrence
			}
		}
	}
	for _, sil := range source.Silences {
		c := strings.TrimSpace(sil.Comment)
		if planned[sil.ID] || sil.ByAgent || len(c) < len(bridge.MaintenancePrefix) || !strings.EqualFold(c[:len(bridge.MaintenancePrefix)], bridge.MaintenancePrefix) {
			continue
		}
		var comps []string
		for _, cm := range p.Components {
			if slices.ContainsFunc(cm.services, func(svc string) bool { return coversService(sil, svc) }) {
				comps = append(comps, cm.Name)
			}
		}
		add("s-"+sil.ID, strings.TrimSpace(c[len(bridge.MaintenancePrefix):]), "", comps, sil.StartsAt, sil.EndsAt, true, false)
	}
	order := map[string]int{"active": 0, "scheduled": 1, "completed": 2}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if order[a.Status] != order[b.Status] {
			return order[a.Status] < order[b.Status]
		}
		if a.Status == "scheduled" {
			return a.start.Before(b.start)
		}
		return a.start.After(b.start)
	})
	return out
}

// coversService reports whether a silence's matchers on the service label all match svc; a silence
// without one covers no service on a page.
func coversService(s store.SilenceRecord, svc string) bool {
	n := 0
	for _, m := range s.Matchers {
		if m.Name != "service" {
			continue
		}
		n++
		if !m.Matches(svc) {
			return false
		}
	}
	return n > 0
}

// A minute of a maintenance window: announced (an agent's window), or covered (a person's).
const (
	announced byte = 1
	covered   byte = 2
)

// days is a component's history, the oldest day first, its availability over all of it, and its last
// RecentMinutes one by one.
func (s *Service) days(c *Component, incidents []Incident, windows []window, now time.Time) ([]Day, *float64, []Minute) {
	loc := s.d.Location
	out := make([]Day, 0, Days)
	var allData, allDown int
	recentTo := now.Truncate(time.Minute).Add(-time.Minute)
	recentFrom := recentTo.Add(-RecentMinutes * time.Minute)
	recent := make([]Minute, 0, RecentMinutes)
	for d := Days - 1; d >= 0; d-- {
		start, end := dayStart(now, loc, d), dayStart(now, loc, d-1)
		n := min(minutesPerDay, int(end.Sub(start)/time.Minute))
		if now.Before(end) {
			n = min(n, int(now.Sub(start)/time.Minute))
		}
		day := Day{Date: start.Format(time.DateOnly)}
		maint := make([]byte, minutesPerDay) // announced, or covered by a person's window
		inc := make([]byte, minutesPerDay)
		cover := func(from, to time.Time, f func(i int)) {
			lo := max(0, int(from.Sub(start)/time.Minute))
			hi := min(n, int((to.Sub(start)+time.Minute-1)/time.Minute))
			for i := lo; i < hi; i++ {
				f(i)
			}
		}
		for _, w := range windows {
			if !slices.Contains(w.Components, c.Name) {
				continue
			}
			level := announced
			if w.covers {
				level = covered
			}
			for _, x := range w.during(start, end) {
				cover(x.From, x.To, func(i int) { maint[i] = max(maint[i], level) })
			}
		}
		for _, in := range incidents {
			to := now
			if in.Resolved != nil {
				to = *in.Resolved
			}
			if !slices.Contains(in.Components, c.Name) || !in.Started.Before(end) || !to.After(start) {
				continue
			}
			day.Incidents = append(day.Incidents, in.ID)
			m := minDegraded
			if in.Impact == Down {
				m = minDown
			}
			cover(in.Started, to, func(i int) { inc[i] = max(inc[i], m) })
		}
		mins := make([][]byte, 0, len(c.services))
		for _, svc := range c.services {
			if m := s.hist.minutes(start, svc); m != nil {
				mins = append(mins, m)
			}
		}
		var data, down, degraded, maintained int
		var incDown, incDegraded bool
		for i := range n {
			if maint[i] != 0 {
				maintained++
			}
			m := minNone
			if maint[i] != covered {
				m = inc[i]
				incDown = incDown || m == minDown
				incDegraded = incDegraded || m == minDegraded
				for _, ms := range mins {
					m = max(m, ms[i])
				}
				switch m {
				case minDown:
					down++
				case minDegraded:
					degraded++
				}
				if m != minNone {
					data++
				}
			}
			if at := start.Add(time.Duration(i) * time.Minute); !at.Before(recentFrom) && at.Before(recentTo) {
				recent = append(recent, Minute{At: at.UTC(), Status: minuteStatus(m, maint[i])})
			}
		}
		day.DownMinutes, day.DegradedMinutes, day.Maintenance = down, degraded, maintained > 0
		day.Availability = pct(data-down, data)
		switch {
		case down >= 2 || incDown:
			day.Status = Down
		case down+degraded >= 2 || incDegraded:
			day.Status = Degraded
		case maintained > 0:
			day.Status = Maintenance
		case data > 0:
			day.Status = Operational
		default:
			day.Status = NoData
		}
		allData += data
		allDown += down
		out = append(out, day)
	}
	return out, pct(allData-allDown, allData), recent
}

// minuteStatus is a minute's state, from what the probes or Beacon's judgement and the incidents said of
// it (m) and the maintenance over it (maint): as a day's, without the two minutes a day needs.
func minuteStatus(m, maint byte) string {
	switch {
	case m == minDown:
		return Down
	case m == minDegraded:
		return Degraded
	case maint != 0:
		return Maintenance
	case m == minOK:
		return Operational
	}
	return NoData
}
