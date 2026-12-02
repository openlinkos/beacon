package sshgate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestScheduledJobs: a person schedules a command on machines they may run it on; each run is a job of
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
