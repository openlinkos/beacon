package api

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

const requestsPath = "/api/v1/access-requests"

// accessEnv is agentsAndVault where rules alone give people machines: bob, who is on call, and dana, an operator, have web
// each. And with an agent of each of the others: alice's claude, an operator with web alone, and her admin, with the owner role; and dana's
// helper, which reads.
type accessEnv struct {
	t     *testing.T
	e     *testutil.Env
	c     client
	as    map[string]*browser
	agent map[string]string // the agents' tokens
	shift time.Duration
	move  func(time.Duration)
}

func newAccessEnv(t *testing.T) *accessEnv {
	t.Helper()
	x := &accessEnv{t: t, agent: map[string]string{}}
	x.e, x.c, x.as, x.move = agentsAndVault(t)
	cli := bridge.Actor{Name: "cli:root", Via: "cli"}
	inv, err := x.e.Bridge.Invite(t.Context(), cli, "operator", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(inv.URL)
	if _, err := x.e.Bridge.Join(t.Context(), u.Query().Get("code"), "dana", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	x.as["dana"] = &browser{c: x.c}
	if code, out := x.as["dana"].do("POST", "/api/v1/sign-in", `{"username": "dana", "password": "correct horse battery"}`); code != 200 {
		t.Fatalf("dana signing in: %d %v", code, out)
	}
	if _, _, err := x.e.Store.AddCluster(store.Cluster{Name: "shop", Server: "https://shop.example.com:6443", Credential: store.CredentialToken, Sealed: []byte("sealed")}, false, "alice", "api", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := x.e.Store.AddDatabase(store.Database{Name: "orders", Engine: store.DatabasePostgres, Address: "orders.example.com:5432", Local: true, Default: "orders", Accounts: []store.DatabaseAccount{{Name: "app"}}}, false, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	if code, out := x.as["alice"].do("DELETE", "/api/v1/access-rules/everyone-machines", ""); code != 200 && code != 204 {
		t.Fatalf("removing the rule that gives everyone all machines: %d %v", code, out)
	}
	x.rule("web", "bob", "web")
	x.rule("web of dana", "dana", "web")
	x.make("claude", "alice", "operator", store.NamedAccess("web"))
	x.make("admin", "alice", "owner", store.AllAccess())
	x.make("helper", "dana", "readonly", store.NamedAccess())
	return x
}

// rule gives a person machines, as every account.
func (x *accessEnv) rule(name, person string, machines ...string) {
	x.t.Helper()
	code, out := x.as["alice"].do("POST", "/api/v1/access-rules", fmt.Sprintf(`{"name": %q, "subjects": [{"kind": "person", "name": %q}], "machines": {"names": ["%s"]}}`, name, person, strings.Join(machines, `", "`)))
	if code != 201 {
		x.t.Fatalf("a rule for %s: %d %v", person, code, out)
	}
}

func (x *accessEnv) make(name, owner, preset string, machines store.MachineAccess) {
	x.t.Helper()
	made, err := x.e.Bridge.CreateAgent(x.t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: name, Owner: owner, Preset: preset, Machines: machines, TTL: 60 * 24 * time.Hour})
	if err != nil {
		x.t.Fatal(err)
	}
	x.agent[name] = made.Secret
}

// do sends a request as a person who is signed in, or as an agent.
func (x *accessEnv) do(who, method, path, body string) (int, map[string]any) {
	x.t.Helper()
	if b := x.as[who]; b != nil {
		return b.do(method, path, body)
	}
	return x.c.do(method, path, x.agent[who], body)
}

// ask has who ask for want, the fields of the body but for the reason; the request's path.
func (x *accessEnv) ask(who, want string) string {
	x.t.Helper()
	code, out := x.do(who, "POST", requestsPath, "{"+want+`, "reason": "the disk of web fills up"}`)
	id, _ := out["id"].(string)
	if code != 201 || id == "" || out["state"] != "open" || out["own"] != true || out["may_grant"] == true || !strings.HasSuffix(fmt.Sprint(out["url"]), "/workspace/access-requests/"+id) {
		x.t.Fatalf("%s asking for %s: %d %v", who, want, code, out)
	}
	return requestsPath + "/" + id
}

func (x *accessEnv) refused(who, method, path, body string, status int, code, says string) {
	x.t.Helper()
	if got, out := x.do(who, method, path, body); got != status || out["code"] != code || !strings.Contains(fmt.Sprint(out["error"]), says) {
		x.t.Errorf("%s: %s %s %s: %d %v; want %d %s with %q", who, method, path, body, got, out, status, code, says)
	}
}

func (x *accessEnv) state(who, path string) string {
	x.t.Helper()
	code, out := x.do(who, "GET", path, "")
	if code != 200 {
		return fmt.Sprint(out["code"])
	}
	return fmt.Sprint(out["state"])
}

func (x *accessEnv) audited(action string) []store.AuditEntry {
	var out []store.AuditEntry
	for _, a := range x.e.Store.AuditLog(500) {
		if a.Action == action {
			out = append(out, a)
		}
	}
	return out
}

// TestAccessRequestForARole is the way of an agent that lacks the owner role: it is refused with how to ask, asks,
// and its person gives it with one action, which is the change of the agent it always was, as their act.
func TestAccessRequestForARole(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	x.refused("claude", "GET", "/api/v1/users", "", 403, "auth.scope", "the role owner gives it; ask for it with request_access (POST /api/v1/access-requests)")
	path := x.ask("claude", `"role": "owner"`)
	id := strings.TrimPrefix(path, requestsPath+"/")

	// whoever may give it is told: where there is something to handle, in the chat, and in the list
	_, seen := x.do("alice", "GET", path, "")
	if seen["summary"] != "Owner role" || seen["asked_by"] != "alice / claude" || seen["agent"] != "claude" || seen["current_role"] != "operator" || seen["may_grant"] != true || seen["may_refuse"] != true || seen["own"] != false {
		t.Errorf("what alice reads: %v", seen)
	}
	handle := func(who string) bool {
		_, out := x.do(who, "GET", "/api/v1/overview?days=1", "")
		rows, _ := out["attention"].([]any)
		return slices.ContainsFunc(rows, func(r any) bool {
			a := r.(map[string]any)
			return a["kind"] == "access" && a["id"] == id && a["name"] == "alice / claude" && a["status"] == "Owner role"
		})
	}
	if !handle("alice") || !handle("admin") || handle("bob") || handle("claude") {
		t.Errorf("to handle, for alice %v, for her agent that administers %v, for bob %v, for the asker %v", handle("alice"), handle("admin"), handle("bob"), handle("claude"))
	}
	if chat := strings.Join(x.e.Bot.Texts, "\n"); !strings.Contains(chat, "alice / claude asks for access via API: Owner role (the disk of web fills up)") {
		t.Errorf("the chat: %s", chat)
	}
	// nobody else learns of it
	x.refused("bob", "GET", path, "", 404, "access_request.not_found", "")
	x.refused("dana", "POST", path+"/grant", "", 404, "access_request.not_found", "")
	x.refused("helper", "POST", path+"/refuse", "", 404, "access_request.not_found", "")

	// the asker applies nothing
	x.refused("claude", "POST", path+"/grant", "", 403, "access_request.own", "somebody else does")
	x.refused("claude", "POST", path+"/refuse", "", 403, "access_request.own", "")
	x.refused("claude", "PATCH", "/api/v1/agents/claude", `{"role": "owner"}`, 403, "auth.scope", "")
	if a, _ := x.e.Store.Agent("claude"); a.Preset != "operator" {
		t.Fatalf("the asker has the role %s", a.Preset)
	}

	code, out := x.do("alice", "POST", path+"/grant", "")
	if code != 200 || out["state"] != "granted" || out["answered_by"] != "alice" || out["may_grant"] == true {
		t.Fatalf("granting: %d %v", code, out)
	}
	if code, out := x.do("claude", "GET", "/api/v1/users", ""); code != 200 {
		t.Errorf("with the role, by the same credential: %d %v", code, out)
	}
	if _, out := x.do("claude", "GET", path, ""); out["state"] != "granted" || out["answered_by"] != "alice" {
		t.Errorf("the outcome as the agent reads it: %v", out)
	}
	if handle("alice") {
		t.Error("an answered request is still to handle")
	}
	// the operation log: who asked, who gave it, and the change as the giver's own with the request named
	if a := x.audited("access_request"); len(a) != 1 || a[0].Actor != "alice / claude" || a[0].Target != id || a[0].Detail != "alice / claude: Owner role" || a[0].Reason != "the disk of web fills up" {
		t.Errorf("access_request: %+v", a)
	}
	if a := x.audited("access_request_grant"); len(a) != 1 || a[0].Actor != "alice" || a[0].Target != id {
		t.Errorf("access_request_grant: %+v", a)
	}
	if a := x.audited("agent_update"); len(a) != 1 || a[0].Actor != "alice" || a[0].Target != "claude" || a[0].Reason != "access request "+id {
		t.Errorf("agent_update: %+v", a)
	}
	if chat := strings.Join(x.e.Bot.Texts, "\n"); !strings.Contains(chat, "alice granted the access alice / claude asked for via the console: Owner role") {
		t.Errorf("the chat: %s", chat)
	}
	// the log names it for its reader, in their language: an agent's is its person's
	for lang, want := range map[string]string{"en": "Owner role", "zh": "\u6240\u6709\u8005"} {
		if code, out := x.do("alice", "PUT", "/api/v1/me/preferences", `{"language": "`+lang+`"}`); code != 200 {
			t.Fatalf("the language: %d %v", code, out)
		}
		_, out := x.do("admin", "GET", "/api/v1/audit?action=access_request_grant", "")
		list, _ := out["entries"].([]any)
		if len(list) != 1 {
			t.Fatalf("the log: %v", out)
		}
		if name := fmt.Sprint(list[0].(map[string]any)["target_name"]); !strings.HasPrefix(name, want) {
			t.Errorf("in %s the log names it %q", lang, name)
		}
	}
	// one that is answered takes no other answer
	x.refused("alice", "POST", path+"/grant", "", 409, "access_request.closed", "granted by alice")
	x.refused("alice", "POST", path+"/refuse", "", 409, "access_request.closed", "")
	x.refused("claude", "POST", path+"/withdraw", "", 409, "access_request.closed", "")
}

// TestAccessRequestGivers holds who may give to who may do it by the operation there is: for each request, whoever
// reads that they may grant it can, and nobody else does.
func TestAccessRequestGivers(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	x.make("clerk", "alice", "oncall", store.AllAccess())
	everyone := []string{"alice", "bob", "dana", "admin", "helper", "clerk", "asker"}
	for i, r := range []struct {
		asker, preset string // whoever asks: a person, or an agent of theirs with preset and web alone
		want          string
		givers        []string
	}{
		{"alice", "operator", `"role": "owner"`, []string{"alice", "admin"}},
		{"dana", "readonly", `"role": "operator"`, []string{"alice", "dana", "admin"}}, // her own person gives what they have
		{"bob", "", `"role": "operator"`, []string{"alice", "admin"}},
		{"dana", "", `"role": "owner"`, []string{"alice", "admin"}},
		{"alice", "operator", `"machines": ["db"]`, []string{"alice", "admin"}},
		{"bob", "oncall", `"machines": ["web"]`, []string{"alice", "bob", "admin"}},                  // likewise
		{"bob", "oncall", `"machines": ["web"], "accounts": ["beacon"]`, []string{"alice", "admin"}}, // which takes an access rule
		{"alice", "operator", `"all": true, "days": 7`, []string{"alice", "admin"}},
		{"alice", "operator", `"clusters": ["shop"], "databases": ["orders"], "database_accounts": ["app"]`, []string{"alice", "admin"}},
		{"bob", "", `"machines": ["web", "db"], "days": 1`, []string{"alice", "admin"}},
	} {
		asker, was := r.asker, map[string]string{"bob": `{"role": "oncall"}`, "dana": `{"role": "operator"}`}[r.asker]
		if r.preset != "" {
			asker = fmt.Sprintf("agent-%d", i)
			machines := store.NamedAccess("web")
			was = `{"role": "` + r.preset + `", "machine_access": "named", "machines": ["web"]}`
			if r.asker == "bob" {
				machines, was = store.NamedAccess(), `{"machine_access": "named", "machines": []}`
			}
			x.make(asker, r.asker, r.preset, machines)
		}
		var may []string
		for _, who := range everyone {
			if who == "asker" {
				who = asker
			}
			path := x.ask(asker, r.want)
			_, seen := x.do(who, "GET", path, "")
			before := x.held(asker)
			code, out := x.do(who, "POST", path+"/grant", "")
			granted := code == 200
			if granted != (seen["may_grant"] == true) || granted == (x.held(asker) == before) || granted && who == asker {
				t.Errorf("%s for %s: %s reads may_grant %v, and granting answers %d %v", r.want, asker, who, seen["may_grant"], code, out)
			}
			if granted {
				may = append(may, who)
				x.undo(asker, was, before)
			} else {
				x.forget()
			}
		}
		if !slices.Equal(may, r.givers) {
			t.Errorf("%s for %s is given by %v, not by %v", r.want, asker, may, r.givers)
		}
	}
}

// held is all that an agent or a person has, as text.
func (x *accessEnv) held(who string) string {
	if a, ok := x.e.Store.Agent(who); ok {
		live := a.Live(time.Now())
		return fmt.Sprint(a.Preset, live.Machines, live.IsAll(), a.Scopes, len(x.e.Store.AccessRules()))
	}
	a, _ := x.e.Store.Account(who)
	return fmt.Sprint(a.Role, len(x.e.Store.AccessRules()))
}

// undo takes away what granting gave, by the owner, so that who holds what it did.
func (x *accessEnv) undo(who, was, held string) {
	x.t.Helper()
	for _, r := range x.e.Store.AccessRules() {
		if strings.Contains(r.Description, "(access request ") {
			if code, out := x.do("alice", "DELETE", "/api/v1/access-rules/"+r.ID, ""); code != 200 && code != 204 {
				x.t.Fatalf("removing the rule %s: %d %v", r.Name, code, out)
			}
		}
	}
	path := "/api/v1/agents/" + who
	if x.as[who] != nil {
		path = "/api/v1/users/" + who
	}
	if x.held(who) == held {
		return
	}
	if code, out := x.do("alice", "PATCH", path, was); code != 200 || x.held(who) != held {
		x.t.Fatalf("undoing for %s: %d %v: %s, not %s", who, code, out, x.held(who), held)
	}
}

// forget lets the requests run out, so that the next asks afresh.
func (x *accessEnv) forget() {
	x.t.Helper()
	for _, r := range x.e.Store.AccessRequests() {
		p, _ := x.e.Store.AccountPrincipal("alice")
		if r.State == store.AccessOpen {
			if _, err := x.e.Store.AnswerAccess(r.ID, p, store.AccessWithdrawn, "", func(store.AccessRequest) []store.AuditEntry { return nil }); err != nil {
				x.t.Fatal(err)
			}
		}
	}
}

// TestAccessRequestForMachines holds what is given: on the agent's own page where it can say it, with an end that begins
// when it is given, and by a rule named after the request where it cannot. The refusals on the way say how to ask.
func TestAccessRequestForMachines(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	x.refused("claude", "POST", "/api/v1/machines/db/run", `{"command": "df -h"}`, 403, "machine.forbidden", "; ask for it with request_access (POST /api/v1/access-requests)")
	x.refused("bob", "POST", "/api/v1/machines/db/run", `{"command": "df -h"}`, 403, "machine.forbidden", "; ask for it on the console's Access requests page")

	path := x.ask("claude", `"machines": ["db"], "days": 7`)
	x.wait(48 * time.Hour)
	x.signIn("alice")
	if code, out := x.do("alice", "POST", path+"/grant", ""); code != 200 {
		t.Fatalf("granting: %d %v", code, out)
	}
	a, _ := x.e.Store.Agent("claude")
	live := a.Live(x.now())
	if end := live.MachineUntil["db"]; !slices.Equal(live.Machines, []string{"db", "web"}) || end.Before(x.now().Add(7*24*time.Hour-time.Minute)) || end.After(x.now().Add(7*24*time.Hour)) || !live.MachineUntil["web"].IsZero() {
		t.Errorf("the agent's own machines: %+v at %s", live, x.now())
	}
	x.wait(8 * 24 * time.Hour)
	if a, _ := x.e.Store.Agent("claude"); slices.Contains(a.Live(x.now()).Machines, "db") {
		t.Error("what was given for 7 days is there after 8")
	}

	x.signIn("alice")
	path = x.ask("claude", `"databases": ["orders"], "database_accounts": ["app"], "clusters": ["shop"], "days": 1`)
	if code, out := x.do("alice", "POST", path+"/grant", ""); code != 200 {
		t.Fatalf("granting: %d %v", code, out)
	}
	i := slices.IndexFunc(x.e.Store.AccessRules(), func(r store.AccessRule) bool { return r.CreatedBy == "alice" && strings.HasPrefix(r.Name, "claude: ") })
	if i < 0 {
		t.Fatalf("no rule of alice's: %+v", x.e.Store.AccessRules())
	}
	r := x.e.Store.AccessRules()[i]
	if r.Name != "claude: cluster shop, database orders as app for 1 day" || r.Description != "the disk of web fills up (access request "+strings.TrimPrefix(path, requestsPath+"/")+")" ||
		!slices.Equal(r.Databases.Names, []string{"orders"}) || !slices.Equal(r.DatabaseAccounts, []string{"app"}) || !slices.Equal(r.Clusters.Names, []string{"shop"}) || r.Machines.All || len(r.Machines.Names) > 0 ||
		r.ValidUntil.Before(x.now().Add(23*time.Hour)) || fmt.Sprint(r.Subjects) != "[{agent claude}]" {
		t.Errorf("the rule: %+v", r)
	}

	// an agent asks for no more than its person has, and hears who asks for that; whether there is a database is not told
	x.make("bot", "bob", "oncall", store.NamedAccess())
	x.refused("bot", "POST", requestsPath, `{"machines": ["db"], "reason": "x"}`, 409, "access_request.person_lacks", "bob has no access to machine db, or not as these accounts, and you never do more than your person does: bob asks for it first")
	for _, name := range []string{"orders", "nowhere"} {
		x.refused("bot", "POST", requestsPath, `{"databases": ["`+name+`"], "reason": "x"}`, 409, "access_request.person_lacks", "bob has no access to database "+name+", or not as these accounts")
	}
	x.signIn("bob")
	x.ask("bob", `"databases": ["nowhere"]`)
	x.refused("bot", "POST", requestsPath, `{"role": "operator", "reason": "x"}`, 409, "access_request.person_lacks", "bob's role is oncall")
	// and a role that would not use it is asked for first; both may be asked for at once
	x.make("reader", "alice", "readonly", store.NamedAccess())
	x.refused("reader", "POST", requestsPath, `{"machines": ["db"], "reason": "x"}`, 409, "access_request.role", "ask for a role that does first (oncall gives machines:ssh)")
	x.ask("reader", `"role": "oncall"`)
	x.ask("reader", `"machines": ["db"]`)
}

// signIn signs a person in again, as the clock has passed their session's end.
func (x *accessEnv) signIn(who string) {
	x.t.Helper()
	b := &browser{c: x.c}
	if code, out := b.do("POST", "/api/v1/sign-in", `{"username": "`+who+`", "password": "correct horse battery"}`); code != 200 {
		x.t.Fatalf("%s signing in: %d %v", who, code, out)
	}
	x.as[who] = b
}

// wait moves the clock.
func (x *accessEnv) wait(d time.Duration) {
	x.move(d)
	x.shift += d
}

// now is the time by the clock that wait moves.
func (x *accessEnv) now() time.Time { return time.Now().Add(x.shift) }

// TestAccessRequestForTheVault holds a request for a secret: the asker is not told whether there is such an item, whoever
// manages it is, with its name, and grants it with their password; neither the log nor the chat has the name or the reason.
func TestAccessRequestForTheVault(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	alice := x.as["alice"]
	code, ops := alice.do("POST", "/api/v1/vault/collections", `{"name": "Ops"}`)
	if code != 201 {
		t.Fatalf("a collection: %d %v", code, ops)
	}
	code, item := alice.do("POST", "/api/v1/vault/items", `{"type": "login", "name": "Grafana admin", "collection_ids": ["`+ops["id"].(string)+`"], "login": {"username": "root", "password": "pw-of-grafana"}}`)
	if code != 201 {
		t.Fatalf("an item: %d %v", code, item)
	}
	x.refused("claude", "POST", "/api/v1/vault/items/"+item["id"].(string)+"/reveal", `{"reason": "look"}`, 404, "vault.not_found", "request_access")

	path := x.ask("claude", `"item": "grafana ADMIN", "mode": "read", "days": 3`)
	nothing := x.ask("claude", `"item": "Nothing by this name"`)
	for who, want := range map[string]string{"claude": "Vault item grafana ADMIN (View) for 3 days", "alice": "Vault item Grafana admin (View) for 3 days"} {
		if _, out := x.do(who, "GET", path, ""); out["summary"] != want || out["may_grant"] != (who == "alice") {
			t.Errorf("as %s reads it: %v", who, out)
		}
	}
	if _, out := x.do("claude", "GET", nothing, ""); out["state"] != "open" || out["problem"] != nil {
		t.Errorf("asked for what is not there, the agent reads %v", out)
	}
	if _, out := alice.do("GET", nothing, ""); out["may_grant"] != false || out["may_refuse"] != true || out["problem"] == nil { // she may refuse her agent
		t.Errorf("asked for what is not there, its person reads %v", out)
	}
	x.refused("dana", "GET", path, "", 404, "access_request.not_found", "") // who may give roles or machines, and does not manage the item
	x.refused("bob", "GET", path, "", 404, "access_request.not_found", "")

	code, out := alice.do("POST", path+"/grant", "")
	if code == 403 && out["code"] == "vault.reauth_required" { // as POST /vault/grants asks for it
		if state := x.state("claude", path); state != "open" {
			t.Errorf("before the password: %s", state)
		}
		if code, out := alice.do("POST", "/api/v1/vault/verify", `{"password": "correct horse battery"}`); code != 200 {
			t.Fatalf("the password: %d %v", code, out)
		}
		code, out = alice.do("POST", path+"/grant", "")
	}
	if code != 200 || out["state"] != "granted" {
		t.Fatalf("granting: %d %v", code, out)
	}
	if code, out := x.do("claude", "POST", "/api/v1/vault/items/"+item["id"].(string)+"/reveal", `{"reason": "look"}`); code != 200 || !strings.Contains(fmt.Sprint(out), "pw-of-grafana") {
		t.Errorf("reading the item: %d %v", code, out)
	}
	x.refused("claude", "POST", requestsPath, `{"item": "Grafana admin", "days": 1, "reason": "x"}`, 409, "access_request.held", "")
	x.wait(4 * 24 * time.Hour)
	x.refused("claude", "POST", "/api/v1/vault/items/"+item["id"].(string)+"/reveal", `{"reason": "look"}`, 404, "vault.not_found", "")

	for _, action := range []string{"access_request", "access_request_grant"} {
		for _, a := range x.audited(action) {
			if text := strings.ToLower(a.Detail + a.Reason); strings.Contains(text, "grafana") || strings.Contains(text, "disk") || !strings.Contains(text, "a vault item") {
				t.Errorf("the log has more than that it is a vault item: %+v", a)
			}
		}
	}
	if chat := strings.ToLower(strings.Join(x.e.Bot.Texts, "\n")); strings.Contains(chat, "grafana") || !strings.Contains(chat, "alice / claude asks for access via api: a vault item (view) for 3 days\n") {
		t.Errorf("the chat: %s", chat)
	}
	granted := x.audited("vault.grant.create")
	if len(granted) != 1 || granted[0].Actor != "alice" || !strings.Contains(granted[0].Reason, "access request "+strings.TrimPrefix(path, requestsPath+"/")) {
		t.Errorf("the grant's own entry: %+v", granted)
	}
	// a person shares by collections
	x.signIn("bob")
	x.refused("bob", "POST", requestsPath, `{"item": "Grafana admin", "reason": "x"}`, 400, "bad_input", "collections")
}

// TestAccessRequestEnds holds how a request ends without being given.
func TestAccessRequestEnds(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	owner := `{"role": "owner", "reason": "the disk of web fills up"}`

	// the same asked twice is one request, and nobody is told twice
	path := x.ask("claude", `"role": "owner"`)
	told := len(x.e.Bot.Texts)
	if code, out := x.do("claude", "POST", requestsPath, `{"role": "owner", "reason": "once more"}`); code != 200 || requestsPath+"/"+fmt.Sprint(out["id"]) != path || out["reason"] != "the disk of web fills up" || len(x.e.Bot.Texts) != told {
		t.Errorf("asked again: %d %v", code, out)
	}

	// withdrawn, by who asked alone
	x.refused("alice", "POST", path+"/withdraw", "", 403, "access_request.own", "refuse it instead")
	if code, out := x.do("claude", "POST", path+"/withdraw", ""); code != 200 || out["state"] != "withdrawn" {
		t.Errorf("withdrawing: %d %v", code, out)
	}
	x.refused("alice", "POST", path+"/grant", "", 409, "access_request.closed", "withdrawn by alice / claude")

	// refused, with a note; not asked for again within a day
	path = x.ask("claude", `"role": "owner"`)
	if code, out := x.do("alice", "POST", path+"/refuse", `{"note": "Use save_machine"}`); code != 200 || out["state"] != "refused" {
		t.Errorf("refusing: %d %v", code, out)
	}
	if _, out := x.do("claude", "GET", path, ""); out["state"] != "refused" || out["note"] != "Use save_machine" || out["answered_by"] != "alice" {
		t.Errorf("the outcome as the agent reads it: %v", out)
	}
	if a := x.audited("access_request_refuse"); len(a) != 1 || a[0].Actor != "alice" || a[0].Detail != "alice / claude: Owner role; Use save_machine" {
		t.Errorf("access_request_refuse: %+v", a)
	}
	x.refused("claude", "POST", requestsPath, owner, 409, "access_request.refused", "Use save_machine")
	x.wait(25 * time.Hour)

	// expired after 7 days, and forgotten after 7 more
	path = x.ask("claude", `"role": "owner"`)
	x.wait(7*24*time.Hour + time.Minute)
	x.signIn("alice")
	if got := x.state("claude", path); got != "expired" {
		t.Errorf("after 7 days: %s", got)
	}
	x.refused("alice", "POST", path+"/grant", "", 409, "access_request.closed", "expired")
	if _, out := x.do("alice", "GET", requestsPath+"?state=open", ""); len(out["access_requests"].([]any)) != 0 {
		t.Errorf("still open: %v", out)
	}
	if a, _ := x.e.Store.Agent("claude"); a.Preset != "operator" {
		t.Errorf("none of these gave anything, and the agent is %s", a.Preset)
	}
	x.wait(7 * 24 * time.Hour)
	x.refused("claude", "GET", path, "", 404, "access_request.not_found", "")

	// given on its own page meanwhile
	x.signIn("alice")
	path = x.ask("claude", `"role": "owner"`)
	if code, out := x.do("alice", "PATCH", "/api/v1/agents/claude", `{"role": "owner"}`); code != 200 {
		t.Fatalf("on its own page: %d %v", code, out)
	}
	if got := x.state("claude", path); got != "granted" {
		t.Errorf("given on its own page: %s", got)
	}
	x.refused("alice", "POST", path+"/refuse", "", 409, "access_request.closed", "has it already")
	x.refused("claude", "POST", requestsPath, owner, 409, "access_request.held", "")

	// with the asker: disabled, and gone for good
	path = x.ask("helper", `"role": "oncall"`)
	if code, out := x.do("alice", "PATCH", "/api/v1/agents/helper", `{"disabled": true}`); code != 200 {
		t.Fatalf("disabling: %d %v", code, out)
	}
	x.refused("alice", "POST", path+"/grant", "", 409, "access_request.closed", "removed or disabled")
	if code, out := x.do("alice", "DELETE", "/api/v1/agents/helper", ""); code != 200 && code != 204 {
		t.Fatalf("deleting: %d %v", code, out)
	}
	x.make("helper", "alice", "readonly", store.NamedAccess())
	x.refused("helper", "GET", path, "", 404, "access_request.not_found", "") // another under the same name reads none of its
	x.refused("alice", "GET", path, "", 404, "access_request.not_found", "")
}

// TestAccessRequestRules holds who asks for what.
func TestAccessRequestRules(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	for _, r := range []struct{ body, says string }{
		{`{"reason": "x"}`, "one thing at a time"},
		{`{"role": "owner", "machines": ["db"], "reason": "x"}`, "one thing at a time"},
		{`{"role": "owner"}`, "reason"},
		{`{"role": "root", "reason": "x"}`, "role is one of"},
		{`{"role": "owner", "days": 3, "reason": "x"}`, "no end"},
		{`{"scopes": ["accounts:write"], "reason": "x"}`, "only a custom agent"},
		{`{"machines": ["nowhere"], "reason": "x"}`, "no machine is called nowhere"},
		{`{"clusters": ["nowhere"], "reason": "x"}`, "no cluster is called nowhere"},
		{`{"databases": ["Not a name"], "reason": "x"}`, "no database's name"},
		{`{"all": true, "machines": ["db"], "reason": "x"}`, "leave their names out"},
		{`{"clusters": ["shop"], "accounts": ["root"], "reason": "x"}`, "name the machines"},
		{`{"machines": ["db"], "days": 366, "reason": "x"}`, "at most 365"},
		{`{"machines": ["db"], "mode": "read", "reason": "x"}`, "mode goes with"},
		{`{"item": "a", "personal": true, "reason": "x"}`, "one of an item"},
		{`{"item": "a", "mode": "own", "reason": "x"}`, "mode is one of"},
		{`{"item": "a", "approver": "alice", "reason": "x"}`, ""},
	} {
		x.refused("claude", "POST", requestsPath, r.body, 400, "bad_input", r.says)
	}
	if n := len(x.e.Store.AccessRequests()); n != 0 {
		t.Errorf("%d requests kept of those refused", n)
	}
	// a token of its own is nobody who is given access
	script := x.e.Token(t, "script", "status:read", "machines:write")
	if code, out := x.c.do("POST", requestsPath, script, `{"role": "owner", "reason": "x"}`); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("a token of its own: %d %v", code, out)
	}
	if code, out := x.c.do("GET", "/api/v1/users", script, ""); code != 403 || strings.Contains(fmt.Sprint(out["error"]), "ask for it") {
		t.Errorf("a token of its own is told to ask: %d %v", code, out)
	}

	// an input request gives a value, never leave: it neither asks for access nor answers who does
	open := x.ask("helper", `"role": "oncall"`)
	for _, path := range []string{requestsPath, open + "/grant", open + "/refuse"} {
		x.refused("claude", "POST", "/api/v1/inputs", `{"method": "POST", "path": "`+path+`", "body": {"note": {"$input": "note"}}, "inputs": [{"name": "note", "label": "Note"}], "reason": "x"}`, 400, "bad_input", "nor ask for or give access")
	}

	// what is left to set up says that a role leaves steps out, and how to ask for more
	for who, says := range map[string]string{"claude": "; ask for it with request_access", "dana": "; ask for it on the console's Access requests page", "admin": "", "alice": ""} {
		code, out := x.do(who, "GET", "/api/v1/setup", "")
		if lacks, _ := out["lacks"].(string); code != 200 || (says == "") != (lacks == "") || !strings.Contains(lacks, says) {
			t.Errorf("%s reads what is left to set up: %d %v", who, code, out["lacks"])
		}
	}

	// a custom agent asks for scopes, which are added to those it has
	made, err := x.e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: "custom", Owner: "alice", Preset: store.PresetCustom, Scopes: []string{"status:read"}, TTL: 60 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	x.agent["custom"] = made.Secret
	if code, out := x.do("alice", "POST", x.ask("custom", `"scopes": ["alerts:write"]`)+"/grant", ""); code != 200 {
		t.Fatalf("granting scopes: %d %v", code, out)
	}
	if a, _ := x.e.Store.Agent("custom"); a.Preset != store.PresetCustom || !slices.Equal(a.Scopes, []string{"alerts:write", "status:read"}) {
		t.Errorf("the custom agent: %s %v", a.Preset, a.Scopes)
	}

	// at most 20 in a day
	for i := range store.MaxAccessRequests {
		x.ask("claude", fmt.Sprintf(`"machines": ["db"], "days": %d`, i+1))
	}
	x.refused("claude", "POST", requestsPath, `{"role": "owner", "reason": "x"}`, 429, "access_request.too_many", "")
	x.ask("custom", `"scopes": ["audit:read"]`) // each its own
	x.wait(25 * time.Hour)
	x.ask("claude", `"role": "owner"`)
}

// TestAccessRequestOfAPersonsOwn holds that nobody answers what their own person asked for, nor a person what they asked
// themselves; and that what giving asks of the giver, a recent sign-in, is asked here too.
func TestAccessRequestOfAPersonsOwn(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	x.refused("dana", "GET", "/api/v1/users", "", 403, "auth.scope", "; ask for it on the console's Access requests page")
	path := x.ask("dana", `"role": "owner"`)
	x.refused("dana", "POST", path+"/grant", "", 403, "access_request.own", "")
	x.refused("dana", "POST", path+"/refuse", "", 403, "access_request.own", "")
	x.refused("helper", "GET", path, "", 404, "access_request.not_found", "")

	x.wait(time.Hour) // alice signed in a while ago
	strong := x.ask("claude", `"role": "owner"`)
	x.refused("alice", "POST", strong+"/grant", "", 403, "auth.recent_sign_in", "")
	if got := x.state("claude", strong); got != "open" {
		t.Errorf("what was not given is %s", got)
	}
	if code, out := x.do("alice", "POST", "/api/v1/sign-in/confirm", `{"password": "correct horse battery"}`); code != 200 && code != 204 {
		t.Fatalf("the password: %d %v", code, out)
	}
	for _, path := range []string{strong, path} {
		if code, out := x.do("alice", "POST", path+"/grant", ""); code != 200 {
			t.Fatalf("granting: %d %v", code, out)
		}
	}
	if a, _ := x.e.Store.Account("dana"); a.Role != "owner" {
		t.Errorf("dana is %s", a.Role)
	}
	if a := x.audited("user_role"); len(a) != 1 || a[0].Actor != "alice" || a[0].Target != "dana" || !strings.HasPrefix(a[0].Reason, "access request ") {
		t.Errorf("user_role: %+v", a)
	}
	// her agent with the owner role gives what others ask for, as she would
	path = x.ask("bob", `"role": "operator"`)
	x.make("steward", "dana", "owner", store.AllAccess())
	if code, out := x.do("steward", "POST", path+"/grant", ""); code != 200 || out["answered_by"] != "dana / steward" {
		t.Errorf("by an agent that administers: %d %v", code, out)
	}
}

// TestAccessRequestSignIn: a sign-in that would not reach what it asks for, given or not, is told so instead; one that
// goes with its agent asks as the agent, and any credential of the agent reads the outcome.
func TestAccessRequestSignIn(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	signIn := func(g store.Grant) string {
		t.Helper()
		g.Agent, g.Client, g.ClientName, g.Expires = "claude", "lbc_x", "Client", time.Now().Add(24*time.Hour)
		made, err := x.e.Store.CreateGrant(g, false)
		if err != nil {
			t.Fatal(err)
		}
		return made.Access
	}
	x.agent["held"] = signIn(store.Grant{Preset: "readonly"})
	x.agent["going"] = signIn(store.Grant{MachineAccess: store.AllMachines()}) // as its consent leaves it when the agent has not all
	x.refused("held", "POST", requestsPath, `{"role": "owner", "reason": "x"}`, 409, "access_request.sign_in", "sign in to Beacon again")
	x.refused("going", "POST", requestsPath, `{"clusters": ["shop"], "reason": "x"}`, 409, "access_request.sign_in", "a token of the agent")
	path := x.ask("going", `"role": "owner"`)
	for _, who := range []string{"claude", "held"} {
		if got := x.state(who, path); got != "open" {
			t.Errorf("as %s reads it: %s", who, got)
		}
	}
	if code, out := x.do("alice", "POST", path+"/grant", ""); code != 200 {
		t.Fatalf("granting: %d %v", code, out)
	}
	if code, out := x.do("going", "GET", "/api/v1/users", ""); code != 200 {
		t.Errorf("with the role, by the sign-in that asked: %d %v", code, out)
	}
}

// TestAccessRequestIsRecorded: what the operation log cannot take is not asked, and not answered.
func TestAccessRequestIsRecorded(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	path := x.ask("claude", `"role": "owner"`)
	db := x.e.Store.Storage().Handle()
	if _, err := db.Exec("CREATE TRIGGER reject_audit BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT, 'test write rejection'); END"); err != nil {
		t.Fatal(err)
	}
	for who, r := range map[string][3]string{"claude": {"POST", requestsPath, `{"machines": ["db"], "reason": "x"}`}, "alice": {"POST", path + "/refuse", ""}} {
		x.refused(who, r[0], r[1], r[2], 503, "audit.not_recorded", "")
	}
	if code, _ := x.do("alice", "POST", path+"/grant", ""); code < 400 {
		t.Errorf("granting: %d", code)
	}
	if a, _ := x.e.Store.Agent("claude"); a.Preset != "operator" || x.state("claude", path) != "open" || len(x.e.Store.AccessRequests()) != 1 {
		t.Errorf("without a record: %s, %s, %d requests", a.Preset, x.state("claude", path), len(x.e.Store.AccessRequests()))
	}
}

// TestAccessRequestByEmail: the agent's own person is told when they may give it, and else everyone who may; a person who
// asked is told what became of it.
func TestAccessRequestByEmail(t *testing.T) {
	t.Parallel()
	env := newMailEnv(t)
	env.setMailServer(t, env.e.Token(t, "admin", "status:read", "accounts:write", "config:write"))
	for _, who := range []string{"alice", "bob"} {
		if _, _, err := env.e.Store.SetEmail(who, who+"@example.com", nil); err != nil {
			t.Fatal(err)
		}
		code, _, err := env.e.Store.CreateVerifyLink(who)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.e.Store.VerifyEmail(code, nil); err != nil {
			t.Fatal(err)
		}
	}
	agent := func(name, preset string) string {
		t.Helper()
		made, err := env.e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: name, Owner: "bob", Preset: preset, TTL: 24 * time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return made.Secret
	}
	letters := 0
	told := func(want, subject, says string) {
		t.Helper()
		letters++
		got := env.delivered(t, letters)
		last := got[len(got)-1]
		about, text := textOf(t, last.Data)
		if len(got) != letters || !slices.Equal(last.To, []string{want}) || about != subject || !strings.Contains(text, says) || !strings.Contains(text, "https://beacon.example.com/workspace/access-requests/") {
			t.Errorf("letter %d of %d to %v: %s\n%s", letters, len(got), last.To, about, text)
		}
	}
	if code, out := env.c.do("POST", requestsPath, agent("watch", "readonly"), `{"role": "oncall", "reason": "To take alerts over"}`); code != 201 {
		t.Fatalf("asking: %d %v", code, out)
	}
	told("bob@example.com", "bob / watch asks for access", "To take alerts over")

	bob, alice := &browser{c: env.c}, &browser{c: env.c}
	for name, b := range map[string]*browser{"alice": alice, "bob": bob} {
		if code, out := b.do("POST", "/api/v1/sign-in", `{"username": "`+name+`", "password": "correct horse battery"}`); code != 200 {
			t.Fatalf("signing in: %d %v", code, out)
		}
	}
	code, out := bob.do("POST", requestsPath, `{"role": "operator", "reason": "I look after the machines now"}`)
	if code != 201 {
		t.Fatalf("asking: %d %v", code, out)
	}
	told("alice@example.com", "bob asks for access", "Operator role")
	if code, out := alice.do("POST", requestsPath+"/"+fmt.Sprint(out["id"])+"/refuse", `{"note": "Dana does"}`); code != 200 {
		t.Fatalf("refusing: %d %v", code, out)
	}
	told("bob@example.com", "alice refused the access you asked for", "Dana does")
}
