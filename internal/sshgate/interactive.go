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

// ShellStart is a terminal's session as it starts: its ID, the machine and the account signed in as,
// whether the access rules let the person copy from it and paste into it (the console's terminal
// enforces both), and the name to show over it as a watermark (none: no watermark).
type ShellStart struct {
	ID, Machine, Account string
	Copy, Paste          bool
	Watermark            string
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
// revoking the session if access ends or the channel is paused.
func (g *Gate) InteractiveShell(ctx context.Context, who Actor, machineName string, ioStreams ShellIO) (Transcript, error) {
	if err := g.requireLeader(); err != nil {
		return Transcript{}, err
	}
	m, err := g.admit(who, machineName, ioStreams.Account, store.ActionShell)
	if err != nil {
		g.refuseAudit(who, machineName, err)
		return Transcript{}, err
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

	cols, rows := clampTermSize(ioStreams.Cols, ioStreams.Rows)
	s := g.newSession(who, m, connID+"-1")
	s.cols, s.rows, s.pty = cols, rows, true
	s.stop = func(why error) {
		_ = tch.Close()
		if ioStreams.Output != nil {
			if errors.Is(why, ErrRecordingLimit) {
				_ = ioStreams.Output([]byte(fmt.Sprintf("\r\nbeacon: %v (%d MiB)\r\n", why, maxRecording>>20)))
			} else {
				_ = ioStreams.Output([]byte(fmt.Sprintf("\r\nbeacon: %v\r\n", why)))
			}
		}
		stop()
	}
	s.terminate = stop
	var outMu sync.Mutex
	s.notify = func(msg string) {
		if ioStreams.Output != nil {
			outMu.Lock()
			defer outMu.Unlock()
			_ = ioStreams.Output([]byte("\r\n" + msg + "\r\n"))
		}
	}
	if ioStreams.Locked != nil {
		s.lockNote = func(l *SessionLock) {
			outMu.Lock()
			defer outMu.Unlock()
			ioStreams.Locked(l)
		}
	}
	if ioStreams.Participants != nil {
		s.peopleNote = func(ps []Participant) {
			outMu.Lock()
			defer outMu.Unlock()
			ioStreams.Participants(ps)
		}
	}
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

	if ioStreams.OnStart != nil {
		ioStreams.OnStart(s.rec.ID)
	}
	if ioStreams.Started != nil {
		st := ShellStart{ID: s.rec.ID, Machine: m.Name, Account: m.User,
			Copy: g.mayClipboard(who, m, store.ActionCopy), Paste: g.mayClipboard(who, m, store.ActionPaste)}
		if g.watermark(m) {
			st.Watermark = who.Name
		}
		ioStreams.Started(st)
	}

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

	writeOut := writerFunc(func(p []byte) error {
		if ioStreams.Output == nil {
			return nil
		}
		outMu.Lock()
		defer outMu.Unlock()
		return ioStreams.Output(p)
	})

	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		defer s.stopInput()
		for {
			select {
			case <-ctx.Done():
				_ = tch.Close()
				return
			case ev, ok := <-ioStreams.Events:
				if !ok {
					s.stopInput()
					_ = tch.CloseWrite()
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
					win := struct{ Cols, Rows, Wpx, Hpx uint32 }{Cols: uint32(c), Rows: uint32(r)}
					_, _ = tch.SendRequest("window-change", false, ssh.Marshal(&win))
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
	}()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		relay(writeOut, tch.Stderr(), func(p []byte) ([]byte, bool) { return s.output(p, true) })
	}()
	relay(writeOut, tch, func(p []byte) ([]byte, bool) { return s.output(p, false) })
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

	t := s.finish(exit.Load(), true)
	switch {
	case t.Stopped == store.StoppedRecordingLimit:
		return t, fmt.Errorf("%w (%d MiB) in session %s", ErrRecordingLimit, maxRecording>>20, t.ID)
	case t.Stopped == store.StoppedRecordingFailed:
		return t, fmt.Errorf("%w in session %s", ErrRecordingFailed, t.ID)
	case t.Stopped == store.StoppedTerminated:
		return t, fmt.Errorf("%w: %s ended session %s: %s", ErrTerminated, t.StoppedBy, t.ID, t.StopReason)
	case ended.Load() && exit.Load() == nil:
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
