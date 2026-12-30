package mcpserver

import (
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestListCommands: list_sessions with commands lists the command records, as GET /api/v1/commands does,
// with the scopes and the machine access that route takes.
func TestListCommands(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: t.TempDir(), Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutMachine(store.Machine{Name: "web-1", Address: "127.0.0.1:1", User: "beacon"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	session := now.Add(-10*time.Minute).Format("20060102-150405") + "-abcdef-1"
	one := 1
	for _, r := range []store.CommandRecord{
		{Time: now.Add(-time.Minute), Actor: "alice / claude", Person: "alice", Agent: "claude", Kind: "shell", Account: "root", Command: "id", Within: "sudo -i", Exit: &one, Run: "a1b2/d1"},
		{Time: now.Add(-2 * time.Minute), Actor: "alice", Person: "alice", Kind: "shell", Account: "deploy", Command: "sudo -i", Run: "a1b2x/d1"},
		{Time: now, Actor: "alice", Person: "alice", Kind: "job", Account: "deploy", Command: "uptime"},
	} {
		r.Session, r.Via, r.Machine = session, "ssh", "web-1"
		if err := e.Store.RecordCommand(r); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{Gate: gate}, &api.Auth{Store: e.Store}, slog.Default()))
	defer srv.Close()
	reader := connect(t, srv.URL, e.Token(t, "reader", "sessions:read"))
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{}, "uptime, id, sudo -i"},
		{map[string]any{"exclude": []string{"job", "beacon"}, "limit": 1}, "id"},
		{map[string]any{"agent": "claude"}, "id"},
		{map[string]any{"account": "deploy", "machine": "web-1", "kind": "shell"}, "sudo -i"},
		{map[string]any{"result": "failed"}, "id"},
		{map[string]any{"q": "sudo", "session": session}, "sudo -i"},
		{map[string]any{"from": now.Format(time.RFC3339), "to": now.Format(time.RFC3339)}, "uptime"},
		{map[string]any{"offset": 2}, "sudo -i"},
		{map[string]any{"run": "a1b2/d1"}, "id"},
		{map[string]any{"alert": "a1b2"}, "id"},
		{map[string]any{"alert": "a1b2x", "run": "a1b2/d1"}, ""},
	} {
		c.args["commands"] = true
		res, text := call(t, reader, "list_sessions", c.args)
		var out struct {
			Sessions []any                 `json:"sessions"`
			Commands []store.CommandRecord `json:"commands"`
			Total    *int                  `json:"total"`
			Running  *[]any                `json:"running"`
		}
		b, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(b, &out)
		var got []string
		for _, r := range out.Commands {
			got = append(got, r.Command)
			if r.SessionState != store.SessionGone {
				t.Errorf("%v: a session no longer there: %+v", c.args, r)
			}
		}
		if res.IsError || strings.Join(got, ", ") != c.want || out.Sessions != nil || out.Total == nil || (out.Running == nil) != (c.args["offset"] != nil) {
			t.Errorf("%v: %s, want %s", c.args, text, c.want)
		}
	}
	metadata := connect(t, srv.URL, e.Token(t, "metadata", "status:read"))
	for want, args := range map[string]map[string]any{
		"need commands: true": {"account": "root"},
		"from and to are":     {"from": "yesterday"},
		"result is failed":    {"commands": true, "result": "ok"},
		"RFC 3339":            {"commands": true, "from": "yesterday"},
		"state is for":        {"commands": true, "state": "live"},
		"limit is 1 to 1000":  {"commands": true, "limit": 1001},
		"run is ALERT/":       {"commands": true, "run": "a b"},
		"alert is an alert":   {"alert": "a1b2/d1"},
	} {
		client := reader
		if args["commands"] == nil {
			client = metadata
		}
		if res, text := call(t, client, "list_sessions", args); !res.IsError || !strings.Contains(text, "bad_input") || !strings.Contains(text, want) {
			t.Errorf("%v: %s", args, text)
		}
	}
	// without commands: the sessions, a page of them, with how many commands each had and from where
	m, _ := e.Store.Machine("web-1")
	for i, id := range []string{session, now.Add(-time.Hour).Format("20060102-150405") + "-abcdef-1"} {
		at := now.Add(-10 * time.Minute)
		if i == 1 {
			at = now.Add(-time.Hour)
		}
		if err := e.Store.PutSession(store.SessionRecord{ID: id, Agent: "alice", Principal: "user:alice", Machine: "web-1", MachineRegistration: m.Registration(), Kind: "shell", Address: "192.0.2.7", Run: []string{"a1b2/d1", "a1b2x/d1"}[i],
			Started: at, Ended: at.Add(10 * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	machine := connect(t, srv.URL, e.Token(t, "machine", "machines:ssh"))
	if res, text := call(t, machine, "list_sessions", map[string]any{"limit": 1}); res.IsError || !strings.Contains(text, `"total":2`) || !strings.Contains(text, `"commands":3`) || !strings.Contains(text, "192.0.2.7") {
		t.Errorf("a page of sessions: %s", text)
	}
	if res, text := call(t, machine, "list_sessions", map[string]any{"offset": 1, "kind": "shell"}); res.IsError || strings.Contains(text, session) || strings.Contains(text, `"commands"`) {
		t.Errorf("the next page: %s", text)
	}
	for _, args := range []map[string]any{{"run": "a1b2/d1"}, {"alert": "a1b2"}} {
		if res, text := call(t, machine, "list_sessions", args); res.IsError || !strings.Contains(text, session) || !strings.Contains(text, `"total":1`) {
			t.Errorf("the sessions of %v: %s", args, text)
		}
	}
	if res, text := call(t, connect(t, srv.URL, e.Token(t, "status-2", "status:read")), "list_sessions", map[string]any{}); res.IsError || strings.Contains(text, "192.0.2.7") || strings.Contains(text, `"commands"`) {
		t.Errorf("status:read sees addresses or counts: %s", text)
	}
	if res, text := call(t, connect(t, srv.URL, e.Token(t, "status", "status:read")), "list_sessions", map[string]any{"commands": true}); !res.IsError || strings.Contains(text, "uptime") {
		t.Errorf("status:read lists commands: %s", text)
	}
	none, _, err := e.Store.CreateToken("none", []string{"sessions:read"}, time.Hour, "test") // no access rule names it
	if err != nil {
		t.Fatal(err)
	}
	if res, text := call(t, connect(t, srv.URL, none), "list_sessions", map[string]any{"commands": true}); res.IsError || strings.Contains(text, "uptime") || !strings.Contains(text, `"total":0`) {
		t.Errorf("someone who reaches no machine: %s", text)
	}
}
