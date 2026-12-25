package sshgate

// Telnet devices. A switch, a router or an old appliance that speaks only Telnet is a machine of protocol
// telnet (store/machine_protocol.go). People and agents reach its shell: in the console's browser
// terminal, the menu of machines, an ssh client through the channel, and run_command and jobs, which type
// a command line at its prompt (telnet_run.go). It has no files: the file tools, scp, sftp and forwarded
// ports refuse it (ErrTelnet). Access rules apply to it as to any machine.
//
// Telnet is not encrypted, and the device shows no key that Beacon could pin: Beacon cannot tell the
// device from anything else at its address. So a device is best reached through a gateway, a machine in
// its network that Beacon reaches over SSH: the TCP connection to the device then leaves from the gateway,
// through a direct-tcpip channel exactly as the gateway's hop for an SSH machine, and the plaintext stays
// on the device's network. A device dialled at a name that turns out to be Beacon's own host is refused.
//
// Beacon signs in with the login it keeps for the account (telnet_login.go), before anyone may type;
// without one, whoever opened the shell types the device's login at its prompt. Each session is recorded as an SSH
// browser session is (asciicast v3, the record, live watch, share, terminate, Recheck, the audit
// log), and its transcript is the lines entered, as on an SSH shell without the shell integration.
// What is typed while the device reads a password is not recorded: Beacon tells by the device's prompt (Password:, and the like), by the line
// after a login prompt typed before the device printed anything more, and by a device in line mode that
// takes over the echo after printing text, as old devices do to hide a password. The recording says only
// that input was hidden there. Beacon cannot know what a device does with what is typed; the limits are in
// the machines guide.
//
// The client is the standard library's: it asks the device to echo and to suppress go-ahead, offers the
// terminal type (xterm-256color) and the window size (NAWS, sent again on each resize), and refuses every
// other option. Bytes of 255 are doubled both ways, a carriage return typed is sent as CR LF, and a CR
// NUL from the device is a carriage return.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Telnet commands (RFC 854) and the options Beacon takes part in: echo (857), suppress go-ahead (858),
// terminal type (1091) and window size (NAWS, 1073).
const (
	tnSE   = 240
	tnSB   = 250
	tnWILL = 251
	tnWONT = 252
	tnDO   = 253
	tnDONT = 254
	tnIAC  = 255

	optEcho  = 1
	optSGA   = 3
	optTTYPE = 24
	optNAWS  = 31

	ttypeIs   = 0
	ttypeSend = 1
)

// telnetTerm is the terminal type Beacon gives a device that asks: the console's terminal is xterm's kind.
const telnetTerm = "xterm-256color"

// maxSubneg is how much of one subnegotiation Beacon keeps; the rest is read and dropped.
const maxSubneg = 256

// telnetAnswerWait is how long Check connection waits for a device's first bytes; tests shorten it.
var telnetAnswerWait = 5 * time.Second

// Check connection's outcomes on a Telnet device that took the connection without answering: it sent
// nothing within telnetAnswerWait, or closed the connection at once.
const (
	SSHCheckTelnetSilent SSHCheckStatus = "telnet_silent"
	SSHCheckTelnetClosed SSHCheckStatus = "telnet_closed"
)

// ErrTelnetUnreachable is a Telnet device Beacon could not connect to at its address.
var ErrTelnetUnreachable = fmt.Errorf("%w over Telnet", ErrUnreachable)

// telnetError refuses work on the Telnet device m that is neither a shell nor a command: it has no files,
// and takes no forwards.
func telnetError(m store.Machine) error {
	return fmt.Errorf("%w: %s has no files to read, write, search or copy (scp, sftp) and takes no forwarded ports; open its shell (the console's terminal, or ssh) or run commands on it (run_command)", ErrTelnet, m.Name)
}

// typist reports whether who may type a device's login at its prompt: a person or their agent. For a token
// of its own Beacon signs in, or the device asks for no login.
func (g *Gate) typist(who Actor) bool {
	p, ok := g.principal(who)
	return ok && p.ActsForPerson()
}

// telnetShell opens a recorded Telnet session on m, a Telnet device admitted for who's shell, and passes
// the terminal's events to it until either side ends it: the console's browser terminal, the menu of
// machines, or an ssh client's session through the channel (conn.telnetSession). Beacon signs in first
// with the login it keeps for the account; without one a person or an agent types it, and a token of its
// own reaches only a device that asks for none (telnet_login.go).
func (g *Gate) telnetShell(ctx context.Context, who Actor, m store.Machine, io ShellIO) (Transcript, error) {
	connID := newID(g.now())
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var ended atomic.Bool
	stop := func() {
		ended.Store(true)
		cancel()
	}
	untrack := g.track(stop, who, m.Name, &m)
	defer untrack()
	if err := g.stillCheck(who, m); err != nil {
		g.refuseAudit(who, m.Name, err)
		return Transcript{}, err
	}
	login, err := g.telnetLoginFor(m)
	if err != nil {
		return Transcript{}, err
	}

	nc, err := g.reachTelnet(ctx, m, who, connID)
	if err != nil {
		if ended.Load() {
			return Transcript{}, g.endedError(who, m)
		}
		return Transcript{}, err
	}
	defer func() { _ = nc.Close() }()
	closeOnEnd := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer closeOnEnd()

	s, term := g.terminalSession(who, m, connID+"-1", io, func() { _ = nc.Close() }, stop)
	defer term.upTo(ctx)()
	tc := newTelnetConn(nc, s.cols, s.rows, func() { g.answered(m) })
	defer tc.close()
	if err := s.start("shell", ""); err != nil {
		return Transcript{}, err
	}
	out := readDevice(tc, login.scrubbed())
	defer out.stop()
	echo := func(b []byte) error { // what Beacon shows: the device's output while it signs in, and its echo for a device that does not
		if len(b) == 0 {
			return nil
		}
		shown, ok := s.output(b, false)
		if !ok {
			return errUnrecorded
		}
		if len(shown) > 0 {
			_, _ = term.Write(shown)
		}
		return nil
	}
	if err := tc.offer(); err != nil {
		s.finish(nil, false)
		return Transcript{}, fmt.Errorf("%w: %s: %v", ErrTelnetUnreachable, where(m), err) //nolint:errorlint // one wrapped error is enough
	}
	g.terminalStarted(m, s, io)

	if login.kept || !g.typist(who) {
		// What is typed meanwhile waits in the terminal's events, as a terminal's type-ahead does, and
		// reaches the device once Beacon has signed in; a resize waits too.
		if err := g.signIn(m, s, tc, out, echo, login); err != nil {
			cancel()
			_ = nc.Close()
			t, stopped := g.terminalEnd(s.finish(nil, true), who, m, ended.Load())
			if stopped != nil { // ended by someone, its access, or its recording, rather than by the device
				return t, stopped
			}
			return t, err
		}
	}
	s.takeTelnetInput(tc.secrets,
		func(p []byte) error { return tc.send(p, echo) },
		func(p []byte) error { return tc.sendHidden(p, echo) })
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		closeDevice := func() { _ = nc.Close() }
		g.terminalInput(ctx, s, io.Events, func(c, r int) { _ = tc.resize(c, r) }, closeDevice, closeDevice)
	}()
	end := func() {
		cancel()
		_ = nc.Close()
		select {
		case <-inputDone:
		case <-time.After(250 * time.Millisecond):
		}
	}
	relay(term, out, func(p []byte) ([]byte, bool) { return s.output(p, false) })
	end()
	return g.terminalEnd(s.finish(nil, true), who, m, ended.Load())
}

// takeTelnetInput lets typeIn write to a Telnet device: write for what is typed, and writeHidden for what
// hide says is typed at a password prompt.
func (s *session) takeTelnetInput(hide *telnetSecrets, write, writeHidden func([]byte) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hide, s.write, s.writeHidden = hide, write, writeHidden
}

// reachTelnet opens the TCP connection to the Telnet device m, for the connection conn on behalf of who:
// at its address, or through its gateway's direct-tcpip channel, as an SSH machine behind it is reached.
// A device dialled at a name that reaches Beacon's own host or its link is refused: only beacon on the
// host adds a machine there, and then at such an address itself.
func (g *Gate) reachTelnet(ctx context.Context, m store.Machine, who Actor, conn string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if m.Gateway != "" {
		return g.throughGateway(ctx, m, who, conn)
	}
	nc, err := g.d.Dial(ctx, "tcp", m.Address)
	if err != nil {
		return nil, fmt.Errorf("%w: %s at %s: %v", ErrTelnetUnreachable, m.Name, m.Address, err) //nolint:errorlint // one wrapped error is enough
	}
	host, _, _ := net.SplitHostPort(m.Address)
	if !g.d.LocalMachines && !LocalHost(host) && ReachedLocal(nc) {
		_ = nc.Close()
		return nil, fmt.Errorf("%w: %s at %s reached this host's own address or link; Beacon opens no Telnet connection to its own host", ErrForbidden, m.Name, m.Address)
	}
	return nc, nil
}

// checkTelnet is Check connection on a Telnet device: Beacon opens the TCP connection, at its address or
// through its gateway, reads the first bytes the device sends (a banner, or its options), and closes it.
// It sends nothing.
func (g *Gate) checkTelnet(ctx context.Context, m store.Machine, who Actor, id string) (SSHCheckStatus, error) {
	nc, err := g.reachTelnet(ctx, m, who, id)
	switch {
	case errors.Is(err, ErrForbidden):
		return "", err
	case err != nil && m.Gateway != "": // the gateway's hop, each failure there named for it
		return gatewayCheck(ctx, err), nil
	case err != nil:
		return checkTimeout(ctx, err, SSHCheckUnreachable), nil
	}
	defer func() { _ = nc.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer stop()
	wait := time.Now().Add(telnetAnswerWait)
	if dl, ok := ctx.Deadline(); ok && dl.Before(wait) {
		wait = dl
	}
	_ = nc.SetReadDeadline(wait)
	n, err := nc.Read(make([]byte, 64))
	var ne net.Error
	switch {
	case n > 0:
		return SSHCheckReady, nil
	case ctx.Err() != nil:
		return SSHCheckTimedOut, nil
	case errors.As(err, &ne) && ne.Timeout():
		return SSHCheckTelnetSilent, nil
	}
	return SSHCheckTelnetClosed, nil
}

// telnetConn is a Telnet connection to a device: what it reads is the device's output, its options
// answered and taken out; what is typed is sent with send or sendHidden.
type telnetConn struct {
	nc      net.Conn
	mu      sync.Mutex // the codec: the reader and the typist share its options
	codec   telnetCodec
	wmu     sync.Mutex    // one write to the device at a time
	answers chan []byte   // never closed: the device may ask for more as the session ends
	done    chan struct{} // closed once the session has ended
	once    sync.Once
	secrets *telnetSecrets
	first   func() // called once, at the first bytes the device sends
	esc     int    // typed input is inside an escape sequence (1 after ESC, 2 after ESC [ or ESC O), not echoed
	raw     []byte
}

func newTelnetConn(nc net.Conn, cols, rows int, first func()) *telnetConn {
	c := &telnetConn{nc: nc, first: sync.OnceFunc(first), secrets: &telnetSecrets{}, answers: make(chan []byte, 64), done: make(chan struct{})}
	c.codec.cols, c.codec.rows = cols, rows
	go func() { // the codec's answers, apart from the reader, so that a device slow to read never stops it
		for {
			select {
			case b := <-c.answers:
				_ = c.write(b)
			case <-c.done:
				return
			}
		}
	}()
	return c
}

// close ends the answers' writer; the connection is its owner's to close.
func (c *telnetConn) close() { c.once.Do(func() { close(c.done) }) }

func (c *telnetConn) write(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.nc.Write(b)
	return err
}

// offer sends what Beacon asks of a device as the connection opens: echo and no go-ahead from it, and
// its terminal type and window size from Beacon.
func (c *telnetConn) offer() error {
	c.mu.Lock()
	b := c.codec.offer()
	c.mu.Unlock()
	return c.write(b)
}

// Read reads the device's output: its options are answered (queued, never waited for) and taken out,
// and what it printed tells the secrets where a password is typed.
func (c *telnetConn) Read(p []byte) (int, error) {
	for {
		if len(c.raw) < len(p) {
			c.raw = make([]byte, len(p))
		}
		n, err := c.nc.Read(c.raw[:len(p)])
		var data []byte
		if n > 0 {
			c.first()
			c.mu.Lock()
			var answer []byte
			data, answer = c.codec.feed(c.raw[:n], p[:0], nil)
			hides := c.codec.hidesInput()
			c.mu.Unlock()
			c.secrets.output(data, hides)
			if len(answer) > 0 {
				select {
				case c.answers <- answer:
				default: // a device that asks faster than it reads goes unanswered
				}
			}
		}
		if len(data) > 0 || err != nil {
			return len(data), err
		}
	}
}

// send sends what was typed, once show has shown what Beacon echoes of it: nothing while the device
// echoes. As a terminal that echoes locally does, Beacon shows the input before the device has it, so
// that the device's answer never comes before it; and who echoes is read then too: a device may answer a
// line by taking the echo over (to read a password next), which is about what is typed after the line.
func (c *telnetConn) send(p []byte, show func([]byte) error) error {
	remote := c.remoteEcho()
	shown := c.localEcho(p)
	if !remote && len(shown) > 0 {
		if err := show(shown); err != nil {
			return err
		}
	}
	return c.write(telnetInput(p))
}

// remoteEcho reports whether the device echoes what is typed now.
func (c *telnetConn) remoteEcho() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.codec.echoes()
}

// sendHidden sends what was typed at a password prompt: Beacon shows none of it, only the new line when
// it ends, for a device that does not echo.
func (c *telnetConn) sendHidden(p []byte, show func([]byte) error) error {
	if !c.remoteEcho() && bytes.ContainsAny(p, "\r\n") {
		if err := show([]byte("\r\n")); err != nil {
			return err
		}
	}
	return c.write(telnetInput(p))
}

// localEcho is what a terminal shows of what was typed, for a device that does not echo: the printable
// characters, a new line for Enter, a character erased for Backspace; neither control keys nor escape
// sequences (arrows and the like).
func (c *telnetConn) localEcho(p []byte) []byte {
	var out []byte
	for _, b := range p {
		switch {
		case c.esc == 1:
			c.esc = 0
			if b == '[' || b == 'O' {
				c.esc = 2
			}
		case c.esc == 2:
			if b >= 0x40 && b <= 0x7e {
				c.esc = 0
			}
		case b == 0x1b:
			c.esc = 1
		case b == '\r' || b == '\n':
			out = append(out, '\r', '\n')
		case b == 0x7f || b == 0x08:
			out = append(out, '\b', ' ', '\b')
		case b < 0x20:
		default:
			out = append(out, b)
		}
	}
	return out
}

// resize tells the device the terminal's new size, when it agreed to hear it (NAWS).
func (c *telnetConn) resize(cols, rows int) error {
	c.mu.Lock()
	b := c.codec.resize(cols, rows)
	c.mu.Unlock()
	return c.write(b)
}

// telnetInput is typed input as a device reads it: a byte of 255 doubled, and a carriage return not
// followed by a line feed sent as CR LF, the end of a line.
func telnetInput(p []byte) []byte {
	out := make([]byte, 0, len(p)+4)
	for i, b := range p {
		switch {
		case b == tnIAC:
			out = append(out, tnIAC, tnIAC)
		case b == '\r' && (i+1 == len(p) || p[i+1] != '\n'):
			out = append(out, '\r', '\n')
		default:
			out = append(out, b)
		}
	}
	return out
}

// optState is where an option stands on one side (RFC 1143, without the queue: Beacon never asks to
// turn an option off).
type optState uint8

const (
	optNo optState = iota
	optYes
	optWantYes // asked for, no answer yet
)

// Where the codec is in what the device sends.
const (
	tnData       uint8 = iota
	tnCommand          // after IAC
	tnOption           // after IAC WILL, WONT, DO or DONT
	tnSubOption        // after IAC SB
	tnSub              // inside a subnegotiation
	tnSubCommand       // after IAC inside a subnegotiation
)

// telnetCodec reads what a device sends: its data, and its commands, which it answers. us are the
// options on Beacon's side (the device asks with DO), him those on the device's (it offers with WILL).
type telnetCodec struct {
	state      uint8
	verb       byte
	cr         bool // the last data byte was a carriage return: a NUL after it is dropped
	sbOpt      byte
	sb         []byte
	us, him    [256]optState
	cols, rows int
	printed    bool // the device has printed text
	lateEcho   bool // the device took over the echo after it had printed text
}

// feed reads in, appending the device's data to data and Beacon's answers to answer.
func (c *telnetCodec) feed(in, data, answer []byte) ([]byte, []byte) {
	for i := 0; i < len(in); i++ {
		b := in[i]
		switch c.state {
		case tnData:
			switch {
			case b == tnIAC:
				c.state = tnCommand
			case c.cr && b == 0:
				c.cr = false
			default:
				data = append(data, b)
				c.cr = b == '\r'
				if b >= 0x20 && b != 0x7f {
					c.printed = true
				}
				if b == '\n' { // a line printed since it took the echo: not a prompt reading a secret
					c.lateEcho = false
				}
			}
		case tnCommand:
			c.state = tnData
			switch b {
			case tnIAC: // a data byte of 255
				data = append(data, tnIAC)
				c.cr = false
			case tnWILL, tnWONT, tnDO, tnDONT:
				c.verb, c.state = b, tnOption
			case tnSB:
				c.state = tnSubOption
			} // the other commands (NOP, GA, DM, BRK and the rest) ask nothing of a client
		case tnOption:
			c.state = tnData
			answer = c.negotiate(c.verb, b, answer)
		case tnSubOption:
			c.sbOpt, c.sb, c.state = b, c.sb[:0], tnSub
		case tnSub:
			if b == tnIAC {
				c.state = tnSubCommand
			} else if len(c.sb) < maxSubneg {
				c.sb = append(c.sb, b)
			}
		case tnSubCommand:
			switch b {
			case tnSE:
				c.state = tnData
				answer = c.subnegotiation(answer)
			case tnIAC:
				c.state = tnSub
				if len(c.sb) < maxSubneg {
					c.sb = append(c.sb, tnIAC)
				}
			default: // not the end of a subnegotiation: a command after all, read as one
				c.state = tnCommand
				i--
			}
		}
	}
	return data, answer
}

// negotiate answers the device's WILL, WONT, DO or DONT of opt: Beacon wants the device's echo and no
// go-ahead, gives its terminal type, window size and no go-ahead, and refuses the rest. It answers only a
// change, so that no exchange loops.
func (c *telnetCodec) negotiate(verb, opt byte, answer []byte) []byte {
	switch verb {
	case tnWILL:
		switch c.him[opt] {
		case optNo:
			if opt != optEcho && opt != optSGA {
				return append(answer, tnIAC, tnDONT, opt)
			}
			c.him[opt] = optYes
			answer = append(answer, tnIAC, tnDO, opt)
			c.took(opt)
		case optWantYes:
			c.him[opt] = optYes
			c.took(opt)
		}
	case tnWONT:
		switch c.him[opt] {
		case optYes:
			c.him[opt] = optNo
			answer = append(answer, tnIAC, tnDONT, opt)
			c.took(opt)
		case optWantYes:
			c.him[opt] = optNo
		}
	case tnDO:
		switch c.us[opt] {
		case optNo:
			if opt != optTTYPE && opt != optNAWS && opt != optSGA {
				return append(answer, tnIAC, tnWONT, opt)
			}
			c.us[opt] = optYes
			answer = append(answer, tnIAC, tnWILL, opt)
			if opt == optNAWS {
				answer = c.naws(answer)
			}
		case optWantYes:
			c.us[opt] = optYes
			if opt == optNAWS {
				answer = c.naws(answer)
			}
		}
	case tnDONT:
		switch c.us[opt] {
		case optYes:
			c.us[opt] = optNo
			answer = append(answer, tnIAC, tnWONT, opt)
		case optWantYes:
			c.us[opt] = optNo
		}
	}
	return answer
}

// took notes that the device's echo changed: taken over after it printed text, it may be to hide a
// password (hidesInput).
func (c *telnetCodec) took(opt byte) {
	if opt == optEcho {
		c.lateEcho = c.him[optEcho] == optYes && c.printed
	}
}

// echoes reports whether the device echoes what is typed.
func (c *telnetCodec) echoes() bool { return c.him[optEcho] == optYes }

// hidesInput reports whether the device, in line mode (it refused to suppress go-ahead), took over the
// echo after printing text and has printed no line since: what old devices do to read a password
// without showing it. A device that echoes for good prints lines, and hides nothing.
func (c *telnetCodec) hidesInput() bool {
	return c.lateEcho && c.him[optEcho] == optYes && c.him[optSGA] == optNo
}

// subnegotiation answers one the device ended: the terminal type, when it asks for it (Beacon offered
// it, so a request before the device's agreement is taken as one).
func (c *telnetCodec) subnegotiation(answer []byte) []byte {
	if c.sbOpt == optTTYPE && len(c.sb) > 0 && c.sb[0] == ttypeSend && c.us[optTTYPE] != optNo {
		answer = append(answer, tnIAC, tnSB, optTTYPE, ttypeIs)
		answer = append(answer, telnetTerm...)
		answer = append(answer, tnIAC, tnSE)
	}
	return answer
}

// offer is what Beacon asks as the connection opens, of what the device has not settled already: a
// device that offered its echo before the offer went out, as many do the moment they answer, has it on,
// and asking again would leave Beacon waiting for an answer that never comes (RFC 1143: nothing is said
// of an option already on), taking the device for one that does not echo.
func (c *telnetCodec) offer() []byte {
	var b []byte
	for _, opt := range []byte{optSGA, optEcho} {
		if c.him[opt] == optNo {
			c.him[opt] = optWantYes
			b = append(b, tnIAC, tnDO, opt)
		}
	}
	for _, opt := range []byte{optTTYPE, optNAWS} {
		if c.us[opt] == optNo {
			c.us[opt] = optWantYes
			b = append(b, tnIAC, tnWILL, opt)
		}
	}
	return b
}

// naws appends the window size subnegotiation, each byte of 255 in it doubled.
func (c *telnetCodec) naws(answer []byte) []byte {
	answer = append(answer, tnIAC, tnSB, optNAWS)
	for _, v := range []int{c.cols, c.rows} {
		for _, b := range []byte{byte(v >> 8), byte(v)} {
			answer = append(answer, b)
			if b == tnIAC {
				answer = append(answer, tnIAC)
			}
		}
	}
	return append(answer, tnIAC, tnSE)
}

// resize takes the terminal's new size, and returns what tells the device: nothing unless it agreed to
// NAWS.
func (c *telnetCodec) resize(cols, rows int) []byte {
	c.cols, c.rows = cols, rows
	if c.us[optNAWS] != optYes {
		return nil
	}
	return c.naws(nil)
}

// What a device prints when it reads a password, or a login name, at the end of what it printed last.
// Beacon looks for the word and a colon: a shell's prompt ($, #, >) is not one, whatever its host is
// called. The escapes are the Chinese words for password (two of them) and for login name (three).
var (
	passwordPrompt = regexp.MustCompile(`(?i)(\bpass|\bsecret|\bpin\b|\x{5BC6}\x{7801}|\x{53E3}\x{4EE4})[^\r\n]{0,80}[:\x{FF1A}]\s*\**\s*$`)
	loginPrompt    = regexp.MustCompile(`(?i)(\blogin|\buser\s*name|\buser|\x{7528}\x{6237}\x{540D}|\x{5E10}\x{53F7}|\x{8D26}\x{53F7})[^\r\n:\x{FF1A}]{0,20}[:\x{FF1A}]\s*$`)
)

// Bounds of what the secrets keep: the device's last line, and one hidden line (longer is no password,
// and the rest of it is typed as any other line).
const (
	maxPromptTail = 256
	maxHiddenLine = 1 << 10
)

// telnetSecrets tells, line by line, whether what is typed is a secret: when a line starts, the device's
// last line is a password prompt, the line before was entered at a login prompt and the device has
// printed nothing since (a name and a password pasted together), or a device in line mode took over the
// echo to hide it (telnetCodec.hidesInput). The line stays hidden until Enter.
type telnetSecrets struct {
	mu         sync.Mutex
	tail       []byte // what the device printed since its last line ended
	toggled    bool   // the device hides what is typed (hidesInput)
	afterLogin bool   // a line was entered at a login prompt, and the device has printed no text since
	midLine    bool   // a line is being typed; false: the next byte starts one
	loginLine  bool   // the line being typed started at a login prompt
	hiding     bool   // the line being typed is hidden
	hidden     int    // how much of it
}

// output takes what the device printed, and whether it hides what is typed.
func (s *telnetSecrets) output(data []byte, toggled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.toggled = toggled
	for _, b := range data {
		if b == '\r' || b == '\n' {
			s.tail = s.tail[:0]
			continue
		}
		if b >= 0x20 && b != 0x7f {
			s.afterLogin = false
		}
		if len(s.tail) >= maxPromptTail {
			s.tail = append(s.tail[:0], s.tail[maxPromptTail/2:]...)
		}
		s.tail = append(s.tail, b)
	}
}

// next takes what was typed, p, and says how much of it, n (to the end of its first line, Enter
// included), is hidden or not.
func (s *telnetSecrets) next(p []byte) (n int, hidden bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.midLine {
		s.midLine = true
		prompt := escapes.ReplaceAllString(string(s.tail), "")
		s.loginLine = loginPrompt.MatchString(prompt)
		if s.toggled || s.afterLogin || passwordPrompt.MatchString(prompt) {
			s.hiding, s.hidden = true, 0
		}
		s.afterLogin = false
	}
	n, entered := len(p), false
	if i := bytes.IndexAny(p, "\r\n"); i >= 0 {
		n, entered = i+1, true
		if p[i] == '\r' && i+1 < len(p) && p[i+1] == '\n' { // CR LF is one Enter
			n++
		}
	}
	if s.hiding && s.hidden >= maxHiddenLine {
		s.hiding = false
	}
	if s.hiding && s.hidden+n > maxHiddenLine {
		n, entered = maxHiddenLine-s.hidden, false
	}
	hidden = s.hiding
	if hidden {
		s.hidden += n
	}
	if entered {
		if !hidden && s.loginLine {
			s.afterLogin = true
		}
		s.midLine, s.hiding, s.loginLine = false, false, false
		s.tail = s.tail[:0] // the next line goes by what the device prints after this one
	}
	return n, hidden
}
