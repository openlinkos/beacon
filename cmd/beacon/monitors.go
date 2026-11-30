package main

import (
	"log/slog"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web"
)

// evaluateEvery is how often the monitors are judged on time alone (pushes that did not come, locations
// that went quiet) and their alerts posted again; results are judged as they arrive.
const evaluateEvery = 10 * time.Second

// newEvaluator judges the monitors from what the probes and jobs push, and posts their alerts to the
// router as the rule engine's.
func newEvaluator(cdb *configdb.Service, st *store.Store, rt *router.Router, log *slog.Logger) *monitor.Evaluator {
	return monitor.New(monitor.Deps{
		Monitors: cdb.Monitors,
		Locations: func() map[string]string {
			c, now := cdb.Catalog(), time.Now()
			out := map[string]string{}
			for _, l := range c.Locations {
				if c.Expected(l, now) {
					out[l.ID] = l.Region
				}
			}
			return out
		},
		Maintenance: func(id string, at time.Time) bool { return inMaintenance(st, id, at) },
		Post:        rt.Ingest,
		Store:       st,
		Log:         log,
	})
}

// inMaintenance reports whether a person's maintenance window covers the monitor at a time. An agent's
// window is announced but quiets nothing.
func inMaintenance(st *store.Store, id string, at time.Time) bool {
	for _, w := range st.MaintenanceWindows() {
		if !w.ByAgent && !w.Cancelled && !at.Before(w.StartsAt) && at.Before(w.End()) && slices.Contains(w.Services, id) {
			return true
		}
	}
	return false
}

// monitorStatus is every monitor's state for the console's overview.
func monitorStatus(cdb *configdb.Service, e *monitor.Evaluator) func() []web.MonitorStatus {
	return func() []web.MonitorStatus {
		ms := cdb.Monitors()
		sums := e.Summaries(ms, 0)
		out := make([]web.MonitorStatus, 0, len(ms))
		for _, m := range ms {
			s := sums[m.ID]
			tone := ""
			switch s.Status {
			case monitor.StatusUp:
				tone = "success"
			case monitor.StatusDown:
				tone = "danger"
			case monitor.StatusDegraded, monitor.StatusPending:
				tone = "warning"
			}
			ms := web.MonitorStatus{ID: m.ID, State: s.Status, Tone: tone}
			if s.Since != nil {
				ms.Since = *s.Since
			}
			out = append(out, ms)
		}
		return out
	}
}
