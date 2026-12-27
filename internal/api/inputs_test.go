package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// inputsEnv is the API with channels and a vault for alice, an owner; bob, on call, with his agent codex; and
// carol, another owner, with her agent builder, which has some scopes alone. All three are signed in, on a clock the test moves.
type inputsEnv struct {
	t              *testing.T
	e              *testutil.Env
	c              client
	s              *Server
	alice, bob     *browser
	carol          *browser
	codex, builder string // the agents' tokens
	log            *lockedBuffer
	wait           func(time.Duration)
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newInputsEnv(t *testing.T) *inputsEnv {
	t.Helper()
	e := testutil.New(t)
	x := &inputsEnv{t: t, e: e, log: &lockedBuffer{}}
	x.codex = people(t, e)
	cli := bridge.Actor{Name: "cli:root", Via: "cli"}
	inv, err := e.Bridge.Invite(t.Context(), cli, "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(inv.URL)
	if _, err := e.Bridge.Join(t.Context(), u.Query().Get("code"), "carol", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	x.builder = x.agent("builder", "carol", store.PresetCustom)

	var mu sync.Mutex
	var shift time.Duration
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return time.Now().Add(shift) }
	x.wait = func(d time.Duration) { mu.Lock(); defer mu.Unlock(); shift += d }
	e.Store.SetClock(now)
	e.Store.SetInputKey(twoFactorKey(t))
	log := slog.New(slog.NewJSONHandler(x.log, nil))
	ch, err := channels.New(channels.Deps{Store: e.Store, Key: make([]byte, 32), Bridge: e.Bridge})
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(bytes.Repeat([]byte{7}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir(), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	x.s = &Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store, Now: now}, Log: log, Channels: ch, Vault: v}
	x.s.Console = cookieConsole{x.s}
	mux := http.NewServeMux()
	x.s.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	x.c = client{t, srv}
	x.signIn()
	return x
}

func (x *inputsEnv) signIn() {
	x.t.Helper()
	x.alice, x.bob, x.carol = &browser{c: x.c}, &browser{c: x.c}, &browser{c: x.c}
	for name, b := range map[string]*browser{"alice": x.alice, "bob": x.bob, "carol": x.carol} {
		if code, out := b.do("POST", "/api/v1/sign-in", `{"username": "`+name+`", "password": "correct horse battery"}`); code != 200 {
			x.t.Fatalf("%s signing in: %d %v", name, code, out)
		}
	}
}

func (x *inputsEnv) agent(name, owner, preset string) (token string) {
	x.t.Helper()
	in := bridge.AgentInput{Name: name, Owner: owner, Preset: preset, TTL: 60 * 24 * time.Hour}
	if preset == store.PresetCustom {
		in.Scopes = []string{"status:read", "config:write", "alerts:write", vault.UseScope}
	}
	out, err := x.e.Bridge.CreateAgent(context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"}, in)
	if err != nil {
		x.t.Fatal(err)
	}
	return out.Secret
}

// ask has token ask for the call; the request's id.
func (x *inputsEnv) ask(token, body string) string {
	x.t.Helper()
	code, out := x.c.do("POST", "/api/v1/inputs", token, body)
	id, _ := out["id"].(string)
	if code != 201 || id == "" || out["state"] != "open" || !strings.HasSuffix(out["url"].(string), "/workspace/inputs/"+id) {
		x.t.Fatalf("asking: %d %v", code, out)
	}
	return id
}

func (x *inputsEnv) channels() []string {
	x.t.Helper()
	var ids []string
	for _, c := range x.s.Channels.List() {
		ids = append(ids, c.ID)
	}
	return ids
}

const (
	botToken   = `987654:Sup3r-s3cret/token+x&y"z`
	askChannel = `{"method": "POST", "path": "/api/v1/notification-channels", "reason": "Alerts should reach the ops chat",
		"body": {"name": "Ops chat", "type": "telegram", "settings": {"chat_id": "-100123"}, "secrets": {"bot_token": {"$input": "token"}}},
		"inputs": [{"name": "token", "label": "Bot token", "hint": "From BotFather"}]}`
)

func values(kv ...string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	b, _ := json.Marshal(map[string]any{"values": m})
	return string(b)
}

// fill has b fill in the request id with the values, as the page does: having read what the call changes.
func (b *browser) fill(id string, kv ...string) (int, map[string]any) {
	b.c.t.Helper()
	_, seen := b.do("GET", "/api/v1/inputs/"+id, "")
	target, _ := seen["target"].(map[string]any)
	version, _ := target["version"].(string)
	return b.do("POST", "/api/v1/inputs/"+id+"/fill", strings.TrimSuffix(values(kv...), "}")+`, "target": "`+version+`"}`)
}

// everywhere are the places a value of an input request may not be found in: the database but for what the
// call was for, Beacon's log and the chat.
func (x *inputsEnv) everywhere(value string) []string {
	x.t.Helper()
	return append(whereKept(x.t, x.e, value), whereSaid(value, map[string]string{"the log": x.log.String(), "the chat": strings.Join(x.e.Bot.Texts, "\n")})...)
}

// whereSaid are the texts that hold value, as it is or as JSON writes it.
func whereSaid(value string, texts map[string]string) (found []string) {
	inJSON, _ := json.Marshal(value)
	for where, text := range texts {
		if strings.Contains(text, value) || strings.Contains(text, strings.Trim(string(inJSON), `"`)) {
			found = append(found, where)
		}
	}
	return found
}

// recordTables are the tables of what happened, beside the keys.
var recordTables = []string{"audit_events", "secret_uses", "ssh_commands", "ssh_transfers"}

// whereKept are the records of the database that hold value in the open.
func whereKept(t *testing.T, e *testutil.Env, value string) []string {
	t.Helper()
	var found []string
	inJSON, _ := json.Marshal(value)
	in := func(where, text string) {
		if strings.Contains(text, value) || strings.Contains(text, strings.Trim(string(inJSON), `"`)) {
			found = append(found, where)
		}
	}
	db := e.Store.Storage().Handle()
	rows, err := db.Query("SELECT bucket || '/' || k, v FROM kv")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k string
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		in(k, string(v))
	}
	if err := rows.Err(); err != nil { // a read that ended early proves nothing
		t.Fatal(err)
	}
	for _, table := range recordTables {
		rows, err := db.Query("SELECT action || ' ' || object || ' ' || detail || ' ' || reason || ' ' || context FROM " + table)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var text string
			if err := rows.Scan(&text); err != nil {
				t.Fatal(err)
			}
			in(table+": "+text, text)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()
	}
	return found
}

// journal keeps, from now on, every value the database's keys are given, also one that is written over or removed
// before anybody looks, and answers what reads them all, with what is on record: for a test of many values, which looks
// once at the end instead of after each.
func journal(t *testing.T, e *testutil.Env) func() map[string]string {
	t.Helper()
	db, ok := e.Store.Storage().(interface{ WriteHandle() *sql.DB })
	if !ok {
		t.Fatal("the database has no write handle")
	}
	for _, q := range []string{
		"CREATE TABLE written (k TEXT, v BLOB)",
		"INSERT INTO written SELECT bucket || '/' || k, v FROM kv",
		"CREATE TRIGGER written_new AFTER INSERT ON kv BEGIN INSERT INTO written VALUES (NEW.bucket || '/' || NEW.k, NEW.v); END",
		"CREATE TRIGGER written_over AFTER UPDATE ON kv BEGIN INSERT INTO written VALUES (NEW.bucket || '/' || NEW.k, NEW.v); END",
	} {
		if _, err := db.WriteHandle().ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	return func() map[string]string {
		out := map[string]string{}
		read := func(q string) {
			rows, err := db.WriteHandle().QueryContext(t.Context(), q)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var k, v string
				if err := rows.Scan(&k, &v); err != nil {
					t.Fatal(err)
				}
				out[k] = v
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
		}
		read("SELECT k || ' ' || rowid, v FROM written")
		for _, table := range recordTables {
			const text = "action || ' ' || object || ' ' || detail || ' ' || reason || ' ' || context"
			read("SELECT '" + table + ": ' || " + text + " || ' ' || rowid, " + text + " FROM " + table)
		}
		return out
	}
}

// A finder looks for many values in a text at once, each as it is, as JSON writes it and in base64: what they are of, by
// the form, by its first characters. Of a value of several lines the longest says whether a part of it is there.
type finder map[string]map[string]string

const finderStart = 6

func (f finder) add(what, value string) {
	mark := slices.MaxFunc(strings.Split(value, "\n"), func(a, b string) int { return len(a) - len(b) })
	inJSON, _ := json.Marshal(mark)
	plainJSON := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(mark) // <, > and & as they are
	for _, form := range []string{mark, strings.Trim(string(inJSON), `"`), plainJSON, base64.StdEncoding.EncodeToString([]byte(value))} {
		start := form[:finderStart]
		if f[start] == nil {
			f[start] = map[string]string{}
		}
		if f[start][form] == "" { // the first that has it is named
			f[start][form] = what
		}
	}
}

func (f finder) in(text string) (found []string) {
	for i := range max(0, len(text)-finderStart+1) {
		for form, what := range f[text[i:i+finderStart]] {
			if strings.HasPrefix(text[i:], form) && !slices.Contains(found, what) {
				found = append(found, what)
			}
		}
	}
	slices.Sort(found)
	return found
}

// TestInputFilled: an agent prepares a call, its person sees where the value goes and fills it in, the call
// is made as the agent, and the agent reads what came of it: its status, and what names what it made.
func TestInputFilled(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	id := x.ask(x.builder, askChannel)
	path := "/api/v1/inputs/" + id

	code, seen := x.carol.do("GET", path, "")
	if code != 200 || seen["asker"] != "carol / builder" || seen["agent"] != "builder" || seen["to"] != "carol" || seen["reason"] != "Alerts should reach the ops chat" ||
		seen["method"] != "POST" || seen["path"] != "/api/v1/notification-channels" || seen["summary"] == nil {
		t.Fatalf("what the person sees: %d %v", code, seen)
	}
	field := seen["inputs"].([]any)[0].(map[string]any)
	if field["label"] != "Bot token" || field["secret"] != true || fmt.Sprint(field["places"]) != "[secrets.bot_token]" {
		t.Errorf("the field: %v", field)
	}
	if body := fmt.Sprint(seen["body"]); !strings.Contains(body, "map[$input:token]") || !strings.Contains(body, "-100123") {
		t.Errorf("the body with its blank: %v", body)
	}
	if code, out := x.carol.do("GET", "/api/v1/inputs?agent=builder", ""); code != 200 || len(out["inputs"].([]any)) != 1 {
		t.Errorf("her list: %d %v", code, out)
	}

	code, done := x.carol.do("POST", path+"/fill", values("token", botToken))
	if code != 200 || done["state"] != "done" || done["status"] != 201.0 || done["answered_by"] != "carol" || done["body"] != nil {
		t.Fatalf("filled in: %d %v", code, done)
	}
	if got := x.channels(); !slices.Equal(got, []string{"ops-chat"}) {
		t.Fatalf("the channels: %v", got)
	}
	code, out := x.c.do("GET", path, x.builder, "")
	answer, _ := out["answer"].(map[string]any)
	if code != 200 || out["state"] != "done" || out["status"] != 201.0 || !maps.Equal(answer, map[string]any{"id": "ops-chat", "name": "Ops chat", "version": 1.0}) {
		t.Fatalf("what the agent reads: %d %v", code, out)
	}
	if code, out := x.c.do("GET", "/api/v1/inputs", x.builder, ""); code != 200 || len(out["inputs"].([]any)) != 1 || strings.Contains(jsonText(out), "ops-chat") {
		t.Errorf("the agent's list: %d %v", code, out)
	}
	if code, out := x.carol.do("GET", "/api/v1/inputs", ""); code != 200 || len(out["inputs"].([]any)) != 0 {
		t.Errorf("an answered request waits for nobody: %d %v", code, out)
	}
	if found := x.everywhere(botToken); len(found) > 0 {
		t.Errorf("the value is in %q", found)
	}

	// the operation log: who asked, who filled it in, and the call as the agent's own
	by := map[string]store.AuditEntry{}
	for _, a := range x.e.Store.AuditLog(50) {
		by[a.Action] = a
	}
	if a := by["input_request"]; a.Actor != "carol / builder" || a.Target != id || !strings.Contains(a.Detail, "POST /api/v1/notification-channels: token") {
		t.Errorf("input_request: %+v", a)
	}
	if a := by["input_fill"]; a.Actor != "carol" || a.Via != "console" || a.Target != id || !strings.Contains(a.Detail, "carol / builder") {
		t.Errorf("input_fill: %+v", a)
	}
	// whose object is what the call does, in the reader's words, there and in the timeline
	for _, action := range []string{"input_request", "input_fill"} {
		if name := callAsked(i18n.EN, action, by[action].Detail); name != "Add a notification channel" {
			t.Errorf("%s: called %q", action, name)
		}
	}
	_, line := x.carol.do("GET", "/api/v1/timeline?kinds=config", "")
	if text := jsonText(line); strings.Count(text, "target_nameAdd a notification channel") != 2 {
		t.Errorf("the timeline: %s", text)
	}
	made := false
	for action, a := range by {
		if strings.Contains(action, "channel") {
			made = a.Actor == "carol / builder"
		}
	}
	if !made {
		t.Errorf("the call was not recorded as the agent's: %+v", by)
	}
}

// TestOnlyPeopleFillInputs: no agent and no token fills in or declines a request, its own or another's,
// whatever its role, and it does not learn whether there is one.
func TestOnlyPeopleFillInputs(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	id := x.ask(x.builder, askChannel)
	steward := x.agent("steward", "alice", "owner")
	script := x.e.Token(t, "script", store.PeopleScopes...)
	for who, token := range map[string]string{"the agent itself": x.builder, "another agent": x.codex, "an owner's agent": steward, "a token with every scope": script} {
		for _, target := range []string{id, "no-such-request"} {
			for what, body := range map[string]string{"fill": values("token", "x"), "decline": `{"note": "no"}`} {
				if code, out := x.c.do("POST", "/api/v1/inputs/"+target+"/"+what, token, body); code != 403 || out["code"] != "auth.person_required" {
					t.Errorf("%s, %s %s: %d %v", who, what, target, code, out)
				}
			}
		}
		if token == x.builder {
			continue
		}
		if code, out := x.c.do("GET", "/api/v1/inputs/"+id, token, ""); code != 404 || out["code"] != "input.not_found" {
			t.Errorf("%s reads it: %d %v", who, code, out)
		}
		if code, out := x.c.do("GET", "/api/v1/inputs", token, ""); code != 200 || len(out["inputs"].([]any)) != 0 {
			t.Errorf("%s lists it: %d %v", who, code, out)
		}
	}
	if code, out := x.c.do("GET", "/api/v1/inputs/"+id, x.builder, ""); code != 200 || out["state"] != "open" || len(x.channels()) != 0 {
		t.Errorf("a refused answer changed something: %d %v %v", code, out, x.channels())
	}
}

// TestOtherPeoplesInputs: a person who is not asked cannot tell a request from none, whatever their role; the one
// asked is the agent's own person, or one with the owner role whom it names, for as long as they have it.
func TestOtherPeoplesInputs(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	id := x.ask(x.builder, askChannel)
	for _, target := range []string{id, "no-such-request"} {
		for _, call := range []struct{ method, path, body string }{{"GET", "", ""}, {"POST", "/fill", values("token", botToken)}, {"POST", "/decline", ""}} {
			for who, b := range map[string]*browser{"bob": x.bob, "alice, an owner who is not asked": x.alice} {
				if code, out := b.do(call.method, "/api/v1/inputs/"+target+call.path, call.body); code != 404 || out["code"] != "input.not_found" {
					t.Errorf("%s: %s %s%s: %d %v", who, call.method, target, call.path, code, out)
				}
			}
		}
	}
	for who, b := range map[string]*browser{"bob": x.bob, "alice": x.alice} {
		if code, out := b.do("GET", "/api/v1/inputs", ""); code != 200 || len(out["inputs"].([]any)) != 0 {
			t.Errorf("%s's list: %d %v", who, code, out)
		}
		if code, out := b.do("GET", "/api/v1/overview", ""); code != 200 || strings.Contains(jsonText(out), id) {
			t.Errorf("%s's overview: %d %v", who, code, out)
		}
	}
	if code, out := x.carol.do("GET", "/api/v1/overview", ""); code != 200 || !strings.Contains(jsonText(out), id) {
		t.Errorf("carol's overview: %d %v", code, out)
	}

	// one it names: alice alone, and only while she administers
	id = x.ask(x.builder, askAlice)
	if code, out := x.carol.do("GET", "/api/v1/inputs/"+id, ""); code != 404 {
		t.Errorf("the agent's own person, who is not asked: %d %v", code, out)
	}
	if code, out := x.alice.fill(id, "token", botToken); code != 200 || out["status"] != 201.0 {
		t.Errorf("an owner who is asked: %d %v", code, out)
	}
	id = x.ask(x.builder, askAlice)
	if code, out := x.carol.do("PATCH", "/api/v1/users/alice", `{"role": "operator"}`); code != 200 {
		t.Fatalf("alice's role: %d %v", code, out)
	}
	if code, out := x.alice.do("GET", "/api/v1/inputs/"+id, ""); code != 404 {
		t.Errorf("alice, who is no owner now: %d %v", code, out)
	}
	if code, out := x.alice.do("POST", "/api/v1/inputs/"+id+"/fill", values("token", botToken)); code != 404 {
		t.Errorf("alice, who is no owner now, fills it in: %d %v", code, out)
	}
	if code, out := x.carol.do("PATCH", "/api/v1/users/alice", `{"role": "owner"}`); code != 200 {
		t.Fatalf("alice's role: %d %v", code, out)
	}

	id = x.ask(x.codex, `{"method": "POST", "path": "/api/v1/alerts/`+testutil.GroupID()+`/notes", "reason": "r", "body": {"text": {"$input": "v"}}, "inputs": [{"name": "v", "label": "l", "secret": false}]}`)
	if code, out := x.bob.do("POST", "/api/v1/inputs/"+id+"/fill", values("v", "as told")); code != 200 || out["status"] != 201.0 {
		t.Errorf("bob, for his own agent: %d %v", code, out)
	}
	if code, out := x.carol.do("POST", "/api/v1/inputs", askChannel); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a person asks: %d %v", code, out)
	}

	// whom to ask: the agent's own person or one with the owner role
	for to, want := range map[string]int{"alice": 201, "carol": 201, "bob": 400, "nobody": 400} {
		if code, out := x.c.do("POST", "/api/v1/inputs", x.builder, strings.Replace(askChannel, `"reason"`, `"to": "`+to+`", "reason"`, 1)); code != want {
			t.Errorf("asking %s: %d %v", to, code, out)
		}
	}
	script := x.e.Token(t, "script", "status:read", "config:write") // nobody's: it says whom
	if code, out := x.c.do("POST", "/api/v1/inputs", script, askChannel); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "to is the username") {
		t.Errorf("a token of its own asks nobody: %d %v", code, out)
	}
}

// TestPlainInputIsData: a value that is no secret stands anywhere and is what the field holds, for whoever reads it
// there; the same field takes no secret, and the refusal says what the operation has instead.
func TestPlainInputIsData(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	note := `{"method": "POST", "path": "/api/v1/alerts/` + testutil.GroupID() + `/notes", "reason": "r", "body": {"text": {"$input": "v"}}, "inputs": [{"name": "v", "label": "l", "secret": false}]}`
	if code, out := x.c.do("POST", "/api/v1/inputs", x.builder, strings.Replace(note, `, "secret": false`, "", 1)); code != 400 || out["code"] != "input.not_secret_field" ||
		!strings.Contains(fmt.Sprint(out["error"]), "text of POST /api/v1/alerts/{id}/notes can be read later, so it takes no secret; it has no field for a secret") {
		t.Errorf("a secret in a note: %d %v", code, out)
	}
	id := x.ask(x.builder, note)
	if code, out := x.carol.fill(id, "v", "Zebra-Quartz-77"); code != 200 || out["status"] != 201.0 {
		t.Fatalf("filled in: %d %v", code, out)
	}
	if chat := strings.Join(x.e.Bot.Texts, "\n"); !strings.Contains(chat, "Zebra-Quartz-77") {
		t.Errorf("the note is not echoed as any note is: %s", chat)
	}
	if _, read := x.c.do("GET", "/api/v1/inputs/"+id, x.builder, ""); strings.Contains(jsonText(read), "Zebra-Quartz-77") {
		t.Errorf("the outcome has more of the answer than what names the thing: %v", read)
	}
}

// TestInputRoutes: a call goes to a route of this API that an agent calls with JSON, and to nothing else.
func TestInputRoutes(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	ask := func(method, path string) (int, map[string]any) {
		b, _ := json.Marshal(map[string]any{"method": method, "path": path, "reason": "r", "body": map[string]any{"a": map[string]any{"$input": "v"}},
			"inputs": []any{map[string]any{"name": "v", "label": "l"}}})
		return x.c.do("POST", "/api/v1/inputs", x.builder, string(b))
	}
	for _, bad := range []struct{ method, path string }{
		{"POST", "https://example.com/api/v1/notification-channels"},
		{"POST", "//example.com/api/v1/notification-channels"},
		{"POST", "/mcp"},
		{"POST", "/k8s/prod/api/v1/namespaces"},
		{"POST", "/api/v2/notification-channels"},
		{"POST", "/api/v1/../../mcp"},
		{"POST", "/api/v1/notification-channels/../inputs"},
		{"POST", "/api/v1/%2e%2e/%2e%2e/mcp"},
		{"POST", "/api/v1/%69nputs"},
		{"POST", "/api/v1/alerts%2Fx/notes"},
		{"POST", "/api/v1//notification-channels"},
		{"POST", "/api/v1/notification-channels/"},
		{"POST", "/api/v1/notification-channels#x"},
		{"POST", `/api/v1\notification-channels`},
		{"POST", "/api/v1/notification-channels?a=%E2%80%AEx"},
		{"POST", "/api/v1/tags/\u202e"},
		{"POST", "/api/v1/notification-channels\r\nX-Beacon-Run: a"},
		{"POST", "/api/v1/no-such-route"},
		{"POST", "/api/v1/inputs"},
		{"POST", "/api/v1/inputs/abc/fill"},
		{"POST", "/api/v1/inputs/abc/decline"},
		{"POST", "/api/v1/sign-in"},
		{"POST", "/api/v1/links/abc"},
		{"POST", "/api/v1/devices/token"},
		{"POST", "/api/v1/me/two-factor"},
		{"PUT", "/api/v1/me/password"},
		{"GET", "/api/v1/alerts"},
		{"DELETE", "/api/v1/agents/codex"},
		{"CONNECT", "/api/v1/notification-channels"},
		{"post", "/api/v1/notification-channels"},
		{"", ""},
	} {
		if code, out := ask(bad.method, bad.path); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s %q: %d %v", bad.method, bad.path, code, out)
		}
	}
	// nothing that is run or written on a machine, on record as it is, takes a value
	machines := regexp.MustCompile(`/(run|search|files|jobs|job-schedules)(/|$)`)
	n := 0
	for _, r := range Routes {
		method, path, _ := strings.Cut(r, " ")
		if method == "GET" || method == "DELETE" || !machines.MatchString(path) || strings.HasSuffix(path, "/stop") {
			continue
		}
		n++
		for _, name := range []string{"name", "id", "namespace", "pod"} {
			path = strings.ReplaceAll(path, "{"+name+"}", "x")
		}
		if code, out := ask(method, path); code != 400 || !regexp.MustCompile("recorded with it|no such route").MatchString(fmt.Sprint(out["error"])) {
			t.Errorf("%s: %d %v", r, code, out)
		}
	}
	if n < 13 {
		t.Errorf("only %d routes run or write something on a machine", n)
	}
	served := map[string]bool{}
	for _, r := range Routes {
		served[r] = true
	}
	for r := range onMachines {
		if !served[r] {
			t.Errorf("%s is not a route", r)
		}
	}
	if o, err := x.s.inputRoute("POST", "/api/v1/notification-channels"); err != nil || o.Summary == "" {
		t.Errorf("adding a channel: %+v %v", o, err)
	}
}

// TestInputBody: every blank is asked for, every value has a place, and nothing looks like a blank that is
// none; the places are the body's own.
func TestInputBody(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	ask := func(body, inputs string) (int, map[string]any) {
		return x.c.do("POST", "/api/v1/inputs", x.builder, `{"method": "POST", "path": "/api/v1/notification-channels", "reason": "r", "body": `+body+`, "inputs": `+inputs+`}`)
	}
	const v = `[{"name": "v", "label": "l"}]`
	for body, inputs := range map[string]string{
		`{"a": 1}`:                                     v,
		`{"$input": "v"}`:                              v,
		`{"a": {"$input": "v", "b": 1}}`:               v,
		`{"a": {"$input": 1}}`:                         v,
		`{"a": {"$input": "w"}}`:                       v,
		`{"a": {"$input": "v"}, "b": {"$input": "w"}}`: v,
		`[{"$input": "v"}]`:                            v,
		`"v"`:                                          v,
		`null`:                                         v,
		`{"a": {"$input": "v"}} `:                      `[]`,
		`{"a": {"$input": "v"}}  `:                     `[{"name": "v", "label": "l"}, {"name": "v", "label": "m"}]`,
		`{"a": {"$input": "v"}}   `:                    `[{"name": "v", "label": "\u202e\u200b"}]`,
		`{"a": {"$input": "v v"}}`:                     `[{"name": "v v", "label": "l"}]`,
		`{"a": {"$input": "v"}, "b": "` + strings.Repeat("x", maxInputBody) + `"}`: v,
	} {
		if code, out := ask(body, inputs); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%.60s %s: %d %v", body, inputs, code, out)
		}
	}
	code, out := x.c.do("POST", "/api/v1/inputs", x.builder, `{"method": "PATCH", "path": "/api/v1/vault/items/none", "reason": "r", "body": {"list": 1}, "inputs": `+v+`}`)
	if code != 400 {
		t.Errorf("a body without its blank: %d %v", code, out)
	}
	found := map[string][]string{}
	doc, _ := decodeBody([]byte(`{"list": [1, {"deep": {"$input": "v"}}], "odd key\u202e": {"$input": "v"}, "plain": {"$input": "v"}}`))
	if err := places(doc, "", found); err != nil || fmt.Sprint(found["v"]) != `[list[1].deep ["odd key\u202e"] plain]` {
		t.Errorf("the places: %v %v", found, err)
	}
	code, out = ask(`{"name": {"$input": "v"}, "type": "telegram", "settings": {"chat_id": "1"}, "secrets": {"bot_token": {"$input": "v"}}}`, `[{"name": "v", "label": "Name\u202e of it", "secret": false, "multiline": true}]`)
	if code != 201 {
		t.Fatalf("%d %v", code, out)
	}
	f := out["inputs"].([]any)[0].(map[string]any)
	if got := fmt.Sprint(f["places"]); got != `[name secrets.bot_token]` || f["label"] != "Name of it" || f["secret"] != false || f["multiline"] != true {
		t.Errorf("the field: %v", f)
	}

	// what a person gives: every value, and no more
	path := "/api/v1/inputs/" + out["id"].(string) + "/fill"
	for _, bad := range []string{`{}`, values(), values("w", "x"), values("v", ""), values("v", " \n"), values("v", "x", "w", "y"), values("v", "a\x00b"),
		values("v", strings.Repeat("x", maxInputValue+1))} {
		if code, out := x.carol.do("POST", path, bad); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%.60s: %d %v", bad, code, out)
		}
	}
	id := x.ask(x.builder, askChannel)
	if code, out := x.carol.do("POST", "/api/v1/inputs/"+id+"/fill", values("token", "two\nlines")); code != 400 {
		t.Errorf("two lines in a field of one: %d %v", code, out)
	}
	if code, out := x.carol.do("GET", "/api/v1/inputs/"+id, ""); code != 200 || out["state"] != "open" {
		t.Errorf("a refused value closed the request: %d %v", code, out)
	}
}

// TestInputCallIsTheAgents: the call has the agent's rights as they are when it is made, whoever fills the
// request in, and never the person's.
func TestInputCallIsTheAgents(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	// a call the agent may not make is refused when it asks
	if code, out := x.c.do("POST", "/api/v1/inputs", x.codex, askChannel); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("a call beyond the agent: %d %v", code, out)
	}
	// one whose handler decides is refused when it is made, though alice may do it
	id := x.ask(x.builder, `{"method": "POST", "path": "/api/v1/agents", "reason": "r", "to": "alice", "body": {"name": {"$input": "n"}, "owner": "alice", "preset": "owner"}, "inputs": [{"name": "n", "label": "Name", "secret": false}]}`)
	if code, out := x.alice.do("POST", "/api/v1/inputs/"+id+"/fill", values("n", "mole-agent")); code != 200 || out["status"] != 403.0 {
		t.Errorf("an agent for alice: %d %v", code, out)
	}
	if _, ok := x.e.Store.Agent("mole-agent"); ok {
		t.Error("the call was made with the person's rights")
	}
	// rights taken since it asked
	id = x.ask(x.builder, askAlice)
	if code, out := x.alice.do("PATCH", "/api/v1/agents/builder", `{"preset": "readonly"}`); code != 200 {
		t.Fatalf("narrowing the agent: %d %v", code, out)
	}
	code, out := x.alice.do("POST", "/api/v1/inputs/"+id+"/fill", values("token", botToken))
	if code != 200 || out["state"] != "done" || out["status"] != 403.0 || !strings.Contains(fmt.Sprint(out["error"]), "config:write") || len(x.channels()) != 0 {
		t.Errorf("a narrowed agent: %d %v %v", code, out, x.channels())
	}
}

// askAlice asks alice, an owner, instead of the agent's own person.
var askAlice = strings.Replace(askChannel, `"reason"`, `"to": "alice", "reason"`, 1)

// TestInputAskerEnded: once the credential that asked works no more, no call is made, whatever else of the
// agent's still works.
func TestInputAskerEnded(t *testing.T) {
	t.Parallel()
	for what, end := range map[string]func(x *inputsEnv){
		"its token revoked": func(x *inputsEnv) {
			tokens := x.e.Store.AgentTokens("builder")
			if _, _, err := x.e.Store.CreateAgentToken("builder", 60*24*time.Hour, "test"); err != nil {
				x.t.Fatal(err)
			}
			if err := x.e.Store.RevokeToken(tokens[0].Name); err != nil {
				x.t.Fatal(err)
			}
		},
		"its agent disabled": func(x *inputsEnv) {
			if code, out := x.alice.do("PATCH", "/api/v1/agents/builder", `{"disabled": true}`); code != 200 {
				x.t.Fatalf("%d %v", code, out)
			}
			if code, out := x.c.do("POST", "/api/v1/inputs", x.builder, askChannel); code != 403 || out["code"] != "agent.disabled" {
				x.t.Errorf("a disabled agent asks: %d %v", code, out)
			}
		},
		"its agent past its end": func(x *inputsEnv) {
			if _, err := x.e.Store.UpdateAgent("builder", func(a *store.Agent) error { a.Ends = x.s.Auth.now().Add(time.Minute); return nil }); err != nil {
				x.t.Fatal(err)
			}
			x.wait(2 * time.Minute)
			if code, out := x.c.do("POST", "/api/v1/inputs", x.builder, askChannel); code != 401 {
				x.t.Errorf("an agent that ended asks: %d %v", code, out)
			}
		},
		"its owner disabled": func(x *inputsEnv) {
			if code, out := x.alice.do("PATCH", "/api/v1/users/carol", `{"disabled": true}`); code != 200 {
				x.t.Fatalf("%d %v", code, out)
			}
		},
	} {
		x := newInputsEnv(t)
		id := x.ask(x.builder, askAlice)
		end(x)
		if code, out := x.alice.do("POST", "/api/v1/inputs/"+id+"/fill", values("token", botToken)); code != 409 || out["code"] != "input.closed" || len(x.channels()) != 0 {
			t.Errorf("%s: %d %v %v", what, code, out, x.channels())
		}
		if code, out := x.alice.do("GET", "/api/v1/inputs/"+id, ""); code != 200 || out["state"] != "expired" {
			t.Errorf("%s, read: %d %v", what, code, out)
		}
		if code, out := x.alice.do("GET", "/api/v1/inputs", ""); code != 200 || len(out["inputs"].([]any)) != 0 {
			t.Errorf("%s, listed: %d %v", what, code, out)
		}
	}

	// an agent, and a token, made again under the same name have no part in it
	x := newInputsEnv(t)
	script := x.e.Token(t, "script", "status:read", "config:write")
	gone, own := x.ask(x.builder, askChannel), x.ask(script, askAlice)
	if code, out := x.alice.do("DELETE", "/api/v1/agents/builder", ""); code != 200 && code != 204 {
		t.Fatalf("%d %v", code, out)
	}
	if err := x.e.Store.RevokeToken("script"); err != nil {
		t.Fatal(err)
	}
	x.wait(time.Second)
	again, script := x.agent("builder", "carol", store.PresetCustom), x.e.Token(t, "script", "status:read", "config:write")
	if code, out := x.c.do("GET", "/api/v1/inputs/"+gone, again, ""); code != 404 {
		t.Errorf("the new agent reads the old one's: %d %v", code, out)
	}
	if code, out := x.c.do("GET", "/api/v1/inputs/"+own, script, ""); code != 404 {
		t.Errorf("the new token reads the old one's: %d %v", code, out)
	}
	if code, out := x.alice.do("POST", "/api/v1/inputs/"+own+"/fill", values("token", botToken)); code != 409 || out["code"] != "input.closed" || len(x.channels()) != 0 {
		t.Errorf("the old token's request: %d %v", code, out)
	}
}

// TestInputOnce: a request is answered once: not filled in again, not after it was declined, and not from two
// places at the same time.
func TestInputOnce(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	id := x.ask(x.builder, askChannel)
	fill := "/api/v1/inputs/" + id + "/fill"
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		b := *x.carol
		wg.Go(func() { codes[i], _ = b.do("POST", fill, values("token", botToken)) })
	}
	wg.Wait()
	slices.Sort(codes)
	if codes[0] != 200 || slices.ContainsFunc(codes[1:], func(c int) bool { return c != 409 }) || len(x.channels()) != 1 {
		t.Errorf("filled in eight times at once: %v, %v", codes, x.channels())
	}
	for _, how := range []string{"/fill", "/decline"} {
		if code, out := x.carol.do("POST", "/api/v1/inputs/"+id+how, map[string]string{"/fill": values("token", botToken)}[how]); code != 409 || out["code"] != "input.closed" {
			t.Errorf("again %s: %d %v", how, code, out)
		}
	}

	id = x.ask(x.builder, askChannel)
	if code, out := x.carol.do("POST", "/api/v1/inputs/"+id+"/decline", `{"note": "Use the team's bot"}`); code != 200 || out["state"] != "declined" {
		t.Fatalf("declining: %d %v", code, out)
	}
	if code, out := x.c.do("GET", "/api/v1/inputs/"+id, x.builder, ""); code != 200 || out["state"] != "declined" || out["note"] != "Use the team's bot" || out["answered_by"] != "carol" || out["status"] != nil {
		t.Errorf("the agent reads why: %d %v", code, out)
	}
	if code, out := x.carol.do("POST", "/api/v1/inputs/"+id+"/fill", values("token", botToken)); code != 409 || len(x.channels()) != 1 {
		t.Errorf("filled in after all: %d %v", code, out)
	}
}

// askHook asks for two values, one of which has to be of a form: a web address.
const askHook = `{"method": "POST", "path": "/api/v1/notification-channels", "reason": "Alerts should reach the ops chat",
	"body": {"name": "Ops chat", "type": "webhook", "secrets": {"url": {"$input": "address"}, "signing_secret": {"$input": "secret"}}},
	"inputs": [{"name": "address", "label": "Address"}, {"name": "secret", "label": "Signing secret"}]}`

const signing = "a-signing-secret-of-the-hook-5521"

// TestInputCorrected: values the call refuses without taking any are the person's to correct: they read why and which
// field it is about, and the request stays open; the call succeeds once.
func TestInputCorrected(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	id := x.ask(x.builder, askHook)
	path := "/api/v1/inputs/" + id
	told := len(x.e.Bot.Texts)
	code, out := x.carol.fill(id, "secret", signing, "address", "short-7731")
	if said, _ := out["error"].(string); code != 200 || out["state"] != "open" || out["status"] != 400.0 || out["code"] != "bad_input" || !strings.Contains(said, "url") ||
		out["error_input"] != "address" || out["tries_left"] != 4.0 || out["body"] == nil || out["use"] == nil || out["answered_by"] != nil {
		t.Fatalf("refused: %d %v", code, out)
	}
	if len(x.e.Bot.Texts) != told {
		t.Errorf("the chat is told of an answer there was none of: %v", x.e.Bot.Texts[told:])
	}
	if code, out := x.carol.do("GET", path, ""); code != 200 || out["code"] != "bad_input" || out["error"] != nil || out["tries_left"] != 4.0 {
		t.Errorf("the page, opened again: %d %v", code, out)
	}
	if code, out := x.carol.do("GET", "/api/v1/inputs", ""); code != 200 || len(out["inputs"].([]any)) != 1 {
		t.Errorf("it waits for her still: %d %v", code, out)
	}
	const good = "https://hook.example.com/ops-7731"
	if code, out := x.carol.fill(id, "secret", signing, "address", good); code != 200 || out["state"] != "done" || out["status"] != 201.0 || out["code"] != nil || out["tries_left"] != nil {
		t.Fatalf("corrected: %d %v", code, out)
	}
	if code, out := x.carol.fill(id, "secret", signing, "address", good); code != 409 || out["code"] != "input.closed" || len(x.channels()) != 1 {
		t.Errorf("a second time: %d %v, %v", code, out, x.channels())
	}
	if code, out := x.c.do("GET", path, x.builder, ""); code != 200 || out["state"] != "done" || out["status"] != 201.0 || out["code"] != nil {
		t.Errorf("the agent reads: %d %v", code, out)
	}
	var fills []string
	for _, a := range x.e.Store.AuditLog(50) {
		if a.Action == "input_fill" {
			fills = append(fills, a.Detail)
		}
	}
	if len(fills) != 2 || !strings.HasSuffix(fills[0], "; attempt 2") || strings.Contains(fills[1], "attempt") {
		t.Errorf("each time is on record: %q", fills)
	}
	for _, value := range []string{"short-7731", good, signing} {
		if found := x.everywhere(value); len(found) > 0 {
			t.Errorf("%s is in %q", value, found)
		}
	}
}

// TestInputTriedInVain: an agent that has its person correct a value reads the code of the refusal and nothing that
// tells of the value, whichever credential of its it uses, and cannot have them go on: the fifth refusal ends the
// request, and so does whatever else the call answers, the agent's own credential ending among them.
func TestInputTriedInVain(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	id := x.ask(x.builder, askHook)
	path := "/api/v1/inputs/" + id
	reads := func(state string) {
		t.Helper()
		_, one := x.c.do("GET", path, x.builder, "")
		_, list := x.c.do("GET", "/api/v1/inputs", x.builder, "")
		for how, out := range map[string]map[string]any{"it": one, "the list": list["inputs"].([]any)[0].(map[string]any)} {
			if out["state"] != state || out["code"] != "bad_input" || out["error_input"] != nil || out["tries_left"] != nil || out["use"] != nil ||
				out["error"] != nil {
				t.Errorf("the agent reads of %s: %v", how, out)
			}
			if text := jsonText(out); strings.Contains(text, "short-") || strings.Contains(text, "http") {
				t.Errorf("%s tells of the value: %s", how, text)
			}
		}
	}
	for n := range store.MaxInputTries {
		if n > 0 {
			reads("open")
		}
		if code, out := x.carol.fill(id, "secret", signing, "address", fmt.Sprintf("short-%d", n)); code != 200 || out["error"] == nil || (out["state"] == "open") != (n < store.MaxInputTries-1) {
			t.Fatalf("attempt %d: %d %v", n+1, code, out)
		}
	}
	reads("done")
	if code, out := x.carol.fill(id, "secret", signing, "address", "https://hook.example.com/ops-7731"); code != 409 || out["code"] != "input.closed" || len(x.channels()) != 0 {
		t.Errorf("a sixth time: %d %v", code, out)
	}

	// submitted again by many at once, one is made, and nothing brings a request back that a call succeeded for
	id = x.ask(x.builder, askHook)
	if _, out := x.carol.fill(id, "secret", signing, "address", "short"); out["state"] != "open" {
		t.Fatalf("refused: %v", out)
	}
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		b := *x.carol
		wg.Go(func() {
			codes[i], _ = b.do("POST", "/api/v1/inputs/"+id+"/fill", values("secret", signing, "address", "https://hook.example.com/ops-7731"))
		})
	}
	wg.Wait()
	slices.Sort(codes)
	if codes[0] != 200 || slices.ContainsFunc(codes[1:], func(c int) bool { return c != 409 }) || len(x.channels()) != 1 {
		t.Errorf("corrected eight times at once: %v, %v", codes, x.channels())
	}

	// a credential that ended between two attempts makes no call
	id = x.ask(x.builder, askHook)
	if _, out := x.carol.fill(id, "secret", signing, "address", "short"); out["state"] != "open" {
		t.Fatalf("refused: %v", out)
	}
	if code, out := x.carol.do("PATCH", "/api/v1/agents/builder", `{"disabled": true}`); code != 200 {
		t.Fatalf("disabling the agent: %d %v", code, out)
	}
	if code, out := x.carol.fill(id, "secret", signing, "address", "https://hook.example.com/ops-7731"); code != 409 || out["code"] != "input.closed" || len(x.channels()) != 1 {
		t.Errorf("for an agent that is off: %d %v", code, out)
	}
}

// TestInputWords: every operation that takes a secret says what becomes of it, in both languages, and names the object.
func TestInputWords(t *testing.T) {
	t.Parallel()
	_, s, _ := wholeServer(t)
	marked := map[string]bool{}
	for _, o := range s.Operations() {
		if o.Person || len(secretFields(o.Body)) == 0 {
			continue
		}
		marked[o.Name()] = true
		w, ok := inputWords[o.Name()]
		if !ok {
			t.Errorf("%s takes a secret, and nothing says what becomes of it", o.Name())
			continue
		}
		c := inputCall{route: o, path: map[string]string{"account": "root", "section": "email"}, body: map[string]any{"channel": "bark"}}
		for _, b := range []becomes{{secret: true}, {secret: true, itself: true}, {secret: true, signs: true}, {secret: true, several: true}, {}} {
			if b == (becomes{secret: true}) || b.several {
				b.to = "“a.example.com”"
			}
			said := map[i18n.Lang]string{}
			for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
				c.lang, b.name = lang, quoted(lang, "Ops")
				said[lang] = w.use(c, b)
				if n := len([]rune(said[lang])); n > 100 || strings.ContainsAny(said[lang], ";%") || strings.Count(said[lang], ".")-strings.Count(b.to, ".") > 1 || summaryOf(o, lang) == "" {
					t.Errorf("%s: %q, %q", o.Name(), summaryOf(o, lang), said[lang])
				}
			}
			if said[i18n.EN] == said[i18n.ZH] || summaryOf(o, i18n.EN) == summaryOf(o, i18n.ZH) {
				t.Errorf("%s is not translated: %v", o.Name(), said)
			}
		}
	}
	for name := range inputWords {
		if !marked[name] {
			t.Errorf("words for %s, which takes no secret", name)
		}
	}
}

// TestInputExpires: nobody answers a request after its week; it is read for another, then forgotten.
func TestInputExpires(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	id := x.ask(x.builder, askChannel)
	x.wait(store.InputTTL + time.Second)
	x.signIn()
	if code, out := x.carol.do("POST", "/api/v1/inputs/"+id+"/fill", values("token", botToken)); code != 409 || out["code"] != "input.closed" || len(x.channels()) != 0 {
		t.Errorf("filled in too late: %d %v", code, out)
	}
	if code, out := x.c.do("GET", "/api/v1/inputs/"+id, x.builder, ""); code != 200 || out["state"] != "expired" {
		t.Errorf("read after it expired: %d %v", code, out)
	}
	x.wait(store.InputKept)
	if code, out := x.c.do("GET", "/api/v1/inputs/"+id, x.builder, ""); code != 404 {
		t.Errorf("read long after: %d %v", code, out)
	}
	if n, err := x.e.Store.PruneInputs(); err != nil || n != 1 {
		t.Errorf("forgotten: %d %v", n, err)
	}
	for range store.MaxOpenInputs {
		x.ask(x.builder, askChannel)
	}
	if code, out := x.c.do("POST", "/api/v1/inputs", x.builder, askChannel); code != 429 || out["code"] != "input.too_many" {
		t.Errorf("one too many: %d %v", code, out)
	}
}

// TestInputForTheVault: a password for a vault item goes in with the agent's own grant, checked in the
// vault's transaction by the credential that asked, and the person is shown that the item keeps it.
func TestInputForTheVault(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	code, coll := x.carol.do("POST", "/api/v1/vault/collections", `{"name": "Ops"}`)
	if code != 201 {
		t.Fatalf("collection: %d %v", code, coll)
	}
	until := time.Now().Add(20 * 24 * time.Hour).UTC().Format(time.RFC3339)
	code, grant := x.carol.do("POST", "/api/v1/vault/grants", `{"agent": "builder", "collection_id": "`+coll["id"].(string)+`", "mode": "edit", "until": "`+until+`"}`)
	if code != 201 {
		t.Fatalf("grant: %d %v", code, grant)
	}
	ask := `{"method": "POST", "path": "/api/v1/vault/items", "reason": "Keep the registry's login", "inputs": [{"name": "password", "label": "Password"}],
		"body": {"type": "login", "name": "Registry", "collection_ids": ["` + coll["id"].(string) + `"], "login": {"username": "ci", "password": {"$input": "password"}}}}`
	const password = "Registry-Pass-8841"
	id := x.ask(x.builder, ask)
	if _, out := x.carol.do("GET", "/api/v1/inputs/"+id, ""); fmt.Sprint(out["inputs"].([]any)[0].(map[string]any)["places"]) != "[login.password]" {
		t.Errorf("where the password goes: %v", out)
	}
	code, out := x.carol.fill(id, "password", password)
	if code != 200 || out["status"] != 201.0 {
		t.Fatalf("filled in: %d %v", code, out)
	}
	_, read := x.c.do("GET", "/api/v1/inputs/"+id, x.builder, "")
	made, _ := read["answer"].(map[string]any)
	if made["name"] != "Registry" || len(made) != 2 {
		t.Errorf("what the agent reads: %v", made)
	}
	if _, item := x.c.do("GET", "/api/v1/vault/items/"+fmt.Sprint(made["id"]), x.builder, ""); item["updated_by"] != "carol / builder" {
		t.Errorf("the item is not the agent's: %v", item)
	}
	if found := x.everywhere(password); len(found) > 0 {
		t.Errorf("the password is in %q", found)
	}
	// the grant ended between asking and filling in
	id = x.ask(x.builder, ask)
	if code, out := x.carol.do("DELETE", "/api/v1/vault/grants/"+grant["id"].(string), ""); code != 200 && code != 204 {
		t.Fatalf("ending the grant: %d %v", code, out)
	}
	if code, out := x.carol.fill(id, "password", password); code != 200 || out["status"].(float64) < 400 {
		t.Errorf("without a grant: %d %v", code, out)
	}
}

// TestInputByEmail: the person asked gets one letter at their confirmed address, with who asks, why and where
// to look, and without anything of the call, which the page shows with the places of the values.
func TestInputByEmail(t *testing.T) {
	t.Parallel()
	env := newMailEnv(t)
	env.setMailServer(t, env.e.Token(t, "admin", "status:read", "accounts:write", "config:write"))
	env.e.Store.SetInputKey(twoFactorKey(t))
	made, err := env.e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: "duty", Owner: "bob", Preset: "oncall", TTL: time.Hour * 24 * 30})
	if err != nil {
		t.Fatal(err)
	}
	ask := func() string {
		t.Helper()
		code, out := env.c.do("POST", "/api/v1/inputs", made.Secret, `{"method": "POST", "path": "/api/v1/alerts/`+testutil.GroupID()+`/notes", "reason": "The shop's supplier has a hotline",
			"body": {"text": {"$input": "hotline"}}, "inputs": [{"name": "hotline", "label": "Hotline", "secret": false}]}`)
		if code != http.StatusCreated {
			t.Fatalf("asking: %d %v", code, out)
		}
		return out["id"].(string)
	}
	ask()
	if _, _, err := env.e.Store.SetEmail("bob", "bob@example.com", nil); err != nil {
		t.Fatal(err)
	}
	ask()
	env.m.Deliver(context.Background())
	if got := env.srv.Messages(); len(got) != 0 {
		t.Fatalf("a letter to no address, or to one nobody confirmed: %v", got)
	}
	code, _, err := env.e.Store.CreateVerifyLink("bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.e.Store.VerifyEmail(code, nil); err != nil {
		t.Fatal(err)
	}
	id := ask()
	got := env.delivered(t, 1)
	subject, text := textOf(t, got[0].Data)
	if len(got) != 1 || !slices.Equal(got[0].To, []string{"bob@example.com"}) || subject != "bob / duty asks you to fill in a value" ||
		!strings.Contains(text, "The shop's supplier has a hotline") || !strings.Contains(text, "https://beacon.example.com/workspace/inputs/"+id) ||
		strings.Contains(text, "/notes") || strings.Contains(text, "$input") {
		t.Errorf("%d letters to %v: %s\n%s", len(got), got[0].To, subject, text)
	}
}
