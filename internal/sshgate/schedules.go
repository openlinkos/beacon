package sshgate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Saved jobs (store.JobSchedule), as in JumpServer's job centre: a person's or an agent's command on
// machines, run as a job of its own each time they ask, or its schedule comes due when it has one, always
// as whoever made it, never as anyone with wider rights. A saved job is made and changed by its maker, who
// must be able to run the command on its machines when they save it; who oversees it (mayOversee) may also
// switch its schedule off or remove it, never change what it runs, nor switch it on with less than its
// maker's rights (maySwitchOn): nobody's edit has a command run with rights wider than their own. At each run
// the maker is read afresh: a person who may no longer run jobs, or an agent that may not, whose owner may
// not or that has no credential left, gets a refused run on record, and each machine is checked as any job's
// is. What an agent saves through an OAuth sign-in runs with what that sign-in allows, and ends with it
// (JobSchedule.CreatorCred).
// A run its schedule starts has no client address, so an access rule limited to source networks gives it
// nothing. Schedules run on the instance that holds the channel, at most one run of a saved job at a time,
// whatever started it; runs missed while Beacon was stopped are not made up.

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
	v.CreatorCred = ""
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

// overseesAll reports whether p may see, switch off and remove everyone's saved jobs: a person with
// machines:write, or an agent that has it and reaches all machines.
func overseesAll(p store.Principal) bool {
	return p.ActsForPerson() && p.Has("machines:write") && (p.Person() || p.IsAll())
}

// mayOversee reports whether p may see, switch off and remove the saved job s of someone else: whoever
// oversees them all, an agent with machines:write that reaches the job's machines, and a person the jobs
// of their own agents.
func (g *Gate) mayOversee(p store.Principal, s store.JobSchedule) bool {
	switch {
	case overseesAll(p):
		return true
	case p.Person():
		return g.byAgentOf(p, s)
	}
	return p.ActsForPerson() && p.Has("machines:write") && g.reachesAll(p, s)
}

// byAgentOf reports whether an agent of p, a person, made the saved job s.
func (g *Gate) byAgentOf(p store.Principal, s store.JobSchedule) bool {
	name, ok := strings.CutPrefix(s.Creator, "agent:")
	a, known := g.d.Store.Agent(name)
	return p.Person() && ok && known && a.Owner == p.User
}

// maySwitchOn reports whether p, who oversees the saved job s of someone else, may switch its schedule on: it
// then runs with its maker's rights, so only who has no fewer does, an owner, and a person for the jobs of
// their own agents. An agent switches on none but its own, its person's neither.
func (g *Gate) maySwitchOn(p store.Principal, s store.JobSchedule) bool {
	return p.Owner() || g.byAgentOf(p, s)
}

// reachesAll reports whether p reaches every machine s names, and every one in its groups.
func (g *Gate) reachesAll(p store.Principal, s store.JobSchedule) bool {
	if slices.ContainsFunc(s.Machines, func(m string) bool { return !p.Reaches(m) }) {
		return false
	}
	desc := store.GroupDescendants(g.d.Store.MachineGroups())
	return !slices.ContainsFunc(g.d.Store.Machines(), func(m store.Machine) bool {
		return !p.Reaches(m.Name) && slices.ContainsFunc(s.Groups, func(id string) bool {
			return slices.ContainsFunc(m.Groups, func(in string) bool { return slices.Contains(desc[id], in) })
		})
	})
}

// scheduleMaker resolves who, a person or an agent that may run jobs now, or says why not.
func (g *Gate) scheduleMaker(who Actor) (store.Principal, error) {
	p, ok := g.livePrincipal(who)
	switch {
	case !ok:
		return store.Principal{}, fmt.Errorf("%w: %s has no account or credential that works any more", ErrForbidden, who.Name)
	case !p.ActsForPerson():
		return store.Principal{}, fmt.Errorf("%w: saved jobs are a person's or an agent's; a token of its own runs jobs only by hand", ErrForbidden)
	case !p.Has("machines:ssh"):
		return store.Principal{}, fmt.Errorf("%w: jobs require the machines:ssh scope%s", ErrForbidden, p.RequestHint())
	}
	return p, nil
}

// signIn is the OAuth sign-in (grant:ID) that p came through and is held to; "" for anyone else.
func signIn(p store.Principal) string {
	if p.Grant == "" {
		return ""
	}
	return "grant:" + p.Grant
}

// maySee reports whether who, p, may see a saved job: its maker, their agents that may run jobs (it is what
// they may run from an alert), and who oversees it.
func (g *Gate) maySee(who Actor, p store.Principal, s store.JobSchedule) bool {
	return s.Creator == who.Key || p.Agent != "" && s.Creator == "user:"+p.User && p.Has("machines:ssh") || g.mayOversee(p, s)
}

// Schedules lists the saved jobs who may see: their own, a person their agents', an agent its owner's, and
// with machines:write those they oversee.
func (g *Gate) Schedules(who Actor) ([]ScheduleView, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	p, _ := g.principal(who)
	out := []ScheduleView{}
	for _, s := range g.d.Store.JobSchedules() {
		if g.maySee(who, p, s) {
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
	if !ok || !g.maySee(who, p, s) {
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
// makes it runs it; only they change what it runs. Who oversees it may switch its schedule off, and on when
// they have no fewer rights than its maker.
func (g *Gate) SaveSchedule(ctx context.Context, who Actor, s store.JobSchedule, ifVersion int64) (ScheduleView, error) {
	if g == nil {
		return ScheduleView{}, ErrDisabled
	}
	p, err := g.scheduleMaker(who)
	if err != nil && s.ID == "" {
		return ScheduleView{}, err
	}
	if s.ID == "" {
		s.Creator, s.CreatorName, s.CreatorCred = who.Key, who.Name, signIn(p)
	}
	check := func(before, after *store.JobSchedule) error {
		if before != nil && before.Creator != who.Key {
			po, ok := g.livePrincipal(who)
			switch {
			case !ok || !g.mayOversee(po, *before):
				return fmt.Errorf("%w %q", ErrNoSchedule, before.ID)
			case !sameWork(*before, *after):
				return fmt.Errorf("%w: only %s changes what this job runs; you may switch it off or remove it", ErrForbidden, before.CreatorName)
			case after.Enabled && !before.Enabled && !g.maySwitchOn(po, *before):
				return fmt.Errorf("%w: only %s or an owner switches this job on; you may switch it off or remove it", ErrForbidden, before.CreatorName)
			}
			return nil
		}
		if err != nil {
			return err
		}
		if before == nil || !sameWork(*before, *after) || after.Enabled && !before.Enabled {
			after.CreatorCred = signIn(p) // what this sign-in had it do is held to it
			if after.Enabled {
				return g.mayRunOn(who, p, *after)
			}
		}
		return nil
	}
	before, after, serr := g.d.Store.SaveJobSchedule(s, ifVersion, who.Name, who.Via, check, store.Cause{Run: who.Run, Reason: who.Reason})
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

// DeleteSchedule removes a saved job: its maker, or who oversees it.
func (g *Gate) DeleteSchedule(ctx context.Context, who Actor, id string) error {
	if g == nil {
		return ErrDisabled
	}
	check := func(before, _ *store.JobSchedule) error {
		if before.Creator == who.Key {
			return nil
		}
		if p, ok := g.livePrincipal(who); ok && g.mayOversee(p, *before) {
			return nil
		}
		return fmt.Errorf("%w %q", ErrNoSchedule, id)
	}
	old, err := g.d.Store.DeleteJobSchedule(id, who.Name, who.Via, check, store.Cause{Run: who.Run, Reason: who.Reason})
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

// RunSchedules runs the saved jobs that are due, each as its maker, through the sign-in it is held to; Tidy
// calls it on the instance that holds the channel.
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
		run, _ := g.runSchedule(ctx, Actor{Name: s.CreatorName, Via: "schedule", Key: s.Creator, Cred: s.CreatorCred}, s)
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
	_, err := g.scheduleMaker(who)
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
