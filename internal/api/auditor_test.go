package api

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// text is do for an answer that is not JSON, or read as it is.
func (c client) text(method, path, token string) (int, string) {
	c.t.Helper()
	body := ""
	if method != http.MethodGet {
		body = "{}"
	}
	req, _ := http.NewRequest(method, c.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.srv.Client().Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// watcherOf makes watcher, an auditor agent of alice's that reaches no machine, and is its token.
func watcherOf(t *testing.T, e *testutil.Env) string {
	t.Helper()
	out, err := e.Bridge.CreateAgent(context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: "watcher", Owner: "alice", Preset: store.PresetAuditor, TTL: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return out.Secret
}

// TestAuditorReadsAndChangesNothing: an auditor agent reads every record, of machines it does not reach too,
// with their details; every route that changes something refuses it, but the two that raise an alert and add
// a note.
func TestAuditorReadsAndChangesNothing(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	people(t, e)
	watcher := watcherOf(t, e)
	at := time.Now().Add(-time.Minute).UTC()
	rec := store.SessionRecord{ID: at.Format("20060102-150405") + "-aaaaaa-1", Agent: "bob / codex", Principal: "agent:codex", Via: "ssh", Machine: "db", Kind: "exec",
		Command: "pg_dump orders", Started: at, Ended: at.Add(time.Second)}
	if err := e.Store.PutSession(rec); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.RecordCommand(store.CommandRecord{Time: at, Actor: "bob / codex", Via: "ssh", Session: rec.ID, Machine: "db", Command: "pg_dump orders"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.RecordTransfer(store.TransferRecord{Time: at, Actor: "bob / codex", Via: "ssh", Session: rec.ID, Machine: "db", Operation: "upload", Path: "/etc/hosts", Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.Audit(store.AuditEntry{Actor: "bob / codex", Via: "ssh", Action: "ssh_exec", Target: "db", Detail: "pg_dump orders"}); err != nil {
		t.Fatal(err)
	}
	reader, err := e.Bridge.CreateAgent(context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: "reader", Owner: "alice", Preset: "readonly", TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/api/v1/audit?target=db":                  "pg_dump orders",
		"/api/v1/commands":                         "pg_dump orders",
		"/api/v1/file-transfers":                   "/etc/hosts",
		"/api/v1/sessions":                         rec.ID,
		"/api/v1/sessions/" + rec.ID:               rec.ID,
		"/api/v1/timeline?machines=db":             "pg_dump orders",
		"/api/v1/timeline?after=" + stampOf(at):    "pg_dump orders",
		"/api/v1/sign-ins":                         "sign_ins",
		"/api/v1/sessions/" + rec.ID + "/commands": "pg_dump orders",
	} {
		code, body := c.text("GET", path, watcher)
		if code != 200 || !strings.Contains(body, want) {
			t.Errorf("GET %s as an auditor: %d, without %q: %.300s", path, code, want, body)
		}
		if code, body := c.text("GET", path, reader.Secret); code == 200 && strings.Contains(body, want) {
			t.Errorf("GET %s tells an agent that only reads, and reaches no machine, %q", path, want)
		}
	}
	// a reading of every record is no way to the vault, to people, to the settings or to a machine
	for _, path := range []string{"/api/v1/users", "/api/v1/settings", "/api/v1/ssh-keys", "/api/v1/machines/db/files?path=/", "/api/v1/machines/db/users", "/api/v1/invitations", "/api/v1/healing-rules"} {
		if code, body := c.text("GET", path, watcher); code != 403 {
			t.Errorf("GET %s as an auditor: %d %.200s", path, code, body)
		}
	}

	may := []string{"POST /api/v1/alerts", "POST /api/v1/alerts/{id}/notes"}
	fill := strings.NewReplacer("{name}", "db", "{id}", rec.ID, "{kind}", "alert", "{account}", "deploy", "{delivery}", "d1", "{section}", "ssh", "{username}", "bob",
		"{share}", "s1", "{visit}", "v1", "{version}", "1", "{namespace}", "n", "{pod}", "p", "{container}", "c", "{location}", "l")
	// what anyone signed in may ask, each for themselves, and the handler decides: refused, or nothing of theirs is there
	own := []string{"/api/v1/me/", "/api/v1/favourites", "/api/v1/connection-tokens", "/api/v1/timeline/export", "/api/v1/tokens/{name}/renew", "/api/v1/devices/", "/api/v1/agents", "/favourite", "/api/v1/inputs", "/api/v1/access-requests"}
	before := e.Store.AuditLog(1000)
	for _, r := range Routes {
		method, path, _ := strings.Cut(r, " ")
		if method == http.MethodGet || slices.Contains(may, r) {
			continue
		}
		code, body := c.text(method, fill.Replace(path), watcher)
		if code == 404 && strings.Contains(body, "404 page not found") { // not in this test's server
			continue
		}
		mine := slices.ContainsFunc(own, func(p string) bool { return strings.Contains(path, p) })
		if code < 300 && !mine || code != 403 && !mine && code != 401 {
			t.Errorf("%s as an auditor: %d %.200s", r, code, body)
		}
	}
	for _, a := range e.Store.AuditLog(1000)[:len(e.Store.AuditLog(1000))-len(before)] {
		if a.Actor == "alice / watcher" && a.Action != "timeline_export" {
			t.Errorf("an auditor changed something: %+v", a)
		}
	}
}

func stampOf(t time.Time) string { return t.Add(-time.Second).Format("2006-01-02T15:04:05Z") }

// TestWhoGivesTheAuditorRole: an auditor's agent of someone who is neither an owner nor an auditor is refused;
// one whose person loses the role loses the reading at once; and an administering agent gives the role only
// when it reaches everything an auditor reads of.
func TestWhoGivesTheAuditorRole(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	people(t, e)
	ctx, cli := context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"}
	for _, role := range []string{"viewer", "oncall", "operator"} {
		if _, err := e.Store.UpdateAccount("bob", func(a *store.Account) error { a.Role = role; return nil }); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "spy", Owner: "bob", Preset: store.PresetAuditor}); err == nil {
			t.Fatalf("an auditor agent of a person whose role is %s", role)
		}
		if _, err := e.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "spy", Owner: "bob", Preset: store.PresetCustom, Scopes: []string{store.AuditScope}}); err == nil {
			t.Fatalf("an agent with %s of a person whose role is %s", store.AuditScope, role)
		}
	}
	if _, err := e.Store.UpdateAccount("bob", func(a *store.Account) error { a.Role = store.RoleAuditor; return nil }); err != nil {
		t.Fatal(err)
	}
	spy, err := e.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "spy", Owner: "bob", Preset: store.PresetAuditor, TTL: time.Hour})
	if err != nil {
		t.Fatalf("an auditor's auditor agent: %v", err)
	}
	if code, body := c.text("GET", "/api/v1/sign-ins", spy.Secret); code != 200 {
		t.Errorf("it reads the sign-ins: %d %s", code, body)
	}
	if _, err := e.Store.UpdateAccount("bob", func(a *store.Account) error { a.Role = "oncall"; return nil }); err != nil {
		t.Fatal(err)
	}
	if code, _ := c.text("GET", "/api/v1/sign-ins", spy.Secret); code != 403 {
		t.Errorf("its person is no auditor any more: %d", code)
	}

	// an administering agent that reaches the machines, and no cluster or database by a rule on all
	admin, err := e.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "admin", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllMachines(), TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if code, out := c.do("POST", "/api/v1/agents", admin.Secret, `{"name": "second", "owner": "alice", "preset": "auditor"}`); code != 403 || out["code"] != "auth.scope" ||
		!strings.Contains(out["error"].(string), "once a person gives you access to all machines, clusters and databases") {
		t.Errorf("an agent gives a reading beyond its own: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/invitations", admin.Secret, `{"role": "auditor"}`); code != 403 {
		t.Errorf("and to a person: %d %v", code, out)
	}
	every := store.MachineSelector{All: true}
	if _, _, err := e.Store.SaveAccessRule(store.AccessRule{Name: "everything", Subjects: []store.Subject{{Kind: store.SubjectAgent, Name: "admin"}},
		Machines: every, Clusters: every, Databases: every}, 0, "alice", "cli", nil); err != nil {
		t.Fatal(err)
	}
	if code, out := c.do("POST", "/api/v1/agents", admin.Secret, `{"name": "second", "owner": "alice", "preset": "auditor"}`); code != 201 {
		t.Errorf("once it reaches everything: %d %v", code, out)
	}

	// one given all by a person needs no rule beside that; one given machines by name gives none of it
	person, _ := e.Store.AccountPrincipal("alice")
	who := bridge.ActorOf(person, "console")
	who.Recent = true
	for _, x := range []struct {
		name     string
		machines store.MachineAccess
		want     int
	}{{"steward", store.AllAccess(), 201}, {"clerk", store.NamedAccess("web", "db"), 403}} {
		made, err := e.Bridge.CreateAgent(ctx, who, bridge.AgentInput{Name: x.name, Owner: "alice", Preset: store.PresetOwner, Machines: x.machines, TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		if code, out := c.do("POST", "/api/v1/agents", made.Secret, `{"name": "`+x.name+`-watch", "owner": "alice", "preset": "auditor"}`); code != x.want {
			t.Errorf("%s gives the auditor role: %d %v", x.name, code, out)
		}
		if code, out := c.do("POST", "/api/v1/agents", made.Secret, `{"name": "`+x.name+`-hand", "owner": "alice", "preset": "operator", "machine_access": "all"}`); code != x.want {
			t.Errorf("%s gives all: %d %v", x.name, code, out)
		}
	}
}
