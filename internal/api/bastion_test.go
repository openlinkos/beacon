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
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: filepath.Join(t.TempDir(), "rec"),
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

// TestMachineConnectivity checks that each machine's last check is in the list, and filters it.
func TestMachineConnectivity(t *testing.T) {
	t.Parallel()
	e, c, gate := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh")
	if code, out := c.do("GET", "/api/v1/machines?connectivity=unchecked", op, ""); code != 200 || len(out["machines"].([]any)) != 2 {
		t.Fatalf("never checked: %d %v", code, out)
	}
	gate.CheckConnectivity(t.Context()) // neither has a host key pinned
	code, out := c.do("GET", "/api/v1/machines?connectivity=failed", op, "")
	ms, _ := out["machines"].([]any)
	if code != 200 || len(ms) != 2 {
		t.Fatalf("failing: %d %v", code, out)
	}
	if got := ms[0].(map[string]any)["connectivity"].(map[string]any); got["status"] != "host_key_unavailable" || got["checked_at"] == "" {
		t.Errorf("a machine's connectivity: %v", got)
	}
	if code, out := c.do("GET", "/api/v1/machines?connectivity=ok", op, ""); code != 200 || len(out["machines"].([]any)) != 0 {
		t.Errorf("ready: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines?connectivity=sometimes", op, ""); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a filter that is none: %d %v", code, out)
	}

	// Check SSH as an account, or as each; each account's last check, and on the machine's page its history
	if code, out := c.do("POST", "/api/v1/machines/web/check?account=beacon", op, ""); code != 200 || out["account"] != "beacon" || out["status"] != "host_key_unavailable" {
		t.Errorf("as beacon: %d %v", code, out)
	}
	code, out = c.do("POST", "/api/v1/machines/web/check?all=true", op, "")
	if each, _ := out["accounts"].([]any); code != 200 || out["account"] != "deploy" || len(each) != 2 || each[1].(map[string]any)["account"] != "beacon" {
		t.Errorf("as each: %d %v", code, out)
	}
	for _, q := range []string{"?all=maybe", "?all=true&account=beacon", "?account=nobody"} {
		if code, out := c.do("POST", "/api/v1/machines/web/check"+q, op, ""); code/100 != 4 {
			t.Errorf("%s: %d %v", q, code, out)
		}
	}
	code, out = c.do("GET", "/api/v1/machines/web", op, "")
	accounts, _ := out["machine"].(map[string]any)["accounts"].([]any)
	if code != 200 || len(accounts) != 2 {
		t.Fatalf("web: %d %v", code, out)
	}
	beacon := accounts[1].(map[string]any)
	if history, _ := beacon["connectivity_history"].([]any); beacon["connectivity"].(map[string]any)["account"] != "beacon" || len(history) != 1 ||
		history[0].(map[string]any)["checks"] != float64(2) {
		t.Errorf("beacon on web: %v", beacon)
	}
}

// TestMachinesByAFailingAccount checks the filter of the machines where any account's last check failed,
// another than the default's too, where failed looks at the default's alone.
func TestMachinesByAFailingAccount(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh")
	at := time.Now().UTC()
	for _, k := range []struct{ machine, account, status string }{
		{"web", "deploy", "ready"}, {"web", "beacon", "authentication_incomplete"}, // the default ready, another not
		{"db", "beacon", "ready"},
	} {
		m, _ := e.Store.Machine(k.machine)
		if _, _, err := e.Store.SetMachineConnectivity(k.machine, m.Registration(), k.account, k.status, at); err != nil {
			t.Fatal(err)
		}
	}
	names := func(q string) string {
		code, out := c.do("GET", "/api/v1/machines?connectivity="+q, op, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", q, code, out)
		}
		var got []string
		for _, m := range out["machines"].([]any) {
			got = append(got, m.(map[string]any)["name"].(string))
		}
		return strings.Join(got, " ")
	}
	if got := names("account_failed"); got != "web" {
		t.Errorf("an account failing: %q", got)
	}
	if got := names("failed"); got != "" {
		t.Errorf("the default failing: %q", got)
	}
	if got := names("ok"); got != "db web" {
		t.Errorf("the default ready: %q", got)
	}
	if code, out := c.do("GET", "/api/v1/machines?connectivity=accounts", op, ""); code != 400 || out["code"] != "bad_input" ||
		!strings.Contains(out["error"].(string), "account_failed") {
		t.Errorf("a filter that is none: %d %v", code, out)
	}
}

// TestChangeMachinesRoute checks one change to several machines: what came of each, the core machine
// refused to whoever is not an owner while the other changes.
func TestChangeMachinesRoute(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh", "machines:write")
	reader := e.Token(t, "reader", "status:read", "machines:ssh")
	body := `{"machines": ["web", "db"], "set_labels": {"team": "ops"}, "remove_labels": ["env"]}`
	if code, _ := c.do("POST", "/api/v1/machines/bulk", reader, body); code != 403 {
		t.Errorf("without machines:write: %d", code)
	}
	code, out := c.do("POST", "/api/v1/machines/bulk", op, body)
	results, _ := out["results"].([]any)
	if code != 200 || len(results) != 2 {
		t.Fatalf("bulk change: %d %v", code, out)
	}
	db, web := results[0].(map[string]any), results[1].(map[string]any)
	if db["ok"] != false || db["code"] != "machine.forbidden" || web["ok"] != true || web["changed"] != true {
		t.Errorf("results: %v", results)
	}
	if m, _ := e.Store.Machine("web"); m.Labels["team"] != "ops" || m.Labels["env"] != "" {
		t.Errorf("web's labels: %v", m.Labels)
	}
	if code, out := c.do("POST", "/api/v1/machines/bulk", op, `{"machines": ["web"], "add_groups": ["nowhere"]}`); code != 404 || out["code"] != "group.not_found" {
		t.Errorf("a group that is none: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/machines/bulk", op, `{"machines": ["web"]}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("no change: %d %v", code, out)
	}
	// a note for all; accounts only by a person, so a token's are refused machine by machine
	code, out = c.do("POST", "/api/v1/machines/bulk", op, `{"machines": ["web"], "note": " batch "}`)
	if r, _ := out["results"].([]any); code != 200 || len(r) != 1 || r[0].(map[string]any)["changed"] != true {
		t.Errorf("a note: %d %v", code, out)
	}
	if m, _ := e.Store.Machine("web"); m.Note != "batch" {
		t.Errorf("web's note: %q", m.Note)
	}
	code, out = c.do("POST", "/api/v1/machines/bulk", op, `{"machines": ["web"], "add_accounts": [{"name": "ops", "note": "on call"}]}`)
	if r, _ := out["results"].([]any); code != 200 || len(r) != 1 || r[0].(map[string]any)["code"] != "machine.forbidden" {
		t.Errorf("a token's account: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/machines/bulk", op, `{"machines": ["web"], "add_accounts": [{"name": "Bad Name"}]}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an account name that is none: %d %v", code, out)
	}
}

// TestFileManagerRoutesRefuse checks what the file manager's routes refuse before reaching the machine,
// and that an archive that cannot start is answered as JSON.
func TestFileManagerRoutesRefuse(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh")
	for _, body := range []string{`{"op": "chmod", "path": "/srv/a", "mode": "999"}`, `{"op": "zap", "path": "/srv/a"}`, `{"op": "chmod", "path": "srv/a", "mode": "644"}`} {
		if code, out := c.do("POST", "/api/v1/machines/web/files", op, body); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	if code, out := c.do("GET", "/api/v1/machines/web/files/archive?path=/srv", op, ""); code != 503 || out["code"] != "machine.unreachable" {
		t.Errorf("an archive of a machine that does not answer: %d %v", code, out)
	}
	if code, _ := c.do("DELETE", "/api/v1/machines/web/files/visits/v-0123456789", op, ""); code != 204 {
		t.Errorf("ending a visit that is not open: %d", code)
	}
}

func TestBastionRoutes(t *testing.T) {
	t.Parallel()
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

	// access rules: listed; given and changed by a person or an agent (a token of its own is refused)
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
		Machines: store.MachineSelector{Groups: []string{"production"}}, Accounts: []string{"beacon"}}, 0)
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
	if reach, _ := out["machines"].([]any); code != 200 || out["all"] != true || len(reach) != 2 {
		t.Errorf("the operator's reach, db (critical) included: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/access?subject=token:reader", op, ""); code != 403 {
		t.Errorf("another's reach, asked by a token: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines/web/access", op, ""); code != 200 || len(out["reachers"].([]any)) == 0 {
		t.Errorf("who reaches web: %d %v", code, out)
	}

	// command rules are gone: their routes too
	if code, _ := c.do("GET", "/api/v1/command-rules", op, ""); code != 404 && code != 405 {
		t.Errorf("the command rules' route answers: %d", code)
	}
	if code, out := c.do("GET", "/api/v1/commands", op, ""); code != 200 || out["total"] != float64(0) {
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

	// machines' assets through PATCH: labels and groups by a token; accounts take a person or an agent
	if code, out := c.do("PATCH", "/api/v1/machines/web", op, `{"labels": {"env": "staging"}}`); code != 200 || out["labels"].(map[string]any)["env"] != "staging" {
		t.Errorf("labels: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/machines/web", op, `{"accounts": [{"name": "deploy"}]}`); code != 403 {
		t.Errorf("accounts by a token: %d %v", code, out)
	}
}

// TestRuleConditionsThroughTheAPI: access rules take no conditions any more. A rule sent with source
// networks or time windows is refused, rather than saved wider than its sender meant; empty ones and a
// time zone, as earlier scripts send, are taken and ignored; and the rule applies from any address.
func TestRuleConditionsThroughTheAPI(t *testing.T) {
	t.Parallel()
	e, _, gate := bastionSetup(t)
	people(t, e)
	lim := e.Token(t, "lim", "status:read", "machines:ssh")
	if _, err := e.Store.UpdateToken("lim", func(tok *store.Token) error { tok.MachineAccess = store.NamedAccess(); return nil }); err != nil {
		t.Fatal(err)
	}
	alice, _ := e.Store.AccountPrincipal("alice")
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Console: testConsole{alice}}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	person := browser{c: client{t, srv}, csrf: "csrf"}
	body := func(extra string) string {
		return `{"name": "web for lim", "subjects": [{"kind": "token", "name": "lim"}], "machines": {"names": ["web"]}, "actions": ["exec"]` + extra + `}`
	}
	for _, extra := range []string{`, "sources": ["192.0.2.0/24"]`, `, "windows": [{"from": "09:00", "until": "18:00"}]`} {
		if code, out := person.do("POST", "/api/v1/access-rules", body(extra)); code != 400 || out["code"] != "bad_input" {
			t.Errorf("a rule with %s: %d %v", extra, code, out)
		}
	}
	code, out := person.do("POST", "/api/v1/access-rules", body(`, "sources": [], "windows": [], "time_zone": "Asia/Shanghai"`))
	if code != 201 {
		t.Fatalf("a rule with empty conditions, as earlier scripts send: %d %v", code, out)
	}
	for _, gone := range []string{"sources", "windows", "time_zone"} {
		if _, ok := out[gone]; ok {
			t.Errorf("the rule has %s: %v", gone, out)
		}
	}
	code, out = client{t, srv}.do("GET", "/api/v1/machines/web", lim, "")
	if code != 200 || out["machine"].(map[string]any)["reachable"] != true {
		t.Errorf("web, from any address: %d %v", code, out)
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
	t.Parallel()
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
