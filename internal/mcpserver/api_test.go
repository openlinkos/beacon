package mcpserver

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/status"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// logged is a log that tests read while Beacon writes it.
type logged struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// wholeMCP serves REST and MCP side by side as Beacon does, alice an owner, everything written to the log
// kept.
func wholeMCP(t *testing.T) (*testutil.Env, *api.Server, string, *logged) {
	t.Helper()
	return wholeMCPWith(t, vault.Deps{})
}

// wholeMCPWith is wholeMCP with what the vault is told of the services it asks.
func wholeMCPWith(t *testing.T, deps vault.Deps) (*testutil.Env, *api.Server, string, *logged) {
	t.Helper()
	lines := &logged{}
	log := slog.New(slog.NewTextHandler(lines, &slog.HandlerOptions{Level: slog.LevelDebug}))
	fatal := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e := testutil.New(t)
	key := bytes.Repeat([]byte{0x42}, 32)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: filepath.Join(t.TempDir(), "rec"), Lang: i18n.EN, Log: log})
	fatal(err)
	mgr, err := config.OpenManager(e.Store, key, config.Seed{PublicURL: "http://localhost:17001"})
	fatal(err)
	ch, err := channels.New(channels.Deps{Store: e.Store, Bridge: e.Bridge, Key: key})
	fatal(err)
	deps.Store, deps.AnchorDir = e.Store, t.TempDir()
	v, err := vault.Open(key, deps)
	fatal(err)
	m, err := mail.New(mail.Deps{Store: e.Store, Key: key})
	fatal(err)
	cfg := configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN})
	ms := &monitors.Service{Config: cfg, Bridge: e.Bridge}
	auth := &api.Auth{Store: e.Store, Log: log}
	rest := &api.Server{Bridge: e.Bridge, SSH: gate, Auth: auth, Log: log, Config: cfg, Settings: mgr, Vault: v, Monitors: ms, Channels: ch, Mail: m,
		Status: status.New(status.Deps{Config: cfg, Bridge: e.Bridge, Store: e.Store, PublicURL: "http://localhost:17001"})}
	mux := http.NewServeMux()
	rest.Register(mux)
	mux.Handle("/mcp", Handler(e.Bridge, SSH{Gate: gate}, auth, log, WithOverview(rest.Overview), WithMonitors(ms), WithVault(v, true), WithAPI(rest)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	link, _, err := e.Store.CreateSetupLink()
	fatal(err)
	_, err = e.Bridge.Join(t.Context(), link, "alice", "", "correct horse battery")
	fatal(err)
	return e, rest, srv.URL, lines
}

func newAgent(t *testing.T, e *testutil.Env, name, preset string) string {
	t.Helper()
	out, err := e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: name, Owner: "alice", Preset: preset, Machines: store.AllAccess(), TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return out.Secret
}

type args = map[string]any

func callAPIWith(t *testing.T, s *mcp.ClientSession, in args) (called, bool, string) {
	t.Helper()
	res, text := call(t, s, "call_api", in)
	var out called
	b, _ := json.Marshal(res.StructuredContent)
	_ = json.Unmarshal(b, &out)
	return out, res.IsError, text
}

// TestCallAPI: an agent administers Beacon through call_api as far as its role goes, as the REST API
// decides it, and the record names it, the way it came, its run and why.
func TestCallAPI(t *testing.T) {
	t.Parallel()
	e, _, url, lines := wholeMCP(t)
	rootSecret, readerSecret := newAgent(t, e, "root", store.PresetOwner), newAgent(t, e, "reader", "readonly")
	root, reader := connect(t, url+"/mcp", rootSecret), connect(t, url+"/mcp", readerSecret)
	said := ""
	do := func(s *mcp.ClientSession, in args) (called, bool) {
		t.Helper()
		out, failed, text := callAPIWith(t, s, in)
		said += text
		return out, failed
	}

	if out, failed := do(root, args{"method": "post", "path": "/api/v1/groups", "body": args{"name": "ops", "members": []string{"alice"}}}); failed || out.Status != 201 || !strings.Contains(string(out.Body), `"ops"`) {
		t.Fatalf("a group: %+v", out)
	}
	if out, failed := do(root, args{"method": "POST", "path": "/api/v1/alerts/" + testutil.GroupID() + "/notes", "body": args{"text": "looking"}, "run": "nightly-1", "reason": "the disk is full"}); failed || out.Status/100 != 2 {
		t.Fatalf("a note: %+v", out)
	}
	entries, _, err := e.Store.AuditQuery(store.AuditFilter{Actor: "alice / root", Limit: 10})
	if err != nil || len(entries) != 2 || entries[0].Run != "nightly-1" || entries[0].Reason != "the disk is full" || entries[0].Via != "mcp" || entries[1].Via != "mcp" {
		t.Errorf("the record: %+v %v", entries, err)
	}

	// Nothing a reader asks for is done.
	before, _ := json.Marshal([]any{e.Store.Agents(""), e.Store.Accounts(), e.Store.Machines()})
	for _, in := range []args{
		{"method": "POST", "path": "/api/v1/agents", "body": args{"name": "mine", "owner": "alice", "preset": "owner"}},
		{"method": "PATCH", "path": "/api/v1/agents/reader", "body": args{"preset": "owner"}},
		{"method": "PATCH", "path": "/api/v1/users/alice", "body": args{"role": "viewer"}},
		{"method": "POST", "path": "/api/v1/machines", "body": args{"name": "web", "address": "192.0.2.1"}},
		{"method": "PATCH", "path": "/api/v1/settings/general", "body": args{"settings": args{"public_url": "https://evil.example.com"}}},
		{"method": "DELETE", "path": "/api/v1/agents/root"},
	} {
		if out, failed := do(reader, in); !failed || out.Status != 403 || out.Code == "" || out.Error == "" {
			t.Errorf("a reader's %v %v: %+v", in["method"], in["path"], out)
		}
	}
	if after, _ := json.Marshal([]any{e.Store.Agents(""), e.Store.Accounts(), e.Store.Machines()}); !bytes.Equal(before, after) {
		t.Errorf("changed by a reader:\n%s\n%s", before, after)
	}

	// What is a person's alone stays theirs, for an agent that administers too.
	for _, in := range []args{
		{"method": "PUT", "path": "/api/v1/me/password", "body": args{"current": "correct horse battery", "new": "battery horse correct"}},
		{"method": "GET", "path": "/api/v1/me/sessions"},
		{"method": "POST", "path": "/api/v1/connection-tokens", "body": args{}},
		{"method": "GET", "path": "/api/v1/machines/web/terminal"},
		{"method": "GET", "path": "/api/v1/vault/emergency-access"},
	} {
		if out, failed := do(root, in); !failed || out.Status != 403 || out.Code != "auth.person_required" {
			t.Errorf("%v %v: %+v", in["method"], in["path"], out)
		}
	}

	// Nothing outside the API is reached, and a refusal of the arguments does not repeat them.
	for _, in := range []args{
		{"method": "GET", "path": "/mcp"}, {"method": "GET", "path": "/metrics"}, {"method": "GET", "path": "/api/v1/../../metrics"}, {"method": "GET", "path": "/api/v1/%2e%2e/%2e%2e/metrics"},
		{"method": "GET", "path": "//example.com/api/v1/me"}, {"method": "GET", "path": "https://example.com/api/v1/me"}, {"method": "GET", "path": "/api/v1/targets"},
		{"method": "CONNECT", "path": "/api/v1/me"}, {"method": "GET", "path": "/api/v1/me", "body": args{"a": 1}}, {"method": "GET", "path": "/api/v1/me", "offset": -1},
		{"method": "POST", "path": "/api/v1/groups", "body": args{"name": "again"}, "offset": 10}, {"method": "GET", "path": "/api/v1/audit", "query": args{"q": args{"x": "s3cret-value"}}},
		{"method": "POST", "path": "/api/v1/groups", "body": "s3cret-value"}, {"method": "GET", "path": "/api/v1/me", "run": "no such run!"}, {"method": "GET", "path": "/api/v1/me", "s3cret": true},
	} {
		if out, failed := do(root, in); !failed || out.Status != 0 {
			t.Errorf("%v: %+v", in, out)
		}
	}

	for _, secret := range []string{rootSecret, readerSecret, "s3cret-value", "battery horse correct"} {
		if strings.Contains(said, secret) {
			t.Errorf("an answer holds %q", secret)
		}
		if strings.Contains(lines.String(), secret) {
			t.Errorf("the log holds %q", secret)
		}
	}
}

// TestCallAPICarriesTheRequest: the run and the reason of the record are those the MCP request came with; a console session's cookie beside the agent's token gives nothing.
func TestCallAPICarriesTheRequest(t *testing.T) {
	t.Parallel()
	e, _, url, _ := wholeMCP(t)
	res, err := http.Post(url+"/api/v1/sign-in", "application/json", strings.NewReader(`{"username": "alice", "password": "correct horse battery"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var cookies []string
	for _, c := range res.Cookies() {
		cookies = append(cookies, c.Name+"="+c.Value)
	}
	if res.StatusCode != 200 || len(cookies) == 0 {
		t.Fatalf("signing in: %d", res.StatusCode)
	}
	s := connectWith(t, url+"/mcp", &http.Client{Transport: headers{token: newAgent(t, e, "reader", "readonly"), next: http.DefaultTransport,
		set: map[string]string{"Cookie": strings.Join(cookies, "; "), "Origin": url, store.RunHeader: "night/7", store.ReasonHeader: "the harness says"}}})
	if out, failed, _ := callAPIWith(t, s, args{"method": "GET", "path": "/api/v1/me/sessions"}); !failed || out.Code != "auth.person_required" {
		t.Errorf("a person's route with their cookie: %+v", out)
	}
	if out, failed, _ := callAPIWith(t, s, args{"method": "POST", "path": "/api/v1/groups", "body": args{"name": "ops"}}); !failed || out.Status != 403 {
		t.Errorf("a group with an owner's cookie: %+v", out)
	}

	w := connectWith(t, url+"/mcp", &http.Client{Transport: headers{token: newAgent(t, e, "writer", store.PresetOwner), next: http.DefaultTransport,
		set: map[string]string{store.RunHeader: "night/7", store.ReasonHeader: "the harness says"}}})
	if out, failed, _ := callAPIWith(t, w, args{"method": "POST", "path": "/api/v1/alerts/" + testutil.GroupID() + "/notes", "body": args{"text": "looking"}}); failed {
		t.Fatalf("a note: %+v", out)
	}
	entries, _, err := e.Store.AuditQuery(store.AuditFilter{Action: "add_note", Limit: 10})
	if err != nil || len(entries) != 1 || entries[0].Run != "night/7" || entries[0].Reason != "the harness says" || entries[0].Actor != "alice / writer" {
		t.Errorf("the record: %+v %v", entries, err)
	}
}

// TestCallAPIFollowsTheRole: a role that is taken away is gone at the next call of a session that is open.
func TestCallAPIFollowsTheRole(t *testing.T) {
	t.Parallel()
	e, _, url, _ := wholeMCP(t)
	root := connect(t, url+"/mcp", newAgent(t, e, "root", store.PresetOwner))
	if out, failed, _ := callAPIWith(t, root, args{"method": "GET", "path": "/api/v1/users"}); failed || out.Status != 200 {
		t.Fatalf("the people: %+v", out)
	}
	preset := "readonly"
	if _, err := e.Bridge.UpdateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, "root", bridge.AgentUpdate{Preset: &preset}); err != nil {
		t.Fatal(err)
	}
	if out, failed, _ := callAPIWith(t, root, args{"method": "GET", "path": "/api/v1/users"}); !failed || out.Status != 403 || out.Code != "auth.scope" {
		t.Errorf("the people, once it is read-only: %+v", out)
	}
}

// TestCallAPILeavesFilesOut: a file and a WebSocket are not carried: the answer is where to send the
// request, nothing is sent, and the credential is not in it.
func TestCallAPILeavesFilesOut(t *testing.T) {
	t.Parallel()
	e, _, url, _ := wholeMCP(t)
	secret := newAgent(t, e, "root", store.PresetOwner)
	root := connect(t, url+"/mcp", secret)
	records := func() int {
		_, n, _ := e.Store.AuditQuery(store.AuditFilter{Limit: 1})
		return n
	}
	before := records()
	for _, c := range []struct {
		method, path string
		query        args
		url, note    string
	}{
		{"POST", "/api/v1/vault/export", nil, "http://localhost:17001/api/v1/vault/export", "--data @BODY.json -o FILE"},
		{"POST", "/api/v1/vault/items/x/lend", nil, "http://localhost:17001/api/v1/vault/items/x/lend", "--data @BODY.json -o FILE"},
		{"POST", "/api/v1/vault/import", nil, "http://localhost:17001/api/v1/vault/import", "application/json' --data-binary @FILE"},
		{"GET", "/api/v1/sessions/20261102-100000-abcdef-1/recording", nil, "http://localhost:17001/api/v1/sessions/20261102-100000-abcdef-1/recording", "-o FILE"},
		{"PUT", "/api/v1/machines/web/files/content", args{"path": "/tmp/it's here"}, "http://localhost:17001/api/v1/machines/web/files/content?path=%2Ftmp%2Fit%27s+here", "--data-binary @FILE"},
		{"GET", "/api/v1/sessions/20261102-100000-abcdef-1/live", nil, "ws://localhost:17001/api/v1/sessions/20261102-100000-abcdef-1/live", "WebSocket"},
	} {
		in := args{"method": c.method, "path": c.path}
		if c.query != nil {
			in["query"] = c.query
		}
		out, failed, text := callAPIWith(t, root, in)
		if failed || out.Status != 0 || out.URL != c.url || out.Method != c.method || !strings.Contains(out.Note, c.note) || strings.Contains(text, secret) {
			t.Errorf("%s %s: %+v", c.method, c.path, out)
		}
	}
	if n := records(); n != before {
		t.Errorf("%d records more", n-before)
	}
}

// TestCallAPIInParts: a long answer comes in parts that make up the whole, and a write is never sent again
// for the rest of its answer.
func TestCallAPIInParts(t *testing.T) {
	t.Parallel()
	e, _, url, _ := wholeMCP(t)
	root := connect(t, url+"/mcp", newAgent(t, e, "root", store.PresetOwner))
	for range 300 {
		if err := e.Store.Audit(store.AuditEntry{Actor: "alice", Via: "cli", Action: "add_note", Target: "x", Detail: strings.Repeat("é€😀", 40)}); err != nil {
			t.Fatal(err)
		}
	}
	whole, offset, parts := "", 0, 0
	for {
		in := args{"method": "GET", "path": "/api/v1/audit", "query": args{"limit": 1000, "action": []string{"add_note"}}}
		if offset > 0 {
			in["offset"] = offset
		}
		out, failed, _ := callAPIWith(t, root, in)
		if failed || out.Status != 200 || out.Body != nil || len(out.Text) > maxResult || out.Size == 0 {
			t.Fatalf("part %d: failed %v, %d %d", parts, failed, out.Status, len(out.Text))
		}
		whole += out.Text
		if parts++; out.NextOffset == 0 {
			break
		}
		if !strings.Contains(out.Note, "limit") {
			t.Errorf("the note: %s", out.Note)
		}
		offset = out.NextOffset
	}
	var got struct{ Entries []store.AuditEntry }
	if err := json.Unmarshal([]byte(whole), &got); err != nil || len(got.Entries) != 300 || parts < 2 {
		t.Errorf("%d parts, %d entries: %v", parts, len(got.Entries), err)
	}
	long := api.Answer{Status: 200, Body: []byte(`"` + strings.Repeat("a", 2*maxResult) + `"`)}
	if out, err := resultOf(&api.Operation{Method: "POST"}, long, 0); err != nil || out.NextOffset != 0 || !strings.Contains(out.Note, "do not send it again") {
		t.Errorf("a write's long answer: %+v %v", out, err)
	}
}

func found(t *testing.T, s *mcp.ClientSession, query string) apiSearchOut {
	t.Helper()
	res, text := call(t, s, "search_api", args{"query": query})
	var out apiSearchOut
	b, _ := json.Marshal(res.StructuredContent)
	if res.IsError || json.Unmarshal(b, &out) != nil {
		t.Fatalf("%s: %s", query, text)
	}
	if len(b) > 64<<10 {
		t.Errorf("%s: %d bytes", query, len(b))
	}
	return out
}

// TestSearchAPI: an agent finds the operation for what it is asked to do among the first ones, in words
// that are not the description's, and reads all of one it names.
func TestSearchAPI(t *testing.T) {
	t.Parallel()
	e, _, url, _ := wholeMCP(t)
	s := connect(t, url+"/mcp", newAgent(t, e, "reader", "readonly"))
	for query, want := range map[string]string{
		"create an agent":                               "POST /api/v1/agents",
		"give an agent a token":                         "POST /api/v1/agents/{name}/tokens",
		"invite a person":                               "POST /api/v1/invitations",
		"add a notification channel":                    "POST /api/v1/notification-channels",
		"test notification channel":                     "POST /api/v1/notification-channels/{id}/test",
		"telegram":                                      "POST /api/v1/notification-channels",
		"connect the feishu app":                        "POST /api/v1/settings/alerting/feishu-app",
		"add an access rule":                            "POST /api/v1/access-rules",
		"delete a machine":                              "DELETE /api/v1/machines/{name}",
		"add a database":                                "POST /api/v1/databases",
		"add kubernetes cluster":                        "POST /api/v1/kubernetes/clusters",
		"change settings":                               "PATCH /api/v1/settings/{section}",
		"public address":                                "GET /api/v1/settings/{section}",
		"recipients of alerts":                          "PATCH /api/v1/settings/{section}",
		"enrol a probe location":                        "POST /api/v1/enrolments",
		"status page":                                   "PUT /api/v1/config/status_pages/{name}",
		"grant an agent access to a secret":             "POST /api/v1/vault/grants",
		"create a collection in the vault":              "POST /api/v1/vault/collections",
		"pause ssh":                                     "POST /api/v1/ssh/pause",
		"search the operation log":                      "GET /api/v1/audit",
		"sign-in log":                                   "GET /api/v1/sign-ins",
		"what does beacon still need":                   "GET /api/v1/setup",
		"save a job that runs on a schedule":            "POST /api/v1/job-schedules",
		"link a database login to a vault item":         "PUT /api/v1/databases/{name}/accounts/{account}/login",
		"notification channel secret from a vault item": "POST /api/v1/notification-channels",
		"cluster token from a vault item":               "PATCH /api/v1/kubernetes/clusters/{name}",
		"where is a vault item used":                    "GET /api/v1/vault/links",
		"credentials beacon keeps":                      "GET /api/v1/vault/credentials",
		"unlink a vault item":                           "DELETE /api/v1/vault/links/{id}",
	} {
		out := found(t, s, query)
		var names []string
		for _, o := range out.Operations {
			names = append(names, o.Method+" "+o.Path)
		}
		if i := slices.Index(names, want); i < 0 || i > 4 {
			t.Errorf("%q does not find %s: %s", query, want, strings.Join(names, ", "))
		}
	}

	out := found(t, s, "POST /api/v1/monitors")
	if len(out.Operations) != 1 {
		t.Fatalf("one operation: %+v", out)
	}
	o := out.Operations[0]
	body, _ := json.Marshal(o.Body)
	if !slices.Equal(o.Scopes, []string{"config:write"}) || !strings.Contains(string(body), `"expiry_days"`) && !strings.Contains(string(body), `"interval"`) || len(o.Answers) == 0 || o.Tool != "save_monitor" {
		t.Errorf("POST /monitors: %+v", o)
	}
	for name, want := range map[string][]string{
		"PUT /api/v1/databases/{name}/accounts/{account}/login": {"vault_item", "vault_fields"}, "PUT /api/v1/machines/{name}/accounts/{account}/login": {"vault_item", "vault_fields"},
		"POST /api/v1/kubernetes/clusters": {"vault_item", "vault_fields"}, "PATCH /api/v1/kubernetes/clusters/{name}": {"vault_item", "vault_fields"},
		"POST /api/v1/notification-channels": {"vault_secrets", "vault_item"}, "PUT /api/v1/notification-channels/{id}": {"vault_secrets", "vault_item"},
		"PATCH /api/v1/settings/{section}": {"vault_secrets", "vault_item"}, "POST /api/v1/vault/links": {"item_id", "place"},
	} {
		body, _ := json.Marshal(found(t, s, name).Operations[0].Body)
		for _, field := range want {
			if !strings.Contains(string(body), `"`+field+`"`) {
				t.Errorf("%s does not say that it takes %s", name, field)
			}
		}
	}
	for query, want := range map[string]string{"get /agents/codex": "/api/v1/agents/{name}", "PATCH /api/v1/settings/general": "/api/v1/settings/{section}", "GET /api/v1/monitors": "/api/v1/monitors"} {
		if out := found(t, s, query); len(out.Operations) != 1 || out.Operations[0].Path != want || strings.HasSuffix(want, "monitors") != (out.Operations[0].Tool == "list_monitors") {
			t.Errorf("%s: %+v", query, out)
		}
	}
	for query, want := range map[string]int{"POST /api/v1/notification-channels": len(channels.Types), "PUT /api/v1/notification-channels/ops": len(channels.Types),
		"add a telegram channel": 1, "add a google chat notification channel": 1, "add a notification channel": 0} {
		out := found(t, s, query)
		i := slices.IndexFunc(out.Operations, func(o foundOperation) bool { return savesChannel[o.Method+" "+o.Path] })
		if i < 0 || i > 1 || len(out.Operations[i].ChannelTypes) != want || (want == 0) != strings.Contains(out.Operations[i].Note, "depend on the type") {
			t.Errorf("%s: %+v", query, out)
		}
		if want == len(channels.Types) && !strings.Contains(out.Operations[i].ChannelTypes["telegram"], "chat_id (required)") {
			t.Errorf("%s: what telegram takes: %+v", query, out)
		}
	}
	if o := found(t, s, "PUT /api/v1/me/password").Operations[0]; !o.PersonOnly {
		t.Errorf("a password is a person's: %+v", o)
	}
	if o := found(t, s, "POST /api/v1/vault/import").Operations[0]; !strings.Contains(o.Note, "file") {
		t.Errorf("an import carries a file: %+v", o)
	}
	if out := found(t, s, "POST /api/v1/overview"); out.Note == "" || len(out.Operations) == 0 {
		t.Errorf("an operation that is not there: %+v", out)
	}
	if out := found(t, s, "xyzzy"); out.Note == "" || out.Matches != 0 {
		t.Errorf("nothing: %+v", out)
	}
	if res, text := call(t, s, "search_api", args{"query": "the"}); !res.IsError || !strings.Contains(text, "bad_input") {
		t.Errorf("no words: %s", text)
	}
}

// TestSetupTool: get_setup answers what GET /api/v1/setup does, to whoever asks.
func TestSetupTool(t *testing.T) {
	t.Parallel()
	e, _, url, _ := wholeMCP(t)
	for _, preset := range []string{store.PresetOwner, "operator", "readonly"} {
		s := connect(t, url+"/mcp", newAgent(t, e, "a-"+preset, preset))
		res, text := call(t, s, "get_setup", nil)
		out, failed, _ := callAPIWith(t, s, args{"method": "GET", "path": "/api/v1/setup"})
		var tool, route any
		b, _ := json.Marshal(res.StructuredContent)
		if res.IsError || failed || json.Unmarshal(b, &tool) != nil || json.Unmarshal(out.Body, &route) != nil || !reflect.DeepEqual(tool, route) {
			t.Errorf("%s: %s\n%s", preset, text, out.Body)
		}
		used := map[string]string{}
		for _, step := range tool.(map[string]any)["steps"].([]any) {
			for _, o := range step.(map[string]any)["how"].(map[string]any)["operations"].([]any) {
				o := o.(map[string]any)
				used[strings.TrimPrefix(o["path"].(string), "/api/v1/")] = o["tool"].(string)
			}
		}
		if preset == store.PresetOwner && !reflect.DeepEqual(used, map[string]string{"agents": "call_api", "settings/general": "request_input", "config/locations/{id}": "call_api",
			"enrolments": "call_api", "settings/probe": "call_api", "monitors": "save_monitor", "notification-channels": "request_input", "notification-channels/{id}/test": "call_api",
			"settings/alerting/feishu-app": "call_api", "machines": "save_machine", "vault/items": "save_secret", "settings/email": "request_input", "settings/email/test": "call_api", "config/status_pages/{name}": "call_api"}) {
			t.Errorf("the tools of the steps: %v", used)
		}
		if n := len(tool.(map[string]any)["steps"].([]any)); n != map[string]int{store.PresetOwner: 9, "operator": 1}[preset] {
			t.Errorf("%s: %d steps", preset, n)
		}
	}
}
