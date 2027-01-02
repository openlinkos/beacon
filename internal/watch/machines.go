package watch

import (
	"time"

	"github.com/openlinkos/beacon/internal/router"
)

// MachineDown: a machine whose collector Beacon installed has sent nothing for three collection intervals,
// and for at least a minute. It is judged as a probe location's silence is: from what the gateway hears
// (HeardMachine), counting only the time Beacon was there to hear it, with the count kept in the database so
// that a restart or the standby goes on where it stood. A machine whose collector is being installed,
// upgraded or removed is not judged, and the count begins anew when an installation ends. The alert ends
// when the machine writes again.

// AlertMachine is the alert's name. Like ProbeLocationDown it has no switch: a machine that is to be silent has
// its collector removed, or the alert silenced.
const AlertMachine = "MachineDown"

// machineForget is how long a machine that is not judged (no collector of Beacon's, or one installed by
// hand) is remembered after it last wrote, for the machines' list.
const machineForget = 24 * time.Hour

// Collected is a machine that has a collector Beacon installed and nothing running on it now: its name, when
// the installation ended, and how long it may send nothing before it is down (collectors.SilentAfter of the
// collection interval in force for it).
type Collected struct {
	Name      string
	Installed time.Time
	Silent    time.Duration
}

// machine is what is known of a machine's collector. Seen is when it last wrote, by the clock; Since and
// Heard are what the silence is counted from, moved on by the time Beacon heard nobody.
type machine struct {
	Installed time.Time `json:"installed,omitzero"` // the installation the count is of
	Since     time.Time `json:"since,omitzero"`
	Heard     time.Time `json:"heard,omitzero"`
	Seen      time.Time `json:"seen,omitzero"`
}

// silentFrom is when the machine counts as down if nothing more is heard of it.
func (m *machine) silentFrom(after time.Duration) time.Time {
	from := m.Since
	if m.Heard.After(from) {
		from = m.Heard
	}
	return from.Add(after)
}

// HeardMachine takes that a machine's collector wrote at a time (gateway.Deps.HeardMachine).
func (w *Watch) HeardMachine(name string, at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.s.Machines == nil {
		w.s.Machines = map[string]*machine{}
	}
	m := w.s.Machines[name]
	if m == nil {
		m = &machine{}
		w.s.Machines[name] = m
	}
	if at = at.Round(0); at.After(m.Seen) {
		m.Seen = at
	}
	if at.After(m.Heard) {
		m.Heard = at
	}
}

// MachineSeen is when a machine's collector last wrote, also before Beacon restarted; zero when it never did.
func (w *Watch) MachineSeen(name string) time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	if m := w.s.Machines[name]; m != nil {
		return m.Seen
	}
	return time.Time{}
}

// ForgetMachine drops what is known of a machine's collector, which was removed. The machines' list then has
// nothing of it (MachineSeen), and an installation later counts from its own end.
func (w *Watch) ForgetMachine(name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.s.Machines, name)
}

// absentMachines takes the time Beacon heard nobody out of every machine's silence; w.mu is held. A machine
// that is down already stays down until it writes.
func (w *Watch) absentMachines(gap time.Duration) {
	for name, m := range w.s.Machines {
		if w.s.Alerts[key(AlertMachine, name, "")] != nil {
			continue
		}
		if !m.Since.IsZero() {
			m.Since = m.Since.Add(gap)
		}
		if !m.Heard.IsZero() {
			m.Heard = m.Heard.Add(gap)
		}
	}
}

// judgeMachines puts into want the machines that are down; w.mu is held.
func (w *Watch) judgeMachines(now time.Time, want map[string]router.Postable) {
	if w.s.Machines == nil {
		w.s.Machines = map[string]*machine{}
	}
	judged := map[string]bool{}
	if w.d.Machines != nil {
		for _, c := range w.d.Machines() {
			judged[c.Name] = true
			m := w.s.Machines[c.Name]
			if m == nil {
				m = &machine{}
				w.s.Machines[c.Name] = m
			}
			if !m.Installed.Equal(c.Installed) { // installed, or installed again: the count begins with it
				m.Installed, m.Since = c.Installed, c.Installed.Round(0)
				if now.Before(m.Since) {
					m.Since = now
				}
			}
			k := key(AlertMachine, c.Name, "")
			silent := !now.Before(m.silentFrom(c.Silent))
			if silent && (w.s.Alerts[k] != nil || now.Sub(w.from) >= settling) {
				want[k] = machineDown(c)
			}
		}
	}
	for name, m := range w.s.Machines {
		if judged[name] {
			continue
		}
		m.Installed, m.Since = time.Time{}, time.Time{} // not judged: an installation later counts from its own end
		if now.Sub(m.Seen) > machineForget {
			delete(w.s.Machines, name)
		}
	}
}

func machineLabels(name string) map[string]string {
	return map[string]string{"alertname": AlertMachine, "severity": "warning", "machine": name, "service": name}
}

func machineDown(c Collected) router.Postable {
	p := router.Postable{Labels: machineLabels(c.Name), Annotations: map[string]string{
		"summary": "Machine " + c.Name + " stopped reporting",
		"description": "The collector on " + c.Name + " has sent nothing for " + c.Silent.String() + ", three collection intervals and at least " +
			"a minute. The machine, its beacon-probe service or its path to Beacon is down; the collector queues what it " +
			"collects on disk and fills the gap when it is back.",
	}}
	atOnce(&p)
	return p
}

// atOnce has people told of an alert without the group wait. It is the one place MachineDown asks for that:
// router.Postable.GroupWait, a *time.Duration honoured for Beacon's own senders, comes with the alert
// handling's change, and until then the alert waits as any other does.
func atOnce(p *router.Postable) {
	p.GroupWait = new(time.Duration)
}
