package sshgate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

// Jobs: one command on several machines at once, each machine's run a recorded session of its own.
// People start them from the console as batches; agents start them with run_command on several
// machines, or with background, and follow them with get_job. A job runs on the instance that holds
// the channel; one running when Beacon stops is marked interrupted when it starts again. On a Telnet
// device the command is typed at its prompt (telnet_run.go), which reports no exit status: a run that got
// its prompt back is done, rather than ok or failed.

// MaxJobMachines is how many machines one job runs on at most.
const MaxJobMachines = 100

// jobParallel is how many machines of a job run at once.
const jobParallel = 10

// JobInput starts a job: the command, the machines it runs on (named, and every machine in the groups
// that the caller reaches), the account, and how long each machine's run may take (seconds).
type JobInput struct {
	Command    string   `json:"command"`
	Machines   []string `json:"machines,omitempty"`
	Groups     []string `json:"groups,omitempty"`
	Account    string   `json:"account,omitempty"`
	Cwd        string   `json:"cwd,omitempty"`
	Timeout    int      `json:"timeout,omitempty"`
	Background bool     `json:"-"`
	// Secrets are the vault's, for the command on each machine (RunInput.Secrets), which Vault gives.
	Secrets []SecretRef  `json:"secrets,omitempty"`
	Vault   SecretSource `json:"-"`

	schedule string            // the saved job (store.JobSchedule) whose run this is
	trigger  *store.JobTrigger // the alert it runs for (alertjobs.go)
	stdin    string            // each command's standard input; a Telnet device has none
	files    bool              // a file sent (sendfile.go): a Telnet device in a group, which has no files, is passed by
}

// JobRan is the state of a Telnet device in a job whose command ran to its end (store.JobRan).
const JobRan = store.JobRan

// ErrNoJob is a job that does not exist, or that the caller may not see.
var ErrNoJob = errors.New("no such job")

type runningJob struct {
	mu      sync.Mutex
	job     store.Job
	cancel  context.CancelFunc
	stopped string // cut short, and how: store.JobStopped by someone, store.JobInterrupted as Beacon stops
	done    chan struct{}
}

type jobSet struct {
	mu sync.Mutex
	by map[string]*runningJob
}

func (s *jobSet) get(id string) *runningJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.by[id]
}

// jobMachines lists the machines a job runs on: those named, then those in the groups (and the groups
// under them) that p reaches, without repeats.
func (g *Gate) jobMachines(p store.Principal, in JobInput) ([]string, error) {
	out := slices.Clone(in.Machines)
	if len(in.Groups) > 0 {
		desc := store.GroupDescendants(g.d.Store.MachineGroups())
		for _, id := range in.Groups {
			ids, ok := desc[id]
			if !ok {
				return nil, fmt.Errorf("%w: no machine group %q", ErrBadInput, id)
			}
			for _, m := range g.d.Store.Machines() { // a Telnet device in a group takes no file; one named is refused
				if slices.ContainsFunc(m.Groups, func(gid string) bool { return slices.Contains(ids, gid) }) && p.Reaches(m.Name) && (!in.files || !m.Telnet()) {
					out = append(out, m.Name)
				}
			}
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	switch {
	case len(out) == 0:
		return nil, fmt.Errorf("%w: name the machines, or groups with machines you reach", ErrBadInput)
	case len(out) > MaxJobMachines:
		return nil, fmt.Errorf("%w: a job runs on at most %d machines", ErrBadInput, MaxJobMachines)
	}
	return out, nil
}

// StartJob starts a job and returns it as it starts. Each machine's run is checked, run and recorded as
// run_command's is: one the caller may not run on is refused, with the reason, and the others go on.
func (g *Gate) StartJob(ctx context.Context, who Actor, in JobInput) (store.Job, error) {
	if g == nil {
		return store.Job{}, ErrDisabled
	}
	if err := g.requireLeader(); err != nil {
		return store.Job{}, err
	}
	if strings.TrimSpace(in.Command) == "" {
		return store.Job{}, fmt.Errorf("%w: command is empty", ErrBadInput)
	}
	p, ok := g.principal(who)
	if !ok || !p.Has("machines:ssh") {
		return store.Job{}, fmt.Errorf("%w: jobs require the machines:ssh scope%s", ErrForbidden, p.RequestHint())
	}
	machines, err := g.jobMachines(p, in)
	if err != nil {
		return store.Job{}, err
	}
	if len(in.Secrets) > 0 {
		if _, err := (RunInput{Stdin: in.stdin, Secrets: in.Secrets, Vault: in.Vault}).commandSecrets(""); err != nil {
			return store.Job{}, err
		}
		in.Vault = checkedSource{in.Vault}
	}
	if in.Timeout <= 0 {
		in.Timeout = int(defaultTimeout / time.Second)
	}
	in.Timeout = min(in.Timeout, int(maxTimeout/time.Second))
	now := g.now().UTC()
	j := store.Job{ID: newID(now), Command: in.Command, Cwd: in.Cwd, Timeout: in.Timeout, Actor: who.Name, Principal: who.Key, Via: who.Via,
		Background: in.Background, State: store.JobRunning, Created: now, Schedule: in.schedule, Trigger: in.trigger}
	for _, m := range machines {
		j.Results = append(j.Results, store.JobResult{Machine: m, State: "pending"})
	}
	if err := g.d.Store.PutJob(j); err != nil {
		return store.Job{}, ErrEvidenceUnavailable
	}
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "job_start", Target: j.ID,
		Detail: fmt.Sprintf("%d machines: %s", len(machines), short(in.Command, 200)), Run: who.Run, Reason: who.Reason})
	jctx, cancel := context.WithCancel(context.Background())
	rj := &runningJob{job: j, cancel: cancel, done: make(chan struct{})}
	g.jobs.mu.Lock()
	g.jobs.by[j.ID] = rj
	g.jobs.mu.Unlock()
	filed := g.working()
	go func() {
		defer filed()
		g.runJob(jctx, who, in, rj)
	}()
	return g.jobView(rj), nil
}

// runJob runs a job's machines, jobParallel at a time, and files it as each ends.
func (g *Gate) runJob(ctx context.Context, who Actor, in JobInput, rj *runningJob) {
	defer close(rj.done)
	sem := make(chan struct{}, jobParallel)
	var wg sync.WaitGroup
	for i := range rj.job.Results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
			}
			defer func() {
				select {
				case <-sem:
				default:
				}
			}()
			g.runJobMachine(ctx, who, in, rj, i)
		}(i)
	}
	wg.Wait()
	rj.mu.Lock()
	rj.job.State, rj.job.Ended = store.JobDone, g.now().UTC()
	if rj.stopped != "" {
		rj.job.State = rj.stopped
	}
	j := rj.job
	j.Results = slices.Clone(rj.job.Results)
	rj.mu.Unlock()
	if err := g.d.Store.PutJob(j); err != nil {
		g.d.Log.Error("job was not filed", "job", j.ID, "err", err)
	}
	g.jobs.mu.Lock()
	delete(g.jobs.by, j.ID)
	g.jobs.mu.Unlock()
	ok, ran, failed := 0, 0, 0
	for _, r := range j.Results {
		switch r.State {
		case "ok":
			ok++
		case JobRan:
			ran++
		default:
			failed++
		}
	}
	text := i18n.T(g.lang(), "job %s: %d succeeded, %d did not: %s", j.ID, ok, failed, short(j.Command, 120))
	if ran > 0 {
		text = i18n.T(g.lang(), "job %s: %d succeeded, %d ran on Telnet devices, which report no exit status, %d did not: %s", j.ID, ok, ran, failed, short(j.Command, 120))
	}
	g.echo.queue(who.Name, fmt.Sprintf("%d machines", len(j.Results)), text)
}

// runJobMachine runs the job's command on its i-th machine.
func (g *Gate) runJobMachine(ctx context.Context, who Actor, in JobInput, rj *runningJob, i int) {
	update := func(f func(r *store.JobResult)) {
		rj.mu.Lock()
		f(&rj.job.Results[i])
		rj.mu.Unlock()
	}
	machine := rj.job.Results[i].Machine
	if ctx.Err() != nil {
		update(func(r *store.JobResult) { r.State = cmp.Or(rj.stopped, store.JobStopped) })
		return
	}
	update(func(r *store.JobResult) { r.State, r.Started = "running", g.now().UTC() })
	var out strings.Builder
	var masks *mask.Masker
	cut := false
	tap := func(p []byte, _ bool) {
		rj.mu.Lock()
		defer rj.mu.Unlock()
		r := &rj.job.Results[i]
		out.Write(p)
		if out.Len() > store.MaxJobOutput { // keep the latest output: the transcript keeps it all
			keep := out.String()[out.Len()-store.MaxJobOutput:]
			out.Reset()
			out.WriteString(keep)
			cut = true
		}
		r.Output, r.Truncated = masks.String(clean(out.String())), cut
	}
	stdin := in.stdin
	if m, ok := g.d.Store.Machine(machine); ok && m.Telnet() {
		stdin = ""
	}
	t, timedOut, err := g.runCommand(ctx, who, machine, RunInput{Command: in.Command, Cwd: in.Cwd, Stdin: stdin, Timeout: in.Timeout, Account: in.Account, Secrets: in.Secrets, Vault: in.Vault},
		run{job: rj.job.ID, tap: tap, masked: func(m *mask.Masker) { masks = m }, started: func(id string) { update(func(r *store.JobResult) { r.Session = id }) }})
	rj.mu.Lock()
	stopped := rj.stopped
	rj.mu.Unlock()
	update(func(r *store.JobResult) {
		r.Ended = g.now().UTC()
		if t.ID != "" {
			r.Session, r.Account, r.Exit = t.ID, t.Account, t.Exit
			r.Ms = t.Ended.Sub(t.Started).Milliseconds()
		}
		switch {
		case stopped != "" && (err != nil || timedOut || t.Exit == nil):
			r.State = stopped
		case err != nil:
			r.State, r.Error, r.Code = "refused", err.Error(), ErrorCode(err)
			if t.ID != "" {
				r.State = "failed"
			}
		case timedOut:
			r.State = "timed_out"
		case t.Protocol == store.ProtocolTelnet && t.Exit == nil:
			r.State = JobRan
		case t.Exit != nil && *t.Exit == 0:
			r.State = "ok"
		default:
			r.State = "failed"
		}
		if r.Truncated && r.Session != "" {
			r.Output = "[... earlier output cut; get_session " + r.Session + " reads the transcript ...]\n" + r.Output
		}
	})
	rj.mu.Lock()
	j := rj.job
	j.Results = slices.Clone(rj.job.Results) // the other machines go on writing theirs
	rj.mu.Unlock()
	if err := g.d.Store.PutJob(j); err != nil {
		g.d.Log.Warn("job progress was not filed", "job", j.ID, "err", err)
	}
}

// jobView is a running job as it stands.
func (g *Gate) jobView(rj *runningJob) store.Job {
	rj.mu.Lock()
	defer rj.mu.Unlock()
	j := rj.job
	j.Results = slices.Clone(j.Results)
	return j
}

// mayJob reports whether p may see job j: its own, or one whose machines' sessions it may see in detail.
// Results on machines it may not see lose their output.
func (g *Gate) mayJob(p store.Principal, j *store.Job) bool {
	if p.Did(j.Principal, j.Created) {
		return true
	}
	access := g.d.Store.SessionAccess(p)
	if !access.Details() {
		return false
	}
	seen := false
	for i := range j.Results {
		r := &j.Results[i]
		if access.Visible(g.jobSession(*j, *r)) {
			seen = true
		} else {
			r.Output, r.Error = "", ""
		}
	}
	return seen
}

// Job returns a job as it stands, its output so far while it runs.
func (g *Gate) Job(p store.Principal, id string) (store.Job, error) {
	if g == nil {
		return store.Job{}, ErrDisabled
	}
	var j store.Job
	if rj := g.jobs.get(id); rj != nil {
		j = g.jobView(rj)
	} else if stored, ok := g.d.Store.Job(id); ok {
		j = stored
	} else {
		return store.Job{}, fmt.Errorf("%w %q", ErrNoJob, id)
	}
	if !g.mayJob(p, &j) {
		return store.Job{}, fmt.Errorf("%w %q", ErrNoJob, id)
	}
	return j, nil
}

// JobFilter narrows a list of jobs: State, Actor (store.RanBy), Person (a person, with their agents),
// Machine (one it ran on), Schedule (the runs of one saved job), Rule and Alert (those a healing rule started,
// those run for one alert group), Search (a part of the command, or of the
// file's name or path), Failed (JobFailed), and From and To, which bound when it was created. Count has
// every match counted, not only looked for until the page is full.
type JobFilter struct {
	State, Actor, Person, Machine, Schedule, Rule, Alert, Search string
	Failed                                                       bool
	From, To                                                     time.Time
	Limit, Offset                                                int
	Count                                                        bool
}

func (f JobFilter) matches(j store.Job) bool {
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), strings.ToLower(f.Search)) }
	return (f.State == "" || j.State == f.State) && (f.Actor == "" || store.RanBy(j.Actor, f.Actor)) && (f.Person == "" || ofPerson(j.Actor, f.Person)) &&
		(f.Schedule == "" || j.Schedule == f.Schedule) && (f.Rule == "" || j.Trigger != nil && j.Trigger.Rule == f.Rule) &&
		(f.Alert == "" || j.Trigger != nil && j.Trigger.Alert == f.Alert) && (!f.Failed || JobFailed(j)) &&
		(f.Machine == "" || slices.ContainsFunc(j.Results, func(r store.JobResult) bool { return r.Machine == f.Machine })) &&
		(f.Search == "" || has(j.Command) || j.File != nil && (has(j.File.Name) || has(j.File.Path)))
}

// JobPage is a page of the jobs, and how many match when the filter asks for it.
type JobPage struct {
	Jobs  []store.Job `json:"jobs"`
	Total *int        `json:"total,omitempty"`
}

// Jobs lists the jobs p may see, the newest first.
func (g *Gate) Jobs(p store.Principal, f JobFilter) ([]store.Job, error) {
	out, err := g.JobPage(p, f)
	return out.Jobs, err
}

// JobPage lists the jobs p may see, the newest first, without what their machines printed: get_job gives
// that.
func (g *Gate) JobPage(p store.Principal, f JobFilter) (JobPage, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 50
	}
	var ids []string
	total := 0
	err := g.JobsStartedFor(p, f.From, f.To, func(j store.Job) bool {
		if f.matches(j) {
			if total++; total > f.Offset && len(ids) < f.Limit {
				ids = append(ids, j.ID)
			}
		}
		return f.Count || len(ids) < f.Limit
	})
	if err != nil {
		return JobPage{}, err
	}
	out := JobPage{Jobs: []store.Job{}}
	if f.Count {
		out.Total = &total
	}
	for _, id := range ids {
		j, err := g.Job(p, id)
		if err != nil { // gone since
			continue
		}
		for k := range j.Results {
			j.Results[k].Output = ""
		}
		out.Jobs = append(out.Jobs, j)
	}
	return out, nil
}

// StopJob stops a running job: what still runs on its machines is killed, and what has not started does
// not. Its own principal stops it, or a person or an agent with machines:write who may see it.
func (g *Gate) StopJob(ctx context.Context, who Actor, id string) (store.Job, error) {
	if g == nil {
		return store.Job{}, ErrDisabled
	}
	p, ok := g.principal(who)
	if !ok {
		return store.Job{}, fmt.Errorf("%w %q", ErrNoJob, id)
	}
	j, err := g.Job(p, id)
	if err != nil {
		return store.Job{}, err
	}
	if p.Key() != j.Principal && (!p.ActsForPerson() || !p.Has("machines:write")) {
		return store.Job{}, fmt.Errorf("%w: a job is stopped by whoever started it, or with machines:write, and not by a token of its own", ErrForbidden)
	}
	rj := g.jobs.get(id)
	if rj == nil {
		return j, nil // it has ended
	}
	rj.mu.Lock()
	rj.stopped, rj.job.StoppedBy = store.JobStopped, who.Name
	rj.mu.Unlock()
	rj.cancel()
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "job_stop", Target: id})
	select {
	case <-rj.done:
	case <-time.After(5 * time.Second):
	case <-ctx.Done():
	}
	return g.Job(p, id)
}

// WaitJob waits until the job ends, or d passes, or ctx ends, and returns it as it then stands.
func (g *Gate) WaitJob(ctx context.Context, p store.Principal, id string, d time.Duration) (store.Job, error) {
	if rj := g.jobs.get(id); rj != nil {
		select {
		case <-rj.done:
		case <-time.After(d):
		case <-ctx.Done():
		}
	}
	return g.Job(p, id)
}

// interrupt stops the running jobs because Beacon stops, which their records then say.
func (s *jobSet) interrupt() {
	s.mu.Lock()
	running := slices.Collect(maps.Values(s.by))
	s.mu.Unlock()
	for _, rj := range running {
		rj.mu.Lock()
		if rj.stopped == "" {
			rj.stopped = store.JobInterrupted
		}
		rj.mu.Unlock()
		rj.cancel()
	}
}

// InterruptJobs marks the jobs that were running when Beacon stopped as interrupted; main calls it at
// start.
func (g *Gate) InterruptJobs() {
	if g == nil {
		return
	}
	g.settleCollectors()
	if n, err := g.d.Store.InterruptJobs(func(id string) bool { return g.jobs.get(id) != nil }); err != nil {
		g.d.Log.Warn("jobs left running could not be marked interrupted", "err", err)
	} else if n > 0 {
		g.d.Log.Info("jobs that were running when Beacon stopped are marked interrupted", "jobs", n)
	}
}

// ErrorCode is the stable code of an error of the channel, as the API answers it: for a job's
// machine that was refused, or one of several changed at once.
func ErrorCode(err error) string {
	if r := (*SecretRefusal)(nil); errors.As(err, &r) {
		return r.Code
	}
	for _, e := range []struct {
		err  error
		code string
	}{
		{ErrPaused, "ssh.paused"}, {ErrDenied, "access.denied"}, {ErrNoMachine, "machine.not_found"},
		{ErrForbidden, "machine.forbidden"}, {ErrUnreachable, "machine.unreachable"}, {ErrAuthRefused, "machine.auth_refused"}, {ErrDisconnected, "machine.disconnected"},
		{ErrRecordingLimit, "ssh.recording_limit"}, {ErrEvidenceUnavailable, "ssh.evidence_unavailable"},
		{ErrRecordingFailed, "ssh.evidence_unavailable"}, {ErrTerminated, "session.terminated"}, {ErrStandby, "ssh.standby"},
		{ErrMachineChanged, "machine.changed"}, {ErrBadInput, "bad_input"}, {ErrExists, "machine.exists"}, {ErrAlias, "machine.alias"},
		{ErrJobGoesOn, "job.running"}, {ErrJobLimit, "job.limit"}, {ErrNoSchedule, "schedule.not_found"}, {ErrDisabled, "ssh.disabled"},
		{ErrTelnet, "machine.telnet"}, {ErrTelnetSignIn, "machine.telnet_sign_in"}, {ErrGatewayInUse, "machine.gateway_in_use"},
		{ErrNoSecrets, "secret.unsupported"}, {ErrNoVault, "vault.unavailable"},
		{ErrNoPublicURL, "collector.no_address"}, {ErrCollectorNoRoot, "collector.no_root"}, {ErrCollectorUnsupported, "collector.unsupported"},
		{ErrCollectorProbe, "collector.probe_location"}, {ErrCollectorBusy, "collector.busy"}, {ErrCollectorBinary, "collector.binary"},
		{ErrCollectorFailed, "collector.failed"},
	} {
		if errors.Is(err, e.err) {
			return e.code
		}
	}
	return "upstream"
}
