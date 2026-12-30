package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// export asks for the bundle of the alert testutil fires.
func (w recordWorld) export(t *testing.T, token string) (int, []byte, http.Header) {
	t.Helper()
	return w.raw(t, "POST", "/api/v1/alerts/"+testutil.GroupID()+"/export", token, "")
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

// TestAlertExport: the bundle of an alert holds its record and its evidence, the sessions of the agent runs for
// it with their commands and file transfers, and the audit entries on it and of those runs, which check against
// the chain; nothing of another run, and to each reader what they may see. The export is on the audit log.
func TestAlertExport(t *testing.T) {
	t.Parallel()
	w := recordSetup(t)
	id, at := testutil.GroupID(), time.Now().UTC().Add(-10*time.Minute)
	other := store.SessionRecord{ID: at.Format("20060102-150405") + "-fffff3-1", Agent: "auditor", Principal: "token:auditor", Via: "ssh", Machine: "web", Kind: "exec",
		Command: "of another alert", Started: at, Ended: at.Add(time.Second), Run: "a1b2/d1"}
	for _, err := range []error{
		w.e.Store.PutSession(other),
		w.e.Store.RecordCommand(store.CommandRecord{Time: at, Session: other.ID, Actor: "auditor", Via: "ssh", Kind: "exec", Machine: "web", Command: other.Command, Run: other.Run}),
		w.e.Store.Audit(store.AuditEntry{Time: at, Actor: "auditor", Via: "api", Action: "add_note", Target: "another", Run: other.Run}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	writer := w.e.Token(t, "writer", "status:read", "alerts:write")
	if code, b, _ := w.raw(t, "POST", "/api/v1/alerts/"+id+"/notes", writer, `{"text":"the port was wrong"}`); code != http.StatusCreated {
		t.Fatalf("a note: %d %s", code, b)
	}

	code, b, h := w.export(t, w.auditor)
	if code != 200 || h.Get("Content-Type") != "application/zip" || !strings.Contains(h.Get("Content-Disposition"), "beacon-alert-") {
		t.Fatalf("the export: %d %v %.300s", code, h, b)
	}
	files := unzip(t, b)
	var m Manifest
	if err := json.Unmarshal(files["MANIFEST.json"], &m); err != nil {
		t.Fatal(err)
	}
	if m.Format != BundleFormat || m.By != "auditor" || m.Alert != id || m.Cut || m.Sessions != 2 || m.Commands != 2 || m.Transfers != 1 || m.Audit != 2 || m.Window.From.IsZero() || len(m.Verify) == 0 {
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
	output := "sessions/" + w.web + "/commands/" + strconv.FormatUint(w.webCmd, 10) + ".txt"
	for _, name := range []string{"alert.json", "sessions.json", "commands.json", "file-transfers.json", "sessions/" + w.web + "/recording.cast", "sessions/" + w.web + "/transcript.json",
		output, "sessions/" + w.db + "/recording.cast", "diffs/" + strconv.FormatUint(w.transfer, 10) + ".diff", "audit/entries.json", "audit/chain.json", "audit/checkpoint.json"} {
		if !listed[name] || files[name] == nil {
			t.Errorf("the bundle lacks %s", name)
		}
	}
	if string(files[output]) != "up 3 days on web\n" {
		t.Errorf("the command's output: %q", files[output])
	}
	for _, name := range []string{"sessions.json", "commands.json", "audit/entries.json"} {
		if strings.Contains(string(files[name]), "another") || strings.Contains(string(files[name]), other.ID) {
			t.Errorf("%s has what was done for another alert: %s", name, files[name])
		}
	}
	var d bridge.AlertDetail
	if err := json.Unmarshal(files["alert.json"], &d); err != nil || d.Alert.ID != id || len(d.Record) == 0 || d.Record[len(d.Record)-1].Text != "the port was wrong" || d.Evidence.Window != m.Window {
		t.Errorf("the alert: %v %s", err, files["alert.json"])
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
	if len(entries) != 2 || entries[0].Action != store.KubeRequestAction || entries[1].Action != "add_note" || len(chain.Links) < len(entries) {
		t.Fatalf("audit: %+v, %d links", entries, len(chain.Links))
	}
	byHash := map[uint64]string{}
	for i, l := range chain.Links {
		if i > 0 && l.PrevHash != chain.Links[i-1].Hash {
			t.Errorf("link %d does not follow the one before", l.Seq)
		}
		byHash[l.Seq] = l.Hash
	}
	whole := 0
	for _, e := range entries {
		if byHash[e.Seq] != e.Hash {
			t.Errorf("entry %d is not the chain's", e.Seq)
		}
		if e.Redacted {
			continue
		}
		if whole++; canonical(e) != e.Hash {
			t.Errorf("entry %d: computed %s, its hash %s", e.Seq, canonical(e), e.Hash)
		}
	}
	if whole == 0 {
		t.Error("no entry is whole")
	}
	if byHash[cp.Seq] != cp.Head {
		t.Errorf("the checkpoint at %d: head %s, the chain %s", cp.Seq, cp.Head, byHash[cp.Seq])
	}
	if got, _, _ := w.e.Store.AuditQuery(store.AuditFilter{Action: "alert_export"}); len(got) != 1 || got[0].Actor != "auditor" || got[0].Target != id ||
		got[0].Detail != "2 sessions; 2 commands; 1 file transfers; 2 audit entries" {
		t.Errorf("the export's audit entry: %+v", got)
	}

	// A reader limited to web: nothing of db.
	_, b, _ = w.export(t, w.limited)
	files = unzip(t, b)
	for name, data := range files {
		if strings.Contains(name, w.db) || strings.Contains(string(data), w.db) || strings.Contains(string(data), "check db") {
			t.Errorf("a reader limited to web got db's work in %s", name)
		}
	}
	if files["sessions/"+w.web+"/recording.cast"] == nil {
		t.Error("a reader limited to web lacks web's recording")
	}
	// status:read alone: that there were sessions, and nothing of what was run in them.
	_, b, _ = w.export(t, w.e.Token(t, "status", "status:read"))
	files = unzip(t, b)
	for name, data := range files {
		if strings.HasPrefix(name, "sessions/") || strings.HasPrefix(name, "diffs/") || strings.Contains(string(data), "uptime") || strings.Contains(string(data), "/etc/app.conf") {
			t.Errorf("status:read alone gives %s: %s", name, data)
		}
	}
	m = Manifest{}
	if _ = json.Unmarshal(files["MANIFEST.json"], &m); m.Sessions != 2 || m.Commands != 0 || m.Transfers != 0 || !m.Cut || len(m.Omitted) != 2 {
		t.Errorf("the manifest for status:read alone: %+v", m)
	}

	// What is refused, and leaves nothing on the audit log.
	_, before, _ := w.e.Store.AuditQuery(store.AuditFilter{Action: "alert_export"})
	for _, r := range []struct {
		path, token string
		header      []string
		code        int
		want        string
	}{
		{"/api/v1/alerts/nope/export", w.auditor, nil, 404, "alert.not_found"},
		{"/api/v1/alerts/" + id + "/export?before=yesterday", w.auditor, nil, 400, "bad_input"},
		{"/api/v1/alerts/" + id + "/export", w.auditor, []string{store.RunHeader, "../x"}, 400, "bad_input"},
		{"/api/v1/alerts/" + id + "/export", w.e.Token(t, "sessions", "sessions:read", "machines:ssh"), nil, 403, "auth.scope"},
	} {
		if code, b, _ := w.raw(t, "POST", r.path, r.token, "", r.header...); code != r.code || !strings.Contains(string(b), r.want) {
			t.Errorf("%s: %d %s, want %d %s", r.path, code, b, r.code, r.want)
		}
	}
	if _, after, _ := w.e.Store.AuditQuery(store.AuditFilter{Action: "alert_export"}); after != before {
		t.Errorf("%d exports on the audit log, %d before what was refused", after, before)
	}
}

// TestBundleBound: what does not fit a bundle is left out, and its manifest says so. The bound is lowered for
// the whole package, so this runs beside no other test.
func TestBundleBound(t *testing.T) {
	w := recordSetup(t)
	maxBundleBytes = 400
	t.Cleanup(func() { maxBundleBytes = MaxBundleBytes })
	_, b, _ := w.export(t, w.auditor)
	var m Manifest
	_ = json.Unmarshal(unzip(t, b)["MANIFEST.json"], &m)
	if !m.Cut || len(m.Omitted) == 0 || len(m.Why) == 0 {
		t.Errorf("a bundle over its bound: %+v", m)
	}
	total := 0
	for _, f := range m.Files {
		total += f.Size
	}
	if total > 400 {
		t.Errorf("the bundle holds %d bytes, over its bound", total)
	}
}

// TestBundleHoldsEveryCommand: a bundle has the output of every command of a long session, not of its
// newest thousand, and its manifest names what is left out and why: outputs no transcript holds, a
// recording that cannot be read, a diff that is gone.
func TestBundleHoldsEveryCommand(t *testing.T) {
	t.Parallel()
	w := recordSetup(t)
	const kept, lost = 2300, 3
	started := time.Now().UTC().Add(-25 * time.Minute)
	id := started.Format("20060102-150405") + "-fffff1-1"
	machine, _ := w.e.Store.Machine("web")
	r := store.SessionRecord{ID: id, Agent: "auditor", Principal: "token:auditor", Via: "ssh", Machine: "web", Kind: sshgate.KindDatabase,
		MachineRegistration: machine.Registration(), Started: started, Ended: started.Add(5 * time.Minute), Run: w.run,
		Recording: started.Format("2006/01/02") + "/" + id, RecordingState: store.EvidenceComplete, TranscriptState: store.EvidenceComplete}
	if err := w.e.Store.PutSession(r); err != nil {
		t.Fatal(err)
	}
	transcript := sshgate.Transcript{SessionRecord: r}
	var recs []store.CommandRecord
	for i := range kept + lost {
		at := float64(i) / 10
		c := sshgate.Command{Command: "SELECT " + strconv.Itoa(i), Offset: at, Output: "row " + strconv.Itoa(i)}
		if i < kept {
			transcript.Commands = append(transcript.Commands, c)
		}
		recs = append(recs, store.CommandRecord{Time: started.Add(time.Duration(at * float64(time.Second))), Session: id, Actor: "auditor", Via: "ssh",
			Kind: store.KindSQL, Machine: "web", Command: c.Command, Offset: at, Run: w.run})
	}
	recordInParts(t, w, recs)
	if err := w.e.Store.RecordTransfer(store.TransferRecord{Time: started, Session: w.web, Actor: "auditor", Via: "mcp", Machine: "web", Operation: "upload",
		Path: "/etc/gone.conf", Result: "ok", Protocol: "tool", DiffFile: "none.diff", Run: w.run}); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(transcript)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(w.dir, filepath.FromSlash(r.Recording)+".json") // and no recording beside it
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	code, b, _ := w.export(t, w.auditor)
	if code != 200 {
		t.Fatalf("the export: %d %.300s", code, b)
	}
	files := unzip(t, b)
	outputs, first := 0, string(files["sessions/"+id+"/commands/"+strconv.FormatUint(firstSeq(t, w, id), 10)+".txt"])
	for name := range files {
		if strings.HasPrefix(name, "sessions/"+id+"/commands/") {
			outputs++
		}
	}
	if outputs != kept || first != "row 0" {
		t.Errorf("the bundle has the outputs of %d commands of %d, the first %q", outputs, kept, first)
	}
	var m Manifest
	if err := json.Unmarshal(files["MANIFEST.json"], &m); err != nil {
		t.Fatal(err)
	}
	said := map[string]string{}
	for _, o := range m.Omitted {
		said[o.Name] = o.Why
	}
	if !m.Cut || len(m.Why) == 0 {
		t.Errorf("the manifest does not say that something is left out: %+v", m.Why)
	}
	if why := said["sessions/"+id+"/commands/"]; !strings.Contains(why, fmt.Sprintf("the output of %d commands", lost)) || !strings.Contains(why, "transcript does not hold") {
		t.Errorf("the outputs that are not there: %q", why)
	}
	if said["sessions/"+id+"/recording.cast"] == "" {
		t.Errorf("the recording that cannot be read is not named: %+v", m.Omitted)
	}
	if len(m.Omitted) != 3 {
		t.Errorf("left out: %+v", m.Omitted)
	}
}

// recordInParts writes recs a hundred at a time: one write of them all outlasts the 15 seconds the log gives
// it, on a busy machine with the race detector.
func recordInParts(t *testing.T, w recordWorld, recs []store.CommandRecord) {
	t.Helper()
	for part := range slices.Chunk(recs, 100) {
		if err := w.e.Store.RecordCommands(part); err != nil {
			t.Fatal(err)
		}
	}
}

func firstSeq(t *testing.T, w recordWorld, session string) uint64 {
	t.Helper()
	recs, _, err := w.e.Store.CommandRecords(store.RecordFilter{Session: session, Limit: 1, Ascending: true})
	if err != nil || len(recs) != 1 {
		t.Fatal(recs, err)
	}
	return recs[0].Seq
}

// TestOutputsOfALongShell: a shell whose transcript is gone has each command's output from its recording,
// from where it starts to where the next one does, however many commands follow; on its own and in a bundle.
func TestOutputsOfALongShell(t *testing.T) {
	t.Parallel()
	w := recordSetup(t)
	const n = 1500
	started := time.Now().UTC().Add(-25 * time.Minute)
	id := started.Format("20060102-150405") + "-fffff2-1"
	machine, _ := w.e.Store.Machine("web")
	r := store.SessionRecord{ID: id, Agent: "auditor", Principal: "token:auditor", Via: "ssh", Machine: "web", Kind: "shell",
		MachineRegistration: machine.Registration(), Started: started, Ended: started.Add(5 * time.Minute), Run: w.run,
		Recording: started.Format("2006/01/02") + "/" + id, RecordingState: store.EvidenceComplete, TranscriptState: store.EvidenceUnavailable}
	if err := w.e.Store.PutSession(r); err != nil {
		t.Fatal(err)
	}
	cast := &strings.Builder{}
	cast.WriteString(`{"version":3,"term":{"cols":80,"rows":24}}` + "\n")
	var recs []store.CommandRecord
	for i := range n {
		fmt.Fprintf(cast, "[0.1,\"o\",\"line %d\\r\\n\"]\n", i)
		at := float64(i+1) / 10
		recs = append(recs, store.CommandRecord{Time: started.Add(time.Duration(at * float64(time.Second))), Session: id, Actor: "auditor", Via: "ssh",
			Kind: "shell", Machine: "web", Command: "echo " + strconv.Itoa(i), Offset: at, Run: w.run})
	}
	recordInParts(t, w, recs)
	if err := os.WriteFile(filepath.Join(w.dir, filepath.FromSlash(r.Recording)+".cast"), []byte(cast.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	first := strconv.FormatUint(firstSeq(t, w, id), 10)
	code, b, _ := w.raw(t, "GET", "/api/v1/commands/"+first+"/output", w.auditor, "")
	var out sshgate.CommandOutput
	if err := json.Unmarshal(b, &out); err != nil || code != 200 || out.Output != "line 0" {
		t.Errorf("the first command's output: %d %q %v", code, out.Output, err)
	}
	code, b, _ = w.export(t, w.auditor)
	if code != 200 {
		t.Fatalf("the export: %d %.300s", code, b)
	}
	files := unzip(t, b)
	outputs := 0
	for name := range files {
		if strings.HasPrefix(name, "sessions/"+id+"/commands/") {
			outputs++
		}
	}
	if got := string(files["sessions/"+id+"/commands/"+first+".txt"]); outputs != n || got != "line 0" {
		t.Errorf("the bundle has the outputs of %d commands of %d, the first %q", outputs, n, got)
	}
}

// TestWhatATransferSet: the owner, the size and the time a file was given are in the list of transfers and in
// its CSV file.
func TestWhatATransferSet(t *testing.T) {
	t.Parallel()
	w := recordSetup(t)
	size := int64(0)
	if err := w.e.Store.RecordTransfer(store.TransferRecord{Time: time.Now().Add(-10 * time.Minute), Session: w.web, Actor: "auditor", Via: "ssh", Machine: "web",
		Operation: store.TransferAttributes, Path: "/etc/app.conf", Mode: "0600", Owner: "0:20", NewSize: &size, Modified: time.Unix(1577934245, 0).UTC(),
		Result: "ok", Protocol: "sftp"}); err != nil {
		t.Fatal(err)
	}
	_, b, _ := w.raw(t, "GET", "/api/v1/file-transfers?operation=attributes", w.auditor, "")
	for _, want := range []string{`"mode": "0600"`, `"owner": "0:20"`, `"new_size": 0`, `"modified": "2020-01-02T03:04:05Z"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the list lacks %s: %s", want, b)
		}
	}
	_, b, _ = w.raw(t, "GET", "/api/v1/file-transfers?operation=attributes&format=csv", w.auditor, "")
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.HasSuffix(strings.TrimSpace(lines[0]), "session,mode,owner,new_size,modified") ||
		!strings.HasSuffix(strings.TrimSpace(lines[1]), ",0600,0:20,0,2020-01-02T03:04:05Z") {
		t.Errorf("the CSV file: %q", lines)
	}
}
