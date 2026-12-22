package sshgate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Saved jobs (store.JobSchedule), as in JumpServer's job centre: a person's command on machines, run as a
// job of its own each time they ask, or its schedule comes due when it has one, always as that person. A
// saved job is made and changed by the person whose it is, who must be able to run the command on its
// machines when they save it; a person with machines:write may also switch anyone's schedule off or remove
// the job, never change what it runs. At each run the person is read afresh: one who may no longer run jobs
// gets a refused run on record, and each machine is checked as any job's is. A run its schedule starts has
// no client address, so an access rule limited to source networks gives it nothing. Schedules run on the
// instance that holds the channel, at most one run of a saved job at a time, whatever started it; runs missed
// while Beacon was stopped are not made up.

// scheduleLate is how late a run may start, after a restart or on the instance that takes over. A run later
// than that was missed.
const scheduleLate = 2 * time.Minute

// ErrNoSchedule is a saved job that does not exist, or that the caller may not see.
var ErrNoSchedule = errors.New("no such saved job")

// ScheduleView is a saved job as the API shows it: whether its last run is still going, and how it went.
type ScheduleView struct {
	store.JobSchedule
	Running bool        `json:"running,omitempty"`
	Last    *JobOutcome `json:"last_result,omitempty"` // none when it never ran, or its last run started no job
}

// JobOutcome is how a job went, or goes: its state, and how many of its machines there are and did not
// come to a good end.
type JobOutcome struct {
	State    string `json:"state"`
	Machines int    `json:"machines"`
	Failed   int    `json:"failed"`
}

// outcome counts how a job went. A machine that has not ended yet has not failed.
func outcome(j store.Job) *JobOutcome {
	o := &JobOutcome{State: j.State, Machines: len(j.Results)}
	for _, r := range j.Results {
		switch r.State {
		case "ok", JobRan, "pending", store.JobRunning:
		default:
			o.Failed++
		}
	}
	return o
}

func (g *Gate) scheduleView(s store.JobSchedule) ScheduleView {
	v := ScheduleView{JobSchedule: s}
	if v.Runs == nil {
		v.Runs = []store.ScheduleRun{}
	}
	v.Running = g.liveRun(s.ID) != ""
	if len(s.Runs) == 0 || s.Runs[0].State != store.RunStarted {
		return v
	}
	if rj := g.jobs.get(s.Runs[0].Job); rj != nil {
		v.Last = outcome(g.jobView(rj))
	} else if j, ok := g.d.Store.Job(s.Runs[0].Job); ok {
		v.Last = outcome(j)
	}
	return v
}

// mayOversee reports whether p may see, switch off and remove other people's saved jobs.
func mayOversee(p store.Principal) bool { return p.Person() && p.Has("machines:write") }

// schedulePerson resolves who, a person with machines:ssh and a live credential, or says why not.
func (g *Gate) schedulePerson(who Actor) (store.Principal, error) {
	p, ok := g.principal(who)
	switch {
	case !ok || !p.Person():
		return store.Principal{}, fmt.Errorf("%w: saved jobs are a person's; agents keep their own work and use run_command", ErrForbidden)
	case !p.Has("machines:ssh"):
		return store.Principal{}, fmt.Errorf("%w: jobs require the machines:ssh scope", ErrForbidden)
	}
	return p, nil
}

// maySee reports whether who, p, may see a saved job: its maker, their agents that may run jobs (it is what
// they may run from an alert), and a person who oversees them all.
func maySee(who Actor, p store.Principal, s store.JobSchedule) bool {
	return s.Creator == who.Key || mayOversee(p) || p.Agent != "" && p.User != "" && s.Creator == "user:"+p.User && p.Has("machines:ssh")
}

// Schedules lists the saved jobs who may see: their own, an agent its owner's, or every one for a person with
// machines:write.
func (g *Gate) Schedules(who Actor) ([]ScheduleView, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	p, _ := g.principal(who)
	out := []ScheduleView{}
	for _, s := range g.d.Store.JobSchedules() {
		if maySee(who, p, s) {
			out = append(out, g.scheduleView(s))
		}
	}
	return out, nil
}

// Schedule returns one saved job who may see.
func (g *Gate) Schedule(who Actor, id string) (ScheduleView, error) {
	if g == nil {
		return ScheduleView{}, ErrDisabled
	}
	s, ok := g.d.Store.JobSchedule(id)
	p, _ := g.principal(who)
	if !ok || !maySee(who, p, s) {
		return ScheduleView{}, fmt.Errorf("%w %q", ErrNoSchedule, id)
	}
	return g.scheduleView(s), nil
}

// mayRunOn checks that p may run commands on the saved job's machines now: each one named, as its
// account, and some machine in each group.
func (g *Gate) mayRunOn(who Actor, p store.Principal, s store.JobSchedule) error {
	for _, name := range s.Machines {
		if _, err := g.admit(who, name, s.Account); err != nil {
			return err
		}
	}
	if len(s.Groups) > 0 {
		if _, err := g.jobMachines(p, JobInput{Groups: s.Groups}); err != nil {
			return err
		}
	}
	return nil
}

// sameWork reports whether two saved jobs run the same thing in the same places at the same times.
func sameWork(a, b store.JobSchedule) bool {
	return a.Name == b.Name && a.Command == b.Command && slices.Equal(a.Machines, b.Machines) && slices.Equal(a.Groups, b.Groups) &&
		a.Account == b.Account && a.Cwd == b.Cwd && a.Timeout == b.Timeout && a.Cron == b.Cron && a.Every == b.Every && a.TimeZone == b.TimeZone
}

// SaveSchedule adds a saved job (no ID) or changes one at version ifVersion (0: whatever it is). Who
// makes it runs it; only they change what it runs, and a person with machines:write may switch its
// schedule off or on.
func (g *Gate) SaveSchedule(ctx context.Context, who Actor, s store.JobSchedule, ifVersion int64) (ScheduleView, error) {
	if g == nil {
		return ScheduleView{}, ErrDisabled
	}
	p, err := g.schedulePerson(who)
	if err != nil && s.ID == "" {
		return ScheduleView{}, err
	}
	if s.ID == "" {
		s.Creator, s.CreatorName = who.Key, who.Name
	}
	check := func(before, after *store.JobSchedule) error {
		if before != nil && before.Creator != who.Key {
			if po, ok := g.principal(who); !ok || !mayOversee(po) {
				return fmt.Errorf("%w %q", ErrNoSchedule, before.ID)
			}
			if !sameWork(*before, *after) {
				return fmt.Errorf("%w: only %s changes what this job runs; you may switch it off or remove it", ErrForbidden, before.CreatorName)
			}
			return nil
		}
		if err != nil {
			return err
		}
		if after.Enabled && (before == nil || !sameWork(*before, *after) || !before.Enabled) {
			return g.mayRunOn(who, p, *after)
		}
		return nil
	}
	before, after, serr := g.d.Store.SaveJobSchedule(s, ifVersion, who.Name, who.Via, check)
	if serr != nil {
		return ScheduleView{}, scheduleError(serr)
	}
	switch {
	case before == nil:
		g.post(ctx, i18n.T(g.lang(), "%s saved the job %s: %s", who.Name, after.Name, short(after.Command, 120)))
	case before.Enabled != after.Enabled && sameWork(*before, after):
		if after.Enabled {
			g.post(ctx, i18n.T(g.lang(), "%s switched on the job %s", who.Name, after.Name))
		} else {
			g.post(ctx, i18n.T(g.lang(), "%s switched off the job %s", who.Name, after.Name))
		}
	default:
		g.post(ctx, i18n.T(g.lang(), "%s changed the job %s", who.Name, after.Name))
	}
	return g.scheduleView(after), nil
}

// DeleteSchedule removes a saved job: its maker, or a person with machines:write.
func (g *Gate) DeleteSchedule(ctx context.Context, who Actor, id string) error {
	if g == nil {
		return ErrDisabled
	}
	check := func(before, _ *store.JobSchedule) error {
		if before.Creator == who.Key {
			return nil
		}
		if p, ok := g.principal(who); ok && mayOversee(p) {
			return nil
		}
		return fmt.Errorf("%w %q", ErrNoSchedule, id)
	}
	old, err := g.d.Store.DeleteJobSchedule(id, who.Name, who.Via, check)
	if err != nil {
		return scheduleError(err)
	}
	g.post(ctx, i18n.T(g.lang(), "%s removed the job %s", who.Name, old.Name))
	return nil
}

func scheduleError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w: %v", ErrNoSchedule, err) //nolint:errorlint // one wrapped error is enough
	case errors.Is(err, store.ErrConflict):
		return ErrRuleChanged
	case errors.Is(err, store.ErrBadSchedule):
		return fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	return err
}

// RunScheduleNow runs a saved job at once, outside its times if it has any: only its maker asks.
func (g *Gate) RunScheduleNow(ctx context.Context, who Actor, id string) (store.Job, error) {
	if g == nil {
		return store.Job{}, ErrDisabled
	}
	if err := g.requireLeader(); err != nil {
		return store.Job{}, err
	}
	s, ok := g.d.Store.JobSchedule(id)
	if !ok || s.Creator != who.Key {
		return store.Job{}, fmt.Errorf("%w %q", ErrNoSchedule, id)
	}
	run, job := g.runSchedule(ctx, who, s)
	if run.State == store.RunRefused {
		return store.Job{}, fmt.Errorf("%w: %s", ErrForbidden, run.Error)
	}
	if run.State == store.RunSkipped {
		return store.Job{}, fmt.Errorf("%w: the run before is still going", ErrBadInput)
	}
	return job, nil
}

// RunSchedules runs the saved jobs that are due, each as its maker; Tidy calls it on the instance that
// holds the channel.
func (g *Gate) RunSchedules(ctx context.Context) int {
	if g == nil {
		return 0
	}
	return g.runDue(ctx, g.now())
}

// runDue runs the saved jobs due at now. Each run is taken before it starts, and one that comes too late is
// let go.
func (g *Gate) runDue(ctx context.Context, now time.Time) int {
	if g.requireLeader() != nil {
		return 0
	}
	n := 0
	for _, s := range g.d.Store.DueSchedules(now) {
		taken, err := g.d.Store.TakeScheduleRun(s, now)
		if err != nil {
			g.d.Log.Warn("a saved job that is due was not run", "schedule", s.ID, "err", err)
		}
		if !taken {
			continue
		}
		if now.Sub(s.Next) > scheduleLate {
			g.d.Log.Info("a saved job's run was missed, and is not made up", "schedule", s.ID, "due", s.Next)
			continue
		}
		run, _ := g.runSchedule(ctx, Actor{Name: s.CreatorName, Via: "schedule", Key: s.Creator}, s)
		if run.State == store.RunStarted {
			n++
		}
	}
	return n
}

// runSchedule starts one run of s as its maker (who, through what they asked with, or through its schedule),
// and says how it went, as the job's history then has it.
func (g *Gate) runSchedule(ctx context.Context, who Actor, s store.JobSchedule) (store.ScheduleRun, store.Job) {
	run, job := g.startSaved(ctx, who, s)
	if run.State == store.RunRefused {
		_ = g.d.Store.Audit(store.AuditEntry{Actor: s.CreatorName, Via: who.Via, Action: "job_schedule_refused", Target: "schedule:" + s.ID, Detail: run.Error})
		g.post(ctx, i18n.T(g.lang(), "The job %s did not run as %s: %s", s.Name, s.CreatorName, run.Error))
	}
	return run, job
}

func (g *Gate) startSaved(ctx context.Context, who Actor, s store.JobSchedule) (run store.ScheduleRun, job store.Job) {
	g.savedRuns.Lock() // what runs is read and added to at once
	defer g.savedRuns.Unlock()
	run.At = g.now().UTC()
	defer func() {
		if _, err := g.d.Store.RecordScheduleRun(s.ID, run); err != nil {
			g.d.Log.Warn("a saved job's run was not kept in its history", "schedule", s.ID, "err", err)
		}
	}()
	if live := g.liveRun(s.ID); live != "" {
		run.State, run.Job = store.RunSkipped, live
		return run, store.Job{}
	}
	_, err := g.schedulePerson(who)
	if err == nil {
		job, err = g.StartJob(ctx, who, JobInput{Command: s.Command, Machines: s.Machines, Groups: s.Groups, Account: s.Account, Cwd: s.Cwd,
			Timeout: s.Timeout, schedule: s.ID})
	}
	if err != nil {
		run.State, run.Error = store.RunRefused, err.Error()
		return run, store.Job{}
	}
	run.State, run.Job = store.RunStarted, job.ID
	return run, job
}

// liveRun is a run of the saved job that has not ended, whatever started it: its schedule, a person or an
// alert; "" when there is none.
func (g *Gate) liveRun(saved string) string {
	g.jobs.mu.Lock()
	defer g.jobs.mu.Unlock()
	for id, rj := range g.jobs.by {
		if rj.job.Schedule == saved {
			return id
		}
	}
	return ""
}
