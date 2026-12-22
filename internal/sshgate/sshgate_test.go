package sshgate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

func signer(t *testing.T) ssh.Signer {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// target is a machine for the tests: an SSH server that trusts only the CA and runs what it is asked with
// sh, as sshd does. With a terminal requested it merges stderr into stdout, as a terminal would. It
// forwards ports as sshd does, so that one target can be the gateway of another.
type target struct {
	addr            string
	hostKey         ssh.Signer
	cfg             *ssh.ServerConfig
	home            string
	mu              sync.Mutex
	keyIDs          []string
	sources         []string           // the source-address option of each certificate accepted
	certs           []*ssh.Certificate // each certificate accepted
	forwarded       []string           // the address each forward asked for, as asked
	network         map[string]string  // addresses in the target's own network: where a forward to each goes (a gateway's private addresses)
	prohibit        bool               // refuse every forward, as an sshd with AllowTcpForwarding no does
	sftp            string             // the sftp-server it runs for the sftp subsystem; none: it has no SFTP server
	refuse          string             // the command whose request it refuses, as an sshd that will not run it does
	exitDelay       time.Duration      // how long a command's exit status follows the end of its output (sshd sends it soon after, or before)
	forwardRequests atomic.Int64
}

// sftpServer is OpenSSH's sftp-server on the machine the tests run on, or "".
func sftpServer() string {
	for _, p := range []string{"/usr/libexec/sftp-server", "/usr/lib/openssh/sftp-server", "/usr/lib/ssh/sftp-server", "/usr/libexec/openssh/sftp-server"} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

func newTarget(t *testing.T, ca ssh.PublicKey) *target {
	t.Helper()
	return newTargetKeys(t, ca, signer(t))
}

// newTargetKeys is a test machine whose sshd has the host keys given, the first its hostKey.
func newTargetKeys(t *testing.T, ca ssh.PublicKey, hostKeys ...ssh.Signer) *target {
	t.Helper()
	return newTargetWith(t, ca, nil, hostKeys...)
}

// newTargetWith is newTargetKeys with its sshd's configuration changed by change before it listens.
func newTargetWith(t *testing.T, ca ssh.PublicKey, change func(*ssh.ServerConfig), hostKeys ...ssh.Signer) *target {
	t.Helper()
	tg := &target{hostKey: hostKeys[0], home: t.TempDir()}
	checker := &ssh.CertChecker{IsUserAuthority: func(k ssh.PublicKey) bool { return bytes.Equal(k.Marshal(), ca.Marshal()) },
		SupportedCriticalOptions: []string{"force-command"}}
	tg.cfg = &ssh.ServerConfig{PublicKeyCallback: func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		p, err := checker.Authenticate(c, k)
		if err == nil {
			tg.mu.Lock()
			tg.keyIDs = append(tg.keyIDs, k.(*ssh.Certificate).KeyId)
			tg.sources = append(tg.sources, k.(*ssh.Certificate).CriticalOptions["source-address"])
			tg.certs = append(tg.certs, k.(*ssh.Certificate))
			tg.mu.Unlock()
		}
		return p, err
	}}
	for _, k := range hostKeys {
		tg.cfg.AddHostKey(k)
	}
	if change != nil {
		change(tg.cfg)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	tg.addr = ln.Addr().String()
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go tg.serve(nc)
		}
	}()
	return tg
}

// forwardPort connects a forwarded port to the address it names, as sshd does, closing each direction's
// write side when the other's read side ends. An address network has goes where it says instead, as the
// machine's own network would take it.
func forwardPort(nch ssh.NewChannel, network map[string]string) {
	var p struct {
		Host     string
		Port     uint32
		OrigHost string
		OrigPort uint32
	}
	if err := ssh.Unmarshal(nch.ExtraData(), &p); err != nil {
		_ = nch.Reject(ssh.ConnectionFailed, "bad forward")
		return
	}
	addr := net.JoinHostPort(p.Host, fmt.Sprint(p.Port))
	if to, ok := network[addr]; ok {
		addr = to
	}
	nc, err := net.Dial("tcp", addr)
	if err != nil {
		_ = nch.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, reqs, err := nch.Accept()
	if err != nil {
		_ = nc.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(nc, ch)
		_ = nc.(*net.TCPConn).CloseWrite()
		close(done)
	}()
	_, _ = io.Copy(ch, nc)
	_ = ch.CloseWrite()
	<-done
	_ = ch.Close()
	_ = nc.Close()
}

// serve answers one connection to the machine's sshd: dialled, or handed over by a connector.
func (tg *target) serve(nc net.Conn) {
	cfg, home := tg.cfg, tg.home
	_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nch := range chans {
		if nch.ChannelType() == "direct-tcpip" {
			tg.forwardRequests.Add(1)
			var p struct {
				Host     string
				Port     uint32
				OrigHost string
				OrigPort uint32
			}
			_ = ssh.Unmarshal(nch.ExtraData(), &p)
			tg.mu.Lock()
			tg.forwarded = append(tg.forwarded, net.JoinHostPort(p.Host, fmt.Sprint(p.Port)))
			prohibit, network := tg.prohibit, maps.Clone(tg.network)
			tg.mu.Unlock()
			if prohibit {
				_ = nch.Reject(ssh.Prohibited, "administratively prohibited")
				continue
			}
			go forwardPort(nch, network)
			continue
		}
		if nch.ChannelType() != "session" {
			_ = nch.Reject(ssh.Prohibited, "sessions only")
			continue
		}
		ch, creqs, err := nch.Accept()
		if err != nil {
			continue
		}
		go func() {
			pty := false
			for r := range creqs {
				switch r.Type {
				case "pty-req":
					pty = true
					_ = r.Reply(true, nil)
				case "exec", "shell":
					var p struct{ Command string }
					_ = ssh.Unmarshal(r.Payload, &p)
					tg.mu.Lock()
					refused := tg.refuse != "" && p.Command == tg.refuse
					tg.mu.Unlock()
					if refused {
						_ = r.Reply(false, nil)
						continue
					}
					args := []string{"-c", p.Command}
					if r.Type == "shell" {
						args = []string{"-l"}
					}
					cmd := exec.Command("sh", args...)
					cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TERM=dumb", "SHELL=/bin/sh"}
					cmd.Dir = home
					cmd.Stdout = ch
					cmd.Stderr = ch.Stderr()
					if pty {
						cmd.Stderr = ch
					}
					stdin, err := cmd.StdinPipe() // like sshd, do not wait for the client's stdin once the command exits
					if err != nil {
						_ = r.Reply(false, nil)
						continue
					}
					go func() { _, _ = io.Copy(stdin, ch); _ = stdin.Close() }()
					_ = r.Reply(true, nil)
					code := 0
					if err := cmd.Run(); err != nil {
						var ee *exec.ExitError
						code = 255
						if errors.As(err, &ee) {
							code = ee.ExitCode()
						}
					}
					_ = ch.CloseWrite()
					tg.mu.Lock()
					delay := tg.exitDelay
					tg.mu.Unlock()
					time.Sleep(delay)
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
					_ = ch.Close()
					return
				case "subsystem":
					var p struct{ Name string }
					_ = ssh.Unmarshal(r.Payload, &p)
					tg.mu.Lock()
					server := tg.sftp
					tg.mu.Unlock()
					if p.Name != "sftp" || server == "" {
						_ = r.Reply(false, nil)
						continue
					}
					cmd := exec.Command(server)
					cmd.Dir, cmd.Stdout, cmd.Stderr = home, ch, io.Discard
					stdin, err := cmd.StdinPipe()
					if err != nil {
						_ = r.Reply(false, nil)
						continue
					}
					go func() { _, _ = io.Copy(stdin, ch); _ = stdin.Close() }()
					_ = r.Reply(true, nil)
					_ = cmd.Run()
					_ = ch.CloseWrite()
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
					_ = ch.Close()
					return
				default:
					if r.WantReply {
						_ = r.Reply(false, nil)
					}
				}
			}
		}()
	}
}

type posted struct {
	mu   sync.Mutex
	msgs []string
}

func (p *posted) Send(_ context.Context, text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.msgs = append(p.msgs, text)
	return nil
}

func (p *posted) all() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.msgs, "\n---\n")
}

type env struct {
	g        *Gate
	st       *store.Store
	tg       *target
	nat      *target // the sshd connector machines forward: a machine of its own, apart from box
	addr     string  // the channel's SSH listener
	agentKey ssh.Signer
	bot      *posted
	dir      string
	dbPath   string // the store's database file
	clock    *storeClock
}

// storeClock is the store's clock in these tests: the real time until a test moves it. The channel's
// goroutines read it while sessions finish, so a test changes the time here, never with the store's
// SetClock.
type storeClock struct {
	mu    sync.Mutex
	shift time.Duration
}

func (c *storeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.shift)
}

// add moves the clock on by d.
func (c *storeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.shift += d
}

func needShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the test machine runs commands with sh")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
}

func setup(t *testing.T, scopes ...string) *env {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "s.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	clock := &storeClock{}
	st.SetClock(clock.now)
	loginKey, err := secrets.DeriveAEAD(bytes.Repeat([]byte{7}, 32), "beacon/machine-logins/v1")
	if err != nil {
		t.Fatal(err)
	}
	st.SetMachineLoginKey(loginKey)
	ca := signer(t)
	e := &env{st: st, dbPath: dbPath, clock: clock, tg: newTarget(t, ca.PublicKey()), nat: newTarget(t, ca.PublicKey()), agentKey: signer(t), bot: &posted{}, dir: t.TempDir()}
	g, err := New(Deps{Store: st, HostKey: signer(t), CA: ca, Dir: e.dir, Keep: 24 * time.Hour, Bot: e.bot, Lang: i18n.EN})
	if err != nil {
		t.Fatal(err)
	}
	e.g = g
	if len(scopes) == 0 {
		scopes = []string{"status:read", "machines:ssh"}
	}
	if _, _, err := st.CreateToken("claude-code", scopes, 24*time.Hour, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateToken("claude-code", func(tk *store.Token) error { tk.MachineAccess = store.AllAccess(); return nil }); err != nil {
		t.Fatal(err)
	}
	e.giveKey(t, "claude-code", e.agentKey)
	m := store.Machine{Name: "box", Address: e.tg.addr, User: "beacon",
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(e.tg.hostKey.PublicKey())))}
	if err := st.PutMachine(m); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	e.addr = ln.Addr().String()
	go func() { _ = g.Serve(context.Background(), ln) }()
	// Registered last, so it runs before the recordings' TempDir is removed: a session finishing as
	// its connection closes during the test's own cleanup may still be writing its cast, and removing
	// the directory under it fails ("directory not empty").
	t.Cleanup(func() { e.quiesce(t) })
	return e
}

// quiesce waits until started sessions have closed their index, then checks the files stopped
// changing. A private capture can sit unchanged while the session shuts down.
func (e *env) quiesce(t *testing.T) {
	t.Helper()
	seen := ""
	deadline := time.Now().Add(testWait)
	for {
		state := e.recordings()
		open := e.st.Sessions(1, func(r store.SessionRecord) bool { return r.Ended.IsZero() })
		if state == seen && len(open) == 0 {
			return
		}
		seen = state
		if time.Now().After(deadline) {
			return // bounded: a stuck writer is the next cleanup's to name
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// recordings is a snapshot of the recordings tree: every file's path, size and mod time.
func (e *env) recordings() string {
	var b strings.Builder
	_ = filepath.WalkDir(e.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // a file vanishing under the walk only makes the snapshot quieter
		}
		if d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			fmt.Fprintf(&b, "%s %d %d\n", path, info.Size(), info.ModTime().UnixNano())
		}
		return nil
	})
	return b.String()
}

func (e *env) giveKey(t *testing.T, token string, k ssh.Signer) {
	t.Helper()
	if _, err := e.st.UpdateToken(token, func(tk *store.Token) error {
		tk.SSHKeys = append(tk.SSHKeys, store.SSHKey{Key: string(ssh.MarshalAuthorizedKey(k.PublicKey())), Fingerprint: ssh.FingerprintSHA256(k.PublicKey())})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) client(t *testing.T, machine string, key ssh.Signer) (*ssh.Client, error) {
	t.Helper()
	return ssh.Dial("tcp", e.addr, &ssh.ClientConfig{User: machine, Auth: []ssh.AuthMethod{ssh.PublicKeys(key)},
		HostKeyCallback: ssh.FixedHostKey(e.g.d.HostKey.PublicKey()), Timeout: 5 * time.Second})
}

// run runs a command through the channel as an agent's ssh would and returns stdout, stderr and the exit status.
func (e *env) run(t *testing.T, machine, cmd string) (string, string, int) {
	t.Helper()
	cl, err := e.client(t, machine, e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	s.Stdout, s.Stderr = &out, &errb
	code := 0
	if err := s.Run(cmd); err != nil {
		var ee *ssh.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("run %q: %v", cmd, err)
		}
		code = ee.ExitStatus()
	}
	return out.String(), errb.String(), code
}

func waitSessions(t *testing.T, st *store.Store, n int) []store.SessionRecord {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		all := st.Sessions(100, func(r store.SessionRecord) bool { return !r.Ended.IsZero() })
		if len(all) >= n || time.Now().After(deadline) {
			return all
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestExec(t *testing.T) {
	needShell(t)
	e := setup(t)
	out, errOut, code := e.run(t, "box", "echo hello; echo oops >&2; exit 3")
	if out != "hello\n" || errOut != "oops\n" || code != 3 {
		t.Fatalf("got %q %q %d", out, errOut, code)
	}
	recs := waitSessions(t, e.st, 1)
	if len(recs) != 1 {
		t.Fatalf("sessions: %+v", recs)
	}
	r := recs[0]
	if r.Kind != "exec" || r.Agent != "claude-code" || r.Via != "ssh" || r.Machine != "box" || r.Exit == nil || *r.Exit != 3 {
		t.Errorf("record: %+v", r)
	}
	if machine, ok := e.st.Machine("box"); !ok || r.MachineRegistration != machine.Registration() {
		t.Errorf("record did not retain the machine's enrolment: %q", r.MachineRegistration)
	}
	tr, err := e.g.Session(r.ID)
	if err != nil || tr.Stdout != "hello\n" || tr.Stderr != "oops\n" {
		t.Errorf("transcript: %+v %v", tr, err)
	}
	rc, err := e.g.Recording(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	var hdr struct {
		Version int    `json:"version"`
		Command string `json:"command"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &hdr); err != nil || hdr.Version != 3 || !strings.Contains(hdr.Command, "echo hello") {
		t.Errorf("header %q: %v", lines[0], err)
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, `"x","3"`) {
		t.Errorf("last event %q, want the exit status", last)
	}
	// without a terminal the lines end in a bare \n; the player gets them as a terminal shows them
	if !strings.Contains(string(b), `"hello\r\n"`) || strings.Contains(string(b), `"hello\n"`) {
		t.Errorf("the recording's lines are not as a terminal shows them: %s", b)
	}
	if r.PTY == nil || *r.PTY {
		t.Errorf("the record says the session had a terminal: %v", r.PTY)
	}
	e.tg.mu.Lock()
	ids := strings.Join(e.tg.keyIDs, ";")
	e.tg.mu.Unlock()
	if !strings.Contains(ids, "for claude-code via ssh") {
		t.Errorf("certificate key ids %q", ids)
	}
	// finish writes the record, then the audit entry, then queues the echo, and waitSessions above
	// returns at the record; flushing once races the echo. Flush until the chat has heard the
	// session, which by that order also means the audit entry is in.
	waitFor(t, "the echo of the session", func() bool {
		e.g.echo.flush(context.Background(), true)
		return strings.Contains(e.bot.all(), "(exit 3)")
	})
	if a := e.st.AuditLog(5); len(a) == 0 || a[0].Action != "ssh_exec" || a[0].Target != "box" {
		t.Errorf("audit %+v", a)
	}
	if got := e.bot.all(); !strings.Contains(got, "claude-code on box:") || !strings.Contains(got, "(exit 3)") {
		t.Errorf("echo %q", got)
	}
}

func TestShell(t *testing.T) {
	needShell(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	e := setup(t)
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RequestPty("xterm-256color", 40, 120, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	in, _ := s.StdinPipe()
	var out syncBuffer
	s.Stdout, s.Stderr = &out, &out
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"cd / && pwd", "false", "printf 'a\\nb\\n'", "exit"} {
		time.Sleep(300 * time.Millisecond)
		_, _ = in.Write([]byte(line + "\n"))
	}
	_ = s.Wait()
	if strings.Contains(out.String(), "\x1b]133") {
		t.Errorf("the marks reached the agent: %q", out.String())
	}
	recs := waitSessions(t, e.st, 1)
	tr, err := e.g.Session(recs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		cmd, out string
		exit     int
	}{{"cd / && pwd", "/", 0}, {"false", "", 1}, {"printf 'a\\nb\\n'", "a\nb", 0}}
	if len(tr.Commands) < len(want) {
		t.Fatalf("commands %+v (agent saw %q)", tr.Commands, out.String())
	}
	for i, w := range want {
		c := tr.Commands[i]
		if c.Command != w.cmd || c.Exit == nil || *c.Exit != w.exit || !strings.Contains(c.Output, w.out) {
			t.Errorf("command %d: %+v, want %+v", i, c, w)
		}
	}
	if tr.Kind != "shell" || recs[0].Commands < 3 {
		t.Errorf("record %+v", recs[0])
	}
}

// TestShellTypeAhead types every line before the first prompt, as ssh -tt fed from a pipe does: the
// shell still names each command.
func TestShellTypeAhead(t *testing.T) {
	needShell(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	e := setup(t)
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RequestPty("xterm-256color", 40, 120, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	s.Stdin = strings.NewReader("echo one\nls /nope\nexit\n")
	var out syncBuffer
	s.Stdout, s.Stderr = &out, &out
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	_ = s.Wait()
	recs := waitSessions(t, e.st, 1)
	tr, err := e.g.Session(recs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Commands) < 2 || tr.Commands[0].Command != "echo one" || tr.Commands[1].Command != "ls /nope" ||
		tr.Commands[0].Exit == nil || *tr.Commands[0].Exit != 0 || tr.Commands[1].Exit == nil || *tr.Commands[1].Exit == 0 {
		t.Errorf("commands %+v (agent saw %q)", tr.Commands, out.String())
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func TestRefusals(t *testing.T) {
	needShell(t)
	e := setup(t)
	_, errOut, code := e.run(t, "nowhere", "true")
	if code != 1 || !strings.Contains(errOut, "no such machine") || !strings.Contains(errOut, "box") {
		t.Errorf("unknown machine: %q %d", errOut, code)
	}
	if _, err := e.st.UpdateToken("claude-code", func(tk *store.Token) error { tk.MachineAccess = store.NamedAccess("other"); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := e.run(t, "box", "true"); code != 1 || !strings.Contains(errOut, "may not reach") {
		t.Errorf("forbidden: %q %d", errOut, code)
	}
	if _, err := e.st.UpdateToken("claude-code", func(tk *store.Token) error { tk.MachineAccess = store.AllAccess(); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := e.client(t, "box", signer(t)); err == nil {
		t.Error("an unknown key signed in")
	}
	if err := e.g.SetPaused(context.Background(), Actor{Name: "root", Via: "cli"}, true); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := e.run(t, "box", "true"); code != 1 || !strings.Contains(errOut, "paused") {
		t.Errorf("paused: %q %d", errOut, code)
	}
	if _, err := e.g.Run(context.Background(), Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}, "box", RunInput{Command: "true"}); !errors.Is(err, ErrPaused) {
		t.Errorf("paused tool: %v", err)
	}
	_ = e.g.SetPaused(context.Background(), Actor{Name: "root", Via: "cli"}, false)
	if _, _, code := e.run(t, "box", "true"); code != 0 {
		t.Errorf("resumed: exit %d", code)
	}
	if !strings.Contains(e.bot.all(), "paused SSH access") {
		t.Errorf("echo %q", e.bot.all())
	}
}

func TestToolsRefuseOnStandby(t *testing.T) {
	e := setup(t)
	e.g.SetLeader(func() bool { return false })
	_, err := e.g.Run(context.Background(), Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}, "box", RunInput{Command: "true"})
	if !errors.Is(err, ErrStandby) {
		t.Fatalf("standby Run: %v", err)
	}
}

func TestNoScope(t *testing.T) {
	e := setup(t, "status:read")
	if _, err := e.client(t, "box", e.agentKey); err == nil {
		t.Error("a token without machines:ssh signed in")
	}
}

func TestTools(t *testing.T) {
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}

	r, err := e.g.Run(ctx, who, "box", RunInput{Command: "pwd; cat; exit 4", Cwd: "/", Stdin: "from stdin\n"})
	if err != nil || r.ExitCode == nil || *r.ExitCode != 4 || r.Stdout != "/\nfrom stdin\n" || r.Session == "" {
		t.Errorf("run: %+v %v", r, err)
	}
	r, err = e.g.Run(ctx, who, "box", RunInput{Command: "sleep 5", Timeout: 1})
	if err != nil || !r.TimedOut || r.ExitCode == nil || *r.ExitCode != -1 {
		t.Errorf("timeout: %+v %v", r, err)
	}

	dir := t.TempDir()
	path := filepath.ToSlash(filepath.Join(dir, "sub", "notes.txt"))
	w, err := e.g.WriteFile(ctx, who, "box", path, "one\ntwo\nthree\ntwo\n")
	if err != nil || w.Bytes != 18 {
		t.Fatalf("write: %+v %v", w, err)
	}
	v, err := e.g.ReadFile(ctx, who, "box", path, 2, 2)
	if err != nil || v.Content != "     2\ttwo\n     3\tthree\n" || v.TotalLines != 4 || !v.More || v.Lines != 2 {
		t.Errorf("read: %+v %v", v, err)
	}
	if _, err := e.g.ReadFile(ctx, who, "box", path+".missing", 0, 0); !errors.Is(err, ErrNoFile) {
		t.Errorf("missing file: %v", err)
	}
	if _, err := e.g.EditFile(ctx, who, "box", EditInput{Path: path, OldString: "two", NewString: "2"}); !errors.Is(err, ErrAmbiguous) {
		t.Errorf("ambiguous edit: %v", err)
	}
	if _, err := e.g.EditFile(ctx, who, "box", EditInput{Path: path, OldString: "four", NewString: "4"}); !errors.Is(err, ErrNoMatch) {
		t.Errorf("no match: %v", err)
	}
	ed, err := e.g.EditFile(ctx, who, "box", EditInput{Path: path, OldString: "three", NewString: "3"})
	if err != nil || ed.Replacements != 1 {
		t.Errorf("edit: %+v %v", ed, err)
	}
	if _, err := e.g.EditFile(ctx, who, "box", EditInput{Path: path, OldString: "two", NewString: "2", ReplaceAll: true}); err != nil {
		t.Errorf("replace all: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "sub", "notes.txt"))
	if string(b) != "one\n2\n3\n2\n" {
		t.Errorf("file is %q", b)
	}
	e.g.echo.flush(ctx, true)
	got := e.bot.all()
	if !strings.Contains(got, "wrote "+path) || !strings.Contains(got, "edited "+path) || strings.Contains(got, "read ") {
		t.Errorf("echo %q", got)
	}
}

func TestAdd(t *testing.T) {
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	who := Actor{Name: "root", Via: "cli"}
	edge := newTarget(t, e.g.d.CA.PublicKey())
	a, err := e.g.Add(ctx, who, MachineInput{Name: "edge-1", Address: edge.addr})
	if err != nil {
		t.Fatal(err)
	}
	if a.Machine.HostKey != ssh.FingerprintSHA256(edge.hostKey.PublicKey()) || a.Machine.User != "beacon" || !strings.HasPrefix(a.TrustedUserCAKey, "ssh-ed25519 ") {
		t.Errorf("added %+v", a)
	}
	if _, err := e.g.Add(ctx, who, MachineInput{Name: "edge-1", Address: edge.addr}); !errors.Is(err, ErrExists) {
		t.Errorf("added twice: %v", err)
	}
	if _, _, code := e.run(t, "edge-1", "true"); code != 0 {
		t.Errorf("the new machine: exit %d", code)
	}
	l, _ := e.g.List(Actor{Name: "claude-code", Key: "token:claude-code"}, "beacon.example.com:17002")
	if len(l.Machines) != 2 || !l.Machines[1].Reachable || !strings.Contains(l.SSHConfig, "Host edge-1\n  HostName beacon.example.com\n  Port 17002\n  User edge-1") {
		t.Errorf("list %+v", l)
	}
	if err := e.g.Remove(ctx, who, "edge-1"); err != nil {
		t.Fatal(err)
	}
	if err := e.g.Remove(ctx, who, "edge-1"); !errors.Is(err, ErrNoMachine) {
		t.Errorf("removed twice: %v", err)
	}
}

// typed takes the bytes the session's own user typed.
func (l *shellLog) typed(s string) { l.inputBy([]byte(s), nil) }

func TestShellLog(t *testing.T) {
	l := newShellLog(nil, time.Now, 80, 24)
	feed := func(s string) string {
		var out []byte
		for i := 0; i < len(s); i += 3 { // in pieces, to cut marks apart
			out = append(out, l.output([]byte(s[i:min(i+3, len(s))]))...)
		}
		return string(out)
	}
	const prompt = "\x1b]133;A;aid=beacon\a$ \x1b]133;B;aid=beacon\a"
	seen := feed("\x1b]133;D;0;aid=beacon\a" + prompt)
	l.typed("ls /x\n")
	seen += feed("ls /x\r\n\x1b]133;C;aid=beacon\afile\r\n\x1b]133;D;2;aid=beacon\a" + prompt)
	seen += feed("\r$ \x1b]133;B;aid=beacon\a") // a prompt redrawn after a resize
	l.typed("\x1b[A\n")                         // from the history: the shell names the command
	seen += feed("psql\r\n\x1b]133;C;aid=beacon;psql\apsql> ")
	l.typed("select 1;\n")
	seen += feed("select 1;\r\n1\r\n\x1b]133;D;0;aid=beacon\a")
	if strings.Contains(seen, "\x1b]133") {
		t.Errorf("marks leaked: %q", seen)
	}
	cs, _ := l.done()
	if len(cs) != 3 || cs[0].Command != "ls /x" || *cs[0].Exit != 2 || cs[0].Output != "file\n" ||
		cs[1].Command != "psql" || len(cs[1].Inputs) != 1 || cs[1].Inputs[0] != "select 1;" ||
		cs[2].Command != "select 1;" || cs[2].Within != "psql" || cs[2].Output != "1" || cs[2].Exit != nil {
		t.Errorf("commands %+v", cs)
	}
}

func TestClean(t *testing.T) {
	in := "\x1b[?2004h\x1b]0;title\a\x1b[01;32mgreen\x1b[00m\r\nprogress 10%\rprogress 100%\r\nab\bc\n"
	if got := clean(in); got != "green\nprogress 100%\nac\n" {
		t.Errorf("clean: %q", got)
	}
}

func TestPrune(t *testing.T) {
	needShell(t)
	e := setup(t)
	e.run(t, "box", "true")
	recs := waitSessions(t, e.st, 1)
	e.g.d.Keep = time.Nanosecond
	time.Sleep(time.Millisecond)
	e.g.prune()
	if len(e.st.Sessions(10, nil)) != 0 {
		t.Error("the session was kept")
	}
	if _, err := os.Stat(filepath.Join(e.dir, filepath.FromSlash(recs[0].Recording)+".cast")); !os.IsNotExist(err) {
		t.Errorf("the recording was kept: %v", err)
	}
}

func TestUpdateMachine(t *testing.T) {
	e := setup(t)
	who := Actor{Name: "cli:op", Via: "cli"}
	before, ok := e.st.Machine("box")
	if !ok {
		t.Fatal("no box")
	}
	note, crit := "moved", true
	v, err := e.g.Update(context.Background(), who, "box", MachineUpdate{Note: &note, Critical: &crit})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := e.st.Machine("box")
	if m.Note != "moved" || !m.Critical || m.User != before.User || m.HostKey != before.HostKey || m.Address != before.Address || m.Added != before.Added {
		t.Fatalf("updated: %+v", m)
	}
	if v.HostKey == "" || v.HostKey != fingerprint(before.HostKey) || v.Note != "moved" || !v.Critical {
		t.Fatalf("view: %+v", v)
	}
	user := "ops"
	if _, err := e.g.Update(context.Background(), who, "box", MachineUpdate{User: &user}); err != nil {
		t.Fatal(err)
	}
	m, _ = e.st.Machine("box")
	if m.User != "ops" || m.Note != "moved" || !m.Critical || m.HostKey != before.HostKey {
		t.Fatalf("partial: %+v", m)
	}
	bad := "Root"
	if _, err := e.g.Update(context.Background(), who, "box", MachineUpdate{User: &bad}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("bad user: %v", err)
	}
	if m2, _ := e.st.Machine("box"); m2.User != "ops" || m2.Note != "moved" {
		t.Fatalf("a refused update wrote: %+v", m2)
	}
	if _, err := e.g.Update(context.Background(), who, "nope", MachineUpdate{Note: &note}); !errors.Is(err, ErrNoMachine) {
		t.Fatalf("missing: %v", err)
	}
	found := false
	for _, a := range e.st.AuditLog(20) {
		if a.Action == "machine_update" && a.Target == "box" && a.Via == "cli" && strings.Contains(a.Detail, "moved") && strings.Contains(a.Detail, "ops") {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit: %+v", e.st.AuditLog(5))
	}
	if !strings.Contains(e.bot.all(), "op") || !strings.Contains(e.bot.all(), "box") {
		t.Fatalf("chat: %s", e.bot.all())
	}
	n := len(e.st.AuditLog(100))
	same := "moved"
	if _, err := e.g.Update(context.Background(), who, "box", MachineUpdate{Note: &same}); err != nil {
		t.Fatal(err)
	}
	if len(e.st.AuditLog(100)) != n {
		t.Fatal("a no-op was audited")
	}
	var none *Gate
	if _, err := none.Update(context.Background(), who, "box", MachineUpdate{}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("nil gate: %v", err)
	}
}
