package web

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
)

// Badges of one monitor, for a README or a wiki: its state, its uptime over a day, 7 days, 30 days, a
// year or a window of the address's own (duration), its latest and average response time, and the days
// its certificate and its domain have left. A badge is public, so it is served only for a
// monitor a public status page shows, at /status/<page>/monitors/<id>/badge.svg?kind=…, and says no more
// than the page does. Its look (style, label, labelColor, color) is in the address too (badgeLookOf).

// MonitorFigures are what a monitor's badges show.
type MonitorFigures struct {
	Name, Status                             string
	Uptime24h, Uptime7d, Uptime30d, Uptime1y *float64
	LatencyMS, AvgLatency24hMS               *float64
	CertDays, DomainDays                     *int
}

// BadgeKinds are the kinds of monitor badge.
var BadgeKinds = []string{"status", "uptime", "uptime-7d", "uptime-30d", "uptime-1y", "response", "avg-response", "cert", "domain"}

var monitorBadgeColours = map[string][2]string{
	"up": {"#15803d", "#ffffff"}, "down": {"#dc2626", "#ffffff"}, "degraded": {"#f5a524", "#452a00"}, "pending": {"#f5a524", "#452a00"},
	"maintenance": {"#2563eb", "#ffffff"}, "paused": {"#8b8d98", "#ffffff"}, "unknown": {"#8b8d98", "#ffffff"},
}

func (s *Server) monitorBadge(w http.ResponseWriter, r *http.Request) {
	page, id, kind := r.PathValue("name"), r.PathValue("monitor"), r.URL.Query().Get("kind")
	if kind == "" {
		kind = "status"
	}
	if s.Status == nil || s.Config == nil || s.MonitorFigures == nil || !slices.Contains(BadgeKinds, kind) || !s.pageShows(page, id) {
		statusNotFound(w)
		return
	}
	f, ok := s.MonitorFigures(id)
	if !ok {
		statusNotFound(w)
		return
	}
	window, windowed := time.Duration(0), r.URL.Query().Has("duration")
	if windowed {
		window, ok = badgeWindow(r.URL.Query().Get("duration"))
		if !ok || kind != "uptime" && kind != "avg-response" || s.MonitorUptime == nil {
			statusNotFound(w)
			return
		}
		f.Uptime24h, f.AvgLatency24hMS = s.MonitorUptime(id, window)
	}
	lang := i18n.Lang(r.URL.Query().Get("lang"))
	if lang != i18n.ZH {
		lang = i18n.EN
	}
	label := f.Name
	if utf8.RuneCountInString(label) > 40 {
		label = string([]rune(label)[:39]) + "…"
	}
	value, col := i18n.T(lang, "No data"), monitorBadgeColours["unknown"]
	share := func(v *float64) {
		if v != nil {
			value = fmt.Sprintf("%.2f%%", *v*100)
			switch {
			case *v >= 0.999:
				col = monitorBadgeColours["up"]
			case *v >= 0.99:
				col = monitorBadgeColours["degraded"]
			default:
				col = monitorBadgeColours["down"]
			}
		}
	}
	days := func(d *int) {
		if d != nil {
			value, col = i18n.T(lang, "%d days", *d), monitorBadgeColours["up"]
			if *d < 14 {
				col = monitorBadgeColours["degraded"]
			}
			if *d < 7 {
				col = monitorBadgeColours["down"]
			}
		}
	}
	switch kind {
	case "status":
		col = monitorBadgeColours[f.Status]
		value = s.monitorStateText(lang, f.Status)
	case "uptime":
		label += " · " + windowName(window, windowed)
		share(f.Uptime24h)
	case "uptime-7d":
		label += " · 7d"
		share(f.Uptime7d)
	case "uptime-30d":
		label += " · 30d"
		share(f.Uptime30d)
	case "uptime-1y":
		label += " · 1y"
		share(f.Uptime1y)
	case "response":
		if f.LatencyMS != nil {
			value, col = fmt.Sprintf("%.0f ms", *f.LatencyMS), monitorBadgeColours["up"]
		}
	case "avg-response":
		label += " · " + windowName(window, windowed)
		if f.AvgLatency24hMS != nil {
			value, col = fmt.Sprintf("%.0f ms", *f.AvgLatency24hMS), monitorBadgeColours["up"]
		}
	case "cert":
		days(f.CertDays)
	case "domain":
		days(f.DomainDays)
	}
	public(w, r, "image/svg+xml; charset=utf-8", []byte(badgeLookOf(r.URL.Query()).svg(label, value, col)+"\n"), true)
}

func (s *Server) monitorStateText(lang i18n.Lang, st string) string {
	switch st {
	case "up":
		return i18n.T(lang, "Up")
	case "down":
		return i18n.T(lang, "Down")
	case "degraded":
		return i18n.T(lang, "Degraded")
	case "pending":
		return i18n.T(lang, "Pending")
	case "maintenance":
		return i18n.T(lang, "Under maintenance")
	case "paused":
		return i18n.T(lang, "Paused")
	}
	return i18n.T(lang, "No data")
}

// pageShows reports whether the status page shows the monitor in one of its components.
func (s *Server) pageShows(page, id string) bool {
	st := s.Config.State()
	p, ok := st.Catalog.StatusPage(page)
	if !ok {
		return false
	}
	for _, c := range p.Components {
		if slices.Contains(st.PageServices(c), id) {
			return true
		}
	}
	return false
}

// badgeWindow reads a badge's duration: hours (720, as Uptime Kuma's badges take it), or a number of
// hours or days (72h, 14d), from an hour to a year.
func badgeWindow(v string) (time.Duration, bool) {
	unit := time.Hour
	switch {
	case strings.HasSuffix(v, "d"):
		v, unit = strings.TrimSuffix(v, "d"), 24*time.Hour
	case strings.HasSuffix(v, "h"):
		v = strings.TrimSuffix(v, "h")
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || time.Duration(n)*unit > monitor.MaxUptimeWindow {
		return 0, false
	}
	return time.Duration(n) * unit, true
}

// windowName is how a badge's label names its window: in days when it is whole days, else in hours.
func windowName(d time.Duration, windowed bool) string {
	switch {
	case !windowed:
		return "24h"
	case d%(24*time.Hour) == 0:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	}
	return strconv.Itoa(int(d/time.Hour)) + "h"
}
