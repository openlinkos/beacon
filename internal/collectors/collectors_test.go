package collectors

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func TestMain(m *testing.M) { quick.Main(m) }

type sample struct {
	name   string
	labels map[string]string
	value  float64
	ts     int64
}

func push(t *Tracker, subject string, at time.Time, samples ...sample) {
	p := t.Begin(subject, at)
	for _, s := range samples {
		p.Observe(s.name, func(k string) (string, bool) { v, ok := s.labels[k]; return v, ok }, s.value, s.ts)
	}
	p.End()
}

// collection is what a collector writes of one collection: two CPUs' counters, memory, load and filesystems.
func collection(ts int64, idle, busy float64) []sample {
	return []sample{
		{"beacon_probe_build_info", map[string]string{"version": "0.3.0"}, 1, ts},
		{"node_cpu_seconds_total", map[string]string{"cpu": "0", "mode": "idle"}, idle / 2, ts},
		{"node_cpu_seconds_total", map[string]string{"cpu": "1", "mode": "idle"}, idle / 2, ts},
		{"node_cpu_seconds_total", map[string]string{"cpu": "0", "mode": "user"}, busy / 2, ts},
		{"node_cpu_seconds_total", map[string]string{"cpu": "1", "mode": "system"}, busy / 2, ts},
		{"node_memory_MemTotal_bytes", nil, 8e9, ts},
		{"node_memory_MemAvailable_bytes", nil, 6e9, ts},
		{"node_load1", nil, 0.42, ts},
		{"node_filesystem_size_bytes", map[string]string{"mountpoint": "/"}, 100e9, ts},
		{"node_filesystem_avail_bytes", map[string]string{"mountpoint": "/"}, 35e9, ts},
		{"node_filesystem_size_bytes", map[string]string{"mountpoint": "/data"}, 500e9, ts},
		{"node_filesystem_avail_bytes", map[string]string{"mountpoint": "/data"}, 5e9, ts},
		{"node_network_receive_bytes_total", map[string]string{"device": "eth0"}, 1, ts},
	}
}

func near(p *float64, want float64) bool { return p != nil && math.Abs(*p-want) < 1e-6 }

func TestTrackerReadsAPush(t *testing.T) {
	tr := NewTracker()
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if _, ok := tr.Last("box"); ok {
		t.Fatal("a machine that said nothing is known")
	}

	// the first push: everything but CPU, which is the share of the time between two pushes
	push(tr, "box", t0, collection(t0.UnixMilli(), 1000, 100)...)
	said, ok := tr.Last("box")
	if !ok || said.Version != "0.3.0" || !said.LastSeen.Equal(t0) || said.CPU != nil {
		t.Fatalf("after one push: %+v", said)
	}
	if !near(said.Memory, 25) || !near(said.Load1, 0.42) || !near(said.Disk, 65) {
		t.Errorf("memory %v, load %v, disk %v; want 25, 0.42, 65", said.Memory, said.Load1, said.Disk)
	}

	// the second: of 30 CPU seconds since, 24 were idle
	t1 := t0.Add(15 * time.Second)
	push(tr, "box", t1, collection(t1.UnixMilli(), 1024, 106)...)
	if said, _ = tr.Last("box"); !near(said.CPU, 20) || !said.LastSeen.Equal(t1) {
		t.Fatalf("after two pushes: cpu %v, seen %s", said.CPU, said.LastSeen)
	}

	// a push after an outage carries several collections, oldest first: the figures are the newest's, and
	// the CPU is counted from the collection before the outage to it
	t2, t3 := t1.Add(15*time.Second), t1.Add(30*time.Second)
	both := append(collection(t2.UnixMilli(), 1030, 130), collection(t3.UnixMilli(), 1054, 112)...)
	push(tr, "box", t3.Add(time.Second), both...)
	if said, _ = tr.Last("box"); !near(said.CPU, 100*(1-30.0/36)) {
		t.Errorf("after a push of two collections: cpu %v", *said.CPU)
	}
	// and the same two the other way round give the same
	tr.Forget("box")
	push(tr, "box", t1, collection(t1.UnixMilli(), 1024, 106)...)
	push(tr, "box", t3, append(collection(t3.UnixMilli(), 1054, 112), collection(t2.UnixMilli(), 1030, 130)...)...)
	if said, _ = tr.Last("box"); !near(said.CPU, 100*(1-30.0/36)) {
		t.Errorf("collections newest first: cpu %v", said.CPU)
	}

	// counters that went back (the machine restarted) give no figure, and the next push has one again
	t4 := t3.Add(15 * time.Second)
	push(tr, "box", t4, collection(t4.UnixMilli(), 10, 2)...)
	if said, _ = tr.Last("box"); said.CPU != nil {
		t.Errorf("after a restart: cpu %v", *said.CPU)
	}
	t5 := t4.Add(15 * time.Second)
	push(tr, "box", t5, collection(t5.UnixMilli(), 25, 17)...)
	if said, _ = tr.Last("box"); !near(said.CPU, 50) {
		t.Errorf("after the restart's second push: cpu %v", said.CPU)
	}

	// a push without the figures keeps them, and says the machine wrote
	push(tr, "box", t5.Add(time.Minute), sample{"node_network_receive_bytes_total", nil, 1, 0})
	if said, _ = tr.Last("box"); !said.LastSeen.Equal(t5.Add(time.Minute)) || !near(said.Memory, 25) {
		t.Errorf("after a push without figures: %+v", said)
	}
	tr.Heard("box", t5.Add(2*time.Minute))
	if said, _ = tr.Last("box"); !said.LastSeen.Equal(t5.Add(2 * time.Minute)) {
		t.Errorf("after a remote write: %+v", said)
	}

	// one entry a subject, whatever it sends; gone with its token
	for i := range 50 {
		push(tr, "box", t5, collection(t5.UnixMilli()+int64(i), 1, 1)...)
		push(tr, fmt.Sprintf("m%d", i%5), t5, collection(t5.UnixMilli(), 1, 1)...)
	}
	if tr.Len() != 6 {
		t.Errorf("%d subjects kept, want 6", tr.Len())
	}
	tr.Keep(func(s string) bool { return s == "box" })
	if tr.Len() != 1 {
		t.Errorf("%d subjects kept, want box alone", tr.Len())
	}

	// a tracker that is not there takes nothing
	var none *Tracker
	push(none, "box", t0, collection(1, 1, 1)...)
	none.Heard("box", t0)
	none.Forget("box")
	none.Keep(func(string) bool { return false })
	if _, ok := none.Last("box"); ok || none.Len() != 0 {
		t.Error("a nil tracker knows something")
	}
}

func TestViewOf(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	c := targets.DefaultCollection()
	cpu := 12.5
	fresh := Said{Version: "0.3.1", LastSeen: now.Add(-20 * time.Second), CPU: &cpu, Memory: &cpu}
	installed := store.MachineCollector{Version: "0.3.0", Installed: now.Add(-time.Hour), Job: "j1"}
	slow := c
	slow.IntervalSeconds = 120
	for _, tc := range []struct {
		name  string
		rec   store.MachineCollector
		has   bool
		said  Said
		heard bool
		c     targets.Collection
		state string
		ver   string
	}{
		{"nothing", store.MachineCollector{}, false, Said{}, false, c, StateNone, ""},
		{"being installed", store.MachineCollector{Pending: store.CollectorInstalling, Job: "j1"}, true, Said{}, false, c, StateInstalling, ""},
		{"upgraded while it reports", store.MachineCollector{Version: "0.3.0", Installed: now.Add(-time.Hour), Pending: store.CollectorInstalling}, true, fresh, true, c, StateInstalling, "0.3.1"},
		{"just installed", store.MachineCollector{Version: "0.3.0", Installed: now.Add(-30 * time.Second)}, true, Said{}, false, c, StateInstalling, "0.3.0"},
		{"just installed, heard only before", store.MachineCollector{Version: "0.3.0", Installed: now.Add(-10 * time.Second)}, true, fresh, true, c, StateInstalling, "0.3.0"},
		{"installed and never heard", installed, true, Said{}, false, c, StateSilent, "0.3.0"},
		{"reporting", installed, true, fresh, true, c, StateReporting, "0.3.1"},
		{"silent for over a minute", installed, true, Said{Version: "0.3.1", LastSeen: now.Add(-61 * time.Second), CPU: &cpu}, true, c, StateSilent, "0.3.1"},
		{"three intervals of two minutes", installed, true, Said{Version: "0.3.1", LastSeen: now.Add(-5 * time.Minute), CPU: &cpu}, true, slow, StateReporting, "0.3.1"},
		{"being removed", store.MachineCollector{Version: "0.3.0", Installed: now.Add(-time.Hour), Pending: store.CollectorRemoving}, true, fresh, true, c, StateReporting, "0.3.1"},
		{"installed by hand", store.MachineCollector{}, false, fresh, true, c, StateReporting, "0.3.1"},
		{"installed by hand, gone", store.MachineCollector{}, false, Said{LastSeen: now.Add(-time.Hour)}, true, c, StateSilent, ""},
	} {
		v := ViewOf(tc.rec, tc.has, tc.said, tc.heard, tc.c, now)
		if v.State != tc.state || v.Version != tc.ver || v.IntervalSeconds != tc.c.IntervalSeconds {
			t.Errorf("%s: %+v, want %s %q", tc.name, v, tc.state, tc.ver)
		}
		if (v.CPU != nil) != (tc.state == StateReporting) {
			t.Errorf("%s: figures are shown only of a collector that reports: %+v", tc.name, v)
		}
	}
	if SilentAfter(5) != time.Minute || SilentAfter(15) != time.Minute || SilentAfter(60) != 3*time.Minute || SilentAfter(300) != 15*time.Minute {
		t.Error("silent after three intervals, and at least a minute")
	}
}

// TestCollectionInForce is the function the gateway's Deps.Collection is given.
func TestCollectionInForce(t *testing.T) {
	st, _ := quick.Store(t)
	inForce := Collection(st)
	if c := inForce("tokyo-1"); c != nil {
		t.Fatalf("a subject that is no machine got %+v", c)
	}
	g, err := st.SaveMachineGroup(store.MachineGroup{Name: "edge"}, "alice", "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []store.Machine{{Name: "box", Address: "192.0.2.1", User: "root"}, {Name: "web", Address: "192.0.2.2", User: "root", Groups: []string{g.ID}}} {
		if err := st.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	if c := inForce("box"); c == nil || c.IntervalSeconds != 15 || !c.Plugins["cpu"] || c.Plugins["systemd"] {
		t.Fatalf("the built-in default: %+v", c)
	}
	fast := targets.DefaultCollection()
	fast.IntervalSeconds = 5
	fast.Security.Logins = true
	if _, err := st.SetCollection(store.CollectionGroup, g.ID, &fast, "alice", "test"); err != nil {
		t.Fatal(err)
	}
	if c := inForce("web"); c == nil || c.IntervalSeconds != 5 || !c.Security.Logins {
		t.Errorf("a machine in the group: %+v", c)
	}
	if c := inForce("box"); c == nil || c.IntervalSeconds != 15 {
		t.Errorf("a machine outside it: %+v", c)
	}

	// what MachineDown is judged for: machines with a collector installed and nothing running on them
	now := time.Now().UTC()
	for name, rec := range map[string]store.MachineCollector{
		"box": {Installed: now, Token: "host-box"},
		"web": {Installed: now, Token: "host-web"},
	} {
		if err := st.UpdateMachineCollector(name, func(c *store.MachineCollector) bool { *c = rec; return true }); err != nil {
			t.Fatal(err)
		}
	}
	slow := targets.DefaultCollection()
	slow.IntervalSeconds = 120
	if _, err := st.SetCollection(store.CollectionMachine, "box", &slow, "alice", "test"); err != nil {
		t.Fatal(err)
	}
	got := map[string]time.Duration{}
	for _, c := range Judged(st)() {
		got[c.Name] = c.Silent
	}
	if len(got) != 2 || got["box"] != 6*time.Minute || got["web"] != time.Minute {
		t.Errorf("judged: %v", got)
	}
	if err := st.UpdateMachineCollector("web", func(c *store.MachineCollector) bool { c.Pending = store.CollectorInstalling; return true }); err != nil {
		t.Fatal(err)
	}
	if j := Judged(st)(); len(j) != 1 || j[0].Name != "box" {
		t.Errorf("a machine being upgraded is judged: %+v", j)
	}

	// the list's last word: the tracker's, or what was seen before Beacon restarted
	tr := NewTracker()
	said := SaidBy(tr, func(m string) time.Time {
		if m == "web" {
			return now
		}
		return time.Time{}
	})
	if s, ok := said("web"); !ok || !s.LastSeen.Equal(now) {
		t.Errorf("seen before the restart: %+v %v", s, ok)
	}
	if _, ok := said("box"); ok {
		t.Error("a machine never seen said something")
	}
	tr.Heard("box", now)
	tr.Heard("gone", now)
	if _, _, err := st.CreateSubjectToken("host-box", "box", []string{"host:write"}, time.Hour, "test"); err != nil {
		t.Fatal(err)
	}
	KeepHosts(tr, st)
	if _, ok := tr.Last("box"); !ok || tr.Len() != 1 {
		t.Errorf("after the tokens were looked at: %d kept", tr.Len())
	}
}
