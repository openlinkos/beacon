package main

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/agent"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/gateway"
)

// builtinProbe is Beacon's own probe location (config.BuiltinProbe): the probe agent's own cycle
// (internal/agent, probing with internal/probe) run in this process as location config.BuiltinLocation,
// on the instance that leads. It reaches the gateway's routes in process (gateway.Runtime.Local), which
// check, label and judge what it pushes as any probe location's. Its cache of targets and modules, and
// the queue of pushes VictoriaMetrics did not take, are in dir.
type builtinProbe struct {
	cdb *configdb.Service
	gw  *gateway.Runtime // nil without the gateway, when there is nothing to push to
	dir string
	log *slog.Logger // Beacon's
	run *slog.Logger // the agent's: warnings only, as each failed check is a result already

	mu     sync.Mutex
	on     bool            // the settings have it on, and its location is in the catalogue
	leader context.Context // while this instance leads
	stop   context.CancelFunc
	done   chan struct{}
}

// builtinLocation is Beacon's own probe location as cfg has it, or nil when it is off.
func builtinLocation(cfg *config.Config) *catalog.Location {
	if !cfg.BuiltinProbe.Enabled {
		return nil
	}
	return &catalog.Location{ID: config.BuiltinLocation, Name: cfg.BuiltinProbe.Name, Region: cfg.BuiltinProbe.Region}
}

// set follows the settings: the location in the catalogue in force, and the probe while it is there.
func (b *builtinProbe) set(cfg *config.Config) {
	l := builtinLocation(cfg)
	if err := b.cdb.SetBuiltin(l); err != nil {
		b.log.Error("Beacon's own probe location cannot be in the catalogue; it checks nothing", "err", err)
		l = nil
	}
	b.mu.Lock()
	b.on = l != nil
	b.mu.Unlock()
	b.reconcile()
}

// lead runs the probe, when it is on, through gw while ctx (this instance's lead) lasts, from when loaded
// is closed: once the monitors' judgement has read its states, which would lose results judged before.
func (b *builtinProbe) lead(gw *gateway.Runtime, loaded <-chan struct{}) func(context.Context) {
	return func(ctx context.Context) {
		select {
		case <-loaded:
		case <-ctx.Done():
			return
		}
		b.mu.Lock()
		b.gw, b.leader = gw, ctx
		on := b.on
		b.mu.Unlock()
		if gw == nil {
			if on {
				b.log.Warn("Beacon's own probe location checks nothing without the gateway: start beacon serve with -gateway-listen")
			}
			return
		}
		b.reconcile()
		<-ctx.Done()
		b.reconcile()
	}
}

// reconcile starts the probe when it should run and does not, or stops it, and waits for it to stop.
func (b *builtinProbe) reconcile() {
	b.mu.Lock()
	want := b.on && b.gw != nil && b.leader != nil && b.leader.Err() == nil
	switch {
	case want && b.stop == nil:
		ctx, cancel := context.WithCancel(b.leader)
		a := agent.New(agent.Config{Gateway: "http://" + config.BuiltinLocation, StateDir: b.dir, Log: b.run,
			HTTP: &http.Client{Transport: b.gw.Local(config.BuiltinLocation), Timeout: time.Minute}})
		done := make(chan struct{})
		go func() {
			defer close(done)
			a.Run(ctx)
		}()
		b.stop, b.done = cancel, done
		b.mu.Unlock()
		b.log.Info("Beacon checks the monitors from itself, as probe location " + config.BuiltinLocation)
	case !want && b.stop != nil:
		stop, done := b.stop, b.done
		b.stop, b.done = nil, nil
		b.mu.Unlock()
		stop()
		<-done
		b.log.Info("Beacon no longer checks from itself")
	default:
		b.mu.Unlock()
	}
}
