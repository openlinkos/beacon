package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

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
		MachineRegistration: machine.Registration(), Started: started, Ended: started.Add(5 * time.Minute),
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
			Kind: store.KindSQL, Machine: "web", Command: c.Command, Offset: at})
	}
	recordInParts(t, w, recs)
	if err := w.e.Store.RecordTransfer(store.TransferRecord{Time: started, Session: w.web, Actor: "auditor", Via: "mcp", Machine: "web", Operation: "upload",
		Path: "/etc/gone.conf", Result: "ok", Protocol: "tool", DiffFile: "none.diff"}); err != nil {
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
	code, b, _ := w.raw(t, "POST", "/api/v1/timeline/export", w.auditor, `{"kinds":["session","command","sql","file"]}`)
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
		MachineRegistration: machine.Registration(), Started: started, Ended: started.Add(5 * time.Minute),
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
			Kind: "shell", Machine: "web", Command: "echo " + strconv.Itoa(i), Offset: at})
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
	code, b, _ = w.raw(t, "POST", "/api/v1/timeline/export", w.auditor, `{"kinds":["session","command"]}`)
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

// TestWhatATransferSet: the owner, the size and the time a file was given are in the list of transfers, in
// its CSV file and in the timeline.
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
	page := timelineOf(t, w, w.auditor, "kinds=file")
	said := ""
	for _, e := range page.Events {
		if e.Type == store.TransferAttributes {
			said = e.Text
		}
	}
	if said != "/etc/app.conf (mode 0600, owner 0:20, size 0, modified 2020-01-02T03:04:05Z)" {
		t.Errorf("the timeline says %q", said)
	}
}
