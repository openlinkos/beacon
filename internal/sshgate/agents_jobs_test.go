package sshgate

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// second adds a second machine, other, which is box's sshd under another name.
func (e *env) second(t *testing.T) {
	t.Helper()
	m, _ := e.st.Machine("box")
	m.Name = "other"
	if err := e.st.PutMachine(m); err != nil {
		t.Fatal(err)
	}
}

// lastRun is the saved job's last run and, once it has ended, its job.
func (e *env) lastRun(t *testing.T, saved string) (store.ScheduleRun, store.Job) {
	t.Helper()
	s, ok := e.st.JobSchedule(saved)
	if !ok || len(s.Runs) == 0 {
		t.Fatalf("no run of %s: %+v", saved, s)
	}
	if s.Runs[0].Job == "" {
		return s.Runs[0], store.Job{}
	}
	j, ok := e.g.AlertJobEnd(context.Background(), s.Runs[0].Job, 10*time.Second)
	if !ok || j.State != store.JobDone {
		t.Fatalf("the run's job: %+v", j)
	}
	return s.Runs[0], j
}

// due runs the saved job as its schedule does.
func (e *env) due(t *testing.T, saved string) int {
	t.Helper()
	s, ok := e.st.JobSchedule(saved)
	if !ok || s.Next.IsZero() {
		t.Fatalf("not scheduled: %+v", s)
	}
	return e.g.runDue(context.Background(), s.Next)
}

// TestAgentsSaveJobs: an agent that runs jobs saves them, as a person does: each is the agent's, on record as
// its own, and runs as the agent. Its person sees them, switches them off and on and removes them, and neither
// changes what they run nor runs them; another person without machines:write does not see them. An agent that
// may not run jobs, or whose owner may not, saves none. Removed, the agent leaves them nobody's.
func TestAgentsSaveJobs(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := telnetPeople(t)
	ctx := context.Background()
	for _, name := range []string{"dave", "erin", "carol"} {
		e.person(t, name, "oncall")
	}
	dave, erin := Actor{Name: "dave", Via: "console", Key: "user:dave"}, Actor{Name: "erin", Via: "console", Key: "user:erin"}
	claude := e.agentOf(t, "claude", "dave", "oncall", store.AllAccess())
	reader := e.agentOf(t, "reader", "dave", "readonly", store.AllAccess())
	fallen := e.agentOf(t, "fallen", "carol", "oncall", store.AllAccess())
	e.role(t, "carol", "viewer")
	in := store.JobSchedule{Name: "Look", Command: "printf looked", Machines: []string{"box"}, Every: 5, Enabled: true, Creator: "user:alice", CreatorName: "alice"}

	for _, who := range []Actor{reader, fallen} {
		if _, err := e.g.SaveSchedule(ctx, who, in, 0); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s saves a job: %v", who.Name, err)
		}
	}
	v, err := e.g.SaveSchedule(ctx, claude, in, 0)
	if err != nil {
		t.Fatal(err)
	}
	if v.Creator != "agent:claude" || v.CreatorName != "dave / claude" {
		t.Errorf("whose it is: %+v", v.JobSchedule)
	}
	if a := e.st.AuditLog(1)[0]; a.Action != "job_schedule_add" || a.Actor != "dave / claude" {
		t.Errorf("the operation log: %+v", a)
	}
	if n := e.due(t, v.ID); n != 1 {
		t.Fatalf("started: %d", n)
	}
	if _, j := e.lastRun(t, v.ID); j.Principal != "agent:claude" || j.Actor != "dave / claude" || j.Via != "schedule" || !strings.Contains(j.Results[0].Output, "looked") {
		t.Errorf("its run: %+v", j)
	}
	if j, err := e.g.RunScheduleNow(ctx, claude, v.ID); err != nil {
		t.Errorf("the agent runs it by hand: %v", err)
	} else {
		e.g.AlertJobEnd(ctx, j.ID, testWait)
	}

	// its person oversees it, and does not run what it wrote with their own rights
	if l, _ := e.g.Schedules(dave); len(l) != 1 {
		t.Errorf("its person sees %d jobs", len(l))
	}
	if l, _ := e.g.Schedules(erin); len(l) != 0 {
		t.Errorf("another person sees %d jobs", len(l))
	}
	if _, err := e.g.RunScheduleNow(ctx, dave, v.ID); !errors.Is(err, ErrNoSchedule) {
		t.Errorf("its person runs it: %v", err)
	}
	if l, err := e.g.OwnJobs(dave); err != nil || len(l) != 0 {
		t.Errorf("among the jobs its person runs from an alert: %+v %v", l, err)
	}
	if l, err := e.g.OwnJobs(claude); err != nil || len(l) != 1 {
		t.Errorf("among its own: %+v %v", l, err)
	}
	s, _ := e.st.JobSchedule(v.ID)
	changed := s
	changed.Command = "printf changed"
	if _, err := e.g.SaveSchedule(ctx, dave, changed, 0); !errors.Is(err, ErrForbidden) {
		t.Errorf("its person changes what it runs: %v", err)
	}
	for _, on := range []bool{false, true} {
		s.Enabled = on
		if _, err := e.g.SaveSchedule(ctx, dave, s, 0); err != nil {
			t.Errorf("its person switches it (on: %v): %v", on, err)
		}
	}

	if err := e.st.DeleteAgent("claude"); err != nil {
		t.Fatal(err)
	}
	if s, ok := e.st.JobSchedule(v.ID); !ok || s.Enabled || s.Creator == "agent:claude" || s.CreatorName != "dave / claude" {
		t.Errorf("once the agent is removed: %+v", s)
	}
	again := e.agentOf(t, "claude", "erin", "oncall", store.AllAccess())
	if l, _ := e.g.Schedules(again); len(l) != 0 {
		t.Errorf("another agent of that name has its jobs: %+v", l)
	}
}

// TestAgentsJobsKeepToTheAgent: what an agent saved runs with the agent's rights as they are at each run,
// never its owner's wider ones: not on a machine it does not reach, whoever switched the job on, and not at
// all once its credentials are gone. Saved through an OAuth sign-in it keeps to that sign-in, for its
// schedule and for a healing rule, and ends with it.
func TestAgentsJobsKeepToTheAgent(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := telnetPeople(t)
	ctx := context.Background()
	e.second(t)
	boxed := e.agentOf(t, "boxed", "alice", "operator", store.NamedAccess("box"))
	job := store.JobSchedule{Name: "Both", Command: "true", Machines: []string{"box", "other"}, Every: 5, Enabled: true}

	if _, err := e.g.SaveSchedule(ctx, boxed, job, 0); err == nil {
		t.Error("a job on a machine it does not reach is saved and scheduled")
	}
	job.Enabled = false
	v, err := e.g.SaveSchedule(ctx, boxed, job, 0)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := e.st.JobSchedule(v.ID)
	s.Enabled = true
	if _, err := e.g.SaveSchedule(ctx, consoleAlice, s, 0); err != nil { // she reaches both
		t.Fatal(err)
	}
	ran := func(j store.Job) string {
		var out []string
		for _, r := range j.Results {
			out = append(out, r.Machine+" "+r.State)
		}
		return strings.Join(out, ", ")
	}
	e.due(t, v.ID)
	if _, j := e.lastRun(t, v.ID); ran(j) != "box ok, other refused" {
		t.Errorf("switched on by an owner who reaches both, it ran on %s", ran(j))
	}
	rule := Actor{Name: "alice / boxed", Via: "healing", Key: "agent:boxed"} // as a healing rule the agent saved starts it
	if _, _, err := e.g.RunAlertJob(ctx, rule, AlertJob{Job: v.ID, Machines: []string{"other"}, Trigger: store.JobTrigger{Alert: "g1", Rule: "r", Delivery: "d1"}}); err == nil {
		t.Error("an alert starts it on a machine the agent does not reach")
	}
	if name, err := e.g.CheckAlertJob(rule, v.ID, true); err != nil || name != "Both" {
		t.Errorf("the rule could run it on box: %q %v", name, err)
	}
	for _, tk := range e.st.AgentTokens("boxed") {
		if err := e.st.RevokeToken(tk.Name); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.due(t, v.ID); n != 0 {
		t.Errorf("without a credential left it started %d runs", n)
	}
	if run, _ := e.lastRun(t, v.ID); run.State != store.RunRefused {
		t.Errorf("without a credential left: %+v", run)
	}
	if _, err := e.g.CheckAlertJob(rule, v.ID, true); !errors.Is(err, ErrForbidden) {
		t.Errorf("without a credential left the rule says: %v", err)
	}

	// through an OAuth sign-in that names box, an agent that reaches both; the group holds both
	group, err := e.g.SaveMachineGroup(ctx, consoleAlice, store.MachineGroup{Name: "all"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"box", "other"} {
		if _, err := e.g.Update(ctx, consoleAlice, name, MachineUpdate{Groups: &[]string{group.ID}}); err != nil {
			t.Fatal(err)
		}
	}
	wide := e.agentOf(t, "wide", "alice", "operator", store.AllAccess())
	narrow := e.signedIn(t, "wide", "operator", store.NamedAccess("box"))
	held, err := e.g.SaveSchedule(ctx, narrow, store.JobSchedule{Name: "Held", Command: "true", Groups: []string{group.ID}, Every: 5, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(held); strings.Contains(string(b), "grant:") {
		t.Errorf("the API shows the sign-in: %s", b)
	}
	e.due(t, held.ID)
	if _, j := e.lastRun(t, held.ID); ran(j) != "box ok" {
		t.Errorf("held to a sign-in for box, its schedule ran it on %s", ran(j))
	}
	rule = Actor{Name: "alice / wide", Via: "healing", Key: "agent:wide"}
	if _, _, err := e.g.RunAlertJob(ctx, rule, AlertJob{Job: held.ID, Machines: []string{"other"}, Trigger: store.JobTrigger{Alert: "g2", Rule: "r", Delivery: "d2"}}); err == nil {
		t.Error("a rule of the agent starts it on a machine the sign-in does not reach")
	}
	second := e.signedIn(t, "wide", "operator", store.AllAccess())
	if _, _, err := e.g.RunAlertJob(ctx, second, AlertJob{Job: held.ID}); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "another sign-in") {
		t.Errorf("another sign-in runs it: %v", err)
	}
	s, _ = e.st.JobSchedule(held.ID)
	s.Enabled = false
	if v, err := e.g.SaveSchedule(ctx, consoleAlice, s, 0); err != nil || v.Enabled {
		t.Fatal(err)
	}
	s, _ = e.st.JobSchedule(held.ID)
	s.Enabled = true
	if _, err := e.g.SaveSchedule(ctx, consoleAlice, s, 0); err != nil { // no change of whose rights it has
		t.Fatal(err)
	}
	if err := e.st.RevokeGrant(strings.TrimPrefix(narrow.Cred, "grant:")); err != nil {
		t.Fatal(err)
	}
	if n := e.due(t, held.ID); n != 0 {
		t.Errorf("once the sign-in ended it started %d runs", n)
	}
	if _, _, err := e.g.RunAlertJob(ctx, rule, AlertJob{Job: held.ID}); !errors.Is(err, ErrForbidden) {
		t.Errorf("once the sign-in ended a rule starts it: %v", err)
	}
	s, _ = e.st.JobSchedule(held.ID)
	s.Command = "printf again"
	if _, err := e.g.SaveSchedule(ctx, wide, s, 0); err != nil { // the agent's own token takes it over
		t.Fatal(err)
	}
	e.due(t, held.ID)
	if _, j := e.lastRun(t, held.ID); ran(j) != "box ok, other ok" {
		t.Errorf("saved again with the agent's token it ran on %s", ran(j))
	}
}

// TestNobodySwitchesOnWiderRights: a saved job runs with its maker's rights, so whoever oversees it, a person
// or an agent, switches it off, changes nothing of what it runs, and does not switch it on again unless they
// are an owner, or the person whose agent made it. An agent does neither with its person's.
func TestNobodySwitchesOnWiderRights(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := telnetPeople(t)
	ctx := context.Background()
	e.person(t, "carol", "operator")
	carol := Actor{Name: "carol", Via: "console", Key: "user:carol"}
	root := e.agentOf(t, "root", "alice", store.PresetOwner, store.AllAccess())
	helper := e.agentOf(t, "helper", "bob", "operator", store.AllAccess())
	narrow := e.signedIn(t, "root", store.PresetOwner, store.AllAccess())
	made := func(maker Actor) store.JobSchedule {
		t.Helper()
		v, err := e.g.SaveSchedule(ctx, maker, store.JobSchedule{Name: "Of " + maker.Key, Command: "true", Machines: []string{"box"}, Every: 60, Enabled: true}, 0)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := e.st.JobSchedule(v.ID)
		return s
	}
	turn := func(who Actor, id string, on bool) error {
		s, _ := e.st.JobSchedule(id)
		s.Enabled = on
		_, err := e.g.SaveSchedule(ctx, who, s, 0)
		return err
	}
	for _, c := range []struct {
		maker       Actor
		may, mayNot []Actor
	}{
		{consoleAlice, nil, []Actor{consoleBob, root, narrow, helper}},
		{consoleBob, []Actor{consoleAlice}, []Actor{carol, helper, root}},
		{helper, []Actor{consoleBob, consoleAlice}, []Actor{carol, root}},
		{root, []Actor{consoleAlice}, []Actor{consoleBob, helper}},
	} {
		s := made(c.maker)
		for _, who := range append(c.mayNot, c.may...) {
			for what, change := range map[string]func(*store.JobSchedule){
				"command": func(j *store.JobSchedule) { j.Command = "id" },
				"account": func(j *store.JobSchedule) { j.Account = "root" },
				"times":   func(j *store.JobSchedule) { j.Every = 5 },
			} {
				changed := s
				change(&changed)
				if _, err := e.g.SaveSchedule(ctx, who, changed, 0); !errors.Is(err, ErrForbidden) {
					t.Errorf("%s changes the %s of a job of %s: %v", who.Name, what, c.maker.Name, err)
				}
			}
			if err := turn(who, s.ID, false); err != nil {
				t.Errorf("%s switches off a job of %s: %v", who.Name, c.maker.Name, err)
			}
		}
		for _, who := range c.mayNot {
			if err := turn(who, s.ID, true); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "only "+c.maker.Name) {
				t.Errorf("%s switches on a job of %s: %v", who.Name, c.maker.Name, err)
			}
		}
		if now, _ := e.st.JobSchedule(s.ID); now.Enabled || now.Command != "true" || now.Creator != c.maker.Key || !now.Next.IsZero() {
			t.Errorf("the job of %s after all that: %+v", c.maker.Name, now)
		}
		for _, who := range append(c.may, c.maker) {
			if err := turn(who, s.ID, true); err != nil {
				t.Errorf("%s switches on a job of %s: %v", who.Name, c.maker.Name, err)
			}
			if err := turn(who, s.ID, false); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestAgentsStopJobs: an agent with machines:write stops a job it may see, whoever started it; one without
// it, or whose owner lost it, does not.
func TestAgentsStopJobs(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := telnetPeople(t)
	ctx := context.Background()
	e.person(t, "carol", "operator")
	operator := e.agentOf(t, "helper", "alice", "operator", store.AllAccess())
	oncall := e.agentOf(t, "worker", "alice", "oncall", store.AllAccess())
	fallen := e.agentOf(t, "fallen", "carol", "operator", store.AllAccess())
	e.role(t, "carol", "viewer")
	j, err := e.g.StartJob(ctx, consoleBob, JobInput{Command: "sleep 30", Machines: []string{"box"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []Actor{oncall, fallen} {
		if _, err := e.g.StopJob(ctx, who, j.ID); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s stops it: %v", who.Name, err)
		}
	}
	stopped, err := e.g.StopJob(ctx, operator, j.ID)
	if err != nil || stopped.State != store.JobStopped || stopped.StoppedBy != operator.Name {
		t.Errorf("stopped: %+v %v", stopped, err)
	}
}
