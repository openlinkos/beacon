package bridge

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// Self-healing: the rules of the settings' agents list. A rule of the kinds webhook and github calls
// something outside (agents.go); one of the kind job runs a saved job on machines, here. It runs once for a
// machine in an incident, when an alert it takes begins to fire, with the rights of whoever last saved the
// rule, a person or an agent, read afresh (savedBy). The alert goes to the command's standard input as the
// JSON a webhook gets, never into the command. An alert that a person, an agent or a token raised or sent
// starts no rule of any kind, unless the rule says it may (config.Agent.External): its machine and severity
// are the sender's to write. What a rule did, or why it did nothing, is kept on the alert group with its other
// calls and shown in its record; the run itself is a job of the execution history. Nothing here holds a
// notification back, and nothing says an alert ended because of a run.
//
// A run is on the group as pending, and saved, before the job starts, and the job is on record with the
// call's delivery before anything runs: whichever instance leads after a restart finds either the job, which
// it then follows, or none, and starts it once.

// ViaHealing is how a job that a healing rule started came about.
const ViaHealing = "healing"

// Why a run did not start or did not end well, besides the bastion's own codes (sshgate.ErrorCode).
const (
	reasonNoMachine   = "alert.no_machine" // the alert names no machine
	reasonExternal    = "alert.external"   // somebody raised or sent the alert, and the rule takes none of those
	reasonNoEnrolled  = "machine.not_found"
	reasonRegistered  = "machine.changed"
	reasonResolved    = "alert.resolved" // before the run could start
	reasonRuleGone    = "rule.gone"      // removed or switched off before the run could start
	reasonInterrupted = "job.interrupted"
	reasonStopped     = "job.stopped"
	reasonDisabled    = "agent.disabled" // the agent that saved the rule is
	reasonSaverEnded  = "rule.saver_ended"
	codeStandby       = "ssh.standby"
	codePaused        = "ssh.paused"
	codeDisabled      = "ssh.disabled"
)

// JobRunner runs saved jobs on machines: the bastion's (sshgate/alertjobs.go).
type JobRunner interface {
	// CheckJob says why the saved job could not run now with who's rights, on its own machines (own) or on
	// any, and what it is called.
	CheckJob(who Actor, job string, own bool) (name string, err error)
	// RunJob starts it. Left are the machines it was not started on; with every one left, the job has no ID.
	RunJob(ctx context.Context, who Actor, in JobRun) (j store.Job, left []JobLeft, err error)
	// FindJob is the job started for a delivery since from; JobEnd waits at most d for a job to end. Both
	// return it as it stands.
	FindJob(delivery string, from time.Time) (store.Job, bool)
	JobEnd(ctx context.Context, id string, d time.Duration) (store.Job, bool)
	// JobCode is an error's stable code.
	JobCode(err error) string
}

// JobRun is a saved job (its ID or its name) to run for an alert, on Machines or, with none, on its own.
type JobRun struct {
	Job      string
	Machines []string
	Stdin    string
	Trigger  store.JobTrigger
}

// JobLeft is a machine a job was not started on, and why.
type JobLeft struct {
	Machine string
	Err     error
}

// ErrNoJobs is an instance without the bastion.
var ErrNoJobs = errors.New("the bastion is not running on this instance")

// ---- which machine an alert is about

// alertOn is the machine one alert is about: its name, or why none can be used.
type alertOn struct{ name, reason string }

// machineOf finds the machine an alert is about: the one its label machine names, or host on what a
// machine's own agent wrote; else the one its monitor or heartbeat is on. Only an enrolled machine counts,
// and, where the monitor knows the registration it was given, only that registration: a machine that took
// another's name since is another machine. A location, a failure domain or a probe's host says nothing of
// where the service runs.
func (b *Bridge) machineOf(g *store.Group, a store.Alert) alertOn {
	label := func(name string) string { return cmp.Or(a.Labels[name], g.Common[name], g.Labels[name]) }
	name := label("machine")
	if name == "" && label("job") == "host" {
		name = label("host")
	}
	registration := ""
	if name == "" {
		for _, id := range []string{label("heartbeat"), label("monitor"), label("service")} {
			if id == "" || name != "" {
				continue
			}
			if b.d.MonitorMachine != nil {
				if m, ok := b.d.MonitorMachine(targets.OutageScope{Service: id}, a.StartsAt); ok {
					name, registration = m.Name, m.Registration
					continue
				}
			}
			if h, ok := b.d.Catalog().Heartbeat(id); ok {
				name = h.Machine
			}
		}
	}
	if !store.MachineName.MatchString(name) { // or none
		return alertOn{reason: reasonNoMachine}
	}
	m, ok := b.d.Store.Machine(name)
	switch {
	case !ok:
		return alertOn{name: name, reason: reasonNoEnrolled}
	case registration != "" && m.Registration() != registration:
		return alertOn{name: name, reason: reasonRegistered}
	}
	return alertOn{name: name}
}

// reachedAlertMachines are the machines the alert group is about, those p reaches.
func (b *Bridge) reachedAlertMachines(p store.Principal, id string) []string {
	g, ok := b.d.Store.Group(id)
	if !ok || p.NoMachines() {
		return []string{}
	}
	return slices.DeleteFunc(b.alertMachines(&g), func(m string) bool { return !p.Reaches(m) })
}

// alertMachines are the enrolled machines g's alerts are about.
func (b *Bridge) alertMachines(g *store.Group) []string {
	out := []string{}
	for _, a := range g.Alerts {
		if g.Firing() && a.Status != "firing" {
			continue
		}
		if m := b.machineOf(g, a); m.reason == "" && !slices.Contains(out, m.name) {
			out = append(out, m.name)
		}
	}
	slices.Sort(out)
	return out
}

// ---- when an alert fires

// firingAlerts is what a group fired before an update: its alerts, by fingerprint, and its severity.
type firingAlerts struct {
	alerts   map[string]bool
	severity string
}

func firingOf(g *store.Group) *firingAlerts {
	f := &firingAlerts{alerts: map[string]bool{}, severity: g.Severity}
	for _, a := range g.Alerts {
		if a.Status == "firing" {
			f.alerts[a.Fingerprint] = true
		}
	}
	return f
}

// healCall is a run to start once its group is saved.
type healCall struct {
	call  store.AgentCall
	stdin string
}

// heal writes on g what the rules of the kind job do about the alerts that began to fire with this update
// (all of them when before is nil), and returns the runs to start and the ones that cannot. A rule runs
// once in an incident, or once on each machine the alerts are about. It is called with b.mu held, before
// g is saved.
func (b *Bridge) heal(g *store.Group, before *firingAlerts) (start []healCall, not []store.AgentCall) {
	for _, h := range b.d.Config.Agents {
		if h.Kind != config.RuleJob || !h.On() || !slices.Contains(h.Severities, g.Severity) {
			continue
		}
		var fresh []store.Alert
		for _, a := range g.Alerts {
			if a.Status == "firing" && b.takesAlert(h, g, a) &&
				(before == nil || !before.alerts[a.Fingerprint] || !slices.Contains(h.Severities, before.severity)) {
				fresh = append(fresh, a)
			}
		}
		if len(fresh) == 0 {
			continue
		}
		outside := false // some came from a token, and the rule takes none of those
		if !h.External {
			n := len(fresh)
			fresh = slices.DeleteFunc(fresh, func(a store.Alert) bool { return sent(g, a) })
			outside = len(fresh) < n
		}
		var earlier []store.AgentCall
		for _, c := range g.Agents {
			switch {
			case c.Hook != h.Key() || c.Kind != store.KindJob:
			case c.Reason == reasonExternal:
				outside = false // said already
			default:
				earlier = append(earlier, c)
			}
		}
		call := func(status, reason string, machines []string) store.AgentCall {
			c := store.AgentCall{Hook: h.Key(), HookName: ruleName(h), Kind: store.KindJob, Event: "firing", Delivery: newDelivery(), Status: status, At: b.now(),
				JobCall: store.JobCall{SavedJob: h.Job, JobName: b.jobName(h.Job), Machines: machines, By: b.savedBy(h).Name, Reason: reason}}
			if status != "pending" {
				c.Done, c.Error = c.At, reasonText(reason)
			}
			g.Agents = append(g.Agents, c)
			return c
		}
		if outside {
			not = append(not, call(store.CallRefused, reasonExternal, nil))
		}
		if len(fresh) == 0 {
			continue
		}
		if h.Machines != config.OnAlertMachine {
			if len(earlier) == 0 {
				c := call("pending", "", nil)
				start = append(start, healCall{c, b.jobInput(g, c)})
			}
			continue
		}
		on := map[string][]string{} // the machines by reason, "" those to run on
		for _, a := range fresh {
			m := b.machineOf(g, a)
			met := slices.ContainsFunc(earlier, func(c store.AgentCall) bool {
				return m.name != "" && slices.Contains(c.Machines, m.name) || m.name == "" && c.Reason == m.reason
			})
			if met || m.name != "" && slices.Contains(on[m.reason], m.name) {
				continue
			}
			if m.name == "" {
				on[m.reason] = nil
			} else {
				on[m.reason] = append(on[m.reason], m.name)
			}
		}
		for _, reason := range []string{reasonNoMachine, reasonNoEnrolled, reasonRegistered} {
			if ms, ok := on[reason]; ok {
				slices.Sort(ms)
				not = append(not, call(store.CallRefused, reason, ms))
			}
		}
		if ms := on[""]; len(ms) > 0 {
			slices.Sort(ms)
			c := call("pending", "", ms)
			start = append(start, healCall{c, b.jobInput(g, c)})
		}
	}
	return start, not
}

// takesAlert reports whether rule h takes one alert of g by its service, as takes does the group.
func (b *Bridge) takesAlert(h config.Agent, g *store.Group, a store.Alert) bool {
	if h.Service == "" {
		return true
	}
	re := h.ServiceRe
	if re == nil {
		var err error
		if re, err = regexp.Compile("^(?:" + h.Service + ")$"); err != nil {
			return false
		}
	}
	service := cmp.Or(a.Labels["service"], g.Common["service"], g.Labels["service"])
	return service != "" && re.MatchString(service)
}

// jobInput is a job's standard input: what a webhook gets of the alert (HookPayload), without the hint for
// agents and the signed link to the alert's page, which needs no sign-in and would stay in the session's
// record.
func (b *Bridge) jobInput(g *store.Group, c store.AgentCall) string {
	links := b.links(g)
	links.Page = ""
	body, _ := json.Marshal(HookPayload{Delivery: c.Delivery, Event: c.Event, At: c.At, Hook: c.Hook, Alert: b.brief("", g), Links: links,
		Untrusted: untrusted("alert.title", "alert.description", "alert.annotations", "alert.service", "alert.services", "alert.labels", "alert.rule.id", "alert.rule.expr", "alert.rule.for", "alert.value", "alert.machines")})
	return string(body) + "\n"
}

func (b *Bridge) jobName(id string) string {
	s, _ := b.d.Store.JobSchedule(id)
	return s.Name
}

// reasonText says a reason of this file's in the record; the bastion's errors say theirs.
func reasonText(reason string) string {
	switch reason {
	case reasonNoMachine:
		return "the alert names no machine"
	case reasonExternal:
		return "Beacon did not judge the alert itself, and the rule does not take external alerts"
	case reasonNoEnrolled:
		return "the machine the alert names is not enrolled"
	case reasonRegistered:
		return "the machine was removed and added again since the monitor was given it"
	case reasonResolved:
		return "the alert resolved before the job could start"
	case reasonRuleGone:
		return "the rule was removed or switched off before the job could start"
	case reasonInterrupted:
		return "Beacon restarted"
	case reasonDisabled:
		return "the agent that saved the rule is disabled"
	case reasonSaverEnded:
		return "the access of the agent that saved the rule has ended"
	}
	return ""
}

// stoppedWith is why rule h does nothing now, whatever fires: the agent that saved it is disabled or, for a rule
// that calls out, no credential of it works any more, or not the sign-in it saved the rule through. "" when the
// rule goes on: a person's call takes no right of theirs, and whose job runs is for the bastion to say.
func (b *Bridge) stoppedWith(h config.Agent) string {
	name, ok := strings.CutPrefix(h.SavedBy, "agent:")
	if !ok {
		return ""
	}
	if a, ok := b.d.Store.Agent(name); ok && a.Disabled {
		return reasonDisabled
	}
	if h.Kind == config.RuleJob {
		return ""
	}
	if _, ok := b.d.Store.PrincipalWith(h.SavedBy, h.SavedCred); !ok {
		return reasonSaverEnded
	}
	return ""
}

// ---- running

// startHealing starts what heal planned, once g is saved. It is called with b.mu held.
func (b *Bridge) startHealing(ctx context.Context, g *store.Group, start []healCall, not []store.AgentCall) {
	for _, c := range not {
		b.notRun(ctx, g, c)
	}
	for _, c := range start {
		b.follow(g.ID, g.Episode, c.call, c.stdin)
	}
}

// follow starts call c, or, when its job started already, only waits for its end; each on its own, and once
// at a time in this process. It is called with b.mu held.
func (b *Bridge) follow(group, episode string, c store.AgentCall, stdin string) {
	if b.healing[c.Delivery] {
		return
	}
	if b.healing == nil {
		b.healing = map[string]bool{}
	}
	b.healing[c.Delivery] = true
	b.hooks.init()
	b.hooks.wg.Add(1)
	go func() {
		defer b.hooks.wg.Done()
		defer func() {
			b.mu.Lock()
			delete(b.healing, c.Delivery)
			b.mu.Unlock()
		}()
		ctx := context.Background()
		if c.Status == "pending" {
			var more []store.AgentCall
			var wait bool
			if c, more, wait = b.startJob(ctx, group, episode, c, stdin); wait {
				return // this instance no longer leads: the one that does starts it
			}
			b.recordJob(ctx, group, c, more)
		}
		for c.Status == store.CallRunning {
			j, ok := b.d.Jobs.JobEnd(ctx, c.Job, time.Minute)
			if ok && j.State == store.JobRunning {
				continue
			}
			b.recordJob(ctx, group, jobEnded(c, j, ok, b.now()), nil)
			return
		}
	}()
}

// startJob starts the job of a rule's call and returns the call as it then is, and one more for the
// machines the job was not started on. Wait: it is for another instance to start.
func (b *Bridge) startJob(ctx context.Context, group, episode string, c store.AgentCall, stdin string) (_ store.AgentCall, more []store.AgentCall, wait bool) {
	h, ok := b.hook(c.Hook)
	if !ok || h.Kind != config.RuleJob || !h.On() {
		return b.unrun(c, store.CallRefused, reasonRuleGone, reasonText(reasonRuleGone)), nil, false
	}
	if g, ok := b.d.Store.Group(group); ok && !h.External && !fromRuleEngine(&g) { // no longer, since it was asked for
		return b.unrun(c, store.CallRefused, reasonExternal, reasonText(reasonExternal)), nil, false
	}
	who := b.savedBy(h)
	c.By = who.Name
	if why := b.stoppedWith(h); why != "" {
		return b.unrun(c, store.CallRefused, why, reasonText(why)), nil, false
	}
	j, left, err := b.runJob(ctx, who, JobRun{Job: c.SavedJob, Machines: c.Machines, Stdin: stdin,
		Trigger: store.JobTrigger{Alert: group, Episode: episode, Rule: c.Hook, RuleName: c.HookName, Delivery: c.Delivery}})
	if err != nil && b.jobCode(err) == codeStandby {
		return c, nil, true
	}
	c, more = b.settle(c, j, left, err)
	return c, more, false
}

// savedBy is who saved rule h, as whom its job runs: the person or the agent (config.Agent.SavedBy), an
// agent held to the OAuth sign-in it came with, if any (SavedCred), and named as the operation log names it.
// It is only who: the bastion resolves it afresh each time (sshgate's savedJobOf), as it does whoever made a
// saved job (store.JobSchedule's Creator and CreatorCred).
func (b *Bridge) savedBy(h config.Agent) Actor {
	who := Actor{Name: strings.TrimPrefix(h.SavedBy, "user:"), Key: h.SavedBy, Cred: h.SavedCred, Via: ViaHealing}
	if name, ok := strings.CutPrefix(h.SavedBy, "agent:"); ok {
		who.Name = name
		if a, ok := b.d.Store.Agent(name); ok {
			who.Name = a.Owner + " / " + name // as store.Principal.Name has it
		}
	}
	return who
}

func (b *Bridge) runJob(ctx context.Context, who Actor, in JobRun) (store.Job, []JobLeft, error) {
	if b.d.Jobs == nil {
		return store.Job{}, nil, ErrNoJobs
	}
	return b.d.Jobs.RunJob(ctx, who, in)
}

func (b *Bridge) jobCode(err error) string {
	if errors.Is(err, ErrNoJobs) || b.d.Jobs == nil {
		return codeDisabled
	}
	return b.d.Jobs.JobCode(err)
}

// settle is a call after its job was asked for: running, or not, and one more call for each reason machines
// were left out for.
func (b *Bridge) settle(c store.AgentCall, j store.Job, left []JobLeft, err error) (store.AgentCall, []store.AgentCall) {
	type reason struct{ code, text string }
	var order []reason
	by := map[reason][]string{}
	for _, l := range left {
		r := reason{b.jobCode(l.Err), l.Err.Error()}
		if by[r] == nil {
			order = append(order, r)
		}
		by[r] = append(by[r], l.Machine)
		c.Machines = slices.DeleteFunc(slices.Clone(c.Machines), func(m string) bool { return m == l.Machine })
	}
	own := c // each further call has its own delivery
	switch {
	case err != nil:
		c = b.unrun(c, store.CallRefused, b.jobCode(err), err.Error())
	case j.ID != "":
		c = jobStarted(c, j)
	case len(order) > 0:
		c.Machines = by[order[0]]
		c, order = b.unrun(c, store.CallSkipped, order[0].code, order[0].text), order[1:]
	}
	var more []store.AgentCall
	for _, r := range order {
		m := own
		m.Delivery, m.Machines = newDelivery(), by[r]
		more = append(more, b.unrun(m, store.CallSkipped, r.code, r.text))
	}
	return c, more
}

func (b *Bridge) unrun(c store.AgentCall, status, reason, text string) store.AgentCall {
	c.Status, c.Reason, c.Error, c.Done = status, reason, clean(text, 200, false), b.now()
	return c
}

func jobStarted(c store.AgentCall, j store.Job) store.AgentCall {
	c.Status, c.Job, c.Machines, c.Attempts = store.CallRunning, j.ID, nil, 1
	for _, r := range j.Results {
		c.Machines = append(c.Machines, r.Machine)
	}
	return c
}

// jobEnded is a call once its job ended: ok when the command came to a good end on every machine.
func jobEnded(c store.AgentCall, j store.Job, found bool, now time.Time) store.AgentCall {
	c.Status, c.Done = "failed", now
	switch {
	case !found:
		c.Error = "its record in the execution history is gone"
		return c
	case !j.Ended.IsZero():
		c.Done = j.Ended
	}
	switch j.State {
	case store.JobInterrupted:
		c.Reason, c.Error = reasonInterrupted, reasonText(reasonInterrupted)
		return c
	case store.JobStopped:
		c.Reason, c.Error = reasonStopped, "stopped by "+cleanLine(j.StoppedBy)
		return c
	}
	var bad []store.JobResult
	for _, r := range j.Results {
		if r.State != "ok" && r.State != store.JobRan {
			bad = append(bad, r)
		}
	}
	if len(bad) == 0 {
		c.Status = "ok"
		return c
	}
	why := func(r store.JobResult) string {
		switch {
		case r.Error != "":
			return clean(r.Error, 200, false)
		case r.State == "timed_out":
			return "timed out"
		case r.Exit != nil:
			return fmt.Sprintf("exit status %d", *r.Exit)
		}
		return r.State
	}
	c.Reason, c.Error = bad[0].Code, why(bad[0])
	if len(j.Results) > 1 {
		c.Error = fmt.Sprintf("%d of %d machines; %s: %s", len(bad), len(j.Results), bad[0].Machine, c.Error)
	}
	return c
}

// ended reports whether a call came to its end.
func ended(c store.AgentCall) bool { return c.Status != "pending" && c.Status != store.CallRunning }

// recordJob keeps a call as it now is, and any more with it, on its group, or on the incident it belonged to
// when the group has a new one since.
func (b *Bridge) recordJob(ctx context.Context, group string, c store.AgentCall, more []store.AgentCall) {
	b.mu.Lock()
	defer b.release(ctx)
	g, ok := b.d.Store.Group(group)
	i := -1
	if ok {
		i = slices.IndexFunc(g.Agents, func(x store.AgentCall) bool { return x.Delivery == c.Delivery })
	}
	if i < 0 {
		b.recordArchivedJob(group, c)
		return
	}
	if ended(g.Agents[i]) {
		return
	}
	g.Agents[i] = c
	g.Agents = append(g.Agents, more...)
	if ended(c) && g.Firing() {
		b.showCard(&g)
	}
	if err := b.saveGroup(g); err != nil {
		b.d.Log.Error("save group", "err", err)
	}
	for _, x := range append([]store.AgentCall{c}, more...) {
		b.notRun(ctx, &g, x)
	}
}

func (b *Bridge) recordArchivedJob(group string, c store.AgentCall) {
	err := b.d.Store.UpdateOutcomeDelivery(group, c.Delivery, b.outcomeCutoff(b.now()),
		func(o store.IncidentOutcome, d *store.OutcomeAgentDelivery, _ string) (bool, *store.AuditEntry, error) {
			if d.Status != "pending" && d.Status != store.CallRunning {
				return false, nil, nil
			}
			d.Status, d.Attempts, d.DoneAt, d.JobCall = c.Status, c.Attempts, c.Done, c.JobCall
			if c.Status != store.CallSkipped && c.Status != store.CallRefused {
				return true, nil, nil
			}
			return true, &store.AuditEntry{Time: b.now(), Actor: "beacon", Via: ViaHealing, Action: "healing_not_run", Target: o.Group, Detail: notRunDetail(c)}, nil
		})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		b.d.Log.Error("record a healing run of an earlier incident", "group", group, "delivery", c.Delivery, "err", err)
	}
}

func notRunDetail(c store.AgentCall) string {
	d := fmt.Sprintf("%q: %s (%s)", c.Called(), c.Status, c.Reason)
	if len(c.Machines) > 0 {
		d += " " + strings.Join(c.Machines, ", ")
	}
	return d
}

// notRun audits a rule's run that did not start and tells the chat, but for an alert that names no machine
// and an external one the rule does not take, which a rule for many alerts meets all the time. One that
// started is in the audit log as every job is, and the chat hears how it went from the bastion.
func (b *Bridge) notRun(ctx context.Context, g *store.Group, c store.AgentCall) {
	if c.Status != store.CallSkipped && c.Status != store.CallRefused {
		return
	}
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: "beacon", Via: ViaHealing, Action: "healing_not_run", Target: g.ID, Detail: notRunDetail(c)})
	if c.Reason == reasonNoMachine || c.Reason == reasonExternal {
		return
	}
	b.echo(ctx, b.t("Healing rule %s did not run for \"%s\": %s", chatSafe(c.Called()), chatSafe(b.title(g)), chatSafe(runReason(b.rt().Lang, c.Reason, c.Error))))
}

// resumeHealing takes up the runs a restart, or a change of the leading instance, left open. A job that
// was started is followed to its end; one that was not is started when its alert still fires and it was
// asked for in the last ten minutes. It is called with b.mu held.
func (b *Bridge) resumeHealing(ctx context.Context, g *store.Group) (changed bool) {
	var not []store.AgentCall
	for i, c := range g.Agents {
		if c.Kind != store.KindJob || ended(c) || b.healing[c.Delivery] {
			continue
		}
		if c.Status == store.CallRunning {
			if b.d.Jobs == nil {
				g.Agents[i], changed = jobEnded(c, store.Job{State: store.JobInterrupted}, true, b.now()), true
				continue
			}
			b.follow(g.ID, g.Episode, c, "")
			continue
		}
		if b.d.Jobs != nil {
			if j, ok := b.d.Jobs.FindJob(c.Delivery, c.At.Add(-time.Minute)); ok {
				c = jobStarted(c, j)
				g.Agents[i], changed = c, true
				b.follow(g.ID, g.Episode, c, "")
				continue
			}
		}
		switch {
		case !g.Firing():
			c = b.unrun(c, store.CallSkipped, reasonResolved, reasonText(reasonResolved))
		case b.now().Sub(c.At) >= wakeResume:
			c = b.unrun(c, store.CallRefused, reasonInterrupted, reasonText(reasonInterrupted))
		default:
			b.follow(g.ID, g.Episode, c, b.jobInput(g, c))
			continue
		}
		g.Agents[i], changed = c, true
		not = append(not, c)
	}
	for _, c := range not {
		b.notRun(ctx, g, c)
	}
	return changed
}

// ---- by hand

// AlertJobInput asks for a saved job, by its ID or its name, on Machines or on its own; with Episode, only
// while the alert is still in the incident the caller read.
type AlertJobInput struct {
	Job      string
	Machines []string
	Episode  *string
}

// RunAlertJob runs a saved job from an alert, or for none when id is empty: a person's own, or for an agent its
// own or its owner's, with the caller's own rights. The alert goes to its standard input. The run is on the alert
// with the caller's name.
func (b *Bridge) RunAlertJob(ctx context.Context, who Actor, id string, in AlertJobInput) (store.Job, error) {
	c := store.AgentCall{Kind: store.KindJob, Delivery: newDelivery(), Status: "pending", At: b.now(), JobCall: store.JobCall{By: who.Name}}
	run := JobRun{Job: strings.TrimSpace(in.Job), Machines: in.Machines}
	if run.Job == "" {
		return store.Job{}, fmt.Errorf("%w: job is the ID or the name of a saved job", ErrBadInput)
	}
	if id != "" {
		g, ok := b.d.Store.Group(id)
		if !ok {
			return store.Job{}, ErrNotFound
		}
		if in.Episode != nil && *in.Episode != g.Episode {
			return store.Job{}, ErrEpisodeChanged
		}
		c.Event = g.Status
		run.Stdin = b.jobInput(&g, c)
		run.Trigger = store.JobTrigger{Alert: g.ID, Episode: g.Episode, Delivery: c.Delivery}
	}
	j, left, err := b.runJob(ctx, who, run)
	switch {
	case err != nil:
		return store.Job{}, err
	case j.ID == "":
		return store.Job{}, fmt.Errorf("%w: %s", left[0].Err, left[0].Machine)
	case id == "":
		return j, nil
	}
	c.SavedJob, c.JobName = j.Schedule, b.jobName(j.Schedule)
	c, more := b.settle(c, j, left, nil)
	b.mu.Lock()
	defer b.mu.Unlock()
	g, ok := b.d.Store.Group(id)
	if !ok || g.Episode != run.Trigger.Episode { // the execution history has it, with its alert
		return j, nil
	}
	g.Agents = append(append(g.Agents, c), more...)
	if err := b.saveGroup(g); err != nil {
		b.d.Log.Error("save group", "err", err)
	}
	b.follow(g.ID, g.Episode, c, "")
	return j, nil
}

// ---- the rules as people see them

// HealingRule is a rule with how it fares: Target is what it runs or calls, Problem why it cannot run now
// (a rule that is on), Failing that its latest runs failed, and Runs its latest runs, the newest first.
type HealingRule struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Kind       string       `json:"kind"`
	Enabled    bool         `json:"enabled"`
	Severities []string     `json:"severities"`
	Service    string       `json:"service,omitempty"`
	Target     string       `json:"target"`
	Job        string       `json:"job,omitempty"`
	Machines   string       `json:"machines,omitempty"`
	External   bool         `json:"external,omitempty"`
	SavedBy    string       `json:"saved_by,omitempty"`
	Problem    *RuleProblem `json:"problem,omitempty"`
	Failing    *RuleFailing `json:"failing,omitempty"`
	Runs       []HealingRun `json:"runs"`
}

// RuleFailing says that a rule's latest runs failed: how many in a row, and since when. Why is on the runs.
type RuleFailing struct {
	Runs  int       `json:"runs"`
	Since time.Time `json:"since"`
}

// failsAgain is how many runs in a row fail before a rule is said to fail again and again, as for a
// notification channel.
const failsAgain = 2

// RuleProblem is why a rule cannot run: a stable code and a sentence.
type RuleProblem struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

// HealingRun is one run of a rule: the alert it was for and how it went.
type HealingRun struct {
	Alert    string    `json:"alert"`
	Title    string    `json:"title"`
	Event    string    `json:"event"`
	Delivery string    `json:"delivery"`
	Status   string    `json:"status"`
	At       time.Time `json:"at"`
	Done     time.Time `json:"done,omitzero"`
	Error    string    `json:"error,omitempty"`
	Code     int       `json:"code,omitempty"` // a callback's: the HTTP status of the last attempt
	// Run is what the program that a callback started reported.
	Run *store.AgentRun `json:"run,omitempty"`
	store.JobCall
}

const maxRuleRuns = 10

// failed reports whether a run failed, and whether it says anything of the rule at all: one that goes on,
// one that was not due and one that a person or a restart stopped do not.
func (r HealingRun) failed() (failed, counts bool) {
	switch r.Status {
	case "ok":
		if r.Run == nil || r.Run.Status == "succeeded" {
			return false, true
		}
		return true, r.Run.Status != "running"
	case "failed", store.CallRefused:
		return true, !slices.Contains([]string{reasonNoMachine, reasonExternal, reasonResolved, reasonRuleGone, reasonInterrupted, reasonStopped, codeStandby, codePaused}, r.Reason)
	}
	return false, false
}

// failing says that the latest of runs, the newest first, failed; nil when they did not, or, for a callback
// that was not taken, when a test arrived since.
func (b *Bridge) failing(h config.Agent, runs []HealingRun) *RuleFailing {
	var f *RuleFailing
	var last HealingRun
	for _, r := range runs {
		failed, counts := r.failed()
		if !counts {
			continue
		}
		if !failed {
			break
		}
		if f == nil {
			f, last = &RuleFailing{}, r
		}
		f.Runs++
		f.Since = r.At
	}
	if f == nil || h.Kind != config.RuleWebhook || last.Run != nil { // a test proves neither a job nor a program, and GitHub's only reads the workflow
		return f
	}
	tests, _, err := b.d.Store.AuditQuery(store.AuditFilter{Action: "agent_hook_test", Target: h.Name, From: last.At, Limit: 20})
	if err != nil {
		b.d.Log.Error("read a healing rule's tests", "rule", h.Key(), "err", err)
	}
	if slices.ContainsFunc(tests, func(e store.AuditEntry) bool { return strings.HasPrefix(e.Detail, "ok") }) {
		return nil
	}
	return f
}

// HealingRules lists the healing rules in the settings' order, their alerts' titles in l.
func (b *Bridge) HealingRules(l i18n.Lang) []HealingRule {
	out := []HealingRule{}
	at := map[string]int{}
	agents := b.rt().Config.Agents
	for _, h := range agents {
		r := HealingRule{ID: h.Key(), Name: h.Name, Kind: h.Kind, Enabled: h.On(), Severities: h.Severities, Service: h.Service, SavedBy: b.savedBy(h).Name, External: h.External, Runs: []HealingRun{}}
		if h.On() {
			r.Problem = b.ruleProblem(h)
		}
		switch h.Kind {
		case config.RuleJob:
			r.Job, r.Machines, r.Target = h.Job, h.Machines, b.jobName(h.Job)
		case config.RuleGitHub:
			r.Target = h.Repository + " / " + h.Workflow
		default:
			if u, err := url.Parse(h.URL); err == nil {
				r.Target = u.Host
			}
		}
		at[h.Key()] = len(out)
		out = append(out, r)
	}
	add := func(rule string, r HealingRun) {
		if i, ok := at[rule]; ok && rule != "" {
			out[i].Runs = append(out[i].Runs, r)
		}
	}
	live := map[string]bool{}
	for _, g := range b.d.Store.Groups() {
		for _, c := range g.Agents {
			live[c.Delivery] = true
			add(c.Hook, HealingRun{Alert: g.ID, Title: cleanLine(b.titleIn(l, &g)), Event: c.Event, Delivery: c.Delivery, Status: c.Status, At: c.At, Done: c.Done,
				Error: cleanLine(c.Error), Code: c.Code, Run: c.Run, JobCall: c.JobCall})
		}
	}
	outcomes, err := b.d.Store.IncidentOutcomes(store.OutcomeFilter{Since: b.outcomeCutoff(b.now()), Limit: 500})
	if err != nil {
		b.d.Log.Error("read the incidents", "err", err)
	}
	for _, o := range outcomes {
		for _, d := range o.AgentDeliveries {
			if live[d.ID] {
				continue
			}
			r := HealingRun{Alert: o.Group, Title: b.keptTitle(l, o.Title, o.Services), Event: d.Event, Delivery: d.ID, Status: d.Status, At: d.QueuedAt, Done: d.DoneAt, Run: d.Run, JobCall: d.JobCall}
			if r.Status == store.CallRunning && !b.healingNow(d.ID) && b.d.Jobs != nil { // a restart left it
				j, ok := b.d.Jobs.JobEnd(context.Background(), r.Job, 0)
				if j.State != store.JobRunning {
					c := jobEnded(store.AgentCall{JobCall: r.JobCall}, j, ok, r.At)
					r.Status, r.Done, r.Error, r.Reason = c.Status, c.Done, c.Error, c.Reason
				}
			}
			add(d.Hook, r)
		}
	}
	for i, h := range agents {
		slices.SortStableFunc(out[i].Runs, func(a, c HealingRun) int { return c.At.Compare(a.At) })
		if h.On() {
			out[i].Failing = b.failing(h, out[i].Runs)
		}
		out[i].Runs = out[i].Runs[:min(len(out[i].Runs), maxRuleRuns)]
	}
	return out
}

func (b *Bridge) healingNow(delivery string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.healing[delivery]
}

// ruleProblem is why a rule could not run if an alert fired now; nil when it could, or, for one that calls
// out, when nothing here keeps it from calling.
func (b *Bridge) ruleProblem(h config.Agent) *RuleProblem {
	if why := b.stoppedWith(h); why != "" {
		return &RuleProblem{Code: why, Error: reasonText(why)}
	}
	if h.Kind != config.RuleJob {
		return nil
	}
	err := ErrNoJobs
	if b.d.Jobs != nil {
		_, err = b.d.Jobs.CheckJob(b.savedBy(h), h.Job, h.Machines != config.OnAlertMachine)
	}
	if err == nil {
		return nil
	}
	return &RuleProblem{Code: b.jobCode(err), Error: clean(err.Error(), 200, false)}
}

// AlertServices are the services of the alerts there are and were, as far back as incidents are kept, for a
// rule's to be chosen from.
func (b *Bridge) AlertServices() []string {
	seen := map[string]bool{}
	for _, g := range b.d.Store.Groups() {
		for _, s := range labelValues(&g, "service") {
			seen[s] = true
		}
	}
	outcomes, err := b.d.Store.IncidentOutcomes(store.OutcomeFilter{Since: b.outcomeCutoff(b.now()), Limit: 500})
	if err != nil {
		b.d.Log.Error("read the incidents", "err", err)
	}
	for _, o := range outcomes {
		for _, s := range o.Services {
			seen[s] = true
		}
	}
	delete(seen, "")
	return slices.Sorted(maps.Keys(seen))
}

// StuckRules are the rules that are on and cannot run, or fail again and again, for the overview.
func (b *Bridge) StuckRules() []HealingRule {
	if !slices.ContainsFunc(b.rt().Config.Agents, config.Agent.On) {
		return nil
	}
	return slices.DeleteFunc(b.HealingRules(""), func(r HealingRule) bool {
		return !r.Enabled || r.Problem == nil && (r.Failing == nil || r.Failing.Runs < failsAgain)
	})
}
