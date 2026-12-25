package sshgate

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// tokenClient signs in to the channel as user with a connection token's secret, by password, or by
// keyboard-interactive sign-in when kbd is set, as OpenSSH's ssh does by default.
func (e *env) tokenClient(t *testing.T, user, secret string, kbd bool) (*ssh.Client, error) {
	t.Helper()
	auth := ssh.Password(secret)
	if kbd {
		auth = ssh.KeyboardInteractive(func(_, _ string, questions []string, echos []bool) ([]string, error) {
			if len(questions) != 1 || questions[0] != connectPrompt || echos[0] {
				return nil, errors.New("an unexpected prompt")
			}
			return []string{secret}, nil
		})
	}
	return ssh.Dial("tcp", e.addr, &ssh.ClientConfig{User: user, Auth: []ssh.AuthMethod{auth},
		HostKeyCallback: ssh.FixedHostKey(e.g.d.HostKey.PublicKey()), Timeout: 5 * time.Second})
}

// runOn runs cmd on a client's connection and returns its stdout, its stderr and its exit status.
func runOn(t *testing.T, cl *ssh.Client, cmd string) (string, string, int) {
	t.Helper()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var out, errb bytes.Buffer
	s.Stdout, s.Stderr = &out, &errb
	if err := s.Run(cmd); err != nil {
		var ee *ssh.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("run %q: %v", cmd, err)
		}
		return out.String(), errb.String(), ee.ExitStatus()
	}
	return out.String(), errb.String(), 0
}

// openOn starts a long command on a client's connection and returns a channel closed when it ends.
func openOn(t *testing.T, cl *ssh.Client) <-chan struct{} {
	t.Helper()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = s.Run("sleep 30")
		close(done)
	}()
	return done
}

// signInLog waits for n entries of the SSH sign-in log and returns them, the newest first.
func signInLog(t *testing.T, st *store.Store, n int) []store.SignIn {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got, total, _ := st.SignIns(store.SignInFilter{Kind: store.SignInSSH})
		if total >= n || time.Now().After(deadline) {
			return got
		}
	}
}

// TestConnectToken: a person makes a connection token for a machine as an account and signs in with
// their own SSH client, by password and by keyboard-interactive sign-in, as that user name alone. The
// session is theirs and recorded; the sign-ins count; a wrong token, and a right one for another user
// name, get the same refusal a wrong key does; the sign-in log, the audit log and the chat have it all.
// Agents and tokens get none.
func TestConnectToken(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	alice, _ := e.people(t)
	e.accounts(t) // box: beacon (the default) and deploy
	ctx := context.Background()
	info := store.SessionInfo{Address: "192.0.2.7", UserAgent: "test", Method: "console"}

	issued, err := e.g.CreateConnectToken(ctx, alice, ConnectTokenInput{Machine: "box", Account: "deploy"}, "ssh.example.com:17002", info)
	if err != nil {
		t.Fatal(err)
	}
	tok, secret := issued.Token, issued.Password
	if !strings.HasPrefix(secret, store.ConnectPrefix) || tok.Machine != "box" || tok.Account != "deploy" || tok.User != "deploy@box" ||
		tok.Kind != store.ConnectMachine || tok.Uses != ConnectUses || tok.Used != 0 || tok.Expires.Sub(tok.Created) != time.Hour ||
		tok.FirstUse.Sub(tok.Created) != store.ConnectFirstUse {
		t.Fatalf("issued: %+v", issued)
	}
	if c := issued.Commands; c == nil || c.SSH != "ssh -p 17002 -o PubkeyAuthentication=no deploy@box@ssh.example.com" ||
		c.SFTP != "sftp -P 17002 -o PubkeyAuthentication=no deploy@box@ssh.example.com" ||
		c.SCP != "scp -P 17002 -o PubkeyAuthentication=no FILE deploy@box@ssh.example.com:/tmp/" ||
		c.Forward != "ssh -p 17002 -o PubkeyAuthentication=no -N -L 5433:127.0.0.1:5432 deploy@box@ssh.example.com" {
		t.Errorf("commands: %+v", c)
	}
	if issued.Host != "ssh.example.com" || issued.Port != 17002 || issued.KnownHosts != "[ssh.example.com]:17002 "+e.g.HostKey() ||
		issued.HostKeyFingerprint != ssh.FingerprintSHA256(e.g.d.HostKey.PublicKey()) {
		t.Errorf("where: %+v", issued)
	}
	if !strings.Contains(e.bot.all(), "alice made a connection token for deploy@box") {
		t.Errorf("chat: %q", e.bot.all())
	}

	// by password, and by keyboard-interactive sign-in: the person's own session, recorded
	cl, err := e.tokenClient(t, "deploy@box", secret, false)
	if err != nil {
		t.Fatal(err)
	}
	if out, _, code := runOn(t, cl, "printf by-password"); out != "by-password" || code != 0 {
		t.Fatalf("by password: %q %d", out, code)
	}
	_ = cl.Close()
	cl, err = e.tokenClient(t, "deploy@box", secret, true)
	if err != nil {
		t.Fatal(err)
	}
	if out, _, code := runOn(t, cl, "printf by-keyboard"); out != "by-keyboard" || code != 0 {
		t.Fatalf("by keyboard-interactive sign-in: %q %d", out, code)
	}
	_ = cl.Close()
	recs := waitSessions(t, e.st, 2)
	for _, r := range recs {
		if r.Agent != "alice" || r.Principal != "user:alice" || r.Credential != "connect:"+tok.ID || r.Machine != "box" || r.Account != "deploy" ||
			r.Via != "ssh" || r.Recording == "" {
			t.Errorf("session: %+v", r)
		}
	}

	// the user name it was made for and nothing else; a wrong token says no more than a wrong key
	_, unknown := e.tokenClient(t, "deploy@box", store.ConnectPrefix+strings.Repeat("A", 32), false)
	for _, user := range []string{"box", "beacon@box", "alice", "deploy@box@box"} {
		cl, err := e.tokenClient(t, user, secret, false)
		if err == nil {
			_ = cl.Close()
			t.Fatalf("the token signed in as %s", user)
		}
		if unknown == nil || err.Error() != unknown.Error() {
			t.Errorf("as %s: %v; a wrong token: %v", user, err, unknown)
		}
	}
	if cl, err := e.client(t, "deploy@box", testutil.Signer(t)); err == nil {
		_ = cl.Close()
		t.Fatal("an unknown key signed in")
	}
	if got := e.st.ConnectTokens("alice"); len(got) != 1 || got[0].Used != 2 {
		t.Errorf("sign-ins counted: %+v", got)
	}

	// the sign-in log: each sign-in, and each refusal, a genuine token's under its owner
	log := signInLog(t, e.st, 8)
	byDetail := map[string]store.SignIn{}
	for _, si := range log {
		byDetail[si.Detail] = si
	}
	if si := byDetail["deploy@box"]; si.Username != "alice" || si.Method != store.MethodConnect || si.Result != store.SignInSuccess {
		t.Errorf("a sign-in with the token: %+v", log)
	}
	if si := byDetail["beacon@box: "+store.ConnectOtherUser]; si.Username != "alice" || si.Method != store.MethodConnect || si.Result != store.SignInRefused {
		t.Errorf("the token for another user name: %+v", log)
	}
	if si := byDetail[store.ConnectUnknown]; si.Username != "deploy@box" || si.Method != store.MethodConnect || si.Result != store.SignInRefused {
		t.Errorf("a wrong token: %+v", log)
	}

	// the audit log
	if countAudit(e.st, "connection_token_create") != 1 || countAudit(e.st, "connection_token_use") != 2 {
		t.Errorf("audit: %+v", e.st.AuditLog(20))
	}
	var uses []string
	for _, a := range e.st.AuditLog(20) {
		if strings.Contains(a.Detail, secret) || strings.Contains(a.Target, secret) {
			t.Fatalf("the secret is in the audit log: %+v", a)
		}
		if a.Action == "connection_token_use" {
			if a.Actor != "alice" || a.Via != "ssh" || a.Target != "box" {
				t.Errorf("use: %+v", a)
			}
			uses = append(uses, a.Detail)
		}
	}
	if all := strings.Join(uses, "\n"); !strings.Contains(all, "deploy@box: connection token "+tok.ID+", sign-in 1 of 10, from ") ||
		!strings.Contains(all, "sign-in 2 of 10") {
		t.Errorf("uses: %q", all)
	}

	// people only
	agent := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	if _, err := e.g.CreateConnectToken(ctx, agent, ConnectTokenInput{Machine: "box"}, "", info); !errors.Is(err, store.ErrPersonOnly) {
		t.Errorf("a token made one: %v", err)
	}
	if _, err := e.g.ConnectTokens(agent); !errors.Is(err, store.ErrPersonOnly) {
		t.Errorf("a token listed them: %v", err)
	}

	// bounds, and only what the person may use
	for _, in := range []ConnectTokenInput{{Machine: "box", Minutes: 4}, {Machine: "box", Minutes: 24*60 + 1}, {Machine: "box", Uses: -1},
		{Machine: "box", Uses: ConnectMaxUses + 1}} {
		if _, err := e.g.CreateConnectToken(ctx, alice, in, "", info); !errors.Is(err, ErrBadInput) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if _, err := e.g.CreateConnectToken(ctx, alice, ConnectTokenInput{Machine: "box", Account: "root"}, "", info); !errors.Is(err, ErrDenied) {
		t.Errorf("an account the machine has not: %v", err)
	}
	if _, err := e.g.CreateConnectToken(ctx, alice, ConnectTokenInput{Machine: "nowhere"}, "", info); !errors.Is(err, ErrNoMachine) {
		t.Errorf("no such machine: %v", err)
	}
	// without the channel's public address: no lines to copy, the password all the same
	if out, err := e.g.CreateConnectToken(ctx, alice, ConnectTokenInput{Machine: "box"}, "", info); err != nil || out.Commands != nil ||
		out.Password == "" || out.Token.User != "beacon@box" {
		t.Errorf("without an address: %+v %v", out, err)
	}
}

// TestConnectTokenEnds: a token signs in as many times as it allows, the first within five minutes; what
// it opened closes when it ends, or when its person revokes it, and it signs in no more.
func TestConnectTokenEnds(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	alice, _ := e.people(t)
	ctx := context.Background()
	issue := func(in ConnectTokenInput) ConnectTokenIssued {
		t.Helper()
		in.Machine = "box"
		out, err := e.g.CreateConnectToken(ctx, alice, in, "", store.SessionInfo{})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	refused := func(secret, why string) {
		t.Helper()
		if cl, err := e.tokenClient(t, "beacon@box", secret, false); err == nil {
			_ = cl.Close()
			t.Fatalf("signed in %s", why)
		}
	}

	// once
	once := issue(ConnectTokenInput{Uses: 1})
	cl, err := e.tokenClient(t, "beacon@box", once.Password, false)
	if err != nil {
		t.Fatal(err)
	}
	if out, _, _ := runOn(t, cl, "printf once"); out != "once" {
		t.Fatalf("once: %q", out)
	}
	// the connection carries more than one session; a second sign-in is refused
	if out, _, _ := runOn(t, cl, "printf again"); out != "again" {
		t.Fatalf("a second session on the connection: %q", out)
	}
	_ = cl.Close()
	refused(once.Password, "twice with a token for one sign-in")

	// not used within five minutes
	late := issue(ConnectTokenInput{})
	e.clock.add(store.ConnectFirstUse + time.Second)
	refused(late.Password, "for the first time after five minutes")

	// revoked: what it opened closes at once, and it signs in no more
	revoked := issue(ConnectTokenInput{})
	e.waitOpen(t, 0)
	cl, err = e.tokenClient(t, "beacon@box", revoked.Password, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	done := openOn(t, cl)
	e.waitOpen(t, 1)
	alive(t, done, "nothing changed")
	if n := e.g.Recheck(); n != 0 {
		t.Fatalf("Recheck closed %d with nothing changed", n)
	}
	v, err := e.g.RevokeConnectToken(ctx, alice, revoked.Token.ID)
	if err != nil || v.Used != 1 {
		t.Fatalf("revoke: %+v %v", v, err)
	}
	ended(t, done, "revoking its connection token")
	refused(revoked.Password, "after it was revoked")
	if _, err := e.g.RevokeConnectToken(ctx, alice, revoked.Token.ID); !errors.Is(err, ErrNoConnectToken) {
		t.Errorf("revoked twice: %v", err)
	}
	if countAudit(e.st, "connection_token_revoke") != 1 || !strings.Contains(e.bot.all(), "alice revoked a connection token for beacon@box") {
		t.Errorf("revoking was not recorded: %+v", e.st.AuditLog(20))
	}

	// ended: what it opened closes, and it signs in no more
	short := issue(ConnectTokenInput{Minutes: ConnectMinMinutes})
	e.waitOpen(t, 0)
	cl, err = e.tokenClient(t, "beacon@box", short.Password, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	done = openOn(t, cl)
	e.waitOpen(t, 1)
	e.clock.add(time.Duration(ConnectMinMinutes) * time.Minute)
	e.g.Recheck()
	ended(t, done, "the end of its connection token")
	refused(short.Password, "after it ended")
	list, err := e.g.ConnectTokens(alice)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if x.ID == short.Token.ID || x.ID == revoked.Token.ID {
			t.Errorf("listed after it ended: %+v", x)
		}
	}
	if len(list) != 2 { // once, used up, and late, unused: they end when their hour does
		t.Errorf("listed: %+v", list)
	}
}

// TestConnectTokenAccessRules: a connection with a token is its person's, checked against the access
// rules at sign-in and while it is open, as with a key.
func TestConnectTokenAccessRules(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	_, bob := e.people(t) // an operator, whom the rule for everyone gives every machine
	ctx := context.Background()
	other := store.Machine{Name: "other", Address: e.nat.addr, User: "beacon",
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(e.nat.hostKey.PublicKey())))}
	if err := e.st.PutMachine(other); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.SaveAccessRule(store.AccessRule{Name: "bob's other", Subjects: []store.Subject{{Kind: store.SubjectPerson, Name: "bob"}},
		Machines: store.MachineSelector{Names: []string{"other"}}}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	issued, err := e.g.CreateConnectToken(ctx, bob, ConnectTokenInput{Machine: "box"}, "", store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	cl, err := e.tokenClient(t, "beacon@box", issued.Password, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	done := openOn(t, cl)
	e.waitOpen(t, 1)
	if _, err := e.st.DeleteAccessRule(store.EveryoneRuleID, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	e.g.Recheck()
	ended(t, done, "the access rule that gave the machine")
	// the token still signs in, as bob's key would while he reaches some machine, and the channel says
	// why he may not reach this one
	cl2, err := e.tokenClient(t, "beacon@box", issued.Password, false)
	if err != nil {
		t.Fatal(err)
	}
	defer cl2.Close()
	if _, stderr, code := runOn(t, cl2, "printf no"); code != 1 || !strings.Contains(stderr, "beacon: ") {
		t.Errorf("without access: %q %d", stderr, code)
	}
	if _, err := e.g.CreateConnectToken(ctx, bob, ConnectTokenInput{Machine: "box"}, "", store.SessionInfo{}); !errors.Is(err, ErrForbidden) {
		t.Errorf("a token for a machine bob does not reach: %v", err)
	}
}

// fakeConn is the connection metadata a sign-in callback reads.
type fakeConn struct{ user string }

func (c fakeConn) User() string          { return c.user }
func (c fakeConn) SessionID() []byte     { return nil }
func (c fakeConn) ClientVersion() []byte { return nil }
func (c fakeConn) ServerVersion() []byte { return nil }
func (c fakeConn) RemoteAddr() net.Addr  { return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 9)} }
func (c fakeConn) LocalAddr() net.Addr   { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

// TestConnectTokenLockout: each wrong token counts against its address as a failed handshake does; a
// locked address has even a right token refused unread, so it makes no sign-in.
func TestConnectTokenLockout(t *testing.T) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	alice, _ := e.people(t)
	issued, err := e.g.CreateConnectToken(context.Background(), alice, ConnectTokenInput{Machine: "box"}, "", store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	const addr = "192.0.2.9"
	for range maxFails - 1 {
		if perms, refused := e.g.signInWithToken(fakeConn{"beacon@box"}, addr, store.ConnectPrefix+"wrong"); perms != nil || refused == nil {
			t.Fatal("a wrong token signed in")
		}
	}
	if e.g.blocked(addr) {
		t.Fatal("blocked too soon")
	}
	if perms, _ := e.g.signInWithToken(fakeConn{"beacon@box"}, addr, issued.Password); perms == nil {
		t.Fatal("the right token was refused before the lockout")
	}
	_, _ = e.g.signInWithToken(fakeConn{"beacon@box"}, addr, "wrong")
	if !e.g.blocked(addr) {
		t.Fatalf("not blocked after %d wrong tokens", maxFails)
	}
	perms, refused := e.g.signInWithToken(fakeConn{"beacon@box"}, addr, issued.Password)
	if perms != nil || refused == nil || !strings.Contains(refused.Detail, "too many") {
		t.Fatalf("a locked address signed in: %+v %+v", perms, refused)
	}
	if got := e.st.ConnectTokens("alice"); len(got) != 1 || got[0].Used != 1 {
		t.Errorf("the refused sign-in was counted: %+v", got)
	}
	// another address is not held back
	if perms, _ := e.g.signInWithToken(fakeConn{"beacon@box"}, "192.0.2.10", issued.Password); perms == nil {
		t.Error("another address was held back")
	}
}
