package mcpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

type headers struct {
	token string
	set   map[string]string
	next  http.RoundTripper
}

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+h.token)
	for k, v := range h.set {
		r.Header.Set(k, v)
	}
	return h.next.RoundTrip(r)
}

// TestReconstructThroughMCP: an agent reads the record through MCP without new kinds of tool: list_sessions for
// the sessions and the commands of a run or of an alert, get_session for a command's output and a file's diff;
// and names its run on the tools that act, as an argument or in a header.
func TestReconstructThroughMCP(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	dir := filepath.Join(t.TempDir(), "rec")
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: dir, Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutMachine(store.Machine{Name: "web-1", Address: "127.0.0.1:1", User: "beacon"}); err != nil {
		t.Fatal(err)
	}
	m, _ := e.Store.Machine("web-1")
	started := time.Now().UTC().Add(-10 * time.Minute)
	id := started.Format("20060102-150405") + "-abcdef-1"
	r := store.SessionRecord{ID: id, Agent: "alice / claude", Via: "mcp", Machine: "web-1", MachineRegistration: m.Registration(), Kind: "exec",
		Command: "journalctl -n 3", Started: started, Ended: started.Add(time.Second), Recording: started.Format("2006/01/02") + "/" + id,
		RecordingState: store.EvidenceComplete, TranscriptState: store.EvidenceComplete, Diffs: 1, Run: "G1/d1"}
	if err := e.Store.PutSession(r); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		r.Recording + ".json":   `{"id":"` + id + `","stdout":"one\ntwo\nthree\n"}`,
		r.Recording + ".1.diff": "--- a/etc/motd\n+++ b/etc/motd\n@@ -1 +1 @@\n-hi\n+hello\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = e.Store.RecordCommand(store.CommandRecord{Time: started.Add(time.Second), Session: id, Actor: r.Agent, Via: "mcp", Kind: "exec", Machine: "web-1",
		Command: r.Command, Run: "G1/d1", Reason: "read the logs"})
	_ = e.Store.RecordTransfer(store.TransferRecord{Time: started.Add(time.Second), Session: id, Actor: r.Agent, Via: "mcp", Machine: "web-1",
		Operation: "upload", Path: "/etc/motd", Result: "ok", Protocol: "tool", DiffFile: r.Recording + ".1.diff", Run: "G1/d1"})
	cmds, _, _ := e.Store.CommandRecords(store.RecordFilter{Limit: 1})
	xs, _, _ := e.Store.TransferRecords(store.RecordFilter{Limit: 1})

	srv := httptest.NewServer(Handler(e.Bridge, SSH{Gate: gate}, &api.Auth{Store: e.Store}, slog.Default()))
	defer srv.Close()
	reader := connect(t, srv.URL, e.Token(t, "reader", "status:read", "sessions:read"))
	for _, of := range []map[string]any{{"run": "G1/d1"}, {"alert": "G1"}} {
		if res, text := call(t, reader, "list_sessions", of); res.IsError || !strings.Contains(text, `"id":"`+id+`"`) || !strings.Contains(text, `"total":1`) {
			t.Fatalf("list_sessions of %v: %s", of, text)
		}
		of["commands"] = true
		res, text := call(t, reader, "list_sessions", of)
		var page struct {
			Commands []store.CommandRecord `json:"commands"`
		}
		structured, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(structured, &page)
		if len(page.Commands) != 1 || page.Commands[0].Seq != cmds[0].Seq || page.Commands[0].Reason != "read the logs" {
			t.Fatalf("list_sessions of %v: %s", of, text)
		}
	}
	if _, text := call(t, reader, "list_sessions", map[string]any{"run": "G1/d2"}); strings.Contains(text, id) {
		t.Fatalf("list_sessions of another run: %s", text)
	}
	if res, text := call(t, reader, "get_session", map[string]any{"command": cmds[0].Seq, "limit": 4}); res.IsError ||
		!strings.Contains(text, `"output":"one\n"`) || !strings.Contains(text, `"next_offset":4`) || !strings.Contains(text, `"id":"`+id+`"`) {
		t.Fatalf("get_session with command: %s", text)
	}
	if res, text := call(t, reader, "get_session", map[string]any{"transfer": xs[0].Seq}); res.IsError || !strings.Contains(text, `+hello`) {
		t.Fatalf("get_session with transfer: %s", text)
	}
	if res, text := call(t, reader, "get_session", map[string]any{"command": 999}); !res.IsError || !strings.Contains(text, "command.not_found") {
		t.Fatalf("an unknown command: %s", text)
	}
	if res, text := call(t, reader, "list_sessions", map[string]any{"run": "a/b/c"}); !res.IsError || !strings.Contains(text, "bad_input") {
		t.Fatalf("a bad run: %s", text)
	}

	// The run, as an argument and as a header.
	group := testutil.GroupID()
	writer := connect(t, srv.URL, e.Token(t, "writer", "status:read", "alerts:write"))
	if res, text := call(t, writer, "add_note", map[string]any{"id": group, "text": "found it", "run": group + "/d2", "reason": "explain the outage"}); res.IsError {
		t.Fatalf("add_note: %s", text)
	}
	if res, _ := call(t, writer, "add_note", map[string]any{"id": group, "text": "x", "run": "a/b/c"}); !res.IsError {
		t.Fatal("a bad run was taken")
	}
	tr := &http.Client{Transport: headers{token: e.Token(t, "harness", "status:read", "alerts:write"),
		set: map[string]string{store.RunHeader: group + "/d3", store.ReasonHeader: "the harness says"}, next: http.DefaultTransport}}
	harness := connectWith(t, srv.URL, tr)
	if res, text := call(t, harness, "add_note", map[string]any{"id": group, "text": "from the harness"}); res.IsError {
		t.Fatalf("add_note with headers: %s", text)
	}
	for run, reason := range map[string]string{group + "/d2": "explain the outage", group + "/d3": "the harness says"} {
		entries, _, _ := e.Store.AuditQuery(store.AuditFilter{Action: "add_note", Run: run})
		if len(entries) != 1 || entries[0].Reason != reason {
			t.Errorf("run %s: %+v", run, entries)
		}
	}
	_, text := call(t, reader, "get_alert", map[string]any{"id": group})
	if !strings.Contains(text, `"run":"`+group+`/d2"`) {
		t.Errorf("get_alert's record lacks the run: %s", text)
	}
}

// TestAlertWithoutMachinesThroughMCP: an alert on no machine brings no machine's records through MCP: get_alert
// holds none of the file transfers and statements of its time.
func TestAlertWithoutMachinesThroughMCP(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: t.TempDir(), Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutMachine(store.Machine{Name: "web-1", Address: "127.0.0.1:1", User: "beacon"}); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-5 * time.Minute)
	if err := e.Store.RecordCommands([]store.CommandRecord{{Time: at, Session: "s1", Actor: "alice", Via: "ssh", Kind: store.KindSQL, Machine: "web-1",
		Command: "SELECT 1"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.RecordTransfer(store.TransferRecord{Time: at, Session: "s1", Actor: "alice", Via: "mcp", Machine: "web-1", Operation: "upload",
		Path: "/etc/motd", Result: "ok", Protocol: "tool"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{Gate: gate}, &api.Auth{Store: e.Store}, slog.Default()))
	defer srv.Close()
	reader := connect(t, srv.URL, e.Token(t, "reader", "status:read", "sessions:read"))
	if _, text := call(t, reader, "list_sessions", map[string]any{"commands": true}); !strings.Contains(text, "SELECT 1") {
		t.Fatalf("the records are not there to read: %s", text)
	}
	if res, text := call(t, reader, "get_alert", map[string]any{"id": testutil.GroupID()}); res.IsError || strings.Contains(text, "/etc/motd") || strings.Contains(text, "SELECT 1") {
		t.Errorf("an alert on no machine: %s", text)
	}
}

func connectWith(t *testing.T, url string, hc *http.Client) *mcp.ClientSession {
	t.Helper()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: url, HTTPClient: hc}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}
