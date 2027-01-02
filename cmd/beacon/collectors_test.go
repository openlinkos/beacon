package main

import (
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/collectors"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

// TestCollectionInForce: what the gateway is to answer a collector that asks for its settings.
func TestCollectionInForce(t *testing.T) {
	st, _ := quick.Store(t)
	answer := collectionInForce(st)
	if c := answer("edge-1"); c != nil {
		t.Fatalf("a probe location, which is no machine, got %+v", c)
	}
	if err := st.PutMachine(store.Machine{Name: "box", Address: "192.0.2.1", User: "root"}); err != nil {
		t.Fatal(err)
	}
	if c := answer("box"); c == nil || c.IntervalSeconds != targets.CollectionIntervalDefault || !c.Security.Logins {
		t.Fatalf("a machine nobody configured: %+v", c)
	}
	every5 := targets.DefaultCollection()
	every5.IntervalSeconds = 5
	if _, err := st.SetCollection(store.CollectionMachine, "box", &every5, "alice", "test"); err != nil {
		t.Fatal(err)
	}
	if c := answer("box"); c == nil || c.IntervalSeconds != 5 {
		t.Fatalf("a machine with its own: %+v", c)
	}
}

// TestRemovedCollectorSaysNothing: what the SSH channel forgets of a removed collector is gone from the
// tracker and from the record of when it was last seen, so the machines' list has nothing of it.
func TestRemovedCollectorSaysNothing(t *testing.T) {
	now := time.Now()
	said := collectors.NewTracker()
	seen := map[string]time.Time{"box": now, "web": now}
	last := collectors.SaidBy(said, func(machine string) time.Time { return seen[machine] })
	said.Heard("box", now)
	if _, ok := last("box"); !ok {
		t.Fatal("a collector that wrote says nothing")
	}
	forgetCollector(said, func(machine string) { delete(seen, machine) })("box")
	if s, ok := last("box"); ok {
		t.Fatalf("a removed collector still says %+v", s)
	}
	if _, ok := last("web"); !ok {
		t.Error("another machine's collector was forgotten with it")
	}
	forgetCollector(said, nil)("web") // nobody else keeps anything
}
