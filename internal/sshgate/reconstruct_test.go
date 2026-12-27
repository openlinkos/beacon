package sshgate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// owner reads every record in full.
var owner = store.Principal{User: "alice", Scopes: []string{"status:read", "sessions:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}

func hexSHA(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// lastTransfer is the newest file transfer of path.
func lastTransfer(t *testing.T, st *store.Store, path string) store.TransferRecord {
	t.Helper()
	got, _, err := st.TransferRecords(store.RecordFilter{Search: path, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got {
		if r.Path == path && r.Operation == store.TransferUpload {
			return r
		}
	}
	t.Fatalf("no upload of %s: %+v", path, got)
	return store.TransferRecord{}
}

func TestToolsKeepWhatFilesBecame(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code", Run: "A1/d1", Reason: "fix the config"}
	dir := t.TempDir()
	path := filepath.ToSlash(filepath.Join(dir, "app.conf"))

	// A new file: no hash before, a diff from nothing.
	if _, err := e.g.WriteFile(ctx, who, "box", path, "port = 80\nworkers = 2\n"); err != nil {
		t.Fatal(err)
	}
	x := lastTransfer(t, e.st, path)
	if !x.NewFile || x.SHA256Before != "" || x.SHA256After != hexSHA("port = 80\nworkers = 2\n") || !x.Diff || x.Run != "A1/d1" || x.Reason != "fix the config" {
		t.Fatalf("a new file: %+v", x)
	}
	d, err := e.g.TransferDiffFor(ctx, owner, x.Seq)
	if err != nil || !strings.Contains(d.Diff, "--- /dev/null") || !strings.Contains(d.Diff, "+port = 80") {
		t.Fatalf("its diff: %+v %v", d, err)
	}

	// Written again: read before, so the change is known.
	if _, err := e.g.WriteFile(ctx, who, "box", path, "port = 8080\nworkers = 2\n"); err != nil {
		t.Fatal(err)
	}
	x = lastTransfer(t, e.st, path)
	if x.NewFile || x.SHA256Before != hexSHA("port = 80\nworkers = 2\n") || x.SHA256After != hexSHA("port = 8080\nworkers = 2\n") || !x.Diff {
		t.Fatalf("a file written again: %+v", x)
	}
	d, _ = e.g.TransferDiffFor(ctx, owner, x.Seq)
	if !strings.Contains(d.Diff, "-port = 80\n+port = 8080\n") || !strings.Contains(d.Diff, "--- a"+path) {
		t.Fatalf("its diff:\n%s", d.Diff)
	}

	// Edited.
	if _, err := e.g.EditFile(ctx, who, "box", EditInput{Path: path, OldString: "workers = 2", NewString: "workers = 8"}); err != nil {
		t.Fatal(err)
	}
	x = lastTransfer(t, e.st, path)
	d, _ = e.g.TransferDiffFor(ctx, owner, x.Seq)
	if x.SHA256Before != hexSHA("port = 8080\nworkers = 2\n") || x.SHA256After != hexSHA("port = 8080\nworkers = 8\n") ||
		!strings.Contains(d.Diff, "-workers = 2\n+workers = 8\n") {
		t.Fatalf("an edit: %+v\n%s", x, d.Diff)
	}
	if r, ok := e.st.Session(x.Session); !ok || r.Diffs != 1 || r.Run != "A1/d1" {
		t.Fatalf("the edit's session: %+v", r)
	}

	// A file whose name says it holds secrets: its hashes, not its contents.
	secret := filepath.ToSlash(filepath.Join(dir, ".env"))
	for _, content := range []string{"TOKEN=one\n", "TOKEN=two\n"} {
		if _, err := e.g.WriteFile(ctx, who, "box", secret, content); err != nil {
			t.Fatal(err)
		}
	}
	x = lastTransfer(t, e.st, secret)
	if x.Diff || x.DiffOmitted != store.DiffSecret || x.SHA256After != hexSHA("TOKEN=two\n") || x.SHA256Before != hexSHA("TOKEN=one\n") {
		t.Fatalf("a secret's transfer: %+v", x)
	}
	d, _ = e.g.TransferDiffFor(ctx, owner, x.Seq)
	if d.Diff != "" || !strings.Contains(d.Note, "contents not kept") {
		t.Fatalf("a secret's diff: %+v", d)
	}
	r, _ := e.st.Session(x.Session)
	if tr, err := e.g.Session(r.ID); err != nil || strings.Contains(tr.Stdout, "TOKEN=one") {
		t.Fatalf("the old secret reached the transcript: %+v %v", tr.Stdout, err)
	}

	// A reader who may not see the session's detail sees no diff.
	meta := store.Principal{User: "bob", Scopes: []string{"status:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}
	if _, err := e.g.TransferDiffFor(ctx, meta, x.Seq); !errors.Is(err, ErrNoTransfer) {
		t.Fatalf("metadata only: %v", err)
	}

	// Pruning the session takes its diffs with it.
	diffFile := filepath.Join(e.dir, filepath.FromSlash(lastTransfer(t, e.st, path).DiffFile))
	if _, err := os.Stat(diffFile); err != nil {
		t.Fatalf("the diff's file: %v", err)
	}
	e.g.d.Keep = time.Nanosecond
	later(time.Now())
	e.g.prune()
	if _, err := os.Stat(diffFile); !os.IsNotExist(err) {
		t.Fatalf("a pruned session's diff is still there: %v", err)
	}
}

func TestCommandOutputOfACommand(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code", Run: "A1/d1", Reason: "look at the logs"}
	var want strings.Builder
	for i := range 300 {
		want.WriteString("line ")
		want.WriteString(strings.Repeat("x", i%7))
		want.WriteString("\n")
	}
	r, err := e.g.Run(ctx, who, "box", RunInput{Command: "printf '" + strings.ReplaceAll(want.String(), "\n", `\n`) + "'; echo oops >&2"})
	if err != nil {
		t.Fatal(err)
	}
	recs, _, _ := e.st.CommandRecords(store.RecordFilter{Limit: 10})
	if len(recs) != 1 || recs[0].Session != r.Session || recs[0].Run != "A1/d1" || recs[0].Reason != "look at the logs" {
		t.Fatalf("the command's record: %+v", recs)
	}
	seq := recs[0].Seq
	var got strings.Builder
	offset, pages := 0, 0
	for {
		out, err := e.g.CommandOutputFor(ctx, owner, seq, "", offset, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if out.Source != SourceTranscript || out.Stream != StreamStdout || out.StderrChars == 0 || out.Total != len([]rune(want.String())) {
			t.Fatalf("a page: %+v", out)
		}
		got.WriteString(out.Output)
		pages++
		if out.NextOffset == nil {
			break
		}
		offset = *out.NextOffset
	}
	if got.String() != want.String() || pages < 2 {
		t.Fatalf("%d pages, the output %q", pages, got.String())
	}
	if out, err := e.g.CommandOutputFor(ctx, owner, seq, StreamStderr, 0, 0); err != nil || out.Output != "oops\n" {
		t.Fatalf("stderr: %+v %v", out, err)
	}
	meta := store.Principal{User: "bob", Scopes: []string{"status:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}
	if _, err := e.g.CommandOutputFor(ctx, meta, seq, "", 0, 0); !errors.Is(err, ErrNoCommand) {
		t.Fatalf("metadata only: %v", err)
	}
	if _, err := e.g.CommandOutputFor(ctx, owner, seq+100, "", 0, 0); !errors.Is(err, ErrNoCommand) {
		t.Fatalf("no such record: %v", err)
	}
	tr, err := e.g.SessionPartFor(ctx, owner, "", seq, 0, "", 0, 10)
	if err != nil || tr.ID != r.Session || tr.CommandOutput == nil || tr.CommandOutput.Output != "line \nline" || tr.Stdout != "" {
		t.Fatalf("get_session's command: %+v %v", tr, err)
	}
}

// TestCommandOutputOfAShell: a shell's commands, as its recording shows them from where each starts to
// where the next does, cleaned of terminal codes; a SQL statement has none.
func TestCommandOutputOfAShell(t *testing.T) {
	t.Parallel()
	e := setup(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	r := store.SessionRecord{ID: "20261201-100000-abcdef-1", Agent: "alice", Principal: "user:alice", Via: "ssh", Machine: "box", Kind: "shell",
		Started: start, Ended: start.Add(time.Minute), Recording: "2026/12/01/20261201-100000-abcdef-1",
		RecordingState: store.EvidenceComplete, TranscriptState: store.EvidenceMetadataOnly}
	if err := e.st.PutSession(r); err != nil {
		t.Fatal(err)
	}
	var cast bytes.Buffer
	cast.WriteString(`{"version":3,"term":{"cols":80,"rows":24}}` + "\n")
	for _, ev := range []struct {
		at         float64
		code, data string
	}{
		{0.5, "o", "$ "}, {1, "i", "uptime\r"}, {1, "m", "uptime"}, {1.1, "o", "\x1b[32m 10:00 up 3 days\x1b[0m\r\n"}, {1.2, "o", "$ "},
		{2, "m", "df"}, {2.1, "o", "/dev/sda 90%\r\n$ "},
	} {
		line, _ := json.Marshal([]any{ev.at, ev.code, ev.data})
		cast.Write(line)
		cast.WriteByte('\n')
	}
	// asciicast v3 intervals: each from the one before
	var rel bytes.Buffer
	sc := bufio.NewScanner(&cast)
	prev, first := 0.0, true
	for sc.Scan() {
		if first {
			rel.Write(sc.Bytes())
			rel.WriteByte('\n')
			first = false
			continue
		}
		var ev []any
		_ = json.Unmarshal(sc.Bytes(), &ev)
		at := ev[0].(float64)
		line, _ := json.Marshal([]any{at - prev, ev[1], ev[2]})
		prev = at
		rel.Write(line)
		rel.WriteByte('\n')
	}
	path := filepath.Join(e.dir, filepath.FromSlash(r.Recording+".cast"))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, rel.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.st.RecordCommands([]store.CommandRecord{
		{Time: start.Add(time.Second), Session: r.ID, Offset: 1, Actor: "alice", Via: "ssh", Kind: "shell", Machine: "box", Command: "uptime"},
		{Time: start.Add(2 * time.Second), Session: r.ID, Offset: 2, Actor: "alice", Via: "ssh", Kind: "shell", Machine: "box", Command: "df"},
		{Time: start.Add(3 * time.Second), Session: r.ID, Offset: 3, Actor: "alice", Via: "ssh", Kind: store.KindSQL, Machine: "box", Command: "SELECT 1"},
	}); err != nil {
		t.Fatal(err)
	}
	recs, _, _ := e.st.CommandRecords(store.RecordFilter{Limit: 10})
	seq := map[string]uint64{}
	for _, c := range recs {
		seq[c.Command] = c.Seq
	}
	out, err := e.g.CommandOutputFor(ctx, owner, seq["uptime"], "", 0, 0)
	if err != nil || out.Source != SourceRecording || out.Stream != StreamOutput || out.Output != " 10:00 up 3 days\n$" {
		t.Fatalf("uptime: %+v %v", out, err)
	}
	out, err = e.g.CommandOutputFor(ctx, owner, seq["df"], "", 0, 5)
	if err != nil || out.Output != "/dev/" || out.NextOffset == nil || *out.NextOffset != 5 {
		t.Fatalf("df, a page: %+v %v", out, err)
	}
	out, _ = e.g.CommandOutputFor(ctx, owner, seq["df"], "", 5, 0)
	if out.Output != "sda 90%\n$" || out.NextOffset != nil {
		t.Fatalf("df, the rest: %+v", out)
	}
	if _, err := e.g.CommandOutputFor(ctx, owner, seq["df"], StreamStderr, 0, 0); !errors.Is(err, ErrBadInput) {
		t.Fatalf("a shell's stderr: %v", err)
	}
	out, err = e.g.CommandOutputFor(ctx, owner, seq["SELECT 1"], "", 0, 0)
	if err != nil || out.Source != SourceNone || !strings.Contains(out.Note, "no output") {
		t.Fatalf("SQL: %+v %v", out, err)
	}
}

// TestSFTPUploadsKeepWhatFilesBecame: a file uploaded over SFTP keeps its hashes before and after, and a
// diff, Beacon reading what was there over a second channel; a secret's keeps its hashes only.
func TestSFTPUploadsKeepWhatFilesBecame(t *testing.T) {
	t.Parallel()
	server := sftpServer()
	if server == "" {
		t.Skip("no sftp-server here")
	}
	needShell(t)
	e := setup(t)
	e.tg.mu.Lock()
	e.tg.sftp = server
	e.tg.mu.Unlock()
	dir := t.TempDir()
	path := filepath.ToSlash(filepath.Join(dir, "motd"))
	secret := filepath.ToSlash(filepath.Join(dir, "id_ed25519"))
	if err := os.WriteFile(path, []byte("hello\nworld\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("old key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	ch, reqs, err := cl.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqs)
	for name, value := range map[string]string{store.RunEnv: "A1/d2", store.ReasonEnv: "change the greeting"} {
		if _, err := ch.SendRequest("env", true, ssh.Marshal(struct{ Name, Value string }{name, value})); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := ch.SendRequest("subsystem", true, ssh.Marshal(struct{ Name string }{"sftp"})); err != nil || !ok {
		t.Fatalf("sftp: %v %v", ok, err)
	}
	c := &sftpClient{ch: ch, r: bufio.NewReader(ch)}
	if err := c.send(fxpInit, uint32(3)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.reply(); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{path: "hello\nthere\n", secret: "new key\n"} {
		h, err := c.handle(fxpOpen, file, file, uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.status(fxpWrite, file, h, uint64(0), []byte(content)); err != nil {
			t.Fatal(err)
		}
		if err := c.status(fxpClose, file, h); err != nil {
			t.Fatal(err)
		}
	}
	_ = ch.Close()
	_ = cl.Close()
	waitSessions(t, e.st, 1)
	var x store.TransferRecord
	deadline := time.Now().Add(testWait)
	for time.Now().Before(deadline) {
		if got, _, _ := e.st.TransferRecords(store.RecordFilter{Limit: 10}); len(got) >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	x = lastTransfer(t, e.st, path)
	if x.Protocol != "sftp" || x.SHA256Before != hexSHA("hello\nworld\n") || x.SHA256After != hexSHA("hello\nthere\n") || !x.Diff ||
		x.Run != "A1/d2" || x.Reason != "change the greeting" {
		t.Fatalf("the upload: %+v", x)
	}
	d, err := e.g.TransferDiffFor(context.Background(), owner, x.Seq)
	if err != nil || !strings.Contains(d.Diff, "-world\n+there\n") {
		t.Fatalf("its diff: %+v %v", d, err)
	}
	y := lastTransfer(t, e.st, secret)
	if y.Diff || y.DiffOmitted != store.DiffSecret || y.SHA256Before != hexSHA("old key\n") || y.SHA256After != hexSHA("new key\n") {
		t.Fatalf("the secret's upload: %+v", y)
	}
	if r, ok := e.st.Session(x.Session); !ok || r.Run != "A1/d2" || r.Diffs != 1 {
		t.Fatalf("the SFTP session: %+v", r)
	}
}

// TestSetEnvNamesTheRun: ssh -o SetEnv=BEACON_RUN=… -o SetEnv=BEACON_REASON=… puts the run and its
// reason on the session, its command's record and its audit entry; a malformed run is said so, and not
// recorded.
func TestSetEnvNamesTheRun(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	run := func(env map[string]string, cmd string) string {
		cl, err := e.client(t, "box", e.agentKey)
		if err != nil {
			t.Fatal(err)
		}
		defer cl.Close()
		s, err := cl.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range env {
			_ = s.Setenv(k, v)
		}
		var out, errb bytes.Buffer
		s.Stdout, s.Stderr = &out, &errb
		_ = s.Run(cmd)
		return out.String() + errb.String()
	}
	if got := run(map[string]string{store.RunEnv: "A7/d9", store.ReasonEnv: "restart\x1b[31m the worker\n", "LANG": "C"}, "echo $BEACON_RUN-$LANG"); strings.Contains(got, "A7") {
		t.Fatalf("the run reached the machine: %q", got)
	}
	recs := waitSessions(t, e.st, 1)
	if recs[0].Run != "A7/d9" || recs[0].Reason != "restart the worker" {
		t.Fatalf("the session: %+v", recs[0])
	}
	var cmds []store.CommandRecord
	for deadline := time.Now().Add(testWait); len(cmds) == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		cmds, _, _ = e.st.CommandRecords(store.RecordFilter{Run: "A7/d9", Limit: 10}) // written as the session ends
	}
	if len(cmds) != 1 || cmds[0].Reason != "restart the worker" {
		t.Fatalf("the command's record: %+v", cmds)
	}
	audit, _, _ := e.st.AuditQuery(store.AuditFilter{Action: "ssh_exec", Run: "A7/d9"})
	if len(audit) != 1 || audit[0].Reason != "restart the worker" {
		t.Fatalf("the audit entry: %+v", audit)
	}
	if got := run(map[string]string{store.RunEnv: "a/b/c"}, "true"); !strings.Contains(got, "BEACON_RUN is ALERT/DELIVERY") {
		t.Fatalf("a malformed run: %q", got)
	}
	for _, r := range waitSessions(t, e.st, 2) {
		if r.Command == "true" && r.Run != "" {
			t.Fatalf("a malformed run was recorded: %+v", r)
		}
	}
}
