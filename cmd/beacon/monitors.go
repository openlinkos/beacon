package main

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/gateway"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vm"
	"github.com/openlinkos/beacon/internal/web"
)

// evaluateEvery is how often the monitors are judged on time alone (pushes that did not come, locations
// that went quiet) and their alerts posted again; results are judged as they arrive.
const evaluateEvery = 10 * time.Second

// newEvaluator judges the monitors from what the probes and jobs push, and posts their alerts to the
// router as the rule engine's; reporting says whether a probe location is being heard.
func newEvaluator(cdb *configdb.Service, st *store.Store, rt *router.Router, reporting func(location string) bool, log *slog.Logger) *monitor.Evaluator {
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
		Reporting:   reporting,
		Maintenance: func(id string, at time.Time) bool { return inMaintenance(st, id, at) },
		Post:        rt.Ingest,
		Store:       st,
		Log:         log,
	})
}

// monitorChanges are the monitors' changes of state between from and to, for the timeline, each with its
// monitor's name and what its locations are called: the probe locations' public names, or a group's
// monitors' names.
func monitorChanges(cdb *configdb.Service, e *monitor.Evaluator) func(from, to time.Time) []bridge.MonitorChange {
	return func(from, to time.Time) []bridge.MonitorChange {
		st, cat := cdb.State(), cdb.Catalog()
		var out []bridge.MonitorChange
		for _, ev := range e.RecentEvents(from, 10000) {
			if ev.At.After(to) {
				continue
			}
			c := bridge.MonitorChange{At: ev.At, Seq: ev.Seq, Monitor: ev.Monitor, Status: ev.Status, Previous: ev.Previous, Reason: ev.Reason, Facts: ev.Facts, Locations: ev.Locations}
			m, _ := st.Monitor(ev.Monitor)
			c.Name = m.Name
			c.Groups = groupsOf(st.Monitor, m)
			for _, id := range ev.Locations {
				name := id
				if member, ok := st.Monitor(id); ok && m.Type == monitor.TypeGroup {
					name = member.Name
				} else if l, ok := cat.Location(id); ok && m.Type != monitor.TypeGroup {
					name = l.Name
				}
				c.Names = append(c.Names, name)
			}
			out = append(out, c)
		}
		return out
	}
}

// groupsOf are the group monitors m is in: its own, then the group that one is in, and so on, each once.
func groupsOf(find func(id string) (monitor.Monitor, bool), m monitor.Monitor) []string {
	var out []string
	for g, ok := find(m.Parent); ok && g.ID != m.ID && !slices.Contains(out, g.ID); g, ok = find(g.Parent) {
		out = append(out, g.ID)
	}
	return out
}

// recordJudged writes what Beacon judged of the push monitors and groups to VictoriaMetrics, a few
// seconds into every minute, stamped with the minute, until ctx ends: the status pages' history of them
// (monitor.JudgedMetric). A minute it cannot write shows no data.
func recordJudged(ctx context.Context, e *monitor.Evaluator, vmc func() *vm.Client, log *slog.Logger) {
	failing := false
	for {
		minute := time.Now().Truncate(time.Minute).Add(time.Minute)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(minute.Add(5 * time.Second))):
		}
		wctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := vmc().Import(wctx, e.Judged(minute))
		cancel()
		switch {
		case err != nil && !failing:
			log.Warn("the monitors' state could not be written to VictoriaMetrics; status pages show no data for push monitors and groups meanwhile", "err", err)
		case err == nil && failing:
			log.Info("the monitors' state is written to VictoriaMetrics again")
		}
		failing = err != nil
	}
}

// screenshotBelongs reports whether a location's screenshots of a monitor are kept: the monitor loads its
// page in a browser and that location checks it.
func screenshotBelongs(cdb *configdb.Service, id, location string) bool {
	m, ok := cdb.Monitor(id)
	if !ok || m.Type != monitor.TypeBrowser {
		return false
	}
	regions := map[string]string{}
	for _, l := range cdb.Catalog().Locations {
		regions[l.ID] = l.Region
	}
	return m.CheckedFrom(location, regions)
}

// screenshotSink keeps what the gateway takes of the probes' screenshots (gateway.Deps.Screenshots).
func screenshotSink(cdb *configdb.Service, st *store.Store) func(store.Screenshot) error {
	return func(s store.Screenshot) error {
		if !screenshotBelongs(cdb, s.Monitor, s.Location) {
			return gateway.ErrNotChecked
		}
		_, err := st.PutScreenshot(s)
		return err
	}
}

// pruneScreenshots forgets the screenshots of monitors and locations that no longer check a page in a
// browser, and those no newer one replaced within store.ScreenshotsKept.
func pruneScreenshots(cdb *configdb.Service, st *store.Store, log *slog.Logger) {
	n, err := st.PruneScreenshots(func(id, location string) bool { return screenshotBelongs(cdb, id, location) },
		time.Now().Add(-store.ScreenshotsKept))
	switch {
	case err != nil:
		log.Warn("the screenshots could not be pruned", "err", err)
	case n > 0:
		log.Info("screenshots were pruned", "screenshots", n)
	}
}

// takeOver makes notification channels of the webhook and Slack destinations the settings held before
// there were channels, once (channels.TakeOver). Nothing handles an alert before it is done.
func takeOver(ctx context.Context, st *store.Store, key []byte, mgr *config.Manager, log *slog.Logger) error {
	if mgr.Older() == nil {
		return nil
	}
	ch, err := channels.New(channels.Deps{Store: st, Key: key, Log: log})
	if err != nil {
		return err
	}
	return ch.TakeOver(ctx, mgr)
}

// leading runs fn as the leader once takeOver is done, which it tries until it is: each task the leader
// has goes through here, and the first does it. It gives up when the lead is lost.
func leading(st *store.Store, key []byte, mgr *config.Manager, log *slog.Logger) func(func(context.Context)) func(context.Context) {
	var one sync.Mutex
	settle := func(ctx context.Context) bool {
		one.Lock()
		defer one.Unlock()
		for n := 1; ; n++ {
			err := mgr.Reload() // what the leader before this one left
			if err != nil && n >= reloadTries && mgr.Older() == nil {
				log.Error("the settings could not be read again; the leader goes on with those it has", "err", err)
				return ctx.Err() == nil
			}
			if err == nil {
				err = takeOver(ctx, st, key, mgr, log)
			}
			if err == nil {
				return ctx.Err() == nil
			}
			log.Error("the leader's work waits until the settings are read, and the older notification settings are notification channels; trying again", "err", err)
			select {
			case <-ctx.Done():
				return false
			case <-time.After(takeOverAgain):
			}
		}
	}
	return func(fn func(context.Context)) func(context.Context) {
		return func(ctx context.Context) {
			if settle(ctx) {
				fn(ctx)
			}
		}
	}
}

const (
	takeOverAgain = 3 * time.Second
	reloadTries   = 5
)

// newChannels opens the notification channels and has the bridge tell them of every firing and recovery.
func newChannels(st *store.Store, br *bridge.Bridge, key []byte, cdb *configdb.Service, mgr *config.Manager, log *slog.Logger) (*channels.Service, error) {
	ch, err := channels.New(channels.Deps{Store: st, Bridge: br, Key: key, Monitors: cdb.Monitors, Log: log,
		LocationName: func(id string) string {
			if l, ok := cdb.Catalog().Location(id); ok {
				return l.Name
			}
			return ""
		},
		Lang: func() i18n.Lang { c, _ := mgr.Current(); return language(c) },
		Apply: func(ctx context.Context, who channels.Actor, id string) error {
			_, err := cdb.AddChannel(ctx, configdb.Actor{Name: who.Name, Via: who.Via}, id)
			return err
		},
		Zone: func() *time.Location { c, _ := mgr.Current(); return c.Location },
	})
	if err != nil {
		return nil, err
	}
	br.OnTransition(ch.Prepare, ch.Wake)
	br.OnChannelRoutes(ch.RouteNames)
	br.OnChannelsBehind(ch.Behind)
	cdb.CheckMonitors(ch.CheckMonitors)
	mgr.Check(ch.CheckSettings)
	return ch, nil
}

// inMaintenance reports whether a person's maintenance window covers the monitor at a time. An agent's
// window is announced but quiets nothing.
func inMaintenance(st *store.Store, id string, at time.Time) bool {
	for _, w := range st.MaintenanceWindows() {
		if !w.ByAgent && slices.Contains(w.Services, id) && w.ActiveAt(at) {
			return true
		}
	}
	return false
}

// monitorFigures are a monitor's figures for its public badges.
func monitorFigures(cdb *configdb.Service, e *monitor.Evaluator) func(id string) (web.MonitorFigures, bool) {
	return func(id string) (web.MonitorFigures, bool) {
		m, ok := cdb.Monitor(id)
		if !ok {
			return web.MonitorFigures{}, false
		}
		sum, st := e.Summary(m, 0), e.Stats(m)
		return web.MonitorFigures{Name: m.Name, Status: sum.Status, Uptime24h: st.Uptime24h, Uptime7d: st.Uptime7d, Uptime30d: st.Uptime30d,
			Uptime1y: st.Uptime1y, LatencyMS: sum.LatencyMS, AvgLatency24hMS: st.AvgLatency24hMS, CertDays: sum.CertDays, DomainDays: sum.DomainDays}, true
	}
}

// monitorUptime is a monitor's uptime and average response time over a badge's own window.
func monitorUptime(cdb *configdb.Service, e *monitor.Evaluator) func(id string, window time.Duration) (*float64, *float64) {
	return func(id string, window time.Duration) (*float64, *float64) {
		m, ok := cdb.Monitor(id)
		if !ok {
			return nil, nil
		}
		share, latency, ok := e.Uptime(m, window)
		if !ok {
			return nil, nil
		}
		var avg *float64
		if latency > 0 {
			avg = &latency
		}
		return &share, avg
	}
}
