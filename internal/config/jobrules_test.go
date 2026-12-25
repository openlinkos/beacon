package config

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	rule := Agent{Name: "restart-web", Kind: RuleJob, Job: job.ID, SavedBy: "user:root"}

	if err := save("", rule); err == nil || !strings.Contains(err.Error(), "by the person or the agent whose job it is") {
		t.Errorf("a token, an import or the command line adds one: %v", err)
	}
	if err := save("user:bob", rule); err == nil || !strings.Contains(err.Error(), "you have no saved job") {
		t.Errorf("a rule for another person's job: %v", err)
	}
	if err := save("user:alice", rule); err != nil {
		t.Fatal(err)
	}
	if r := rules()[0]; r.SavedBy != "user:alice" || r.Machines != OnJobMachines || !r.On() || r.ResolvedAfter != nil || r.Severities[0] != "critical" {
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

// TestAgentJobRules: an agent saves a rule for a job of its own, never for its owner's, which would then run
// with the owner's rights, nor its owner one for the agent's; the rule keeps the OAuth sign-in it came
// through, and one that does not say what it came with is refused.
func TestAgentJobRules(t *testing.T) {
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
	m, err := OpenManager(st, key, Seed{})
	if err != nil {
		t.Fatal(err)
	}
	job := func(creator string) string {
		_, j, err := st.SaveJobSchedule(store.JobSchedule{Name: "Restart web", Command: "true", Machines: []string{"web-1"}, Creator: creator, CreatorName: creator}, 0, "alice", "api", nil)
		if err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	alices, claudes := job("user:alice"), job("agent:claude")
	save := func(by, cred string, rules ...Agent) ([]Agent, error) {
		cfg := m.View().Settings
		cfg.Agents = rules
		_, _, err := m.Update(ctx, "someone", "api", SettingsInput{Settings: &cfg, By: by, ByCred: cred})
		c, _ := m.Current()
		return c.Agents, err
	}
	rule := func(job string) Agent {
		return Agent{Name: "restart-web", Kind: RuleJob, Job: job, SavedBy: "user:alice", SavedCred: "grant:made-up"}
	}
	for what, c := range map[string][3]string{
		"an agent its owner's job":        {"agent:claude", "token:t", alices},
		"an owner their agent's job":      {"user:alice", "", claudes},
		"another agent":                   {"agent:codex", "token:t", claudes},
		"an agent through who knows what": {"agent:claude", "", claudes},
	} {
		if _, err := save(c[0], c[1], rule(c[2])); err == nil {
			t.Errorf("%s: saved", what)
		}
	}
	got, err := save("agent:claude", "token:t", rule(claudes))
	if err != nil || got[0].SavedBy != "agent:claude" || got[0].SavedCred != "" {
		t.Fatalf("an agent its own job: %+v %v", got, err)
	}
	wider := rule(claudes)
	wider.Severities = []string{"critical", "warning"}
	if got, err = save("agent:claude", "grant:g1", wider); err != nil || got[0].SavedCred != "grant:g1" {
		t.Errorf("through an OAuth sign-in: %+v %v", got, err)
	}
	off := false
	wider.Enabled = &off
	if got, err = save("user:bob", "", wider); err != nil || got[0].On() || got[0].SavedBy != "agent:claude" || got[0].SavedCred != "grant:g1" {
		t.Errorf("switched off by another, it stays the agent's through that sign-in: %+v %v", got, err)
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
