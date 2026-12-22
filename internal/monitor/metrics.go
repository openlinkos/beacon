package monitor

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/metrics"
)

// JudgedMetric is the series the centre writes to VictoriaMetrics, once a minute, of the monitors no
// probe reports, push monitors and groups: 1 while up (or retrying, unless it was down before), 0 while
// down, nothing while paused, in maintenance or not yet known. Its job is beacon, which no machine can
// write as. The status pages read these monitors' history from it, as they read the probes' agreement for
// the others.
const JudgedMetric = "beacon_monitor_up"

// Judged is JudgedMetric at at for each push monitor and group, in the Prometheus text format.
func (e *Evaluator) Judged(at time.Time) []byte {
	var b bytes.Buffer
	ms := e.d.Monitors()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, m := range ms {
		s := e.states[m.ID]
		if m.Probes() || s == nil {
			continue
		}
		v := 1
		switch {
		case s.Status == StatusDegraded || s.outage() != nil:
			v = 0
		case s.Status != StatusUp && s.Status != StatusPending:
			continue
		}
		fmt.Fprintf(&b, "%s%s %d %d\n", JudgedMetric, metrics.Labels("job", "beacon", "monitor", m.ID, "service", m.ID), v, at.UnixMilli())
	}
	return b.Bytes()
}

// metricStates are the states beacon_monitor_status has a series for, 1 for the monitor's own and 0 for
// the rest, so that a rule can say beacon_monitor_status{state="down"} == 1.
var metricStates = []string{StatusUp, StatusDown, StatusDegraded, StatusPending, StatusMaintenance, StatusPaused, StatusUnknown}

// uptimeWindows are the windows of beacon_monitor_uptime_ratio, as the console and the badges have them.
var uptimeWindows = []string{"24h", "7d", "30d", "1y"}

// Metrics exports every monitor as Beacon judged it on /metrics, as Uptime Kuma's monitor_status and
// monitor_response_time do: its state, its latest response time, its uptime and the expiry of its
// certificate and domain. A dashboard or a rule of one's own reads the verdict here rather than each
// location's results. A scrape reads one picture of the monitors, taken at most once a second.
func (e *Evaluator) Metrics(m *metrics.Metrics) {
	type figure struct {
		m   Monitor
		sum Summary
		st  Stats
	}
	var (
		mu    sync.Mutex
		taken time.Time
		last  []figure
	)
	picture := func() []figure {
		mu.Lock()
		defer mu.Unlock()
		if !taken.IsZero() && time.Since(taken) < time.Second {
			return last
		}
		ms := slices.Clone(e.d.Monitors())
		slices.SortFunc(ms, func(a, b Monitor) int { return strings.Compare(a.ID, b.ID) })
		out := make([]figure, 0, len(ms))
		for _, mo := range ms {
			out = append(out, figure{m: mo, sum: e.Summary(mo, 0), st: e.Stats(mo)})
		}
		last, taken = out, time.Now()
		return out
	}
	labels := func(f figure, kv ...string) string {
		return metrics.Labels(append([]string{"monitor", f.m.ID, "type", f.m.Type}, kv...)...)
	}
	m.Register("beacon_monitor_status", "1 for the state Beacon judged each monitor to be in, 0 for the others", "gauge", func() []metrics.Sample {
		var out []metrics.Sample
		for _, f := range picture() {
			for _, st := range metricStates {
				v := 0.0
				if f.sum.Status == st {
					v = 1
				}
				out = append(out, metrics.Sample{Labels: labels(f, "state", st), Value: v})
			}
		}
		return out
	})
	m.Register("beacon_monitor_response_seconds", "The response time of each monitor's latest passing check", "gauge", func() []metrics.Sample {
		var out []metrics.Sample
		for _, f := range picture() {
			if f.sum.LatencyMS != nil {
				out = append(out, metrics.Sample{Labels: labels(f), Value: *f.sum.LatencyMS / 1000})
			}
		}
		return out
	})
	m.Register("beacon_monitor_uptime_ratio", "Each monitor's share of passing checks over the last 24 hours, 7, 30 and 365 days", "gauge", func() []metrics.Sample {
		var out []metrics.Sample
		for _, f := range picture() {
			for i, v := range []*float64{f.st.Uptime24h, f.st.Uptime7d, f.st.Uptime30d, f.st.Uptime1y} {
				if v != nil {
					out = append(out, metrics.Sample{Labels: labels(f, "window", uptimeWindows[i]), Value: *v})
				}
			}
		}
		return out
	})
	expiry := func(at func(Stats) *time.Time) func() []metrics.Sample {
		return func() []metrics.Sample {
			var out []metrics.Sample
			for _, f := range picture() {
				if t := at(f.st); t != nil {
					out = append(out, metrics.Sample{Labels: labels(f), Value: float64(t.Unix())})
				}
			}
			return out
		}
	}
	m.Register("beacon_monitor_cert_expiry_timestamp_seconds", "When the certificate each monitor's checks saw expires", "gauge",
		expiry(func(s Stats) *time.Time { return s.CertExpiresAt }))
	m.Register("beacon_monitor_domain_expiry_timestamp_seconds", "When the domain each monitor's checks looked up expires", "gauge",
		expiry(func(s Stats) *time.Time { return s.DomainExpiresAt }))
}
