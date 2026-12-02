package sshgate

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Scheduled jobs (store.JobSchedule): a person's command on machines, run as a job of its own each time
// its schedule comes due, always as that person. A schedule is made and changed by the person whose it
// is, who must be able to run the command on its machines when they save it; a person with
// machines:write may also switch anyone's off or remove it, never change what it runs. At each run the
// person is read afresh: one who may no longer run jobs gets a refused run on record, and each machine
// is checked as any job's is. A run has no client address, so an access rule limited to source
// networks gives it nothing. Schedules run on the instance that holds the channel, at most one run of a
// schedule at a time; runs missed while Beacon was stopped are not made up.

// ErrNoSchedule is a schedule that does not exist, or that the caller may not see.
var ErrNoSchedule = errors.New("no such schedule")

// ScheduleView is a schedule as the API shows it: whether its last run is still going.
type ScheduleView struct {
	store.JobSchedule
	Running bool `json:"running,omitempty"`
}

func (g *Gate) scheduleView(s store.JobSchedule) ScheduleView {
	v := ScheduleView{JobSchedule: s}
	if v.Runs == nil {
		v.Runs = []store.ScheduleRun{}
	}
	v.Running = len(s.Runs) > 0 && s.Runs[0].Job != "" && g.jobs.get(s.Runs[0].Job) != nil
	return v
}

// mayOversee reports whether p may see, switch off and remove other people's schedules.
func mayOversee(p store.Principal) bool { return p.Person() && p.Has("machines:write") }

// schedulePerson resolves who, a person with machines:ssh and a live credential, or says why not.
func (g *Gate) schedulePerson(who Actor) (store.Principal, error) {
	p, ok := g.principal(who)
	switch {
	case !ok || !p.Person():
		return store.Principal{}, fmt.Errorf("%w: scheduled jobs are a person's; agents schedule their own work and use run_command", ErrForbidden)
	case !p.Has("machines:ssh"):
		return store.Principal{}, fmt.Errorf("%w: jobs require the machines:ssh scope", ErrForbidden)
	}
	return p, nil
}

// Schedules lists the schedules who may see: their own, or every one for a person with machines:write.
func (g *Gate) Schedules(who Actor) ([]ScheduleView, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	p, _ := g.principal(who)
	out := []ScheduleView{}
	for _, s := range g.d.Store.JobSchedules() {
		if s.Creator == who.Key || mayOversee(p) {
			out = append(out, g.scheduleView(s))
		}
	}
	return out, nil
}

// Schedule returns one schedule who may see.
func (g *Gate) Schedule(who Actor, id string) (ScheduleView, error) {
	if g == nil {
		return ScheduleView{}, ErrDisabled
	}
	s, ok := g.d.Store.JobSchedule(id)
	p, _ := g.principal(who)
	if !ok || s.Creator != who.Key && !mayOversee(p) {
		return ScheduleView{}, fmt.Errorf("%w %q", ErrNoSchedule, id)
	}
	return g.scheduleView(s), nil
}

// mayRunOn checks that p may run commands on the schedule's machines now: each one named, as its
// account, and some machine in each group.
func (g *Gate) mayRunOn(who Actor, p store.Principal, s store.JobSchedule) error {
	for _, name := range s.Machines {
		if _, err := g.admit(who, name, s.Account, store.ActionExec); err != nil {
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

// sameWork reports whether two schedules run the same thing in the same places at the same times.
func sameWork(a, b store.JobSchedule) bool {
	return a.Name == b.Name && a.Command == b.Command && slices.Equal(a.Machines, b.Machines) && slices.Equal(a.Groups, b.Groups) &&
		a.Account == b.Account && a.Cwd == b.Cwd && a.Timeout == b.Timeout && a.Cron == b.Cron && a.Every == b.Every && a.TimeZone == b.TimeZone
}

// SaveSchedule adds a schedule (no ID) or changes one at version ifVersion (0: whatever it is). Who
// makes it runs it; only they change what it runs, and a person with machines:write may switch theirs
// off or on.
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
				return fmt.Errorf("%w: only %s changes what this schedule runs; you may switch it off or remove it", ErrForbidden, before.CreatorName)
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
		g.post(ctx, i18n.T(g.lang(), "%s scheduled job %s: %s", who.Name, after.Name, short(after.Command, 120)))
	case before.Enabled != after.Enabled && sameWork(*before, after):
		if after.Enabled {
			g.post(ctx, i18n.T(g.lang(), "%s switched on scheduled job %s", who.Name, after.Name))
		} else {
			g.post(ctx, i18n.T(g.lang(), "%s switched off scheduled job %s", who.Name, after.Name))
		}
	default:
		g.post(ctx, i18n.T(g.lang(), "%s changed scheduled job %s", who.Name, after.Name))
	}
	return g.scheduleView(after), nil
}

// DeleteSchedule removes a schedule: its maker, or a person with machines:write.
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
	g.post(ctx, i18n.T(g.lang(), "%s removed scheduled job %s", who.Name, old.Name))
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

// RunScheduleNow runs a schedule at once, as its maker, outside its times: only its maker asks.
func (g *Gate) RunScheduleNow(ctx context.Context, who Actor, id string) (store.Job, error) {
	if g == nil {
		return store.Job{}, ErrDisabled
	}
	s, ok := g.d.Store.JobSchedule(id)
	if !ok || s.Creator != who.Key {
		return store.Job{}, fmt.Errorf("%w %q", ErrNoSchedule, id)
	}
	run, job := g.runSchedule(ctx, s, who.From)
	if _, err := g.d.Store.RecordScheduleRun(s.ID, -1, run, g.now()); err != nil {
		g.d.Log.Warn("a scheduled job's run was not kept in its history", "schedule", s.ID, "err", err)
	}
	if run.State == store.RunRefused {
		return store.Job{}, fmt.Errorf("%w: %s", ErrForbidden, run.Error)
	}
	if run.State == store.RunSkipped {
		return store.Job{}, fmt.Errorf("%w: the run before is still going", ErrBadInput)
	}
	return job, nil
}

// RunSchedules runs the schedules that are due, each as its maker; Tidy calls it on the instance that
// holds the channel.
func (g *Gate) RunSchedules(ctx context.Context) int {
	if g == nil {
		return 0
	}
	return g.runDue(ctx, g.now())
}

// runDue runs the schedules due at now.
func (g *Gate) runDue(ctx context.Context, now time.Time) int {
	if g.requireLeader() != nil {
		return 0
	}
	n := 0
	for _, s := range g.d.Store.DueSchedules(now) {
		run, _ := g.runSchedule(ctx, s, netip.Addr{})
		if _, err := g.d.Store.RecordScheduleRun(s.ID, s.Version, run, now); err != nil {
			g.d.Log.Warn("a scheduled job's run was not kept in its history", "schedule", s.ID, "err", err)
		}
		if run.State == store.RunStarted {
			n++
		}
	}
	return n
}

// runSchedule starts one run of s as its maker, from where they asked when they ask (from: none for a
// run Beacon starts itself), and says how it went.
func (g *Gate) runSchedule(ctx context.Context, s store.JobSchedule, from netip.Addr) (store.ScheduleRun, store.Job) {
	run := store.ScheduleRun{At: g.now().UTC()}
	if len(s.Runs) > 0 && s.Runs[0].Job != "" && g.jobs.get(s.Runs[0].Job) != nil {
		run.State, run.Job = store.RunSkipped, s.Runs[0].Job
		return run, store.Job{}
	}
	who := Actor{Name: s.CreatorName, Via: "schedule", Key: s.Creator, From: from}
	refuse := func(err error) (store.ScheduleRun, store.Job) {
		run.State, run.Error = store.RunRefused, err.Error()
		_ = g.d.Store.Audit(store.AuditEntry{Actor: s.CreatorName, Via: "schedule", Action: "job_schedule_refused", Target: "schedule:" + s.ID, Detail: run.Error})
		g.post(ctx, i18n.T(g.lang(), "Scheduled job %s did not run as %s: %s", s.Name, s.CreatorName, run.Error))
		return run, store.Job{}
	}
	if _, err := g.schedulePerson(who); err != nil {
		return refuse(err)
	}
	j, err := g.StartJob(ctx, who, JobInput{Command: s.Command, Machines: s.Machines, Groups: s.Groups, Account: s.Account, Cwd: s.Cwd,
		Timeout: s.Timeout, schedule: s.ID})
	if err != nil {
		return refuse(err)
	}
	run.State, run.Job = store.RunStarted, j.ID
	return run, j
}
