package sshgate

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/ports"
)

// telnetPassword is what the test devices take as a password, which no recording may hold.
const telnetPassword = "s3cret-Pa55"

// telnetDevice is a Telnet device for the tests. As a router (mode router) it offers to echo and to
// suppress go-ahead, asks for the terminal type and the window size, asks for a name (echoed) and a
// password (not echoed), then answers commands at a prompt. As an old device in line mode (mode line) it
// refuses every option, leaves the echo to the client and takes it over only while it reads a token,
// at a prompt Beacon cannot read as a password's. A silent device takes the connection and says nothing;
// a closing one closes it at once. An open device asks for no login; one without a prompt (noprompt)
// signs in and then shows none. At its prompt a device shows its version, its configuration with the
// password in it (show running-config), a long listing behind a pager (show long, --More--), and
// answers nothing to hang.
type telnetDevice struct {
	addr  string
	mode  string
	mu    sync.Mutex
	ttype string
	naws  []string // each window size it was told, COLSxROWS
	got   []string // each line it read
}

func newTelnetDevice(t *testing.T, mode string) *telnetDevice {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	d := &telnetDevice{addr: ln.Addr().String(), mode: mode}
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go d.serve(nc)
		}
	}()
	return d
}

func (d *telnetDevice) lines() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.got)
}

func (d *telnetDevice) sizes() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.naws)
}

func (d *telnetDevice) serve(nc net.Conn) {
	defer func() { _ = nc.Close() }()
	switch d.mode {
	case "silent":
		_, _ = io.Copy(io.Discard, nc)
		return
	case "close":
		return
	}
	line := d.mode == "line"
	c := &deviceConn{nc: nc, d: d, r: bufio.NewReader(nc), pending: -1}
	if d.mode == "open" {
		c.send(tnIAC, tnWILL, optEcho, tnIAC, tnWILL, optSGA)
		c.say("\r\nWelcome, nobody asked\r\n")
		d.shell(c, "\r\nswitch-1> ", true)
		return
	}
	if line {
		c.say("\r\nold-box\r\nlogin: ")
	} else {
		c.send(tnIAC, tnWILL, optEcho, tnIAC, tnWILL, optSGA, tnIAC, tnDO, optTTYPE, tnIAC, tnDO, optNAWS)
		c.say("\r\nUser Access Verification\r\n\r\nUsername: ")
	}
	name, ok := c.line(!line)
	if !ok {
		return
	}
	if line {
		c.willEcho = true
		c.send(tnIAC, tnWILL, optEcho) // it echoes now: nothing
		c.say("Token: ")
	} else {
		c.say("\r\nPassword: ")
	}
	secret, ok := c.line(false)
	if !ok {
		return
	}
	if line {
		c.willEcho = false
		c.send(tnIAC, tnWONT, optEcho)
	}
	if name != "admin" || secret != telnetPassword {
		c.say("\r\n% Login invalid\r\n")
		return
	}
	switch {
	case d.mode == "noprompt":
		c.say("\r\nWelcome\r\n")
		_, _ = io.Copy(io.Discard, nc)
	case line:
		d.shell(c, "\r\nold-box$ ", false)
	default:
		d.shell(c, "\r\nswitch-1# ", true)
	}
}

// shell answers commands at prompt until the client leaves, echoing what is typed when echo.
func (d *telnetDevice) shell(c *deviceConn, prompt string, echo bool) {
	for {
		c.say(prompt)
		cmd, ok := c.line(echo)
		if !ok {
			return
		}
		switch cmd {
		case "":
		case "show version":
			c.say("\r\nBeacon test switch 1.0\r\nUptime 3 days")
		case "show running-config":
			c.say("\r\nhostname switch-1\r\nusername admin password 0 " + telnetPassword + "\r\nend")
		case "show long":
			c.say("\r\nline 1\r\nline 2\r\n --More-- ")
			if b, ok := c.next(); !ok || b != ' ' {
				return
			}
			c.say("\b\b\b\b\b\b\b\b\b\b          \b\b\b\b\b\b\b\b\b\bline 3")
		case "hang":
			if _, ok := c.line(false); !ok {
				return
			}
		case "exit":
			c.say("\r\nbye\r\n")
			return
		default:
			c.say("\r\n% Unknown command: " + cmd)
		}
	}
}

// deviceConn is a test device's side of one connection.
type deviceConn struct {
	nc       net.Conn
	d        *telnetDevice
	r        *bufio.Reader
	pending  int  // a data byte read ahead; -1 none
	willEcho bool // a device in line mode said it echoes
}

func (c *deviceConn) send(b ...byte) { _, _ = c.nc.Write(b) }
func (c *deviceConn) say(s string)   { _, _ = c.nc.Write([]byte(s)) }

// next is the next data byte the client sent, its commands taken on the way.
func (c *deviceConn) next() (byte, bool) {
	if c.pending >= 0 {
		b := byte(c.pending)
		c.pending = -1
		return b, true
	}
	for {
		b, err := c.r.ReadByte()
		if err != nil {
			return 0, false
		}
		if b != tnIAC {
			return b, true
		}
		cmd, err := c.r.ReadByte()
		if err != nil {
			return 0, false
		}
		switch cmd {
		case tnIAC:
			return tnIAC, true
		case tnWILL, tnWONT, tnDO, tnDONT:
			opt, err := c.r.ReadByte()
			if err != nil {
				return 0, false
			}
			c.option(cmd, opt)
		case tnSB:
			opt, err := c.r.ReadByte()
			if err != nil {
				return 0, false
			}
			var data []byte
			for {
				x, err := c.r.ReadByte()
				if err != nil {
					return 0, false
				}
				if x == tnIAC {
					y, err := c.r.ReadByte()
					if err != nil {
						return 0, false
					}
					if y == tnSE {
						break
					}
					x = y
				}
				data = append(data, x)
			}
			c.d.mu.Lock()
			switch {
			case opt == optTTYPE && len(data) > 0 && data[0] == ttypeIs:
				c.d.ttype = string(data[1:])
			case opt == optNAWS && len(data) == 4:
				c.d.naws = append(c.d.naws, fmt.Sprintf("%dx%d", int(data[0])<<8|int(data[1]), int(data[2])<<8|int(data[3])))
			}
			c.d.mu.Unlock()
		}
	}
}

// option answers what the client asks: a router has offered what it agrees to already, and asks for the
// terminal type once the client offers it; a device in line mode refuses all but the answer to its own
// offer to echo.
func (c *deviceConn) option(cmd, opt byte) {
	line := c.d.mode == "line"
	switch {
	case !line && cmd == tnWILL && opt == optTTYPE:
		c.send(tnIAC, tnSB, optTTYPE, ttypeSend, tnIAC, tnSE)
	case line && cmd == tnDO && opt == optEcho && c.willEcho:
	case line && cmd == tnDO:
		c.send(tnIAC, tnWONT, opt)
	case line && cmd == tnWILL:
		c.send(tnIAC, tnDONT, opt)
	}
}

// line reads a line the client entered, echoing what is typed when echo: CR LF, CR NUL or LF ends it;
// Ctrl-U erases it.
func (c *deviceConn) line(echo bool) (string, bool) {
	var b []byte
	for {
		x, ok := c.next()
		if !ok {
			return "", false
		}
		switch x {
		case '\r', '\n':
			if x == '\r' {
				if y, ok := c.next(); ok && y != '\n' && y != 0 {
					c.pending = int(y)
				}
			}
			s := string(b)
			c.d.mu.Lock()
			c.d.got = append(c.d.got, s)
			c.d.mu.Unlock()
			return s, true
		case 0x15:
			b = b[:0]
		case 0x05:
		case 0x7f, 0x08:
			if len(b) > 0 {
				b = b[:len(b)-1]
			}
		default:
			b = append(b, x)
			if echo {
				c.send(x)
			}
		}
	}
}

// telnetTab is a browser terminal's tab on a Telnet device, as the console's WebSocket drives one.
type telnetTab struct {
	start  ShellStart
	events chan ShellEvent
	mu     sync.Mutex
	out    bytes.Buffer
	done   chan telnetEnded
}

type telnetEnded struct {
	tr  Transcript
	err error
}

// openTelnet opens a terminal on machine for who, failing the test unless it starts.
func (e *env) openTelnet(t *testing.T, who Actor, machine string) *telnetTab {
	t.Helper()
	tb, err := e.tryTelnet(who, machine)
	if err != nil {
		t.Fatalf("the Telnet session did not start: %v", err)
	}
	return tb
}

// tryTelnet opens a terminal on machine for who, or says why it did not start.
func (e *env) tryTelnet(who Actor, machine string) (*telnetTab, error) {
	tb := &telnetTab{events: make(chan ShellEvent, 16), done: make(chan telnetEnded, 1)}
	started := make(chan ShellStart, 1)
	go func() {
		tr, err := e.g.InteractiveShell(context.Background(), who, machine, ShellIO{Cols: 80, Rows: 24,
			Started: func(s ShellStart) { started <- s },
			Output: func(p []byte) error {
				tb.mu.Lock()
				defer tb.mu.Unlock()
				tb.out.Write(p)
				return nil
			},
			Events: tb.events})
		tb.done <- telnetEnded{tr, err}
	}()
	select {
	case tb.start = <-started:
		return tb, nil
	case r := <-tb.done:
		return nil, r.err
	case <-time.After(testWait):
		return nil, errors.New("timed out")
	}
}

func (tb *telnetTab) output() string {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	return tb.out.String()
}

func (tb *telnetTab) typ(s string) { tb.events <- ShellEvent{Input: []byte(s)} }

// wait waits until the terminal shows part.
func (tb *telnetTab) wait(t *testing.T, part string) {
	t.Helper()
	deadline := time.Now().Add(testWait)
	for !strings.Contains(tb.output(), part) {
		if time.Now().After(deadline) {
			t.Fatalf("the terminal did not show %q: %q", part, tb.output())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ended waits for the session to end.
func (tb *telnetTab) ended(t *testing.T) (Transcript, error) {
	t.Helper()
	select {
	case r := <-tb.done:
		return r.tr, r.err
	case <-time.After(testWait):
		t.Fatal("the Telnet session did not end")
	}
	return Transcript{}, nil
}

// logIn signs in to the test device at its prompts.
func (tb *telnetTab) logIn(t *testing.T, secretPrompt, prompt string) {
	t.Helper()
	tb.wait(t, "login: ")
	tb.typ("admin\r")
	tb.wait(t, secretPrompt)
	tb.typ(telnetPassword + "\r")
	tb.wait(t, prompt)
}

// telnetPeople is a test channel with consoleAlice, an owner, and consoleBob, an operator.
func telnetPeople(t *testing.T) *env {
	t.Helper()
	e := setup(t)
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	inv, _, _ := e.st.CreateInvitation("operator", "", store.LinkMaker{Name: "alice", Key: "user:alice"})
	if _, err := e.st.Join(inv, "bob", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	return e
}

// noSecretIn fails the test when a file under dir holds the password.
func noSecretIn(t *testing.T, dir string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // a file vanishing under the walk holds nothing
		}
		if b, err := os.ReadFile(path); err == nil && bytes.Contains(b, []byte(telnetPassword)) {
			t.Errorf("%s holds the password", path)
		}
		return nil
	})
}

var (
	consoleAlice = Actor{Name: "alice", Via: "console", Key: "user:alice"}
	consoleBob   = Actor{Name: "bob", Via: "console", Key: "user:bob"}
)

// TestTelnetSession: an owner adds a Telnet device (port 23 by default, no host key, nothing to set up)
// and a person opens it in the browser terminal. Beacon negotiates the terminal type and the window
// size, sent again on a resize; the person signs in at the device's prompts; the password reaches the
// device but neither the recording nor the transcript nor any record; the lines entered are the
// transcript and the command records, as typed; the audit log and the chat hear of the session.
func TestTelnetSession(t *testing.T) {
	t.Parallel()
	e := telnetPeople(t)
	ctx := context.Background()
	dev := newTelnetDevice(t, "router")
	e.routes(map[string]route{"switch-1.example.net:23": {to: dev.addr}})
	ops := e.token(t, "ops", store.AllAccess())
	a, err := e.g.Add(ctx, ops, MachineInput{Name: "switch-1", Address: "switch-1.example.net", Protocol: "Telnet", Note: "core switch"})
	if err != nil {
		t.Fatal(err)
	}
	if v := a.Machine; v.Protocol != store.ProtocolTelnet || v.Address != "switch-1.example.net:23" || v.HostKey != "" || a.Setup != "" || a.TrustedUserCAKey != "" || v.Platform != store.PlatformOther {
		t.Errorf("a Telnet device as added: %+v", a)
	}
	if !strings.Contains(e.bot.all(), "added Telnet device switch-1 (switch-1.example.net:23)") {
		t.Errorf("the chat: %q", e.bot.all())
	}
	if d, err := e.g.Detail(consoleAlice, "switch-1", "beacon.example.com:17002"); err != nil || !strings.Contains(d.SSHConfig, "User switch-1") || d.Setup != "" || d.Machine.Protocol != "telnet" {
		t.Errorf("a Telnet device's page has the ssh configuration for its shell and no setup: %+v %v", d, err)
	}
	tb := e.openTelnet(t, consoleAlice, "switch-1")
	if tb.start.Protocol != "telnet" || tb.start.Machine != "switch-1" || tb.start.ID == "" {
		t.Errorf("the terminal's start: %+v", tb.start)
	}
	tb.wait(t, "Username: ")
	tb.typ("admin\r")
	tb.wait(t, "Password: ")
	tb.typ(telnetPassword[:4])
	tb.typ(telnetPassword[4:] + "\r")
	tb.wait(t, "switch-1# ")
	tb.events <- ShellEvent{Resize: true, Cols: 132, Rows: 43}
	waitFor(t, "the window size on the device", func() bool { return slices.Contains(dev.sizes(), "132x43") })
	tb.typ("show version\r")
	tb.wait(t, "Uptime 3 days")
	tb.typ("show clock\r")
	tb.wait(t, "% Unknown command: show clock")
	tb.typ("exit\r")
	tr, err := tb.ended(t)
	if err != nil {
		t.Fatalf("the session: %v", err)
	}
	if tr.Protocol != store.ProtocolTelnet || tr.Kind != "shell" || tr.Via != "console" || tr.Machine != "switch-1" || tr.Agent != "alice" {
		t.Errorf("the record: %+v", tr.SessionRecord)
	}
	if strings.Contains(tb.output(), telnetPassword) {
		t.Error("the terminal showed the password")
	}

	dev.mu.Lock()
	ttype, sizes := dev.ttype, slices.Clone(dev.naws)
	dev.mu.Unlock()
	if ttype != "xterm-256color" || len(sizes) < 2 || sizes[0] != "80x24" {
		t.Errorf("the device was told the terminal %q and the sizes %v", ttype, sizes)
	}
	if got := dev.lines(); !slices.Equal(got, []string{"admin", telnetPassword, "show version", "show clock", "exit"}) {
		t.Errorf("the device read %q", got)
	}

	p, _ := e.st.AccountPrincipal("alice")
	rc, err := e.g.RecordingFor(p, tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	cast, _ := io.ReadAll(rc)
	_ = rc.Close()
	for _, want := range []string{"switch-1 over Telnet", "show version", "Uptime 3 days", `"r","132x43"`} {
		if !strings.Contains(string(cast), want) {
			t.Errorf("the recording has no %q", want)
		}
	}
	if strings.Contains(string(cast), telnetPassword) || strings.Contains(string(cast), "s3cr") || strings.Contains(string(cast), `,"i",`) {
		t.Error("the recording holds the password, or what was typed")
	}

	full, err := e.g.Session(tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, c := range full.Commands {
		lines = append(lines, c.Command)
		if c.Exit != nil {
			t.Errorf("a line has an exit status: %+v", c)
		}
	}
	if !slices.Equal(lines, []string{"admin", "show version", "show clock", "exit"}) || full.Commands[1].Output != "Beacon test switch 1.0\nUptime 3 days" {
		t.Errorf("the transcript: %+v", full.Commands)
	}
	if full.Commands[0].Output != "Password:" {
		t.Errorf("what followed the name: %q", full.Commands[0].Output)
	}
	recs, _, err := e.st.CommandRecords(store.RecordFilter{Machine: "switch-1"})
	if err != nil {
		t.Fatal(err)
	}
	var recorded []string
	for _, r := range recs {
		recorded = append(recorded, r.Command)
		if r.Session != tr.ID {
			t.Errorf("a record of another session: %+v", r)
		}
	}
	slices.Sort(recorded)
	if !slices.Equal(recorded, []string{"admin", "exit", "show clock", "show version"}) {
		t.Errorf("the command records: %q", recorded)
	}
	noSecretIn(t, e.dir)
	noSecretIn(t, filepath.Dir(e.dbPath))

	var audited bool
	for _, en := range e.st.AuditLog(100) {
		if en.Action == "telnet_shell" && en.Target == "switch-1" && en.Actor == "alice" {
			audited = true
		}
		if strings.Contains(en.Detail, telnetPassword) {
			t.Errorf("the audit log holds the password: %+v", en)
		}
	}
	if !audited {
		t.Error("the session is not in the audit log as telnet_shell")
	}
	e.g.echo.flush(ctx, true)
	if !strings.Contains(e.bot.all(), "used Telnet for under a minute, 4 lines entered") {
		t.Errorf("the chat: %q", e.bot.all())
	}
}

// TestTelnetLineMode: an old device in line mode leaves the echo to Beacon, which echoes what is typed
// in the terminal and its recording; it takes the echo over to read a token at a prompt that names no
// password, and Beacon hides that line as well.
func TestTelnetLineMode(t *testing.T) {
	t.Parallel()
	e := telnetPeople(t)
	dev := newTelnetDevice(t, "line")
	e.routes(map[string]route{"old-box.example.net:23": {to: dev.addr}})
	if _, err := e.g.Add(context.Background(), Actor{Name: "root", Via: "cli"}, MachineInput{Name: "old-box", Address: "old-box.example.net", Protocol: "telnet"}); err != nil {
		t.Fatal(err)
	}
	tb := e.openTelnet(t, consoleAlice, "old-box")
	tb.logIn(t, "Token: ", "old-box$ ")
	tb.typ("show version\r")
	tb.wait(t, "Uptime 3 days")
	tb.typ("exit\r")
	tr, err := tb.ended(t)
	if err != nil {
		t.Fatal(err)
	}
	out := tb.output()
	if !strings.Contains(out, "login: admin\r\n") || !strings.Contains(out, "old-box$ show version\r\n") || strings.Contains(out, telnetPassword) {
		t.Errorf("Beacon's echo: %q", out)
	}
	if got := dev.lines(); !slices.Equal(got, []string{"admin", telnetPassword, "show version", "exit"}) {
		t.Errorf("the device read %q", got)
	}
	full, _ := e.g.Session(tr.ID)
	if len(full.Commands) != 3 || full.Commands[1].Command != "show version" {
		t.Errorf("the transcript: %+v", full.Commands)
	}
	noSecretIn(t, e.dir)
}

// TestTelnetTerminateRecheck: a session on a Telnet device is ended by a person, and closed by Recheck
// once its person's access is gone, as an SSH browser session is.
func TestTelnetTerminateRecheck(t *testing.T) {
	t.Parallel()
	e := telnetPeople(t)
	ctx := context.Background()
	dev := newTelnetDevice(t, "router")
	e.routes(map[string]route{"switch-1.example.net:23": {to: dev.addr}})
	if _, err := e.g.Add(ctx, consoleAlice, MachineInput{Name: "switch-1", Address: "switch-1.example.net", Protocol: "telnet", Critical: true}); err != nil {
		t.Fatal(err)
	}
	_, rule, err := e.st.SaveAccessRule(store.AccessRule{Name: "switches", Subjects: []store.Subject{{Kind: store.SubjectPerson, Name: "bob"}},
		Machines: store.MachineSelector{Names: []string{"switch-1"}}}, 0, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DeleteAccessRule(store.EveryoneRuleID, "alice", "test", nil); err != nil { // the rule naming switch-1 is bob's only
		t.Fatal(err)
	}

	tb := e.openTelnet(t, consoleBob, "switch-1")
	tb.wait(t, "Username: ")
	tb.typ("admin\r")
	tb.wait(t, "Password: ")
	tb.typ(telnetPassword + "\r")
	tb.wait(t, "switch-1# ")
	id := tb.start.ID
	tb.typ("show version\r")
	tb.wait(t, "Uptime 3 days")
	if err := e.g.Terminate(ctx, consoleAlice, id, "maintenance starts"); err != nil {
		t.Fatal(err)
	}
	if tr, err := tb.ended(t); !errors.Is(err, ErrTerminated) || tr.Stopped != store.StoppedTerminated || tr.StoppedBy != "alice" {
		t.Errorf("a session ended by a person: %+v %v", tr.SessionRecord, err)
	}

	tb = e.openTelnet(t, consoleBob, "switch-1")
	tb.wait(t, "Username: ")
	if _, err := e.st.DeleteAccessRule(rule.ID, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if n := e.g.Recheck(); n != 1 {
		t.Errorf("Recheck closed %d", n)
	}
	if _, err := tb.ended(t); !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrDenied) {
		t.Errorf("a session whose access ended: %v", err)
	}
	if _, err := e.tryTelnet(consoleBob, "switch-1"); err == nil {
		t.Error("a person without access opened a session")
	}

	tb = e.openTelnet(t, consoleAlice, "switch-1")
	tb.wait(t, "Username: ")
	if err := e.g.SetPaused(ctx, consoleAlice, true); err != nil {
		t.Fatal(err)
	}
	if _, err := tb.ended(t); err == nil {
		t.Error("the pause switch left a Telnet session open")
	}
	if _, err := e.tryTelnet(consoleAlice, "switch-1"); !errors.Is(err, ErrPaused) {
		t.Errorf("a Telnet session while paused: %v", err)
	}
}

// TestTelnetThroughGateway: a Telnet device in a network Beacon cannot reach goes through a gateway: the
// TCP connection leaves from the gateway, through its direct-tcpip channel, with Beacon's certificate
// for the gateway's hop; the session names the gateway; Check connection goes the same way. A Telnet
// device is nobody's gateway.
func TestTelnetThroughGateway(t *testing.T) {
	t.Parallel()
	n := newGatewayNet(t)
	e := n.e
	ctx := context.Background()
	dev := newTelnetDevice(t, "router")
	n.gw.route("10.0.0.20:23", dev.addr)
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	a, err := e.g.Add(ctx, n.ops, MachineInput{Name: "switch-9", Address: "10.0.0.20", Gateway: "edge-gw", Protocol: "telnet"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Machine.Gateway != "edge-gw" || a.Machine.Address != "10.0.0.20:23" {
		t.Errorf("a Telnet device behind a gateway: %+v", a.Machine)
	}
	if c, err := e.g.CheckSSH(ctx, consoleAlice, "switch-9", "", ""); err != nil || c.Status != SSHCheckReady || c.Route != "gateway" {
		t.Errorf("Check connection through the gateway: %+v %v", c, err)
	}
	tb := e.openTelnet(t, consoleAlice, "switch-9")
	tb.wait(t, "Username: ")
	tb.typ("admin\r")
	tb.wait(t, "Password: ")
	tb.typ(telnetPassword + "\r")
	tb.wait(t, "switch-1# ")
	tb.typ("exit\r")
	tr, err := tb.ended(t)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Gateway != "edge-gw" || tr.Protocol != store.ProtocolTelnet {
		t.Errorf("the session's record: %+v", tr.SessionRecord)
	}
	if f := n.gw.forwards(); len(f) < 2 || f[len(f)-1] != "10.0.0.20:23" {
		t.Errorf("the gateway forwarded to %v", f)
	}
	if ids := n.gw.ids(); !strings.Contains(ids, "to switch-9 (10.0.0.20:23) for alice via console") {
		t.Errorf("the gateway's certificates: %s", ids)
	}
	if _, err := e.g.Add(ctx, n.ops, MachineInput{Name: "switch-0", Address: "192.0.2.50", Protocol: "telnet"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.Add(ctx, n.ops, MachineInput{Name: "db-9", Address: "10.0.0.30", Gateway: "switch-0"}); !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "Telnet device") {
		t.Errorf("a machine through a Telnet device: %v", err)
	}
	noSecretIn(t, e.dir)
}

// TestTelnetRefused: a Telnet device has a shell and no files. The file tools, the file manager, sending
// a file, setting it up, ssh with a command, sftp and a forwarded port refuse it with a stable error that
// says what works there; a file sent to a group passes it by. A device behind NAT, a machine through a
// Telnet device and a name that turns out to be Beacon's own host are refused.
func TestTelnetRefused(t *testing.T) {
	t.Parallel()
	e := telnetPeople(t)
	ctx := context.Background()
	dev := newTelnetDevice(t, "router")
	e.routes(map[string]route{"switch-1.example.net:23": {to: dev.addr}, "sneaky.example.net:23": {to: dev.addr, local: true}})
	if _, err := e.g.Add(ctx, consoleAlice, MachineInput{Name: "switch-1", Address: "switch-1.example.net", Protocol: "telnet"}); err != nil {
		t.Fatal(err)
	}
	agent := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrTelnet) || !strings.Contains(err.Error(), "switch-1") || !strings.Contains(err.Error(), "run_command") {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err := e.g.ReadFile(ctx, agent, "switch-1", "/etc/motd", 0, 0)
	refused("read_file", err)
	_, err = e.g.WriteFile(ctx, agent, "switch-1", "/tmp/x", "x")
	refused("write_file", err)
	_, err = e.g.EditFile(ctx, agent, "switch-1", EditInput{Path: "/tmp/x", OldString: "a", NewString: "b"})
	refused("edit_file", err)
	_, err = e.g.SearchFiles(ctx, agent, "switch-1", SearchInput{Directory: "/etc", Query: "x"})
	refused("search_files", err)
	_, err = e.g.ListFiles(ctx, consoleAlice, "switch-1", "", "", "/")
	refused("the file manager", err)
	_, err = e.g.SetupMachine(ctx, consoleAlice, "switch-1", SetupInput{Username: "root", Password: "x"})
	refused("setting it up", err)
	if _, err := e.g.Run(ctx, agent, "switch-1", RunInput{Command: "show version", Cwd: "/tmp"}); !errors.Is(err, ErrBadInput) {
		t.Errorf("a command with a working directory: %v", err)
	}

	_, stderr, code := e.run(t, "switch-1", "show version")
	if code != 1 || !strings.Contains(stderr, "Telnet device") || !strings.Contains(stderr, "run_command") {
		t.Errorf("ssh with a command: %d %q", code, stderr)
	}
	cl, err := e.client(t, "switch-1", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	stderrPipe, _ := s.StderrPipe()
	_ = s.RequestSubsystem("sftp")
	if b, _ := io.ReadAll(stderrPipe); !strings.Contains(string(b), "Telnet device") {
		t.Errorf("sftp: %q", b)
	}
	if _, err := cl.Dial("tcp", "10.0.0.1:80"); err == nil || !strings.Contains(err.Error(), "Telnet device") {
		t.Errorf("a forwarded port: %v", err)
	}
	if len(dev.lines()) != 0 {
		t.Errorf("a refused request reached the device: %q", dev.lines())
	}

	g, err := e.st.SaveMachineGroup(store.MachineGroup{Name: "Network"}, "alice", "test")
	if err != nil {
		t.Fatal(err)
	}
	sw := []string{g.ID}
	if _, _, err := e.st.PatchMachineMetadata("switch-1", store.MachineMetadataUpdate{Groups: &sw}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if got, err := e.g.jobMachines(mustPrincipal(t, e, "alice"), JobInput{Groups: []string{g.ID}}); err != nil || !slices.Equal(got, []string{"switch-1"}) {
		t.Errorf("a job on a group of Telnet devices: %v %v", got, err)
	}
	if _, err := e.g.jobMachines(mustPrincipal(t, e, "alice"), JobInput{Groups: []string{g.ID}, files: true}); !errors.Is(err, ErrBadInput) {
		t.Errorf("a file sent to a group of Telnet devices alone: %v", err)
	}
	j, err := e.g.SendFile(ctx, consoleAlice, SendFileInput{Name: "x", Path: "/tmp/x", Machines: []string{"switch-1"}}, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if j, err = e.g.WaitJob(ctx, mustPrincipal(t, e, "alice"), j.ID, testWait); err != nil || j.Results[0].State != "refused" || j.Results[0].Code != "machine.telnet" {
		t.Errorf("a file sent to a Telnet device: %+v %v", j.Results, err)
	}

	if _, err := e.g.Add(ctx, consoleAlice, MachineInput{Name: "nat-sw", Address: store.ConnectorAddress, Protocol: "telnet"}); !errors.Is(err, ErrBadInput) {
		t.Errorf("a Telnet device behind NAT: %v", err)
	}
	if _, err := e.g.Add(ctx, consoleAlice, MachineInput{Name: "odd", Address: "192.0.2.40", Protocol: "rdp"}); !errors.Is(err, ErrBadInput) {
		t.Errorf("a protocol of neither kind: %v", err)
	}
	if _, err := e.g.Add(ctx, consoleAlice, MachineInput{Name: "loop", Address: "127.0.0.1", Protocol: "telnet"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("a Telnet device on Beacon's own host, by a person: %v", err)
	}
	if _, err := e.g.Add(ctx, consoleAlice, MachineInput{Name: "sneaky", Address: "sneaky.example.net", Protocol: "telnet"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.tryTelnet(consoleAlice, "sneaky"); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "own address") {
		t.Errorf("a name that reaches Beacon's own host: %v", err)
	}
}

func mustPrincipal(t *testing.T, e *env, name string) store.Principal {
	t.Helper()
	p, ok := e.st.AccountPrincipal(name)
	if !ok {
		t.Fatalf("no principal %s", name)
	}
	return p
}

// TestTelnetCheck: Check connection opens the connection and reads the device's first bytes: ready when
// it answers, telnet_silent when it says nothing, telnet_closed when it closes at once, unreachable when
// nothing listens.
func TestTelnetCheck(t *testing.T) { // not beside others: it changes a time all share
	e := telnetPeople(t)
	ctx := context.Background()
	wait := telnetAnswerWait
	telnetAnswerWait = 300 * time.Millisecond
	t.Cleanup(func() { telnetAnswerWait = wait })
	for _, c := range []struct {
		name, mode string
		want       SSHCheckStatus
	}{{"answers", "router", SSHCheckReady}, {"silent", "silent", SSHCheckTelnetSilent}, {"closes", "close", SSHCheckTelnetClosed}, {"gone", "", SSHCheckUnreachable}} {
		addr := ports.Refusing(t)
		if c.mode != "" {
			addr = newTelnetDevice(t, c.mode).addr
		}
		if _, err := e.g.Add(ctx, Actor{Name: "root", Via: "cli"}, MachineInput{Name: c.name, Address: addr, Protocol: "telnet"}); err != nil {
			t.Fatal(err)
		}
		got, err := e.g.CheckSSH(ctx, consoleAlice, c.name, "", "")
		if err != nil || got.Status != c.want || got.Route != "direct" {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
	e.g.echo.flush(ctx, true)
	if !strings.Contains(e.bot.all(), "reached the Telnet device, which answered") || !strings.Contains(e.bot.all(), "could not reach the Telnet device") {
		t.Errorf("the chat: %q", e.bot.all())
	}
}

// TestTelnetAnswerIsACheck: a device that sends anything in a session has passed a check, as Check
// connection has it, for a person at its terminal and for an agent's command; one that says nothing has not.
func TestTelnetAnswerIsACheck(t *testing.T) {
	t.Parallel()
	e := telnetPeople(t)
	for _, c := range []struct {
		name, mode string
		want       SSHCheckStatus
	}{{"answers", "router", SSHCheckReady}, {"silent", "silent", SSHCheckTimedOut}} {
		if _, err := e.g.Add(t.Context(), Actor{Name: "root", Via: "cli"}, MachineInput{Name: c.name, Address: newTelnetDevice(t, c.mode).addr, Protocol: "telnet"}); err != nil {
			t.Fatal(err)
		}
		m, _ := e.st.Machine(c.name)
		if _, _, err := e.st.SetMachineConnectivity(m.Name, m.Registration(), m.User, string(SSHCheckTimedOut), time.Now()); err != nil {
			t.Fatal(err)
		}
		tb := e.openTelnet(t, consoleAlice, c.name)
		if c.want == SSHCheckReady {
			tb.wait(t, "Username: ")
		}
		if got := connectivity(t, e)[c.name]; got == nil || got.Status != c.want {
			t.Errorf("%s: %+v, want %s", c.name, got, c.want)
		}
		close(tb.events) // the person leaves, and the recording's file is closed before the test's folder goes
		_, _ = tb.ended(t)
	}
}

// TestTelnetSecrets: a line is hidden when it starts at a password prompt, in English or Chinese, with
// or without stars; after a login prompt before the device printed anything more (a name and a password
// pasted together); or while a device in line mode hides it. A shell prompt is not a password prompt,
// whatever its host is called, and a line too long for a password is not hidden past its limit.
func TestTelnetSecrets(t *testing.T) {
	t.Parallel()
	hidden := func(prompt, typed string) bool {
		s := &telnetSecrets{}
		s.output([]byte(prompt), false)
		_, h := s.next([]byte(typed))
		return h
	}
	for _, p := range []string{"Password: ", "\r\nPassword:", "Enter password for admin@example.com: ", "[sudo] password for alice: ", "Enable secret:",
		"PIN: ", "Passphrase: ", "Password: ***", "\x1b[1mPassword:\x1b[0m ", "\u5bc6\u7801\uff1a", "\u53e3\u4ee4:"} {
		if !hidden(p, "x\r") {
			t.Errorf("not a password prompt: %q", p)
		}
	}
	for _, p := range []string{"switch-1# ", "passwd-host> ", "alice@pass-gw:~$ ", "Username: ", "ping 192.0.2.1:", "Uptime: 3 days"} {
		if hidden(p, "x\r") {
			t.Errorf("a password prompt: %q", p)
		}
	}

	s := &telnetSecrets{}
	s.output([]byte("\r\nUsername: "), false)
	in := []byte("admin\r" + telnetPassword + "\rshow version\r")
	var parts []string
	for len(in) > 0 {
		n, h := s.next(in)
		parts = append(parts, fmt.Sprintf("%q %v", in[:n], h))
		in = in[n:]
	}
	want := []string{`"admin\r" false`, fmt.Sprintf("%q true", telnetPassword+"\r"), `"show version\r" false`}
	if !slices.Equal(parts, want) {
		t.Errorf("a name and a password pasted together: %q", parts)
	}

	s = &telnetSecrets{}
	s.output([]byte("login: "), false)
	s.next([]byte("admin\r\n"))
	s.output([]byte("admin\r\nLast login: never\r\n$ "), false) // the device printed more: the next line is not hidden
	if _, h := s.next([]byte("ls\r")); h {
		t.Error("a line after the device printed a shell prompt was hidden")
	}

	s = &telnetSecrets{}
	s.output([]byte("Token: "), true)
	if n, h := s.next([]byte("123456\r\n")); !h || n != 8 {
		t.Errorf("a line while a device in line mode hides it: %d %v", n, h)
	}

	s = &telnetSecrets{}
	s.output([]byte("Password: "), false)
	long := bytes.Repeat([]byte("a"), maxHiddenLine+10)
	n, h := s.next(long)
	if !h || n != maxHiddenLine {
		t.Errorf("a long line: %d hidden %v", n, h)
	}
	if n, h := s.next(long[n:]); h || n != 10 {
		t.Errorf("past the limit: %d hidden %v", n, h)
	}
}

// TestTelnetOfferAfterTheDevice: a device that offers its options the moment it answers may be read
// before Beacon's offer goes out. The offer then asks only for what is not settled: the device's echo
// stays on (asking again would wait for an answer a device never gives, and Beacon would echo every
// line a second time), and the window size it asked for is told on each resize.
func TestTelnetOfferAfterTheDevice(t *testing.T) {
	t.Parallel()
	var c telnetCodec
	c.cols, c.rows = 80, 24
	_, answer := c.feed([]byte{tnIAC, tnWILL, optEcho, tnIAC, tnWILL, optSGA, tnIAC, tnDO, optNAWS}, nil, nil)
	if !bytes.Equal(answer, []byte{tnIAC, tnDO, optEcho, tnIAC, tnDO, optSGA, tnIAC, tnWILL, optNAWS, tnIAC, tnSB, optNAWS, 0, 80, 0, 24, tnIAC, tnSE}) {
		t.Errorf("the answers: %v", answer)
	}
	if offer := c.offer(); !bytes.Equal(offer, []byte{tnIAC, tnWILL, optTTYPE}) {
		t.Errorf("the offer after the device's: %v", offer)
	}
	if !c.echoes() {
		t.Error("the device's echo was taken for none")
	}
	if b := c.resize(100, 30); !bytes.Equal(b, []byte{tnIAC, tnSB, optNAWS, 0, 100, 0, 30, tnIAC, tnSE}) {
		t.Errorf("a resize: %v", b)
	}
}

// TestTelnetAsksAfterClose: a device that goes on asking for options as its session ends gets no
// answer, and nothing else comes of it.
func TestTelnetAsksAfterClose(t *testing.T) {
	t.Parallel()
	near, device := net.Pipe()
	defer func() { _ = near.Close() }()
	tc := newTelnetConn(near, 80, 24, func() {})
	go func() { // it reads nothing, as one that is slow: the answers wait
		for {
			if _, err := device.Write([]byte{tnIAC, tnDO, 99}); err != nil {
				return
			}
		}
	}()
	read := make(chan struct{})
	go func() {
		defer close(read)
		for {
			if _, err := tc.Read(make([]byte, 64)); err != nil {
				return
			}
		}
	}()
	time.Sleep(20 * time.Millisecond)
	tc.close()
	tc.close()
	time.Sleep(20 * time.Millisecond)
	_ = device.Close()
	<-read
}

// TestTelnetCodec: what a device sends is read as data and commands. A byte of 255 is IAC IAC both ways;
// CR NUL is a carriage return; Beacon agrees to echo and no go-ahead from the device and to give its
// terminal type and window size, refuses the rest once, never answers what changes nothing, and tells the
// device each new window size once it agreed to NAWS, 255 doubled.
func TestTelnetCodec(t *testing.T) {
	t.Parallel()
	var c telnetCodec
	c.cols, c.rows = 80, 24
	offer := c.offer()
	if !bytes.Equal(offer, []byte{tnIAC, tnDO, optSGA, tnIAC, tnDO, optEcho, tnIAC, tnWILL, optTTYPE, tnIAC, tnWILL, optNAWS}) {
		t.Errorf("the offer: %v", offer)
	}
	if b := c.resize(100, 30); b != nil {
		t.Errorf("a size before NAWS was agreed: %v", b)
	}
	in := []byte{'a', tnIAC, tnIAC, 'b', '\r', 0, 'c', '\r', '\n',
		tnIAC, tnWILL, optEcho, // the answer to DO ECHO: nothing to say
		tnIAC, tnWILL, 5, // STATUS: refused
		tnIAC, tnWILL, 5, // again: refused again, nothing else
		tnIAC, tnDO, optNAWS, // the answer to WILL NAWS: the size
		tnIAC, tnDO, 0, // BINARY: refused
		tnIAC, tnSB, optTTYPE, ttypeSend, tnIAC, tnSE,
		tnIAC, 241, // NOP
		'd'}
	data, answer := c.feed(in, nil, nil)
	if !bytes.Equal(data, []byte("a\xffb\rc\r\nd")) {
		t.Errorf("the data: %q", data)
	}
	want := []byte{tnIAC, tnDONT, 5, tnIAC, tnDONT, 5,
		tnIAC, tnSB, optNAWS, 0, 100, 0, 30, tnIAC, tnSE,
		tnIAC, tnWONT, 0}
	want = append(append(append(want, tnIAC, tnSB, optTTYPE, ttypeIs), "xterm-256color"...), tnIAC, tnSE)
	if !bytes.Equal(answer, want) {
		t.Errorf("the answers:\n got %v\nwant %v", answer, want)
	}
	if !c.echoes() || c.hidesInput() {
		t.Errorf("echo %v, hiding %v", c.echoes(), c.hidesInput())
	}
	if b := c.resize(255, 40); !bytes.Equal(b, []byte{tnIAC, tnSB, optNAWS, 0, tnIAC, tnIAC, 0, 40, tnIAC, tnSE}) {
		t.Errorf("a size with 255 in it: %v", b)
	}
	// the device turns its echo off and on again: each change answered once
	_, answer = c.feed([]byte{tnIAC, tnWONT, optEcho, tnIAC, tnWONT, optEcho, tnIAC, tnWILL, optEcho}, nil, nil)
	if !bytes.Equal(answer, []byte{tnIAC, tnDONT, optEcho, tnIAC, tnDO, optEcho}) {
		t.Errorf("echo off and on: %v", answer)
	}
	if !c.lateEcho || c.hidesInput() { // it took the echo after printing, but has not refused to suppress go-ahead: not line mode
		t.Errorf("late echo %v, hiding %v", c.lateEcho, c.hidesInput())
	}
	_, answer = c.feed([]byte{tnIAC, tnWONT, optSGA}, nil, nil)
	if !c.hidesInput() || len(answer) != 0 {
		t.Errorf("line mode with the device's echo: hiding %v, %v", c.hidesInput(), answer)
	}
	if c.feed([]byte("Token: "), nil, nil); !c.hidesInput() {
		t.Error("a prompt after the device took the echo")
	}
	if c.feed([]byte("\r\nWelcome\r\n"), nil, nil); c.hidesInput() { // a device that echoes for good prints lines
		t.Error("lines printed after the device took the echo")
	}
	// a subnegotiation broken off by a command, then data
	data, _ = c.feed([]byte{tnIAC, tnSB, optTTYPE, ttypeSend, tnIAC, tnDONT, optNAWS, 'x'}, nil, nil)
	if string(data) != "x" || c.us[optNAWS] != optNo {
		t.Errorf("a broken subnegotiation: %q, NAWS %v", data, c.us[optNAWS])
	}

	if got := telnetInput([]byte("a\xffb\rc\r\nd\r")); !bytes.Equal(got, []byte("a\xff\xffb\r\nc\r\nd\r\n")) {
		t.Errorf("typed input: %q", got)
	}
}

// FuzzTelnetCodec: whatever a device sends, the codec neither panics nor loops; it reads it the same way
// however it is split; its data is never more than what came; and its answers are whole commands.
func FuzzTelnetCodec(f *testing.F) {
	for _, seed := range [][]byte{
		{tnIAC, tnWILL, optEcho, 'h', 'i', tnIAC, tnIAC, '\r', 0},
		{tnIAC, tnSB, optTTYPE, ttypeSend, tnIAC, tnSE, tnIAC, tnDO, optNAWS},
		{tnIAC, tnSB, optNAWS, tnIAC, tnIAC, tnIAC},
		{tnIAC, tnSB, 1, 2, 3, tnIAC, tnDO, 24, '\r'},
		[]byte("\r\nUsername: "),
	} {
		f.Add(seed, uint8(3))
	}
	f.Fuzz(func(t *testing.T, in []byte, cut uint8) {
		var whole, split telnetCodec
		whole.cols, whole.rows, split.cols, split.rows = 80, 24, 80, 24
		data, answer := whole.feed(in, nil, nil)
		if len(data) > len(in) {
			t.Fatalf("more data than came: %d of %d", len(data), len(in))
		}
		at := 0
		if len(in) > 0 {
			at = int(cut) % (len(in) + 1)
		}
		d1, a1 := split.feed(in[:at], nil, nil)
		d2, a2 := split.feed(in[at:], d1, a1)
		if !bytes.Equal(data, d2) || !bytes.Equal(answer, a2) {
			t.Fatalf("split at %d: %q %v, whole: %q %v", at, d2, a2, data, answer)
		}
		if len(answer) > 0 && answer[0] != tnIAC {
			t.Fatalf("an answer that is not a command: %v", answer)
		}
		if len(whole.sb) > maxSubneg {
			t.Fatalf("a subnegotiation kept whole: %d bytes", len(whole.sb))
		}
		s := &telnetSecrets{}
		s.output(data, whole.hidesInput())
		for rest := in; len(rest) > 0; {
			n, _ := s.next(rest)
			if n <= 0 || n > len(rest) {
				t.Fatalf("the secrets took %d of %d", n, len(rest))
			}
			rest = rest[n:]
		}
	})
}
