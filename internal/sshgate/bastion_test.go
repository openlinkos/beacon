package sshgate

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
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

// TestAccountsAndActions: the SSH user ACCOUNT@MACHINE signs in as that account, and the access rules
// decide which accounts and which actions: here deploy may run commands and nothing else.
func TestAccountsAndActions(t *testing.T) {
	needShell(t)
	e := setup(t)
	e.accounts(t)
	e.ruled(t, store.AccessRule{Machines: store.MachineSelector{Names: []string{"box"}}, Accounts: []string{"deploy"}, Actions: []string{store.ActionExec}})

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

	// a shell is not among the actions
	cl, err := e.client(t, "deploy@box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	s, _ := cl.NewSession()
	var stderr syncBuffer
	s.Stderr = &stderr
	_ = s.RequestPty("xterm", 24, 80, ssh.TerminalModes{})
	_ = s.Shell()
	_ = s.Wait()
	if !strings.Contains(stderr.String(), "shell on box as deploy") {
		t.Errorf("a shell: %q", stderr.String())
	}
	// nor is a forwarded port
	if _, err := cl.Dial("tcp", "127.0.0.1:22"); err == nil || !strings.Contains(err.Error(), ErrDenied.Error()) {
		t.Errorf("a forwarded port: %v", err)
	}
	// nor reading files with the tools
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	if _, err := e.g.ReadFile(context.Background(), who, "box", "/etc/hosts", 0, 0); !errors.Is(err, ErrDenied) {
		t.Errorf("read_file: %v", err)
	}
	// scp to the machine is an upload, not a command
	if _, stderr, code := e.run(t, "deploy@box", "scp -t /tmp/x"); code != 1 || !strings.Contains(stderr, "upload") {
		t.Errorf("scp -t: %q %d", stderr, code)
	}
}

// TestCommandRules: a block rule refuses a command, with its message, through ssh and run_command; an
// alert rule lets it run, marked high risk, and the chat hears of it; every command is on record.
func TestCommandRules(t *testing.T) {
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	if _, err := e.st.SaveCommandRule(store.CommandRule{Name: "no wiping", Pattern: `rm\s+-rf\s+/`, Action: store.CommandBlock, Priority: 1,
		Message: "wiping is done by hand"}, 0, "test", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.SaveCommandRule(store.CommandRule{Name: "restarts", Pattern: `^systemctl restart`, Action: store.CommandAlert, Priority: 2}, 0, "test", "test"); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := e.run(t, "box", "rm -rf /"); code != 1 || !strings.Contains(stderr, "wiping is done by hand") {
		t.Errorf("ssh: %q %d", stderr, code)
	}
	if _, err := e.g.Run(ctx, who, "box", RunInput{Command: "rm  -rf /var"}); !errors.Is(err, ErrBlocked) || !strings.Contains(err.Error(), `"no wiping"`) {
		t.Errorf("run_command: %v", err)
	}
	r, err := e.g.Run(ctx, who, "box", RunInput{Command: "systemctl restart x 2>/dev/null; exit 3"})
	if err != nil || r.ExitCode == nil || *r.ExitCode != 3 {
		t.Fatalf("an alerted command: %+v %v", r, err)
	}
	if !strings.Contains(e.bot.all(), "High-risk command (rule restarts)") || !strings.Contains(e.bot.all(), "refused claude-code's command") {
		t.Errorf("the chat: %q", e.bot.all())
	}
	recs, total, err := e.st.CommandRecords(store.RecordFilter{})
	if err != nil || total != 3 {
		t.Fatalf("command records: %d %v %+v", total, err, recs)
	}
	if recs[0].Risk != store.RiskHigh || recs[0].Exit == nil || *recs[0].Exit != 3 || recs[0].Rule != "restarts" || recs[0].Session != r.Session {
		t.Errorf("the alerted record: %+v", recs[0])
	}
	if recs[1].Risk != store.RiskBlocked || recs[2].Risk != store.RiskBlocked {
		t.Errorf("the blocked records: %+v", recs[1:])
	}
	if got, _, _ := e.st.CommandRecords(store.RecordFilter{Search: "systemctl"}); len(got) != 1 {
		t.Errorf("search: %+v", got)
	}
	if s, _ := e.st.Session(r.Session); s.Risk != store.RiskHigh {
		t.Errorf("the session's risk: %+v", s)
	}
}

// TestLineScreen: a blocked line typed into a terminal is not entered: Enter is withheld and the line
// erased, and the terminal says why.
func TestLineScreen(t *testing.T) {
	e := setup(t)
	if _, err := e.st.SaveCommandRule(store.CommandRule{Name: "no reboot", Pattern: `^reboot`, Action: store.CommandBlock}, 0, "test", "test"); err != nil {
		t.Fatal(err)
	}
	m, _ := e.st.Machine("box")
	var said []string
	s := e.g.newSession(Actor{Name: "claude-code", Key: "token:claude-code"}, m, "20261130-120000-abcdef-1")
	s.notify = func(msg string) { said = append(said, msg) }
	l := &lineScreen{g: e.g, who: s.who, m: m, s: s}
	if got := l.screen([]byte("ls -l\r")); string(got) != "ls -l\r" {
		t.Errorf("an allowed line: %q", got)
	}
	if got := l.screen([]byte("rebx\x7foot now\r")); string(got) != "rebx\x7foot now\x05\x15" {
		t.Errorf("a blocked line: %q", got)
	}
	if len(said) != 1 || !strings.Contains(said[0], "no reboot") {
		t.Errorf("the terminal was told: %q", said)
	}
}

func TestClassifyTransfer(t *testing.T) {
	for cmd, want := range map[string]transferCommand{
		"scp -t /tmp/x":        {op: store.ActionUpload, path: "/tmp/x", protocol: "scp"},
		"scp -r -d -t -- /srv": {op: store.ActionUpload, path: "/srv", protocol: "scp"},
		"scp -f /etc/hosts":    {op: store.ActionDownload, path: "/etc/hosts", protocol: "scp"},
		"rsync --server -vlogDtpre.iLsfxC . /srv/site":          {op: store.ActionUpload, path: "/srv/site", protocol: "rsync"},
		"rsync --server --sender -vlogDtpre.iLsfxC . /srv/site": {op: store.ActionDownload, path: "/srv/site", protocol: "rsync"},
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

// TestSFTPFilter: SFTP operations are checked one by one, a refused one answered with permission
// denied, and the files moved are on record with their sizes.
func TestSFTPFilter(t *testing.T) {
	e := setup(t)
	e.ruled(t, store.AccessRule{Machines: store.MachineSelector{Names: []string{"box"}}, Actions: []string{store.ActionDownload}})
	who := Actor{Name: "claude-code", Via: "ssh", Key: "token:claude-code"}
	m, err := e.g.admit(who, "box", "", store.ActionDownload)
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
	f := newSFTPFilter(e.g, who, m, s, client)

	// the client asks: open for reading (allowed), then a read, a close; open for writing and remove (refused)
	var fromClient bytes.Buffer
	for _, p := range [][]byte{
		packet(fxpInit, 0, uint32(3)),
		packet(fxpOpen, 1, "/etc/hosts", uint32(fxfRead), uint32(0)),
		packet(fxpRead, 2, "h1", uint64(0), uint32(32768)),
		packet(fxpClose, 3, "h1"),
		packet(fxpOpen, 4, "/tmp/new", uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0)),
		packet(fxpRemove, 5, "/tmp/old"),
	} {
		fromClient.Write(p)
	}
	var toServer bytes.Buffer
	f.fromClient(&fromClient, &toServer)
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
	if !bytes.Contains(toClient.Bytes(), []byte("upload on box")) {
		t.Errorf("refusals: %q", toClient.Bytes())
	}
	// the server answers
	var fromServer bytes.Buffer
	for _, p := range [][]byte{
		packet(fxpVersion, 0, uint32(3)),
		packet(fxpHandle, 1, "h1"),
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
	var live []store.SessionRecord
	deadline := time.Now().Add(testWait)
	for len(live) == 0 && time.Now().Before(deadline) {
		live = e.g.liveSessions(alice)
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

// TestMenuList: signing in with one's own name opens the menu; without a terminal it lists the machines.
func TestMenuList(t *testing.T) {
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
	if cl, err := e.client(t, "box", signer(t)); err == nil {
		cl.Close()
		t.Fatal("a key nobody holds signed in")
	}
	var got []store.SignIn
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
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
