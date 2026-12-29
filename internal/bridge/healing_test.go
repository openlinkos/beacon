package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// fakeJobs is the bastion as heal sees it: jobs start at once and end as end says.
type fakeJobs struct {
	mu    sync.Mutex
	runs  []JobRun
	who   []Actor
	jobs  map[string]store.Job
	err   error             // of the next runs
	left  map[string]error  // machines it leaves out
	own   []string          // the job's own machines
	state map[string]string // how each machine's run ends: ok when not said
	hold  bool              // jobs stay running
	waits int               // how often the end of a running job was waited for
	check error

	checked Actor // whose rights CheckJob was last asked of
}

var (
	errGoesOn = errors.New("the run before is still going")
	errStand  = errors.New("standby")
	errAccess = errors.New("alice may not use web-1")
)

func (f *fakeJobs) CheckJob(who Actor, _ string, _ bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checked = who
	return "", f.check
}

func (f *fakeJobs) RunJob(_ context.Context, who Actor, in JobRun) (store.Job, []JobLeft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs, f.who = append(f.runs, in), append(f.who, who)
	if f.err != nil {
		return store.Job{}, nil, f.err
	}
	for _, j := range f.jobs { // as the bastion does: a delivery has one job
		if in.Trigger.Delivery != "" && j.Trigger.Delivery == in.Trigger.Delivery {
			return j, nil, nil
		}
	}
	ms := in.Machines
	if len(ms) == 0 {
		ms = f.own
	}
	j := store.Job{ID: fmt.Sprintf("j%d", len(f.jobs)+1), Schedule: "s1", State: store.JobDone, Actor: who.Name, Trigger: &in.Trigger}
	if f.hold {
		j.State = store.JobRunning
	}
	var left []JobLeft
	for _, m := range ms {
		if err := f.left[m]; err != nil {
			left = append(left, JobLeft{m, err})
			continue
		}
		st := "ok"
		if f.state[m] != "" {
			st = f.state[m]
		}
		j.Results = append(j.Results, store.JobResult{Machine: m, State: st})
	}
	if len(j.Results) == 0 {
		return store.Job{}, left, nil
	}
	f.jobs[j.ID] = j
	return j, left, nil
}

func (f *fakeJobs) FindJob(delivery string, _ time.Time) (store.Job, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, j := range f.jobs {
		if j.Trigger.Delivery == delivery {
			return j, true
		}
	}
	return store.Job{}, false
}

func (f *fakeJobs) JobEnd(_ context.Context, id string, d time.Duration) (store.Job, bool) {
	f.mu.Lock()
	j, ok := f.jobs[id]
	if ok && j.State == store.JobRunning && d > 0 {
		f.waits++
	}
	f.mu.Unlock()
	if ok && j.State == store.JobRunning && d > 0 {
		time.Sleep(time.Millisecond)
	}
	return j, ok
}

func (f *fakeJobs) JobCode(err error) string {
	switch {
	case errors.Is(err, errGoesOn):
		return "job.running"
	case errors.Is(err, errStand):
		return "ssh.standby"
	case errors.Is(err, errAccess):
		return "access.denied"
	}
	return "upstream"
}

func (f *fakeJobs) started() []JobRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.runs)
}

func (f *fakeJobs) finish() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, j := range f.jobs {
		j.State = store.JobDone
		f.jobs[id] = j
	}
}

func jobRule(name, machines string) config.Agent {
	return config.Agent{Name: name, Kind: config.RuleJob, Job: "s1", Machines: machines, SavedBy: "user:alice", Severities: []string{"critical"}}
}

func healEnv(t *testing.T, rules ...config.Agent) (*env, *fakeJobs) {
	e := newEnv(t)
	f := &fakeJobs{jobs: map[string]store.Job{}, own: []string{"web-1", "web-2"}, left: map[string]error{}, state: map[string]string{}}
	e.b.d.Jobs = f
	e.b.d.Config.Agents = rules
	for _, m := range []string{"web-1", "web-2", "db-1"} {
		if err := e.st.PutMachine(store.Machine{Name: m, Address: "192.0.2.1", User: "ops", HostKey: "ssh-ed25519 AAAA" + m}); err != nil {
			t.Fatal(err)
		}
	}
	return e, f
}

// alertsOn is a firing group whose alerts name these machines; "" names none.
func alertsOn(machines ...string) alertmanager.Webhook {
	w := hook("firing", "critical")
	for i, m := range machines {
		a := alertmanager.Alert{Status: "firing", Fingerprint: fmt.Sprint("f", i), Labels: map[string]string{"alertname": "ServiceDown", "service": "git-example-com"},
			StartsAt: time.Date(2026, 10, 30, 1, 58, 0, 0, time.UTC)}
		if m != "" {
			a.Labels["machine"] = m
		}
		w.Alerts = append(w.Alerts, a)
	}
	return w
}

func (e *env) calls(t *testing.T) []store.AgentCall {
	t.Helper()
	e.b.waitWakes()
	gs := e.st.Groups()
	if len(gs) != 1 {
		t.Fatalf("groups: %d", len(gs))
	}
	return gs[0].Agents
}

func (e *env) fire(t *testing.T, w alertmanager.Webhook) {
	t.Helper()
	if err := e.b.HandleWebhook(context.Background(), w); err != nil {
		t.Fatal(err)
	}
}

// A rule runs its job once in an incident, as the person who saved it, with the alert on its standard
// input; the run and how it went are on the alert and its timeline.
func TestRuleRunsAJobOnce(t *testing.T) {
	e, f := healEnv(t, jobRule("restart", "job"))
	e.fire(t, alertsOn(""))
	e.fire(t, alertsOn("")) // the group again, and then grown
	e.fire(t, alertsOn("", ""))
	cs := e.calls(t)
	runs := f.started()
	if len(runs) != 1 || len(cs) != 1 {
		t.Fatalf("one run: %d runs, %+v", len(runs), cs)
	}
	c := cs[0]
	if c.Hook != "restart" || c.Kind != store.KindJob || c.Status != "ok" || c.Job != "j1" || c.By != "alice" || !slices.Equal(c.Machines, []string{"web-1", "web-2"}) {
		t.Errorf("on the alert: %+v", c)
	}
	if w := f.who[0]; w.Key != "user:alice" || w.Via != ViaHealing || len(runs[0].Machines) != 0 {
		t.Errorf("as whom: %+v, on %v", w, runs[0].Machines)
	}
	if tr := runs[0].Trigger; tr.Rule != "restart" || tr.Delivery != c.Delivery || tr.Alert == "" || tr.Episode == "" {
		t.Errorf("what it says of itself: %+v", tr)
	}
	var p HookPayload
	if err := json.Unmarshal([]byte(runs[0].Stdin), &p); err != nil || p.Event != "firing" || p.Hook != "restart" || p.Alert.Title == "" || p.Delivery != c.Delivery ||
		p.Links.Page != "" || p.Hint != "" {
		t.Errorf("its input: %v %s", err, runs[0].Stdin)
	}
	tl, err := e.b.TimelineTrusted(context.Background(), TimelineQuery{Alert: tr(e), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(tl.Events, func(ev Event) bool { return ev.Kind == "job" })
	if i < 0 || tl.Events[i].Rule != "restart" || tl.Events[i].By != "alice" || tl.Events[i].Result != "ok" || tl.Events[i].Job != "j1" {
		t.Errorf("on the timeline: %+v", tl.Events)
	}

	// it resolves and fires again: another incident, another run
	resolved := hook("resolved", "critical", "f0")
	e.fire(t, resolved)
	if len(f.started()) != 1 {
		t.Error("a recovery ran it")
	}
	e.fire(t, alertsOn(""))
	if cs := e.calls(t); len(f.started()) != 2 || len(cs) != 1 || cs[0].Status != "ok" {
		t.Errorf("a new incident: %d runs, %+v", len(f.started()), cs)
	}
	rules := e.b.HealingRules("")
	if len(rules) != 1 || len(rules[0].Runs) != 2 || rules[0].Problem != nil || rules[0].SavedBy != "alice" {
		t.Errorf("the rule and its runs: %+v", rules)
	}
}

// A rule an agent saved runs as the agent, not as its person, and within the OAuth sign-in it came with; the
// alert, the rule and what is recorded name both.
func TestRuleAnAgentSaved(t *testing.T) {
	r := jobRule("restart", "job")
	r.SavedBy, r.SavedCred = "agent:claude", "grant:g1"
	e, f := healEnv(t, r)
	want := Actor{Name: "claude", Key: "agent:claude", Cred: "grant:g1", Via: ViaHealing}
	if got := e.b.savedBy(r); got != want {
		t.Errorf("an agent removed since: %+v", got)
	}
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "claude", Owner: "alice", Preset: store.PresetOwner, CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	want.Name = "alice / claude"
	if got := e.b.savedBy(r); got != want {
		t.Errorf("it runs as %+v", got)
	}
	e.fire(t, alertsOn("web-1"))
	cs := e.calls(t)
	if len(f.started()) != 1 || len(cs) != 1 || cs[0].By != want.Name || len(f.who) != 1 || f.who[0] != want {
		t.Errorf("as whom: %+v, %+v", cs, f.who)
	}
	if rules := e.b.HealingRules(""); rules[0].SavedBy != want.Name || f.checked != want {
		t.Errorf("the rule: %+v, checked as %+v", rules[0], f.checked)
	}
}

// An alert that Beacon did not judge itself, raised by an agent or posted with a token, starts no rule of any
// kind, whatever machine, service and severity it names: whoever sent it would run a job with the rights of the
// rule's owner, or have an agent woken with their words. The alert says so. A rule may take such alerts.
func TestRuleAndAlertsFromOutside(t *testing.T) {
	const ci = "ci-deploys"
	var reached atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	defer receiver.Close()
	fromCI := func(sets func(w *alertmanager.Webhook)) alertmanager.Webhook {
		w := alertsOn("web-1")
		sets(&w)
		return w
	}
	for name, w := range map[string]alertmanager.Webhook{
		"the group's label": fromCI(func(w *alertmanager.Webhook) { w.GroupLabels[router.SenderLabel] = ci }),
		"a common label":    fromCI(func(w *alertmanager.Webhook) { w.CommonLabels[router.SenderLabel] = ci }),
		"the alert's label": fromCI(func(w *alertmanager.Webhook) { w.Alerts[0].Labels[router.SenderLabel] = ci }),
	} {
		t.Run(name, func(t *testing.T) {
			own, callback := jobRule("on-its-own", "job"), config.Agent{Name: "callback", Kind: config.RuleWebhook, URL: receiver.URL, Secret: strings.Repeat("s", 32), Severities: []string{"critical"}, Resolved: true}
			workflow := config.Agent{Name: "workflow", Kind: config.RuleGitHub, API: receiver.URL, Repository: "example/ops", Workflow: "oncall.yml", Ref: "main", Secret: "t", Severities: []string{"critical"}}
			e, f := healEnv(t, jobRule("restart", "alert"), own, callback, workflow)
			e.fire(t, w)
			e.fire(t, w)
			cs := e.calls(t)
			if n := len(f.started()); n != 0 {
				t.Fatalf("a CI token started %d jobs: %+v", n, f.started())
			}
			var rules []string
			for _, c := range cs {
				if c.Status != store.CallRefused || c.Reason != reasonExternal || c.Done.IsZero() || len(c.Machines) != 0 {
					t.Errorf("on the alert: %+v", c)
				}
				rules = append(rules, c.Hook)
			}
			slices.Sort(rules)
			if !slices.Equal(rules, []string{"callback", "on-its-own", "restart", "workflow"}) { // once each
				t.Errorf("on the alert: %v", rules)
			}
			if c := cardText(e.b.card(t.Context(), ptr(e.st.Groups()[0]))); strings.Count(c, "did not run · The alert came from outside") != 4 {
				t.Errorf("the card: %s", c)
			}
			if a, _, err := e.st.AuditQuery(store.AuditFilter{Action: "healing_not_run", Limit: 10}); err != nil || len(a) != 4 {
				t.Errorf("on the log: %+v %v", a, err)
			}
			for i := range w.Alerts {
				w.Alerts[i].Status = "resolved"
			}
			w.Status = "resolved"
			e.fire(t, w) // nor is a rule told of the end of what it was not told of
			if e.b.waitWakes(); reached.Load() != 0 {
				t.Errorf("a callback or a workflow was called %d times", reached.Load())
			}
			for _, s := range e.bot.texts {
				if strings.Contains(s, "did not run") {
					t.Errorf("a token fills the chat: %s", s)
				}
			}
		})
	}
	takes := jobRule("restart", "alert")
	takes.External = true
	e, f := healEnv(t, takes)
	e.fire(t, fromCI(func(w *alertmanager.Webhook) { w.GroupLabels[router.SenderLabel] = ci }))
	if cs, runs := e.calls(t), f.started(); len(runs) != 1 || !slices.Equal(runs[0].Machines, []string{"web-1"}) || len(cs) != 1 || cs[0].Status != "ok" {
		t.Errorf("a rule that takes them: %+v %+v", runs, cs)
	}
	calls := config.Agent{Name: "callback", Kind: config.RuleWebhook, URL: receiver.URL, Secret: strings.Repeat("s", 32), Severities: []string{"critical"}, External: true}
	e, _ = healEnv(t, calls)
	e.fire(t, fromCI(func(w *alertmanager.Webhook) { w.GroupLabels[router.SenderLabel] = ci }))
	if cs := e.calls(t); len(cs) != 1 || cs[0].Status != "ok" || reached.Load() != 1 {
		t.Errorf("a callback that takes them: %+v, called %d times", cs, reached.Load())
	}
	// a call that waited while the rule stopped taking them is not made after a restart
	e.b.d.Config.Agents[0].External = false
	g := e.st.Groups()[0]
	g.Agents[0].Status, g.Agents[0].At = "pending", e.now
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	e.b.resumeWakes(t.Context())
	if cs := e.calls(t); cs[0].Status != store.CallRefused || cs[0].Reason != reasonExternal || reached.Load() != 1 {
		t.Errorf("taken up again: %+v, called %d times", cs, reached.Load())
	}
}

func ptr[T any](v T) *T { return &v }

// A rule is known by its ID and told by its name: the records keep both, so that a new name parts no rule from
// what it did, and people read what it was called.
func TestRuleWithANameOfItsOwn(t *testing.T) {
	r := jobRule("Red\u00e9marrer le paiement", "job")
	r.ID = "hr-1"
	e, f := healEnv(t, r)
	f.err = errAccess
	e.fire(t, alertsOn(""))
	if cs := e.calls(t); len(cs) != 1 || cs[0].Hook != "hr-1" || cs[0].HookName != r.Name || cs[0].Called() != r.Name {
		t.Fatalf("on the alert: %+v", cs)
	}
	if !slices.ContainsFunc(e.bot.texts, func(s string) bool { return strings.Contains(s, "Healing rule "+r.Name+" did not run") }) {
		t.Errorf("the chat was told: %v", e.bot.texts)
	}
	if !slices.ContainsFunc(e.st.AuditLog(20), func(a store.AuditEntry) bool {
		return a.Action == "healing_not_run" && strings.HasPrefix(a.Detail, `"`+r.Name+`": refused (access.denied)`)
	}) {
		t.Errorf("audited: %+v", e.st.AuditLog(20))
	}
	f.err = nil
	e.fire(t, hook("resolved", "critical", "f0"))
	e.fire(t, alertsOn(""))
	e.b.waitWakes()
	runs := f.started()
	if tr := runs[len(runs)-1].Trigger; tr.Rule != "hr-1" || tr.RuleName != r.Name {
		t.Errorf("the run says: %+v", tr)
	}
	tl, err := e.b.TimelineTrusted(context.Background(), TimelineQuery{Alert: tr(e), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(tl.Events, func(ev Event) bool { return ev.Kind == "job" }); i < 0 || tl.Events[i].Rule != "hr-1" || tl.Events[i].RuleCalled() != r.Name {
		t.Errorf("on the timeline: %+v", tl.Events)
	}
	e.b.d.Config.Agents[0].Name = "Another name"
	if rs := e.b.HealingRules(""); len(rs) != 1 || rs[0].ID != "hr-1" || rs[0].Name != "Another name" || len(rs[0].Runs) != 2 {
		t.Errorf("renamed, it has its runs: %+v", rs)
	}
	for _, name := range []string{"hr-1", "Another name"} {
		if h, ok := e.b.ruleCalled(name); !ok || h.Key() != "hr-1" {
			t.Errorf("the API's caller names it %q: %v %+v", name, ok, h)
		}
	}
	if _, ok := e.b.ruleCalled(r.Name); ok {
		t.Error("a name it had once still finds it")
	}
	if s := e.b.AlertServices(); !slices.Contains(s, "git-example-com") {
		t.Errorf("the services alerts name: %v", s)
	}
}

// A receiver that compares the payload's hook with the name a rule had goes on working when people rename it.
func TestPayloadKeepsTheRulesID(t *testing.T) {
	var mu sync.Mutex
	var got []string
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var p HookPayload
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		defer mu.Unlock()
		got = append(got, p.Event+" "+p.Hook)
	}))
	defer receiver.Close()
	rule := func(id, name string) config.Agent {
		return config.Agent{ID: id, Name: name, Kind: config.RuleWebhook, URL: receiver.URL, Secret: strings.Repeat("s", 32), Severities: []string{"critical"}}
	}
	for _, r := range []config.Agent{rule("", "oncall"), rule("oncall", "Astreinte de nuit")} { // as saved before there were IDs, and renamed
		e, _ := healEnv(t, r)
		e.fire(t, alertsOn("web-1"))
		e.b.waitWakes()
		for _, called := range []string{"oncall", r.Name} {
			if out, err := e.b.TestHook(context.Background(), Actor{Name: "alice"}, called); err != nil || !out.OK || out.Hook != "oncall" {
				t.Errorf("a test of %s: %+v %v", called, out, err)
			}
		}
	}
	if want := []string{"firing oncall", "test oncall", "test oncall", "firing oncall", "test oncall", "test oncall"}; !slices.Equal(got, want) {
		t.Errorf("the receiver got %v", got)
	}
}

func tr(e *env) string { return e.st.Groups()[0].ID }

// A rule for the alert's machine runs once on each machine a group's alerts name, as they join; an
// alert that names none, or one that is not enrolled, is on record with why.
func TestRuleOnTheAlertsMachines(t *testing.T) {
	e, f := healEnv(t, jobRule("restart", "alert"))
	e.fire(t, alertsOn("web-1", "web-2", "gone"))
	e.b.waitWakes()
	e.fire(t, alertsOn("web-1", "web-2", "gone", "db-1", ""))
	cs := e.calls(t)
	runs := f.started()
	if len(runs) != 2 || !slices.Equal(runs[0].Machines, []string{"web-1", "web-2"}) || !slices.Equal(runs[1].Machines, []string{"db-1"}) {
		t.Fatalf("runs: %+v", runs)
	}
	reasons := map[string]string{}
	for _, c := range cs {
		reasons[c.Status+" "+c.Reason] = strings.Join(c.Machines, ",")
	}
	if len(cs) != 4 || reasons["refused machine.not_found"] != "gone" || reasons["ok "] == "" {
		t.Errorf("on the alert: %+v", cs)
	}
	if _, ok := reasons["refused alert.no_machine"]; !ok {
		t.Errorf("an alert without a machine says nothing: %v", reasons)
	}
	if n := len(slices.DeleteFunc(e.st.AuditLog(20), func(a store.AuditEntry) bool { return a.Action != "healing_not_run" })); n != 2 {
		t.Errorf("audited: %d", n)
	}
	var told []string
	for _, s := range e.bot.texts {
		if strings.Contains(s, "did not run") {
			told = append(told, s)
		}
	}
	if len(told) != 1 || !strings.Contains(told[0], "not enrolled") { // an alert without a machine is no news
		t.Errorf("the chat was told: %v", told)
	}
}

// The machine of an alert: its label, a machine's own agent, else its monitor's or heartbeat's; never a
// probe's host or a location; and not one that took the name since.
func TestMachineOfAnAlert(t *testing.T) {
	e, _ := healEnv(t)
	m, _ := e.st.Machine("db-1")
	e.b.d.MonitorMachine = func(s targets.OutageScope, _ time.Time) (store.MonitorMachine, bool) {
		reg := map[string]string{"shop": m.Registration(), "old": "another"}[s.Service]
		return store.MonitorMachine{Service: s.Service, Name: "db-1", Registration: reg}, reg != ""
	}
	e.b.d.Catalog = func() *catalog.Catalog {
		return &catalog.Catalog{Heartbeats: []catalog.Heartbeat{{Name: "backup", Machine: "web-2"}, {Name: "nowhere"}}}
	}
	for _, c := range []struct {
		labels, want string
	}{
		{"machine=web-1,service=shop", "web-1"},
		{"host=web-1,job=host", "web-1"},
		{"host=web-1,job=probe", "alert.no_machine"},
		{"host=web-1,location=web-1", "alert.no_machine"},
		{"service=shop", "db-1"},
		{"monitor=shop,service=x", "db-1"},
		{"service=old", "machine.changed"},
		{"heartbeat=backup", "web-2"},
		{"heartbeat=nowhere", "alert.no_machine"},
		{"machine=$(reboot)", "alert.no_machine"},
		{"machine=nobody", "machine.not_found"},
	} {
		a := store.Alert{Labels: map[string]string{}}
		for _, kv := range strings.Split(c.labels, ",") {
			k, v, _ := strings.Cut(kv, "=")
			a.Labels[k] = v
		}
		got := e.b.machineOf(&store.Group{}, a)
		if s := got.reason; s != c.want && (s != "" || got.name != c.want) {
			t.Errorf("%s: %+v, want %s", c.labels, got, c.want)
		}
	}
}

// What did not run says why: the machine still busy, an access lost since the rule was saved; and a run
// that failed says where.
func TestRunsThatDoNotRun(t *testing.T) {
	e, f := healEnv(t, jobRule("restart", "alert"))
	f.left["web-1"] = errGoesOn
	f.state["db-1"] = "failed"
	e.fire(t, alertsOn("web-1", "web-2", "db-1"))
	cs := e.calls(t)
	if len(cs) != 2 || cs[0].Status != "failed" || !strings.HasPrefix(cs[0].Error, "1 of 2 machines; db-1") ||
		cs[1].Status != store.CallSkipped || cs[1].Reason != "job.running" || !slices.Equal(cs[1].Machines, []string{"web-1"}) || cs[1].Delivery == cs[0].Delivery {
		t.Errorf("part of it: %+v", cs)
	}

	// a Telnet device reports no exit status: its command ran to its end
	e, f = healEnv(t, jobRule("restart", "alert"))
	f.state["db-1"] = store.JobRan
	e.fire(t, alertsOn("db-1"))
	if cs := e.calls(t); len(cs) != 1 || cs[0].Status != "ok" || cs[0].Error != "" {
		t.Errorf("on a Telnet device: %+v", cs)
	}

	e, f = healEnv(t, jobRule("restart", "alert"))
	f.err = errAccess
	e.fire(t, alertsOn("web-1"))
	if cs := e.calls(t); len(cs) != 1 || cs[0].Status != store.CallRefused || cs[0].Reason != "access.denied" || cs[0].Error == "" {
		t.Errorf("refused: %+v", cs)
	}
	f.check = errAccess
	if s := e.b.StuckRules(); len(s) != 1 || s[0].Problem.Code != "access.denied" || e.b.HealingRules("")[0].Problem == nil {
		t.Errorf("a rule that cannot run: %+v", s)
	}

	e, _ = healEnv(t, jobRule("restart", "job"))
	e.b.d.Jobs = nil
	e.fire(t, alertsOn(""))
	if cs := e.calls(t); len(cs) != 1 || cs[0].Status != store.CallRefused || cs[0].Reason != "ssh.disabled" {
		t.Errorf("without the bastion: %+v", cs)
	}

	off := false
	r := jobRule("restart", "job")
	r.Enabled = &off
	other := jobRule("other", "job")
	other.Service = "shop"
	e, f = healEnv(t, r, other)
	e.fire(t, alertsOn(""))
	if cs := e.calls(t); len(cs) != 0 || len(f.started()) != 0 || len(e.b.StuckRules()) != 0 {
		t.Errorf("a rule that is off, or for another service: %+v", cs)
	}
}

// A restart finds the run it left: a job that started is followed and never started again, one that did not
// is started once while its alert fires, and a second instance that does not lead starts nothing.
func TestRunsAcrossARestart(t *testing.T) {
	ctx := context.Background()
	call := func(e *env) store.AgentCall { t.Helper(); cs := e.calls(t); return cs[len(cs)-1] }
	restart := func(e *env) { e.b.healing = nil; e.b.resumeWakes(ctx) }

	e, f := healEnv(t, jobRule("restart", "job"))
	f.err = errStand
	e.fire(t, alertsOn(""))
	if c := call(e); c.Status != "pending" {
		t.Fatalf("not the leader: %+v", c)
	}
	f.err = nil
	restart(e)
	restart(e)
	if c := call(e); c.Status != "ok" || c.Job != "j1" || len(f.jobs) != 1 {
		t.Errorf("the leader starts it, once: %+v, %d", c, len(f.jobs))
	}

	// the job had started, and its alert did not hear of it
	e, f = healEnv(t, jobRule("restart", "job"))
	e.fire(t, alertsOn(""))
	e.b.waitWakes()
	g := e.st.Groups()[0]
	g.Agents[0].Status, g.Agents[0].Job, g.Agents[0].Machines = "pending", "", nil
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	restart(e)
	if c := call(e); c.Status != "ok" || c.Job != "j1" || len(f.started()) != 1 {
		t.Errorf("it is found, not run again: %+v, %d", c, len(f.started()))
	}

	// asked for long ago, or the alert resolved meanwhile
	for want, change := range map[string]func(*store.Group){
		"job.interrupted": func(g *store.Group) { g.Agents[0].At = e.now.Add(-time.Hour) },
		"alert.resolved":  func(g *store.Group) { g.Status, g.ResolvedAt = "resolved", e.now },
	} {
		e, f = healEnv(t, jobRule("restart", "job"))
		f.err = errStand
		e.fire(t, alertsOn(""))
		e.b.waitWakes()
		g := e.st.Groups()[0]
		change(&g)
		if err := e.st.PutGroup(g); err != nil {
			t.Fatal(err)
		}
		f.err = nil
		restart(e)
		if c := call(e); c.Reason != want || len(f.started()) != 1 {
			t.Errorf("%s: %+v, %d", want, c, len(f.started()))
		}
	}

	// the rule was switched off before it could
	e, f = healEnv(t, jobRule("restart", "job"))
	f.err = errStand
	e.fire(t, alertsOn(""))
	e.b.waitWakes()
	e.b.d.Config.Agents = nil
	f.err = nil
	restart(e)
	if c := call(e); c.Reason != "rule.gone" || len(f.started()) != 1 {
		t.Errorf("a rule gone: %+v", c)
	}
}

// A run that goes on when its alert fires anew ends on the incident it was for.
func TestRunOfAnEarlierIncident(t *testing.T) {
	e, f := healEnv(t, jobRule("restart", "job"))
	f.hold = true
	e.fire(t, alertsOn(""))
	running := func() bool {
		e.b.mu.Lock()
		defer e.b.mu.Unlock()
		if e.st.Groups()[0].Agents[0].Status != store.CallRunning {
			return false
		}
		f.mu.Lock() // it waits for the job only once the call is recorded and told, which reads the clock
		defer f.mu.Unlock()
		return f.waits > 0
	}
	for limit := time.Now().Add(30 * time.Second); !running(); time.Sleep(time.Millisecond) {
		if time.Now().After(limit) {
			t.Fatal("it does not start")
		}
	}
	e.now = e.now.Add(time.Minute)
	e.fire(t, hook("resolved", "critical", "f0"))
	e.b.d.Config.Agents = nil
	e.now = e.now.Add(time.Minute)
	e.fire(t, alertsOn(""))
	f.finish()
	if cs := e.calls(t); len(cs) != 0 {
		t.Errorf("on the new incident: %+v", cs)
	}
	os, err := e.st.IncidentOutcomes(store.OutcomeFilter{Limit: 5})
	if err != nil || len(os) != 1 || len(os[0].AgentDeliveries) != 1 || os[0].AgentDeliveries[0].Status != "ok" || os[0].AgentDeliveries[0].Job != "j1" {
		t.Errorf("on the earlier one: %+v %v", os, err)
	}
}

// By hand from an alert: with the caller's own rights, on the machines they choose, once more if they like;
// the run is on the alert with their name.
func TestRunAJobByHand(t *testing.T) {
	ctx := context.Background()
	e, f := healEnv(t)
	e.fire(t, alertsOn("web-1"))
	id := tr(e)
	bob := Actor{Name: "bob", Key: "user:bob", Via: "console"}
	stale := "another"
	if _, err := e.b.RunAlertJob(ctx, bob, id, AlertJobInput{Job: "s1", Episode: &stale}); !errors.Is(err, ErrEpisodeChanged) {
		t.Errorf("another incident: %v", err)
	}
	if _, err := e.b.RunAlertJob(ctx, bob, "nope", AlertJobInput{Job: "s1"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such alert: %v", err)
	}
	if _, err := e.b.RunAlertJob(ctx, bob, id, AlertJobInput{}); !errors.Is(err, ErrBadInput) {
		t.Errorf("no job: %v", err)
	}
	j, err := e.b.RunAlertJob(ctx, bob, id, AlertJobInput{Job: "s1", Machines: []string{"web-1"}})
	if err != nil || j.ID == "" {
		t.Fatal(err)
	}
	cs := e.calls(t)
	if len(cs) != 1 || cs[0].Hook != "" || cs[0].By != "bob" || cs[0].Status != "ok" || cs[0].Job != j.ID || f.who[0].Key != "user:bob" || !strings.Contains(f.started()[0].Stdin, `"alert"`) {
		t.Errorf("on the alert: %+v", cs)
	}
	f.left["web-1"] = errGoesOn
	if _, err := e.b.RunAlertJob(ctx, bob, id, AlertJobInput{Job: "s1", Machines: []string{"web-1"}}); !errors.Is(err, errGoesOn) || len(e.calls(t)) != 1 {
		t.Errorf("while it runs: %v", err)
	}
	f.left = nil
	if j, err := e.b.RunAlertJob(ctx, bob, "", AlertJobInput{Job: "s1"}); err != nil || j.ID == "" || len(e.calls(t)) != 1 {
		t.Errorf("for no alert: %v", err)
	}
	title, detail := JobRunWords(i18n.EN, "", "bob", "Restart", "failed", []string{"web-1"}, "", "exit status 1")
	if title != "bob ran job Restart" || detail != "Failed · web-1 · exit status 1" {
		t.Errorf("in words: %q %q", title, detail)
	}
}

// What an agent saved stops with the agent, whatever its kind: neither a job nor a call goes out for a rule of
// an agent that is disabled, or a call once no credential of the agent works; the alert, the rule and the chat
// say why. A person's rule, and one nobody known saved, go on.
func TestRulesStopWithTheirAgent(t *testing.T) {
	fastRetries(t)
	hs := newHookServer(t, 202)
	callback := func(name, by string) config.Agent {
		return config.Agent{Name: name, Kind: config.RuleWebhook, URL: hs.srv.URL, Secret: hookSecret, Severities: []string{"critical"}, SavedBy: by}
	}
	job, github := jobRule("restart", "job"), callback("dispatch", "agent:claude")
	job.SavedBy = "agent:claude"
	github.Kind, github.URL, github.API, github.Repository, github.Workflow, github.Ref = config.RuleGitHub, "", hs.srv.URL, "example/ops", "oncall.yml", "main"
	e, f := healEnv(t, job, github, callback("agents", "agent:claude"), callback("persons", "user:gone"), callback("nobodys", ""))
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "claude", Owner: "alice", Preset: store.PresetOwner, CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.CreateAgentToken("claude", 24*time.Hour, "alice"); err != nil {
		t.Fatal(err)
	}
	fired := func() map[string]store.AgentCall {
		t.Helper()
		e.fire(t, hook("resolved", "critical", "f0"))
		e.fire(t, alertsOn("web-1"))
		e.b.waitWakes()
		out := map[string]store.AgentCall{}
		for _, c := range e.calls(t) {
			out[c.Hook] = c
		}
		if len(out) != 5 {
			t.Fatalf("calls: %+v", out)
		}
		return out
	}
	disable := func(off bool) {
		t.Helper()
		if _, err := e.st.UpdateAgent("claude", func(a *store.Agent) error { a.Disabled = off; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range fired() {
		if c.Status != "ok" {
			t.Errorf("%s before: %+v", name, c)
		}
	}
	jobs, calls := len(f.started()), len(hs.reqs)

	disable(true)
	got := fired()
	for _, name := range []string{"restart", "dispatch", "agents"} {
		if c := got[name]; c.Status == "ok" || c.Reason != reasonDisabled || c.Attempts != 0 {
			t.Errorf("%s of a disabled agent: %+v", name, c)
		}
	}
	for _, name := range []string{"persons", "nobodys"} {
		if c := got[name]; c.Status != "ok" || c.Reason != "" {
			t.Errorf("%s: %+v", name, c)
		}
	}
	if len(f.started()) != jobs || len(hs.reqs) != calls+2 {
		t.Errorf("%d jobs and %d calls more", len(f.started())-jobs, len(hs.reqs)-calls)
	}
	for _, r := range e.b.HealingRules("") {
		stopped := r.SavedBy == "alice / claude"
		if stopped != (r.Problem != nil) || stopped && r.Problem.Code != reasonDisabled {
			t.Errorf("%s, saved by %q: %+v", r.Name, r.SavedBy, r.Problem)
		}
	}
	if !slices.ContainsFunc(e.bot.texts, func(s string) bool {
		return strings.Contains(s, "callback agents") && strings.HasSuffix(s, "The agent that saved the rule is disabled")
	}) {
		t.Errorf("the chat: %q", e.bot.texts)
	}

	disable(false)
	if c := fired()["agents"]; c.Status != "ok" {
		t.Errorf("enabled again: %+v", c)
	}
	if _, err := e.st.UpdateAgent("claude", func(a *store.Agent) error { a.Ends = time.Now().Add(time.Hour); return nil }); err != nil {
		t.Fatal(err)
	}
	e.st.SetClock(func() time.Time { return time.Now().Add(2 * time.Hour) })
	if got := fired(); got["agents"].Reason != reasonSaverEnded || got["dispatch"].Reason != reasonSaverEnded || got["persons"].Status != "ok" {
		t.Errorf("after its end: %+v", got)
	}
}
