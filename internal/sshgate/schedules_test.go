package sshgate

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestScheduledJobs: a person saves a job with a schedule, on machines they may run it on; each run is a job of
// its own, run as them; a run due while the one before still goes is skipped; a run whose maker may no
// longer run jobs is refused and on record; only the maker changes what it runs, and a person with
// machines:write may switch it off; agents and tokens schedule nothing.
func TestScheduledJobs(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	ctx := context.Background()
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	inv, _, _ := e.st.CreateInvitation("operator", "", store.LinkMaker{Name: "alice", Key: "user:alice"})
	if _, err := e.st.Join(inv, "bob", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	bob := Actor{Name: "bob", Via: "console", Key: "user:bob"}
	token := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	sched := store.JobSchedule{Name: "Uptime", Command: "sleep 1; printf scheduled", Machines: []string{"box"}, Every: 5, Enabled: true}

	if _, err := e.g.SaveSchedule(ctx, token, sched, 0); !errors.Is(err, ErrForbidden) {
		t.Errorf("a token schedules: %v", err)
	}
	nowhere := sched
	nowhere.Machines = []string{"elsewhere"}
	if _, err := e.g.SaveSchedule(ctx, bob, nowhere, 0); err == nil {
		t.Error("a schedule on a machine that does not exist")
	}
	v, err := e.g.SaveSchedule(ctx, bob, sched, 0)
	if err != nil {
		t.Fatal(err)
	}
	if v.Creator != "user:bob" || v.Next.IsZero() {
		t.Fatalf("the schedule: %+v", v)
	}
	if l, _ := e.g.Schedules(token); len(l) != 0 {
		t.Errorf("a token sees others' schedules: %d", len(l))
	}
	if l, _ := e.g.Schedules(alice); len(l) != 1 {
		t.Errorf("a person with machines:write sees every schedule: %d", len(l))
	}

	// it comes due: a job as bob; due again while it runs: skipped
	at := v.Next.Add(time.Second)
	if n := e.g.runDue(ctx, at); n != 1 {
		t.Fatalf("runs started: %d", n)
	}
	s, _ := e.st.JobSchedule(v.ID)
	if len(s.Runs) != 1 || s.Runs[0].State != store.RunStarted || !s.Next.After(at) {
		t.Fatalf("after the first run: %+v", s)
	}
	if n := e.g.runDue(ctx, s.Next.Add(time.Second)); n != 0 {
		t.Errorf("a run while the one before goes: %d started", n)
	}
	s, _ = e.st.JobSchedule(v.ID)
	if s.Runs[0].State != store.RunSkipped {
		t.Errorf("skipped: %+v", s.Runs[0])
	}
	p, _ := e.st.AccountPrincipal("bob")
	j, err := e.g.WaitJob(ctx, p, s.Runs[len(s.Runs)-1].Job, 10*time.Second)
	if err != nil || j.State != store.JobDone || j.Schedule != v.ID || j.Actor != "bob" || j.Via != "schedule" ||
		j.Results[0].State != "ok" || !strings.Contains(j.Results[0].Output, "scheduled") {
		t.Fatalf("the run's job: %+v %v", j, err)
	}
	if jobs, _ := e.g.Jobs(p, JobFilter{Schedule: v.ID}); len(jobs) != 1 {
		t.Errorf("the schedule's jobs: %d", len(jobs))
	}

	// only bob changes what it runs; alice, with machines:write, switches it off and on
	changed := s
	changed.Command = "rm -rf /tmp/x"
	if _, err := e.g.SaveSchedule(ctx, alice, changed, 0); !errors.Is(err, ErrForbidden) {
		t.Errorf("another person changes what it runs: %v", err)
	}
	off := s
	off.Enabled = false
	if v, err := e.g.SaveSchedule(ctx, alice, off, 0); err != nil || v.Enabled || v.Creator != "user:bob" {
		t.Errorf("switched off by alice: %+v %v", v, err)
	}
	if n := e.g.runDue(ctx, at.Add(time.Hour)); n != 0 {
		t.Errorf("a schedule switched off ran: %d", n)
	}
	s, _ = e.st.JobSchedule(v.ID)
	s.Enabled = true
	if _, err := e.g.SaveSchedule(ctx, bob, s, 0); err != nil {
		t.Fatal(err)
	}

	// bob demoted below machines:ssh: the next run is refused, and on record
	if _, err := e.st.UpdateAccount("bob", func(a *store.Account) error { a.Role = "viewer"; return nil }); err != nil {
		t.Fatal(err)
	}
	s, _ = e.st.JobSchedule(v.ID)
	if n := e.g.runDue(ctx, s.Next.Add(time.Second)); n != 0 {
		t.Errorf("a run of a person without machines:ssh started: %d", n)
	}
	s, _ = e.st.JobSchedule(v.ID)
	if s.Runs[0].State != store.RunRefused || !strings.Contains(s.Runs[0].Error, "machines:ssh") {
		t.Errorf("refused: %+v", s.Runs[0])
	}
	if entries, _, _ := e.st.AuditQuery(store.AuditFilter{Action: "job_schedule_refused", Limit: 5}); len(entries) != 1 {
		t.Errorf("the refusal in the audit log: %d", len(entries))
	}
	if err := e.g.DeleteSchedule(ctx, token, v.ID); !errors.Is(err, ErrNoSchedule) {
		t.Errorf("a token removes it: %v", err)
	}
	if err := e.g.DeleteSchedule(ctx, bob, v.ID); err != nil {
		t.Errorf("its maker removes it: %v", err)
	}
}

// TestSavedJobByHand: a saved job without a schedule is never started by the clock; its maker runs it, the
// run a job of its own through what they asked with, in its history with how it went; no one else runs it.
func TestSavedJobByHand(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	ctx := context.Background()
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	inv, _, _ := e.st.CreateInvitation("operator", "", store.LinkMaker{Name: "alice", Key: "user:alice"})
	if _, err := e.st.Join(inv, "bob", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	bob := Actor{Name: "bob", Via: "console", Key: "user:bob"}

	v, err := e.g.SaveSchedule(ctx, bob, store.JobSchedule{Name: "Fails", Command: "printf by-hand; exit 3", Machines: []string{"box"}, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Next.IsZero() || v.Last != nil || v.Running {
		t.Errorf("saved: %+v", v)
	}
	if n := e.g.runDue(ctx, time.Now().AddDate(2, 0, 0)); n != 0 {
		t.Errorf("the clock started it: %d", n)
	}
	if _, err := e.g.RunScheduleNow(ctx, alice, v.ID); !errors.Is(err, ErrNoSchedule) {
		t.Errorf("another person runs it: %v", err)
	}
	started, err := e.g.RunScheduleNow(ctx, bob, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := e.st.AccountPrincipal("bob")
	j, err := e.g.WaitJob(ctx, p, started.ID, 10*time.Second)
	if err != nil || j.State != store.JobDone || j.Schedule != v.ID || j.Actor != "bob" || j.Via != "console" || !strings.Contains(j.Results[0].Output, "by-hand") {
		t.Fatalf("its run: %+v %v", j, err)
	}
	v, err = e.g.Schedule(bob, v.ID)
	if err != nil || len(v.Runs) != 1 || v.Runs[0].Job != j.ID || !v.Next.IsZero() {
		t.Fatalf("its history: %+v %v", v, err)
	}
	if v.Last == nil || *v.Last != (JobOutcome{State: store.JobDone, Machines: 1, Failed: 1}) {
		t.Errorf("how its last run went: %+v", v.Last)
	}
	if err := e.g.DeleteSchedule(ctx, bob, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.Job(p, j.ID); err != nil {
		t.Errorf("its run is gone with it: %v", err)
	}
}

// savedJobEnv has alice, an owner, and her saved job slow, due every five minutes on box, whose command
// takes two seconds, or no time with something on its standard input.
func savedJobEnv(t *testing.T) (*env, Actor, ScheduleView) {
	t.Helper()
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	v, err := e.g.SaveSchedule(context.Background(), alice, store.JobSchedule{Name: "Slow", Command: "[ $(cat | wc -c) -gt 0 ] || sleep 2",
		Machines: []string{"box"}, Every: 5, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return e, alice, v
}

// started counts the jobs of the saved job there have been.
func started(e *env, saved string) int {
	n := 0
	e.st.JobsBack(time.Now().Add(-time.Hour), time.Time{}, func(j store.Job) bool {
		if j.Schedule == saved {
			n++
		}
		return true
	})
	return n
}

// runsEnd waits until no run of the saved job is left on the instances.
func runsEnd(t *testing.T, saved string, gates ...*Gate) {
	t.Helper()
	waitFor(t, "the runs to end", func() bool {
		return !slices.ContainsFunc(gates, func(g *Gate) bool { return g.liveRun(saved) != "" })
	})
}

// TestSavedJobOneRunAtATime: while a run of a saved job goes on, neither its schedule nor its maker starts
// another, whatever ran in between: here an alert's run on another machine.
func TestSavedJobOneRunAtATime(t *testing.T) {
	e, alice, v := savedJobEnv(t)
	ctx := context.Background()
	other, _ := e.st.Machine("box")
	other.Name = "box2"
	if err := e.st.PutMachine(other); err != nil {
		t.Fatal(err)
	}
	if n := e.g.runDue(ctx, v.Next); n != 1 {
		t.Fatalf("due: %d", n)
	}
	s, _ := e.st.JobSchedule(v.ID)
	first := s.Runs[0].Job
	j, _, err := e.g.RunAlertJob(ctx, alice, AlertJob{Job: v.ID, Machines: []string{"box2"}, Stdin: "{}", Trigger: store.JobTrigger{Alert: "g1", Rule: "r", Delivery: "d1"}})
	if err != nil {
		t.Fatal(err)
	}
	if j, ok := e.g.AlertJobEnd(ctx, j.ID, 5*time.Second); !ok || j.State != store.JobDone {
		t.Fatalf("the alert's run: %+v", j)
	}
	if n := e.g.runDue(ctx, s.Next); n != 0 {
		t.Errorf("due while the first run goes on: %d started", n)
	}
	if _, err := e.g.RunScheduleNow(ctx, alice, v.ID); !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "still going") {
		t.Errorf("by hand while it goes on: %v", err)
	}
	s, _ = e.st.JobSchedule(v.ID)
	for _, r := range s.Runs[:2] {
		if r.State != store.RunSkipped || r.Job != first {
			t.Errorf("on record: %+v, want %s skipped", r, first)
		}
	}
	if view, _ := e.g.Schedule(alice, v.ID); !view.Running {
		t.Error("it is not shown as running")
	}
	if n := started(e, v.ID); n != 2 {
		t.Errorf("%d runs", n)
	}
	p, _ := e.st.AccountPrincipal("alice")
	if _, err := e.g.WaitJob(ctx, p, first, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if view, _ := e.g.Schedule(alice, v.ID); view.Running {
		t.Error("it is still shown as running")
	}
}

// TestRunNowTwice: a saved job asked for several times at once runs once.
func TestRunNowTwice(t *testing.T) {
	e, alice, v := savedJobEnv(t)
	var wg sync.WaitGroup
	var ran atomic.Int32
	for range 8 {
		wg.Go(func() {
			if _, err := e.g.RunScheduleNow(context.Background(), alice, v.ID); err == nil {
				ran.Add(1)
			}
		})
	}
	wg.Wait()
	if n := started(e, v.ID); n != 1 || ran.Load() != 1 {
		t.Errorf("%d runs, %d answered as started", n, ran.Load())
	}
	e.g.jobs.interrupt()
	runsEnd(t, v.ID, e.g)
}

// TestMissedRuns: a run that Beacon was stopped for is not made up; one a restart or a change of the
// leader held up for a moment is not lost.
func TestMissedRuns(t *testing.T) {
	e, _, v := savedJobEnv(t)
	ctx := context.Background()
	for _, late := range []time.Duration{72 * time.Hour, 3 * time.Minute} {
		s, _ := e.st.JobSchedule(v.ID)
		at := s.Next.Add(late)
		if n := e.g.runDue(ctx, at); n != 0 {
			t.Errorf("%v late: %d started", late, n)
		}
		if s, _ = e.st.JobSchedule(v.ID); !s.Next.Equal(at.Add(5*time.Minute)) || len(s.Runs) != 0 {
			t.Errorf("%v late: next %v, %+v", late, s.Next, s.Runs)
		}
	}
	s, _ := e.st.JobSchedule(v.ID)
	if n := e.g.runDue(ctx, s.Next.Add(30*time.Second)); n != 1 {
		t.Errorf("30 seconds late: %d started", n)
	}
	e.g.jobs.interrupt()
	runsEnd(t, v.ID, e.g)
}

// TestSavedJobOnTwoInstances: a run is started by one instance, even if both take it for due; the one that
// does not lead starts nothing; the one that takes over starts the next run, though the run before never
// came to its end.
func TestSavedJobOnTwoInstances(t *testing.T) {
	e, alice, v := savedJobEnv(t)
	ctx := context.Background()
	g2, err := New(e.g.d)
	if err != nil {
		t.Fatal(err)
	}
	var leads atomic.Pointer[Gate] // nil: each still takes itself for the leader
	for _, g := range []*Gate{e.g, g2} {
		g.SetLeader(func() bool { l := leads.Load(); return l == nil || l == g })
	}
	var wg sync.WaitGroup
	for _, g := range []*Gate{e.g, g2, e.g, g2} {
		wg.Go(func() { g.runDue(ctx, v.Next) })
	}
	wg.Wait()
	if n := started(e, v.ID); n != 1 {
		t.Fatalf("both take it for due: %d runs", n)
	}

	first, next := e.g, g2 // either may have been the one that started it
	if g2.liveRun(v.ID) != "" {
		first, next = g2, e.g
	}
	leads.Store(first)
	s, _ := e.st.JobSchedule(v.ID)
	kept := len(s.Runs)
	if n := next.runDue(ctx, s.Next); n != 0 {
		t.Errorf("the standby: %d started", n)
	}
	if _, err := next.RunScheduleNow(ctx, alice, v.ID); !errors.Is(err, ErrStandby) {
		t.Errorf("by hand on the standby: %v", err)
	}
	if s, _ = e.st.JobSchedule(v.ID); len(s.Runs) != kept {
		t.Errorf("the standby's on record: %+v", s.Runs)
	}

	leads.Store(next)
	first.jobs.interrupt() // as an instance does that loses the lease (Serve)
	next.InterruptJobs()
	if n := next.runDue(ctx, s.Next); n != 1 {
		t.Errorf("the instance that took over: %d started", n)
	}
	next.jobs.interrupt()
	runsEnd(t, v.ID, first, next)
}
