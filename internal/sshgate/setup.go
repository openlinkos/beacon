package sshgate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Setting a machine up from Beacon, as JumpServer pushes accounts: who may change the machine
// gives, once, a login on it that may act as root (root itself, or an account with sudo), and Beacon
// signs in with it, checks that the machine shows its pinned host key, and runs what the machine's drawer
// says to run (machineSetup): the certificate authority trusted for the machine's accounts alone, and
// the accounts. Beacon keeps nothing of the login: it is in no log, audit entry, chat message or answer,
// and is used for this one connection.

// SetupInput is the login Beacon signs in to the machine with, once: a password or a private key (with
// its passphrase, if any), and the password sudo asks for when it is not the login's.
type SetupInput struct {
	Username     string `json:"username"`
	Password     string `json:"password,omitempty"`
	PrivateKey   string `json:"private_key,omitempty"`
	Passphrase   string `json:"passphrase,omitempty"`
	SudoPassword string `json:"sudo_password,omitempty"`
}

// SetupResult is what the machine said while it was set up, and Check SSH run afterwards.
type SetupResult struct {
	Machine string   `json:"machine"`
	Output  string   `json:"output"`
	Check   SSHCheck `json:"check"`
}

var setupUserRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)

// ErrSetupFailed is a setup the machine refused or that did not finish; the message says what it said.
var ErrSetupFailed = errors.New("the machine was not set up")

// setupOutputMax is the most of the machine's output a setup keeps.
const setupOutputMax = 16 << 10

// givesLogins reports whether who may hand Beacon a login of a machine, a device or a database: a person, an
// agent, or beacon on the host; not a token of its own, nor a browser extension's credential.
func (g *Gate) givesLogins(who Actor) bool {
	p, ok := g.livePrincipal(who)
	return cli(who) || ok && p.ActsForPerson() && !p.Device()
}

// SetupMachine sets up a machine Beacon dials with a login given once, for who may give one (givesLogins)
// and change the machine (machines:write and access to all machines; who administers for a critical one).
func (g *Gate) SetupMachine(ctx context.Context, who Actor, name string, in SetupInput) (SetupResult, error) {
	if !g.givesLogins(who) {
		return SetupResult{}, fmt.Errorf("%w: a token of its own does not set a machine up with a login", ErrForbidden)
	}
	m, ok := g.d.Store.Machine(name)
	if !ok {
		return SetupResult{}, fmt.Errorf("%w called %q", ErrNoMachine, name)
	}
	if err := g.mayChange(who, machineChange{critical: m.Critical}); err != nil {
		return SetupResult{}, err
	}
	if m.Telnet() { // nothing to set up: Beacon signs in with the login it keeps (telnet_login.go)
		return SetupResult{}, telnetError(m)
	}
	if !setupUserRe.MatchString(in.Username) {
		return SetupResult{}, fmt.Errorf("%w: username is an account on the machine", ErrBadInput)
	}
	if (in.Password == "") == (in.PrivateKey == "") || len(in.Password) > 1024 || len(in.PrivateKey) > 16<<10 || len(in.SudoPassword) > 1024 ||
		strings.ContainsAny(in.SudoPassword+in.Password, "\n\r") {
		return SetupResult{}, fmt.Errorf("%w: give a password or a private key, one of them", ErrBadInput)
	}
	var auth []ssh.AuthMethod
	if in.PrivateKey != "" {
		var signer ssh.Signer
		var err error
		if in.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(in.PrivateKey), []byte(in.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(in.PrivateKey))
		}
		if err != nil {
			return SetupResult{}, fmt.Errorf("%w: the private key does not parse, or its passphrase is wrong", ErrBadInput)
		}
		auth = append(auth, ssh.PublicKeys(signer))
	} else {
		pw := in.Password
		auth = append(auth, ssh.Password(pw), ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
			out := make([]string, len(qs))
			for i := range qs {
				out[i] = pw
			}
			return out, nil
		}))
	}
	if err := g.requireLeader(); err != nil {
		return SetupResult{}, err
	}
	hk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(m.HostKey))
	if err != nil {
		return SetupResult{}, fmt.Errorf("%w: the pinned host key of %s does not parse", ErrUnreachable, m.Name)
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// Through a gateway, the gateway's hop is Beacon's own certificate, as for any connection; the login
	// given is for the machine alone.
	nc, err := g.reach(ctx, &m, who, newID(g.now()))
	if err != nil {
		if m.Connector() {
			err = fmt.Errorf("%w: %s: %v", ErrUnreachable, m.Name, err) //nolint:errorlint // one wrapped error is enough
		}
		return SetupResult{}, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = nc.SetDeadline(dl)
	}
	cfg := &ssh.ClientConfig{User: in.Username, Auth: auth, HostKeyCallback: ssh.FixedHostKey(hk), HostKeyAlgorithms: algorithms(hk), Timeout: 15 * time.Second}
	c, chans, reqs, err := ssh.NewClientConn(nc, m.Address, cfg)
	if err != nil {
		_ = nc.Close()
		if strings.Contains(err.Error(), "host key mismatch") {
			return SetupResult{}, fmt.Errorf("%w: %s did not show its pinned host key; nothing was sent", ErrUnreachable, where(m))
		}
		if connectionFailed(err) {
			return SetupResult{}, fmt.Errorf("%w: %s: %v", ErrUnreachable, where(m), err) //nolint:errorlint // one wrapped error is enough
		}
		return SetupResult{}, fmt.Errorf("%w: %s did not accept the login for %s", ErrSetupFailed, m.Name, in.Username)
	}
	client := ssh.NewClient(c, chans, reqs)
	defer func() { _ = client.Close() }()

	script := "set -e\nPATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:$PATH\n" + g.setupScript(m)
	command, stdin := "sh -s", script
	if in.Username != rootUser {
		if setupRun(client, "sudo -n true", "", io.Discard) == nil {
			command = "sudo -n sh -s"
		} else {
			sudo := in.SudoPassword
			if sudo == "" {
				sudo = in.Password
			}
			if sudo == "" {
				return SetupResult{}, fmt.Errorf("%w: sudo asks %s for a password; give it", ErrSetupFailed, in.Username)
			}
			command, stdin = "sudo -S -p '' sh -s", sudo+"\n"+script
		}
	}
	var out lockedBuffer
	runErr := setupRun(client, command, stdin, &out)
	output := clean(out.String())
	if len(output) > setupOutputMax {
		output = output[len(output)-setupOutputMax:]
	}
	by := in.Username
	if by != rootUser {
		by += " with sudo"
	}
	detail := "ran Beacon's setup script as " + by
	if runErr != nil {
		detail += ", failed"
	}
	if err := g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "machine_setup", Target: m.Name, Detail: detail}); err != nil {
		return SetupResult{}, err
	}
	if runErr != nil {
		return SetupResult{Machine: m.Name, Output: output}, fmt.Errorf("%w: %s: %s", ErrSetupFailed, m.Name, setupSaid(output, runErr))
	}
	g.post(ctx, i18n.T(g.lang(), "%s set up machine %s with a login as %s", who.Name, m.Name, in.Username))
	check, err := g.CheckSSH(context.WithoutCancel(ctx), who, m.Name, "", "")
	if err != nil {
		return SetupResult{Machine: m.Name, Output: output}, nil // the setup is done; the check, which failed to run, is left out
	}
	return SetupResult{Machine: m.Name, Output: output, Check: check}, nil
}

// setupScript is what a setup runs as root: the machine's setup lines.
func (g *Gate) setupScript(m store.Machine) string {
	if g.testSetupScript != nil {
		return g.testSetupScript(m)
	}
	return g.machineSetup(m)
}

// setupRun runs a command of the setup on the client, with stdin, and reports how it ended.
func setupRun(c *ssh.Client, command, stdin string, out io.Writer) error {
	s, err := c.NewSession()
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	s.Stdout, s.Stderr = out, out
	s.Stdin = strings.NewReader(stdin)
	return s.Run(command)
}

// setupSaid is the last line the machine said, or how the command ended.
func setupSaid(output string, err error) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	return err.Error()
}

// lockedBuffer is a buffer that the session's stdout and stderr write to at once.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
