package monitor

import (
	"slices"
	"time"
)

// Stretch is a time a monitor was in one state, as its changes of state say, and why. To is zero while
// it lasts.
type Stretch struct {
	From, To time.Time
	Status   string
	Reason   string
}

// History is what Beacon keeps of a monitor's states: Stretches from the oldest change it still has (it
// keeps the last 100) to now, one after the other, the oldest first. Known is when the first result or
// change it knows of fell, zero while there is none; it is before the first stretch once older changes
// have gone. The expiries are those its latest checks saw, zero for none.
type History struct {
	Status                   string
	Known                    time.Time
	Stretches                []Stretch
	CertExpiry, DomainExpiry time.Time
}

// Histories are the histories of the monitors, by id.
func (e *Evaluator) Histories(ms []Monitor) map[string]History {
	now := e.d.Now()
	out := make(map[string]History, len(ms))
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, m := range ms {
		if s := e.states[m.ID]; s != nil {
			out[m.ID] = s.history(now)
		} else {
			out[m.ID] = History{Status: StatusUnknown}
		}
	}
	return out
}

func (s *state) history(now time.Time) History {
	h := History{Status: s.Status, Known: s.known()}
	if h.Status == "" {
		h.Status = StatusUnknown
	}
	h.CertExpiry, h.DomainExpiry = s.expiries(now)
	h.Stretches = s.stretches(h.Known)
	if len(h.Stretches) > 0 && (h.Known.IsZero() || h.Stretches[0].From.Before(h.Known)) {
		h.Known = h.Stretches[0].From
	}
	return h
}

// known is when the first result or change of the monitor that Beacon knows of fell; zero for none. A
// first hour or day of counts says it no closer than its start, unless the monitor was first seen in it.
func (s *state) known() time.Time {
	var first time.Time
	earlier := func(t time.Time) {
		if first.IsZero() || t.Before(first) {
			first = t
		}
	}
	if len(s.Events) > 0 {
		earlier(s.Events[0].At)
		if p := s.Events[0].Previous; p == StatusUnknown || p == "" {
			return first // nothing was known before it
		}
	}
	if len(s.Beats) > 0 {
		earlier(s.Beats[0].At)
	}
	for _, b := range []struct {
		list []bucket
		size time.Duration
	}{{s.Hours, time.Hour}, {s.Days, 24 * time.Hour}} {
		if len(b.list) == 0 {
			continue
		}
		start := time.Unix(b.list[0].Start, 0).UTC()
		end := start.Add(b.size)
		switch {
		case !s.FirstSeen.Before(start) && s.FirstSeen.Before(end):
			earlier(s.FirstSeen)
		case first.IsZero() || !first.Before(end):
			earlier(start)
		case b.size == 24*time.Hour && len(s.Hours) >= keepHours:
			earlier(start) // the day's first hours have gone
		}
	}
	return first
}

// stretches turns the changes of state into the times between them, from known (or the oldest change,
// once older ones have gone) to now.
func (s *state) stretches(known time.Time) []Stretch {
	var out []Stretch
	add := func(x Stretch) {
		if x.To.IsZero() || x.To.After(x.From) {
			out = append(out, x)
		}
	}
	if len(s.Events) == 0 {
		// it never changed since its first result, or its record was cleared: its state now
		if down := s.outage(); down != nil && !down.Since.IsZero() {
			return []Stretch{{From: down.Since, Status: down.Status, Reason: down.Reason}}
		}
		from := known
		if from.IsZero() {
			from = s.Since
		}
		if from.IsZero() || s.Status == StatusUnknown {
			return nil
		}
		return []Stretch{{From: from, Status: s.Status, Reason: s.Reason}}
	}
	if first := s.Events[0]; len(s.Events) < keepEvents && known.Before(first.At) && first.Previous != "" {
		add(Stretch{From: known, To: first.At, Status: first.Previous})
	}
	for i, ev := range s.Events {
		x := Stretch{From: ev.At, Status: ev.Status, Reason: ev.Reason}
		// A retry is not recorded, nor, before Beacon kept what it interrupted, was a recovery by way of
		// one: the state the next change left (or the one it is in now) says that it had left this one,
		// and since when.
		then, since := "", time.Time{}
		if i+1 < len(s.Events) {
			next := s.Events[i+1]
			x.To = next.At
			if next.Previous != ev.Status && next.DurationSeconds > 0 {
				then, since = next.Previous, next.At.Add(-time.Duration(next.DurationSeconds*float64(time.Second)))
			}
		} else if s.Status != ev.Status && s.outage() == nil {
			then, since = s.Status, s.Since
		}
		if then == "" || since.Before(ev.At) {
			add(x)
			continue
		}
		end := x.To
		x.To = since
		add(x)
		add(Stretch{From: since, To: end, Status: then})
	}
	return out
}

// Outages are the stretches the monitor was down that lasted into, or began in, the time since from.
func (h History) Outages(from time.Time) []Stretch { return h.in(StatusDown, from) }

// Maintenance are the stretches it was under maintenance since from.
func (h History) Maintenance(from time.Time) []Stretch { return h.in(StatusMaintenance, from) }

func (h History) in(status string, from time.Time) []Stretch {
	var out []Stretch
	for _, x := range h.Stretches {
		if x.Status == status && (x.To.IsZero() || x.To.After(from)) {
			out = append(out, x)
		}
	}
	return out
}

// Quiet are the probe locations that stopped reporting, with when each one's last result came: none
// within three intervals of the quickest monitor it checks, and five minutes. A location that never
// reported, or checks nothing, is not one. ms are the monitors that are not paused.
func (e *Evaluator) Quiet(ms []Monitor) map[string]time.Time {
	now, locs := e.d.Now(), e.locations()
	last, every := map[string]time.Time{}, map[string]time.Duration{}
	e.mu.Lock()
	for _, m := range ms {
		if !m.Probes() {
			continue
		}
		for id := range locs {
			if !m.CheckedFrom(id, locs) {
				continue
			}
			if d, ok := every[id]; !ok || m.every() < d {
				every[id] = m.every()
			}
			if s := e.states[m.ID]; s != nil && s.Locations[id] != nil && s.Locations[id].At.After(last[id]) {
				last[id] = s.Locations[id].At
			}
		}
	}
	e.mu.Unlock()
	out := map[string]time.Time{}
	for id, at := range last {
		if now.Sub(at) > max(3*every[id], 5*time.Minute) {
			out[id] = at
		}
	}
	return out
}

// UptimeCourse is a monitor's uptime over a number of days, over as many before them, and in each slot of
// time asked for, as shares from 0 to 1; nil where nothing was counted.
type UptimeCourse struct {
	Value, Previous *float64
	Slots           []*float64
}

// UptimeCourses are the monitors' uptime over the last days, by id. Value is what Uptime answers for them,
// which lists and the monitor's own page show: the hourly counts of a day, or the daily counts of as many
// whole days, today's included. Previous is the same of the hours or days just before. Slots are n of
// width from start on, by the same counts: a slot shorter than an hour or a day has the uptime of the hour
// it is in, or of the day where the hours have gone.
func (e *Evaluator) UptimeCourses(ms []Monitor, days int, start time.Time, width time.Duration, n int) map[string]UptimeCourse {
	now := e.d.Now()
	out := make(map[string]UptimeCourse, len(ms))
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, m := range ms {
		c := UptimeCourse{Slots: make([]*float64, n)}
		if s := e.states[m.ID]; s != nil {
			from, hourly := uptimeFrom(now, time.Duration(days)*24*time.Hour)
			if share, _, ok := s.uptime(from, time.Time{}, hourly, m.every()); ok {
				c.Value = fp(share)
			}
			if share, _, ok := s.uptime(from.AddDate(0, 0, -days), from, hourly, m.every()); ok {
				c.Previous = fp(share)
			}
			s.slots(c.Slots, start, width, m.every(), now)
		}
		out[m.ID] = c
	}
	return out
}

// slots fills each slot of width from start on with the uptime counted in the hours it touches, by how
// much of it each has, or in the days for the time before the hours kept.
func (s *state) slots(out []*float64, start time.Time, width, every time.Duration, now time.Time) {
	hours := now.Add(-keepHours * time.Hour)
	if len(s.Hours) > 0 {
		if first := time.Unix(s.Hours[0].Start, 0); first.After(hours) {
			hours = first
		}
	}
	known := s.known()
	for i := range out {
		from := start.Add(time.Duration(i) * width)
		to := from.Add(width)
		if known.IsZero() || !to.After(known) {
			continue // the day it was first seen in says nothing of the time before
		}
		share, ok := 0.0, false
		if !from.Before(hours) {
			share, ok = shareOf(s.Hours, time.Hour, from, to, every)
		}
		if !ok && (from.Before(hours) || 2*every > time.Hour) { // one checked too seldom to have a check in every hour
			share, ok = shareOf(s.Days, 24*time.Hour, from, to, every)
		}
		if ok {
			out[i] = fp(share)
		}
	}
}

// shareOf is the uptime from from to to by the buckets of size it touches.
func shareOf(list []bucket, size time.Duration, from, to time.Time, every time.Duration) (float64, bool) {
	up, down := 0.0, 0.0
	// the first bucket that ends after from
	at, _ := slices.BinarySearchFunc(list, from, func(b bucket, t time.Time) int {
		if !time.Unix(b.Start, 0).Add(size).After(t) {
			return -1
		}
		return 1
	})
	for _, b := range list[at:] {
		start := time.Unix(b.Start, 0)
		if !start.Before(to) {
			break
		}
		part := float64(min(to.Sub(start), size)-max(from.Sub(start), 0)) / float64(size)
		u, d := b.times(every)
		up, down = up+u*part, down+d*part
	}
	if up+down == 0 {
		return 0, false
	}
	return up / (up + down), true
}
