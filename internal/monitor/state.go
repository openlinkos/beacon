package monitor

import (
	"slices"
	"time"
)

// The states of a monitor, and of one location's checks of it.
const (
	StatusUp          = "up"          // checks pass
	StatusDown        = "down"        // enough locations failed past the retries
	StatusPending     = "pending"     // a check failed; retrying before it counts
	StatusDegraded    = "degraded"    // some locations fail, too few to agree it is down
	StatusMaintenance = "maintenance" // a maintenance window covers it
	StatusPaused      = "paused"      // nobody checks it
	StatusUnknown     = "unknown"     // no result yet
	StatusStale       = "stale"       // a location's results stopped coming
)

// Statuses lists the monitor states, the worst first.
var Statuses = []string{StatusDown, StatusDegraded, StatusPending, StatusMaintenance, StatusUp, StatusPaused, StatusUnknown}

// Limits of what is kept of each monitor.
const (
	keepBeats  = 100
	keepEvents = 100
	keepHours  = 48
	keepDays   = 400
)

// Beat is one check as the console's heartbeat bar shows it: when, from where, whether it passed
// (after upside-down), how long it took, why it failed, and the monitor's state after it.
type Beat struct {
	At        time.Time `json:"at"`
	Status    string    `json:"status"`
	OK        bool      `json:"ok"`
	Location  string    `json:"location,omitempty"`
	LatencyMS *float64  `json:"latency_ms,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	Message   string    `json:"message,omitempty"` // what a push said
	Players   *Players  `json:"players,omitempty"` // what a game server said of its players
	Path      string    `json:"path,omitempty"`    // how a tailscale ping's pong came: PathDirect or PathRelayed
}

// The paths a tailscale ping's pong comes by: straight from the node, or relayed through DERP or a peer
// relay (probe_tailscale_direct).
const (
	PathDirect  = "direct"
	PathRelayed = "relayed"
)

// Players are the players on a game server and the most it takes, as a game monitor's check found.
type Players struct {
	Online int `json:"online"`
	Max    int `json:"max"`
}

// Event is a change of a monitor's state: what it became, from what, why, from which locations, and
// how long the state it left had lasted. Seq is the order Beacon recorded it in among every monitor's
// changes, which breaks ties of At: a group's change comes after its monitor's that caused it.
type Event struct {
	At              time.Time `json:"at"`
	Status          string    `json:"status"`
	Previous        string    `json:"previous,omitempty"`
	Reason          string    `json:"reason,omitempty"`
	Locations       []string  `json:"locations,omitempty"`
	DurationSeconds float64   `json:"duration_seconds,omitempty"`
	Seq             uint64    `json:"seq,omitempty"`
}

// bucket counts the checks of an hour or a day: up (or pending, or degraded) and down, the time each
// kind speaks for in seconds (UpTime, DownTime), and the latency of those that passed.
type bucket struct {
	Start      int64   `json:"s"`
	Up         int     `json:"u,omitempty"`
	Down       int     `json:"d,omitempty"`
	UpTime     float64 `json:"ut,omitempty"`
	DownTime   float64 `json:"dt,omitempty"`
	LatencySum float64 `json:"l,omitempty"`
	LatencyN   int     `json:"n,omitempty"`
}

// times are the seconds the bucket's checks found the monitor up and down; a bucket kept before Beacon
// counted time has its checks, each taken as an interval (every).
func (b bucket) times(every time.Duration) (up, down float64) {
	if b.UpTime+b.DownTime > 0 {
		return b.UpTime, b.DownTime
	}
	return float64(b.Up) * every.Seconds(), float64(b.Down) * every.Seconds()
}

// locState is one location's latest result of a monitor and how many failed in a row; a push
// monitor's is its last push (location ""), with what its job said.
type locState struct {
	At           time.Time `json:"at"`
	OK           bool      `json:"ok"`
	Reason       string    `json:"reason,omitempty"`
	Message      string    `json:"message,omitempty"`
	LatencyMS    float64   `json:"latency_ms,omitempty"`
	HTTPStatus   int       `json:"http_status,omitempty"`
	Failures     int       `json:"failures,omitempty"`
	CertExpiry   time.Time `json:"cert_expiry,omitzero"`
	DomainExpiry time.Time `json:"domain_expiry,omitzero"`
}

// alertState is an alert the monitor raised and whether it still fires.
type alertState struct {
	Name     string            `json:"name"`
	Labels   map[string]string `json:"labels"`
	Starts   time.Time         `json:"starts"`
	Judged   time.Time         `json:"judged,omitzero"` // when Beacon decided it, by its own clock
	Resolved time.Time         `json:"resolved,omitzero"`
}

// state is what Beacon knows of one monitor; it is stored as JSON (store.MonitorStates).
type state struct {
	Status    string               `json:"status"`
	Since     time.Time            `json:"since,omitzero"`
	Reason    string               `json:"reason,omitempty"`
	Failing   []string             `json:"failing,omitempty"`
	Locations map[string]*locState `json:"locations,omitempty"`
	// Push monitors: the last push that said up, and when the monitor was first seen (a job that
	// never reports is late from then).
	LastPush  time.Time `json:"last_push,omitzero"`
	FirstSeen time.Time `json:"first_seen,omitzero"`
	// Resumed is when the monitor was last resumed: pushes sent while it was paused were not heard, so a
	// push monitor's intervals start again from then, as Uptime Kuma's do.
	Resumed time.Time `json:"resumed,omitzero"`
	// DegradedSince and MainlandSince are when the partial and mainland-only failures began.
	DegradedSince time.Time `json:"degraded_since,omitzero"`
	MainlandSince time.Time `json:"mainland_since,omitzero"`

	Beats  []Beat                 `json:"beats,omitempty"`
	Events []Event                `json:"events,omitempty"`
	Hours  []bucket               `json:"hours,omitempty"`
	Days   []bucket               `json:"days,omitempty"`
	Alerts map[string]*alertState `json:"alerts,omitempty"`
}

func newState(now time.Time) *state {
	return &state{Status: StatusUnknown, FirstSeen: now, Locations: map[string]*locState{}, Alerts: map[string]*alertState{}}
}

// addBeat keeps a check (every is the monitor's interval) and counts it, with the time it speaks for:
// since the last check from the same place (a location, or the job's pushes), at most an interval. So
// the uptime is a share of time rather than of checks: a job pushing every 10 seconds on a minute's
// interval does not weigh six times the minute it missed, nor does a location retrying every 20
// seconds while it fails.
func (s *state) addBeat(b Beat, every time.Duration) {
	span := every
	for i := len(s.Beats) - 1; i >= 0; i-- {
		if s.Beats[i].Location == b.Location {
			span = min(max(b.At.Sub(s.Beats[i].At), 0), every)
			break
		}
	}
	s.Beats = append(s.Beats, b)
	if len(s.Beats) > keepBeats {
		s.Beats = slices.Delete(s.Beats, 0, len(s.Beats)-keepBeats)
	}
	if b.Status == StatusMaintenance || b.Status == StatusPaused || b.Status == StatusUnknown {
		return
	}
	up := b.Status != StatusDown
	add := func(list []bucket, start int64, keep int) []bucket {
		if len(list) == 0 || list[len(list)-1].Start != start {
			list = append(list, bucket{Start: start})
			if len(list) > keep {
				list = slices.Delete(list, 0, len(list)-keep)
			}
		}
		x := &list[len(list)-1]
		if up {
			x.Up++
			x.UpTime += span.Seconds()
		} else {
			x.Down++
			x.DownTime += span.Seconds()
		}
		if b.OK && b.LatencyMS != nil {
			x.LatencySum += *b.LatencyMS
			x.LatencyN++
		}
		return list
	}
	at := b.At.UTC()
	s.Hours = add(s.Hours, at.Truncate(time.Hour).Unix(), keepHours)
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	s.Days = add(s.Days, day.Unix(), keepDays)
}

func (s *state) addEvent(e Event) {
	s.Events = append(s.Events, e)
	if len(s.Events) > keepEvents {
		s.Events = slices.Delete(s.Events, 0, len(s.Events)-keepEvents)
	}
}

// uptime is the share of the time its checks speak for since from that found the monitor up (every is
// its interval), and the average latency of those that passed; ok is false when there were none.
func (s *state) uptime(from time.Time, hourly bool, every time.Duration) (share, latency float64, ok bool) {
	list := s.Days
	if hourly {
		list = s.Hours
	}
	up, down, lsum, ln := 0.0, 0.0, 0.0, 0
	for _, b := range list {
		if b.Start < from.Unix() {
			continue
		}
		u, d := b.times(every)
		up, down, lsum, ln = up+u, down+d, lsum+b.LatencySum, ln+b.LatencyN
	}
	if up+down == 0 {
		return 0, 0, false
	}
	if ln > 0 {
		latency = lsum / float64(ln)
	}
	return up / (up + down), latency, true
}
