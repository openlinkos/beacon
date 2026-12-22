package sshgate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestAlertJobs: a saved job runs for an alert with the alert on its standard input and nowhere in its
// command; again on a machine only once the run before has ended, and for a rule three times within an hour;
// a person runs their own, an agent its owner's with its own access; and it is refused, with nothing
// run, once the job is gone, its owner may no longer run it or access is paused.
func TestAlertJobs(t *testing.T) {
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
	alice := Actor{Name: "alice", Via: "healing", Key: "user:alice"}
	bob := Actor{Name: "bob", Via: "console", Key: "user:bob"}
	p, _ := e.st.AccountPrincipal("alice")
	v, err := e.g.SaveSchedule(ctx, Actor{Name: "alice", Via: "console", Key: "user:alice"}, store.JobSchedule{Name: "Look", Command: "cat; sleep 1", Machines: []string{"box"}, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if name, err := e.g.CheckAlertJob(alice, v.ID, true); err != nil || name != "Look" {
		t.Errorf("it could run: %q %v", name, err)
	}
	alert := `{"alert":{"title":"$(touch /tmp/x) ` + "`id`" + `"}}`
	in := AlertJob{Job: v.ID, Stdin: alert, Trigger: store.JobTrigger{Alert: "g1", Episode: "e1", Rule: "look", Delivery: "d1"}}
	start := func(want string) {
		t.Helper()
		in.Trigger.Delivery = want
		j, left, err := e.g.RunAlertJob(ctx, alice, in)
		if err != nil || len(left) != 0 || j.ID == "" {
			t.Fatalf("starting: %+v %v %v", j, left, err)
		}
		if found, ok := e.g.AlertJobOf(want, time.Now().Add(-time.Hour)); !ok || found.ID != j.ID || found.State != store.JobRunning {
			t.Errorf("found by its delivery while it runs: %+v", found)
		}
		if again, left, err := e.g.RunAlertJob(ctx, alice, in); err != nil || len(left) != 0 || again.ID != j.ID {
			t.Errorf("asked for again: %+v %v %v", again, left, err)
		}
		other := in
		other.Trigger.Delivery = want + "+"
		if _, left, err := e.g.RunAlertJob(ctx, alice, other); err != nil || len(left) != 1 || left[0].Machine != "box" || !errors.Is(left[0].Err, ErrJobGoesOn) {
			t.Errorf("while it runs: %v %v", left, err)
		}
		end, ok := e.g.AlertJobEnd(ctx, j.ID, 10*time.Second)
		if !ok || end.State != store.JobDone || end.Results[0].State != "ok" || end.Results[0].Output != alert || strings.Contains(end.Command, "touch") {
			t.Fatalf("the run: %+v", end)
		}
		if end.Schedule != v.ID || end.Trigger == nil || end.Trigger.Rule != "look" || end.Trigger.Alert != "g1" || end.Actor != "alice" || end.Via != "healing" {
			t.Errorf("what it says of itself: %+v %+v", end, end.Trigger)
		}
	}
	start("d1")
	start("d2")
	start("d3")
	in.Trigger.Delivery = "d4"
	if j, left, err := e.g.RunAlertJob(ctx, alice, in); err != nil || j.ID != "" || len(left) != 1 || !errors.Is(left[0].Err, ErrJobLimit) {
		t.Errorf("a fourth time within the hour: %v %v", left, err)
	}
	if l, _ := e.g.Jobs(p, JobFilter{Rule: "look", Alert: "g1"}); len(l) != 3 {
		t.Errorf("the rule's runs: %d", len(l))
	}
	if s, _ := e.st.JobSchedule(v.ID); len(s.Runs) != 3 {
		t.Errorf("the saved job's runs: %d", len(s.Runs))
	}

	// by hand there is no such limit; only the owner's, and an agent's own access
	byHand := AlertJob{Job: "Look", Trigger: store.JobTrigger{Alert: "g1", Delivery: "h1"}}
	if _, _, err := e.g.RunAlertJob(ctx, bob, byHand); !errors.Is(err, ErrNoSchedule) {
		t.Errorf("another person's job: %v", err)
	}
	other, _ := e.st.Machine("box")
	other.Name = "other"
	if err := e.st.PutMachine(other); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "claude", Owner: "alice", Preset: "operator",
		MachineAccess: store.MachineAccess{Access: store.AccessNamed, Machines: []string{"other"}}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.CreateAgentToken("claude", time.Hour, "alice"); err != nil {
		t.Fatal(err)
	}
	agent := Actor{Name: "alice / claude", Via: "mcp", Key: "agent:claude"}
	if jobs, err := e.g.OwnJobs(agent); err != nil || len(jobs) != 1 {
		t.Errorf("an agent's jobs are its owner's: %d %v", len(jobs), err)
	}
	if _, _, err := e.g.RunAlertJob(ctx, agent, byHand); !errors.Is(err, ErrDenied) && !errors.Is(err, ErrForbidden) {
		t.Errorf("an agent that may not use the job's machine: %v", err)
	}
	j, _, err := e.g.RunAlertJob(ctx, alice, byHand)
	if err != nil {
		t.Fatalf("by hand: %v", err)
	}
	e.g.AlertJobEnd(ctx, j.ID, 10*time.Second)

	// what stops a rule, before the next alert finds out
	jobs := func() int { l, _ := e.g.Jobs(p, JobFilter{}); return len(l) }
	before := jobs()
	stopped := func(why string, want error) {
		t.Helper()
		if _, err := e.g.CheckAlertJob(alice, v.ID, true); !errors.Is(err, want) {
			t.Errorf("%s: the rule says %v", why, err)
		}
		in.Trigger.Rule = "other"
		if j, _, err := e.g.RunAlertJob(ctx, alice, in); !errors.Is(err, want) || j.ID != "" {
			t.Errorf("%s: a run says %v", why, err)
		}
	}
	if err := e.g.SetPaused(ctx, alice, true); err != nil {
		t.Fatal(err)
	}
	stopped("access paused", ErrPaused)
	if err := e.g.SetPaused(ctx, alice, false); err != nil {
		t.Fatal(err)
	}
	if err := e.st.DeleteMachine("box"); err != nil {
		t.Fatal(err)
	}
	stopped("the machine gone", ErrNoMachine)
	if err := e.g.DeleteSchedule(ctx, Actor{Name: "alice", Via: "console", Key: "user:alice"}, v.ID); err != nil {
		t.Fatal(err)
	}
	stopped("the job gone", ErrNoSchedule)
	if n := jobs(); n != before {
		t.Errorf("a refused run left a job: %d, had %d", n, before)
	}
}
