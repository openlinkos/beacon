package monitor

import (
	"cmp"
	"maps"
	"slices"
	"time"
)

// Summary is a monitor's state as lists show it.
type Summary struct {
	Status string     `json:"status"`
	Since  *time.Time `json:"since,omitempty"`
	Reason string     `json:"reason,omitempty"`
	Facts
	Failing    []string   `json:"failing,omitempty"` // locations (or, for a group, monitors) failing
	LastCheck  *time.Time `json:"last_check,omitempty"`
	LatencyMS  *float64   `json:"latency_ms,omitempty"` // the last passing check's
	Uptime24h  *float64   `json:"uptime_24h,omitempty"` // a share, 0 to 1
	CertDays   *int       `json:"cert_days_left,omitempty"`
	DomainDays *int       `json:"domain_days_left,omitempty"`
	// Beats are the latest checks, the oldest first, when asked for.
	Beats []Beat `json:"beats,omitempty"`
}

// Stats are a monitor's figures for its page.
type Stats struct {
	Uptime24h          *float64   `json:"uptime_24h,omitempty"`
	Uptime7d           *float64   `json:"uptime_7d,omitempty"`
	Uptime30d          *float64   `json:"uptime_30d,omitempty"`
	Uptime1y           *float64   `json:"uptime_1y,omitempty"`
	AvgLatency24hMS    *float64   `json:"avg_latency_24h_ms,omitempty"`
	LatencyMS          *float64   `json:"latency_ms,omitempty"`
	CertExpiresAt      *time.Time `json:"cert_expires_at,omitempty"`
	CertDaysLeft       *int       `json:"cert_days_left,omitempty"`
	DomainExpiresAt    *time.Time `json:"domain_expires_at,omitempty"`
	DomainDaysLeft     *int       `json:"domain_days_left,omitempty"`
	Checks24h          int        `json:"checks_24h"`
	DownChecks24h      int        `json:"down_checks_24h"`
	LastPush           *time.Time `json:"last_push,omitempty"`
	UptimeSource       string     `json:"uptime_source"`
	DailyUptime        []DayShare `json:"daily_uptime,omitempty"` // the last 90 days, the oldest first
	HourlyLatencyMS    []Point    `json:"hourly_latency_ms,omitempty"`
	ExpectedLocations  int        `json:"expected_locations"`
	ReportingLocations int        `json:"reporting_locations"`
}

// DayShare is one day's uptime.
type DayShare struct {
	Day    string  `json:"day"` // YYYY-MM-DD, UTC
	Uptime float64 `json:"uptime"`
	Checks int     `json:"checks"`
}

// Point is a value at a time.
type Point struct {
	At    time.Time `json:"at"`
	Value float64   `json:"value"`
}

// LocationState is one location's latest result of a monitor; a push monitor's is its last push
// (Location ""), with what its job said (Message).
type LocationState struct {
	Location  string     `json:"location"`
	Status    string     `json:"status"` // up, down, pending (failing within the retries), stale
	At        *time.Time `json:"at,omitempty"`
	LatencyMS *float64   `json:"latency_ms,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	Facts
	Message    string     `json:"message,omitempty"`
	HTTPStatus int        `json:"http_status,omitempty"`
	Failures   int        `json:"failures,omitempty"`
	CertExpiry *time.Time `json:"cert_expires_at,omitempty"`
}

func tp(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func fp(v float64) *float64 { return &v }

// Summary is the monitor's state; beats asks for that many of the latest checks.
func (e *Evaluator) Summary(m Monitor, beats int) Summary {
	now := e.d.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.summary(m, e.states[m.ID], beats, now)
}

// Summaries are every monitor's states, by id.
func (e *Evaluator) Summaries(ms []Monitor, beats int) map[string]Summary {
	now := e.d.Now()
	out := make(map[string]Summary, len(ms))
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, m := range ms {
		out[m.ID] = e.summary(m, e.states[m.ID], beats, now)
	}
	return out
}

func (e *Evaluator) summary(m Monitor, s *state, beats int, now time.Time) Summary {
	if m.Paused {
		out := Summary{Status: StatusPaused}
		if s != nil {
			out.Beats = lastBeats(s, beats)
		}
		return out
	}
	if s == nil {
		return Summary{Status: StatusUnknown}
	}
	out := Summary{Status: s.Status, Since: tp(s.Since), Reason: s.Reason, Facts: s.Facts, Failing: slices.Clone(s.Failing), Beats: lastBeats(s, beats)}
	if out.Status == "" {
		out.Status = StatusUnknown
	}
	if n := len(s.Beats); n > 0 {
		out.LastCheck = tp(s.Beats[n-1].At)
		for i := n - 1; i >= 0; i-- {
			if b := s.Beats[i]; b.OK && b.LatencyMS != nil {
				out.LatencyMS = fp(*b.LatencyMS)
				break
			}
		}
	}
	if share, _, ok := s.uptime(now.Add(-24*time.Hour), time.Time{}, true, m.every()); ok {
		out.Uptime24h = fp(share)
	}
	cert, domain := s.expiries(now)
	if !cert.IsZero() {
		d := int(cert.Sub(now).Hours() / 24)
		out.CertDays = &d
	}
	if !domain.IsZero() {
		d := int(domain.Sub(now).Hours() / 24)
		out.DomainDays = &d
	}
	return out
}

func lastBeats(s *state, n int) []Beat {
	if n <= 0 || len(s.Beats) == 0 {
		return nil
	}
	return slices.Clone(s.Beats[max(len(s.Beats)-n, 0):])
}

// MaxUptimeWindow is the longest window Uptime answers for: the daily counts are kept for 400 days.
const MaxUptimeWindow = 365 * 24 * time.Hour

// Uptime is the monitor's share of passing checks and its average response time over the window d, up
// to MaxUptimeWindow: from the hourly counts within two days, and beyond that from the daily counts of
// as many whole days, today's included. ok is false while there is nothing counted in it.
func (e *Evaluator) Uptime(m Monitor, d time.Duration) (share, latencyMS float64, ok bool) {
	if d <= 0 || d > MaxUptimeWindow {
		return 0, 0, false
	}
	now := e.d.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.states[m.ID]
	if s == nil {
		return 0, 0, false
	}
	from, hourly := uptimeFrom(now, d)
	return s.uptime(from, time.Time{}, hourly, m.every())
}

// uptimeFrom is from when the counts of the window d before now are added up, and whether they are the
// hourly ones: those are kept for two days.
func uptimeFrom(now time.Time, d time.Duration) (from time.Time, hourly bool) {
	if d <= 48*time.Hour {
		return now.Add(-d), true
	}
	days := int((d + 24*time.Hour - 1) / (24 * time.Hour))
	today := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	return today.AddDate(0, 0, -(days - 1)), false
}

// ClearStats forgets what Beacon counted of a monitor: its latest checks, its hourly and daily uptime and
// response times, and its changes of state, and stores that at once. Its state now, each location's
// latest result and its alerts stay, so that clearing pages nobody and resolves nothing. It reports
// whether there was anything to clear.
func (e *Evaluator) ClearStats(id string) bool {
	e.mu.Lock()
	s := e.states[id]
	if s != nil {
		s.Beats, s.Events, s.Hours, s.Days = nil, nil, nil, nil
		e.dirty[id] = true
	}
	e.mu.Unlock()
	if s != nil {
		e.Flush()
	}
	return s != nil
}

// Heartbeats are the monitor's latest checks, the newest first, at most limit; with location, only
// that location's.
func (e *Evaluator) Heartbeats(id, location string, limit int) []Beat {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.states[id]
	out := []Beat{}
	if s == nil {
		return out
	}
	for i := len(s.Beats) - 1; i >= 0 && len(out) < limit; i-- {
		if location == "" || s.Beats[i].Location == location {
			out = append(out, s.Beats[i])
		}
	}
	return out
}

// Events are the monitor's changes of state, the newest first, at most limit.
func (e *Evaluator) Events(id string, limit int) []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []Event{}
	if s := e.states[id]; s != nil {
		for i := len(s.Events) - 1; i >= 0 && len(out) < limit; i-- {
			out = append(out, s.Events[i])
		}
	}
	return out
}

// RecentEvents are the changes of every monitor since from, the newest first (at the same moment, the
// one recorded later first), at most limit, each with its monitor's id.
func (e *Evaluator) RecentEvents(from time.Time, limit int) []MonitorEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []MonitorEvent
	for _, id := range slices.Sorted(maps.Keys(e.states)) {
		evs := e.states[id].Events
		for i := len(evs) - 1; i >= 0; i-- {
			if !evs[i].At.Before(from) {
				out = append(out, MonitorEvent{Monitor: id, Event: evs[i]})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b MonitorEvent) int { return cmp.Or(b.At.Compare(a.At), cmp.Compare(b.Seq, a.Seq)) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// MonitorEvent is an event with its monitor.
type MonitorEvent struct {
	Monitor string `json:"monitor"`
	Event
}

// Locations are the monitor's locations' latest results, by location id.
func (e *Evaluator) Locations(m Monitor) []LocationState {
	now := e.d.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []LocationState{}
	s := e.states[m.ID]
	if s == nil {
		return out
	}
	for _, id := range slices.Sorted(maps.Keys(s.Locations)) {
		l := s.Locations[id]
		st := StatusUp
		switch {
		case now.Sub(l.At) > m.staleAfter() && m.Type != TypePush:
			st = StatusStale
		case l.Failures > m.Retries:
			st = StatusDown
		case l.Failures > 0:
			st = StatusPending
		}
		ls := LocationState{Location: id, Status: st, At: tp(l.At), Reason: l.Reason, Message: l.Message, HTTPStatus: l.HTTPStatus,
			Failures: l.Failures, CertExpiry: tp(l.CertExpiry)}
		if !l.OK {
			ls.Facts = m.facts(l)
		}
		if l.LatencyMS > 0 {
			ls.LatencyMS = fp(l.LatencyMS)
		}
		out = append(out, ls)
	}
	return out
}

// Stats are the monitor's uptime over a day, 7 days, 30 days and a year, its latency, and the expiry dates
// its checks saw. They are Beacon's own counts of its judged checks: hourly for two days, daily for
// 400 days.
func (e *Evaluator) Stats(m Monitor) Stats {
	now := e.d.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := Stats{UptimeSource: "beacon"}
	locs := e.locations()
	for id := range locs {
		if m.CheckedFrom(id, locs) {
			out.ExpectedLocations++
		}
	}
	s := e.states[m.ID]
	if s == nil {
		return out
	}
	today := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	if share, lat, ok := s.uptime(now.Add(-24*time.Hour), time.Time{}, true, m.every()); ok {
		out.Uptime24h = fp(share)
		if lat > 0 {
			out.AvgLatency24hMS = fp(lat)
		}
	}
	if share, _, ok := s.uptime(today.AddDate(0, 0, -6), time.Time{}, false, m.every()); ok {
		out.Uptime7d = fp(share)
	}
	if share, _, ok := s.uptime(today.AddDate(0, 0, -29), time.Time{}, false, m.every()); ok {
		out.Uptime30d = fp(share)
	}
	if share, _, ok := s.uptime(today.AddDate(0, 0, -364), time.Time{}, false, m.every()); ok {
		out.Uptime1y = fp(share)
	}
	for _, b := range s.Hours {
		if b.Start >= now.Add(-24*time.Hour).Unix() {
			out.Checks24h += b.Up + b.Down
			out.DownChecks24h += b.Down
		}
		if b.LatencyN > 0 {
			out.HourlyLatencyMS = append(out.HourlyLatencyMS, Point{At: time.Unix(b.Start, 0).UTC(), Value: b.LatencySum / float64(b.LatencyN)})
		}
	}
	for _, b := range s.Days {
		up, down := b.times(m.every())
		if b.Start < today.AddDate(0, 0, -89).Unix() || up+down == 0 {
			continue
		}
		out.DailyUptime = append(out.DailyUptime, DayShare{Day: time.Unix(b.Start, 0).UTC().Format(time.DateOnly),
			Uptime: up / (up + down), Checks: b.Up + b.Down})
	}
	for i := len(s.Beats) - 1; i >= 0; i-- {
		if b := s.Beats[i]; b.OK && b.LatencyMS != nil {
			out.LatencyMS = fp(*b.LatencyMS)
			break
		}
	}
	for id, l := range s.Locations {
		if now.Sub(l.At) <= m.staleAfter() && (id == "" || m.CheckedFrom(id, locs)) {
			out.ReportingLocations++
		}
	}
	cert, domain := s.expiries(now)
	if !cert.IsZero() {
		out.CertExpiresAt = tp(cert)
		d := int(cert.Sub(now).Hours() / 24)
		out.CertDaysLeft = &d
	}
	if !domain.IsZero() {
		out.DomainExpiresAt = tp(domain)
		d := int(domain.Sub(now).Hours() / 24)
		out.DomainDaysLeft = &d
	}
	out.LastPush = tp(s.LastPush)
	return out
}
