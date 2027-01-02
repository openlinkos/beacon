package main

import (
	"slices"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// A rule's machines are the ones it names and those of its groups, by id or name, with the groups under them.
func TestRuleHosts(t *testing.T) {
	groups := []store.MachineGroup{{ID: "g1", Name: "web"}, {ID: "g2", Name: "edge", Parent: "g1"}, {ID: "g3", Name: "far", Parent: "g2"}, {ID: "g4", Name: "db"}}
	machines := []store.Machine{{Name: "web-1", Groups: []string{"g1"}}, {Name: "edge-1", Groups: []string{"g2"}}, {Name: "far-1", Groups: []string{"g3"}},
		{Name: "db-1", Groups: []string{"g4"}}, {Name: "lone"}}
	for _, c := range []struct {
		machines, groups, want []string
	}{
		{[]string{"lone"}, nil, []string{"lone"}},
		{[]string{"gone"}, nil, nil}, // a machine there is not is no host: its series are nobody's
		{nil, []string{"web"}, []string{"edge-1", "far-1", "web-1"}},
		{nil, []string{"g2"}, []string{"edge-1", "far-1"}},
		{[]string{"lone", "web-1"}, []string{"db"}, []string{"db-1", "lone", "web-1"}},
		{nil, []string{"nothing"}, nil},
	} {
		if got := ruleHosts(machines, groups, c.machines, c.groups); !slices.Equal(got, c.want) {
			t.Errorf("machines %v, groups %v: %v, want %v", c.machines, c.groups, got, c.want)
		}
	}
}
