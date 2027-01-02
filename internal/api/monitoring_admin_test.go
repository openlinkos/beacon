package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// monitoringEnv is Beacon with its settings, notification channels, mailer and bastion, alice an owner, bob
// a member, and the agents of adminAgents; the healing rules saved are the bridge's at once.
type monitoringEnv struct {
	e                              *testutil.Env
	c                              client
	mgr                            *config.Manager
	gate                           *sshgate.Gate
	owner, custom, without, fallen string
}

func newMonitoringEnv(t *testing.T) monitoringEnv {
	t.Helper()
	key := bytes.Repeat([]byte{0x5a}, 32)
	var env monitoringEnv
	var cfg *config.Config
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		var err error
		if env.gate, err = sshgate.New(sshgate.Deps{Store: d.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: filepath.Join(t.TempDir(), "rec"), Lang: i18n.EN, Log: slog.Default()}); err != nil {
			t.Fatal(err)
		}
		d.Jobs, cfg = AlertJobs(env.gate), d.Config
	})
	mgr, err := config.OpenManager(e.Store, key, config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	mgr.OnChange(func(c *config.Config) { cfg.Agents = c.Agents })
	ch, err := channels.New(channels.Deps{Store: e.Store, Bridge: e.Bridge, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.New(mail.Deps{Store: e.Store, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	api := &Server{Bridge: e.Bridge, SSH: env.gate, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Settings: mgr, Channels: ch, Mail: m}
	api.Console = cookieConsole{api}
	api.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	people(t, e)
	env.e, env.c, env.mgr = e, client{t, srv}, mgr
	env.owner, env.custom, env.without, env.fallen = adminAgents(t, e)
	return env
}

// agent makes an agent of alice's with these scopes, and answers its token.
func (env monitoringEnv) agent(t *testing.T, name string, scopes ...string) string {
	t.Helper()
	out, err := env.e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: name, Owner: "alice",
		Preset: store.PresetCustom, Scopes: scopes, Machines: store.AllAccess(), TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return out.Secret
}

// TestMonitoringRoutesByPermission: notification channels, notification and healing rules and the system's
// settings answer an agent of an owner's with the owner preset as they answer the owner, and refuse an
// operator's preset, and the owner preset of someone who is an operator now. A custom agent with the scopes
// has monitoring's settings, not those with which it could become its owner. No answer and no line of the
// operation log holds a secret, whoever asks.
func TestMonitoringRoutesByPermission(t *testing.T) {
	t.Parallel()
	env := newMonitoringEnv(t)
	e, c := env.e, env.c
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"code":200}`)) }))
	t.Cleanup(receiver.Close)
	const secret = "marker-never-shown"
	channel := `"type": "webhook", "secrets": {"url": "` + receiver.URL + `/` + secret + `", "signing_secret": "` + secret + `-signs"}`
	hook := `{"settings": {"agents": [{"name": "wake", "kind": "webhook", "url": "` + receiver.URL + `/hook"}]},
		"secrets": {"agent_secrets": {"wake": {"secret": "` + secret + secret + `", "headers": "Authorization: Bearer ` + secret + `"}}}}`

	var answers strings.Builder
	do := func(route, token, body string) (int, map[string]any) {
		method, path, _ := strings.Cut(route, " ")
		code, out := c.do(method, path, token, body)
		answers.WriteString(jsonOf(out) + "\n")
		return code, out
	}
	for _, r := range []struct {
		route, body string
		want        int
		system      bool // the system's, which a custom agent does not change
	}{
		{"POST /api/v1/notification-channels", `{"name": "Ops", ` + channel + `}`, 201, false},
		{"PUT /api/v1/notification-channels/ops", `{"name": "Ops", "default": true}`, 200, false},
		{"POST /api/v1/notification-channels/ops/test", "", 200, false},
		{"POST /api/v1/notification-channels/test", `{` + channel + `}`, 200, false},
		{"POST /api/v1/notification-channels/preview", `{"title_template": "{status}: {monitor}"}`, 200, false},
		{"DELETE /api/v1/notification-channels/ops", "", 204, false},
		{"GET /api/v1/settings", "", 200, false},
		{"GET /api/v1/settings/security", "", 200, false},
		{"GET /api/v1/settings/alerting", "", 200, false},
		{"GET /api/v1/healing-rules", "", 200, false},
		{"PATCH /api/v1/settings/alerting", `{"settings": {"ack_ttl": "2h"}, "secrets": {"bark_url": "` + receiver.URL + `/` + secret + `"}}`, 200, false},
		{"POST /api/v1/settings/alerting/test", `{"channel": "bark"}`, 200, false},
		{"PATCH /api/v1/settings/alerting", hook, 200, false},
		{"POST /api/v1/agent-hooks/wake/test", "", 200, false},
		{"PATCH /api/v1/settings/probe", `{"settings": {"builtin_probe": {"enabled": false}}}`, 200, false},
		{"PATCH /api/v1/settings/general", `{"settings": {"language": "en"}, "secrets": {"healthchecks_bridge_url": "https://hc-ping.example.com/` + secret + `"}}`, 200, true},
		{"PATCH /api/v1/settings/email", `{"settings": {"email": {"host": "smtp.example.com", "username": "beacon", "from": "beacon@example.com"}}, "secrets": {"email_password": "` + secret + `"}}`, 200, true},
		{"PATCH /api/v1/settings/security", `{"settings": {"security": {}}}`, 200, true},
		{"PATCH /api/v1/settings/vault", `{"secrets": {"hibp_api_key": "` + secret + `"}}`, 200, true},
		{"PATCH /api/v1/settings/storage", `{"settings": {"victoriametrics": {"username": "beacon"}}, "secrets": {"victoriametrics_password": "` + secret + `"}}`, 200, true},
		{"PUT /api/v1/settings", `{"secrets": {"bark_url": "` + receiver.URL + `/` + secret + `"}}`, 200, true},
	} {
		refused := map[string]string{"an operator preset": env.without, "of a former owner": env.fallen}
		if r.system {
			refused["custom"] = env.custom
		}
		for who, token := range refused {
			if code, out := do(r.route, token, r.body); code != http.StatusForbidden || out["code"] != "auth.scope" {
				t.Errorf("%s, %s: %d %v", r.route, who, code, out)
			}
		}
		if code, out := do(r.route, env.owner, r.body); code != r.want {
			t.Errorf("%s: %d %v", r.route, code, out)
		}
	}
	if v := env.mgr.View(); v.Settings.AckTTL.D() != 2*time.Hour || v.Settings.Language != "en" || !v.Configured.Bark {
		t.Errorf("the settings: %+v", v)
	}

	// a custom agent with the scopes: channels and monitoring's settings
	for _, r := range []struct{ route, body string }{
		{"POST /api/v1/notification-channels", `{"name": "Night", ` + channel + `}`},
		{"PATCH /api/v1/settings/alerting", `{"settings": {"ack_ttl": "3h"}}`},
		{"PATCH /api/v1/settings/probe", `{"settings": {"builtin_probe": {"enabled": false}}}`},
		{"GET /api/v1/settings", ""},
	} {
		if code, out := do(r.route, env.custom, r.body); code != 200 && code != 201 {
			t.Errorf("custom, %s: %d %v", r.route, code, out)
		}
	}
	// one scope of the two changes channels, or nothing; it reads the settings
	config, accounts := env.agent(t, "config-only", "status:read", "config:write"), env.agent(t, "accounts-only", "status:read", "accounts:write")
	if code, out := do("PUT /api/v1/notification-channels/night", config, `{"name": "Night", "disabled": true}`); code != 200 {
		t.Errorf("config:write changes a channel: %d %v", code, out)
	}
	if code, _ := do("PUT /api/v1/notification-channels/night", accounts, `{"name": "Night"}`); code != 403 {
		t.Errorf("accounts:write changes a channel: %d", code)
	}
	for who, token := range map[string]string{"config:write": config, "accounts:write": accounts} {
		if code, _ := do("GET /api/v1/settings/alerting", token, ""); code != 200 {
			t.Errorf("%s reads settings: %d", who, code)
		}
		for _, r := range []struct{ route, body string }{
			{"PATCH /api/v1/settings/alerting", `{"settings": {"ack_ttl": "9h"}}`},
			{"PATCH /api/v1/settings/general", `{"settings": {"public_url": "https://evil.example.com"}}`},
			{"PUT /api/v1/settings", `{"secrets": {"bark_url": "https://evil.example.com"}}`},
			{"POST /api/v1/settings/alerting/test", `{"channel": "bark"}`},
			{"POST /api/v1/agent-hooks/wake/test", ""},
			{"POST /api/v1/settings/rules-token", ""},
		} {
			if code, out := do(r.route, token, r.body); code != 403 || out["code"] != "auth.scope" {
				t.Errorf("%s alone, %s: %d %v", who, r.route, code, out)
			}
		}
	}
	if v := env.mgr.View().Settings; v.AckTTL.D() != 3*time.Hour || v.PublicURL != "https://beacon.example.com" {
		t.Errorf("a refused change was made: %+v", v)
	}

	// what is read with status:read, and what is on record
	do("GET /api/v1/notification-channels", env.without, "")
	do("GET /api/v1/settings", env.owner, "")
	do("GET /api/v1/audit?limit=500", env.owner, "")
	if i := strings.Index(answers.String(), "marker"); i >= 0 {
		t.Errorf("a secret in an answer: …%s…", answers.String()[max(0, i-200):i+30])
	}
	log := e.Store.AuditLog(1000)
	if strings.Contains(jsonOf(log), "marker") {
		t.Error("a secret in the operation log")
	}
	for _, action := range []string{"channel_add", "channel_test", "settings.update"} {
		if !slices.ContainsFunc(log, func(a store.AuditEntry) bool {
			return a.Action == action && a.Actor == "alice / root" && a.Via == "api"
		}) {
			t.Errorf("no %s of alice / root in the operation log", action)
		}
	}

	// the rule engine's token: once, to an agent that administers
	for who, token := range map[string]string{"custom": env.custom, "an operator preset": env.without, "of a former owner": env.fallen} {
		if code, out := c.do("POST", "/api/v1/settings/rules-token", token, ""); code != 403 || out["code"] != "auth.scope" {
			t.Errorf("rotating the rules token, %s: %d %v", who, code, out)
		}
	}
	code, out := c.do("POST", "/api/v1/settings/rules-token", env.owner, "")
	rules, _ := out["rules_token"].(string)
	if code != 200 || len(rules) < 32 || strings.Contains(jsonOf(e.Store.AuditLog(1000)), rules) {
		t.Errorf("rotating the rules token: %d", code)
	}
}

// healed has an alert about the service shop fire, and answers the job that the one healing rule there is
// started for it, once it has ended.
func (env monitoringEnv) healed(t *testing.T) store.Job {
	t.Helper()
	if err := env.e.Bridge.HandleWebhook(context.Background(), alertmanager.Webhook{Version: "4", GroupKey: `{}:{alertname="ServiceDown",service="shop"}`, Status: "firing",
		GroupLabels:       map[string]string{"alertname": "ServiceDown", "service": "shop"},
		CommonLabels:      map[string]string{"alertname": "ServiceDown", "service": "shop", "severity": "critical"},
		CommonAnnotations: map[string]string{"summary": "Shop is down"},
		Alerts:            []alertmanager.Alert{{Status: "firing", Fingerprint: "s", StartsAt: time.Now()}}}); err != nil {
		t.Fatal(err)
	}
	var ran []bridge.HealingRun
	for range 500 { // it is run aside
		if ran = env.e.Bridge.HealingRules("")[0].Runs; len(ran) > 0 && ran[0].Job != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(ran) != 1 || ran[0].Job == "" {
		t.Fatalf("its runs: %+v", ran)
	}
	j, ok := env.gate.AlertJobEnd(t.Context(), ran[0].Job, 10*time.Second)
	if !ok {
		t.Fatalf("the job %s is not on record", ran[0].Job)
	}
	return j
}

// TestAgentsRuleRunsItsOwnJob: from end to end, a custom agent with the scopes for it saves a job of its own and
// a healing rule that runs it; the alert fires, and the job runs as the agent, on the machines the agent
// reaches then and not on those its person does. Its person sees both, runs neither with their own rights and
// saves no rule for it; an agent that may not run jobs saves neither.
func TestAgentsRuleRunsItsOwnJob(t *testing.T) {
	t.Parallel()
	env := newMonitoringEnv(t)
	e, c := env.e, env.c
	for _, m := range []string{"web", "db"} {
		if err := e.Store.PutMachine(store.Machine{Name: m, Address: "127.0.0.1:1", User: "deploy"}); err != nil {
			t.Fatal(err)
		}
	}
	const alerting = "/api/v1/settings/alerting"
	healer := env.agent(t, "healer", "status:read", "config:write", "accounts:write", "machines:ssh")
	clerk := env.agent(t, "clerk-2", "status:read", "config:write", "accounts:write")
	job := `{"name": "Restart shop", "command": "systemctl restart shop", "machines": ["web", "db"]}`
	if code, out := c.do("POST", "/api/v1/job-schedules", clerk, job); code != 403 {
		t.Errorf("an agent that may not run jobs saves one: %d %v", code, out)
	}
	code, made := c.do("POST", "/api/v1/job-schedules", healer, job)
	id := asString(made["id"])
	if code != 201 || made["creator"] != "agent:healer" {
		t.Fatalf("the agent's job: %d %v", code, made)
	}
	rule := `{"settings": {"agents": [{"name": "restart", "kind": "job", "job": "` + id + `"}]}}`
	alice := signIn(t, e.Store, "alice")
	if code, out := c.do("PATCH", alerting, clerk, rule); code != 422 || out["code"] != "settings.invalid" {
		t.Errorf("a rule for it by an agent that may not run jobs: %d %v", code, out)
	}
	if code, out := c.as(alice, "PATCH", alerting, rule); code != 422 || out["code"] != "settings.invalid" {
		t.Errorf("a rule for it by its person, with whose rights it would run: %d %v", code, out)
	}
	if code, out := c.do("PATCH", alerting, healer, rule); code != 200 {
		t.Fatalf("a rule for it by the agent: %d %v", code, out)
	}
	_, out := c.as(alice, "GET", "/api/v1/healing-rules", "")
	if r, _ := out["rules"].([]any)[0].(map[string]any); r["saved_by"] != "alice / healer" || r["target"] != "Restart shop" || r["problem"] != nil {
		t.Errorf("the rule as alice sees it: %v", r)
	}

	// since then the agent reaches web alone; alice reaches both
	web := store.NamedAccess("web")
	if _, err := e.Bridge.UpdateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, "healer", bridge.AgentUpdate{Machines: &web}); err != nil {
		t.Fatal(err)
	}
	j := env.healed(t)
	if j.Principal != "agent:healer" || j.Actor != "alice / healer" || j.Schedule != id || j.Command != "systemctl restart shop" || len(j.Results) != 2 {
		t.Fatalf("the job: %+v", j)
	}
	for _, r := range j.Results { // web is dialled, where nothing listens; db is refused to the agent
		if want := map[string]string{"web": "machine.unreachable", "db": "machine.forbidden"}[r.Machine]; r.Code != want {
			t.Errorf("on %s: %s %s, want %s", r.Machine, r.Code, r.Error, want)
		}
	}
}

// TestHealingRulesOfAnAgent: a healing rule an agent saves runs its job as the agent, with what the agent, and
// the sign-in it came with, may do when the alert fires and not when it was saved, and never as its person.
func TestHealingRulesOfAnAgent(t *testing.T) {
	t.Parallel()
	env := newMonitoringEnv(t)
	e, c := env.e, env.c
	for _, m := range []string{"web", "db"} {
		if err := e.Store.PutMachine(store.Machine{Name: m, Address: "127.0.0.1:1", User: "deploy"}); err != nil {
			t.Fatal(err)
		}
	}
	job := func(creator string) string {
		t.Helper()
		_, j, err := e.Store.SaveJobSchedule(store.JobSchedule{Name: "Restart of " + creator, Command: "true", Machines: []string{"web"}, Creator: creator, CreatorName: creator}, 0, "test", "api", nil)
		if err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	hers, bobs := job("user:alice"), job("user:bob")
	const path = "/api/v1/settings/alerting"
	rule := func(id, more string) string {
		return `{"settings": {"agents": [{"name": "restart", "kind": "job", "job": "` + id + `"` + more + `}]}}`
	}
	grant := func(preset string, access store.MachineAccess) store.Issued {
		t.Helper()
		out, err := e.Store.CreateGrant(store.Grant{Agent: "root", Client: "c", ClientName: "Codex", Scope: "mcp", Preset: preset, MachineAccess: access, Expires: time.Now().Add(time.Hour)}, false)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	noSSH := env.agent(t, "clerk-2", "status:read", "config:write", "accounts:write")
	for what, r := range map[string]struct{ token, body string }{
		"another person's job":             {env.owner, rule(bobs, "")},
		"as another":                       {env.owner, rule(bobs, `, "saved_by": "user:bob"`)},
		"an agent that may not run jobs":   {noSSH, rule(hers, "")},
		"as its person, which it is not":   {noSSH, rule(hers, `, "saved_by": "user:alice"`)},
		"as another agent, which may":      {noSSH, rule(hers, `, "saved_by": "agent:root"`)},
		"a token of its own, for nobody's": {e.Token(t, "script", store.PeopleScopes...), rule(hers, `, "saved_by": "agent:root"`)},
	} {
		if code, out := c.do("PATCH", path, r.token, r.body); code != 422 || out["code"] != "settings.invalid" {
			t.Errorf("%s: %d %v", what, code, out)
		}
	}
	if n := len(env.mgr.View().Settings.Agents); n != 0 {
		t.Fatalf("%d rules were saved", n)
	}
	first := func() config.Agent { c, _ := env.mgr.Current(); return c.Agents[0] }
	problem := func() any {
		t.Helper()
		code, out := c.do("GET", "/api/v1/healing-rules", env.owner, "")
		if code != 200 {
			t.Fatalf("the rules: %d %v", code, out)
		}
		p, _ := out["rules"].([]any)[0].(map[string]any)["problem"].(map[string]any)
		return p["code"]
	}

	if code, out := c.do("PATCH", path, env.owner, rule(hers, `, "saved_by": "user:alice", "saved_cred": "grant:none"`)); code != 200 {
		t.Fatalf("its person's job: %d %v", code, out)
	}
	if a := first(); a.SavedBy != "agent:root" || a.SavedCred != "" || problem() != nil {
		t.Fatalf("saved by the agent, whatever it says: %+v, %v", a, problem())
	}
	// an alert runs it as the agent
	if j := env.healed(t); j.Actor != "alice / root" || j.Principal != "agent:root" || j.Schedule != hers {
		t.Errorf("the job: %+v", j)
	}

	// with what the agent may do now, not what its person may
	access := func(a store.MachineAccess) {
		t.Helper()
		if _, err := e.Bridge.UpdateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, "root", bridge.AgentUpdate{Machines: &a}); err != nil {
			t.Fatal(err)
		}
	}
	access(store.MachineAccess{Machines: []string{"db"}})
	if got := problem(); got != "machine.forbidden" {
		t.Errorf("the agent no longer reaches the job's machine, alice does: %v", got)
	}
	access(store.AllAccess())
	if got := problem(); got != nil {
		t.Errorf("it reaches it again: %v", got)
	}

	// through OAuth: with what was agreed to, as long as that stands
	if code, out := c.do("PATCH", path, grant("operator", store.AllAccess()).Access, rule(hers, `, "severities": ["warning"]`)); code != 403 {
		t.Errorf("a sign-in of less than the owner preset: %d %v", code, out)
	}
	g := grant(store.PresetOwner, store.MachineAccess{Machines: []string{"db"}})
	if code, out := c.do("PATCH", path, g.Access, rule(hers, `, "severities": ["warning"]`)); code != 200 || first().SavedCred != "grant:"+g.Grant.ID || strings.Contains(fmt.Sprint(out), g.Grant.ID) {
		t.Fatalf("signed in through OAuth: %d %v", code, out)
	}
	// which sign-in is Beacon's to know, as of a saved job: the settings show whose rule it is, and saving
	// them as they were read keeps it
	for _, read := range []string{"/api/v1/settings", "/api/v1/settings/alerting", "/api/v1/healing-rules"} {
		if code, out := c.do("GET", read, env.owner, ""); code != 200 || strings.Contains(fmt.Sprint(out), g.Grant.ID) || !strings.Contains(fmt.Sprint(out), "agent:root") && read != "/api/v1/healing-rules" {
			t.Errorf("%s: %d %v", read, code, out)
		}
	}
	_, whole := c.do("GET", "/api/v1/settings", env.owner, "")
	back, err := json.Marshal(map[string]any{"if_version": whole["version"], "settings": whole["settings"]})
	if err != nil {
		t.Fatal(err)
	}
	if code, out := c.do("PUT", "/api/v1/settings", env.owner, string(back)); code != 200 || first().SavedCred != "grant:"+g.Grant.ID || strings.Contains(fmt.Sprint(out), g.Grant.ID) {
		t.Errorf("the settings saved as they were read: %d %v", code, out)
	}
	if got := problem(); got != "machine.forbidden" {
		t.Errorf("the sign-in reaches another machine alone: %v", got)
	}
	g = grant(store.PresetOwner, store.AllAccess())
	if code, out := c.do("PATCH", path, g.Access, rule(hers, `, "severities": ["critical", "warning"]`)); code != 200 || problem() != nil {
		t.Fatalf("one that reaches it: %d %v, %v", code, out, problem())
	}
	if err := e.Store.RevokeGrant(g.Grant.ID); err != nil {
		t.Fatal(err)
	}
	if got := problem(); got == nil {
		t.Error("the sign-in is revoked, and the rule would run")
	}

	// a rule of alice's that she switched off runs as the agent that switches it on, or not at all
	alice := signIn(t, e.Store, "alice")
	for _, more := range []string{"", `, "enabled": false`} {
		if code, out := c.as(alice, "PATCH", path, rule(hers, more)); code != 200 || first().SavedBy != "user:alice" {
			t.Fatalf("alice's rule: %d %v", code, out)
		}
	}
	if code, out := c.do("PATCH", path, noSSH, rule(hers, "")); code != 422 || first().On() {
		t.Errorf("switched on by an agent that may not run jobs: %d %v", code, out)
	}
	if code, out := c.do("PATCH", path, env.owner, rule(hers, "")); code != 200 || first().SavedBy != "agent:root" {
		t.Errorf("switched on by an agent that may: %d %v", code, out)
	}

	// removed, its rule is off and nobody's
	if err := e.Store.DeleteAgent("root"); err != nil {
		t.Fatal(err)
	}
	if a := first(); a.On() || a.SavedBy != "" {
		t.Errorf("the agent is removed: %+v", a)
	}
}

// TestSilencesByLabels: whoever may write alerts silences by labels, as the command line does, a person and an
// agent alike; a token's quiets nobody.
func TestSilencesByLabels(t *testing.T) {
	t.Parallel()
	env := newMonitoringEnv(t)
	e, c := env.e, env.c
	const path, body = "/api/v1/silences", `{"matchers": {"alertname": "ServiceDown", "service": "shop"}, "duration": "1h", "comment": "moving the shop"}`
	reader := env.agent(t, "reader", "status:read")
	if code, out := c.do("POST", path, reader, body); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("a reader: %d %v", code, out)
	}
	for what, bad := range map[string]string{
		"no labels":     `{"matchers": {}, "duration": "1h", "comment": "x"}`,
		"no comment":    `{"matchers": {"service": "shop"}, "duration": "1h"}`,
		"no duration":   `{"matchers": {"service": "shop"}, "comment": "x"}`,
		"two ends":      `{"matchers": {"service": "shop"}, "duration": "1h", "until_ended": true, "comment": "x"}`,
		"every alert":   `{"matchers": ["service=~\".*\""], "duration": "1h", "comment": "x"}`,
		"a bad matcher": `{"matchers": ["service"], "duration": "1h", "comment": "x"}`,
		"a bad regexp":  `{"matchers": ["service=~\"(\""], "duration": "1h", "comment": "x"}`,
		"an empty list": `{"matchers": [], "duration": "1h", "comment": "x"}`,
		"a bad name":    `{"matchers": {"service=~\".*\"": "shop"}, "duration": "1h", "comment": "x"}`,
		"a bad value":   `{"matchers": {"service": "shop\u0007"}, "duration": "1h", "comment": "x"}`,
		"another field": `{"matchers": {"service": "shop"}, "duration": "1h", "comment": "x", "by": "alice"}`,
	} {
		if code, out := c.do("POST", path, env.without, bad); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", what, code, out)
		}
	}
	// a standalone token's is recorded for 24 hours at most, and starts now
	for what, bad := range map[string]string{
		"too long":    `{"matchers": {"service": "shop"}, "duration": "48h", "comment": "x"}`,
		"without end": `{"matchers": {"service": "shop"}, "until_ended": true, "comment": "x"}`,
		"later":       `{"matchers": {"service": "shop"}, "starts_at": "2100-01-01T00:00:00Z", "ends_at": "2100-01-01T01:00:00Z", "comment": "x"}`,
	} {
		if code, out := c.do("POST", path, e.Token(t, "ci-"+strings.ReplaceAll(what, " ", "-"), "alerts:write"), bad); code != 400 || out["code"] != "bad_input" {
			t.Errorf("a token's %s: %d %v", what, code, out)
		}
	}
	if len(e.AM.Created) != 0 || len(e.AM.Recorded) != 0 {
		t.Fatalf("silences made: %v %v", e.AM.Created, e.AM.Recorded)
	}
	if code, out := c.do("POST", path, e.Token(t, "ci", "alerts:write"), body); code != 201 || out["id"] == nil || len(e.AM.Created) != 0 || len(e.AM.Recorded) != 1 || e.AM.Recorded[0]["service"] != "shop" {
		t.Errorf("a token's: %d %v, muting %v", code, out, e.AM.Created)
	}
	if code, out := c.do("POST", path, env.without, body); code != 201 || len(e.AM.Created) != 1 || len(e.AM.Recorded) != 1 {
		t.Errorf("an agent's: %d %v, muting %v", code, out, e.AM.Created)
	}
	if code, out := c.as(signIn(t, e.Store, "alice"), "POST", path, body); code != 201 || len(e.AM.Created) != 2 {
		t.Errorf("a person's: %d %v, muting %v", code, out, e.AM.Created)
	}
	if log := e.Store.AuditLog(10); !slices.ContainsFunc(log, func(a store.AuditEntry) bool { return a.Action == "silence" && a.Actor == "alice / worker" }) {
		t.Errorf("audited: %+v", log)
	}
}
