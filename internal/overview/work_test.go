package overview

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// job puts a run of a job on record, created ago: machines says how each went, as "web ok, db failed".
func (e *env) job(t *testing.T, principal, actor, machines string, ago time.Duration) store.Job {
	t.Helper()
	e.n++
	at := e.ago(ago)
	j := store.Job{ID: fmt.Sprintf("%s-%06x", at.Format("20060102-150405"), e.n), Command: "cat /etc/hidden-command", Actor: actor, Principal: principal, Via: "api",
		State: store.JobDone, Created: at, Ended: at.Add(time.Minute)}
	for m := range strings.SplitSeq(machines, ", ") {
		name, state, _ := strings.Cut(m, " ")
		j.Results = append(j.Results, store.JobResult{Machine: name, State: state, Output: "hidden-command's output"})
		if state == store.JobRunning {
			j.State, j.Ended = store.JobRunning, time.Time{}
		}
	}
	ok(t, e.Store.PutJob(j))
	return j
}

// saved puts a saved job of creator's on record, whose runs are those given, the oldest first.
func (e *env) saved(t *testing.T, creator, name string, runs ...store.ScheduleRun) {
	t.Helper()
	_, s, err := e.Store.SaveJobSchedule(store.JobSchedule{Name: name, Command: "true", Machines: []string{"web"}, Creator: "user:" + creator, CreatorName: creator}, 0, creator, "test", nil)
	ok(t, err)
	for _, r := range runs {
		_, err := e.Store.RecordScheduleRun(s.ID, r)
		ok(t, err)
	}
}

func ran(j store.Job) store.ScheduleRun {
	return store.ScheduleRun{At: j.Created, Job: j.ID, State: store.RunStarted}
}

// The file transfers and the runs of jobs are counted for each reader as their own lists have them, with
// the agents' part of each number's course.
func TestTransfersAndJobs(t *testing.T) {
	e := newEnv(t)
	for _, x := range []struct {
		who, machine string
		ago          time.Duration
	}{{"alice", "web", time.Hour}, {"bob / codex", "web", 2 * time.Hour}, {"bob / codex", "web", 2 * time.Hour}, {"alice", "db", 3 * time.Hour}, {"bob", "web", 30 * time.Hour}} {
		ok(t, e.Store.RecordTransfer(store.TransferRecord{Time: e.ago(x.ago), Session: "20261101-000000-abcdef-1", Actor: x.who, Machine: x.machine, Operation: store.TransferUpload, Path: "/etc/hidden-command", Result: store.TransferOK}))
	}
	e.job(t, "user:alice", "alice", "web ok, db ok", time.Hour)
	e.job(t, "agent:codex", "bob / codex", "web failed, web ok", 2*time.Hour)
	e.job(t, "user:alice", "alice", "db timed_out", 3*time.Hour)
	e.job(t, "user:alice", "alice", "web stopped", 4*time.Hour)
	e.job(t, "user:alice", "alice", "web refused", 26*time.Hour) // before the range: not among those that failed in it
	_, _, err := e.Store.CreateToken("on-db", []string{"sessions:read"}, time.Hour, "test")
	ok(t, err)
	e.rule(t, "a token on db", store.Subject{Kind: store.SubjectToken, Name: "on-db"}, "db")

	for _, c := range []struct {
		name                                   string
		who                                    store.Principal
		transfers, before, agents              float64
		jobs, jobsBefore, jobsAgents, jobsFail int
	}{
		{"an owner", e.person(t, "alice"), 4, 1, 2, 4, 1, 1, 2},
		{"a member with web", e.person(t, "bob"), 3, 1, 2, 3, 1, 1, 1},
		{"a token with db", e.principal(t, "on-db"), 1, -1, 0, 2, -1, 0, 1},
		{"a viewer without machines", e.person(t, "vera"), 0, -1, 0, 0, -1, 0, 0},
	} {
		o := e.get(t, c.who, 1)
		then := func(what string, got *float64, want float64) {
			t.Helper()
			if want < 0 { // nothing to compare with, and not told that others have
				if got != nil {
					t.Errorf("%s: %s before the range: %v", c.name, what, *got)
				}
				return
			}
			is(t, c.name+": "+what+" before the range", got, want)
		}
		moved, jobs := o.Figures.Transfers, o.Figures.Jobs
		is(t, c.name+": transfers", moved.Value, c.transfers)
		is(t, c.name+": transfers, the course", new(total(moved.Series)), c.transfers)
		is(t, c.name+": transfers by agents", new(total(moved.Agents)), c.agents)
		then("transfers", moved.Previous, c.before)
		is(t, c.name+": jobs", jobs.Value, float64(c.jobs))
		is(t, c.name+": jobs, the course", new(total(jobs.Series)), float64(c.jobs))
		is(t, c.name+": jobs by agents", new(total(jobs.Agents)), float64(c.jobsAgents))
		then("jobs", jobs.Previous, float64(c.jobsBefore))
		if jobs.Failed == nil || *jobs.Failed != c.jobsFail {
			t.Errorf("%s: jobs that failed: %v, want %d", c.name, jobs.Failed, c.jobsFail)
		}
		if len(moved.Agents) != len(moved.Series) || len(jobs.Agents) != len(jobs.Series) {
			t.Errorf("%s: the agents' part has another length", c.name)
		}

		// as their own lists count them
		_, n, err := e.gate.TransferRecords(c.who, store.RecordFilter{From: o.From, To: o.To})
		ok(t, err)
		list, err := e.gate.Jobs(c.who, sshgate.JobFilter{Limit: 500})
		ok(t, err)
		list = slices.DeleteFunc(list, func(j store.Job) bool { return j.Created.Before(o.From) })
		if n != int(*moved.Value) || len(list) != int(*jobs.Value) {
			t.Errorf("%s: the lists have %d transfers and %d jobs; the overview %v and %v", c.name, n, len(list), *moved.Value, *jobs.Value)
		}
		if _, _, body := keys(t, o); strings.Contains(body, "hidden-command") {
			t.Errorf("%s: a path, a command or its output is in the answer", c.name)
		}
	}
}

// An agent's part is told on what is done by people and agents, and nowhere else.
func TestAgentsPart(t *testing.T) {
	e := newEnv(t)
	start := e.ago(90 * time.Minute)
	m, _ := e.Store.Machine("web")
	for i, r := range []store.SessionRecord{{Agent: "bob / codex", Principal: "agent:codex"}, {Agent: "deploy", Principal: "token:deploy"}} {
		r.ID, r.Machine, r.MachineRegistration, r.Kind = fmt.Sprintf("%s-%06x-1", start.Format("20060102-150405"), 0xabc000+i), "web", m.Registration(), "shell"
		r.Started, r.Ended = start, start.Add(time.Minute)
		ok(t, e.Store.PutSession(r))
	}
	f := e.get(t, e.person(t, "alice"), 1).Figures
	is(t, "sessions", f.Sessions.Value, 5)
	is(t, "sessions by agents", new(total(f.Sessions.Agents)), 1)
	is(t, "commands", f.Commands.Value, 6)
	is(t, "commands by agents", new(total(f.Commands.Agents)), 1)
	for name, x := range map[string]*Figure{"uptime": f.Uptime, "outages": f.Outages, "response_ms": f.ResponseMS, "sign_in_failures": f.SignInFailures} {
		if x.Agents != nil || x.Failed != nil {
			t.Errorf("%s has an agents' part, or a number that failed", name)
		}
	}
	for i, n := range f.Commands.Agents {
		if *n > *f.Commands.Series[i] {
			t.Errorf("slot %d: %v by agents of %v", i, *n, *f.Commands.Series[i])
		}
	}
}

// A saved job whose latest finished run failed needs handling, for whoever lists the saved job and may
// open the run.
func TestFailedJobs(t *testing.T) {
	e := newEnv(t)
	ok(t, func() error {
		_, _, err := e.Store.SetMachineConnectivity("web", e.registration("web"), "deploy", "unreachable", e.ago(time.Minute))
		return err
	}())
	backup := e.job(t, "user:alice", "alice", "web ok, db failed", 3*time.Hour)
	e.saved(t, "alice", "Nightly backup", ran(e.job(t, "user:alice", "alice", "web ok", 5*time.Hour)), ran(backup),
		ran(e.job(t, "user:alice", "alice", "web running", time.Minute)), store.ScheduleRun{At: e.now, State: store.RunRefused, Error: "no access"})
	rotate := e.job(t, "user:bob", "bob", "web refused", 2*time.Hour)
	e.saved(t, "bob", "Rotate logs", ran(rotate))
	e.saved(t, "bob", "Mended", ran(e.job(t, "user:bob", "bob", "web failed", 4*time.Hour)), ran(e.job(t, "user:bob", "bob", "web ok", 90*time.Minute)))
	e.saved(t, "bob", "Stopped", ran(e.job(t, "user:bob", "bob", "web stopped", time.Hour)))
	e.saved(t, "bob", "No longer kept", store.ScheduleRun{At: e.ago(time.Hour), Job: "20200101-000000-abcdef", State: store.RunStarted})
	e.saved(t, "bob", "Never ran")

	for name, want := range map[string]string{
		"alice": "machine web, job " + backup.ID + " Nightly backup, job " + rotate.ID + " Rotate logs", // she manages machines: everyone's
		"bob":   "machine web, job " + rotate.ID + " Rotate logs",
		"vera":  "",
	} {
		var got []string
		for _, a := range e.get(t, e.person(t, name), 1).Attention {
			switch a.Kind {
			case KindMachine:
				got = append(got, "machine "+a.ID)
			case KindJob:
				got = append(got, "job "+a.ID+" "+a.Name)
				if j, _ := e.Store.Job(a.ID); !a.At.Equal(j.Ended) {
					t.Errorf("%s: %s at %v, want when it ended, %v", name, a.Name, a.At, j.Ended)
				}
			default:
				if len(got) > 0 && a.now && a.Kind == KindLocation {
					t.Errorf("%s: a location after machines and jobs", name)
				}
				got = append(got, "")
			}
		}
		got = slices.DeleteFunc(got, func(s string) bool { return s == "" })
		if strings.Join(got, ", ") != want {
			t.Errorf("%s: %q, want %q", name, strings.Join(got, ", "), want)
		}
	}
	// a token with the scope lists no saved jobs, so it hears of none
	if slices.ContainsFunc(e.get(t, e.token(t, "sessions:read"), 1).Attention, func(a Attention) bool { return a.Kind == KindJob }) {
		t.Error("a token hears of people's saved jobs")
	}
}

// A saved job with a schedule whose latest run was refused needs handling: one row, to the saved job,
// however often it was refused, in place of a run that failed before. One switched off, one run by hand and
// one that has started since say nothing; a run passed over because the one before still went on does not
// count.
func TestRefusedJobs(t *testing.T) {
	e := newEnv(t)
	refused := func(ago time.Duration) store.ScheduleRun {
		return store.ScheduleRun{At: e.ago(ago), State: store.RunRefused, Error: "no access"}
	}
	ids := map[string]string{}
	add := func(name string, change func(*store.JobSchedule), runs ...store.ScheduleRun) {
		t.Helper()
		j := store.JobSchedule{Name: name, Command: "true", Machines: []string{"web"}, Every: 60, Enabled: true, Creator: "user:bob", CreatorName: "bob"}
		if change != nil {
			change(&j)
		}
		_, j, err := e.Store.SaveJobSchedule(j, 0, "bob", "test", nil)
		ok(t, err)
		for _, r := range runs {
			_, err := e.Store.RecordScheduleRun(j.ID, r)
			ok(t, err)
		}
		ids[j.ID] = name
	}
	add("Refused", nil, refused(3*time.Hour), refused(2*time.Hour), refused(time.Hour))
	add("Failed, then refused", nil, ran(e.job(t, "user:bob", "bob", "web failed", 5*time.Hour)), refused(30*time.Minute),
		store.ScheduleRun{At: e.ago(time.Minute), State: store.RunSkipped})
	add("Started since", nil, refused(2*time.Hour), ran(e.job(t, "user:bob", "bob", "web ok", time.Hour)))
	add("Running since", nil, refused(2*time.Hour), ran(e.job(t, "user:bob", "bob", "web running", time.Minute)))
	add("Switched off", func(j *store.JobSchedule) { j.Enabled = false }, refused(time.Hour))
	add("By hand", func(j *store.JobSchedule) { j.Every = 0 }, refused(time.Hour))
	for name, want := range map[string][]string{"bob": {"Refused 1h0m0s", "Failed, then refused 30m0s"}, "alice": {"Refused 1h0m0s", "Failed, then refused 30m0s"}, "vera": nil} {
		var got []string
		for _, a := range e.get(t, e.person(t, name), 1).Attention {
			if a.Kind == KindJob {
				if ids[a.ID] != a.Name || a.Status != JobRefused {
					t.Errorf("%s: %+v is not the saved job's", name, a)
				}
				got = append(got, a.Name+" "+e.now.Sub(a.At).Round(time.Minute).String())
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func (e *env) principal(t *testing.T, token string) store.Principal {
	t.Helper()
	p, found := e.Store.PrincipalWith("token:"+token, "token:"+token)
	if !found {
		t.Fatalf("no token %s", token)
	}
	return p
}
