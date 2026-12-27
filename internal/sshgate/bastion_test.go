package sshgate

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// ruled gives the token claude-code no machine access of its own and one rule instead.
func (e *env) ruled(t *testing.T, r store.AccessRule) {
	t.Helper()
	if _, err := e.st.UpdateToken("claude-code", func(tk *store.Token) error { tk.MachineAccess = store.NamedAccess(); return nil }); err != nil {
		t.Fatal(err)
	}
	r.Subjects = []store.Subject{{Kind: store.SubjectToken, Name: "claude-code"}}
	if r.Name == "" {
		r.Name = "test"
	}
	if _, _, err := e.st.SaveAccessRule(r, 0, "test", "test", nil); err != nil {
		t.Fatal(err)
	}
}

// accounts gives box the accounts beacon (the default) and deploy.
func (e *env) accounts(t *testing.T) {
	t.Helper()
	accounts := []store.MachineAccount{{Name: "beacon"}, {Name: "deploy", Note: "deploys the site"}}
	if _, _, err := e.st.PatchMachineMetadata("box", store.MachineMetadataUpdate{Accounts: &accounts}, 0, "test", "test", nil); err != nil {
		t.Fatal(err)
	}
}

// TestAccountsAndUse: the SSH user ACCOUNT@MACHINE signs in as that account, and the access rules
// decide which accounts: here deploy, as which the rule lets the token use the machine in every way
// Beacon offers (commands, a shell, files, a forwarded port), and no other account.
func TestAccountsAndUse(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	e.accounts(t)
	e.ruled(t, store.AccessRule{Machines: store.MachineSelector{Names: []string{"box"}}, Accounts: []string{"deploy"}})

	out, _, code := e.run(t, "deploy@box", "echo hi")
	if code != 0 || out != "hi\n" {
		t.Fatalf("deploy@box: %q %d", out, code)
	}
	e.tg.mu.Lock()
	cert := e.tg.keyIDs[len(e.tg.keyIDs)-1]
	e.tg.mu.Unlock()
	if !strings.Contains(cert, "claude-code") {
		t.Errorf("the certificate: %s", cert)
	}
	if out, _, code := e.run(t, "box", "id -un 2>/dev/null; echo ok"); code != 0 || !strings.HasSuffix(out, "ok\n") {
		t.Errorf("the default account the rules allow: %q %d", out, code)
	}
	if rec := waitSessions(t, e.st, 2); rec[0].Account != "deploy" {
		t.Errorf("the session's account: %+v", rec[0])
	}
	if _, stderr, code := e.run(t, "beacon@box", "true"); code != 1 || !strings.Contains(stderr, ErrDenied.Error()) {
		t.Errorf("an account the rules do not give: %q %d", stderr, code)
	}

	// a shell, as deploy
	cl, err := e.client(t, "deploy@box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	s, _ := cl.NewSession()
	var stdout, stderr syncBuffer
	s.Stdout, s.Stderr = &stdout, &stderr
	in, _ := s.StdinPipe()
	_ = s.RequestPty("xterm", 24, 80, ssh.TerminalModes{})
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	_, _ = in.Write([]byte("echo sh''ell-$((40+2)); exit\n"))
	_ = s.Wait()
	if !strings.Contains(stdout.String(), "shell-42") {
		t.Errorf("a shell: %q %q", stdout.String(), stderr.String())
	}
	// and reading files with the tools, as the account the rule names
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	if _, err := e.g.ReadFile(context.Background(), who, "box", "/etc/hosts", 0, 0); err != nil {
		t.Errorf("read_file: %v", err)
	}
}

// TestCommandRecords: every command run through ssh and run_command has a record, with its exit status
// and its session, whatever it is: Beacon records commands rather than blocking or flagging them.
func TestCommandRecords(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	if _, stderr, code := e.run(t, "box", "echo rm -rf /nothing-here >/dev/null"); code != 0 {
		t.Errorf("ssh: %q %d", stderr, code)
	}
	r, err := e.g.Run(ctx, who, "box", RunInput{Command: "systemctl restart x 2>/dev/null; exit 3"})
	if err != nil || r.ExitCode == nil || *r.ExitCode != 3 {
		t.Fatalf("a command: %+v %v", r, err)
	}
	var recs []store.CommandRecord
	waitFor(t, "two command records", func() bool {
		recs, _, _ = e.st.CommandRecords(store.RecordFilter{})
		return len(recs) == 2
	})
	byCommand := map[string]store.CommandRecord{}
	for _, c := range recs {
		byCommand[c.Command] = c
		if c.Risk != "" || c.Rule != "" {
			t.Errorf("a record with a risk or a rule: %+v", c)
		}
	}
	if c := byCommand["systemctl restart x 2>/dev/null; exit 3"]; c.Exit == nil || *c.Exit != 3 || c.Session != r.Session || c.Kind != "exec" {
		t.Errorf("run_command's record: %+v", c)
	}
	if c := byCommand["echo rm -rf /nothing-here >/dev/null"]; c.Exit == nil || *c.Exit != 0 || c.Via != "ssh" {
		t.Errorf("ssh's record: %+v", c)
	}
	if got, _, _ := e.st.CommandRecords(store.RecordFilter{Search: "systemctl"}); len(got) != 1 {
		t.Errorf("search: %+v", got)
	}
}

// TestCommandSessionsHaveRecords: every ended session of one command (kind exec) has its command on
// record, however it ended: with a terminal, failed, timed out, ended by a person, of a job, refused by
// the machine, or closed before the command was sent. One that did not run says so, without an exit
// status. A copy with scp is a file transfer instead, refused or not.
func TestCommandSessionsHaveRecords(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}

	ask := func(cmd string, pty bool) error { // as a client's ssh does
		t.Helper()
		cl, err := e.client(t, "box", e.agentKey)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = cl.Close() }() // the test machine keeps the channel open after refusing: end it with the connection
		s, err := cl.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		if pty {
			if err := s.RequestPty("xterm", 24, 80, ssh.TerminalModes{}); err != nil {
				t.Fatal(err)
			}
		}
		return s.Run(cmd)
	}
	if err := ask("echo with a terminal", true); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"reboot", "scp -t /tmp/x"} {
		e.tg.mu.Lock()
		e.tg.refuse = cmd
		e.tg.mu.Unlock()
		if err := ask(cmd, false); err == nil {
			t.Errorf("the machine refused %q, and the client was not told", cmd)
		}
	}
	if r, err := e.g.Run(ctx, who, "box", RunInput{Command: "exit 3"}); err != nil || *r.ExitCode != 3 {
		t.Fatalf("a command that fails: %+v %v", r, err)
	}
	if r, err := e.g.Run(ctx, who, "box", RunInput{Command: "sleep 4", Timeout: 1}); err != nil || !r.TimedOut {
		t.Fatalf("a command that takes too long: %+v %v", r, err)
	}
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.g.runCommand(ctx, who, "box", RunInput{Command: "sleep 5"}, run{started: func(id string) {
		go func() {
			for e.g.Terminate(ctx, alice, id, "enough") != nil {
				time.Sleep(10 * time.Millisecond)
			}
		}()
	}}); !errors.Is(err, ErrTerminated) && !errors.Is(err, ErrForbidden) { // before the command was sent, or while it ran
		t.Errorf("a command ended by a person: %v", err)
	}
	for job, cmd := range map[string]string{"": "echo never", "job-1": "echo never, in a job"} {
		stopped, stop := context.WithCancel(ctx)
		if _, _, err := e.g.runCommand(stopped, who, "box", RunInput{Command: cmd}, run{job: job, started: func(string) { stop() }}); !errors.Is(err, context.Canceled) {
			t.Errorf("a command stopped before it was sent: %v", err)
		}
	}
	p, _ := e.g.principal(who)
	j, err := e.g.StartJob(ctx, who, JobInput{Command: "echo a job", Machines: []string{"box"}})
	if err != nil {
		t.Fatal(err)
	}
	if j, err = e.g.WaitJob(ctx, p, j.ID, testWait); err != nil || j.State != store.JobDone {
		t.Fatalf("the job: %+v %v", j, err)
	}

	kinds := map[string]string{"echo with a terminal": "exec", "reboot": "exec", "exit 3": "exec", "sleep 4": "exec", "sleep 5": "exec",
		"echo never": "exec", "echo never, in a job": "job", "echo a job": "job"}
	sessions := waitSessions(t, e.st, len(kinds)+1)
	if len(sessions) != len(kinds)+1 {
		t.Fatalf("%d sessions, want %d: %+v", len(sessions), len(kinds)+1, sessions)
	}
	var recs []store.CommandRecord
	waitFor(t, "a record of every command", func() bool {
		recs, _, _ = e.st.CommandRecords(store.RecordFilter{})
		return len(recs) >= len(kinds)
	})
	bySession := map[string]store.CommandRecord{}
	for _, c := range recs {
		if _, twice := bySession[c.Session]; twice {
			t.Errorf("two records of one command: %+v", c)
		}
		bySession[c.Session] = c
	}
	for _, s := range sessions {
		c, ok := bySession[s.ID]
		if s.Command == "scp -t /tmp/x" {
			if ok {
				t.Errorf("a copy is on record as a command: %+v", c)
			}
			continue
		}
		if s.Kind != "exec" || !ok || c.Command != s.Command || c.Kind != kinds[s.Command] || c.Machine != "box" || c.Actor != "claude-code" {
			t.Errorf("session %+v: its record %+v (%t)", s, c, ok)
		}
		switch s.Command {
		case "reboot", "echo never", "echo never, in a job":
			if c.Exit != nil || !strings.HasPrefix(c.Error, "not run: ") {
				t.Errorf("a command that did not run: %+v", c)
			}
		case "sleep 5": // ended before it was sent, or while it ran
			if c.Exit != nil {
				t.Errorf("a command ended by a person: %+v", c)
			}
		default:
			if c.Error != "" {
				t.Errorf("a command that ran: %+v", c)
			}
		}
	}
	var moves []store.TransferRecord
	waitFor(t, "the copy", func() bool {
		moves, _, _ = e.st.TransferRecords(store.RecordFilter{})
		return len(moves) == 1
	})
	if m := moves[0]; m.Result != store.TransferFailed || m.Path != "/tmp/x" || m.Error != errNotTaken.Error() {
		t.Errorf("a copy the machine refused: %+v", m)
	}
}

// TestLineRecords: without the shell integration, each line entered in a terminal is a command record of
// what the screen showed, its edits applied and one from the history written out; a line that was not
// shown is none.
func TestLineRecords(t *testing.T) {
	t.Parallel()
	e := setup(t)
	m, _ := e.st.Machine("box")
	s := e.g.newSession(Actor{Name: "claude-code", Key: "token:claude-code"}, m, "20261130-120000-abcdef-1")
	s.pty = true
	if err := s.start("shell", ""); err != nil {
		t.Fatal(err)
	}
	s.output([]byte("$ "), false)
	for _, x := range [][2]string{
		{"ls -l\r", "ls -l\r\ntotal 0\r\n$ "}, {"rebx\x7foot now\r", "rebx\b \boot now\r\n$ "}, {"\x1b[A\r", "reboot now\r\n$ "},
		{"sudo -v\r", "sudo -v\r\nPassword: "}, {"hunter2\r", "\r\n$ "}, {"\r", "\r\n$ "},
	} {
		if !s.input([]byte(x[0])) {
			t.Fatal("input refused")
		}
		s.output([]byte(x[1]), false)
	}
	tr := s.finish(nil, true)
	recs, total, err := e.st.CommandRecords(store.RecordFilter{})
	if err != nil || total != 4 {
		t.Fatalf("command records: %d %v %+v", total, err, recs)
	}
	var got, listed []string
	for _, r := range recs {
		got = append(got, r.Command)
		if r.Kind != "shell" || r.Actor != "claude-code" || r.Exit != nil {
			t.Errorf("a line's record: %+v", r)
		}
	}
	for _, c := range tr.Commands {
		listed = append(listed, c.Command)
	}
	slices.Reverse(got) // they are listed newest first
	if want := []string{"ls -l", "reboot now", "reboot now", "sudo -v"}; !slices.Equal(got, want) || !slices.Equal(listed, want) || tr.Commands[0].Output != "total 0" {
		t.Errorf("the lines recorded: %q, in the transcript %+v", got, tr.Commands)
	}
}

func TestClassifyTransfer(t *testing.T) {
	t.Parallel()
	for cmd, want := range map[string]transferCommand{
		"scp -t /tmp/x":        {op: store.TransferUpload, path: "/tmp/x", protocol: "scp"},
		"scp -r -d -t -- /srv": {op: store.TransferUpload, path: "/srv", protocol: "scp"},
		"scp -f /etc/hosts":    {op: store.TransferDownload, path: "/etc/hosts", protocol: "scp"},
		"rsync --server -vlogDtpre.iLsfxC . /srv/site":          {op: store.TransferUpload, path: "/srv/site", protocol: "rsync"},
		"rsync --server --sender -vlogDtpre.iLsfxC . /srv/site": {op: store.TransferDownload, path: "/srv/site", protocol: "rsync"},
		"scp -t /tmp/x; rm -rf /":                               {},
		"ls -l":                                                 {},
	} {
		if got := classifyTransfer(cmd); got != want {
			t.Errorf("%q: %+v, want %+v", cmd, got, want)
		}
	}
}

// packet makes an SFTP packet.
func packet(typ byte, id uint32, parts ...any) []byte {
	b := []byte{0, 0, 0, 0, typ}
	if typ != fxpInit && typ != fxpVersion {
		b = binary.BigEndian.AppendUint32(b, id)
	}
	for _, p := range parts {
		switch v := p.(type) {
		case string:
			b = binary.BigEndian.AppendUint32(b, uint32(len(v)))
			b = append(b, v...)
		case uint32:
			b = binary.BigEndian.AppendUint32(b, v)
		case uint64:
			b = binary.BigEndian.AppendUint64(b, v)
		}
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)-4))
	return b
}

// TestSFTPFilter: SFTP operations are checked one by one, so that one after access ended is answered
// with permission denied, and the files moved, and refused, are on record with their sizes.
func TestSFTPFilter(t *testing.T) {
	t.Parallel()
	e := setup(t)
	e.ruled(t, store.AccessRule{Name: "box", Machines: store.MachineSelector{Names: []string{"box"}}})
	who := Actor{Name: "claude-code", Via: "ssh", Key: "token:claude-code"}
	m, err := e.g.admit(who, "box", "")
	if err != nil {
		t.Fatal(err)
	}
	s := e.g.newSession(who, m, "20261130-120000-abcdef-1")
	if err := s.start("sftp", "sftp"); err != nil {
		t.Fatal(err)
	}
	var toClient bytes.Buffer
	var mu sync.Mutex
	client := writerFunc(func(p []byte) error { mu.Lock(); defer mu.Unlock(); toClient.Write(p); return nil })
	f := newSFTPFilter(e.g, who, m, s, client, nil)

	// the client asks: open for reading, then, with the handle the server gives, a read and a close; then,
	// once its rule is gone, open for writing and remove (refused)
	var fromClient, later bytes.Buffer
	for _, p := range [][]byte{
		packet(fxpRead, 2, "h1", uint64(0), uint32(32768)),
		packet(fxpClose, 3, "h1"),
	} {
		fromClient.Write(p)
	}
	for _, p := range [][]byte{
		packet(fxpOpen, 4, "/tmp/new", uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0)),
		packet(fxpRemove, 5, "/tmp/old"),
	} {
		later.Write(p)
	}
	var toServer bytes.Buffer
	f.fromClient(bytes.NewReader(append(packet(fxpInit, 0, uint32(3)), packet(fxpOpen, 1, "/etc/hosts", uint32(fxfRead), uint32(0))...)), &toServer)
	f.fromServer(bytes.NewReader(append(packet(fxpVersion, 0, uint32(3)), packet(fxpHandle, 1, "h1")...)))
	f.fromClient(&fromClient, &toServer)
	for _, r := range e.st.AccessRules() {
		if r.Name == "box" {
			if _, err := e.st.DeleteAccessRule(r.ID, "test", "test", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	f.fromClient(&later, &toServer)
	sent := toServer.Bytes()
	var types []byte
	for len(sent) >= 5 {
		n := binary.BigEndian.Uint32(sent)
		types = append(types, sent[4])
		sent = sent[4+n:]
	}
	if string(types) != string([]byte{fxpInit, fxpOpen, fxpRead, fxpClose}) {
		t.Errorf("passed to the server: %v", types)
	}
	if bytes.Count(toClient.Bytes(), []byte("beacon: you may not reach")) != 2 {
		t.Errorf("refusals: %q", toClient.Bytes())
	}
	// the server answers
	var fromServer bytes.Buffer
	for _, p := range [][]byte{
		packet(fxpData, 2, "127.0.0.1 localhost\n"),
		packet(fxpStatus, 3, uint32(fxOK), "", ""),
	} {
		fromServer.Write(p)
	}
	f.fromServer(io.MultiReader(&fromServer))
	f.finish()
	got, total, err := e.st.TransferRecords(store.RecordFilter{})
	if err != nil || total != 3 {
		t.Fatalf("transfers: %d %v %+v", total, err, got)
	}
	byPath := map[string]store.TransferRecord{}
	for _, r := range got {
		byPath[r.Path] = r
	}
	if r := byPath["/etc/hosts"]; r.Operation != "download" || r.Size != 20 || r.Result != store.TransferOK || r.Protocol != "sftp" || r.Machine != "box" {
		t.Errorf("the download: %+v", r)
	}
	if r := byPath["/tmp/new"]; r.Operation != "upload" || r.Result != store.TransferDenied {
		t.Errorf("the refused upload: %+v", r)
	}
	if r := byPath["/tmp/old"]; r.Operation != "remove" || r.Result != store.TransferDenied {
		t.Errorf("the refused removal: %+v", r)
	}
	s.finish(nil, true)
}

// TestTerminateAndWatch: a person sees a session live, its output as it comes, and ends it with a reason;
// the tool call says who ended it.
func TestTerminateAndWatch(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	alice, _ := e.st.AccountPrincipal("alice")
	person := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}

	type result struct {
		r   RunResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		r, err := e.g.Run(ctx, who, "box", RunInput{Command: "echo started; sleep 20"})
		done <- result{r, err}
	}()
	var live []SessionView
	deadline := time.Now().Add(testWait)
	for len(live) == 0 && time.Now().Before(deadline) {
		live, _ = e.g.SessionsFor(alice, SessionFilter{State: "live"})
		time.Sleep(20 * time.Millisecond)
	}
	if len(live) != 1 || live[0].Machine != "box" {
		t.Fatalf("live sessions: %+v", live)
	}
	id := live[0].ID
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	h, events, err := e.g.Watch(wctx, alice, id)
	if err != nil || h.Session.ID != id {
		t.Fatalf("watch: %+v %v", h, err)
	}
	var seen strings.Builder
	for !strings.Contains(seen.String(), "started") {
		select {
		case ev := <-events:
			seen.WriteString(ev.Data)
		case <-time.After(testWait):
			t.Fatalf("the watcher saw %q", seen.String())
		}
	}
	if err := e.g.Terminate(ctx, who, id, ""); !errors.Is(err, ErrBadInput) {
		t.Errorf("no reason: %v", err)
	}
	if err := e.g.Terminate(ctx, person, id, "runaway job"); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		if !errors.Is(res.err, ErrTerminated) || !strings.Contains(res.err.Error(), "runaway job") {
			t.Errorf("the tool call: %v", res.err)
		}
	case <-time.After(testWait):
		t.Fatal("the session did not end")
	}
	for ev := range events { // the watcher hears the end
		if ev.Type == "end" {
			break
		}
	}
	r, _ := e.st.Session(id)
	if r.Stopped != store.StoppedTerminated || r.StoppedBy != "alice" || r.StopReason != "runaway job" {
		t.Errorf("the record: %+v", r)
	}
	if !strings.Contains(e.bot.all(), "alice ended claude-code's session on box: runaway job") {
		t.Errorf("the chat: %q", e.bot.all())
	}
}

// TestJobs: a job runs on several machines, each a session; a background job is stopped.
func TestJobs(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	m, _ := e.st.Machine("box")
	m.Name = "box2"
	if err := e.st.PutMachine(m); err != nil {
		t.Fatal(err)
	}
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	p, _ := e.g.principal(who)
	j, err := e.g.StartJob(ctx, who, JobInput{Command: "echo hello; exit 2", Machines: []string{"box", "box2", "nowhere"}})
	if err != nil || len(j.Results) != 3 {
		t.Fatalf("start: %+v %v", j, err)
	}
	j, err = e.g.WaitJob(ctx, p, j.ID, testWait)
	if err != nil || j.State != store.JobDone {
		t.Fatalf("wait: %+v %v", j, err)
	}
	for _, r := range j.Results {
		switch r.Machine {
		case "nowhere":
			if r.State != "refused" || r.Code != "machine.not_found" {
				t.Errorf("a machine that does not exist: %+v", r)
			}
		default:
			if r.State != "failed" || r.Exit == nil || *r.Exit != 2 || r.Output != "hello\n" || r.Session == "" {
				t.Errorf("%s: %+v", r.Machine, r)
			}
		}
	}
	bg, err := e.g.StartJob(ctx, who, JobInput{Command: "echo begun; sleep 20", Machines: []string{"box"}, Background: true})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(testWait)
	for {
		got, _ := e.g.Job(p, bg.ID)
		if strings.Contains(got.Results[0].Output, "begun") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("output so far: %+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	stopped, err := e.g.StopJob(ctx, who, bg.ID)
	if err != nil || stopped.State != store.JobStopped || stopped.Results[0].State != store.JobStopped {
		t.Errorf("stop: %+v %v", stopped, err)
	}
	if list, _ := e.g.Jobs(p, JobFilter{}); len(list) != 2 || list[0].Results[0].Output != "" {
		t.Errorf("the list: %+v", list)
	}
}

// TestMenuResizedAfterItsInput: a terminal that changes its size as its input ends closes the menu, and
// nothing more.
func TestMenuResizedAfterItsInput(t *testing.T) {
	t.Parallel()
	e := setup(t)
	for range 30 {
		cl, err := e.client(t, "claude-code", e.agentKey)
		if err != nil {
			t.Fatal(err)
		}
		ch, reqs, err := cl.OpenChannel("session", nil)
		if err != nil {
			t.Fatal(err)
		}
		go ssh.DiscardRequests(reqs)
		if ok, err := ch.SendRequest("shell", true, nil); err != nil || !ok {
			t.Fatal(ok, err)
		}
		size := ssh.Marshal(struct{ Cols, Rows, W, H uint32 }{90, 30, 0, 0})
		for range 20 {
			_, _ = ch.SendRequest("window-change", false, size)
		}
		_ = ch.CloseWrite()
		for range 20 {
			_, _ = ch.SendRequest("window-change", false, size)
		}
		_, _ = io.Copy(io.Discard, ch) // until Beacon closes it
		_ = cl.Close()
	}
}

// TestMenuList: signing in with one's own name opens the menu; without a terminal it lists the machines.
func TestMenuList(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	e.accounts(t)
	out, _, code := e.run(t, "claude-code", "list")
	if code != 0 || !strings.Contains(out, "box") || !strings.Contains(out, "beacon,deploy") {
		t.Errorf("the list: %q %d", out, code)
	}
	items := e.g.menuItems(Actor{Name: "claude-code", Key: "token:claude-code"})
	if len(items) != 1 || !items[0].matches("deploy") || items[0].matches("nothing-like-it") {
		t.Errorf("menu items: %+v", items)
	}
	if k := keys([]byte("\x1b[Aa\r\x1b[B\x7f\x04")); len(k) != 6 || k[0].name != "up" || k[1].r != 'a' || k[2].name != "enter" || k[5].name != "quit" {
		t.Errorf("keys: %+v", k)
	}
}

// TestSSHSignIns: the sign-in log has every attempt on the SSH channel: a known key's, to a machine or
// the menu, accepted or refused for the machine, and a key nobody holds, refused.
func TestSSHSignIns(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	if _, _, code := e.run(t, "box", "true"); code != 0 {
		t.Fatal("run")
	}
	if _, _, code := e.run(t, "claude-code", "list"); code != 0 {
		t.Fatal("the menu")
	}
	if _, stderr, code := e.run(t, "nope", "true"); code != 1 || !strings.Contains(stderr, "nope") {
		t.Fatalf("no such machine: %q %d", stderr, code)
	}
	if cl, err := e.client(t, "box", testutil.Signer(t)); err == nil {
		cl.Close()
		t.Fatal("a key nobody holds signed in")
	}
	var got []store.SignIn
	for deadline := time.Now().Add(testWait); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if got, _, _ = e.st.SignIns(store.SignInFilter{Kind: store.SignInSSH}); len(got) >= 4 {
			break
		}
	}
	if len(got) != 4 {
		t.Fatalf("sign-ins: %+v", got)
	}
	want := []struct{ user, result, detail string }{ // newest first
		{"box", store.SignInRefused, "no key Beacon knows"},
		{"claude-code", store.SignInRefused, "nope: no such machine"},
		{"claude-code", store.SignInSuccess, "menu"},
		{"claude-code", store.SignInSuccess, "box"},
	}
	for i, w := range want {
		s := got[i]
		if s.Username != w.user || s.Result != w.result || s.Detail != w.detail || s.Method != "public_key" || s.Address != "127.0.0.1" {
			t.Errorf("sign-in %d: %+v, want %+v", i, s, w)
		}
	}
}
