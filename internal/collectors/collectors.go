// Package collectors keeps what each machine's collector last said, read by the gateway from the pushes
// themselves as it judges them, and says from it and from the record of the installation what state a
// machine's collector is in. Nothing here asks VictoriaMetrics: the machines' list shows a machine's CPU and
// memory whether or not the metrics store answers.
//
// It is kept in memory, one entry for each host token's subject, and begins empty when Beacon starts; when
// a machine was last heard outlives restarts in package watch, which judges MachineDown.
package collectors

import (
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/watch"
)

// Said is what a machine's collector last said. A figure is nil until a push had it: CPU needs two pushes,
// being the share of the time between them that the CPUs were not idle.
type Said struct {
	Version  string
	LastSeen time.Time
	CPU      *float64 // percent of all CPUs' time not idle, between the last two pushes
	Memory   *float64 // percent of memory not available
	Load1    *float64
	Disk     *float64 // percent of the root filesystem used
}

// The metrics read, node_exporter's as the collector writes them.
const (
	metricBuild    = "beacon_probe_build_info"
	metricCPU      = "node_cpu_seconds_total"
	metricMemTotal = "node_memory_MemTotal_bytes"
	metricMemAvail = "node_memory_MemAvailable_bytes"
	metricLoad1    = "node_load1"
	metricFsSize   = "node_filesystem_size_bytes"
	metricFsAvail  = "node_filesystem_avail_bytes"
)

// Reads reports whether the tracker reads the metric called name, so that a caller need not look up the
// labels of the others.
func Reads(name string) bool {
	switch name {
	case metricBuild, metricCPU, metricMemTotal, metricMemAvail, metricLoad1, metricFsSize, metricFsAvail:
		return true
	}
	return false
}

type entry struct {
	said Said
	// the CPU counters of the latest collection seen, and when it was made
	cpuAt           time.Time
	cpuAll, cpuIdle float64
}

// Tracker keeps what each subject last said. Its zero value is not ready: use NewTracker. A nil Tracker takes
// nothing and knows nothing.
type Tracker struct {
	mu sync.Mutex
	by map[string]*entry
}

// NewTracker makes an empty tracker.
func NewTracker() *Tracker { return &Tracker{by: map[string]*entry{}} }

// Push gathers one push of a subject: Observe each sample that passed, then End.
type Push struct {
	t       *Tracker
	subject string
	now     time.Time

	version string
	// the figures of the latest collection in the push: a push after an outage carries several, oldest first
	at                    int64 // its timestamp in milliseconds; 0 for samples that give none
	seen                  bool
	cpuAll, cpuIdle       float64
	cpu                   bool
	memTotal, memAvail    float64
	hasTotal, hasAvail    bool
	load1                 float64
	hasLoad               bool
	fsSize, fsAvail       float64
	hasFsSize, hasFsAvail bool
}

// Begin starts taking a push of subject that arrived at now.
func (t *Tracker) Begin(subject string, now time.Time) *Push {
	if t == nil {
		return nil
	}
	return &Push{t: t, subject: subject, now: now}
}

// Observe takes one sample: its name, a way to its labels, its value and its timestamp in milliseconds (0:
// none given).
func (p *Push) Observe(name string, label func(string) (string, bool), value float64, ts int64) {
	if p == nil || !Reads(name) {
		return
	}
	if name == metricBuild {
		if v, ok := label("version"); ok && len(v) <= 64 {
			p.version = v
		}
		return
	}
	switch {
	case p.seen && ts < p.at:
		return // an older collection than the one being read
	case !p.seen || ts > p.at: // a newer one: what was read of the older goes
		version := p.version
		*p = Push{t: p.t, subject: p.subject, now: p.now, version: version, at: ts, seen: true}
	}
	switch name {
	case metricCPU:
		p.cpu = true
		p.cpuAll += value
		if mode, _ := label("mode"); mode == "idle" {
			p.cpuIdle += value
		}
	case metricMemTotal:
		p.memTotal, p.hasTotal = value, true
	case metricMemAvail:
		p.memAvail, p.hasAvail = value, true
	case metricLoad1:
		p.load1, p.hasLoad = value, true
	case metricFsSize, metricFsAvail:
		if mount, _ := label("mountpoint"); mount != "/" {
			return
		}
		if name == metricFsSize {
			p.fsSize, p.hasFsSize = value, true
		} else {
			p.fsAvail, p.hasFsAvail = value, true
		}
	}
}

// End keeps what the push said.
func (p *Push) End() {
	if p == nil {
		return
	}
	p.t.mu.Lock()
	defer p.t.mu.Unlock()
	e := p.t.by[p.subject]
	if e == nil {
		e = &entry{}
		p.t.by[p.subject] = e
	}
	e.said.LastSeen = p.now
	if p.version != "" {
		e.said.Version = p.version
	}
	if !p.seen {
		return
	}
	at := p.now
	if p.at > 0 {
		at = time.UnixMilli(p.at)
	}
	if p.cpu {
		if !e.cpuAt.IsZero() && at.After(e.cpuAt) {
			all, idle := p.cpuAll-e.cpuAll, p.cpuIdle-e.cpuIdle
			if all > 0 && idle >= 0 && idle <= all { // a counter that went back (a reboot) gives no figure this time
				e.said.CPU = percent(100 * (1 - idle/all))
			} else {
				e.said.CPU = nil
			}
		}
		if e.cpuAt.IsZero() || at.After(e.cpuAt) || p.cpuAll < e.cpuAll {
			e.cpuAt, e.cpuAll, e.cpuIdle = at, p.cpuAll, p.cpuIdle
		}
	}
	if p.hasTotal && p.hasAvail && p.memTotal > 0 {
		e.said.Memory = percent(100 * (1 - p.memAvail/p.memTotal))
	}
	if p.hasLoad {
		v := p.load1
		e.said.Load1 = &v
	}
	if p.hasFsSize && p.hasFsAvail && p.fsSize > 0 {
		e.said.Disk = percent(100 * (1 - p.fsAvail/p.fsSize))
	}
}

func percent(v float64) *float64 {
	v = min(max(v, 0), 100)
	return &v
}

// Heard takes that subject wrote at now in a form whose samples are not read (remote write).
func (t *Tracker) Heard(subject string, now time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.by[subject]
	if e == nil {
		e = &entry{}
		t.by[subject] = e
	}
	e.said.LastSeen = now
}

// Last is what subject last said, and whether it said anything since Beacon started.
func (t *Tracker) Last(subject string) (Said, bool) {
	if t == nil {
		return Said{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.by[subject]
	if e == nil {
		return Said{}, false
	}
	return e.said, true
}

// Forget drops what subject said: its collector was removed, or installed anew.
func (t *Tracker) Forget(subject string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	delete(t.by, subject)
	t.mu.Unlock()
}

// Keep drops every subject keep does not name: those whose token is gone.
func (t *Tracker) Keep(keep func(subject string) bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for s := range t.by {
		if !keep(s) {
			delete(t.by, s)
		}
	}
}

// Len is how many subjects are kept.
func (t *Tracker) Len() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.by)
}

// The states of a machine's collector.
const (
	StateNone       = "none"       // none installed by Beacon, and nothing written with the machine's host token
	StateInstalling = "installing" // being installed, or installed and not heard yet within the time it has
	StateReporting  = "reporting"
	StateSilent     = "silent" // nothing for SilentAfter
)

// SilentAfter is how long a collector with the collection interval (seconds) may send nothing before it is
// silent, and the machine down: three intervals, and at least a minute.
func SilentAfter(intervalSeconds int) time.Duration {
	return max(3*time.Duration(intervalSeconds)*time.Second, time.Minute)
}

// View is a machine's collector as the API shows it. Version is what the collector says it is, or until it
// reports, the one installed. The figures are null until a push had them; CPU needs two pushes. Pending is
// the installation or removal that runs now (install, remove) with its job.
type View struct {
	State     string     `json:"state"`
	Version   string     `json:"version,omitempty"`
	LastSeen  *time.Time `json:"last_seen"`
	CPU       *float64   `json:"cpu"`
	Memory    *float64   `json:"memory"`
	Load1     *float64   `json:"load1"`
	Disk      *float64   `json:"disk"`
	Installed *time.Time `json:"installed,omitempty"`
	Pending   string     `json:"pending,omitempty"`
	Job       string     `json:"job,omitempty"`
	// IntervalSeconds is the collection interval in force for the machine.
	IntervalSeconds int `json:"interval_seconds"`
}

// ViewOf is the view of a machine's collector: from the record of its installation (has: there is one), what
// it last said (heard: it said something, or was heard before Beacon restarted), the collection
// configuration in force and the time. A collector someone installed by hand, which has no record, is shown
// from what it says.
func ViewOf(rec store.MachineCollector, has bool, said Said, heard bool, c targets.Collection, now time.Time) View {
	v := View{State: StateNone, IntervalSeconds: c.IntervalSeconds}
	if has {
		v.Pending, v.Job, v.Version = rec.Pending, rec.Job, rec.Version
		if rec.Has() {
			at := rec.Installed
			v.Installed = &at
		}
	}
	installed := has && rec.Has()
	if heard && !said.LastSeen.IsZero() && (!installed || !said.LastSeen.Before(rec.Installed)) {
		at := said.LastSeen
		v.LastSeen = &at
	}
	if heard && said.Version != "" && v.LastSeen != nil {
		v.Version = said.Version
	}
	after := SilentAfter(c.IntervalSeconds)
	switch {
	case has && rec.Pending == store.CollectorInstalling:
		v.State = StateInstalling
	case v.LastSeen != nil && now.Sub(*v.LastSeen) <= after:
		v.State = StateReporting
	case installed && v.LastSeen == nil && now.Sub(rec.Installed) <= after:
		v.State = StateInstalling
	case installed || v.LastSeen != nil:
		v.State = StateSilent
	}
	if v.State == StateReporting {
		v.CPU, v.Memory, v.Load1, v.Disk = said.CPU, said.Memory, said.Load1, said.Disk
	}
	return v
}

// Collection answers the gateway's Deps.Collection from the store: the collection configuration in force for
// the machine a host token speaks for. A subject that is no machine (a probe location, a host enrolled by hand
// under another name) gets none, and its collector goes on as it did.
func Collection(st *store.Store) func(subject string) *targets.Collection {
	return func(subject string) *targets.Collection {
		if _, ok := st.Machine(subject); !ok {
			return nil
		}
		c := st.CollectionFor(subject).Collection
		return &c
	}
}

// Judged lists the machines whose collectors MachineDown is judged for: those with a collector Beacon
// installed and nothing running on it now, each with the silence its collection interval allows.
func Judged(st *store.Store) func() []watch.Collected {
	return func() []watch.Collected {
		recs := st.MachineCollectors()
		if len(recs) == 0 {
			return nil
		}
		inForce := st.CollectionsInForce()
		out := make([]watch.Collected, 0, len(recs))
		for name, rec := range recs {
			if !rec.Has() || rec.Pending != "" {
				continue
			}
			out = append(out, watch.Collected{Name: name, Installed: rec.Installed, Silent: SilentAfter(inForce[name].Collection.IntervalSeconds)})
		}
		return out
	}
}

// SaidBy is what a machine's collector last said, for the machines' list: the tracker's, and, for a machine not
// heard since Beacon started, when it was last seen before (package watch keeps that).
func SaidBy(t *Tracker, seen func(machine string) time.Time) func(machine string) (Said, bool) {
	return func(machine string) (Said, bool) {
		said, ok := t.Last(machine)
		if ok {
			return said, true
		}
		if seen != nil {
			if at := seen(machine); !at.IsZero() {
				return Said{LastSeen: at}, true
			}
		}
		return Said{}, false
	}
}

// KeepHosts drops from the tracker what was said with host tokens that are gone.
func KeepHosts(t *Tracker, st *store.Store) {
	hosts := map[string]bool{}
	for _, tok := range st.Tokens() {
		if tok.Has("host:write") && tok.Subject != "" {
			hosts[tok.Subject] = true
		}
	}
	t.Keep(func(subject string) bool { return hosts[subject] })
}
