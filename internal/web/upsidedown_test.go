package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vm"
	"github.com/openlinkos/beacon/internal/web/link"
)

// probesVM answers the evidence's queries: edge-1's check passing and edge-2's failing, both seen a
// moment ago.
type probesVM struct{ at time.Time }

func (v probesVM) labels(loc string, extra ...string) map[string]string {
	l := map[string]string{"service": "git-example-com", "location": loc, "instance": "https://git.example.com/", "module": "http_head", "job": "probe"}
	for i := 0; i+1 < len(extra); i += 2 {
		l[extra[i]] = extra[i+1]
	}
	return l
}

func (v probesVM) Query(context.Context, string) ([]vm.Sample, error) { return nil, nil }

func (v probesVM) QueryAt(_ context.Context, q string, _ time.Time) ([]vm.Sample, error) {
	if strings.HasPrefix(q, "count_over_time(") {
		return nil, nil
	}
	seen := float64(v.at.UnixMilli()) / 1000
	return []vm.Sample{
		{Labels: v.labels("edge-1", "__name__", "beacon_probe_observed_at"), Value: seen},
		{Labels: v.labels("edge-1", "__name__", "beacon_probe_observed_success"), Value: 1},
		{Labels: v.labels("edge-2", "__name__", "beacon_probe_observed_at"), Value: seen},
		{Labels: v.labels("edge-2", "__name__", "beacon_probe_observed_success"), Value: 0},
		{Labels: v.labels("edge-2", "__name__", "probe_failure_info", "reason", "connect"), Value: 1},
	}, nil
}

func (v probesVM) QueryRange(context.Context, string, time.Time, time.Time, time.Duration) ([]vm.Series, error) {
	return []vm.Series{
		{Labels: v.labels("edge-1"), Points: []vm.Point{{T: v.at, V: 1}}},
		{Labels: v.labels("edge-2"), Points: []vm.Point{{T: v.at, V: 0}}},
	}, nil
}

// The alert's page a share link opens says, of an upside-down monitor, what each location's check found
// and what that makes of the monitor, as the console does: a check that reached it makes it down, one
// that did not makes it up; in both languages. Another monitor's checks stay OK and Failing.
func TestAlertPageUpsideDown(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		upside := true
		e := newEnvWithDeps(t, lang, func(d *bridge.Deps) {
			d.VM = probesVM{at: time.Date(2026, 11, 2, 9, 59, 50, 0, time.UTC)}
			d.UpsideDown = func(id string) bool { return upside && id == "git-example-com" }
		})
		tr := func(s string) string { return i18n.T(lang, s) }
		code, body, _ := e.get(e.link(link.AlertPath(e.id)), "")
		if code != 200 {
			t.Fatalf("%s: %d", lang, code)
		}
		for _, want := range []string{
			`<span class="ol-badge ol-badge-danger">` + tr("Reachable") + `</span><span class="ol-cell-sub">` + tr("Upside down: down when it is reachable") + `</span>`,
			`<span class="ol-badge ol-badge-success">` + tr("Unreachable") + `</span><span class="ol-cell-sub">` + tr("Upside down: up when it is unreachable") + `</span>`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the page lacks %q", lang, want)
			}
		}
		if strings.Contains(body, ">"+tr("OK")+"</span>") || strings.Contains(body, ">"+tr("Failing")+"</span>") {
			t.Errorf("%s: an upside-down monitor's checks said as OK or Failing", lang)
		}

		upside = false
		_, body, _ = e.get(e.link(link.AlertPath(e.id)), "")
		if !strings.Contains(body, `<span class="ol-badge ol-badge-success">`+tr("OK")+`</span>`) ||
			!strings.Contains(body, `<span class="ol-badge ol-badge-danger">`+tr("Failing")+`</span>`) || strings.Contains(body, tr("Upside down: down when it is reachable")) {
			t.Errorf("%s: a monitor the right way up", lang)
		}

		// an on-demand check of it: reached is down, and only none reached would end the alert
		check := bridge.Event{ID: "p1", At: e.now, Probes: []store.ProbeObservation{
			{Location: "edge-1", Instance: "https://git.example.com/", Module: "http_head", Status: "ok"},
			{Location: "edge-2", Instance: "https://git.example.com/", Module: "http_head", Status: "failed", Reason: "connect"}}}
		p := e.srv.probeEvent(check, e.srv.labels(), true, true, true)
		if p.Rows[0].State != tr("Reachable") || p.Rows[0].Tone != "danger" || p.Rows[1].State != tr("Unreachable") || p.Rows[1].Tone != "success" ||
			p.Rows[1].Note != tr("Upside down: up when it is unreachable") || p.Summary != e.srv.t("%d reachable, %d unreachable, %d missing", 1, 1, 0) {
			t.Errorf("%s: an on-demand check: %+v", lang, p)
		}
		check.Probes[1].Status = "ok"
		if p := e.srv.probeEvent(check, e.srv.labels(), true, true, true); p.RecoveryHint != "" {
			t.Errorf("%s: every location reaching an upside-down monitor is no recovery: %+v", lang, p)
		}
		check.Probes[0].Status, check.Probes[1].Status = "failed", "failed"
		if p := e.srv.probeEvent(check, e.srv.labels(), true, true, true); p.RecoveryHint == "" {
			t.Errorf("%s: no location reaching it while the alert fires: %+v", lang, p)
		}
	}
}

// A monitor's change of state on the alert's page is said in words, in both languages: the monitor, the
// state it took, why and from where; a group's member's names the group it is in.
func TestAlertPageMonitorChanges(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		e := newEnv(t, lang)
		tr := func(s string, args ...any) string { return i18n.T(lang, s, args...) }
		tl := bridge.Timeline{Events: []bridge.Event{
			{At: e.now, Kind: "monitor", Target: "shop", TargetName: "Shop", Result: "down", FailureReason: "connect",
				Locations: []string{"shop-api"}, LocationNames: []string{"Shop API"}},
			{At: e.now, Kind: "monitor", Target: "shop-api", TargetName: "Shop API", Result: "down", FailureReason: "connect",
				Locations: []string{"edge-1", "edge-9"}, LocationNames: []string{"Europe - Frankfurt"}, MemberOf: "shop"},
			{At: e.now, Kind: "monitor", Target: "shop-web", Result: "up", MemberOf: "shop"},
		}}
		rows := e.srv.events(tl, access{}, e.srv.labels(), "", true)
		want := []eventRow{
			{Text: tr("Monitor %s: %s", "Shop", tr("Down")), Detail: tr("Connection failed") + " · " + tr("from %s", "Shop API")},
			{Text: tr("%s, member of %s: %s", "Shop API", "shop", tr("Down")), Detail: tr("Connection failed") + " · " + tr("from %s", "Europe - Frankfurt, edge-9")},
			{Text: tr("%s, member of %s: %s", "shop-web", "shop", tr("Up"))},
		}
		for i, w := range want {
			if rows[i].Text != w.Text || rows[i].Detail != w.Detail {
				t.Errorf("%s: %q · %q, want %q · %q", lang, rows[i].Text, rows[i].Detail, w.Text, w.Detail)
			}
		}
	}
}
