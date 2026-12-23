package channels

import (
	"fmt"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

// A channel's limits: the severities it takes and the hours it takes them in, both optional. An alert a
// channel does not take leaves a row that says so; one that still fires when the channel's hours begin is
// told then, so that a night's alerts are there in the morning. A recovery goes wherever its alert went,
// at any hour. A change that would leave critical alerts with nobody to tell at some hour, no channel and
// no recipient, is refused.

// Why a channel does not take an alert, as its row in the record of notifications says it.
const (
	notItsSeverity = "severity"
	notItsHours    = "hours"
)

const maxHours = 20

// checkLimits checks and tidies a channel's limits.
func checkLimits(severities []string, hours []store.ChannelHours) ([]string, []store.ChannelHours, error) {
	var sevs []string
	for _, x := range config.Severities {
		if slices.Contains(severities, x) {
			sevs = append(sevs, x)
		}
	}
	if len(sevs) != len(severities) {
		return nil, nil, fmt.Errorf("%w: severities are critical, warning and info, each once", ErrBadInput)
	}
	if len(sevs) == len(config.Severities) {
		sevs = nil // every one is no limit
	}
	if len(hours) > maxHours {
		return nil, nil, fmt.Errorf("%w: hours has at most %d entries", ErrBadInput, maxHours)
	}
	for _, h := range hours {
		if err := h.Check(); err != nil {
			return nil, nil, fmt.Errorf("%w: hours: %w", ErrBadInput, err)
		}
	}
	if len(hours) == 0 {
		hours = nil
	}
	return sevs, hours, nil
}

// zone is the time zone of the channels' hours: Beacon's own.
func (s *Service) zone() *time.Location {
	if s.d.Zone != nil {
		if z := s.d.Zone(); z != nil {
			return z
		}
	}
	return time.UTC
}

// limit says why a channel does not take an alert of a severity at a time, or "" when it does.
func (s *Service) limit(c store.NotificationChannel, severity string, at time.Time) string {
	if len(c.Severities) > 0 && !slices.Contains(c.Severities, severity) {
		return notItsSeverity
	}
	if len(c.Hours) == 0 {
		return ""
	}
	at = at.In(s.zone())
	if w := weekOf(c.Hours); w.has(int(at.Weekday())*24*60 + at.Hour()*60 + at.Minute()) {
		return ""
	}
	return notItsHours
}

// week is a set of the week's minutes.
type week [(store.WeekMinutes + 63) / 64]uint64

func (w *week) has(m int) bool { return w[m/64]&(1<<(m%64)) != 0 }

func weekOf(hours []store.ChannelHours) week {
	var w week
	for _, h := range hours {
		h.Each(func(m int) { w[m/64] |= 1 << (m % 64) })
	}
	return w
}

// first is the first minute of the set from Monday at 00:00 on, or -1.
func (w *week) first() int {
	const monday = 24 * 60
	for i := range store.WeekMinutes {
		if m := (monday + i) % store.WeekMinutes; w.has(m) {
			return m
		}
	}
	return -1
}

// route is one way critical alerts go to channels: a monitor's, or the default one (no monitor).
type route struct {
	monitor  string // its name
	own      bool   // a monitor's own channels, not the default ones
	channels int    // how many of its channels send at all
	only     string // the id of its channel, where channels is 1
	limited  string // which of them have limits, as they are: the same route has the same
	deaf     week   // the minutes of the week no channel of it takes a critical alert
}

// routesOf are the ways critical alerts go with these channels and monitors, by the monitor's id, and by
// "" the default one. A monitor whose alerts are not critical has none.
func routesOf(chs []store.NotificationChannel, ms []monitor.Monitor) map[string]route {
	takes := make([]week, len(chs))
	for i, c := range chs {
		switch {
		case len(c.Severities) > 0 && !slices.Contains(c.Severities, "critical"):
		case len(c.Hours) == 0:
			for j := range takes[i] {
				takes[i][j] = ^uint64(0)
			}
		default:
			takes[i] = weekOf(c.Hours)
		}
	}
	way := func(name string, in func(store.NotificationChannel) bool) route {
		r := route{monitor: name}
		var heard week
		for i, c := range chs {
			if !in(c) {
				continue
			}
			r.channels++
			r.only = c.ID
			if len(c.Severities) > 0 || len(c.Hours) > 0 {
				r.limited += fmt.Sprintln(c.ID, c.Severities, c.Hours)
			}
			for j := range heard {
				heard[j] |= takes[i][j]
			}
		}
		for j := range heard {
			r.deaf[j] = ^heard[j]
		}
		if over := store.WeekMinutes % 64; over > 0 { // the last word is longer than the week
			r.deaf[len(r.deaf)-1] &= 1<<over - 1
		}
		return r
	}
	standard := way("", func(c store.NotificationChannel) bool { return c.Default })
	out := map[string]route{"": standard}
	for _, m := range ms {
		if m.Severity != "critical" && m.Severity != "" {
			continue
		}
		r := standard
		if len(m.Channels) > 0 {
			r = way("", func(c store.NotificationChannel) bool { return slices.Contains(m.Channels, c.ID) })
			r.own = true
		}
		if r.monitor = m.Name; r.monitor == "" {
			r.monitor = m.ID
		}
		out[m.ID] = r
	}
	return out
}

// refuseGap refuses a change from one set of routes to another that leaves critical alerts with no channel
// at some hour, when they have no recipient either: a route whose limits it changes has no such hour, and
// any other has none it had not before. A route without a channel is none of this: an install may have none,
// and whoever takes the last one away is told what comes of it (unheard.go).
func refuseGap(before, after map[string]route, zone *time.Location) error {
	ids := make([]string, 0, len(after))
	for id := range after {
		ids = append(ids, id)
	}
	slices.Sort(ids) // the default route first
	for _, id := range ids {
		r := after[id]
		if r.channels == 0 {
			continue
		}
		fresh := r.deaf
		if was, ok := before[id]; ok && (was.limited == r.limited || r.limited == "") {
			for i := range fresh {
				fresh[i] &^= was.deaf[i]
			}
		}
		if at := fresh.first(); at >= 0 {
			return errGap(r, at, zone)
		}
	}
	return nil
}

// errGap names the hours around a minute in which critical alerts have nobody to go to.
func errGap(r route, at int, zone *time.Location) error {
	whose := "critical alerts"
	if r.monitor != "" {
		whose += " of " + r.monitor
	}
	if r.silent() {
		return fmt.Errorf("%s would reach nobody at any hour; let a channel take them, or add a recipient", whose)
	}
	from, to := at, at
	for r.deaf.has((from + store.WeekMinutes - 1) % store.WeekMinutes) {
		from = (from + store.WeekMinutes - 1) % store.WeekMinutes
	}
	for r.deaf.has(to) {
		to = (to + 1) % store.WeekMinutes
	}
	clock := func(m int) (string, string) {
		return time.Weekday(m / (24 * 60)).String(), fmt.Sprintf("%02d:%02d", m/60%24, m%60)
	}
	day, start := clock(from)
	last, end := clock(to)
	return fmt.Errorf("%s would reach nobody from %s %s to %s %s (%s); let a channel take them then, or add a recipient", whose, day, start, last, end, zone)
}

func (s *Service) monitors() []monitor.Monitor {
	if s.d.Monitors == nil {
		return nil
	}
	return s.d.Monitors()
}

// change stores a change of one channel, to what it becomes (nil: it goes), unless critical alerts would
// have nobody to go to at some hour (refuseGap). applied is the channel's id when it goes to every monitor
// besides, as Deps.Apply has it.
func (s *Service) change(id string, to *store.NotificationChannel, applied string, put func() error) error {
	s.changing.Lock()
	defer s.changing.Unlock()
	if !s.tellsRecipients() {
		was, twins, ms := s.d.Store.Channels(), s.twins(), s.monitors()
		is := slices.DeleteFunc(slices.Clone(was), func(c store.NotificationChannel) bool { return c.ID == id })
		if to != nil {
			is = append(is, *to)
		}
		after := slices.Clone(ms)
		for i, m := range after {
			if applied != "" && m.Type != monitor.TypeGroup && !slices.Contains(m.Channels, applied) {
				after[i].Channels = append(slices.Clone(m.Channels), applied)
			}
		}
		if err := refuseGap(routesOf(speaking(was, twins), ms), routesOf(speaking(is, twins), after), s.zone()); err != nil {
			return fmt.Errorf("%w: %w", ErrBadInput, err)
		}
	}
	return put()
}

// CheckMonitors refuses a change of the monitors, which name their channels, for the same.
func (s *Service) CheckMonitors(before, after []monitor.Monitor) error {
	if s.tellsRecipients() {
		return nil
	}
	chs := speaking(s.d.Store.Channels(), s.twins())
	return refuseGap(routesOf(chs, before), routesOf(chs, after), s.zone())
}

// CheckSettings refuses a change of the settings, which may take the last recipient away, for the same.
func (s *Service) CheckSettings(next *config.Config) error {
	if !s.tellsRecipients() || bridge.TellsRecipients(next, "critical") {
		return nil
	}
	// nothing here may read the settings in force: they are held while next is checked
	zone := next.Location
	if zone == nil {
		zone = time.UTC
	}
	return refuseGap(nil, routesOf(speaking(s.d.Store.Channels(), Twins(next)), s.monitors()), zone)
}
