package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// A healing rule that runs a job is the person's whose job it is, whatever a client says; its runs and what
// stops it are read by whoever may change the settings; and a job run by hand for an alert takes the right
// to run jobs and to read alerts, and is on the alert.
func TestSelfHealing(t *testing.T) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	var gate *sshgate.Gate
	var cfg *config.Config
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		var err error
		gate, err = sshgate.New(sshgate.Deps{Store: d.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: filepath.Join(t.TempDir(), "rec"), Lang: i18n.EN, Log: slog.Default()})
		if err != nil {
			t.Fatal(err)
		}
		d.Jobs, cfg = AlertJobs(gate), d.Config
	})
	if err := e.Store.PutMachine(store.Machine{Name: "web", Address: "127.0.0.1:1", User: "deploy"}); err != nil {
		t.Fatal(err)
	}
	mgr, err := config.OpenManager(e.Store, bytes.Repeat([]byte{0x5a}, 32), config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	api := &Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Settings: mgr}
	api.Console = cookieConsole{api}
	api.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	link, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Join(link, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	inv, _, err := e.Store.CreateInvitation("owner", "", store.LinkMaker{Name: "alice", Key: "user:alice"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Join(inv, "bob", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	alice, bob := signIn(t, e.Store, "alice"), signIn(t, e.Store, "bob")
	admin := e.Token(t, "admin", "status:read", "accounts:write", "config:write", "machines:ssh")
	_, job := c.as(alice, "POST", "/api/v1/job-schedules", `{"name": "Restart", "command": "true", "machines": ["web"]}`)
	id, _ := job["id"].(string)
	rule := func(more string) string {
		return `{"settings": {"agents": [{"name": "restart", "kind": "job", "job": "` + id + `", "machines": "alert"` + more + `}]}}`
	}

	// only the person whose job it is adds the rule, and nobody says it is another's
	for who, do := range map[string]func(string) (int, map[string]any){
		"a token":        func(b string) (int, map[string]any) { return c.do("PATCH", "/api/v1/settings/alerting", admin, b) },
		"another person": func(b string) (int, map[string]any) { return c.as(bob, "PATCH", "/api/v1/settings/alerting", b) },
	} {
		if code, out := do(rule(`, "saved_by": "user:alice"`)); code != 422 || out["code"] != "settings.invalid" {
			t.Errorf("%s adds a rule with alice's job: %d %v", who, code, out)
		}
	}
	saved := func(out map[string]any) map[string]any {
		t.Helper()
		as, _ := out["settings"].(map[string]any)["agents"].([]any)
		if len(as) != 1 {
			t.Fatalf("the rules: %v", out)
		}
		return as[0].(map[string]any)
	}
	code, out := c.as(alice, "PATCH", "/api/v1/settings/alerting", rule(`, "saved_by": "user:bob"`))
	if code != 200 || saved(out)["saved_by"] != "user:alice" {
		t.Fatalf("alice adds it: %d %v", code, out)
	}
	if code, out := c.as(bob, "PATCH", "/api/v1/settings/alerting", rule(`, "enabled": false`)); code != 200 || saved(out)["saved_by"] != "user:alice" || saved(out)["enabled"] != false {
		t.Errorf("another owner switches it off: %d %v", code, out)
	}
	if code, out := c.as(bob, "PATCH", "/api/v1/settings/alerting", rule(`, "severities": ["critical", "warning"]`)); code != 422 {
		t.Errorf("another owner changes when it runs: %d %v", code, out)
	}
	if code, out := c.as(alice, "POST", "/api/v1/agent-hooks/restart/test", ""); code != 404 && code != 400 {
		t.Errorf("a test call of a job's rule: %d %v", code, out)
	}
	// a name for people, and an ID that says which rule it is
	named := func(who signedIn, id, name string) (int, map[string]any) {
		return c.as(who, "PATCH", "/api/v1/settings/alerting", strings.Replace(rule(`, "enabled": false`), `"name": "restart"`, `"id": "`+id+`", "name": "`+name+`"`, 1))
	}
	if code, out := named(bob, "restart", "Red\u00e9marrer: le paiement"); code != 200 || saved(out)["id"] != "restart" || saved(out)["name"] != "Red\u00e9marrer: le paiement" || saved(out)["saved_by"] != "user:alice" {
		t.Errorf("another owner renames it, and it stays alice's: %d %v", code, out)
	}
	if code, out := named(alice, "restart", strings.Repeat("x", 151)); code != 422 || out["code"] != "settings.invalid" {
		t.Errorf("a name too long: %d %v", code, out)
	}

	// what it does and what stops it
	cfg.Agents = []config.Agent{{Name: "restart", Kind: config.RuleJob, Job: id, Machines: config.OnJobMachines, SavedBy: "user:alice", Severities: []string{"critical"}}}
	first := func(out map[string]any) map[string]any { return out["rules"].([]any)[0].(map[string]any) }
	if code, out := c.as(bob, "GET", "/api/v1/healing-rules", ""); code != 200 || first(out)["id"] != "restart" || first(out)["target"] != "Restart" || first(out)["problem"] != nil || len(out["services"].([]any)) == 0 {
		t.Errorf("the rules: %d %v", code, out)
	}
	if code, _ := c.do("GET", "/api/v1/healing-rules", e.Token(t, "reader", "status:read"), ""); code != 403 {
		t.Errorf("the rules for a reader of alerts: %d", code)
	}

	// by hand
	alert := "/api/v1/alerts/" + testutil.GroupID() + "/jobs"
	if code, out := c.do("POST", alert, e.Token(t, "ssh", "machines:ssh"), `{"job": "Restart"}`); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("who may not read alerts: %d %v", code, out)
	}
	if code, out := c.as(bob, "POST", alert, `{"job": "Restart"}`); code != 404 || out["code"] != "schedule.not_found" {
		t.Errorf("another's job: %d %v", code, out)
	}
	if code, out := c.as(alice, "POST", alert, `{}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("no job: %d %v", code, out)
	}
	if code, out := c.as(alice, "POST", alert, `{"job": "Restart", "expected_episode": "gone"}`); code != 409 || out["code"] != "incident.changed" {
		t.Errorf("another incident: %d %v", code, out)
	}
	code, run := c.as(alice, "POST", alert, `{"job": "Restart"}`)
	if tr, _ := run["trigger"].(map[string]any); code != 202 || run["schedule"] != id || tr["alert"] != testutil.GroupID() || tr["rule"] != nil {
		t.Fatalf("by hand: %d %v", code, run)
	}
	gate.AlertJobEnd(t.Context(), run["id"].(string), 10e9)
	if code, out := c.as(alice, "GET", "/api/v1/jobs?alert="+testutil.GroupID(), ""); code != 200 || len(out["jobs"].([]any)) != 1 {
		t.Errorf("the alert's runs: %d %v", code, out)
	}
	if code, out := c.as(alice, "GET", "/api/v1/jobs?rule=restart", ""); code != 200 || len(out["jobs"].([]any)) != 0 {
		t.Errorf("the rule's runs: %d %v", code, out)
	}
	if code, out := c.as(bob, "GET", "/api/v1/alerts/"+testutil.GroupID(), ""); code != 200 || !strings.Contains(jsonOf(out["alert"]), `"job_name":"Restart"`) || !strings.Contains(jsonOf(out["alert"]), `"by":"alice"`) {
		t.Errorf("on the alert: %d %v", code, jsonOf(out["alert"]))
	}

	if code, _ := c.as(alice, "DELETE", "/api/v1/job-schedules/"+id, ""); code != 204 {
		t.Fatal(code)
	}
	code, out = c.as(alice, "GET", "/api/v1/healing-rules", "")
	if p, _ := first(out)["problem"].(map[string]any); code != 200 || p["code"] != "schedule.not_found" {
		t.Errorf("a rule whose job is gone: %d %v", code, out)
	}
}
