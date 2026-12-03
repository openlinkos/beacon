package sshgate

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// ShellEvent carries terminal stdin bytes or a dynamic PTY window resize from an interactive client.
// Paste marks input the person pasted, which the access rules' paste action must allow.
type ShellEvent struct {
	Input      []byte
	Paste      bool
	Resize     bool
	Cols, Rows int
}

// ShellStart is a terminal's session as it starts: its ID, the machine and the account signed in as
// (on a Telnet device, the account the access rules allowed; the person signs in at its prompt), the
// protocol (ssh or telnet), whether the access rules let the person copy from it and paste into it (the
// console's terminal enforces both), and the name to show over it as a watermark (none: no watermark).
type ShellStart struct {
	ID, Machine, Account, Protocol string
	Copy, Paste                    bool
	Watermark                      string
}

// ShellIO connects an interactive terminal frontend (such as the console's WebSocket terminal) to
// a recorded, CA-certified PTY shell session on an enrolled machine.
type ShellIO struct {
	Cols, Rows int
	Account    string // the machine's account to sign in as; none: the default one the rules allow
	OnStart    func(sessionID string)
	Started    func(ShellStart) // the session as it starts, after OnStart
	Output     func(data []byte) error
	Events     <-chan ShellEvent
	// Locked says that someone locked the session (the lock) or unlocked it (nil), after the line in the
	// terminal that says so; may be nil.
	Locked func(*SessionLock)
	// Participants says who is in the session through a share (share.go) whenever that changes, after
	// the line in the terminal that says who joined or left; may be nil.
	Participants func([]Participant)
}

// mayClipboard reports whether who may copy or paste (action) in a terminal on m as its account, now.
func (g *Gate) mayClipboard(who Actor, m store.Machine, action string) bool {
	p, ok := g.principal(who)
	return ok && p.Allows(m, m.User, action)
}

// InteractiveShell opens a CA-certified PTY shell on machineName for who, recording asciicast v3
// replay and OSC 133 command transcripts identically to direct SSH sessions, and immediately
// revoking the session if access ends or the channel is paused. On a Telnet device it opens a Telnet
// session instead, for a person in the console's browser terminal alone (telnet.go).
func (g *Gate) InteractiveShell(ctx context.Context, who Actor, machineName string, ioStreams ShellIO) (Transcript, error) {
	if err := g.requireLeader(); err != nil {
		return Transcript{}, err
	}
	m, err := g.admitAny(who, machineName, ioStreams.Account, store.ActionShell)
	if err == nil && m.Telnet() {
		err = g.mayTelnet(who, m)
	}
	if err != nil {
		g.refuseAudit(who, machineName, err)
		return Transcript{}, err
	}
	if m.Telnet() {
		return g.telnetShell(ctx, who, m, ioStreams)
	}
	connID := newID(g.now())
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var ended atomic.Bool
	stop := func() {
		ended.Store(true)
		cancel()
	}
	untrack := g.track(stop, who, m.Name, &m, store.ActionShell)
	defer untrack()

	if err := g.stillCheck(who, m, store.ActionShell); err != nil {
		g.refuseAudit(who, m.Name, err)
		return Transcript{}, err
	}

	cl, err := g.dial(ctx, m, who, connID)
	if err != nil {
		if ended.Load() {
			return Transcript{}, g.endedError(who, m, store.ActionShell)
		}
		return Transcript{}, err
	}
	defer func() { _ = cl.Close() }()

	tch, treqs, err := cl.OpenChannel("session", nil)
	if err != nil {
		return Transcript{}, fmt.Errorf("%w: %v", ErrUnreachable, err) //nolint:errorlint // single wrapped error
	}
	defer func() { _ = tch.Close() }()

	s, term := g.terminalSession(who, m, connID+"-1", ioStreams, func() { _ = tch.Close() }, stop)
	cols, rows := s.cols, s.rows
	if err := s.start("shell", ""); err != nil {
		return Transcript{}, err
	}
	screen := &lineScreen{g: g, who: who, m: m, s: s}

	// Request a PTY on the remote machine and launch the shell-integrated shell.
	ptyReq := struct {
		Term                 string
		Cols, Rows, Wpx, Hpx uint32
		Modes                string
	}{
		Term:  "xterm-256color",
		Cols:  uint32(cols),
		Rows:  uint32(rows),
		Modes: "",
	}
	if ok, err := tch.SendRequest("pty-req", true, ssh.Marshal(&ptyReq)); err != nil || !ok {
		s.finish(nil, false)
		return Transcript{}, fmt.Errorf("%w: remote host refused PTY allocation", ErrUnreachable)
	}
	execReq := struct{ Command string }{Command: launcher}
	if ok, err := tch.SendRequest("exec", true, ssh.Marshal(&execReq)); err != nil || !ok {
		// Fall back to plain "shell" request if "exec" is disabled on the target sshd.
		if ok2, err2 := tch.SendRequest("shell", true, nil); err2 != nil || !ok2 {
			s.finish(nil, false)
			return Transcript{}, fmt.Errorf("%w: remote host refused shell start", ErrUnreachable)
		}
	}
	s.takeInput(tch, screen) // the shell runs: what is typed may reach it, the user's and participants'
	g.terminalStarted(who, m, s, ioStreams)

	var exit atomic.Pointer[int]
	reqsDone := make(chan struct{})
	go func() {
		defer close(reqsDone)
		for r := range treqs {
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

	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		g.terminalInput(ctx, who, m, s, ioStreams.Events, func(c, r int) {
			win := struct{ Cols, Rows, Wpx, Hpx uint32 }{Cols: uint32(c), Rows: uint32(r)}
			_, _ = tch.SendRequest("window-change", false, ssh.Marshal(&win))
		}, func() { _ = tch.Close() }, func() { _ = tch.CloseWrite() })
	}()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		relay(term, tch.Stderr(), func(p []byte) ([]byte, bool) { return s.output(p, true) })
	}()
	relay(term, tch, func(p []byte) ([]byte, bool) { return s.output(p, false) })
	wg.Wait()

	cancel()
	_ = tch.Close()
	select {
	case <-reqsDone:
	case <-time.After(250 * time.Millisecond):
	}
	select {
	case <-inputDone:
	case <-time.After(250 * time.Millisecond):
	}
	return g.terminalEnd(s.finish(exit.Load(), true), who, m, ended.Load() && exit.Load() == nil)
}

// termOut is what a terminal frontend shows of its session (the console's browser terminal, the menu),
// one write at a time.
type termOut struct {
	io ShellIO
	mu sync.Mutex
}

// Write shows p in the terminal.
func (t *termOut) Write(p []byte) (int, error) {
	if t.io.Output == nil {
		return len(p), nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.io.Output(p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// terminalSession makes the session of a terminal frontend on m, as admitted, with id, and what the
// frontend shows of it: closeRemote closes the machine's side when Beacon stops the session (its
// recording full or failed), saying why in the terminal, and stop ends it, as a person ending it does.
func (g *Gate) terminalSession(who Actor, m store.Machine, id string, io ShellIO, closeRemote, stop func()) (*session, *termOut) {
	term := &termOut{io: io}
	s := g.newSession(who, m, id)
	s.cols, s.rows = clampTermSize(io.Cols, io.Rows)
	s.pty = true
	s.stop = func(why error) {
		closeRemote()
		if errors.Is(why, ErrRecordingLimit) {
			_, _ = fmt.Fprintf(term, "\r\nbeacon: %v (%d MiB)\r\n", why, maxRecording>>20)
		} else {
			_, _ = fmt.Fprintf(term, "\r\nbeacon: %v\r\n", why)
		}
		stop()
	}
	s.terminate = stop
	s.notify = func(msg string) { _, _ = term.Write([]byte("\r\n" + msg + "\r\n")) }
	if io.Locked != nil {
		s.lockNote = func(l *SessionLock) {
			term.mu.Lock()
			defer term.mu.Unlock()
			io.Locked(l)
		}
	}
	if io.Participants != nil {
		s.peopleNote = func(ps []Participant) {
			term.mu.Lock()
			defer term.mu.Unlock()
			io.Participants(ps)
		}
	}
	return s, term
}

// terminalStarted tells the frontend the session started: its ID, and what the access rules let the
// person do in it.
func (g *Gate) terminalStarted(who Actor, m store.Machine, s *session, io ShellIO) {
	if io.OnStart != nil {
		io.OnStart(s.rec.ID)
	}
	if io.Started != nil {
		st := ShellStart{ID: s.rec.ID, Machine: m.Name, Account: m.User, Protocol: m.ProtocolName(),
			Copy: g.mayClipboard(who, m, store.ActionCopy), Paste: g.mayClipboard(who, m, store.ActionPaste)}
		if g.watermark(m) {
			st.Watermark = who.Name
		}
		io.Started(st)
	}
}

// terminalInput passes a terminal's events to its session until they end, or ctx does (cancelled is
// called then): each resize is recorded, then given to resize; what is typed goes through typeIn, unless
// the session is locked, and a paste only as the access rules allow it now. When the frontend's events
// end, done closes the machine's input.
func (g *Gate) terminalInput(ctx context.Context, who Actor, m store.Machine, s *session, events <-chan ShellEvent, resize func(cols, rows int), cancelled, done func()) {
	defer s.stopInput()
	for {
		select {
		case <-ctx.Done():
			cancelled()
			return
		case ev, ok := <-events:
			if !ok {
				s.stopInput()
				done()
				return
			}
			if ev.Resize {
				c, r := clampTermSize(ev.Cols, ev.Rows)
				if cast, _, _ := s.parts(); cast != nil {
					if !cast.event("r", fmt.Sprintf("%dx%d", c, r)) {
						s.halt()
						return
					}
				}
				resize(c, r)
				continue
			}
			if s.held() { // locked: what is typed is dropped, not kept for later
				continue
			}
			if ev.Paste && !g.mayClipboard(who, m, store.ActionPaste) { // read afresh: a rule may have changed
				s.notify("beacon: the access rules do not allow pasting into this terminal")
				continue
			}
			if !s.typeIn(nil, ev.Input) {
				return
			}
		}
	}
}

// terminalEnd is what a terminal's session ended with, filed as t: why Beacon or a person stopped it,
// or, when its access ended under it (cut), why.
func (g *Gate) terminalEnd(t Transcript, who Actor, m store.Machine, cut bool) (Transcript, error) {
	switch {
	case t.Stopped == store.StoppedRecordingLimit:
		return t, fmt.Errorf("%w (%d MiB) in session %s", ErrRecordingLimit, maxRecording>>20, t.ID)
	case t.Stopped == store.StoppedRecordingFailed:
		return t, fmt.Errorf("%w in session %s", ErrRecordingFailed, t.ID)
	case t.Stopped == store.StoppedTerminated:
		return t, fmt.Errorf("%w: %s ended session %s: %s", ErrTerminated, t.StoppedBy, t.ID, t.StopReason)
	case cut:
		return t, g.endedError(who, m, store.ActionShell)
	}
	return t, nil
}

func clampTermSize(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = 120
	} else if cols < 20 {
		cols = 20
	} else if cols > 500 {
		cols = 500
	}
	if rows <= 0 {
		rows = 36
	} else if rows < 5 {
		rows = 5
	} else if rows > 200 {
		rows = 200
	}
	return cols, rows
}
