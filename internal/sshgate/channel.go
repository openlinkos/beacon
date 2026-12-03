package sshgate

import (
	"context"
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
// and forwarded ports. Each is checked against the access rules for what it does as it starts: a shell
// takes shell, a command exec (or upload or download for scp and rsync's server side), SFTP upload or
// download (each operation is checked, sftp.go), a forwarded port forward. A command goes through the
// command rules too, and a shell's lines as far as they can be told (screen.go).

// authorize checks the request that starts a session's operation, and returns the actions it needs,
// what it copies when it is scp or rsync, and the command rules' verdict.
func (c *conn) authorize(typ, payload string) ([]string, transferCommand, verdict, error) {
	switch typ {
	case "shell":
		return []string{store.ActionShell}, transferCommand{}, verdict{}, c.g.stillCheck(c.who, c.machine, store.ActionShell)
	case "exec":
		if tr := classifyTransfer(payload); tr.op != "" {
			return []string{tr.op}, tr, verdict{}, c.g.stillCheck(c.who, c.machine, tr.op)
		}
		if err := c.g.stillCheck(c.who, c.machine, store.ActionExec); err != nil {
			return nil, transferCommand{}, verdict{}, err
		}
		v, err := c.g.commandVerdict(context.Background(), c.who, c.machine, "exec", payload)
		return []string{store.ActionExec}, transferCommand{}, v, err
	case "subsystem":
		if payload != "sftp" {
			return []string{store.ActionExec}, transferCommand{}, verdict{}, c.g.stillCheck(c.who, c.machine, store.ActionExec)
		}
		up := c.g.stillCheck(c.who, c.machine, store.ActionUpload)
		down := c.g.stillCheck(c.who, c.machine, store.ActionDownload)
		if up != nil && down != nil {
			return nil, transferCommand{}, verdict{}, down
		}
		return nil, transferCommand{}, verdict{}, nil
	}
	return nil, transferCommand{}, verdict{}, nil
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
	s := c.g.newSession(c.who, c.machine, c.next())
	// When the recording is full or cannot be written, stop ends the operation on the machine, then tells
	// the agent why; stopping is held meanwhile, so that the end of the agent's output does not overtake
	// the reason.
	var stopping sync.Mutex
	s.stop = func(why error) {
		stopping.Lock()
		defer stopping.Unlock()
		_ = tch.Close()
		if errors.Is(why, ErrRecordingLimit) {
			_, _ = fmt.Fprintf(ach.Stderr(), "beacon: %v (%d MiB)\n", why, maxRecording>>20)
		} else {
			_, _ = fmt.Fprintf(ach.Stderr(), "beacon: %v\n", why)
		}
	}
	s.terminate = func() { _ = tch.Close() }
	s.notify = func(msg string) {
		nl := "\n"
		if s.pty {
			nl = "\r\n"
		}
		_, _ = fmt.Fprintf(ach.Stderr(), "%s%s%s", nl, msg, nl)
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
		screen   *lineScreen
		filter   *sftpFilter
		run      verdict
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
			case "env": // the machine's own locale and environment, not the agent's
				if r.WantReply {
					_ = r.Reply(false, nil)
				}
				continue
			case "pty-req":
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
				if cast, _, _ := s.parts(); ssh.Unmarshal(payload, &p) == nil && !cast.event("r", fmt.Sprintf("%dx%d", p.Cols, p.Rows)) {
					s.halt()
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
				actions, transfer, run, err := c.authorize(typ, arg)
				if startErr = err; startErr != nil {
					c.g.refuseAudit(c.who, c.machine.Name, startErr)
					break
				}
				s.flag(run.risk)
				op.Lock()
				op.transfer, op.run = transfer, run
				switch typ {
				case "shell":
					startErr = s.start("shell", "")
					if s.pty {
						typ, payload = "exec", ssh.Marshal(struct{ Command string }{launcher})
						op.screen = &lineScreen{g: c.g, who: c.who, m: c.machine, s: s}
					}
				case "exec":
					startErr = s.start("exec", arg)
				case "subsystem":
					startErr = s.start(subsystemKind(arg), short(arg, 100))
					if arg == "sftp" {
						op.filter = newSFTPFilter(c.g, c.who, c.machine, s, ach)
					}
				}
				op.Unlock()
				if startErr == nil {
					m := c.machine
					untrackMu.Lock()
					untrack = c.g.trackPart(func() { _ = tch.Close() }, c.who, &m, actions...)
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
	go func() {
		defer close(done)
		for r := range treqs {
			if r.Type == "exit-status" {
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
			filter, screen := op.filter, op.screen
			op.Unlock()
			if filter != nil {
				filter.fromClient(ach, tch)
			} else {
				copyInput(tch, ach, s, screen)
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
		relay(ach.Stderr(), tch.Stderr(), func(p []byte) ([]byte, bool) { return s.output(p, true) })
	}()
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
	stopping.Lock()
	_ = ach.CloseWrite()
	stopping.Unlock()
	close(copied)
	<-done
	_ = tch.Close()
	// Channel.Close sends the closing packet, but a peer can leave its input reader blocked
	// by never acknowledging. Join normal teardown without delaying evidence indefinitely.
	select {
	case <-inputDone:
	case <-time.After(250 * time.Millisecond):
	}
	t := s.finish(exit.Load(), reachedTarget.Load())
	if filter != nil {
		filter.finish()
	}
	if !reachedTarget.Load() || t.ID == "" {
		return
	}
	op.Lock()
	transfer, run := op.transfer, op.run
	op.Unlock()
	switch {
	case transfer.op != "":
		size := t.BytesIn
		if transfer.op == store.ActionDownload {
			size = t.BytesOut
		}
		var failed error
		if t.Exit == nil || *t.Exit != 0 {
			failed = errors.New("the copy did not finish")
		}
		c.g.writeTransfer(t.SessionRecord, store.TransferRecord{Operation: transfer.op, Path: transfer.path, Size: size, Protocol: transfer.protocol}, failed)
	case t.Kind == "exec":
		c.g.recordCommand(c.who, t.SessionRecord, "exec", t.Command, 0, t.Exit, t.Ended.Sub(t.Started).Milliseconds(), run)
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

// copyInput passes what the agent sends to the machine as the recording takes it, a terminal's lines
// screened by the command rules first. What is typed while the session is locked is dropped. From then
// on, whoever joins the session through a share and may type writes to the machine too (share.go).
func copyInput(dst io.Writer, src io.Reader, s *session, screen *lineScreen) {
	s.takeInput(dst, screen)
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

// forward relays a forwarded port (ssh -L) to the machine and files where it went. It takes the forward
// action. A forward to a database's port has the statements sent through it recorded (dbinspect.go).
func (c *conn) forward(nc ssh.NewChannel) {
	var p struct {
		Host     string
		Port     uint32
		OrigHost string
		OrigPort uint32
	}
	_ = ssh.Unmarshal(nc.ExtraData(), &p)
	if err := c.g.stillCheck(c.who, c.machine, store.ActionForward); err != nil {
		c.g.refuseAudit(c.who, c.machine.Name, err)
		refuse(nc, err)
		return
	}
	s := c.g.newSession(c.who, c.machine, c.next())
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
	untrack := c.g.trackPart(func() { _ = tch.Close(); _ = ach.Close() }, c.who, &m, store.ActionForward)
	defer untrack()
	s.terminate = func() { _ = tch.Close(); _ = ach.Close() }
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
	s.out.Add(copyTapped(ach, tch, tap, true))
	_ = ach.CloseWrite()
	select {
	case <-done:
	case <-time.After(time.Minute):
	}
	_ = ach.Close()
	_ = tch.Close()
	if tap != nil {
		s.setDatabase(tap.finish())
	}
	s.finish(nil, true)
}
