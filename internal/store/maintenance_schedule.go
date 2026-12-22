package store

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Maintenance can be one window (no schedule), last until someone ends it (manual), or recur: every so
// many days, on some weekdays, on some days of the month, or when a cron expression says, each time for
// Minutes, at a time of day in a time zone, between the window's StartsAt and EndsAt (the latter may be
// far off).

// The maintenance strategies.
const (
	MaintenanceOnce   = "once"
	MaintenanceManual = "manual"
	// MaintenanceInterval recurs every IntervalDays days, counted from the day the maintenance starts
	// (in its time zone): Uptime Kuma's "recurring interval".
	MaintenanceInterval = "interval"
	MaintenanceWeekly   = "weekly"
	MaintenanceMonthly  = "monthly"
	MaintenanceCron     = "cron"
)

// MaintenanceStrategies lists them, in the order the console offers them.
var MaintenanceStrategies = []string{MaintenanceOnce, MaintenanceManual, MaintenanceInterval, MaintenanceWeekly, MaintenanceMonthly, MaintenanceCron}

// MaxIntervalDays is the longest an interval may be: a year, as long as recurring maintenance runs.
const MaxIntervalDays = 365

// MaintenanceSchedule says when maintenance recurs. IntervalDays is 1 to 365, counted from the day the
// maintenance starts; Weekdays are 0 (Sunday) to 6; DaysOfMonth 1 to 31, or -1 for the last day;
// StartTime is HH:MM in TimeZone (an IANA name, UTC when empty); Cron is five fields (minute hour
// day-of-month month day-of-week) in TimeZone; Minutes is how long each occurrence lasts.
type MaintenanceSchedule struct {
	Strategy     string `json:"strategy"`
	IntervalDays int    `json:"interval_days,omitempty"`
	Weekdays     []int  `json:"weekdays,omitempty"`
	DaysOfMonth  []int  `json:"days_of_month,omitempty"`
	StartTime    string `json:"start_time,omitempty"`
	Cron         string `json:"cron,omitempty"`
	Minutes      int    `json:"minutes,omitempty"`
	TimeZone     string `json:"timezone,omitempty"`
}

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)

// Check says what is wrong with a schedule, if anything.
func (s *MaintenanceSchedule) Check() error {
	if s == nil {
		return nil
	}
	if !slices.Contains(MaintenanceStrategies, s.Strategy) {
		return fmt.Errorf("strategy is one of %s", strings.Join(MaintenanceStrategies, ", "))
	}
	if _, err := s.location(); err != nil {
		return fmt.Errorf("timezone %q is not a time zone such as Asia/Shanghai", s.TimeZone)
	}
	switch s.Strategy {
	case MaintenanceInterval, MaintenanceWeekly, MaintenanceMonthly:
		if !hhmm.MatchString(s.StartTime) {
			return errors.New("start_time is HH:MM, such as 02:30")
		}
	case MaintenanceCron:
		if _, err := parseCron(s.Cron); err != nil {
			return fmt.Errorf("cron: %w", err)
		}
	}
	switch s.Strategy {
	case MaintenanceInterval:
		if s.IntervalDays < 1 || s.IntervalDays > MaxIntervalDays {
			return fmt.Errorf("interval_days is how many days apart the occurrences are: 1 to %d", MaxIntervalDays)
		}
	case MaintenanceWeekly:
		if len(s.Weekdays) == 0 || slices.ContainsFunc(s.Weekdays, func(d int) bool { return d < 0 || d > 6 }) {
			return errors.New("weekdays are 0 (Sunday) to 6, at least one")
		}
	case MaintenanceMonthly:
		if len(s.DaysOfMonth) == 0 || slices.ContainsFunc(s.DaysOfMonth, func(d int) bool { return d != -1 && (d < 1 || d > 31) }) {
			return errors.New("days_of_month are 1 to 31, or -1 for the last day, at least one")
		}
	}
	if s.recurs() && (s.Minutes < 1 || s.Minutes > 7*24*60) {
		return errors.New("minutes is how long each occurrence lasts: 1 to 10080")
	}
	return nil
}

// String is the schedule in a few words, for the operation log.
func (s *MaintenanceSchedule) String() string {
	if s == nil {
		return MaintenanceOnce
	}
	zone := s.TimeZone
	if zone == "" {
		zone = "UTC"
	}
	list := func(n []int) string { return strings.ReplaceAll(strings.Trim(fmt.Sprint(n), "[]"), " ", ",") }
	switch s.Strategy {
	case MaintenanceInterval:
		return fmt.Sprintf("every %d days at %s %s for %d minutes", s.IntervalDays, s.StartTime, zone, s.Minutes)
	case MaintenanceWeekly:
		return fmt.Sprintf("weekdays %s at %s %s for %d minutes", list(s.Weekdays), s.StartTime, zone, s.Minutes)
	case MaintenanceMonthly:
		return fmt.Sprintf("days %s of the month at %s %s for %d minutes", list(s.DaysOfMonth), s.StartTime, zone, s.Minutes)
	case MaintenanceCron:
		return fmt.Sprintf("cron %s %s for %d minutes", s.Cron, zone, s.Minutes)
	}
	return s.Strategy
}

func (s *MaintenanceSchedule) recurs() bool {
	return s != nil && (s.Strategy == MaintenanceInterval || s.Strategy == MaintenanceWeekly || s.Strategy == MaintenanceMonthly ||
		s.Strategy == MaintenanceCron)
}

// Recurs reports whether the maintenance has more times than one.
func (m Maintenance) Recurs() bool { return m.Schedule.recurs() }

func (s *MaintenanceSchedule) location() (*time.Location, error) {
	if s.TimeZone == "" {
		return time.UTC, nil
	}
	return time.LoadLocation(s.TimeZone)
}

// starts reports whether an occurrence starts at the minute t (in the schedule's time zone); from is
// when the maintenance starts, the day an interval counts from.
func (s *MaintenanceSchedule) starts(t time.Time, c *cron, from time.Time) bool {
	switch s.Strategy {
	case MaintenanceInterval:
		n := daysBetween(from.In(t.Location()), t)
		return s.atStartTime(t) && n >= 0 && s.IntervalDays > 0 && n%s.IntervalDays == 0
	case MaintenanceWeekly:
		return s.atStartTime(t) && slices.Contains(s.Weekdays, int(t.Weekday()))
	case MaintenanceMonthly:
		last := time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, t.Location()).Day()
		return s.atStartTime(t) && slices.ContainsFunc(s.DaysOfMonth, func(d int) bool { return d == t.Day() || d == -1 && t.Day() == last })
	case MaintenanceCron:
		return c != nil && c.matches(t)
	}
	return false
}

// daysBetween is how many calendar days b's date is after a's, each in its own time zone.
func daysBetween(a, b time.Time) int {
	da := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	db := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(db.Sub(da).Hours() / 24)
}

// startOn is the occurrence's start on the date of day (in loc), at StartTime.
func (s *MaintenanceSchedule) startOn(day time.Time, loc *time.Location) time.Time {
	m := hhmm.FindStringSubmatch(s.StartTime)
	if m == nil {
		return time.Time{}
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	return time.Date(day.Year(), day.Month(), day.Day(), h, mi, 0, 0, loc)
}

func (s *MaintenanceSchedule) atStartTime(t time.Time) bool {
	m := hhmm.FindStringSubmatch(s.StartTime)
	if m == nil {
		return false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	return t.Hour() == h && t.Minute() == mi
}

// Occurrence is the occurrence of the maintenance that covers at, or else the next one to start
// within the window: its start and end, and whether there is one. A cancelled or ended maintenance
// has none after it ended.
func (m Maintenance) Occurrence(at time.Time) (start, end time.Time, ok bool) {
	stop := m.End()
	if m.Cancelled || !at.Before(stop) {
		return time.Time{}, time.Time{}, false
	}
	if !m.Schedule.recurs() {
		return m.StartsAt, stop, true
	}
	loc, err := m.Schedule.location()
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	var c *cron
	if m.Schedule.Strategy == MaintenanceCron {
		if c, err = parseCron(m.Schedule.Cron); err != nil {
			return time.Time{}, time.Time{}, false
		}
	}
	length := time.Duration(m.Schedule.Minutes) * time.Minute
	if m.Schedule.Strategy == MaintenanceInterval {
		return m.nextInterval(at, loc, length, stop)
	}
	// walk minute by minute from the earliest start that could still cover at (or the maintenance's
	// own start), for at most 32 days; an occurrence is cut to the maintenance's start and end
	from := at
	if from.Before(m.StartsAt) {
		from = m.StartsAt
	}
	from = from.Add(-length).Truncate(time.Minute)
	limit := from.Add(32 * 24 * time.Hour)
	for t := from; t.Before(limit) && t.Before(stop); t = t.Add(time.Minute) {
		if m.Schedule.starts(t.In(loc), c, m.StartsAt) {
			s, e := t, t.Add(length)
			if s.Before(m.StartsAt) {
				s = m.StartsAt
			}
			if e.After(stop) {
				e = stop
			}
			if e.After(at) && e.After(s) {
				return s, e, true
			}
		}
	}
	return time.Time{}, time.Time{}, false
}

// ActiveAt reports whether the maintenance covers at. For a recurring one it looks only at the starts
// that could cover at, so that it is cheap enough to ask for every monitor on every evaluation.
func (m Maintenance) ActiveAt(at time.Time) bool {
	if m.Cancelled || at.Before(m.StartsAt) || !at.Before(m.End()) {
		return false
	}
	if !m.Schedule.recurs() {
		return true
	}
	loc, err := m.Schedule.location()
	if err != nil {
		return false
	}
	var c *cron
	if m.Schedule.Strategy == MaintenanceCron {
		if c, err = parseCron(m.Schedule.Cron); err != nil {
			return false
		}
	}
	length := time.Duration(m.Schedule.Minutes) * time.Minute
	for t := at.Truncate(time.Minute); t.After(at.Add(-length)); t = t.Add(-time.Minute) {
		if m.Schedule.starts(t.In(loc), c, m.StartsAt) {
			return true
		}
	}
	return false
}

// MaintenanceTime is a time maintenance was in force.
type MaintenanceTime struct{ From, To time.Time }

// Times are when the maintenance is in force between from and to, as ActiveAt says it: the oldest first,
// with occurrences that overlap or follow at once as one.
func (m Maintenance) Times(from, to time.Time) []MaintenanceTime {
	if from.Before(m.StartsAt) {
		from = m.StartsAt
	}
	if to.After(m.End()) {
		to = m.End()
	}
	if m.Cancelled || !to.After(from) {
		return nil
	}
	if !m.Schedule.recurs() {
		return []MaintenanceTime{{From: from, To: to}}
	}
	loc, err := m.Schedule.location()
	if err != nil {
		return nil
	}
	var c *cron
	if m.Schedule.Strategy == MaintenanceCron {
		if c, err = parseCron(m.Schedule.Cron); err != nil {
			return nil
		}
	}
	length := time.Duration(m.Schedule.Minutes) * time.Minute
	var out []MaintenanceTime
	for t := from.Add(-length).Truncate(time.Minute).Add(time.Minute); t.Before(to); t = t.Add(time.Minute) {
		local := t.In(loc)
		if !m.Schedule.startsWithin(local.Hour(), c) {
			t = t.Add(time.Duration(59-local.Minute()) * time.Minute) // on to the next hour
			continue
		}
		if !m.Schedule.starts(local, c, m.StartsAt) {
			continue
		}
		x := MaintenanceTime{From: t, To: t.Add(length)}
		if x.From.Before(from) {
			x.From = from
		}
		if x.To.After(to) {
			x.To = to
		}
		if n := len(out); n > 0 && !x.From.After(out[n-1].To) {
			out[n-1].To = x.To
		} else {
			out = append(out, x)
		}
	}
	return out
}

// startsWithin reports whether an occurrence can start within the hour of a day.
func (s *MaintenanceSchedule) startsWithin(hour int, c *cron) bool {
	if s.Strategy == MaintenanceCron {
		return c != nil && c.hour[hour]
	}
	h, _, _ := strings.Cut(s.StartTime, ":")
	n, err := strconv.Atoi(h)
	return err == nil && n == hour
}

// nextInterval is Occurrence for maintenance every so many days, found by counting rather than by
// walking, since the days apart may be many: the first occurrence that ends after at, cut to the
// maintenance's start and stop.
func (m Maintenance) nextInterval(at time.Time, loc *time.Location, length time.Duration, stop time.Time) (start, end time.Time, ok bool) {
	every := m.Schedule.IntervalDays
	if every < 1 {
		return time.Time{}, time.Time{}, false
	}
	anchor := m.StartsAt.In(loc)
	from := at
	if from.Before(m.StartsAt) {
		from = m.StartsAt
	}
	// the occurrence on or before the day that could still cover from, then the ones after it
	k := max(daysBetween(anchor, from.Add(-length).In(loc))/every, 0)
	for ; ; k++ {
		day := time.Date(anchor.Year(), anchor.Month(), anchor.Day()+k*every, 12, 0, 0, 0, loc)
		s := m.Schedule.startOn(day, loc)
		if s.IsZero() || !s.Before(stop) {
			return time.Time{}, time.Time{}, false
		}
		e := s.Add(length)
		if s.Before(m.StartsAt) {
			s = m.StartsAt
		}
		if e.After(stop) {
			e = stop
		}
		if e.After(at) && e.After(s) {
			return s, e, true
		}
	}
}

// cron is a parsed five-field cron expression: the allowed values of each field.
type cron struct {
	minute, hour, dom, month, dow []bool
	domAny, dowAny                bool
}

func parseCron(s string) (*cron, error) {
	f := strings.Fields(s)
	if len(f) != 5 {
		return nil, errors.New("five fields: minute hour day-of-month month day-of-week, such as 0 2 * * 0")
	}
	c := &cron{}
	var err error
	if c.minute, err = cronField(f[0], 0, 59); err != nil {
		return nil, fmt.Errorf("minute: %w", err)
	}
	if c.hour, err = cronField(f[1], 0, 23); err != nil {
		return nil, fmt.Errorf("hour: %w", err)
	}
	if c.dom, err = cronField(f[2], 1, 31); err != nil {
		return nil, fmt.Errorf("day of month: %w", err)
	}
	if c.month, err = cronField(f[3], 1, 12); err != nil {
		return nil, fmt.Errorf("month: %w", err)
	}
	if c.dow, err = cronField(strings.ReplaceAll(f[4], "7", "0"), 0, 6); err != nil {
		return nil, fmt.Errorf("day of week: %w", err)
	}
	c.domAny, c.dowAny = f[2] == "*", f[4] == "*"
	return c, nil
}

// cronField reads a field: *, a value, a range a-b, a step */n or a-b/n, or a list of them.
func cronField(s string, lo, hi int) ([]bool, error) {
	out := make([]bool, hi+1)
	for _, part := range strings.Split(s, ",") {
		rng, step := part, 1
		if r, st, ok := strings.Cut(part, "/"); ok {
			n, err := strconv.Atoi(st)
			if err != nil || n < 1 {
				return nil, fmt.Errorf("%q is not a step", st)
			}
			rng, step = r, n
		}
		a, b := lo, hi
		if rng != "*" {
			x, y, isRange := strings.Cut(rng, "-")
			var err error
			if a, err = strconv.Atoi(x); err != nil {
				return nil, fmt.Errorf("%q is not a number", x)
			}
			b = a
			if isRange {
				if b, err = strconv.Atoi(y); err != nil {
					return nil, fmt.Errorf("%q is not a number", y)
				}
			}
		}
		if a < lo || b > hi || a > b {
			return nil, fmt.Errorf("%s is outside %d to %d", part, lo, hi)
		}
		for v := a; v <= b; v += step {
			out[v] = true
		}
	}
	return out, nil
}

// matches reports whether the minute t matches; as in cron, when both day fields are restricted
// either may match.
func (c *cron) matches(t time.Time) bool {
	if !c.minute[t.Minute()] || !c.hour[t.Hour()] || !c.month[int(t.Month())] {
		return false
	}
	dom, dow := c.dom[t.Day()], c.dow[int(t.Weekday())]
	switch {
	case c.domAny && c.dowAny:
		return true
	case c.domAny:
		return dow
	case c.dowAny:
		return dom
	}
	return dom || dow
}
