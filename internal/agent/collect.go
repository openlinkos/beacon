package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/openlinkos/beacon/internal/targets"
)

// The collection cycle. The gateway's settings may carry a collection configuration
// (targets.Collection, since probe protocol 8): how often to read the host's metrics, which collector
// plugins run, which processes to follow and which security events to send. While there is one, the
// host's metrics and the agent's own leave the probing cycle and are pushed here, every collection
// interval; the settings are asked for at least every settingsEvery, so that a change made in Beacon is
// in force within a minute, whatever the probing interval is. Without one (a gateway older than the
// configuration, or a machine Beacon has none for) nothing here runs and the probing cycle sends the
// first host metrics as it always did.

// settingsEvery is the longest the collection cycle goes without asking the gateway for its settings.
var settingsEvery = 30 * time.Second

// collection is the collection configuration in force, nil for none.
func (a *Agent) collection() *targets.Collection {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.settings.Collection
}

// cachedCollection takes the collection configuration of the settings kept on disk, when the gateway
// could not be asked since the agent started: a collector that restarts while Beacon is out of reach
// goes on as it was configured. Only the configuration is taken; the rest is of the moment it was sent.
func (a *Agent) cachedCollection() {
	b, err := os.ReadFile(filepath.Join(a.cfg.StateDir, "agent.json"))
	if err != nil {
		return
	}
	var s targets.Settings
	if json.Unmarshal(b, &s) != nil || s.Collection == nil {
		return
	}
	a.mu.Lock()
	if a.settings.Collection == nil {
		a.settings.Collection = s.Collection
	}
	a.mu.Unlock()
}

// collect runs the collection cycle until ctx ends.
func (a *Agent) collect(ctx context.Context) {
	if a.cfg.Host == nil {
		return
	}
	defer func() {
		if a.cfg.Events != nil {
			a.cfg.Events.Stop()
		}
	}()
	var next time.Time
	first := true
	for {
		now := a.cfg.Now()
		asked := time.Unix(0, a.settingsAt.Load())
		if a.settingsAt.Load() == 0 || now.Sub(asked) >= settingsEvery {
			a.refreshSettings(ctx)
			asked = a.cfg.Now()
		}
		if first && !a.settingsOK.Load() {
			a.cachedCollection()
		}
		first = false
		col := a.collection()
		if a.apply(ctx, col) {
			next = time.Time{} // a new configuration is in force at once, not an interval later
		}
		wake := asked.Add(settingsEvery)
		if col != nil {
			every := col.Interval()
			if now = a.cfg.Now(); !now.Before(next) {
				a.collectOnce(ctx, now)
				if next = next.Add(every); !next.After(now) { // the first cycle, or one that ran late
					next = now.Add(every)
				}
			}
			if next.Before(wake) {
				wake = next
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(max(wake.Sub(a.cfg.Now()), 100*time.Millisecond)):
		}
	}
}

// apply puts a collection configuration in force when it differs from the one that is: the plugins and
// the processes for the host's metrics, and the security collection. It reports whether it did.
func (a *Agent) apply(ctx context.Context, col *targets.Collection) bool {
	key := ""
	if col != nil {
		b, _ := json.Marshal(col)
		key = string(b)
	}
	if key == a.applied {
		return false
	}
	was := a.applied
	a.applied = key
	a.collecting.Store(col != nil)
	a.cfg.Host.Configure(col)
	if a.cfg.Events != nil {
		var sec *targets.Security
		if col != nil {
			sec = col.Security
		}
		a.cfg.Events.Apply(ctx, sec)
	}
	switch {
	case col == nil:
		a.cfg.Log.Info("the collection configuration is gone: host metrics go with the probing cycle again")
	case was == "":
		a.cfg.Log.Info("collecting as Beacon configures it", "interval", col.Interval().String())
	default:
		a.cfg.Log.Info("the collection configuration changed", "interval", col.Interval().String())
	}
	return true
}

// collectOnce reads the host's metrics and the agent's own, does the security collection's work of
// the cycle, and pushes.
func (a *Agent) collectOnce(ctx context.Context, at time.Time) {
	var b bytes.Buffer
	a.host(&b, at)
	a.self(&b, at)
	if ev := a.cfg.Events; ev != nil {
		ev.Cycle()
		base := map[string]string{"job": "probe-agent"}
		for _, s := range ev.Status() {
			v := 0.0
			if s.OK {
				v = 1
			}
			writeSample(&b, "beacon_probe_security_collecting", base, `kind="`+s.Kind+`",source="`+s.Source+`"`, v, at)
		}
		writeSample(&b, "beacon_probe_events_dropped_total", base, "", float64(ev.Dropped()+a.events.dropped.Load()), at)
	}
	writeSample(&b, "beacon_probe_collection_interval_seconds", map[string]string{"job": "probe-agent"}, "", a.collection().Interval().Seconds(), at)
	if err := a.push(ctx, b.Bytes()); err != nil && ctx.Err() == nil {
		a.cfg.Log.Warn("collection cycle", "err", err)
	}
}
