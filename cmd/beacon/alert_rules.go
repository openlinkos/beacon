package main

import (
	"context"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vm"
)

// newRuleEvaluator makes what evaluates the alert rules (package rules): the rules in force from the
// configuration, queried from the metrics store the settings name now, posted to the router as Beacon's
// own alerts. It runs on the instance that leads, and keeps its state in the database for the next.
func newRuleEvaluator(cdb *configdb.Service, st *store.Store, rt *router.Router, metrics func() *vm.Client, log *slog.Logger) *rules.Evaluator {
	return rules.New(rules.Deps{
		Rules: cdb.AlertRules,
		Query: func(ctx context.Context, expr string, at time.Time, filters []string) ([]vm.Sample, error) {
			// the samples VictoriaMetrics has now, not those of 30 seconds ago: see vm.Opts
			return metrics().QueryOpts(ctx, expr, at, vm.Opts{Filters: filters, Fresh: true, NoCache: true})
		},
		Hosts: func(machines, groups []string) []string {
			return ruleHosts(st.Machines(), st.MachineGroups(), machines, groups)
		},
		Post:  rt.Ingest,
		Store: st,
		Log:   log,
	})
}

// ruleHosts are the hosts a rule is narrowed to: the machines it names that exist, and the machines of
// the groups it names, by id or by name, with the groups under them. A machine's series carry its name
// as host.
func ruleHosts(all []store.Machine, allGroups []store.MachineGroup, machines, groups []string) []string {
	in := map[string]bool{}
	for _, g := range allGroups {
		if slices.Contains(groups, g.ID) || slices.Contains(groups, g.Name) {
			in[g.ID] = true
		}
	}
	for grew := true; grew; { // the groups under them, however deep
		grew = false
		for _, g := range allGroups {
			if !in[g.ID] && in[g.Parent] {
				in[g.ID], grew = true, true
			}
		}
	}
	var out []string
	for _, m := range all {
		if slices.Contains(machines, m.Name) || slices.ContainsFunc(m.Groups, func(id string) bool { return in[id] }) {
			out = append(out, m.Name)
		}
	}
	slices.Sort(out)
	return out
}

// metricsStore holds the metrics store's clients as the settings name them now: one that gives an
// evaluation five seconds, and one that gives a person's or an agent's query thirty.
type metricsStore struct{ quick, patient atomic.Pointer[vm.Client] }

func (m *metricsStore) set(quick, patient *vm.Client) {
	m.quick.Store(quick)
	m.patient.Store(patient)
}
