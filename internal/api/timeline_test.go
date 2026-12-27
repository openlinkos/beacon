package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// recordWorld is two machines' work on record: on web a command with its recording, transcript, record
// and a file written with its diff; on db a command of its own; a machine's change and a request to a
// cluster on the audit log, with a checkpoint after them.
type recordWorld struct {
	e                       *testutil.Env
	c                       client
	auditor, limited        string
	webCmd, dbCmd, transfer uint64
	web, db                 string
	dir                     string // of the recordings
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
	w := recordWorld{e: e, c: client{t, srv}, dir: dir}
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
		started := now.Add(-time.Duration(30-10*i) * time.Minute)
		id := started.Format("20060102-150405") + "-abcde" + strconv.Itoa(i) + "-1"
		machine, _ := e.Store.Machine(m)
		r := store.SessionRecord{ID: id, Agent: "auditor", Principal: "token:auditor", Via: "ssh", Machine: m, Kind: "exec", Command: "uptime",
			MachineRegistration: machine.Registration(),
			Started:             started, Ended: started.Add(time.Second), Exit: &zero, Recording: started.Format("2006/01/02") + "/" + id,
			RecordingState: store.EvidenceComplete, TranscriptState: store.EvidenceComplete, Run: "A1/d1", Reason: "check " + m}
		if m == "web" {
			r.Diffs = 1
		}
		if err := e.Store.PutSession(r); err != nil {
			t.Fatal(err)
		}
		write(r.Recording+".cast", `{"version":3,"term":{"cols":80,"rows":24}}`+"\n"+`[0.1,"o","up 3 days on `+m+`\n"]`+"\n"+`[0.1,"x","0"]`+"\n")
		write(r.Recording+".json", `{"id":"`+id+`","stdout":"up 3 days on `+m+`\n"}`)
		if err := e.Store.RecordCommand(store.CommandRecord{Time: started.Add(time.Second), Session: id, Actor: "auditor", Via: "ssh", Kind: "exec",
			Machine: m, Command: "uptime", Exit: &zero, Run: "A1/d1", Reason: "check " + m}); err != nil {
			t.Fatal(err)
		}
		if m == "web" {
			w.web = id
			write(r.DiffName(1), "--- a/etc/app.conf\n+++ b/etc/app.conf\n@@ -1 +1 @@\n-port = 80\n+port = 8080\n")
			if err := e.Store.RecordTransfer(store.TransferRecord{Time: started.Add(2 * time.Second), Session: id, Actor: "auditor", Via: "mcp", Machine: m,
				Operation: "upload", Path: "/etc/app.conf", Size: 12, Result: "ok", Protocol: "tool", DiffFile: r.DiffName(1), Run: "A1/d1"}); err != nil {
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
			Detail: "get pods in default -> 200", Kube: &store.KubeRequest{Cluster: "prod", Verb: "list", Path: "/api/v1/pods", Status: 200}},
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

func timelineOf(t *testing.T, w recordWorld, token, query string) bridge.TimelinePage {
	t.Helper()
	code, b, _ := w.raw(t, "GET", "/api/v1/timeline?"+query, token, "")
	if code != 200 {
		t.Fatalf("timeline?%s: %d %s", query, code, b)
	}
	var page bridge.TimelinePage
	if err := json.Unmarshal(b, &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func kinds(evs []bridge.Event) string {
	var out []string
	for _, e := range evs {
		out = append(out, e.Kind)
	}
	return strings.Join(out, " ")
}

func TestTimelineRoutes(t *testing.T) {
	t.Parallel()
	w := recordSetup(t)
	page := timelineOf(t, w, w.auditor, "")
	if got := kinds(page.Events); !strings.Contains(got, "command file command config kube") {
		t.Fatalf("the last hour: %s", got)
	}
	// Paged, the same events.
	var paged []bridge.Event
	cursor := ""
	for range 30 {
		p := timelineOf(t, w, w.auditor, "limit=2&cursor="+cursor)
		paged = append(paged, p.Events...)
		if cursor = p.Next; cursor == "" {
			break
		}
	}
	if kinds(paged) != kinds(page.Events) {
		t.Errorf("paged: %s", kinds(paged))
	}
	if got := kinds(timelineOf(t, w, w.auditor, "machine=db").Events); got != "command" {
		t.Errorf("db: %s", got)
	}
	if got := kinds(timelineOf(t, w, w.auditor, "kinds=file,kube").Events); got != "file kube" {
		t.Errorf("files and requests: %s", got)
	}
	if got := kinds(timelineOf(t, w, w.auditor, "run=A1/d1").Events); got != "command file command" {
		t.Errorf("the run: %s", got)
	}
	// A reader limited to web sees nothing of db.
	for _, ev := range timelineOf(t, w, w.limited, "").Events {
		if ev.Machine == "db" {
			t.Errorf("a reader limited to web sees db: %+v", ev)
		}
	}
	for _, bad := range []string{"kinds=nope", "from=yesterday", "limit=0", "run=a/b/c", "cursor=%25%25"} {
		if code, b, _ := w.raw(t, "GET", "/api/v1/timeline?"+bad, w.auditor, ""); code != 400 {
			t.Errorf("%s: %d %s", bad, code, b)
		}
	}
	agent := w.e.Token(t, "vault-only", "secrets:use")
	if code, _, _ := w.raw(t, "GET", "/api/v1/timeline", agent, ""); code != 403 {
		t.Errorf("without a scope that reads the record: %d", code)
	}
}

// An alert's timeline brings the records of its own machines alone, as its reader may see them: an
// alert on no machine none of the file transfers and statements in its window; an alert on db its
// statement on db, but nothing of web, and nothing at all to a reader limited to web.
func TestAlertTimelineRecords(t *testing.T) {
	t.Parallel()
	w := recordSetup(t)
	at := time.Now().UTC().Add(-5 * time.Minute)
	if err := w.e.Store.RecordCommands([]store.CommandRecord{{Time: at, Session: w.db, Actor: "auditor", Via: "ssh", Kind: store.KindSQL,
		Machine: "db", Command: "SELECT 1"}}); err != nil {
		t.Fatal(err)
	}
	if err := w.e.Store.RecordTransfer(store.TransferRecord{Time: at, Session: w.web, Actor: "auditor", Via: "mcp", Machine: "web",
		Operation: "upload", Path: "/etc/motd", Size: 3, Result: "ok", Protocol: "tool"}); err != nil {
		t.Fatal(err)
	}
	records := func(token, alert string) []string {
		t.Helper()
		var out []string
		for _, ev := range timelineOf(t, w, token, "alert="+alert).Events {
			if ev.Kind == "file" || ev.Kind == "sql" || ev.Kind == "command" {
				out = append(out, ev.Kind+" on "+ev.Machine)
			}
		}
		return out
	}
	for name, token := range map[string]string{"auditor": w.auditor, "limited": w.limited} {
		if got := records(token, testutil.GroupID()); len(got) > 0 { // its labels name no machine
			t.Errorf("an alert on no machine, to %s: %v", name, got)
		}
	}
	const key = `{}:{alertname="DiskFull",machine="db"}`
	if err := w.e.Bridge.HandleWebhook(t.Context(), alertmanager.Webhook{Version: "4", GroupKey: key, Status: "firing",
		CommonLabels: map[string]string{"alertname": "DiskFull", "machine": "db", "severity": "warning"},
		Alerts:       []alertmanager.Alert{{Status: "firing", Fingerprint: "d", StartsAt: time.Now()}}}); err != nil {
		t.Fatal(err)
	}
	if got := records(w.auditor, bridge.GroupID(key)); strings.Join(got, ", ") != "sql on db" {
		t.Errorf("an alert on db, to the auditor: %v", got)
	}
	if got := records(w.limited, bridge.GroupID(key)); len(got) > 0 {
		t.Errorf("an alert on db, to a reader limited to web: %v", got)
	}
}

func TestCommandOutputAndDiffRoutes(t *testing.T) {
	t.Parallel()
	w := recordSetup(t)
	code, b, _ := w.raw(t, "GET", "/api/v1/commands/"+strconv.FormatUint(w.webCmd, 10)+"/output", w.auditor, "")
	var out sshgate.CommandOutput
	_ = json.Unmarshal(b, &out)
	if code != 200 || out.Output != "up 3 days on web\n" || out.Source != sshgate.SourceTranscript || out.Run != "A1/d1" {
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
	page := timelineOf(t, w, w.auditor, "run="+id+"/d7")
	if len(page.Events) != 1 || page.Events[0].Kind != "note" || page.Events[0].Reason != "the relay stopped" {
		t.Fatalf("the run's events: %+v", page.Events)
	}
	entries, _, _ := w.e.Store.AuditQuery(store.AuditFilter{Action: "add_note", Run: id + "/d7"})
	if len(entries) != 1 || entries[0].Reason != "the relay stopped" {
		t.Fatalf("the audit entry: %+v", entries)
	}
}

// canonical is the audit chain's encoding of a record, as MANIFEST.json says how to compute it.
func canonical(e bridge.ChainEntry) string {
	var out []byte
	out = append(out, "beacon/event/v1\x00"...)
	out = binary.BigEndian.AppendUint64(out, e.Seq)
	out = binary.BigEndian.AppendUint64(out, uint64(e.TimeUnixNano))
	for _, s := range []string{e.Actor, e.OnBehalf, e.Via, e.Action, e.Object, e.Detail, e.Reason, e.Context, e.IP, e.Client, e.PrevHash} {
		out = binary.BigEndian.AppendUint32(out, uint32(len(s)))
		out = append(out, s...)
	}
	h := sha256.Sum256(out)
	return hex.EncodeToString(h[:])
}

func unzip(t *testing.T, b []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("not a zip: %v (%.200s)", err, b)
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		out[f.Name] = data
	}
	return out
}

func TestTimelineBundle(t *testing.T) {
	t.Parallel()
	w := recordSetup(t)
	code, b, h := w.raw(t, "POST", "/api/v1/timeline/export", w.auditor, `{"kinds":["session","command","file","config","kube"]}`)
	if code != 200 || h.Get("Content-Type") != "application/zip" || !strings.Contains(h.Get("Content-Disposition"), "beacon-timeline-") {
		t.Fatalf("the export: %d %v %.300s", code, h, b)
	}
	files := unzip(t, b)
	var m Manifest
	if err := json.Unmarshal(files["MANIFEST.json"], &m); err != nil {
		t.Fatal(err)
	}
	if m.Format != BundleFormat || m.By != "auditor" || m.Cut || m.Sessions != 2 || len(m.Verify) == 0 {
		t.Fatalf("the manifest: %+v", m)
	}
	listed := map[string]bool{}
	for _, f := range m.Files {
		listed[f.Name] = true
		sum := sha256.Sum256(files[f.Name])
		if hex.EncodeToString(sum[:]) != f.SHA256 || len(files[f.Name]) != f.Size {
			t.Errorf("%s does not match its hash", f.Name)
		}
	}
	for _, name := range []string{"timeline.json", "sessions/" + w.web + "/recording.cast", "sessions/" + w.web + "/transcript.json",
		"sessions/" + w.web + "/commands/" + strconv.FormatUint(w.webCmd, 10) + ".txt", "sessions/" + w.db + "/recording.cast",
		"diffs/" + strconv.FormatUint(w.transfer, 10) + ".diff", "audit/entries.json", "audit/chain.json", "audit/checkpoint.json"} {
		if !listed[name] || files[name] == nil {
			t.Errorf("the bundle lacks %s", name)
		}
	}
	if string(files["sessions/"+w.web+"/commands/"+strconv.FormatUint(w.webCmd, 10)+".txt"]) != "up 3 days on web\n" {
		t.Errorf("the command's output: %q", files["sessions/"+w.web+"/commands/"+strconv.FormatUint(w.webCmd, 10)+".txt"])
	}
	// The audit entries check against the chain and its checkpoint.
	var entries []bridge.ChainEntry
	var chain struct {
		Links []bridge.ChainLink `json:"links"`
	}
	var cp struct {
		Seq  uint64 `json:"seq"`
		Head string `json:"head"`
	}
	_ = json.Unmarshal(files["audit/entries.json"], &entries)
	_ = json.Unmarshal(files["audit/chain.json"], &chain)
	_ = json.Unmarshal(files["audit/checkpoint.json"], &cp)
	if len(entries) < 2 || len(chain.Links) < len(entries) {
		t.Fatalf("audit: %d entries, %d links", len(entries), len(chain.Links))
	}
	byHash := map[uint64]string{}
	for i, l := range chain.Links {
		if i > 0 && l.PrevHash != chain.Links[i-1].Hash {
			t.Errorf("link %d does not follow the one before", l.Seq)
		}
		byHash[l.Seq] = l.Hash
	}
	for _, e := range entries {
		if e.Redacted {
			continue
		}
		if got := canonical(e); got != e.Hash || byHash[e.Seq] != e.Hash {
			t.Errorf("entry %d: computed %s, its hash %s, the chain's %s", e.Seq, got, e.Hash, byHash[e.Seq])
		}
	}
	if byHash[cp.Seq] != cp.Head {
		t.Errorf("the checkpoint at %d: head %s, the chain %s", cp.Seq, cp.Head, byHash[cp.Seq])
	}
	// The export is on the audit log.
	if got, _, _ := w.e.Store.AuditQuery(store.AuditFilter{Action: "timeline_export"}); len(got) != 1 || got[0].Actor != "auditor" {
		t.Errorf("the export's audit entry: %+v", got)
	}

	// A reader limited to web: nothing of db.
	_, b, _ = w.raw(t, "POST", "/api/v1/timeline/export", w.limited, "")
	for name := range unzip(t, b) {
		if strings.Contains(name, w.db) {
			t.Errorf("a reader limited to web got %s", name)
		}
	}
	// A bound: what does not fit is left out, and the manifest says so.
	maxBundleBytes = 400
	t.Cleanup(func() { maxBundleBytes = MaxBundleBytes })
	_, b, _ = w.raw(t, "POST", "/api/v1/timeline/export", w.auditor, "")
	files = unzip(t, b)
	m = Manifest{}
	_ = json.Unmarshal(files["MANIFEST.json"], &m)
	if !m.Cut || len(m.Omitted) == 0 || len(m.Why) == 0 {
		t.Errorf("a bundle over its bound: %+v", m)
	}
	total := 0
	for _, f := range m.Files {
		if f.Name != "MANIFEST.json" {
			total += f.Size
		}
	}
	if total > 400 {
		t.Errorf("the bundle holds %d bytes, over its bound", total)
	}
	if code, _, _ := w.raw(t, "POST", "/api/v1/timeline/export", w.auditor, `{"kinds":["nope"]}`); code != 400 {
		t.Errorf("bad kinds: %d", code)
	}
}
