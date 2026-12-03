package web

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// A badge's address chooses its style, label and colours as shields.io's do; what cannot be read is
// left as it was, and nothing from the address reaches the SVG but escaped text and #rrggbb colours.
func TestBadgeLooks(t *testing.T) {
	look := func(q string) badgeLook {
		v, err := url.ParseQuery(q)
		if err != nil {
			t.Fatal(err)
		}
		return badgeLookOf(v)
	}
	ok := [2]string{"#15803d", "#ffffff"}
	flat := look("").svg("Shop", "Up", ok)
	if !strings.Contains(flat, `height="20"`) || !strings.Contains(flat, `rx="4"`) || !strings.Contains(flat, `fill="#3f4049"`) ||
		!strings.Contains(flat, `aria-label="Shop: Up"`) || look("style=nonsense").svg("Shop", "Up", ok) != flat {
		t.Errorf("flat, the default: %s", flat)
	}
	if square := look("style=flat-square").svg("Shop", "Up", ok); strings.Contains(square, "rx=") || strings.Contains(square, "clip-path") {
		t.Errorf("flat-square has square corners: %s", square)
	}
	if plastic := look("style=plastic").svg("Shop", "Up", ok); !strings.Contains(plastic, `height="18"`) || !strings.Contains(plastic, "linearGradient") {
		t.Errorf("plastic: %s", plastic)
	}
	big := look("style=for-the-badge").svg("Shop", "Up", ok)
	if !strings.Contains(big, `height="28"`) || !strings.Contains(big, ">SHOP</text>") || !strings.Contains(big, `font-weight="bold">UP</text>`) {
		t.Errorf("for-the-badge: %s", big)
	}
	custom := look("label=Our+shop&labelColor=yellow&color=%23ABC").svg("Shop", "Up", ok)
	if !strings.Contains(custom, ">Our shop</text>") || !strings.Contains(custom, `fill="#dfb317"`) || !strings.Contains(custom, `fill="#aabbcc"`) ||
		!strings.Contains(custom, `fill="#1f2328">Up`) {
		t.Errorf("label and colours: %s", custom)
	}
	if bare := look("label=").svg("Shop", "Up", ok); strings.Contains(bare, "Shop") || strings.Count(bare, "<rect") != 2 || !strings.Contains(bare, `aria-label="Up"`) {
		t.Errorf("an empty label leaves the value alone: %s", bare)
	}
	hostile := look(`label=%3Cscript%3E%22&color=red%22%20onload%3D%22x&labelColor=url(javascript:x)`).svg("Shop", "Up", ok)
	if strings.Contains(hostile, "<script") || strings.Contains(hostile, "onload") || strings.Contains(hostile, "javascript") ||
		!strings.Contains(hostile, "&lt;script&gt;") || !strings.Contains(hostile, `fill="#3f4049"`) || !strings.Contains(hostile, `fill="#15803d"`) {
		t.Errorf("what cannot be read is left as it was, and text is escaped: %s", hostile)
	}
	if long := look("label="+strings.Repeat("x", 80)).svg("Shop", "Up", ok); strings.Contains(long, strings.Repeat("x", 40)) {
		t.Error("a label is at most 40 characters")
	}
}

// The page's, a component's and a monitor's badges take the look from their address.
func TestBadgeLooksServed(t *testing.T) {
	e := newStatusEnv(t)
	uptime := 0.9995
	e.srv.MonitorFigures = func(id string) (MonitorFigures, bool) {
		return MonitorFigures{Name: "API", Status: "up", Uptime24h: &uptime}, id == "api.example.com"
	}
	if b := e.get("/status/public/badge.svg?style=for-the-badge&label=Example"); b.code != 200 || !strings.Contains(b.body, `height="28"`) ||
		!strings.Contains(b.body, ">EXAMPLE</text>") {
		t.Errorf("the page's badge: %d %s", b.code, b.body)
	}
	if b := e.get("/status/public/components/mirrors/badge.svg?style=flat-square&color=blue"); !strings.Contains(b.body, `fill="#007ec6"`) ||
		strings.Contains(b.body, "rx=") {
		t.Errorf("a component's badge: %s", b.body)
	}
	if b := e.get("/status/public/monitors/api.example.com/badge.svg?kind=uptime&style=plastic&label=uptime&labelColor=555"); b.code != 200 ||
		!strings.Contains(b.body, ">uptime</text>") || !strings.Contains(b.body, ">99.95%</text>") || !strings.Contains(b.body, `fill="#555555"`) ||
		!strings.Contains(b.body, "linearGradient") {
		t.Errorf("a monitor's badge: %d %s", b.code, b.body)
	}
}

// A monitor's badges of every kind: uptime by window, the latest and the average response time, and the
// days its certificate and its domain have left, toned by how soon; an unknown kind is not found.
func TestMonitorBadgeKinds(t *testing.T) {
	e := newStatusEnv(t)
	day, week, month, year, latest, avg := 1.0, 0.995, 0.98, 0.9999, 84.0, 120.4
	cert, domain := 40, 5
	e.srv.MonitorFigures = func(id string) (MonitorFigures, bool) {
		return MonitorFigures{Name: "API", Status: "up", Uptime24h: &day, Uptime7d: &week, Uptime30d: &month, Uptime1y: &year,
			LatencyMS: &latest, AvgLatency24hMS: &avg, CertDays: &cert, DomainDays: &domain}, id == "api.example.com"
	}
	for kind, want := range map[string][]string{
		"uptime-7d":    {">API · 7d</text>", ">99.50%</text>", `fill="#f5a524"`},
		"uptime-30d":   {">API · 30d</text>", ">98.00%</text>", `fill="#dc2626"`},
		"uptime-1y":    {">API · 1y</text>", ">99.99%</text>", `fill="#15803d"`},
		"response":     {">84 ms</text>"},
		"avg-response": {">API · 24h</text>", ">120 ms</text>"},
		"cert":         {">40 days</text>", `fill="#15803d"`},
		"domain":       {">5 days</text>", `fill="#dc2626"`},
	} {
		b := e.get("/status/public/monitors/api.example.com/badge.svg?kind=" + kind)
		for _, w := range want {
			if b.code != 200 || !strings.Contains(b.body, w) {
				t.Errorf("%s: no %s in %d %s", kind, w, b.code, b.body)
			}
		}
	}
	if b := e.get("/status/public/monitors/api.example.com/badge.svg?kind=uptime-5y"); b.code != 404 {
		t.Errorf("an unknown kind: %d", b.code)
	}
}

// A monitor's uptime and average response time over a window its address names: in hours (as Uptime
// Kuma's badges take it) or days, up to a year; any other duration, or one on another kind, is not found.
func TestMonitorBadgeWindows(t *testing.T) {
	e := newStatusEnv(t)
	day := 1.0
	e.srv.MonitorFigures = func(id string) (MonitorFigures, bool) {
		return MonitorFigures{Name: "API", Status: "up", Uptime24h: &day}, id == "api.example.com"
	}
	var asked []time.Duration
	e.srv.MonitorUptime = func(_ string, w time.Duration) (*float64, *float64) {
		asked = append(asked, w)
		share, avg := 0.995, 97.6
		return &share, &avg
	}
	for path, want := range map[string]string{
		"?kind=uptime&duration=720":       ">API · 30d</text>",
		"?kind=uptime&duration=72h":       ">API · 3d</text>",
		"?kind=avg-response&duration=14d": ">98 ms</text>",
		"?kind=uptime&duration=365d":      ">99.50%</text>",
		"?kind=avg-response&duration=36":  ">API · 36h</text>",
		"?kind=uptime":                    ">100.00%</text>",
	} {
		if b := e.get("/status/public/monitors/api.example.com/badge.svg" + path); b.code != 200 || !strings.Contains(b.body, want) {
			t.Errorf("%s: no %s in %d %s", path, want, b.code, b.body)
		}
	}
	if len(asked) != 5 || !slices.Contains(asked, 720*time.Hour) || !slices.Contains(asked, 36*time.Hour) {
		t.Errorf("windows asked: %v", asked)
	}
	for _, path := range []string{"?kind=uptime&duration=0", "?kind=uptime&duration=366d", "?kind=uptime&duration=week", "?kind=status&duration=24h",
		"?kind=uptime&duration="} {
		if b := e.get("/status/public/monitors/api.example.com/badge.svg" + path); b.code != 404 {
			t.Errorf("%s: %d", path, b.code)
		}
	}
}
