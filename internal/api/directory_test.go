package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// mayAsk are the names under may_ask_for of what who reads at path, "none" when it has no such part.
func (x *accessEnv) mayAsk(who, path string) string {
	x.t.Helper()
	code, out := x.do(who, "GET", path, "")
	if code != 200 {
		return fmt.Sprint(code, " ", out["code"])
	}
	list, ok := out["may_ask_for"].([]any)
	if !ok {
		return "none"
	}
	names := []string{}
	for _, v := range list {
		names = append(names, fmt.Sprint(v.(map[string]any)["name"]))
	}
	return strings.Join(names, ", ")
}

// item adds a login to who's own vault, or to a collection; its id.
func (x *accessEnv) item(who, name, collection string) string {
	x.t.Helper()
	in := ""
	if collection != "" {
		in = `, "collection_ids": ["` + collection + `"]`
	}
	code, out := x.do(who, "POST", "/api/v1/vault/items", `{"type": "login", "name": "`+name+`"`+in+`, "login": {"username": "quokka", "password": "Pw-Of-Quokka-1", "uris": [{"uri": "https://grafana.example.com/hooks/Path-Token-2"}]}, "notes": "Note-3"}`)
	id, _ := out["id"].(string)
	if code != 201 || id == "" {
		x.t.Fatalf("an item: %d %v", code, out)
	}
	return id
}

// show changes whether agent is shown the directory, as who.
func (x *accessEnv) show(who, agent string, on bool) (int, map[string]any) {
	x.t.Helper()
	return x.do(who, "PATCH", "/api/v1/agents/"+agent, fmt.Sprintf(`{"directory": %v}`, on))
}

const directoryPath = "/api/v1/vault/items?directory=true"

// TestDirectoryIsOffByDefault: an agent is shown nothing of what it was not given until its person says so, and hears
// how that is done; what it reads and how it asks are what they were.
func TestDirectoryIsOffByDefault(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	mine := x.item("alice", "Grafana admin", "")
	for _, agent := range x.e.Store.Agents("") {
		if agent.Directory {
			t.Errorf("%s is shown it from the start", agent.Name)
		}
	}
	if _, out := x.do("alice", "GET", "/api/v1/agents/claude", ""); out["directory"] != false {
		t.Errorf("the agent as its person reads it: %v", out["directory"])
	}
	_, me := x.do("claude", "GET", "/api/v1/me", "")
	if me["directory"] != nil || strings.Contains(fmt.Sprint(me["summary"]), "directory") {
		t.Errorf("who it is: %v", me)
	}
	x.refused("claude", "GET", directoryPath, "", 403, "vault.directory_off", "ask for that with request_access and directory (POST /api/v1/access-requests), or have alice change Visibility on your page in the console")
	x.refused("claude", "GET", "/api/v1/vault/items/"+mine, "", 404, "vault.not_found", "or with directory for the names of what alice has")
	for _, path := range []string{"/api/v1/vault/items", "/api/v1/databases"} {
		if got := x.mayAsk("claude", path); got != "none" {
			t.Errorf("%s tells of %s", path, got)
		}
	}
	x.refused("alice", "GET", directoryPath, "", 400, "bad_input", "an agent's")
	x.refused("claude", "POST", requestsPath, `{"databases": ["nowhere"], "reason": "x"}`, 409, "access_request.person_lacks", "alice has no access to database nowhere, or not as these accounts (ask with directory for the names")
	x.ask("claude", `"item": "Nothing by this name"`) // it is not told that there is none
	x.refused("alice", "POST", "/api/v1/agents", `{"name": "eager", "role": "readonly", "directory": true}`, 400, "bad_input", "directory is for an agent that exists")
}

// TestWhoShowsTheDirectory: the names in a person's own vault are nobody else's to give, so the agent's own person shows
// it the directory, or another agent of theirs that is shown it and manages agents; whoever manages the agent stops
// it. No agent shows it to itself. While it is on, nobody else gives the agent a credential, as they would read these
// names with it. It is on record as any change of the agent is, and takes no password.
func TestWhoShowsTheDirectory(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	x.make("aide", "dana", "readonly", store.NamedAccess())
	on := func(agent string) bool { a, _ := x.e.Store.Agent(agent); return a.Directory }
	mayNot := func(who, agent, code string) {
		t.Helper()
		if status, out := x.show(who, agent, true); status != 403 || out["code"] != code || on(agent) {
			t.Errorf("%s shows it to %s: %d %v", who, agent, status, out)
		}
	}
	mayNot("claude", "claude", "auth.scope")
	mayNot("admin", "admin", "auth.scope") // which administers, and is not shown it
	mayNot("admin", "claude", "auth.scope")
	mayNot("alice", "helper", "auth.scope") // an owner, of another's agent
	mayNot("admin", "helper", "auth.scope")

	x.wait(3 * time.Hour) // without a recent sign-in: it opens nothing
	before, _ := x.e.Store.Agent("helper")
	if code, out := x.show("dana", "helper", true); code != 200 || out["directory"] != true || out["version"] == float64(before.Version) {
		t.Fatalf("dana shows it to her agent: %d %v", code, out)
	}
	if a := x.audited("agent_update"); len(a) != 1 || a[0].Actor != "dana" || a[0].Target != "helper" || a[0].Detail != "readonly none -> readonly none, with the directory" {
		t.Errorf("on record: %+v", a)
	}
	if chat := strings.Join(x.e.Bot.Texts, "\n"); !strings.Contains(chat, "dana set the visibility of agent helper to “Names of everything its owner sees” via the console") || strings.Contains(chat, "changed agent helper") {
		t.Errorf("the chat: %s", chat)
	}
	if code, out := x.show("dana", "helper", true); code != 200 || len(x.audited("agent_update")) != 1 {
		t.Errorf("shown again, which changes nothing: %d %v", code, out)
	}

	// a credential of an agent that is shown the names in dana's own vault is hers to give
	token := func(who string) int {
		code, _ := x.do(who, "POST", "/api/v1/agents/helper/tokens", `{"expires": "90d"}`)
		return code
	}
	x.signIn("alice")
	if code := token("alice"); code != 403 {
		t.Errorf("an owner has a token of it: %d", code)
	}
	if code, out := x.show("alice", "helper", false); code != 200 || on("helper") {
		t.Errorf("an owner stops it: %d %v", code, out)
	}
	if code := token("alice"); code != 201 {
		t.Errorf("a token of an agent that is not shown it: %d", code)
	}

	// an agent that administers gives what it holds, to agents of its own person
	if code, _ := x.show("alice", "admin", true); code != 200 {
		t.Fatal("alice shows it to admin")
	}
	if code, out := x.show("admin", "claude", true); code != 200 || !on("claude") {
		t.Errorf("admin shows it to claude: %d %v", code, out)
	}
	mayNot("admin", "helper", "auth.scope")
	// with another change at once, both are told
	if code, out := x.do("alice", "PATCH", "/api/v1/agents/claude", `{"directory": false, "role": "oncall"}`); code != 200 || on("claude") {
		t.Errorf("both at once: %d %v", code, out)
	}
	if chat := strings.Join(x.e.Bot.Texts, "\n"); !strings.Contains(chat, "alice set the visibility of agent claude to “Only what it was given” via") || !strings.Contains(chat, "alice changed agent claude to ") {
		t.Errorf("the chat: %s", chat)
	}
}

// TestAskFromTheDirectory is the way of an agent that needs what it was not given: it asks to be shown what there is,
// finds the item by its site and the database by its name, asks for each, and has them; and it is told no more than
// their names on the way.
func TestAskFromTheDirectory(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	_, ops := x.do("alice", "POST", "/api/v1/vault/collections", `{"name": "Ops"}`)
	shared, own := x.item("alice", "Grafana admin", ops["id"].(string)), x.item("alice", "Mail", "")
	x.item("dana", "Dana's bank", "")

	for body, says := range map[string]string{
		`{"directory": true, "item": "a", "reason": "x"}`: "one thing at a time",
		`{"directory": true, "days": 3, "reason": "x"}`:   "no end",
	} {
		x.refused("claude", "POST", requestsPath, body, 400, "bad_input", says)
	}
	x.refused("bob", "POST", requestsPath, `{"directory": true, "reason": "x"}`, 400, "bad_input", "an agent's")
	path := x.ask("claude", `"directory": true`)
	if _, out := x.do("alice", "GET", path, ""); out["kind"] != "directory" || out["summary"] != "Names of everything its owner sees" || out["may_grant"] != true {
		t.Errorf("as alice reads it: %v", out)
	}
	x.refused("claude", "POST", path+"/grant", "", 403, "access_request.own", "")
	x.refused("admin", "GET", path, "", 404, "access_request.not_found", "") // which is not shown it itself
	other := x.ask("helper", `"directory": true`)
	x.refused("alice", "POST", other+"/grant", "", 404, "access_request.not_found", "") // dana's to give
	if code, out := x.do("alice", "POST", path+"/grant", ""); code != 200 || out["state"] != "granted" {
		t.Fatalf("granting: %d %v", code, out)
	}
	x.refused("claude", "POST", requestsPath, `{"directory": true, "reason": "x"}`, 409, "access_request.held", "")

	// what there is
	_, me := x.do("claude", "GET", "/api/v1/me", "")
	if me["directory"] != true || !strings.Contains(fmt.Sprint(me["summary"]), "name what else alice has, to ask for with request_access") {
		t.Errorf("who it is: %v", me)
	}
	if got := x.mayAsk("claude", directoryPath); got != "Grafana admin, Mail" {
		t.Errorf("the vault: %s", got)
	}
	if got := x.mayAsk("claude", "/api/v1/vault/items"); got != "none" {
		t.Errorf("the vault, not asked for the directory: %s", got)
	}
	if got := x.mayAsk("claude", "/api/v1/databases"); got != "orders" {
		t.Errorf("the databases: %s", got)
	}
	code, out := x.do("claude", "GET", directoryPath+"&search=admin&uri=https%3A%2F%2Fgrafana.example.com%2Flogin", "")
	text := fmt.Sprint(out)
	if code != 200 || !strings.Contains(text, shared) || strings.Contains(text, own) {
		t.Fatalf("the login for a page: %d %v", code, out)
	}
	_, all := x.do("claude", "GET", directoryPath, "")
	for _, hidden := range []string{"quokka", "Pw-Of-Quokka-1", "Path-Token-2", "Note-3", "Dana"} {
		if strings.Contains(fmt.Sprint(all), hidden) {
			t.Errorf("the directory tells %q: %v", hidden, all)
		}
	}
	if items, _ := out["items"].([]any); len(items) != 0 {
		t.Errorf("listed as given: %v", items)
	}

	// what is not there is refused at once, whether somebody else has it or not
	for _, name := range []string{"Dana's bank", "Nothing"} {
		x.refused("claude", "POST", requestsPath, fmt.Sprintf(`{"item": %q, "reason": "x"}`, name), 409, "access_request.person_lacks", fmt.Sprintf("%q is not among the vault items you may ask for: list_secrets with directory lists them", name))
	}
	x.refused("claude", "POST", requestsPath, `{"databases": ["nowhere"], "reason": "x"}`, 409, "access_request.person_lacks", "(may_ask_for in list_machines names those there are to ask for)")

	// asked for by its id, or its name, it is one request, which its reader reads by its name
	path = x.ask("claude", `"item": "`+shared+`"`)
	if code, out := x.do("claude", "POST", requestsPath, `{"item": "grafana ADMIN", "reason": "x"}`); code != 200 || requestsPath+"/"+fmt.Sprint(out["id"]) != path {
		t.Errorf("asked for by its name: %d %v", code, out)
	}
	for _, who := range []string{"claude", "alice", "admin"} {
		if _, out := x.do(who, "GET", path, ""); out["summary"] != "Vault item Grafana admin (Use only) for 30 days" {
			t.Errorf("as %s reads it: %v", who, out)
		}
	}
	if code, out := x.do("alice", "POST", "/api/v1/vault/verify", `{"password": "correct horse battery"}`); code != 200 {
		t.Fatalf("the password: %d %v", code, out)
	}
	if code, out := x.do("alice", "POST", path+"/grant", ""); code != 200 {
		t.Fatalf("granting: %d %v", code, out)
	}
	_, out = x.do("claude", "GET", directoryPath, "")
	items, _ := out["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != shared || items[0].(map[string]any)["grant"] == nil || x.mayAsk("claude", directoryPath) != "Mail" {
		t.Errorf("with the grant: %v", out)
	}
	if code, out := x.do("alice", "POST", x.ask("claude", `"databases": ["orders"]`)+"/grant", ""); code != 200 {
		t.Fatalf("granting: %d %v", code, out)
	}
	if got := x.mayAsk("claude", "/api/v1/databases"); got != "none" {
		t.Errorf("with the database: %s", got)
	}

	// the log and the chat have no name of an item
	i := slices.IndexFunc(x.e.Store.AuditLog(500), func(a store.AuditEntry) bool {
		return strings.HasPrefix(a.Action, "access_request") && strings.Contains(a.Detail+a.Reason, "Grafana")
	})
	if chat := strings.Join(x.e.Bot.Texts, "\n"); i >= 0 || strings.Contains(chat, "Grafana") || !strings.Contains(chat, "alice / claude asks for access via API: names of everything its owner sees") {
		t.Errorf("the log (%d) or the chat: %s", i, chat)
	}
}
