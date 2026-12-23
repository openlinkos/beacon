package sshgate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Saved jobs run for an alert: by a healing rule when it fires, or by hand from it (bridge/healing.go,
// which decides when and keeps the record on the alert). Such a run is a job like any other, started here
// once it is known that whose it is may run it now: the saved job is still theirs, their account works,
// access is not paused and a rule gives them a machine. The alert goes to the command's standard input,
// never into the command; a Telnet device, which has none, gets the command alone.

const (
	// AlertJobLimit is how often a healing rule may run on one machine within AlertJobWindow, so that an
	// alert that comes and goes does not run its job without end.
	AlertJobLimit  = 3
	AlertJobWindow = time.Hour
)

var (
	// ErrJobGoesOn is a machine on which the saved job, or the same healing rule, still runs.
	ErrJobGoesOn = errors.New("the run before is still going")
	// ErrJobLimit is a machine on which a healing rule ran as often as it may.
	ErrJobLimit = fmt.Errorf("the rule ran %d times on it within an hour", AlertJobLimit)
)

// AlertJob starts a saved job (Job, its ID or its name) for the alert Trigger names (none: for no alert), on
// Machines, or on its own when none are given, with Stdin as each command's standard input.
type AlertJob struct {
	Job      string
	Machines []string
	Stdin    string
	Trigger  store.JobTrigger
}

// NotRun is a machine an alert's job did not start on, and why: ErrJobGoesOn or ErrJobLimit.
type NotRun struct {
	Machine string
	Err     error
}

// OwnJobs are the saved jobs who may run: a person's own, an agent's owner's.
func (g *Gate) OwnJobs(who Actor) ([]store.JobSchedule, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	p, ok := g.principal(who)
	if !ok || !p.Has("machines:ssh") {
		return nil, fmt.Errorf("%w: jobs require the machines:ssh scope", ErrForbidden)
	}
	return g.jobsOf(p), nil
}

func (g *Gate) jobsOf(p store.Principal) []store.JobSchedule {
	out := []store.JobSchedule{}
	for _, s := range g.d.Store.JobSchedules() {
		if p.User != "" && s.Creator == "user:"+p.User {
			out = append(out, s)
		}
	}
	return out
}

// savedJobOf is the saved job called id (or named so) as who may run it now, with who as resolved now: a
// person runs their own, an agent its owner's, with its own rights on its own machines.
func (g *Gate) savedJobOf(who Actor, id string) (store.JobSchedule, store.Principal, error) {
	p, ok := g.principal(who)
	if !ok {
		return store.JobSchedule{}, p, fmt.Errorf("%w: the account of %s is disabled or gone", ErrForbidden, who.Name)
	}
	jobs := g.jobsOf(p)
	i := slices.IndexFunc(jobs, func(s store.JobSchedule) bool { return s.ID == id })
	if i < 0 {
		i = slices.IndexFunc(jobs, func(s store.JobSchedule) bool { return s.Name == id })
	}
	if i < 0 {
		return store.JobSchedule{}, p, fmt.Errorf("%w %q", ErrNoSchedule, id)
	}
	s := jobs[i]
	if !p.Has("machines:ssh") {
		return s, p, fmt.Errorf("%w: %s may no longer run jobs (machines:ssh)", ErrForbidden, who.Name)
	}
	if g.Paused() {
		return s, p, fmt.Errorf("%w since %s", ErrPaused, g.PausedSince().UTC().Format(time.RFC3339))
	}
	return s, p, nil
}

// admitted says why who may run on none of machines as account; nil when they may on one.
func (g *Gate) admitted(who Actor, machines []string, account string) error {
	var first error
	for _, m := range machines {
		_, err := g.admitAny(who, m, account)
		if err == nil {
			return nil
		}
		if first == nil {
			first = err
		}
	}
	return first
}

// CheckAlertJob says why the saved job id could not run now as who, and its name when it is there: nil
// when it could, on one of its own machines at least, or, when an alert names them, on some machine.
func (g *Gate) CheckAlertJob(who Actor, id string, own bool) (string, error) {
	if g == nil {
		return "", ErrDisabled
	}
	s, p, err := g.savedJobOf(who, id)
	if err != nil {
		return s.Name, err
	}
	machines := g.reachable(p)
	if own {
		if machines, err = g.jobMachines(p, JobInput{Machines: s.Machines, Groups: s.Groups}); err != nil {
			return s.Name, err
		}
	}
	if len(machines) == 0 {
		return s.Name, fmt.Errorf("%w: %s may use no machine", ErrDenied, who.Name)
	}
	return s.Name, g.admitted(who, machines, s.Account)
}

// RunAlertJob starts a saved job for an alert as who. A machine the job or the rule still runs on, or on
// which the rule ran as often as it may, is left out and named, and with none left nothing starts: the job
// it returns has no ID. A machine who may not use is in the job, refused with its reason, as in every job;
// when they may use none, nothing starts and the error says why. The job is on record, with its trigger,
// before anything runs, so that AlertJobOf finds it after a restart, and a delivery that has its job gets that
// one back: whoever asks twice, it runs once.
func (g *Gate) RunAlertJob(ctx context.Context, who Actor, in AlertJob) (store.Job, []NotRun, error) {
	if g == nil {
		return store.Job{}, nil, ErrDisabled
	}
	if err := g.requireLeader(); err != nil {
		return store.Job{}, nil, err
	}
	g.savedRuns.Lock() // what runs is read and added to at once
	defer g.savedRuns.Unlock()
	if in.Trigger.Delivery != "" {
		if j, ok := g.AlertJobOf(in.Trigger.Delivery, g.now().Add(-AlertJobWindow)); ok {
			return j, nil, nil
		}
	}
	s, p, err := g.savedJobOf(who, in.Job)
	if err != nil {
		return store.Job{}, nil, err
	}
	ji := JobInput{Machines: in.Machines}
	if len(in.Machines) == 0 {
		ji = JobInput{Machines: s.Machines, Groups: s.Groups}
	}
	machines, err := g.jobMachines(p, ji)
	if err != nil {
		return store.Job{}, nil, err
	}
	busy, often := g.busyWith(s.ID, in.Trigger.Rule), g.ranOften(in.Trigger.Rule)
	var out []NotRun
	machines = slices.DeleteFunc(machines, func(m string) bool {
		switch {
		case busy[m]:
			out = append(out, NotRun{m, ErrJobGoesOn})
		case often[m] >= AlertJobLimit:
			out = append(out, NotRun{m, ErrJobLimit})
		default:
			return false
		}
		return true
	})
	if len(machines) == 0 {
		return store.Job{}, out, nil
	}
	if err := g.admitted(who, machines, s.Account); err != nil {
		return store.Job{}, out, err
	}
	var trigger *store.JobTrigger
	if in.Trigger.Alert != "" {
		trigger = &in.Trigger
	}
	j, err := g.StartJob(ctx, who, JobInput{Command: s.Command, Machines: machines, Account: s.Account, Cwd: s.Cwd, Timeout: s.Timeout,
		schedule: s.ID, trigger: trigger, stdin: in.Stdin})
	if err != nil {
		return store.Job{}, out, err
	}
	if _, err := g.d.Store.RecordScheduleRun(s.ID, store.ScheduleRun{At: j.Created, Job: j.ID, State: store.RunStarted}); err != nil {
		g.d.Log.Warn("a saved job's run was not kept in its history", "schedule", s.ID, "err", err)
	}
	return j, out, nil
}

// busyWith are the machines on which a run of the saved job, or of the healing rule, has not ended.
func (g *Gate) busyWith(saved, rule string) map[string]bool {
	g.jobs.mu.Lock()
	running := make([]*runningJob, 0, len(g.jobs.by))
	for _, rj := range g.jobs.by {
		running = append(running, rj)
	}
	g.jobs.mu.Unlock()
	out := map[string]bool{}
	for _, rj := range running {
		j := g.jobView(rj)
		if j.Schedule != saved && (rule == "" || j.Trigger == nil || j.Trigger.Rule != rule) {
			continue
		}
		for _, r := range j.Results {
			if r.State == "pending" || r.State == store.JobRunning {
				out[r.Machine] = true
			}
		}
	}
	return out
}

// ranOften counts, by machine, the runs of the healing rule within AlertJobWindow; none for a run by hand.
func (g *Gate) ranOften(rule string) map[string]int {
	out := map[string]int{}
	if rule == "" {
		return out
	}
	g.d.Store.JobsBack(g.now().Add(-AlertJobWindow), time.Time{}, func(j store.Job) bool {
		if j.Trigger != nil && j.Trigger.Rule == rule {
			for _, r := range j.Results {
				out[r.Machine]++
			}
		}
		return true
	})
	return out
}

// AlertJobOf finds the job started for the alert's delivery since from, as it stands; one that was running
// when another instance or an earlier start of Beacon had it is interrupted.
func (g *Gate) AlertJobOf(delivery string, from time.Time) (store.Job, bool) {
	if g == nil {
		return store.Job{}, false
	}
	var out store.Job
	g.d.Store.JobsBack(from, time.Time{}, func(j store.Job) bool {
		if j.Trigger != nil && j.Trigger.Delivery == delivery {
			out = j
		}
		return out.ID == ""
	})
	if out.ID == "" {
		return store.Job{}, false
	}
	return g.AlertJobEnd(context.Background(), out.ID, 0)
}

// AlertJobEnd waits until the job ends, or d passes (0: not at all), and returns it as it then stands.
func (g *Gate) AlertJobEnd(ctx context.Context, id string, d time.Duration) (store.Job, bool) {
	if g == nil {
		return store.Job{}, false
	}
	if rj := g.jobs.get(id); rj != nil {
		if d > 0 {
			select {
			case <-rj.done:
			case <-time.After(d):
			case <-ctx.Done():
			}
		}
		if rj := g.jobs.get(id); rj != nil {
			return g.jobView(rj), true
		}
	}
	j, ok := g.d.Store.Job(id)
	if ok && j.State == store.JobRunning && g.jobs.get(id) == nil {
		j.State = store.JobInterrupted
	}
	return j, ok
}
