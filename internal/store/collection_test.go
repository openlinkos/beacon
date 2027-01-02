package store

import (
	"errors"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/targets"
)

func TestCollectionNarrowestWins(t *testing.T) {
	s, _ := open(t)
	group := func(name, parent string) string {
		t.Helper()
		g, err := s.SaveMachineGroup(MachineGroup{Name: name, Parent: parent}, "alice", "test")
		if err != nil {
			t.Fatal(err)
		}
		return g.ID
	}
	edge := group("edge", "")
	asia := group("asia", edge)
	tokyo := group("tokyo", asia)
	db := group("db", "")
	for name, groups := range map[string][]string{"plain": nil, "t1": {tokyo}, "a1": {asia}, "both": {tokyo, db}, "d1": {db}} {
		if err := s.PutMachine(Machine{Name: name, Address: "192.0.2.1", User: "root", Groups: groups}); err != nil {
			t.Fatal(err)
		}
	}
	every := func(n int) *targets.Collection {
		c := targets.DefaultCollection()
		c.IntervalSeconds = n
		return &c
	}
	want := func(why string, m map[string]int) {
		t.Helper()
		all := s.CollectionsInForce()
		for name, n := range m {
			if got := s.CollectionFor(name); got.Collection.IntervalSeconds != n {
				t.Errorf("%s: %s collects every %d s (from %s %s), want %d", why, name, got.Collection.IntervalSeconds, got.Scope, got.Name, n)
			}
			if _, is := all[name]; is != (name != "nobody") || is && all[name].Collection.IntervalSeconds != n {
				t.Errorf("%s: read at once, %s collects every %d s, want %d", why, name, all[name].Collection.IntervalSeconds, n)
			}
		}
	}

	want("nothing set", map[string]int{"plain": 15, "t1": 15, "both": 15, "nobody": 15})
	if c := s.Collection(CollectionDefault, ""); c == nil || c.IntervalSeconds != 15 || !c.Plugins["cpu"] {
		t.Fatalf("the built-in default: %+v", c)
	}
	if c := s.Collection(CollectionMachine, "t1"); c != nil {
		t.Fatalf("a machine without an override has %+v", c)
	}

	set := func(scope, name string, c *targets.Collection) CollectionChange {
		t.Helper()
		ch, err := s.SetCollection(scope, name, c, "alice", "console")
		if err != nil {
			t.Fatal(err)
		}
		return ch
	}
	if ch := set(CollectionDefault, "", every(30)); ch.Version == 0 || ch.Before != nil || ch.After.IntervalSeconds != 30 || ch.Name != "" {
		t.Fatalf("the first change: %+v", ch)
	}
	want("the default", map[string]int{"plain": 30, "t1": 30, "both": 30})
	set(CollectionGroup, edge, every(60))
	want("a group far above", map[string]int{"plain": 30, "t1": 60, "a1": 60, "both": 60, "d1": 30})
	set(CollectionGroup, tokyo, every(10))
	want("the machine's own group before one above it", map[string]int{"t1": 10, "a1": 60, "both": 10})
	set(CollectionGroup, db, every(20))
	want("of two groups the deeper", map[string]int{"both": 10, "d1": 20})
	if got := s.CollectionFor("both"); got.Scope != CollectionGroup || got.Name != tokyo {
		t.Errorf("where both's comes from: %+v", got)
	}
	set(CollectionMachine, "both", every(5))
	want("the machine's own first", map[string]int{"both": 5, "t1": 10})
	if got := s.CollectionForGroup(asia); got.Collection.IntervalSeconds != 60 || got.Scope != CollectionGroup || got.Name != edge {
		t.Errorf("in force for a group without its own: %+v", got)
	}
	if got := s.CollectionForGroup(tokyo); got.Collection.IntervalSeconds != 10 || got.Name != tokyo {
		t.Errorf("in force for a group with its own: %+v", got)
	}

	// a change that changes nothing is not kept; one left out is filled from the built-in default
	if ch := set(CollectionMachine, "both", every(5)); ch.Version != 0 {
		t.Errorf("the same again was kept as version %d", ch.Version)
	}
	bare := &targets.Collection{IntervalSeconds: 5, Plugins: map[string]bool{"systemd": true, "cpu": false}}
	set(CollectionMachine, "both", bare)
	if c := s.Collection(CollectionMachine, "both"); c == nil || !c.Plugins["systemd"] || c.Plugins["cpu"] || !c.Plugins["memory"] {
		t.Errorf("an override with two plugins named: %+v", c)
	}

	// history, by scope, newest first; removing goes back to what is above
	hist := s.CollectionChanges(CollectionMachine, "both", 10)
	if len(hist) != 2 || hist[0].Version <= hist[1].Version || hist[0].Before == nil || hist[0].Before.IntervalSeconds != 5 || hist[1].Before != nil ||
		hist[0].Actor != "alice" || hist[0].Via != "console" {
		t.Errorf("both's history: %+v", hist)
	}
	if h := s.CollectionChanges(CollectionDefault, "", 10); len(h) != 1 {
		t.Errorf("the default's history: %+v", h)
	}
	if h := s.CollectionChanges(CollectionGroup, tokyo, 1); len(h) != 1 || h[0].After.IntervalSeconds != 10 {
		t.Errorf("tokyo's history: %+v", h)
	}
	if ch := set(CollectionMachine, "both", nil); ch.Version == 0 || ch.After != nil {
		t.Errorf("removing: %+v", ch)
	}
	if ch := set(CollectionMachine, "both", nil); ch.Version != 0 {
		t.Errorf("removing what is not there was kept: %+v", ch)
	}
	want("the override removed", map[string]int{"both": 10})
	set(CollectionDefault, "", nil)
	want("the default reset", map[string]int{"plain": 15})

	// what is not there
	if _, err := s.SetCollection(CollectionMachine, "nobody", every(5), "alice", "test"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a machine that is not there: %v", err)
	}
	if _, err := s.SetCollection(CollectionGroup, "nogroup", every(5), "alice", "test"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a group that is not there: %v", err)
	}
	if _, err := s.SetCollection("site", "x", every(5), "alice", "test"); err == nil {
		t.Error("an unknown scope was taken")
	}

	// an override goes with its machine and its group
	set(CollectionMachine, "t1", every(7))
	if err := s.DeleteMachine("t1"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutMachine(Machine{Name: "t1", Address: "192.0.2.1", User: "root", Groups: []string{tokyo}}); err != nil {
		t.Fatal(err)
	}
	want("a machine added again under the name", map[string]int{"t1": 10})
	if _, err := s.DeleteMachineGroup(tokyo, "alice", "test"); err != nil {
		t.Fatal(err)
	}
	if c := s.Collection(CollectionGroup, tokyo); c != nil {
		t.Errorf("a removed group's override is kept: %+v", c)
	}
}

func TestMachineCollectorRecord(t *testing.T) {
	s, _ := open(t)
	if err := s.PutMachine(Machine{Name: "box", Address: "192.0.2.1", User: "root"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.MachineCollector("box"); ok {
		t.Fatal("a machine has a collector before one is installed")
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.UpdateMachineCollector("box", func(c *MachineCollector) bool {
		c.Pending, c.Job, c.Since = CollectorInstalling, "j1", now
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if c, ok := s.MachineCollector("box"); !ok || c.Has() || c.Pending != CollectorInstalling {
		t.Fatalf("while it is installed: %+v", c)
	}
	if err := s.UpdateMachineCollector("box", func(c *MachineCollector) bool {
		c.Pending, c.Installed, c.Token, c.Version = "", now, "host-box", "0.3.0"
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if all := s.MachineCollectors(); len(all) != 1 || !all["box"].Has() || all["box"].Token != "host-box" || !all["box"].Installed.Equal(now) {
		t.Fatalf("installed: %+v", all)
	}
	if _, _, err := s.CreateSubjectToken("host-box", "box", []string{"host:write"}, time.Hour, "test"); err != nil {
		t.Fatal(err)
	}
	if tk, ok := s.TokenNamed("host-box"); !ok || tk.Subject != "box" {
		t.Errorf("the token by name: %+v", tk)
	}
	if _, ok := s.TokenNamed("host-web"); ok {
		t.Error("a token that is not there was found")
	}
	// the record goes with the machine
	if err := s.DeleteMachine("box"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.MachineCollector("box"); ok {
		t.Error("a removed machine's collector is on record")
	}
	if err := s.UpdateMachineCollector("box", func(*MachineCollector) bool { return true }); err == nil {
		t.Error("a machine that is not there got a collector's record")
	}
}
