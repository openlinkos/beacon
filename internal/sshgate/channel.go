package sshgate

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// The channels of an agent's or a person's own SSH connection: sessions (a shell, a command, SFTP)
// and forwarded ports. Each is checked against the access rules as it starts, and SFTP at each
// operation (sftp.go): the machine is theirs to use as the account, or it is not. A shell's lines are
// recorded as far as they can be told (screen.go), and scp's and rsync's copies as file transfers.

// authorize checks the request that starts a session's operation, and returns what it copies when it is
// scp or rsync.
func (c *conn) authorize(typ, payload string) (transferCommand, error) {
	var tr transferCommand
	if typ == "exec" {
		tr = classifyTransfer(payload)
	}
	return tr, c.g.stillCheck(c.who, c.machine)
}

// session relays one session channel between the agent and the machine.
func (c *conn) session(nc ssh.NewChannel) {
	tc, err := c.target()
	if err != nil {
		refuse(nc, err)
		return
	}
	tch, treqs, err := tc.OpenChannel("session", nil)
	if err != nil {
		refuse(nc, fmt.Errorf("%w: %v", ErrUnreachable, err)) //nolint:errorlint // one wrapped error is enough
		return
	}
	ach, areqs, err := nc.Accept()
	if err != nil {
		_ = tch.Close()
		return
	}
	defer c.g.working()()
	s := c.g.newSession(c.who, c.machine, c.next())
	// end closes the machine's side at once and waits for nobody: from then on neither side is waited for
	// long (until).
	ended := make(chan struct{})
	end := sync.OnceFunc(func() {
		close(ended)
		go func() { _ = tch.Close() }()
	})
	stderr := &oneWriter{w: ach.Stderr()} // the machine's, and what Beacon says
	var says notices
	// When the recording is full or cannot be written, stop ends the operation on the machine, then tells
	// the agent why; stopping is held meanwhile, so that the end of the agent's output does not overtake
	// the reason.
	var stopping sync.Mutex
	s.stop = func(why error) {
		stopping.Lock()
		defer stopping.Unlock()
		end()
		text := fmt.Sprintf("beacon: %v\n", why)
		if errors.Is(why, ErrRecordingLimit) {
			text = fmt.Sprintf("beacon: %v (%d MiB)\n", why, maxRecording>>20)
		}
		says.say(func() { _, _ = stderr.Write([]byte(text)) })
	}
	s.terminate = end
	s.notify = func(msg string) {
		nl := "\n"
		if s.pty {
			nl = "\r\n"
		}
		says.say(func() { _, _ = stderr.Write([]byte(nl + msg + nl)) })
	}
	var untrackMu sync.Mutex
	untrack := func() {}
	defer func() {
		untrackMu.Lock()
		untrack()
		untrackMu.Unlock()
	}()
	// What the request that starts the operation set up, read once it has (op.get).
	var op struct {
		sync.Mutex
		transfer transferCommand
		filter   *sftpFilter
	}
	// The target can close as soon as it accepts a short command. Keep that close behind
	// the acknowledgement of any request already sent to it.
	var replyMu sync.Mutex
	var reachedTarget atomic.Bool
	admitted, done := make(chan struct{}), make(chan struct{})
	requestsDone := make(chan struct{})
	go func() {
		defer close(requestsDone)
		operationSent := false
		for r := range areqs {
			typ, payload := r.Type, r.Payload
			startsOperation := typ == "shell" || typ == "exec" || typ == "subsystem"
			if startsOperation && operationSent {
				if r.WantReply {
					_ = r.Reply(false, nil)
				}
				continue
			}
			var startErr error
			switch typ {
			case "env": // the machine's own locale and environment, not the agent's; the agent run it is for (run.go)
				name, value, ours, bad := runEnv(payload)
				switch {
				case bad:
					_, _ = stderr.Write([]byte(badRun))
				case ours:
					if name == store.RunEnv {
						s.setRun(value, "")
					} else {
						s.setRun("", value)
					}
					c.setRun(name, value)
				}
				if r.WantReply {
					_ = r.Reply(ours && !bad, nil)
				}
				continue
			case "pty-req":
				if operationSent { // what runs has none, and is recorded so
					if r.WantReply {
						_ = r.Reply(false, nil)
					}
					continue
				}
				var p struct {
					Term                 string
					Cols, Rows, Wpx, Hpx uint32
					Modes                string
				}
				if ssh.Unmarshal(payload, &p) == nil {
					s.cols, s.rows, s.pty = int(p.Cols), int(p.Rows), true
				}
			case "window-change":
				var p struct{ Cols, Rows, Wpx, Hpx uint32 }
				if ssh.Unmarshal(payload, &p) == nil && !s.resize(int(p.Cols), int(p.Rows)) {
					if r.WantReply {
						_ = r.Reply(false, nil)
					}
					continue
				}
			case "shell", "exec", "subsystem":
				var arg string
				if typ != "shell" {
					var p struct{ Text string }
					_ = ssh.Unmarshal(payload, &p)
					arg = p.Text
				}
				transfer, err := c.authorize(typ, arg)
				if startErr = err; startErr != nil {
					c.g.refuseAudit(c.who, c.machine.Name, startErr)
					break
				}
				op.Lock()
				op.transfer = transfer
				switch typ {
				case "shell":
					startErr = s.start("shell", "")
					if s.pty {
						typ, payload = "exec", ssh.Marshal(struct{ Command string }{launcher})
					}
				case "exec":
					if transfer.op == "" {
						s.recordAs = "exec"
					}
					startErr = s.start("exec", arg)
				case "subsystem":
					startErr = s.start(subsystemKind(arg), short(arg, 100))
					if arg == "sftp" {
						op.filter = newSFTPFilter(c.g, s.who, c.machine, s, ach, tc)
					}
				}
				op.Unlock()
				if startErr == nil {
					m := c.machine
					untrackMu.Lock()
					untrack = c.g.trackPart(end, c.who, &m)
					untrackMu.Unlock()
				}
			}
			if startErr != nil {
				replyMu.Lock()
				refuseSessionRequest(ach, r, startErr)
				replyMu.Unlock()
				_ = tch.Close()
				return
			}
			if startsOperation {
				operationSent = true
				close(admitted)
			}
			if r.WantReply {
				replyMu.Lock()
			}
			ok, err := tch.SendRequest(typ, r.WantReply, payload)
			if startsOperation && err == nil && (!r.WantReply || ok) {
				reachedTarget.Store(true)
			}
			if r.WantReply {
				_ = r.Reply(ok && err == nil, nil)
				replyMu.Unlock()
			}
		}
	}()
	var exit atomic.Pointer[int]
	copied := make(chan struct{})
	// forwarded is closed once every request the machine sent, its exit-status above all, has gone on to
	// the agent: the end of the output waits for it (below).
	forwarded := make(chan struct{})
	go func() {
		defer close(done)
		for r := range treqs {
			if r.Type == "exit-status" {
				// A session Beacon closed did not end of itself. The machine's shell, its channel closing,
				// may still end with status 0 and say so before the channel is gone: that status is not
				// passed on, so that the agent never reads a session Beacon stopped as one that succeeded.
				s.mu.Lock()
				stopped := s.stopped != ""
				s.mu.Unlock()
				if stopped {
					if r.WantReply {
						_ = r.Reply(false, nil)
					}
					continue
				}
				var p struct{ Status uint32 }
				if ssh.Unmarshal(r.Payload, &p) == nil {
					n := int(p.Status)
					exit.Store(&n)
				}
			}
			ok, _ := ach.SendRequest(r.Type, r.WantReply, r.Payload)
			if r.WantReply {
				_ = r.Reply(ok, nil)
			}
		}
		close(forwarded)
		<-copied
		replyMu.Lock()
		_ = ach.Close()
		replyMu.Unlock()
	}()
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		select {
		case <-admitted:
			op.Lock()
			filter := op.filter
			op.Unlock()
			if filter != nil {
				filter.fromClient(ach, tch)
			} else {
				copyInput(tch, ach, s)
			}
			_ = tch.CloseWrite()
		case <-requestsDone:
			_ = tch.Close()
		case <-done:
		}
	}()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		relay(stderr, tch.Stderr(), func(p []byte) ([]byte, bool) { return s.output(p, true) })
	}()
	if !until(ended, func() {
		<-firstOf(admitted, requestsDone, done)
		op.Lock()
		filter := op.filter
		op.Unlock()
		if filter != nil {
			filter.fromServer(tch)
		} else {
			relay(ach, tch, func(p []byte) ([]byte, bool) { return s.output(p, false) })
		}
		wg.Wait()
		// The machine's exit status goes before the end of its output, as sshd sends it. A client whose input
		// has ended closes the channel as soon as the output ends (OpenSSH's does, and so every multiplexed
		// ssh, sftp and scp of Ansible's), and the channel then takes no request: an exit status sent after
		// the end would be lost, and the client would report the command as failed.
		<-forwarded
		stopping.Lock()
		says.wait()
		_ = ach.CloseWrite()
		stopping.Unlock()
		close(copied)
		<-done
		_ = tch.Close()
	}) {
		go func() { _ = ach.Close() }()
	}
	// Channel.Close sends the closing packet, but a peer can leave its input reader blocked
	// by never acknowledging. Join normal teardown without delaying evidence indefinitely.
	select {
	case <-inputDone:
	case <-time.After(250 * time.Millisecond):
	}
	t := s.finish(exit.Load(), reachedTarget.Load())
	op.Lock()
	filter, transfer := op.filter, op.transfer
	op.Unlock()
	if filter != nil {
		filter.finish()
	}
	if t.ID == "" {
		return
	}
	reached := reachedTarget.Load()
	switch {
	case transfer.op != "":
		size := t.BytesIn
		if transfer.op == store.TransferDownload {
			size = t.BytesOut
		}
		var failed error
		switch {
		case !reached:
			failed = errNotTaken
		case t.Exit == nil || *t.Exit != 0:
			failed = errors.New("the copy did not finish")
		}
		c.g.writeTransfer(t.SessionRecord, store.TransferRecord{Operation: transfer.op, Path: transfer.path, Size: size, Protocol: transfer.protocol}, failed)
	case t.Kind == "exec" && !reached:
		c.g.recordNotRun(c.who, t.SessionRecord, "exec", errNotTaken)
	case t.Kind == "exec":
		c.g.recordCommand(c.who, t.SessionRecord, "exec", t.Command, 0, t.Exit, t.Ended.Sub(t.Started).Milliseconds())
	}
}

// firstOf is closed as soon as any of a, b and c is.
func firstOf(a, b, c <-chan struct{}) <-chan struct{} {
	out := make(chan struct{})
	go func() {
		select {
		case <-a:
		case <-b:
		case <-c:
		}
		close(out)
	}()
	return out
}

// copyInput passes what the agent sends to the machine as the recording takes it. From then on, whoever
// joins the session through a share and may type writes to the machine too (share.go).
func copyInput(dst io.Writer, src io.Reader, s *session) {
	s.takeInput(dst)
	defer s.stopInput()
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 && !s.typeIn(nil, buf[:n]) {
			return
		}
		if err != nil {
			return
		}
	}
}

// forward relays a forwarded port (ssh -L) to the machine and files where it went. A forward to a database's port has the statements sent through it recorded (dbinspect.go).
func (c *conn) forward(nc ssh.NewChannel) {
	var p struct {
		Host     string
		Port     uint32
		OrigHost string
		OrigPort uint32
	}
	_ = ssh.Unmarshal(nc.ExtraData(), &p)
	if err := c.g.stillCheck(c.who, c.machine); err != nil {
		c.g.refuseAudit(c.who, c.machine.Name, err)
		refuse(nc, err)
		return
	}
	s := c.g.newSession(c.who, c.machine, c.next())
	s.setRun(c.lastRun())
	if err := s.start("forward", fmt.Sprintf("%s:%d", p.Host, p.Port)); err != nil {
		refuse(nc, err)
		return
	}
	tc, err := c.target()
	if err != nil {
		refuse(nc, err)
		s.finish(nil, false)
		return
	}
	tch, treqs, err := tc.OpenChannel("direct-tcpip", nc.ExtraData())
	if err != nil {
		_ = nc.Reject(ssh.ConnectionFailed, err.Error())
		s.finish(nil, false)
		return
	}
	ach, areqs, err := nc.Accept()
	if err != nil {
		_ = tch.Close()
		s.finish(nil, false)
		return
	}
	m := c.machine
	ended := make(chan struct{})
	end := sync.OnceFunc(func() {
		close(ended)
		go func() { _ = tch.Close() }()
		go func() { _ = ach.Close() }()
	})
	untrack := c.g.trackPart(end, c.who, &m)
	defer untrack()
	s.terminate = end
	go ssh.DiscardRequests(areqs)
	go ssh.DiscardRequests(treqs)
	var tap *dbTap
	if kind := m.DatabaseOn(int(p.Port)); kind != "" {
		tap = c.g.newDBTap(s, kind)
	}
	done := make(chan struct{})
	go func() {
		s.in.Add(copyTapped(tch, ach, tap, false))
		_ = tch.CloseWrite()
		close(done)
	}()
	until(ended, func() {
		copyTapped(counted{ach, &s.out}, tch, tap, true)
		_ = ach.CloseWrite()
		select {
		case <-done:
		case <-time.After(time.Minute):
		}
		_ = ach.Close()
		_ = tch.Close()
	})
	if tap != nil {
		s.setDatabase(tap.finish())
	}
	s.finish(nil, true)
}
