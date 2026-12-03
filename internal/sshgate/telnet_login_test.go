package sshgate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// telnetAgent is the token claude-code as run_command and the tools see it.
var telnetAgent = Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}

// keptLogin gives Beacon the test devices' login for machine's default account, as alice.
func (e *env) keptLogin(t *testing.T, machine string, in TelnetLoginInput) {
	t.Helper()
	if in.Username == nil {
		u := "admin"
		in.Username = &u
	}
	if in.Password == nil {
		p := telnetPassword
		in.Password = &p
	}
	if _, err := e.g.SetTelnetLogin(context.Background(), consoleAlice, machine, "", in); err != nil {
		t.Fatal(err)
	}
}

// telnetDeviceAt adds a Telnet device of mode as name, reached at name.example.net.
func (e *env) telnetDeviceAt(t *testing.T, name, mode string, routes map[string]route) *telnetDevice {
	t.Helper()
	dev := newTelnetDevice(t, mode)
	routes[name+".example.net:23"] = route{to: dev.addr}
	e.routes(routes)
	if _, err := e.g.Add(context.Background(), consoleAlice, MachineInput{Name: name, Address: name + ".example.net", Protocol: "telnet"}); err != nil {
		t.Fatal(err)
	}
	return dev
}

// noSecretAnywhere fails the test when the password is in a file on disk, the audit log, the chat or the
// command records.
func (e *env) noSecretAnywhere(t *testing.T) {
	t.Helper()
	e.g.echo.flush(context.Background(), true)
	noSecretIn(t, e.dir)
	noSecretIn(t, filepath.Dir(e.dbPath))
	for _, en := range e.st.AuditLog(500) {
		if strings.Contains(en.Detail, telnetPassword) || strings.Contains(en.Detail, "s3cr") {
			t.Errorf("the audit log holds the password: %+v", en)
		}
	}
	if strings.Contains(e.bot.all(), telnetPassword) {
		t.Errorf("the chat holds the password: %q", e.bot.all())
	}
	recs, _, _ := e.st.CommandRecords(store.RecordFilter{})
	for _, r := range recs {
		if strings.Contains(r.Command, telnetPassword) {
			t.Errorf("a command record holds the password: %+v", r)
		}
	}
}

// TestTelnetKeptLogin: a person who may change the device gives Beacon its login, which the API shows as
// kept and never shows again; an agent may not give it, nor anyone for an SSH machine. A person opening
// the device's terminal finds it signed in by Beacon: the recording shows the device's prompts and says
// Beacon signed in, and as whom, and never holds the password; the transcript is what the person typed.
// The login is forgotten when cleared, when the account goes and when the device is registered again.
func TestTelnetKeptLogin(t *testing.T) {
	e := telnetPeople(t)
	ctx := context.Background()
	dev := e.telnetDeviceAt(t, "switch-1", "router", map[string]route{})

	pw, user := telnetPassword, "admin"
	if _, err := e.g.SetTelnetLogin(ctx, telnetAgent, "switch-1", "", TelnetLoginInput{Username: &user, Password: &pw}); !errors.Is(err, ErrForbidden) {
		t.Errorf("an agent gave Beacon a device's login: %v", err)
	}
	if _, err := e.g.SetTelnetLogin(ctx, consoleAlice, "box", "", TelnetLoginInput{Username: &user, Password: &pw}); !errors.Is(err, ErrBadInput) {
		t.Errorf("a login for an SSH machine: %v", err)
	}
	bad := "(?i)login:\\s*$|"
	if _, err := e.g.SetTelnetLogin(ctx, consoleAlice, "switch-1", "", TelnetLoginInput{Username: &user, Password: &pw, ShellPrompt: &bad}); !errors.Is(err, ErrBadInput) {
		t.Errorf("a prompt that matches an empty line: %v", err)
	}
	ctrl := "admin\r\nreload"
	if _, err := e.g.SetTelnetLogin(ctx, consoleAlice, "switch-1", "", TelnetLoginInput{Username: &ctrl, Password: &pw}); !errors.Is(err, ErrBadInput) {
		t.Errorf("a user name of two lines: %v", err)
	}
	e.keptLogin(t, "switch-1", TelnetLoginInput{})
	v, err := e.g.machineView(consoleAlice, "switch-1")
	if err != nil || !v.Accounts[0].LoginSet {
		t.Fatalf("the device as shown: %+v %v", v.Accounts, err)
	}
	if b, _ := json.Marshal(v); strings.Contains(string(b), telnetPassword) || strings.Contains(string(b), "admin") || !strings.Contains(string(b), `"login_set":true`) {
		t.Errorf("the API's device: %s", b)
	}

	tb := e.openTelnet(t, consoleAlice, "switch-1")
	tb.wait(t, "switch-1# ")
	tb.typ("show version\r")
	tb.wait(t, "Uptime 3 days")
	tb.typ("exit\r")
	tr, err := tb.ended(t)
	if err != nil {
		t.Fatal(err)
	}
	if tr.SignedInAs != "admin" || tr.Protocol != store.ProtocolTelnet {
		t.Errorf("the record: %+v", tr.SessionRecord)
	}
	if got := dev.lines(); !slices.Equal(got, []string{"admin", telnetPassword, "show version", "exit"}) {
		t.Errorf("the device read %q", got)
	}
	full, _ := e.g.Session(tr.ID)
	var lines []string
	for _, c := range full.Commands {
		lines = append(lines, c.Command)
	}
	if !slices.Equal(lines, []string{"show version", "exit"}) {
		t.Errorf("the transcript: %+v", full.Commands)
	}
	cast := recording(t, e, tr.ID)
	for _, want := range []string{"Username: ", "Password: ", "signed in by Beacon as admin", "Beacon typed the password it keeps for account beacon; not recorded", "Uptime 3 day"} {
		if !strings.Contains(cast, want) {
			t.Errorf("the recording has no %q", want)
		}
	}
	e.noSecretAnywhere(t)
	if !strings.Contains(e.bot.all(), "alice set the login Beacon keeps for account beacon on Telnet device switch-1") {
		t.Errorf("the chat: %q", e.bot.all())
	}
	var audited bool
	for _, en := range e.st.AuditLog(100) {
		audited = audited || en.Action == "machine_login_set" && en.Target == "switch-1" && en.Actor == "alice"
	}
	if !audited {
		t.Error("the audit log has no machine_login_set")
	}

	// a prompt alone changes; the login stays
	shell := `#\s*$`
	if _, err := e.g.SetTelnetLogin(ctx, consoleAlice, "switch-1", "", TelnetLoginInput{ShellPrompt: &shell}); err != nil {
		t.Fatal(err)
	}
	if _, d, ok, err := e.st.OpenMachineLogin("switch-1", "beacon"); !ok || err != nil || d.Username != "admin" || d.Password != telnetPassword {
		t.Errorf("the login after a prompt changed: %v %v", ok, err)
	}
	accounts := []store.MachineAccount{{Name: "ops"}}
	if _, _, err := e.st.PatchMachineMetadata("switch-1", store.MachineMetadataUpdate{Accounts: &accounts}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	accounts = []store.MachineAccount{{Name: "beacon"}}
	if _, _, err := e.st.PatchMachineMetadata("switch-1", store.MachineMetadataUpdate{Accounts: &accounts}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.st.MachineLogin("switch-1", "beacon"); ok {
		t.Error("an account taken away and given back kept its login")
	}
	e.keptLogin(t, "switch-1", TelnetLoginInput{})
	if _, err := e.g.Add(ctx, consoleAlice, MachineInput{Name: "switch-1", Address: "switch-1.example.net", Protocol: "telnet", Replace: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.st.MachineLogin("switch-1", "beacon"); ok {
		t.Error("a device registered again kept its login")
	}
	e.keptLogin(t, "switch-1", TelnetLoginInput{})
	if v, err := e.g.ClearTelnetLogin(ctx, consoleAlice, "switch-1", ""); err != nil || v.Accounts[0].LoginSet {
		t.Errorf("a login cleared: %+v %v", v.Accounts, err)
	}
	// without a kept login, a person types it as before
	tb = e.openTelnet(t, consoleAlice, "switch-1")
	tb.wait(t, "Username: ")
	tb.typ("admin\r")
	tb.wait(t, "Password: ")
	tb.typ(telnetPassword + "\r")
	tb.wait(t, "switch-1# ")
	tb.typ("exit\r")
	if tr, err := tb.ended(t); err != nil || tr.SignedInAs != "" {
		t.Errorf("a person's own sign-in: %+v %v", tr.SessionRecord, err)
	}
}

// recording is the asciicast of the session id, as alice reads it.
func recording(t *testing.T, e *env, id string) string {
	t.Helper()
	p, _ := e.st.AccountPrincipal("alice")
	rc, err := e.g.RecordingFor(p, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	b, _ := io.ReadAll(rc)
	return string(b)
}

// TestTelnetSignInFails: Beacon says plainly why it could not sign in: a login the device refuses, a
// device that asks for none within the time, one that shows no shell prompt; an agent cannot reach a
// device that asks for a login Beacon does not keep, and reaches one that asks for none. A device in line
// mode that reads a token is signed in to with a password prompt of its own.
func TestTelnetSignInFails(t *testing.T) {
	e := telnetPeople(t)
	ctx := context.Background()
	wait := telnetSignInWait
	telnetSignInWait = 700 * time.Millisecond
	t.Cleanup(func() { telnetSignInWait = wait })
	routes := map[string]route{}
	e.telnetDeviceAt(t, "wrong", "router", routes)
	e.telnetDeviceAt(t, "silent", "silent", routes)
	e.telnetDeviceAt(t, "mute", "noprompt", routes)
	e.telnetDeviceAt(t, "asks", "router", routes)
	e.telnetDeviceAt(t, "open", "open", routes)
	e.telnetDeviceAt(t, "old-box", "line", routes)
	wrong := "not-it"
	e.keptLogin(t, "wrong", TelnetLoginInput{Password: &wrong})
	e.keptLogin(t, "silent", TelnetLoginInput{})
	e.keptLogin(t, "mute", TelnetLoginInput{})
	token := `(?i)token:\s*$`
	shell := `\$\s*$`
	e.keptLogin(t, "old-box", TelnetLoginInput{PasswordPrompt: &token, ShellPrompt: &shell})

	for _, c := range []struct{ machine, says string }{
		{"wrong", "refused the login Beacon keeps for its account beacon"},
		{"silent", "did not ask for a login within"},
		{"mute", "showed no shell prompt within"},
		{"asks", "asks for a login, and Beacon keeps none for its account beacon"},
	} {
		_, err := e.g.Run(ctx, telnetAgent, c.machine, RunInput{Command: "show version"})
		if !errors.Is(err, ErrTelnetSignIn) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.machine, err)
		}
		if ErrorCode(err) != "machine.telnet_sign_in" {
			t.Errorf("%s: the code %s", c.machine, ErrorCode(err))
		}
	}
	if _, err := e.tryTelnet(consoleAlice, "wrong"); err != nil { // the terminal opens, and the session ends saying why
		t.Fatal(err)
	}
	r, err := e.g.Run(ctx, telnetAgent, "open", RunInput{Command: "show version"})
	if err != nil || r.Stdout != "Beacon test switch 1.0\nUptime 3 days" {
		t.Errorf("a device that asks for no login: %+v %v", r, err)
	}
	r, err = e.g.Run(ctx, telnetAgent, "old-box", RunInput{Command: "show version"})
	if err != nil || r.Stdout != "Beacon test switch 1.0\nUptime 3 days" {
		t.Errorf("a device in line mode: %+v %v", r, err)
	}
	if !strings.Contains(recording(t, e, r.Session), "Token: ") {
		t.Error("the recording does not show the device's token prompt")
	}
	e.noSecretAnywhere(t)
}

// TestTelnetRun: run_command on a Telnet device signs in, types each line at its prompt and returns
// what it printed without the echo and the prompt, with no exit status and a note that says so. A pager
// is answered; a command still running at the timeout ends the run; the password is taken out of what
// the device prints, there and in every record; the command rules apply to the command as on any
// machine; each line is a command record and a command of the transcript, with its output; access rules
// give exec, not shell.
func TestTelnetRun(t *testing.T) {
	e := telnetPeople(t)
	ctx := context.Background()
	dev := e.telnetDeviceAt(t, "switch-1", "router", map[string]route{})
	e.keptLogin(t, "switch-1", TelnetLoginInput{})
	if _, err := e.st.SaveCommandRule(store.CommandRule{Name: "no reloads", Pattern: `reload`, Action: store.CommandBlock, Priority: 1,
		Message: "reload in a change window"}, 0, "test", "test"); err != nil {
		t.Fatal(err)
	}

	r, err := e.g.Run(ctx, telnetAgent, "switch-1", RunInput{Command: "show version"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Stdout != "Beacon test switch 1.0\nUptime 3 days" || r.ExitCode != nil || r.Note != TelnetNoExit || r.TimedOut || r.Session == "" {
		t.Errorf("the result: %+v", r)
	}
	if b, _ := json.Marshal(r); !strings.Contains(string(b), `"exit_code":null`) {
		t.Errorf("the API's result: %s", b)
	}

	r, err = e.g.Run(ctx, telnetAgent, "switch-1", RunInput{Command: "show long\nshow running-config\n"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Stdout != "line 1\nline 2\nline 3\nhostname switch-1\nusername admin password 0 ********\nend" {
		t.Errorf("a pager and the configuration: %q", r.Stdout)
	}
	full, err := e.g.Session(r.Session)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Commands) != 2 || full.Commands[0].Command != "show long" || full.Commands[1].Output != "hostname switch-1\nusername admin password 0 ********\nend" ||
		full.Stdout != r.Stdout || full.SignedInAs != "admin" || full.Kind != "exec" || full.Commands[1].Offset <= full.Commands[0].Offset {
		t.Errorf("the transcript: %+v", full)
	}
	if cast := recording(t, e, r.Session); !strings.Contains(cast, "show running-config") || !strings.Contains(cast, "password 0 ********") {
		t.Errorf("the recording: %s", cast)
	}
	recs, _, err := e.st.CommandRecords(store.RecordFilter{Machine: "switch-1"})
	if err != nil {
		t.Fatal(err)
	}
	var recorded []string
	for _, c := range recs {
		recorded = append(recorded, c.Command)
	}
	slices.Sort(recorded)
	if !slices.Equal(recorded, []string{"show long", "show running-config", "show version"}) {
		t.Errorf("the command records: %q", recorded)
	}

	if _, err := e.g.Run(ctx, telnetAgent, "switch-1", RunInput{Command: "show version\nreload"}); !errors.Is(err, ErrBlocked) {
		t.Errorf("a command a rule refuses: %v", err)
	}
	if slices.Contains(dev.lines(), "reload") {
		t.Error("a refused command reached the device")
	}

	start := time.Now()
	r, err = e.g.Run(ctx, telnetAgent, "switch-1", RunInput{Command: "show version\nhang\nshow version", Timeout: 2})
	if err != nil || !r.TimedOut || r.ExitCode != nil || r.Stdout != "Beacon test switch 1.0\nUptime 3 days" || time.Since(start) > 10*time.Second {
		t.Errorf("a command that does not end: %+v %v", r, err)
	}

	e.ruled(t, store.AccessRule{Machines: store.MachineSelector{Names: []string{"switch-1"}}, Actions: []string{store.ActionShell}})
	if _, err := e.g.Run(ctx, telnetAgent, "switch-1", RunInput{Command: "show version"}); !errors.Is(err, ErrDenied) {
		t.Errorf("run with shell alone: %v", err)
	}
	e.noSecretAnywhere(t)
}

// TestTelnetAgentSSH: an agent's ssh to a Telnet device through the channel gets its shell, signed in by
// Beacon: the lines it types reach the device, a command rule refuses one, the session is recorded with
// the agent's lines as its commands, and it ends with exit status 0 when the device closes it. An access
// rule without shell refuses it.
func TestTelnetAgentSSH(t *testing.T) {
	e := telnetPeople(t)
	dev := e.telnetDeviceAt(t, "switch-1", "router", map[string]route{})
	e.keptLogin(t, "switch-1", TelnetLoginInput{})
	if _, err := e.st.SaveCommandRule(store.CommandRule{Name: "no reloads", Pattern: `^reload`, Action: store.CommandBlock, Priority: 1,
		Message: "reload in a change window"}, 0, "test", "test"); err != nil {
		t.Fatal(err)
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
	var out syncBuffer
	s.Stdout = &out
	in, _ := s.StdinPipe()
	if err := s.RequestPty("xterm-256color", 30, 100, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	waitOut := func(part string) {
		t.Helper()
		waitFor(t, "the agent's terminal to show "+part, func() bool { return strings.Contains(out.String(), part) })
	}
	waitOut("switch-1# ")
	_, _ = in.Write([]byte("show version\r"))
	waitOut("Uptime 3 days")
	_, _ = in.Write([]byte("reload\r"))
	waitOut("reload in a change window")
	_, _ = in.Write([]byte("exit\r"))
	if err := s.Wait(); err != nil {
		t.Errorf("the session's end: %v", err)
	}
	if got := dev.lines(); !slices.Equal(got, []string{"admin", telnetPassword, "show version", "exit"}) {
		t.Errorf("the device read %q", got)
	}
	if strings.Contains(out.String(), telnetPassword) {
		t.Error("the agent saw the password")
	}
	rec := waitSessions(t, e.st, 1)[0]
	if rec.Via != "ssh" || rec.Protocol != store.ProtocolTelnet || rec.SignedInAs != "admin" || rec.Kind != "shell" || rec.Agent != "claude-code" {
		t.Errorf("the record: %+v", rec)
	}
	full, _ := e.g.Session(rec.ID)
	var lines []string
	for _, c := range full.Commands {
		lines = append(lines, c.Command)
	}
	if !slices.Equal(lines, []string{"show version", "exit"}) || full.Commands[0].Output != "Beacon test switch 1.0\nUptime 3 days" {
		t.Errorf("the transcript: %+v", full.Commands)
	}

	e.ruled(t, store.AccessRule{Machines: store.MachineSelector{Names: []string{"switch-1"}}, Actions: []string{store.ActionExec}})
	cl2, err := e.client(t, "switch-1", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl2.Close()
	s2, _ := cl2.NewSession()
	var errb bytes.Buffer
	s2.Stderr = &errb
	if err := s2.Shell(); err == nil {
		if werr := s2.Wait(); werr == nil || !strings.Contains(errb.String(), "access rules do not allow") {
			t.Errorf("a shell with exec alone: %v %q", werr, errb.String())
		}
	}
	if r, err := e.g.Run(context.Background(), telnetAgent, "switch-1", RunInput{Command: "show version"}); err != nil || r.Stdout == "" {
		t.Errorf("run with exec alone: %+v %v", r, err)
	}
	e.noSecretAnywhere(t)
}

// TestTelnetJob: a job runs on Telnet devices as on machines, the group's devices with them: each
// device's run is done, with its output and no exit status, and the chat says how many ran so.
func TestTelnetJob(t *testing.T) {
	e := telnetPeople(t)
	ctx := context.Background()
	routes := map[string]route{}
	e.telnetDeviceAt(t, "switch-1", "router", routes)
	e.telnetDeviceAt(t, "switch-2", "router", routes)
	e.keptLogin(t, "switch-1", TelnetLoginInput{})
	e.keptLogin(t, "switch-2", TelnetLoginInput{})
	g, err := e.st.SaveMachineGroup(store.MachineGroup{Name: "Network"}, "alice", "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"switch-1", "switch-2"} {
		groups := []string{g.ID}
		if _, _, err := e.st.PatchMachineMetadata(m, store.MachineMetadataUpdate{Groups: &groups}, 0, "alice", "test", nil); err != nil {
			t.Fatal(err)
		}
	}
	j, err := e.g.StartJob(ctx, telnetAgent, JobInput{Command: "show version", Groups: []string{g.ID}})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := e.g.principal(telnetAgent)
	if j, err = e.g.WaitJob(ctx, p, j.ID, testWait); err != nil || j.State != store.JobDone || len(j.Results) != 2 {
		t.Fatalf("the job: %+v %v", j, err)
	}
	for _, r := range j.Results {
		if r.State != JobRan || r.Exit != nil || r.Output != "Beacon test switch 1.0\nUptime 3 days\n" || r.Session == "" {
			t.Errorf("a device's run: %+v", r)
		}
	}
	e.g.echo.flush(ctx, true)
	if !strings.Contains(e.bot.all(), "0 succeeded, 2 ran on Telnet devices, which report no exit status, 0 did not") {
		t.Errorf("the chat: %q", e.bot.all())
	}
	e.noSecretAnywhere(t)
}

// TestScrubber: the password is taken out of a stream however it is split, and what only begins like it
// passes once what follows shows it is not.
func TestScrubber(t *testing.T) {
	for _, parts := range [][]string{
		{"user admin password s3cret-Pa55 end"},
		{"user admin password s3c", "ret-Pa55 end"},
		{"s", "3", "c", "r", "e", "t", "-", "P", "a", "5", "5", " end"},
		{"s3cret-Pa55s3cret-Pa55"},
	} {
		s := &scrubber{secret: []byte(telnetPassword)}
		var out []byte
		for _, p := range parts {
			out = append(out, s.feed([]byte(p))...)
		}
		out = append(out, s.flush()...)
		if bytes.Contains(out, []byte(telnetPassword)) || !bytes.Contains(out, scrubbed) {
			t.Errorf("%q: %q", parts, out)
		}
	}
	s := &scrubber{secret: []byte(telnetPassword)}
	if out := s.feed([]byte("switch-1# s3")); string(out) != "switch-1# " || string(s.flush()) != "s3" {
		t.Errorf("a start held back: %q", out)
	}
}
