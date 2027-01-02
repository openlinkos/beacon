package main

import (
	"testing"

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
