package sshgate

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

func readinessSSHD(host ssh.Signer, ca ssh.PublicKey, channels *atomic.Int64) func(net.Conn) {
	cfg := &ssh.ServerConfig{NoClientAuth: ca == nil}
	if ca != nil {
		check := ssh.CertChecker{IsUserAuthority: func(k ssh.PublicKey) bool { return bytes.Equal(k.Marshal(), ca.Marshal()) }}
		cfg.PublicKeyCallback = check.Authenticate
	}
	cfg.AddHostKey(host)
	return func(nc net.Conn) {
		defer func() { _ = nc.Close() }()
		_, incoming, requests, err := ssh.NewServerConn(nc, cfg)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(requests)
		for ch := range incoming {
			channels.Add(1)
			_ = ch.Reject(ssh.Prohibited, "the test SSH service has no session or forwarding channels")
		}
	}
}

func readinessListen(t *testing.T, serve func(net.Conn)) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(nc)
		}
	}()
	return ln
}

func TestMachineSSHCheckDirect(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	host, other := testutil.Signer(t), testutil.Signer(t)
	trusted := e.g.d.CA.PublicKey()
	channels := &atomic.Int64{}
	for _, tt := range []struct {
		name  string
		pin   ssh.Signer
		ca    ssh.PublicKey
		state SSHCheckStatus
	}{
		{"ready", host, trusted, SSHCheckReady},
		{"rejected-certificate", host, other.PublicKey(), SSHCheckAuthenticationIncomplete},
		{"different-host-key", other, trusted, SSHCheckHostKeyMismatch},
		{"no-certificate-used", host, nil, SSHCheckAuthenticationSkipped},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ln := readinessListen(t, readinessSSHD(host, tt.ca, channels))
			machine := store.Machine{Name: tt.name, Address: ln.Addr().String(), User: "beacon", HostKey: authorized(tt.pin)}
			if err := e.st.PutMachine(machine); err != nil {
				t.Fatal(err)
			}
			// one machine, one record: the next case's machine pins the same host key
			t.Cleanup(func() { _ = e.st.DeleteMachine(machine.Name) })
			result, err := e.g.CheckSSH(t.Context(), who, machine.Name, "", "")
			if err != nil || result.Status != tt.state || result.Route != "direct" || result.Machine != tt.name ||
				result.CheckedAt.IsZero() || result.ID == "" {
				t.Fatalf("SSH check = %+v, %v", result, err)
			}
			audit := e.st.AuditLog(2)
			if len(audit) != 2 || audit[0].Action != "machine_ssh_check" || audit[0].Target != tt.name ||
				audit[0].Via != "mcp" || audit[0].Actor != who.Name || audit[0].Detail != result.ID+" "+string(tt.state)+" as beacon" ||
				audit[1].Detail != result.ID+" started as beacon" {
				t.Fatalf("audit = %+v", audit)
			}
		})
	}
	if channels.Load() != 0 || len(e.st.Sessions(1, nil)) != 0 || len(e.recordings()) != 0 {
		t.Fatal("the check opened a remote channel or created session evidence")
	}
	e.g.echo.flush(t.Context(), true)
	if !strings.Contains(e.bot.all(), "verified the machine's host key and SSH certificate login") {
		t.Fatalf("missing audit chat echo: %s", e.bot.all())
	}
}

// TestDialTellsRefusalFromUnreachable checks that a machine which shows its pinned host key and then
// refuses the account's certificate (no such account, or a certificate authority its sshd does not
// trust) is ErrAuthRefused, saying what to check, while a connection that fails, before or during
// authentication, or a different host key stays ErrUnreachable; the right certificate gets in.
func TestDialTellsRefusalFromUnreachable(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	host, other := testutil.Signer(t), testutil.Signer(t)
	channels := &atomic.Int64{}
	dial := func(serve func(net.Conn), pin ssh.Signer) (*ssh.Client, error) {
		ln := readinessListen(t, serve)
		m := store.Machine{Name: "web-1", Address: ln.Addr().String(), User: "deploy", HostKey: authorized(pin)}
		return e.g.dial(t.Context(), m, who, "test")
	}

	_, err := dial(readinessSSHD(host, other.PublicKey(), channels), host)
	if !errors.Is(err, ErrAuthRefused) || errors.Is(err, ErrUnreachable) || ErrorCode(err) != "machine.auth_refused" ||
		!strings.Contains(err.Error(), "web-1 did not accept it for deploy") || !strings.Contains(err.Error(), AddMachineDocs) {
		t.Errorf("a machine refusing the certificate: %v", err)
	}

	c, err := dial(readinessSSHD(host, e.g.d.CA.PublicKey(), channels), host)
	if err != nil {
		t.Fatalf("a machine trusting Beacon's certificates: %v", err)
	}
	_ = c.Close()

	for name, tc := range map[string]struct {
		serve func(net.Conn)
		pin   ssh.Signer
	}{
		"closed before the handshake": {func(nc net.Conn) { _ = nc.Close() }, host},
		"a different host key":        {readinessSSHD(host, e.g.d.CA.PublicKey(), channels), other},
		"dropped during authentication": {func(nc net.Conn) {
			cfg := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
				_ = nc.Close()
				return nil, errors.New("gone")
			}}
			cfg.AddHostKey(host)
			_, _, _, _ = ssh.NewServerConn(nc, cfg)
		}, host},
	} {
		if _, err := dial(tc.serve, tc.pin); !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrAuthRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestGettingInIsACheck: a sign-in to a machine through Beacon is a check of that account that passed, so
// that a machine someone works on does not stay failing until the next check on the schedule. A refused one
// leaves what the last check found, and so does a machine that lets Beacon in without its certificate.
func TestGettingInIsACheck(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	host, other := testutil.Signer(t), testutil.Signer(t)
	channels := &atomic.Int64{}
	for _, tt := range []struct {
		name    string
		ca      ssh.PublicKey
		account string
		want    map[string]SSHCheckStatus
	}{
		{"let-in", e.g.d.CA.PublicKey(), "deploy", map[string]SSHCheckStatus{"deploy": SSHCheckReady, "root": SSHCheckTimedOut}},
		{"another-account", e.g.d.CA.PublicKey(), "root", map[string]SSHCheckStatus{"deploy": SSHCheckTimedOut, "root": SSHCheckReady}},
		{"refused", other.PublicKey(), "deploy", map[string]SSHCheckStatus{"deploy": SSHCheckTimedOut, "root": SSHCheckTimedOut}},
		{"no-certificate-used", nil, "deploy", map[string]SSHCheckStatus{"deploy": SSHCheckTimedOut, "root": SSHCheckTimedOut}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ln := readinessListen(t, readinessSSHD(host, tt.ca, channels))
			if err := e.st.PutMachine(store.Machine{Name: tt.name, Address: ln.Addr().String(), User: "deploy", HostKey: authorized(host),
				Accounts: []store.MachineAccount{{Name: "deploy"}, {Name: "root"}}}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = e.st.DeleteMachine(tt.name) })
			m, _ := e.st.Machine(tt.name)
			for account := range tt.want {
				if _, _, err := e.st.SetMachineConnectivity(m.Name, m.Registration(), account, string(SSHCheckTimedOut), time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			m.User = tt.account
			if c, err := e.g.dial(t.Context(), m, who, "test"); err == nil {
				_ = c.Close()
			}
			kept := e.st.MachineConnectivity()[tt.name]
			for account, want := range tt.want {
				if run, ok := kept.Last(account); !ok || run.Status != string(want) {
					t.Errorf("%s as %s: %+v, want %s", tt.name, account, run, want)
				}
			}
		})
	}
}

func TestMachineSSHCheckNAT(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	connectorKey := testutil.Signer(t)
	e.addConnector(t, "nat-box", connectorKey, authorized(e.nat.hostKey))
	out, err := e.g.CheckSSH(t.Context(), who, "nat-box", "", "")
	if err != nil || out.Status != SSHCheckDisconnected || out.Route != "connector" {
		t.Fatalf("offline connector: %+v, %v", out, err)
	}
	channels := &atomic.Int64{}
	cl := e.connectOutTo(t, "nat-box", connectorKey, readinessSSHD(e.nat.hostKey, e.g.d.CA.PublicKey(), channels))
	out, err = e.g.CheckSSH(t.Context(), who, "nat-box", "", "")
	if err != nil || out.Status != SSHCheckReady || out.Route != "connector" || channels.Load() != 0 {
		t.Fatalf("connected machine: %+v, %v, downstream channels %d", out, err, channels.Load())
	}
	_ = cl.Close()
	waitFor(t, "the connector to disconnect", func() bool { return e.g.connectors.get("nat-box") == nil })
}

// deadline is a context whose deadline passes when the test closes passed.
type deadline struct {
	context.Context
	passed chan struct{}
}

func (d deadline) Done() <-chan struct{} { return d.passed }

func (d deadline) Err() error {
	select {
	case <-d.passed:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestMachineSSHCheckStopsAtDeadlineWithoutClosingConnector(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	connectorKey := testutil.Signer(t)
	e.addConnector(t, "nat-box", connectorKey, authorized(e.nat.hostKey))
	cl, err := e.client(t, "nat-box", connectorKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	incoming := cl.HandleChannelOpen("forwarded-tcpip")
	ok, _, err := cl.SendRequest("tcpip-forward", true, ssh.Marshal(struct {
		Addr string
		Port uint32
	}{"127.0.0.1", 22}))
	if err != nil || !ok {
		t.Fatalf("connector forward registration: %v, %v", ok, err)
	}
	type attempt struct {
		out SSHCheck
		err error
	}
	ctx := deadline{t.Context(), make(chan struct{})}
	done := make(chan attempt, 1)
	go func() {
		out, err := e.g.CheckSSH(ctx, who, "nat-box", "", "")
		done <- attempt{out, err}
	}()
	var pending ssh.NewChannel
	select {
	case pending = <-incoming:
	case <-time.After(testWait):
		t.Fatal("the connector saw no channel open")
	}
	close(ctx.passed) // while the connector does not answer
	select {
	case check := <-done:
		if check.err != nil || check.out.Status != SSHCheckTimedOut {
			t.Fatalf("stalled connector: %+v, %v", check.out, check.err)
		}
	case <-time.After(testWait):
		t.Fatal("the readiness check outlived the deadline without replying")
	}
	out, err := e.g.CheckSSH(t.Context(), who, "nat-box", "", "")
	if err != nil || out.Status != SSHCheckConnectorBusy {
		t.Fatalf("retry while connector has an outstanding check: %+v, %v", out, err)
	}
	if err := pending.Reject(ssh.ConnectionFailed, "the test SSH server refused the connection"); err != nil {
		t.Fatalf("the shared connector closed with the check: %v", err)
	}
	waitFor(t, "the outstanding check to close", func() bool {
		c := e.g.connectors.get("nat-box")
		return c != nil && !c.checking.Load()
	})
}

func TestMachineSSHCheckAdmissionAndRevocation(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	dials := &atomic.Int64{}
	checking := make(chan struct{})
	e.g.d.Dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		dials.Add(1)
		close(checking)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if _, err := e.g.CheckSSH(t.Context(), who, "box", "a-stale-registration", ""); !errors.Is(err, ErrMachineChanged) {
		t.Fatalf("stale enrolment should fail: %v", err)
	}
	e.g.SetLeader(func() bool { return false })
	if _, err := e.g.CheckSSH(t.Context(), who, "box", "", ""); !errors.Is(err, ErrStandby) {
		t.Fatalf("standby should fail: %v", err)
	}
	e.g.SetLeader(nil)
	if err := e.g.SetPaused(t.Context(), Actor{Name: "cli:root", Via: "cli"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.CheckSSH(t.Context(), who, "box", "", ""); !errors.Is(err, ErrPaused) {
		t.Fatalf("paused channel should fail: %v", err)
	}
	if dials.Load() != 0 {
		t.Fatal("a refused check reached the upstream machine")
	}
	if err := e.g.SetPaused(t.Context(), Actor{Name: "cli:root", Via: "cli"}, false); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := e.g.CheckSSH(t.Context(), who, "box", "", "")
		done <- err
	}()
	select {
	case <-checking:
	case <-time.After(testWait):
		t.Fatal("no authorised dial")
	}
	if err := e.st.RevokeToken("claude-code"); err != nil {
		t.Fatal(err)
	}
	e.g.Recheck()
	select {
	case err := <-done:
		if !errors.Is(err, ErrForbidden) {
			t.Fatalf("revocation must prevent a check from returning a result: %v", err)
		}
	case <-time.After(testWait):
		t.Fatal("revocation did not interrupt the upstream connection")
	}
	if audit := e.st.AuditLog(1); len(audit) != 1 || !strings.HasSuffix(audit[0].Detail, " interrupted as beacon") {
		t.Fatalf("revoked check audit = %+v", audit)
	}
}
