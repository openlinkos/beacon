package main

import (
	"time"

	"github.com/openlinkos/beacon/internal/collectors"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// setCollectors gives the SSH channel what it needs to install the machines' collectors and to show what
// they last said: the address a collector sends to (the gateway's own where it has one, else Beacon's, as
// the settings say now), beacon-probe from beside beacon or from the release, and what the gateway heard.
//
// forget drops what seen keeps of a machine: a removed collector is gone from the machines' list at once, and
// does not stand there as one that reports, then as a silent one, for as long as its last push is remembered.
func setCollectors(gate *sshgate.Gate, mgr *config.Manager, said *collectors.Tracker, seen func(machine string) time.Time, forget func(machine string)) {
	gate.SetCollectors(sshgate.CollectorDeps{
		PublicURL: func() string {
			if c, _ := mgr.Current(); c != nil {
				return c.MachineURL()
			}
			return ""
		},
		Binaries: &sshgate.CollectorBinaries{},
		Said:     collectors.SaidBy(said, seen),
		Forget:   forgetCollector(said, forget),
	})
}

// forgetCollector drops what a machine's collector last said, from the tracker and from whoever else keeps
// when it was last seen.
func forgetCollector(said *collectors.Tracker, forget func(machine string)) func(machine string) {
	return func(machine string) {
		said.Forget(machine)
		if forget != nil {
			forget(machine)
		}
	}
}

// collectionInForce is what gateway.Deps.Collection is to be given: the collection configuration in force
// for the machine a host token speaks for, from the store, and none for a subject that is no machine.
func collectionInForce(st *store.Store) func(subject string) *targets.Collection {
	return collectors.Collection(st)
}
