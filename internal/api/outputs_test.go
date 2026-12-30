package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// recordWorld is two machines' work on record: on web a command with its recording, transcript, record
// and a file written with its diff; on db a command of its own; a machine's change and a request to a
// cluster on the audit log, with a checkpoint after them. All of it but the change is of one agent run for the
// alert testutil fires.
type recordWorld struct {
	e                       *testutil.Env
	c                       client
	auditor, limited        string
	webCmd, dbCmd, transfer uint64
	web, db                 string
	dir                     string // of the recordings
	run                     string
}

func (w recordWorld) raw(t *testing.T, method, path, token, body string, header ...string) (int, []byte, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, w.c.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := w.c.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header
}

func recordSetup(t *testing.T) recordWorld {
	t.Helper()
	e := testutil.New(t)
	dir := filepath.Join(t.TempDir(), "rec")
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: dir, Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []store.Machine{{Name: "web", Address: "127.0.0.1:1", User: "beacon"}, {Name: "db", Address: "127.0.0.1:2", User: "beacon"}} {
		if err := e.Store.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default()}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	w := recordWorld{e: e, c: client{t, srv}, dir: dir, run: testutil.GroupID() + "/d1"}
	w.auditor = e.Token(t, "auditor", "status:read", "sessions:read")
	w.limited = e.Token(t, "limited", "status:read", "sessions:read")
	if _, err := e.Store.UpdateToken("limited", func(tk *store.Token) error { tk.MachineAccess = store.NamedAccess(); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Store.SaveAccessRule(store.AccessRule{Name: "web only", Subjects: []store.Subject{{Kind: store.SubjectToken, Name: "limited"}},
		Machines: store.MachineSelector{Names: []string{"web"}}}, 0, "test", "test", nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	zero := 0
	write := func(name, content string) {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i, m := range []string{"web", "db"} {
		started := now.Add(-time.Duration(28-10*i) * time.Minute)
		id := started.Format("20060102-150405") + "-abcde" + strconv.Itoa(i) + "-1"
		machine, _ := e.Store.Machine(m)
		r := store.SessionRecord{ID: id, Agent: "auditor", Principal: "token:auditor", Via: "ssh", Machine: m, Kind: "exec", Command: "uptime",
			MachineRegistration: machine.Registration(),
			Started:             started, Ended: started.Add(time.Second), Exit: &zero, Recording: started.Format("2006/01/02") + "/" + id,
			RecordingState: store.EvidenceComplete, TranscriptState: store.EvidenceComplete, Run: w.run, Reason: "check " + m}
		if m == "web" {
			r.Diffs = 1
		}
		if err := e.Store.PutSession(r); err != nil {
			t.Fatal(err)
		}
		write(r.Recording+".cast", `{"version":3,"term":{"cols":80,"rows":24}}`+"\n"+`[0.1,"o","up 3 days on `+m+`\n"]`+"\n"+`[0.1,"x","0"]`+"\n")
		write(r.Recording+".json", `{"id":"`+id+`","stdout":"up 3 days on `+m+`\n"}`)
		if err := e.Store.RecordCommand(store.CommandRecord{Time: started.Add(time.Second), Session: id, Actor: "auditor", Via: "ssh", Kind: "exec",
			Machine: m, Command: "uptime", Exit: &zero, Run: w.run, Reason: "check " + m}); err != nil {
			t.Fatal(err)
		}
		if m == "web" {
			w.web = id
			write(r.DiffName(1), "--- a/etc/app.conf\n+++ b/etc/app.conf\n@@ -1 +1 @@\n-port = 80\n+port = 8080\n")
			if err := e.Store.RecordTransfer(store.TransferRecord{Time: started.Add(2 * time.Second), Session: id, Actor: "auditor", Via: "mcp", Machine: m,
				Operation: "upload", Path: "/etc/app.conf", Size: 12, Result: "ok", Protocol: "tool", DiffFile: r.DiffName(1), Run: w.run}); err != nil {
				t.Fatal(err)
			}
		} else {
			w.db = id
		}
	}
	recs, _, _ := e.Store.CommandRecords(store.RecordFilter{Limit: 10})
	for _, c := range recs {
		if c.Machine == "web" {
			w.webCmd = c.Seq
		} else {
			w.dbCmd = c.Seq
		}
	}
	xs, _, _ := e.Store.TransferRecords(store.RecordFilter{Limit: 10})
	w.transfer = xs[0].Seq
	for _, a := range []store.AuditEntry{
		{Time: now.Add(-15 * time.Minute), Actor: "alice", Via: "console", Action: "machine_update", Target: "web", Detail: "labels"},
		{Time: now.Add(-14 * time.Minute), Actor: "auditor", Via: "kube", Action: store.KubeRequestAction, Target: store.ClusterTarget("prod"),
			Detail: "get pods in default -> 200", Kube: &store.KubeRequest{Cluster: "prod", Verb: "list", Path: "/api/v1/pods", Status: 200, Run: w.run}, Run: w.run},
	} {
		if err := e.Store.Audit(a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Store.CheckpointAudit(); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestCommandOutputAndDiffRoutes(t *testing.T) {
	t.Parallel()
	w := recordSetup(t)
	code, b, _ := w.raw(t, "GET", "/api/v1/commands/"+strconv.FormatUint(w.webCmd, 10)+"/output", w.auditor, "")
	var out sshgate.CommandOutput
	_ = json.Unmarshal(b, &out)
	if code != 200 || out.Output != "up 3 days on web\n" || out.Source != sshgate.SourceTranscript || out.Run != w.run {
		t.Fatalf("the output: %d %s", code, b)
	}
	code, b, _ = w.raw(t, "GET", "/api/v1/commands/"+strconv.FormatUint(w.webCmd, 10)+"/output?offset=3&limit=4", w.auditor, "")
	_ = json.Unmarshal(b, &out)
	if code != 200 || out.Output != "3 da" || out.NextOffset == nil || *out.NextOffset != 7 {
		t.Fatalf("a page: %d %s", code, b)
	}
	for _, path := range []string{"/api/v1/commands/" + strconv.FormatUint(w.dbCmd, 10) + "/output", "/api/v1/commands/999/output", "/api/v1/commands/x/output"} {
		if code, b, _ := w.raw(t, "GET", path, w.limited, ""); code != 404 || !strings.Contains(string(b), "command.not_found") {
			t.Errorf("%s for a reader limited to web: %d %s", path, code, b)
		}
	}
	code, b, _ = w.raw(t, "GET", "/api/v1/file-transfers/"+strconv.FormatUint(w.transfer, 10)+"/diff", w.limited, "")
	var d sshgate.FileDiff
	_ = json.Unmarshal(b, &d)
	if code != 200 || !strings.Contains(d.Diff, "+port = 8080") {
		t.Fatalf("the diff: %d %s", code, b)
	}
	if code, b, _ := w.raw(t, "GET", "/api/v1/file-transfers/999/diff", w.auditor, ""); code != 404 || !strings.Contains(string(b), "transfer.not_found") {
		t.Errorf("no such transfer: %d %s", code, b)
	}
}

func TestRunHeaders(t *testing.T) {
	t.Parallel()
	w := recordSetup(t)
	writer := w.e.Token(t, "writer", "status:read", "alerts:write")
	id := testutil.GroupID()
	if code, b, _ := w.raw(t, "POST", "/api/v1/alerts/"+id+"/notes", writer, `{"text":"restarted the relay"}`,
		store.RunHeader, id+"/d7", store.ReasonHeader, "the relay\u202e stopped"); code != http.StatusCreated {
		t.Fatalf("a note: %d %s", code, b)
	}
	if code, _, _ := w.raw(t, "POST", "/api/v1/alerts/"+id+"/notes", writer, `{"text":"x"}`, store.RunHeader, "../x"); code != 400 {
		t.Errorf("a bad run: %d", code)
	}
	if got := w.c.listed(w.auditor, "/api/v1/audit?run="+id+"/d7", "entries", "reason"); !slices.Equal(got, []string{"the relay stopped"}) {
		t.Fatalf("the run's entries: %q", got)
	}
	d, err := w.e.Bridge.AlertDetail(t.Context(), store.Principal{Scopes: []string{"status:read"}}, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if last := d.Record[len(d.Record)-1]; last.Kind != "note" || last.Run != id+"/d7" || last.Reason != "the relay stopped" {
		t.Errorf("the alert's record: %+v", last)
	}
}
