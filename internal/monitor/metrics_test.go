package monitor

import (
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/metrics"
)

// TestMetrics: /metrics carries every monitor as Beacon judged it: 1 for its state and 0 for the others,
// its latest response time in seconds, its uptime by window and the expiry its checks saw; a monitor
// nobody has checked has its state (unknown) and nothing it has no figure for.
func TestMetrics(t *testing.T) {
	quiet := Monitor{ID: "quiet", Name: "Quiet", Type: TypeTCP, Target: "db.example.com:5432"}
	h := newHarness(t, web(0), quiet)
	reg := metrics.New("test")
	h.e.Metrics(reg)
	cert := h.now.Add(30 * 24 * time.Hour)
	h.now = h.now.Add(time.Minute)
	h.e.Observe([]Result{{Monitor: "web", Location: "us", At: h.now, OK: true, Latency: 250 * time.Millisecond, CertExpiry: cert}})
	h.e.Tick()

	rec := httptest.NewRecorder()
	reg.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	b, _ := io.ReadAll(rec.Body)
	out := string(b)
	for _, want := range []string{
		`beacon_monitor_status{monitor="web",type="http",state="up"} 1`,
		`beacon_monitor_status{monitor="web",type="http",state="down"} 0`,
		`beacon_monitor_status{monitor="quiet",type="tcp",state="unknown"} 1`,
		`beacon_monitor_response_seconds{monitor="web",type="http"} 0.25`,
		`beacon_monitor_uptime_ratio{monitor="web",type="http",window="24h"} 1`,
		`beacon_monitor_uptime_ratio{monitor="web",type="http",window="7d"} 1`,
		`beacon_monitor_cert_expiry_timestamp_seconds{monitor="web",type="http"} ` + strconv.FormatFloat(float64(cert.Unix()), 'g', -1, 64),
		"# TYPE beacon_monitor_status gauge",
	} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
	for _, absent := range []string{`beacon_monitor_response_seconds{monitor="quiet"`, `beacon_monitor_uptime_ratio{monitor="quiet"`,
		`beacon_monitor_domain_expiry_timestamp_seconds{`} {
		if strings.Contains(out, absent) {
			t.Errorf("%s without a figure:\n%s", absent, out)
		}
	}
	if i, j := strings.Index(out, `monitor="quiet"`), strings.Index(out, `monitor="web"`); i < 0 || j < 0 || i > j {
		t.Error("monitors are not in the order of their ids")
	}
}

// TestJudged: the series the status pages read for the monitors no probe reports is 1 for a push monitor
// or a group that is up (or retrying), 0 for one that is down, and nothing for one not yet known or
// paused; probed monitors have their probes' results instead.
func TestJudged(t *testing.T) {
	child := web(0)
	child.Parent = "site"
	h := newHarness(t, Monitor{ID: "backup", Type: TypePush, Interval: 3600}, Monitor{ID: "nightly", Type: TypePush, Interval: 3600},
		Monitor{ID: "site", Type: TypeGroup}, child, Monitor{ID: "old", Type: TypePush, Interval: 3600, Paused: true})
	h.e.Tick()
	if out := string(h.e.Judged(h.now)); out != "" {
		t.Fatalf("nothing is known yet:\n%s", out)
	}
	h.now = h.now.Add(time.Minute)
	h.e.Observe([]Result{{Monitor: "backup", At: h.now, OK: true}, {Monitor: "nightly", At: h.now, OK: false, Reason: "failed"},
		{Monitor: "web", Location: "us", At: h.now, OK: true}})
	h.e.Tick()
	ms := strconv.FormatInt(h.now.UnixMilli(), 10)
	want := `beacon_monitor_up{job="beacon",monitor="backup",service="backup"} 1 ` + ms + "\n" +
		`beacon_monitor_up{job="beacon",monitor="nightly",service="nightly"} 0 ` + ms + "\n" +
		`beacon_monitor_up{job="beacon",monitor="site",service="site"} 1 ` + ms + "\n"
	if out := string(h.e.Judged(h.now)); out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

// TestUptimeWindow: a window within two days counts by the hour, a longer one by whole days; none
// beyond a year, and none before anything was counted.
func TestUptimeWindow(t *testing.T) {
	h := newHarness(t, web(0))
	m := h.monitors[0]
	if _, _, ok := h.e.Uptime(m, time.Hour); ok {
		t.Fatal("an uptime before any check")
	}
	h.check("web", map[string]bool{"us": true})
	h.check("web", map[string]bool{"us": false})
	h.check("web", map[string]bool{"us": true})
	h.check("web", map[string]bool{"us": true})
	for _, d := range []time.Duration{time.Hour, 48 * time.Hour, 72 * time.Hour, 365 * 24 * time.Hour} {
		share, lat, ok := h.e.Uptime(m, d)
		if !ok || share != 0.75 || lat != 120 {
			t.Errorf("%s: %v %v %v", d, share, lat, ok)
		}
	}
	for _, d := range []time.Duration{0, -time.Hour, MaxUptimeWindow + time.Hour} {
		if _, _, ok := h.e.Uptime(m, d); ok {
			t.Errorf("%s answered", d)
		}
	}
}
