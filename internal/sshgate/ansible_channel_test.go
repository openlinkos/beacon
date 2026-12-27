package sshgate

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// What Ansible's ssh connection asks of the channel (docs/guide/machines.md, Run Ansible through Beacon):
// one connection multiplexed (ControlMaster) carrying many sessions, one after another and at once;
// commands whose input is piped and closed (pipelining), or that run with a terminal (-tt); SFTP beside
// them to copy modules and files; and the run named on every session (SendEnv BEACON_RUN).

// execAsOpenSSH runs cmd on a session channel of cl as OpenSSH's client does with its input piped: it
// sends env and the command, writes stdin and ends it, reads the output to its end, and then closes the
// channel at once, as OpenSSH does when both directions have ended. It returns the output and the exit
// status, nil when none came before the channel closed.
func execAsOpenSSH(cl *ssh.Client, env map[string]string, pty bool, cmd, stdin string) (string, *int, error) {
	ch, reqs, err := cl.OpenChannel("session", nil)
	if err != nil {
		return "", nil, fmt.Errorf("a session on the connection: %w", err)
	}
	var exit atomic.Pointer[int]
	reqsDone := make(chan struct{})
	go func() {
		defer close(reqsDone)
		for r := range reqs {
			if r.Type == "exit-status" {
				var p struct{ Status uint32 }
				if ssh.Unmarshal(r.Payload, &p) == nil {
					n := int(p.Status)
					exit.Store(&n)
				}
			}
			if r.WantReply {
				_ = r.Reply(false, nil)
			}
		}
	}()
	for name, value := range env {
		_, _ = ch.SendRequest("env", false, ssh.Marshal(struct{ Name, Value string }{name, value}))
	}
	if pty {
		if ok, err := ch.SendRequest("pty-req", true, ssh.Marshal(struct {
			Term                 string
			Cols, Rows, Wpx, Hpx uint32
			Modes                string
		}{"xterm", 80, 24, 0, 0, ""})); err != nil || !ok {
			return "", nil, fmt.Errorf("pty-req: %v %w", ok, err)
		}
	}
	if ok, err := ch.SendRequest("exec", true, ssh.Marshal(struct{ Command string }{cmd})); err != nil || !ok {
		return "", nil, fmt.Errorf("exec %q: %v %w", cmd, ok, err)
	}
	go func() { _, _ = io.Copy(io.Discard, ch.Stderr()) }()
	if _, err := io.WriteString(ch, stdin); err != nil {
		return "", nil, fmt.Errorf("stdin: %w", err)
	}
	_ = ch.CloseWrite()
	var out bytes.Buffer
	_, _ = io.Copy(&out, ch)
	_ = ch.Close()
	<-reqsDone
	return out.String(), exit.Load(), nil
}

// TestExitStatusBeforeTheEnd: the machine's exit status reaches a client before the end of the output,
// even when the machine sends it a moment after, so that a client whose input has ended, and which closes
// the channel as soon as the output ends (OpenSSH's, multiplexed by Ansible), still has it.
func TestExitStatusBeforeTheEnd(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	e.tg.mu.Lock()
	e.tg.exitDelay = 150 * time.Millisecond
	e.tg.mu.Unlock()
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	out, exit, err := execAsOpenSSH(cl, nil, false, "cat; exit 3", "the module\n")
	if err != nil || out != "the module\n" || exit == nil || *exit != 3 {
		t.Fatalf("got %q, exit %v: %v", out, exit, err)
	}
	recs := waitSessions(t, e.st, 1)
	if len(recs) != 1 || recs[0].Exit == nil || *recs[0].Exit != 3 {
		t.Fatalf("the session: %+v", recs)
	}
}

// TestAnsibleLikeConnection: one connection carries what an Ansible play does on a machine: commands one
// after another and at once, with their input piped (pipelining) or a terminal (-tt), and SFTP putting a
// file; every one answers with its exit status, and each is a session of the run named, each command a
// record of it and the file a transfer.
func TestAnsibleLikeConnection(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	server := sftpServer()
	e.tg.mu.Lock()
	e.tg.sftp = server
	e.tg.mu.Unlock()
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	env := map[string]string{store.RunEnv: "ansible-site-42", store.ReasonEnv: "roll out the motd"}
	module := strings.Repeat("print('pong')\n", 8<<10) // larger than a channel's window, as a module is
	const pipelined = "/bin/sh -c 'cat > /dev/null && echo pong && sleep 0'"

	commands := 0
	for range 5 {
		out, exit, err := execAsOpenSSH(cl, env, false, pipelined, module)
		commands++
		if err != nil || out != "pong\n" || exit == nil || *exit != 0 {
			t.Fatalf("a pipelined command: %q, exit %v: %v", out, exit, err)
		}
	}
	var wg sync.WaitGroup
	var failed atomic.Int32
	for range 4 { // forks on the same master, or async tasks
		wg.Go(func() {
			if out, exit, err := execAsOpenSSH(cl, env, false, pipelined, module); err != nil || out != "pong\n" || exit == nil || *exit != 0 {
				failed.Add(1)
			}
		})
		commands++
	}
	wg.Wait()
	if n := failed.Load(); n > 0 {
		t.Fatalf("%d commands run at once on one connection failed", n)
	}
	if out, exit, err := execAsOpenSSH(cl, env, true, "/bin/sh -c 'echo ~ && sleep 0'", ""); err != nil || !strings.Contains(out, e.tg.home) || exit == nil || *exit != 0 {
		t.Fatalf("a command with a terminal: %q, exit %v: %v", out, exit, err)
	}
	commands++

	transfers := 0
	path := filepath.ToSlash(filepath.Join(e.tg.home, "AnsiballZ_copy.py"))
	if server != "" { // the module copied over SFTP, on the same connection
		ch, reqs, err := cl.OpenChannel("session", nil)
		if err != nil {
			t.Fatal(err)
		}
		go ssh.DiscardRequests(reqs)
		for name, value := range env {
			_, _ = ch.SendRequest("env", false, ssh.Marshal(struct{ Name, Value string }{name, value}))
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
		h, err := c.handle(fxpOpen, path, path, uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.status(fxpWrite, path, h, uint64(0), []byte("print('copied')\n")); err != nil {
			t.Fatal(err)
		}
		if err := c.status(fxpClose, path, h); err != nil {
			t.Fatal(err)
		}
		_ = ch.Close()
		transfers++
		if out, exit, err := execAsOpenSSH(cl, env, false, "cat '"+path+"'", ""); err != nil || out != "print('copied')\n" || exit == nil || *exit != 0 {
			t.Fatalf("the file copied: %q, exit %v: %v", out, exit, err)
		}
		commands++
	}
	_ = cl.Close()

	recs := waitSessions(t, e.st, commands+transfers)
	if len(recs) != commands+transfers {
		t.Fatalf("%d sessions for %d commands and %d transfers", len(recs), commands, transfers)
	}
	for _, r := range recs {
		if r.Run != "ansible-site-42" || r.Reason != "roll out the motd" || r.Exit == nil || *r.Exit != 0 {
			t.Errorf("a session: %s %s run %q reason %q exit %v", r.Kind, r.Command, r.Run, r.Reason, r.Exit)
		}
	}
	var cmds []store.CommandRecord
	for deadline := time.Now().Add(testWait); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cmds, _, _ = e.st.CommandRecords(store.RecordFilter{Run: "ansible-site-42", Limit: 100}); len(cmds) >= commands {
			break
		}
	}
	if len(cmds) != commands {
		t.Fatalf("command records of the run: %d, want %d", len(cmds), commands)
	}
	if transfers > 0 {
		if x := lastTransfer(t, e.st, path); x.Operation != store.TransferUpload || x.Run != "ansible-site-42" || x.Protocol != "sftp" {
			t.Fatalf("the file's transfer: %+v", x)
		}
	}
}
