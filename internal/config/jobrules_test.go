package config

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// TestJobRules: a healing rule that runs a job runs with the rights of the person whose job it is, who saves
// it; nobody says so for them, and nobody else changes what it does, though anyone who may change the
// settings switches it off, keeps it while they change something else, and removes it.
func TestJobRules(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := OpenManager(st, key, Seed{}) // no public_url: a job needs none
	if err != nil {
		t.Fatal(err)
	}
	_, job, err := st.SaveJobSchedule(store.JobSchedule{Name: "Restart web", Command: "true", Machines: []string{"web-1"}, Creator: "user:alice", CreatorName: "alice"}, 0, "alice", "api", nil)
	if err != nil {
		t.Fatal(err)
	}
	save := func(by string, rules ...Agent) error {
		cfg := m.View().Settings
		cfg.Agents = rules
		_, _, err := m.Update(ctx, "someone", "api", SettingsInput{Settings: &cfg, By: by})
		return err
	}
	rules := func() []Agent { c, _ := m.Current(); return c.Agents }
	off := false
	rule := Agent{Name: "restart-web", Kind: RuleJob, Job: job.ID, SavedBy: "user:root", SavedCred: "grant:other"}

	if err := save("", rule); err == nil || !strings.Contains(err.Error(), "by the person or the agent whose job it is") {
		t.Errorf("a token, an import or the command line adds one: %v", err)
	}
	if err := save("user:bob", rule); err == nil || !strings.Contains(err.Error(), "you have no saved job") {
		t.Errorf("a rule for another person's job: %v", err)
	}
	if err := save("user:alice", rule); err != nil {
		t.Fatal(err)
	}
	if r := rules()[0]; r.SavedBy != "user:alice" || r.SavedCred != "" || r.Machines != OnJobMachines || !r.On() || r.ResolvedAfter != nil || r.Severities[0] != "critical" {
		t.Errorf("saved: %+v", r)
	}
	switched := rule
	switched.Enabled, switched.SavedBy = &off, "user:bob"
	if err := save("user:bob", switched); err != nil || rules()[0].On() || rules()[0].SavedBy != "user:alice" {
		t.Errorf("another person switches it off, and it stays alice's: %v %+v", err, rules()[0])
	}
	outside := rule
	outside.External = true
	for _, by := range []string{"user:bob", ""} {
		if err := save(by, outside); err == nil {
			t.Errorf("%q lets the alerts of a token start alice's job", by)
		}
	}
	if err := save("user:alice", outside); err != nil || !rules()[0].External {
		t.Errorf("alice lets them: %v %+v", err, rules()[0])
	}
	if err := save("user:alice", rule); err != nil || rules()[0].External {
		t.Errorf("and no longer: %v %+v", err, rules()[0])
	}
	wider := rule
	wider.Severities = []string{"critical", "warning"}
	if err := save("user:bob", wider); err == nil {
		t.Error("another person has alice's job run for more alerts")
	}
	if _, err := st.DeleteJobSchedule(job.ID, "alice", "api", func(_, _ *store.JobSchedule) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := save("", rule); err != nil {
		t.Errorf("its job gone, the settings are still saved, by an import too: %v", err)
	}
	if err := save("", Agent{Name: "x", Kind: RuleWebhook, URL: "https://example.com/", External: true}); err == nil || !strings.Contains(err.Error(), "external is for kind job") {
		t.Errorf("a callback takes them anyway: %v", err)
	}
	hook := Agent{Name: "restart-web", Kind: RuleWebhook, URL: "https://example.com/", Job: job.ID}
	if err := save("user:alice", hook); err == nil || !strings.Contains(err.Error(), "job and machines are for kind job") {
		t.Errorf("a callback with a job: %v", err)
	}
	if err := save("user:alice", Agent{Name: "x", Kind: RuleJob, Job: job.ID, URL: "https://example.com/", Resolved: true, Machines: "all"}); err == nil {
		t.Error("a job with an address, for a machine it cannot name")
	}
	if err := save(""); err != nil || len(rules()) != 0 {
		t.Errorf("removed: %v", err)
	}
}

// agentRulesEnv has the settings with alice, an owner, and what makes an agent of hers and a saved job of
// whoever its key names.
func agentRulesEnv(t *testing.T) (m *Manager, st *store.Store, agent func(name string), job func(creator string) string) {
	t.Helper()
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	if m, err = OpenManager(st, key, Seed{}); err != nil {
		t.Fatal(err)
	}
	code, _, err := st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	agent = func(name string) {
		t.Helper()
		if _, err := st.CreateAgent(store.Agent{Name: name, Owner: "alice", Preset: store.PresetOwner, CreatedBy: "alice"}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.CreateAgentToken(name, time.Hour, "alice"); err != nil {
			t.Fatal(err)
		}
	}
	job = func(creator string) string {
		t.Helper()
		_, j, err := st.SaveJobSchedule(store.JobSchedule{Name: "Restart " + creator, Command: "true", Machines: []string{"web-1"}, Creator: creator, CreatorName: creator}, 0, "alice", "api", nil)
		if err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	agent("claude")
	agent("other")
	return m, st, agent, job
}

// TestAgentsJobRules: an agent saves rules as its person does, for its own jobs and its person's, and the
// rule runs as the agent, within the OAuth sign-in it came with. Nobody saves one for another person's job,
// and no person one for a job an agent may change, which would run the agent's command as the person. Once
// the agent is removed its rules are off and nobody's, whoever is made under its name.
func TestAgentsJobRules(t *testing.T) {
	m, st, agent, job := agentRulesEnv(t)
	ctx := context.Background()
	hers, own, others, bobs := job("user:alice"), job("agent:claude"), job("agent:other"), job("user:bob")
	save := func(by, cred string, rules ...Agent) error {
		cfg := m.View().Settings
		cfg.Agents = rules
		_, _, err := m.Update(ctx, "someone", "api", SettingsInput{Settings: &cfg, By: by, ByCred: cred})
		return err
	}
	rule := func(job string) Agent {
		return Agent{Name: "restart-web", Kind: RuleJob, Job: job, SavedBy: "user:alice"}
	}
	for what, c := range map[string]struct{ by, job string }{
		"another person's job, by an agent":   {"agent:claude", bobs},
		"another agent's job, by an agent":    {"agent:claude", others},
		"her agent's job, by a person":        {"user:alice", own},
		"a job, by an agent there is not":     {"agent:nobody", hers},
		"a job of nobody's, by an agent":      {"agent:claude", job("removed")},
		"her person's job, by another person": {"user:bob", hers},
	} {
		if err := save(c.by, "token:t", rule(c.job)); err == nil || !strings.Contains(err.Error(), "you have no saved job") {
			t.Errorf("%s: %v", what, err)
		}
	}
	first := func() Agent { c, _ := m.Current(); return c.Agents[0] }
	for _, j := range []string{hers, own} {
		if err := save("agent:claude", "token:t", rule(j)); err != nil || first().SavedBy != "agent:claude" || first().SavedCred != "" {
			t.Errorf("job %s by the agent: %v %+v", j, err, first())
		}
	}
	warnings := rule(hers)
	warnings.Severities = []string{"warning"}
	if err := save("agent:claude", "grant:g1", warnings); err != nil || first().SavedCred != "grant:g1" {
		t.Fatalf("signed in through OAuth: %v %+v", err, first())
	}
	if err := save("agent:other", "token:t", warnings); err != nil || first().SavedBy != "agent:claude" || first().SavedCred != "grant:g1" {
		t.Errorf("kept by another agent's save: %v %+v", err, first())
	}
	if err := save("user:alice", "", rule(hers)); err != nil || first().SavedBy != "user:alice" || first().SavedCred != "" {
		t.Errorf("alice changes what it does, and it is hers: %v %+v", err, first())
	}

	// her rule is hers whoever saves the settings, and one an agent switches on runs as the agent, if its job
	// is the agent's to run
	off := false
	hersOff := rule(hers)
	hersOff.Enabled = &off
	byAgent := func(by, cred string, r Agent) error {
		cfg := m.View().Settings
		cfg.Agents = []Agent{r}
		_, _, err := m.Update(ctx, "someone", "api", SettingsInput{Settings: &cfg, By: by, ByCred: cred, ByAgent: true})
		return err
	}
	if err := byAgent("agent:claude", "token:t", rule(hers)); err != nil || first().SavedBy != "user:alice" {
		t.Errorf("an agent saves the settings, her rule being on: %v %+v", err, first())
	}
	if err := byAgent("", "", hersOff); err != nil || first().On() || first().SavedBy != "user:alice" {
		t.Errorf("an agent that runs no jobs switches her rule off: %v %+v", err, first())
	}
	if err := byAgent("", "", rule(hers)); err == nil || first().On() {
		t.Errorf("an agent that runs no jobs switches it on: %v %+v", err, first())
	}
	if err := byAgent("agent:claude", "grant:g1", rule(hers)); err != nil || first().SavedBy != "agent:claude" || first().SavedCred != "grant:g1" {
		t.Errorf("an agent switches it on, and it runs as the agent: %v %+v", err, first())
	}
	bobsOff := rule(bobs)
	bobsOff.Enabled = &off
	if err := save("user:bob", "", rule(bobs)); err != nil {
		t.Fatal(err)
	}
	if err := byAgent("agent:claude", "token:t", bobsOff); err != nil || first().SavedBy != "user:bob" {
		t.Errorf("an agent switches another person's rule off: %v %+v", err, first())
	}
	if err := byAgent("agent:claude", "token:t", rule(bobs)); err == nil || first().On() {
		t.Errorf("an agent switches another person's rule on: %v %+v", err, first())
	}
	if err := save("user:alice", "", rule(bobs)); err != nil || !first().On() || first().SavedBy != "user:bob" {
		t.Errorf("a person switches it on, and it stays bob's: %v %+v", err, first())
	}

	if err := save("agent:claude", "grant:g1", warnings); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteAgent("claude"); err != nil {
		t.Fatal(err)
	}
	nobodys := func(when string) {
		t.Helper()
		if a := first(); a.On() || a.SavedBy != "" || a.SavedCred != "" || a.Job != hers {
			t.Errorf("%s: %+v", when, a)
		}
	}
	nobodys("its agent is removed")
	agent("claude")
	nobodys("another agent of the name is made")
	if err := save("", "", first()); err != nil {
		t.Errorf("the settings are saved with it, by a token too: %v", err)
	}
	nobodys("the settings are saved")
	on := first()
	on.Enabled = nil
	if err := save("user:bob", "", on); err == nil {
		t.Error("someone whose job it is not switches it on")
	}
	if err := save("user:alice", "", on); err != nil || !first().On() || first().SavedBy != "user:alice" {
		t.Errorf("alice switches it on, and it is hers: %v %+v", err, first())
	}
}

// TestAgentJobRules: an agent saves a rule for a job of its own, and one for its owner's, and either runs as
// the agent, never with the owner's rights; its owner saves none for the agent's. The rule keeps the OAuth
// sign-in it came through, and one that does not say what it came with is refused.
func TestAgentJobRules(t *testing.T) {
	m, st, _, job := agentRulesEnv(t)
	alices, claudes := job("user:alice"), job("agent:claude")
	save := func(by, cred string, rules ...Agent) ([]Agent, error) {
		cfg := m.View().Settings
		cfg.Agents = rules
		_, _, err := m.Update(context.Background(), "someone", "api", SettingsInput{Settings: &cfg, By: by, ByCred: cred})
		c, _ := m.Current()
		return c.Agents, err
	}
	rule := func(job string) Agent {
		return Agent{Name: "restart-web", Kind: RuleJob, Job: job, SavedBy: "user:alice", SavedCred: "grant:made-up"}
	}
	for what, c := range map[string][3]string{
		"an owner their agent's job":                 {"user:alice", "", claudes},
		"another agent":                              {"agent:other", "token:t", claudes},
		"an agent through who knows what":            {"agent:claude", "", claudes},
		"an agent through what holds it to a grant":  {"agent:claude", "key:SHA256:x", claudes},
		"an agent its owner's, through who knows it": {"agent:claude", "", alices},
	} {
		if _, err := save(c[0], c[1], rule(c[2])); err == nil {
			t.Errorf("%s: saved", what)
		}
	}
	for what, j := range map[string]string{"its own job": claudes, "its owner's job": alices} {
		got, err := save("agent:claude", "token:t", rule(j))
		if err != nil || got[0].SavedBy != "agent:claude" || got[0].SavedCred != "" {
			t.Fatalf("an agent %s: %+v %v", what, got, err)
		}
	}
	wider := rule(claudes)
	wider.Severities = []string{"critical", "warning"}
	got, err := save("agent:claude", "grant:g1", wider)
	if err != nil || got[0].SavedCred != "grant:g1" {
		t.Errorf("through an OAuth sign-in: %+v %v", got, err)
	}
	off := false
	wider.Enabled = &off
	if got, err = save("user:bob", "", wider); err != nil || got[0].On() || got[0].SavedBy != "agent:claude" || got[0].SavedCred != "grant:g1" {
		t.Errorf("switched off by another, it stays the agent's through that sign-in: %+v %v", got, err)
	}

	// a token that a sign-in gave the agent is held to that sign-in, and so is what is saved with it
	in, err := st.CreateGrant(store.Grant{Agent: "claude", Client: "c", ClientName: "C", Preset: store.PresetOwner, MachineAccess: store.AllAccess(), Expires: time.Now().Add(time.Hour)}, false)
	if err != nil {
		t.Fatal(err)
	}
	_, minted, err := st.CreateAgentTokenRecorded("claude", 24*time.Hour, "test", "grant:"+in.Grant.ID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	wider = rule(claudes)
	if got, err = save("agent:claude", "token:"+minted.Name, wider); err != nil || got[0].SavedCred != "grant:"+in.Grant.ID {
		t.Errorf("with a token of a sign-in: %+v %v", got, err)
	}
}

func TestRuleChangesInTheAuditLog(t *testing.T) {
	off, hook := false, func(name, url string, on *bool) Agent {
		return Agent{Name: name, Kind: RuleWebhook, URL: url, Enabled: on}
	}
	got := ruleChanges(
		[]Agent{hook("kept", "https://example.com/a", nil), hook("moved", "https://example.com/a", nil), hook("paused", "https://example.com/a", nil), hook("resumed", "https://example.com/a", &off), hook("gone", "https://example.com/a", nil)},
		[]Agent{hook("kept", "https://example.com/a", nil), hook("moved", "https://example.com/b", nil), hook("paused", "https://example.com/a", &off), hook("resumed", "https://example.com/a", nil), hook("new", "https://example.com/a", nil)},
	)
	want := []string{`healing rule "moved" changed`, `healing rule "paused" switched off`, `healing rule "resumed" switched on`, `healing rule "new" added`, `healing rule "gone" removed`}
	if !slices.Equal(got, want) {
		t.Errorf("changes: %q", got)
	}
	if d := buildAuditDetail(true, nil, want[:1], "a note"); d != `settings; healing rule "moved" changed: a note` {
		t.Errorf("detail: %q", d)
	}
}

// TestRuleSecretsStayWithTheirAddress: a rule's headers and a workflow's token go only where they were saved to
// go. A change of the address, or of the rule's kind, gives them again; the signing secret, which is never
// sent, stays.
func TestRuleSecretsStayWithTheirAddress(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := OpenManager(st, key, Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	save := func(up map[string]AgentSecretUpdate, rules ...Agent) error {
		cfg := m.View().Settings
		cfg.Agents = rules
		_, _, err := m.Update(ctx, "someone", "api", SettingsInput{Settings: &cfg, Secrets: &SecretUpdates{AgentSecrets: up}})
		return err
	}
	signing, token, header := strings.Repeat("s", 32), "ghp-token-of-the-owner", "Authorization: Bearer kept-here"
	hook := Agent{Name: "hook", Kind: RuleWebhook, URL: "https://agents.example.com/hook"}
	signed := Agent{Name: "signed", Kind: RuleWebhook, URL: "https://agents.example.com/hook"}
	flow := Agent{Name: "flow", Kind: RuleGitHub, Repository: "example/ops", Workflow: "oncall.yml"}
	if err := save(map[string]AgentSecretUpdate{"hook": {Secret: &signing, Headers: &header}, "signed": {Secret: &signing}, "flow": {Secret: &token}}, hook, signed, flow); err != nil {
		t.Fatal(err)
	}
	with := func(a Agent, f func(*Agent)) Agent { f(&a); return a }
	elsewhere := func(a *Agent) {
		a.URL, a.API = "", "https://elsewhere.example.net"
		a.Repository, a.Workflow = "example/ops", "oncall.yml"
	}
	for name, c := range map[string]struct {
		rules []Agent
		says  string
	}{
		"the address of a rule with headers": {[]Agent{with(hook, func(a *Agent) { a.URL = "https://elsewhere.example.net/" }), signed, flow}, "agents.hook.headers: the destination changed"},
		"with a new name":                    {[]Agent{with(hook, func(a *Agent) { a.ID, a.Name, a.URL = "hook", "Another", "https://elsewhere.example.net/" }), signed, flow}, "agents.Another.headers: the destination changed"},
		"the API of a workflow":              {[]Agent{hook, signed, with(flow, func(a *Agent) { a.API = "https://elsewhere.example.net" })}, "agents.flow.secret: the destination changed"},
		"a callback made a workflow":         {[]Agent{hook, with(signed, func(a *Agent) { a.Kind = RuleGitHub; elsewhere(a) }), flow}, "agents.signed.secret: the destination changed"},
	} {
		if err := save(nil, c.rules...); err == nil || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), "kept-here") || strings.Contains(err.Error(), token) {
			t.Errorf("%s changes and takes its secrets along: %v", name, err)
		}
	}
	if err := save(nil, with(hook, func(a *Agent) { a.URL = "https://agents.example.com/another-path" }), signed, flow); err != nil {
		t.Errorf("another path of the same address asks for the headers: %v", err)
	}
	if err := save(nil, hook, with(signed, func(a *Agent) { a.URL = "https://elsewhere.example.net/" }), with(flow, func(a *Agent) { a.API, a.Ref = "https://api.github.com", "stable" })); err != nil {
		t.Errorf("a rule that only signs moves, and the default API is no other address: %v", err)
	}
	moved := with(hook, func(a *Agent) { a.URL = "https://elsewhere.example.net/" })
	other := "Authorization: Bearer for-there"
	if err := save(map[string]AgentSecretUpdate{"hook": {Headers: &other}}, moved, signed, flow); err != nil {
		t.Errorf("with its headers given again: %v", err)
	}
	c, _ := m.Current()
	if c.Agents[0].Headers["Authorization"] != "Bearer for-there" || c.Agents[0].Secret != signing || c.Agents[2].Secret != token {
		t.Errorf("saved: %+v", c.Agents)
	}
	if err := save(map[string]AgentSecretUpdate{"flow": {Secret: &token}}, moved, signed, with(flow, func(a *Agent) { a.API = "https://github.example.com/api/v3" })); err != nil {
		t.Errorf("with its token given again: %v", err)
	}
}

// TestRuleNames: a rule has a name for people and an ID that keeps its secrets and its records together when
// the name changes. One saved without an ID, as before there were two, has its name for one when it can.
func TestRuleNames(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	key, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := OpenManager(st, key, Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	secret := func(s string) AgentSecretUpdate { s = strings.Repeat(s, 32); return AgentSecretUpdate{Secret: &s} }
	hook := func(id, name string) Agent {
		return Agent{ID: id, Name: name, Kind: RuleWebhook, URL: "https://example.com/hook"}
	}
	save := func(up map[string]AgentSecretUpdate, rules ...Agent) []Agent {
		t.Helper()
		cfg := m.View().Settings
		cfg.Agents = rules
		if _, _, err := m.Update(ctx, "someone", "api", SettingsInput{Settings: &cfg, Secrets: &SecretUpdates{AgentSecrets: up}}); err != nil {
			t.Fatal(err)
		}
		c, _ := m.Current()
		return c.Agents
	}

	got := save(map[string]AgentSecretUpdate{"oncall": secret("a"), "Redémarrer le paiement": secret("b")}, hook("", "oncall"), hook("", " Redémarrer le paiement "))
	made := got[1].ID
	if got[0].ID != "oncall" || !agentIDRe.MatchString(made) || !strings.HasPrefix(made, "hr-") || got[1].Name != "Redémarrer le paiement" || got[0].Secret[0] != 'a' || got[1].Secret[0] != 'b' {
		t.Fatalf("saved: %+v", got)
	}
	if s := m.View().Configured.AgentSecrets; !s["oncall"].HasSecret || !s[made].HasSecret {
		t.Errorf("the secrets are by ID: %+v", s)
	}
	got = save(nil, hook("oncall", "Astreinte de nuit"), hook("", "Redémarrer le paiement")) // one is renamed; a script writes the other by its name
	if got[0].Secret[0] != 'a' || got[1].ID != made || got[1].Secret[0] != 'b' {
		t.Errorf("a new name keeps the secret, and so does a list of names: %+v", got)
	}
	got = save(map[string]AgentSecretUpdate{"oncall": secret("c")}, hook("", "oncall"), hook(made, "Redémarrer le paiement")) // as before there were IDs
	if got[0].ID != "oncall" || got[0].Name != "oncall" || got[0].Secret[0] != 'c' {
		t.Errorf("a list by the names of old: %+v", got)
	}
	cfg := m.View().Settings
	cfg.Agents = []Agent{hook("oncall", "Astreinte de nuit"), hook("", "oncall")}
	if _, _, err := m.Update(ctx, "someone", "api", SettingsInput{Settings: &cfg}); err == nil || !strings.Contains(err.Error(), "agents.oncall: another rule has the id oncall") {
		t.Errorf("a name that is another rule's ID: %v", err)
	}
	if err := m.Reload(); err != nil {
		t.Fatal(err)
	}
	if c, _ := m.Current(); c.Agents[1].ID != made || c.Agents[1].Secret[0] != 'b' {
		t.Errorf("read again: %+v", c.Agents)
	}
	if d := st.AuditLog(3); !strings.Contains(d[1].Detail+d[0].Detail+d[2].Detail, `healing rule "oncall" renamed "Astreinte de nuit"`) {
		t.Errorf("the log: %+v", d)
	}
}

// TestCallRules: a rule that calls out keeps who saved it last, as one that runs a job does, though it needs
// none: who changes something else leaves it as it was, one that nobody known saved stays so, and one whose
// agent is gone is off until somebody switches it on.
func TestCallRules(t *testing.T) {
	m, _, _, _ := agentRulesEnv(t)
	secret, off := strings.Repeat("s", 32), false
	save := func(by, cred string, secrets map[string]AgentSecretUpdate, rules ...Agent) error {
		cfg := m.View().Settings
		cfg.Agents, cfg.PublicURL = rules, "https://beacon.example.com"
		_, _, err := m.Update(t.Context(), "someone", "api", SettingsInput{Settings: &cfg, By: by, ByCred: cred, ByAgent: strings.HasPrefix(by, "agent:"), NoJobs: true,
			Secrets: &SecretUpdates{AgentSecrets: secrets}})
		return err
	}
	saver := func() string {
		c, _ := m.Current()
		if len(c.Agents) != 1 {
			t.Fatalf("rules: %+v", c.Agents)
		}
		return strings.TrimSuffix(c.Agents[0].SavedBy+" "+c.Agents[0].SavedCred, " ")
	}
	given := map[string]AgentSecretUpdate{"oncall": {Secret: &secret}}
	rule := Agent{Name: "oncall", Kind: RuleWebhook, URL: "https://agent.example.com/hook", SavedBy: "user:root", SavedCred: "grant:other"}

	if err := save("", "", given, rule); err != nil || saver() != "" {
		t.Fatalf("a token of its own saves one, and says it is root's: %v %q", err, saver())
	}
	if err := save("agent:claude", "grant:g1", nil, rule); err != nil || saver() != "" {
		t.Errorf("an agent changes something else: %v %q", err, saver())
	}
	warnings, switched := rule, rule
	warnings.Severities = []string{"warning"}
	if err := save("agent:claude", "grant:g1", nil, warnings); err != nil || saver() != "agent:claude grant:g1" {
		t.Errorf("an agent changes what it does: %v %q", err, saver())
	}
	if m.View().Settings.Agents[0].SavedCred != "" {
		t.Error("the view shows the sign-in")
	}
	if err := save("user:alice", "", nil, rule); err != nil || saver() != "user:alice" {
		t.Errorf("a person does: %v %q", err, saver())
	}
	if err := save("agent:other", "token:t", given, rule); err != nil || saver() != "agent:other" {
		t.Errorf("an agent gives it a secret: %v %q", err, saver())
	}
	switched.Enabled = &off
	if err := save("user:alice", "", nil, switched); err != nil || saver() != "agent:other" {
		t.Errorf("a person switches it off: %v %q", err, saver())
	}
	if err := save("user:alice", "", nil, rule); err != nil || saver() != "user:alice" {
		t.Errorf("and on: %v %q", err, saver())
	}
	if err := save("agent:claude", "", nil, warnings); err == nil || saver() != "user:alice" {
		t.Errorf("an agent that does not say what it came with: %v %q", err, saver())
	}
	warnings.Reporter = "agent:other"
	if err := save("agent:claude", "token:t", nil, warnings); err != nil || saver() != "agent:claude" {
		t.Fatalf("claude: %v %q", err, saver())
	}
	if err := m.takeOut([]store.Name{{Kind: store.NameAgent, Name: "other"}}); err != nil || saver() != "agent:claude" || m.View().Settings.Agents[0].Reporter != "" {
		t.Fatalf("who reports its runs is gone: %v %q", err, saver())
	}
	if err := m.takeOut([]store.Name{{Kind: store.NameAgent, Name: "claude"}}); err != nil {
		t.Fatal(err)
	}
	if c, _ := m.Current(); c.Agents[0].On() || saver() != "" {
		t.Errorf("its agent is gone: %+v", c.Agents[0])
	}
	if err := save("user:alice", "", nil, warnings); err != nil || saver() != "user:alice" {
		t.Errorf("switched on again: %v %q", err, saver())
	}
}
