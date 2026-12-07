package main

import (
	"slices"
	"testing"

	"github.com/openlinkos/beacon/internal/monitor"
)

// A monitor's groups, for its changes in a group's alert timeline: its own, then the group that one is
// in, each once however the parents were set; none for a monitor in no group.
func TestGroupsOf(t *testing.T) {
	ms := map[string]monitor.Monitor{
		"shop":     {ID: "shop", Type: monitor.TypeGroup, Parent: "all"},
		"all":      {ID: "all", Type: monitor.TypeGroup},
		"shop-api": {ID: "shop-api", Parent: "shop"},
		"loop-a":   {ID: "loop-a", Type: monitor.TypeGroup, Parent: "loop-b"},
		"loop-b":   {ID: "loop-b", Type: monitor.TypeGroup, Parent: "loop-a"},
		"stray":    {ID: "stray", Parent: "gone"},
	}
	find := func(id string) (monitor.Monitor, bool) { m, ok := ms[id]; return m, ok }
	for id, want := range map[string][]string{
		"shop-api": {"shop", "all"},
		"shop":     {"all"},
		"all":      nil,
		"loop-a":   {"loop-b"},
		"stray":    nil,
	} {
		if got := groupsOf(find, ms[id]); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", id, got, want)
		}
	}
}
