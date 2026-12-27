package bridge

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vm"
)

// What monitors need of the bridge: the tokens jobs push with, and the response times the probes wrote.

// PushTokenName is the name of a push monitor's token. Heartbeats enrolled before monitors had the same
// name, so their jobs keep pushing.
func PushTokenName(id string) string { return "heartbeat-" + id }

// PushToken issues a push monitor's token, or replaces it with rotate: it writes only that monitor's
// pushes (heartbeat:write, the monitor as its subject). The secret is shown once, here.
func (b *Bridge) PushToken(ctx context.Context, who Actor, id string, rotate bool) (EnrolledNode, error) {
	name := PushTokenName(id)
	if _, exists := b.token(name); exists && !rotate {
		return EnrolledNode{}, fmt.Errorf("%w: %s has a push token already; rotate to replace it", store.ErrExists, id)
	}
	via := who.Via
	if via == "" {
		via = "api"
	}
	secret, tok, err := b.d.Store.CreateSubjectTokenRecorded(name, id, []string{"heartbeat:write"}, enrollTTL, who.Name, rotate,
		func(old *store.Token, t store.Token) []store.AuditEntry {
			action := "push_token"
			if old != nil {
				action = "push_token_rotate"
			}
			return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: via, Run: who.Run, Reason: who.Reason, Action: action, Target: t.Name, Detail: "monitor " + id}}
		})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return EnrolledNode{}, unrecorded("push_token", name)
	case err != nil:
		return EnrolledNode{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	b.echo(ctx, b.t("%s issued a push token for monitor %s via %s", who.Name, id, b.viaName(via)))
	return EnrolledNode{Secret: secret, Token: tok}, nil
}

// RecordStatsCleared writes the audit entry for clearing a monitor's statistics, before they are
// cleared, and echoes it to the alert chat: history is never forgotten without a record of who had it
// forgotten.
func (b *Bridge) RecordStatsCleared(ctx context.Context, who Actor, id string) error {
	via := who.Via
	if via == "" {
		via = "api"
	}
	if err := b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: via, Run: who.Run, Reason: who.Reason, Action: "monitor_clear_stats", Target: id,
		Detail: "uptime, response times, latest checks and changes of state kept by Beacon"}); err != nil {
		return unrecorded("monitor_clear_stats", id)
	}
	b.echo(ctx, b.t("%s cleared the statistics of monitor %s via %s", who.Name, id, b.viaName(via)))
	return nil
}

// HasPushToken reports whether a push monitor has its token.
func (b *Bridge) HasPushToken(id string) bool {
	_, ok := b.token(PushTokenName(id))
	return ok
}

// RevokePushToken revokes a removed push monitor's token, if it has one.
func (b *Bridge) RevokePushToken(id string) {
	if _, ok := b.token(PushTokenName(id)); ok {
		_ = b.d.Store.RevokeToken(PushTokenName(id))
	}
}

// LatencySeries is one location's response times, in milliseconds.
type LatencySeries struct {
	Location string       `json:"location"`
	Points   [][2]float64 `json:"points"` // [unix seconds, milliseconds]
}

// MonitorLatency reads a monitor's response times by location from VictoriaMetrics, over from to to at
// step, as the probes wrote them. ok is false when VictoriaMetrics cannot be read.
func (b *Bridge) MonitorLatency(ctx context.Context, id string, from, to time.Time, step time.Duration) ([]LatencySeries, bool) {
	rq, ok := b.rt().VM.(RangeQuerier)
	if !ok || rq == nil || !catalog.LabelValueOK(id) {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, evidenceTimeout)
	defer cancel()
	q := `avg by (location) (avg_over_time(probe_duration_seconds{job="probe",monitor="` + id + `"}[` + strconv.Itoa(int(max(step, time.Minute).Seconds())) + `s]))`
	series, err := rq.QueryRange(ctx, q, from, to, step)
	if err != nil {
		return nil, false
	}
	out := make([]LatencySeries, 0, len(series))
	for _, s := range series {
		ls := LatencySeries{Location: s.Labels["location"], Points: make([][2]float64, 0, len(s.Points))}
		for _, p := range s.Points {
			ls.Points = append(ls.Points, [2]float64{float64(p.T.Unix()), p.V * 1000})
		}
		out = append(out, ls)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Location < out[j].Location })
	return out, true
}

// exactRanger answers a range query at exactly the times asked (vm.Client.QueryRangeExact).
type exactRanger interface {
	QueryRangeExact(ctx context.Context, query string, start, end time.Time, step time.Duration) ([]vm.Series, error)
}

// ResponseTimes are the average response times of the monitors' passing checks in milliseconds, by
// monitor, in each of the n slots of width after start, as the probes wrote them to VictoriaMetrics: one
// query for all of them. A slot without a passing check is nil. ok is false when VictoriaMetrics cannot be
// read before ctx is done.
func (b *Bridge) ResponseTimes(ctx context.Context, start time.Time, width time.Duration, n int) (out map[string][]*float64, ok bool) {
	rq, isRange := b.rt().VM.(RangeQuerier)
	if !isRange || rq == nil {
		return nil, false
	}
	ask := rq.QueryRange
	if e, ok := rq.(exactRanger); ok {
		ask = e.QueryRangeExact
	}
	// thirty looks at each location's latest check in a slot: enough for an average, and cheap over months
	look := max(width/30, time.Minute)
	q := fmt.Sprintf(`avg by (monitor) (avg_over_time((probe_duration_seconds{job="probe",monitor!=""} and (probe_success{job="probe",monitor!=""} == 1))[%ds:%ds]))`,
		int(width.Seconds()), int(look.Seconds()))
	series, err := ask(ctx, q, start.Add(width), start.Add(time.Duration(n)*width), width)
	if err != nil {
		return nil, false
	}
	out = make(map[string][]*float64, len(series))
	for _, s := range series {
		slots := make([]*float64, n)
		for _, p := range s.Points { // a slot's value stands at its end
			if i := int(math.Round(float64(p.T.Sub(start))/float64(width))) - 1; i >= 0 && i < n && !math.IsNaN(p.V) {
				slots[i] = new(p.V * 1000)
			}
		}
		out[s.Labels["monitor"]] = slots
	}
	return out, true
}

// MonitorAlert is one time a monitor's being down fired: when it began and the alert group it is in.
type MonitorAlert struct {
	Began time.Time
	Group string
}

// maxMonitorAlerts is how many of the latest episodes MonitorAlerts looks at.
const maxMonitorAlerts = 2000

// MonitorAlerts are the ServiceDown alerts that fired since since, by monitor, the newest first: those of
// the groups Beacon keeps and of the episodes it archived from them.
func (b *Bridge) MonitorAlerts(ctx context.Context, since time.Time) (map[string][]MonitorAlert, error) {
	rows, err := b.d.Store.IncidentEpisodeRecords(ctx, store.IncidentEpisodeFilter{Since: since, Until: b.now().Add(time.Minute), RetainedFrom: since, Limit: maxMonitorAlerts})
	if err != nil {
		return nil, err
	}
	down := map[string]bool{} // group: whether it is of monitors that are down
	out := map[string][]MonitorAlert{}
	for _, r := range rows {
		if g := r.Current; g != nil {
			for _, a := range g.Alerts {
				if a.Labels["alertname"] == monitorDown && a.Labels["service"] != "" {
					out[a.Labels["service"]] = append(out[a.Labels["service"]], MonitorAlert{Began: a.StartsAt, Group: g.ID})
				}
			}
			continue
		}
		is, seen := down[r.Group]
		if !seen {
			g, ok := b.d.Store.Group(r.Group)
			is = ok && (g.Labels["alertname"] == monitorDown || g.Common["alertname"] == monitorDown)
			down[r.Group] = is
		}
		if is {
			for _, id := range r.Archived.Services {
				out[id] = append(out[id], MonitorAlert{Began: r.Archived.Started, Group: r.Group})
			}
		}
	}
	return out, nil
}

// monitorDown is the alert a monitor raises while it is down (monitor.AlertDown).
const monitorDown = "ServiceDown"
