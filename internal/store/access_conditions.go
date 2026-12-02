package store

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// An access rule may be limited to requests from some networks (Sources) and to some times of the week
// (Windows, in TimeZone). A rule without either applies from anywhere at any time, as every rule did
// before conditions; with them, it allows nothing outside them. They are checked wherever the rest of
// the rule is: when a person or an agent signs in to the SSH channel, at each operation, and again on
// what is open (the channel's Recheck, every minute and after each change), so that a session opened in
// a window closes when it ends.
//
// The address is where the request came from: the SSH client's for the SSH channel, the HTTP client's
// (through trusted proxies) for REST, MCP and the console's terminal (Principal.From). Work without an
// address (a scheduled job, which Beacon starts itself) gets nothing from a rule limited to addresses.

// MaxRuleSources and MaxRuleWindows bound a rule's conditions.
const (
	MaxRuleSources = 100
	MaxRuleWindows = 20
)

// TimeWindow is a time of the week: on Days (0 Sunday to 6 Saturday; none: every day), from From until
// Until (HH:MM, in the rule's time zone). A window whose Until is not after its From runs past midnight
// into the next day (22:00 to 06:00); 00:00 to 00:00 is the whole day.
type TimeWindow struct {
	Days  []int  `json:"days,omitempty"`
	From  string `json:"from"`
	Until string `json:"until"`
}

// minutes reads HH:MM as minutes into the day; false when it is not one.
func minutes(s string) (int, bool) {
	m := hhmm.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	return h*60 + mi, true
}

// day reports whether the window is on weekday d.
func (w TimeWindow) day(d int) bool { return len(w.Days) == 0 || slices.Contains(w.Days, d) }

// covers reports whether t, in the rule's time zone already, is within the window.
func (w TimeWindow) covers(t time.Time) bool {
	from, ok1 := minutes(w.From)
	until, ok2 := minutes(w.Until)
	if !ok1 || !ok2 {
		return false
	}
	m, d := t.Hour()*60+t.Minute(), int(t.Weekday())
	if from < until {
		return w.day(d) && from <= m && m < until
	}
	// past midnight: from From to the end of the day, and on the next day until Until
	return w.day(d) && m >= from || w.day((d+6)%7) && m < until
}

// location is the rule's time zone: UTC when none is named.
func (r AccessRule) location() (*time.Location, error) {
	if r.TimeZone == "" {
		return time.UTC, nil
	}
	return time.LoadLocation(r.TimeZone)
}

// InWindow reports whether now is within one of the rule's time windows: always for a rule without any,
// never when its time zone cannot be read.
func (r AccessRule) InWindow(now time.Time) bool {
	if len(r.Windows) == 0 {
		return true
	}
	loc, err := r.location()
	if err != nil {
		return false
	}
	t := now.In(loc)
	return slices.ContainsFunc(r.Windows, func(w TimeWindow) bool { return w.covers(t) })
}

// Limited reports whether the rule has conditions: source addresses or time windows.
func (r AccessRule) Limited() bool { return len(r.Sources) > 0 || len(r.Windows) > 0 }

// origin is where a request came from, as rules limited to source addresses see it: an address, none
// (unknown: such a rule allows nothing), or any (showing what a subject reaches, never a request).
type origin struct {
	addr netip.Addr
	any  bool
}

// admits reports whether the rule applies to a request from o: always without source addresses.
func (r AccessRule) admits(o origin) bool {
	if len(r.Sources) == 0 || o.any {
		return true
	}
	if !o.addr.IsValid() {
		return false
	}
	a := o.addr.Unmap()
	for _, s := range r.Sources {
		if p, err := netip.ParsePrefix(s); err == nil && p.Contains(a) {
			return true
		}
	}
	return false
}

// AdmitsAddress reports whether the rule applies to a request from addr (none: unknown).
func (r AccessRule) AdmitsAddress(addr netip.Addr) bool { return r.admits(origin{addr: addr}) }

// sourcePrefix reads a source: a network in CIDR notation, or an address alone for that one host.
func sourcePrefix(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		return netip.PrefixFrom(p.Addr().Unmap(), min(p.Bits(), p.Addr().Unmap().BitLen())).Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("%w: source %q is a network such as 192.0.2.0/24 or 2001:db8::/32, or one address", ErrBadRule, s)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// normalConditions writes a rule's conditions one way: networks masked, sorted and without repeats; the
// days of each window sorted.
func normalConditions(r *AccessRule) {
	var sources []string
	for _, s := range r.Sources {
		if p, err := sourcePrefix(s); err == nil {
			sources = append(sources, p.String())
		} else {
			sources = append(sources, strings.TrimSpace(s)) // checkConditions refuses it
		}
	}
	slices.Sort(sources)
	r.Sources = slices.Compact(sources)
	for i := range r.Windows {
		w := &r.Windows[i]
		w.From, w.Until = strings.TrimSpace(w.From), strings.TrimSpace(w.Until)
		slices.Sort(w.Days)
		w.Days = slices.Compact(w.Days)
		if len(w.Days) == 7 || len(w.Days) == 0 {
			w.Days = nil
		}
	}
	r.TimeZone = strings.TrimSpace(r.TimeZone)
	if len(r.Windows) == 0 {
		r.Windows, r.TimeZone = nil, ""
	}
}

// checkConditions checks a rule's source addresses and time windows.
func checkConditions(r AccessRule) error {
	if len(r.Sources) > MaxRuleSources {
		return fmt.Errorf("%w: a rule names at most %d source networks", ErrBadRule, MaxRuleSources)
	}
	for _, s := range r.Sources {
		if _, err := sourcePrefix(s); err != nil {
			return err
		}
	}
	if len(r.Windows) > MaxRuleWindows {
		return fmt.Errorf("%w: a rule has at most %d time windows", ErrBadRule, MaxRuleWindows)
	}
	for _, w := range r.Windows {
		if _, ok := minutes(w.From); !ok {
			return fmt.Errorf("%w: a time window's from is HH:MM, such as 09:00", ErrBadRule)
		}
		if _, ok := minutes(w.Until); !ok {
			return fmt.Errorf("%w: a time window's until is HH:MM, such as 18:00", ErrBadRule)
		}
		if slices.ContainsFunc(w.Days, func(d int) bool { return d < 0 || d > 6 }) {
			return fmt.Errorf("%w: a time window's days are 0 (Sunday) to 6 (Saturday)", ErrBadRule)
		}
	}
	if _, err := r.location(); err != nil {
		return fmt.Errorf("%w: time_zone %q is not a time zone such as Asia/Shanghai", ErrBadRule, r.TimeZone)
	}
	return nil
}

var weekdayNames = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// ParseTimeWindow reads a window as the command line writes it: "09:00-18:00" (every day),
// "mon-fri 09:00-18:00", "sat,sun 10:00-14:00" or "fri 22:00-06:00" (past midnight).
func ParseTimeWindow(s string) (TimeWindow, error) {
	f := strings.Fields(strings.ToLower(s))
	bad := fmt.Errorf("%w: a time window is [DAYS] HH:MM-HH:MM, such as mon-fri 09:00-18:00", ErrBadRule)
	if len(f) == 0 || len(f) > 2 {
		return TimeWindow{}, bad
	}
	var w TimeWindow
	from, until, ok := strings.Cut(f[len(f)-1], "-")
	if !ok {
		return TimeWindow{}, bad
	}
	w.From, w.Until = from, until
	if len(f) == 2 {
		for _, part := range strings.Split(f[0], ",") {
			a, b, isRange := strings.Cut(part, "-")
			x, y := slices.Index(weekdayNames, a), slices.Index(weekdayNames, b)
			if !isRange {
				y = x
			}
			if x < 0 || y < 0 {
				return TimeWindow{}, bad
			}
			for d := x; ; d = (d + 1) % 7 { // mon-fri, and fri-mon across the weekend
				w.Days = append(w.Days, d)
				if d == y {
					break
				}
			}
		}
	}
	r := AccessRule{Windows: []TimeWindow{w}}
	normalConditions(&r)
	if err := checkConditions(r); err != nil {
		return TimeWindow{}, err
	}
	return r.Windows[0], nil
}

// String says the window in a line: mon,tue 09:00-18:00, or every day 22:00-06:00.
func (w TimeWindow) String() string {
	days := "every day"
	if len(w.Days) > 0 {
		var names []string
		for _, d := range w.Days {
			if d >= 0 && d < len(weekdayNames) {
				names = append(names, weekdayNames[d])
			}
		}
		days = strings.Join(names, ",")
	}
	return days + " " + w.From + "-" + w.Until
}

// conditionSummary says a rule's conditions for the audit log: "; sources ...; windows ... (zone)".
func conditionSummary(r AccessRule) string {
	out := ""
	if len(r.Sources) > 0 {
		out += "; sources " + strings.Join(r.Sources, ",")
	}
	if len(r.Windows) > 0 {
		var ws []string
		for _, w := range r.Windows {
			ws = append(ws, w.String())
		}
		zone := r.TimeZone
		if zone == "" {
			zone = "UTC"
		}
		out += "; windows " + strings.Join(ws, ", ") + " " + zone
	}
	return out
}
