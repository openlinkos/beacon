package sshgate

import (
	"bytes"
	"fmt"
	"sync"

	"golang.org/x/crypto/ssh"
)

// telnetSession is a session channel of an ssh client's connection to a Telnet device (ssh switch-1
// through the channel): its shell, which Beacon opens as a Telnet session (telnet.go), signed in with the
// login Beacon keeps, and recorded, each line entered a command of its own, as in the console's
// terminal. With a terminal (ssh -t) the device gets its size and each change of it; without
// one (ssh -T, lines piped in) it gets 120 by 36. A command (ssh switch-1 'show version') or a subsystem
// (sftp) is refused: the device has no files, and run_command types a command at its prompt. The session
// ends when the device closes the connection, with exit status 0, or when the client closes the channel;
// the end of what the client sends does not end it, so that the output of the last line still comes.
func (c *conn) telnetSession(nc ssh.NewChannel) {
	ch, reqs, err := nc.Accept()
	if err != nil {
		return
	}
	defer func() { _ = ch.Close() }()
	var cols, rows int
	started := false
	who := c.who
	for r := range reqs {
		switch r.Type {
		case "env": // the device's own environment; the agent run it is for (run.go)
			name, value, ours, bad := runEnv(r.Payload)
			switch {
			case bad:
				_, _ = ch.Stderr().Write([]byte(badRun))
			case ours:
				who = withRun(who, name, value)
			}
			if r.WantReply {
				_ = r.Reply(ours && !bad, nil)
			}
		case "pty-req":
			var p struct {
				Term                 string
				Cols, Rows, Wpx, Hpx uint32
				Modes                string
			}
			ok := ssh.Unmarshal(r.Payload, &p) == nil
			if ok {
				cols, rows = int(p.Cols), int(p.Rows)
			}
			if r.WantReply {
				_ = r.Reply(ok, nil)
			}
		case "window-change":
			var p struct{ Cols, Rows, Wpx, Hpx uint32 }
			if ssh.Unmarshal(r.Payload, &p) == nil {
				cols, rows = int(p.Cols), int(p.Rows)
			}
		case "shell":
			if r.WantReply {
				_ = r.Reply(true, nil)
			}
			started = true
		case "exec", "subsystem":
			err := telnetError(c.machine)
			c.g.refuseAudit(c.who, c.machine.Name, err)
			refuseSessionRequest(ch, r, err)
			return
		default: // env and the rest: the device's own environment
			if r.WantReply {
				_ = r.Reply(false, nil)
			}
		}
		if started {
			break
		}
	}
	if !started {
		return
	}

	events := make(chan ShellEvent, 16)
	quit := make(chan struct{})
	send := func(ev ShellEvent) bool {
		select {
		case events <- ev:
			return true
		case <-quit:
			return false
		}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // what the client types
		defer wg.Done()
		buf := make([]byte, 32<<10)
		for {
			n, err := ch.Read(buf)
			if n > 0 && !send(ShellEvent{Input: bytes.Clone(buf[:n])}) {
				return
			}
			if err != nil {
				return
			}
		}
	}()
	go func() { // its terminal's size, until it closes the channel
		defer wg.Done()
		for r := range reqs {
			if r.Type == "window-change" {
				var p struct{ Cols, Rows, Wpx, Hpx uint32 }
				if ssh.Unmarshal(r.Payload, &p) == nil && !send(ShellEvent{Resize: true, Cols: int(p.Cols), Rows: int(p.Rows)}) {
					continue
				}
			}
			if r.WantReply {
				_ = r.Reply(false, nil)
			}
		}
	}()
	go func() { // the client has gone: the session ends
		wg.Wait()
		close(events)
	}()

	var outMu sync.Mutex
	_, err = c.g.telnetShell(c.ctx, who, c.machine, ShellIO{Cols: cols, Rows: rows, Events: events,
		Output: func(p []byte) error {
			outMu.Lock()
			defer outMu.Unlock()
			_, werr := ch.Write(p)
			return werr
		}})
	close(quit)
	status := uint32(0)
	if err != nil {
		status = 1
		_, _ = fmt.Fprintf(ch.Stderr(), "\r\nbeacon: %v\r\n", err)
	}
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
}
