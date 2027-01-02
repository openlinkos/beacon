package bridge

import (
	"context"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

var groupByMachine = []string{"alertname", "service", "machine"}

func (e *routed) ids() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	for _, g := range e.st.Groups() {
		if g.Firing() {
			out[g.Labels["alertname"]+"/"+g.Labels["machine"]] = g.ID
		}
	}
	return out
}

// regrouped is what an installation sees when routing.group_by gains machine while alerts fire: by a
// restart on the new version (restart) or by a change of the settings. The alerts people know stay the
// alerts they are, with their id, their acknowledgement and their silence, and nobody is told of them again;
// they end as one. What begins afterwards is an alert for each machine.
func regrouped(t *testing.T, restart bool) {
	e := newRouted(t) // groups by alertname and service, as up to rc.83
	ctx := context.Background()
	hs := newHookServer(t, 202)
	e.b.d.Config.Agents = []config.Agent{{Name: "defender", Kind: "webhook", URL: hs.srv.URL, Secret: hookSecret, Severities: []string{"warning", "critical"}}}
	calls := func() int {
		e.b.waitWakes()
		hs.mu.Lock()
		defer hs.mu.Unlock()
		return len(hs.bodies)
	}
	all := func() { // what fires is sent again and again, as the judges do
		e.fire("DiskSpaceLow", "shop", "web-1", "warning", true, nil)
		e.fire("DiskSpaceLow", "shop", "web-2", "warning", true, nil)
		e.fire("CPUHigh", "shop", "web-1", "critical", true, nil)
		e.fire("CPUHigh", "shop", "web-2", "critical", true, nil)
		e.fire("ServiceDown", "shop", "", "critical", true, nil)
	}
	all()
	e.after(time.Second)
	before := e.ids()
	if len(before) != 3 || len(e.fs.sends) != 3 || calls() != 3 {
		t.Fatalf("before: %v, %d cards, %d calls", before, len(e.fs.sends), calls())
	}
	if _, err := e.b.Ack(ctx, before["DiskSpaceLow/"], alice, "on it"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Silence(ctx, before["CPUHigh/"], 6*time.Hour, alice, "load test"); err != nil {
		t.Fatal(err)
	}
	e.after(time.Minute)
	e.heard()
	cards := len(e.fs.sends)

	cfg := router.Config{GroupBy: groupByMachine, GroupInterval: 2 * time.Minute, ResolveTimeout: 5 * time.Minute}
	if restart {
		e.r = router.New(cfg, e.st, e.b, func() time.Time { return e.now }, nil)
		e.b.d.AM = e.r
		e.r.Restore(e.st.Groups())
	} else {
		e.r.SetConfig(cfg)
	}
	for range 4 {
		all()
		e.after(time.Minute)
	}
	if got := e.ids(); len(got) != 3 || got["DiskSpaceLow/"] != before["DiskSpaceLow/"] || got["CPUHigh/"] != before["CPUHigh/"] || got["ServiceDown/"] != before["ServiceDown/"] {
		t.Fatalf("the alerts people know changed: %v, before %v", got, before)
	}
	if len(e.fs.sends) != cards || e.heard() != "" || calls() != 3 {
		t.Fatalf("told again: %d cards more, %d calls", len(e.fs.sends)-cards, calls())
	}
	disk, _ := e.st.Group(before["DiskSpaceLow/"])
	cpu, _ := e.st.Group(before["CPUHigh/"])
	if disk.Ack == nil || disk.Ack.By != "Alice" || !disk.Ack.StopsEscalation() || cpu.Silence == nil || !cpu.Silence.Pauses(e.now) || len(disk.Alerts) != 2 {
		t.Fatalf("the acknowledgement %+v, the silence %+v, %d alerts", disk.Ack, cpu.Silence, len(disk.Alerts))
	}

	// an alert that begins now is about its machine alone: a card and a call of its own
	e.fire("DiskSpaceLow", "shop", "web-3", "warning", true, nil)
	e.after(time.Second)
	got := e.ids()
	if len(got) != 4 || got["DiskSpaceLow/web-3"] == "" || len(e.fs.sends) != cards+1 || calls() != 4 || e.heard() != "firing warning" {
		t.Fatalf("a new machine: %v, %d cards more, %d calls", got, len(e.fs.sends)-cards, calls())
	}
	// one without a machine joins its group as before
	e.fire("ServiceDown", "shop", "", "critical", true, map[string]string{"description": "from another location"})
	e.after(time.Second)
	if got := e.ids(); len(got) != 4 || got["ServiceDown/"] != before["ServiceDown/"] {
		t.Fatalf("without a machine: %v", got)
	}

	// the alert people know ends as one, when all of it has ended
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", false, nil)
	e.after(time.Second)
	if g, _ := e.st.Group(before["DiskSpaceLow/"]); !g.Firing() || g.Ack == nil {
		t.Fatalf("one machine recovered: %s, %+v", g.Status, g.Ack)
	}
	e.fire("DiskSpaceLow", "shop", "web-2", "warning", false, nil)
	e.after(time.Second)
	if g, _ := e.st.Group(before["DiskSpaceLow/"]); g.Firing() {
		t.Fatalf("both recovered: %s", g.Status)
	}
	if got := e.ids(); len(got) != 3 {
		t.Fatalf("after it ended: %v", got)
	}
	// and what fires after that is an alert for each machine
	e.heard()
	cards, was := len(e.fs.sends), calls()
	e.after(10 * time.Minute)
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", true, nil)
	e.fire("DiskSpaceLow", "shop", "web-2", "warning", true, nil)
	e.after(time.Second)
	got = e.ids()
	if got["DiskSpaceLow/web-1"] == "" || got["DiskSpaceLow/web-2"] == "" || got["DiskSpaceLow/web-1"] == got["DiskSpaceLow/web-2"] || got["DiskSpaceLow/"] != "" ||
		len(e.fs.sends) != cards+2 || calls() != was+2 {
		t.Fatalf("firing again: %v, %d cards more, %d calls more", got, len(e.fs.sends)-cards, calls()-was)
	}
	var one store.Group
	for _, g := range e.st.Groups() {
		if g.ID == got["DiskSpaceLow/web-1"] {
			one = g
		}
	}
	if one.Ack != nil || one.Silence != nil {
		t.Errorf("the new alert has what the old one had: %+v %+v", one.Ack, one.Silence)
	}
}

func TestGroupingGainsMachineOverARestart(t *testing.T)  { regrouped(t, true) }
func TestGroupingGainsMachineInTheSettings(t *testing.T) { regrouped(t, false) }

// The default inhibit rule holds between a machine's own alerts now that each machine's alert is its own: a
// critical alert inhibits the warning of the same name, service and machine, and not another machine's.
func TestDefaultInhibitByMachine(t *testing.T) {
	e := newRouted(t)
	var ins []router.Inhibit
	for _, in := range config.Defaults().Routing.Inhibit {
		src, dst, err := in.Sets()
		if err != nil {
			t.Fatal(err)
		}
		ins = append(ins, router.Inhibit{Source: src, Target: dst, Equal: in.Equal})
	}
	e.r = router.New(router.Config{GroupBy: groupByMachine, GroupInterval: 2 * time.Minute, ResolveTimeout: 5 * time.Minute, Inhibit: ins}, e.st, e.b, func() time.Time { return e.now }, nil)
	e.b.d.AM = e.r
	e.fire("DiskSpaceLow", "shop", "web-1", "critical", true, nil)
	e.after(time.Second)
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", true, nil)
	e.fire("DiskSpaceLow", "shop", "web-2", "warning", true, nil)
	e.after(time.Second)
	var one, two store.Group
	for _, g := range e.st.Groups() {
		switch g.Labels["machine"] {
		case "web-1":
			one = g
		case "web-2":
			two = g
		}
	}
	// the warning of web-1 is in its machine's alert and says nothing there; the one of web-2 is told
	if len(e.st.Groups()) != 2 || one.Severity != "critical" || len(one.Alerts) != 1 || one.Quiet || two.Quiet || len(two.Inhibited) != 0 || two.Severity != "warning" || len(e.fs.sends) != 2 {
		t.Errorf("web-1: %s, %d alerts; web-2: %s, quiet %v, inhibited %+v; %d cards", one.Severity, len(one.Alerts), two.Severity, two.Quiet, two.Inhibited, len(e.fs.sends))
	}
}
