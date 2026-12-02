package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// bastionSetup is the API with the SSH channel and two machines: web (accounts deploy and beacon,
// label env=prod) and db (critical).
func bastionSetup(t *testing.T) (*testutil.Env, client, *sshgate.Gate) {
	t.Helper()
	e := testutil.New(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: lockSigner(t), CA: lockSigner(t), Dir: filepath.Join(t.TempDir(), "rec"),
		Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []store.Machine{
		{Name: "web", Address: "127.0.0.1:1", User: "deploy", Accounts: []store.MachineAccount{{Name: "deploy"}, {Name: "beacon", Note: "read only"}},
			Labels: map[string]string{"env": "prod"}},
		{Name: "db", Address: "127.0.0.1:2", User: "beacon", Critical: true},
	} {
		if err := e.Store.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default()}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return e, client{t, srv}, gate
}

func TestBastionRoutes(t *testing.T) {
	e, c, gate := bastionSetup(t)
	reader := e.Token(t, "reader", "status:read", "sessions:read")
	op := e.Token(t, "op", "status:read", "machines:ssh", "machines:write")

	// machines, with their accounts, labels and what the caller may do
	code, out := c.do("GET", "/api/v1/machines?label=env=prod", op, "")
	ms, _ := out["machines"].([]any)
	if code != 200 || len(ms) != 1 {
		t.Fatalf("filtered by label: %d %v", code, out)
	}
	web := ms[0].(map[string]any)
	if accounts := web["accounts"].([]any); len(accounts) != 2 || web["platform"] != "linux" || len(web["access"].([]any)) != 2 {
		t.Errorf("web: %v", web)
	}
	if code, out := c.do("GET", "/api/v1/machines?state=core", op, ""); code != 200 || len(out["machines"].([]any)) != 1 {
		t.Errorf("core machines: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines/web", op, ""); code != 200 || out["setup"] == nil || !strings.Contains(out["setup"].(string), "Match User deploy,beacon") {
		t.Errorf("one machine: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines/web", reader, ""); code != 200 || out["setup"] != nil {
		t.Errorf("one machine to a reader: %d %v", code, out)
	}

	// the tree
	code, g := c.do("POST", "/api/v1/machine-groups", op, `{"name": "Production"}`)
	if code != 201 || g["id"] != "production" || g["path"] != "Production" {
		t.Fatalf("a group: %d %v", code, g)
	}
	code, sub := c.do("POST", "/api/v1/machine-groups", op, `{"name": "Web servers", "parent": "production"}`)
	if code != 201 || sub["path"] != "Production / Web servers" {
		t.Fatalf("a group under it: %d %v", code, sub)
	}
	if code, out := c.do("POST", "/api/v1/machine-groups/"+sub["id"].(string)+"/machines", op, `{"add": ["web"]}`); code != 200 || out["machines"] != float64(1) {
		t.Errorf("membership: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines?group=production", op, ""); code != 200 || len(out["machines"].([]any)) != 1 {
		t.Errorf("by group, the groups under it included: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/machine-groups/production", op, ""); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a group with a group under it: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/machine-groups/production", op, `{"parent": "`+sub["id"].(string)+`"}`); code != 400 {
		t.Errorf("a group under its own child: %d %v", code, out)
	}

	// access rules: listed; given and changed by a person only (a token is refused)
	code, out = c.do("GET", "/api/v1/access-rules", reader, "")
	rules, _ := out["rules"].([]any)
	if code != 200 || len(rules) < 2 {
		t.Fatalf("rules: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/access-rules", op, `{"name": "x", "subjects": [{"kind": "everyone"}], "machines": {"all": true}, "actions": ["shell"]}`); code != 403 || out["code"] != "machine.forbidden" || !strings.Contains(out["error"].(string), "person") {
		t.Errorf("a rule by a token: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/access-rules/direct:token:op", op, `{"enabled": false}`); code != 409 && code != 403 {
		t.Errorf("a token's own rule as a rule: %d %v", code, out)
	}
	ctx := context.Background()
	cli := sshgate.Actor{Name: "beacon", Via: "cli"}
	rule, err := gate.SaveAccessRule(ctx, cli, store.AccessRule{Name: "deployers", Subjects: []store.Subject{{Kind: store.SubjectToken, Name: "reader"}},
		Machines: store.MachineSelector{Groups: []string{"production"}}, Accounts: []string{"beacon"}, Actions: []string{store.ActionDownload}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if code, out := c.do("GET", "/api/v1/access-rules/"+rule.ID, reader, ""); code != 200 || out["state"] != "active" || out["enabled"] != true {
		t.Errorf("a rule: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/access", reader, "")
	if reach, _ := out["machines"].([]any); code != 200 || len(reach) != 0 {
		t.Errorf("a reader's reach (no machines:ssh): %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/access", op, "")
	if reach, _ := out["machines"].([]any); code != 200 || out["all"] != true || len(reach) != 1 {
		t.Errorf("the operator's reach: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/access?subject=token:reader", op, ""); code != 403 {
		t.Errorf("another's reach, asked by a token: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines/web/access", op, ""); code != 200 || len(out["reachers"].([]any)) == 0 {
		t.Errorf("who reaches web: %d %v", code, out)
	}

	// command rules
	if code, out := c.do("POST", "/api/v1/command-rules", op, `{"name": "x", "pattern": "rm", "action": "block"}`); code != 403 {
		t.Errorf("a command rule by a token: %d %v", code, out)
	}
	if _, err := gate.SaveCommandRule(ctx, cli, store.CommandRule{Name: "no reboot", Pattern: `^reboot`, Action: store.CommandBlock}, 0); err != nil {
		t.Fatal(err)
	}
	if code, out := c.do("POST", "/api/v1/command-rules/check", op, `{"command": "reboot now", "machine": "web"}`); code != 200 || out["action"] != "block" {
		t.Errorf("check: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/machines/web/run", op, `{"command": "reboot"}`); code != 403 || out["code"] != "command.blocked" {
		t.Errorf("a blocked command: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/commands?risk=blocked", op, ""); code != 200 || out["total"] != float64(1) {
		t.Errorf("command records: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/file-transfers", op, ""); code != 200 || out["total"] != float64(0) {
		t.Errorf("file transfers: %d %v", code, out)
	}

	// a job on a machine that cannot be reached, and one that does not exist
	code, job := c.do("POST", "/api/v1/jobs", op, `{"command": "uptime", "machines": ["web", "nowhere"]}`)
	if code != 202 || job["state"] != "running" {
		t.Fatalf("a job: %d %v", code, job)
	}
	deadline := time.Now().Add(10 * time.Second)
	for job["state"] == "running" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		_, job = c.do("GET", "/api/v1/jobs/"+job["id"].(string), op, "")
	}
	results, _ := job["results"].([]any)
	if job["state"] != "done" || len(results) != 2 {
		t.Fatalf("the job: %v", job)
	}
	for _, r := range results {
		r := r.(map[string]any)
		if r["state"] != "refused" || r["code"] == nil {
			t.Errorf("a machine's run: %v", r)
		}
	}
	if code, out := c.do("GET", "/api/v1/jobs", op, ""); code != 200 || len(out["jobs"].([]any)) != 1 {
		t.Errorf("jobs: %d %v", code, out)
	}

	// sessions
	if code, out := c.do("GET", "/api/v1/sessions?state=live", op, ""); code != 200 || len(out["sessions"].([]any)) != 0 {
		t.Errorf("live sessions: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/sessions/20261130-120000-abcdef-1/terminate", op, `{"reason": "x"}`); code != 404 || out["code"] != "session.not_found" {
		t.Errorf("terminating a session that does not exist: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/sessions/20261130-120000-abcdef-1/live", op, ""); code != 404 {
		t.Errorf("watching a session that does not exist: %d %v", code, out)
	}

	// machines' assets through PATCH: labels and groups by a token; accounts take a person
	if code, out := c.do("PATCH", "/api/v1/machines/web", op, `{"labels": {"env": "staging"}}`); code != 200 || out["labels"].(map[string]any)["env"] != "staging" {
		t.Errorf("labels: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/machines/web", op, `{"accounts": [{"name": "deploy"}]}`); code != 403 {
		t.Errorf("accounts by a token: %d %v", code, out)
	}
}

// TestRuleConditionsThroughTheAPI: the API checks access rules limited to source addresses against the
// client's address: a token whose only rule names another network reaches nothing; one naming the
// client's own does.
func TestRuleConditionsThroughTheAPI(t *testing.T) {
	e, c, _ := bastionSetup(t)
	lim := e.Token(t, "lim", "status:read", "machines:ssh")
	if _, err := e.Store.UpdateToken("lim", func(tok *store.Token) error { tok.MachineAccess = store.NamedAccess(); return nil }); err != nil {
		t.Fatal(err)
	}
	_, rule, err := e.Store.SaveAccessRule(store.AccessRule{Name: "web from the office", Subjects: []store.Subject{{Kind: store.SubjectToken, Name: "lim"}},
		Machines: store.MachineSelector{Names: []string{"web"}}, Actions: []string{store.ActionExec}, Sources: []string{"192.0.2.0/24"}}, 0, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	reachable := func() any {
		code, out := c.do("GET", "/api/v1/machines/web", lim, "")
		if code != 200 {
			t.Fatalf("web: %d %v", code, out)
		}
		return out["machine"].(map[string]any)["reachable"]
	}
	if got := reachable(); got != false {
		t.Errorf("from 127.0.0.1, a rule for 192.0.2.0/24: reachable %v", got)
	}
	if code, out := c.do("GET", "/api/v1/access-rules/"+rule.ID, lim, ""); code != 200 || out["sources"].([]any)[0] != "192.0.2.0/24" {
		t.Errorf("the rule's sources: %d %v", code, out)
	}
	rule.Sources = []string{"127.0.0.0/8"}
	if _, _, err := e.Store.SaveAccessRule(rule, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if got := reachable(); got != true {
		t.Errorf("from 127.0.0.1, a rule for 127.0.0.0/8: reachable %v", got)
	}
}

// testConsole is a console whose every request without a bearer credential is the person p's session.
type testConsole struct{ p store.Principal }

func (c testConsole) APISession(*http.Request) (ConsoleSession, bool) {
	return ConsoleSession{Principal: c.p, CSRF: "csrf", Expires: time.Now().Add(time.Hour)}, true
}
func (testConsole) Language(*http.Request) i18n.Lang           { return i18n.EN }
func (testConsole) SetLanguage(http.ResponseWriter, i18n.Lang) {}

// TestFavouriteMachines: a person stars machines, which their list marks and ?state=favourite keeps;
// an agent or a token has no favourites; a machine that does not exist cannot be starred.
func TestFavouriteMachines(t *testing.T) {
	e, c, gate := bastionSetup(t)
	people(t, e)
	op := e.Token(t, "op", "status:read", "machines:ssh")
	if code, out := c.do("PUT", "/api/v1/machines/web/favourite", op, ""); code != 403 || out["code"] != "auth.person_required" {
		t.Errorf("a token's favourite: %d %v", code, out)
	}
	alice, _ := e.Store.AccountPrincipal("alice")
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Console: testConsole{alice}}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	person := browser{c: client{t, srv}, csrf: "csrf"}
	if code, out := person.do("PUT", "/api/v1/machines/nothing/favourite", ""); code != 404 || out["code"] != "machine.not_found" {
		t.Errorf("starring a machine that does not exist: %d %v", code, out)
	}
	if code, out := person.do("PUT", "/api/v1/machines/web/favourite", ""); code != 200 || len(out["favourites"].([]any)) != 1 {
		t.Fatalf("starring web: %d %v", code, out)
	}
	code, out := person.do("GET", "/api/v1/machines?state=favourite", "")
	ms, _ := out["machines"].([]any)
	if code != 200 || len(ms) != 1 || ms[0].(map[string]any)["name"] != "web" || ms[0].(map[string]any)["favourite"] != true {
		t.Errorf("the favourites: %d %v", code, out)
	}
	if code, out := person.do("DELETE", "/api/v1/machines/web/favourite", ""); code != 200 || len(out["favourites"].([]any)) != 0 {
		t.Errorf("taking the star away: %d %v", code, out)
	}
}
