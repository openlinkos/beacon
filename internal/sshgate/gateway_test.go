package sshgate

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/testutil/ports"
)

// gatewayNet is a private network for the tests: a gateway machine Beacon reaches at gw.example.net
// (edge-gw, a test machine on loopback that answers from a documentation address), and a machine behind
// it, db, which only the gateway reaches, at 10.0.0.12:22 in its network.
type gatewayNet struct {
	e   *env
	gw  *target
	db  *target
	cli Actor
	ops Actor // a credential with access to all machines and machines:write, not an owner
}

func newGatewayNet(t *testing.T) *gatewayNet {
	t.Helper()
	e := setup(t)
	ca := e.g.d.CA.PublicKey()
	n := &gatewayNet{e: e, gw: newTarget(t, ca), db: newTarget(t, ca), cli: Actor{Name: "root", Via: "cli"}}
	n.gw.route("10.0.0.12:22", n.db.addr)
	e.routes(map[string]route{"gw.example.net:22": {to: n.gw.addr}})
	n.ops = e.token(t, "ops", store.AllAccess())
	if _, err := e.g.Add(context.Background(), n.ops, MachineInput{Name: "edge-gw", Address: "gw.example.net"}); err != nil {
		t.Fatal(err)
	}
	return n
}

// addDB adds db-1 behind edge-gw as who.
func (n *gatewayNet) addDB(t *testing.T, who Actor) Added {
	t.Helper()
	a, err := n.e.g.Add(context.Background(), who, MachineInput{Name: "db-1", Address: "10.0.0.12", Gateway: "edge-gw"})
	if err != nil {
		t.Fatalf("adding a machine behind the gateway: %v", err)
	}
	return a
}

// accepted are the certificates the test machine accepted.
func (tg *target) accepted() []*ssh.Certificate {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	return slices.Clone(tg.certs)
}

// ids are the key IDs of the certificates the test machine accepted.
func (tg *target) ids() string {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	return strings.Join(tg.keyIDs, ";")
}

// forwards are the addresses the test machine was asked to forward to, as asked.
func (tg *target) forwards() []string {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	return slices.Clone(tg.forwarded)
}

// route sets where the test machine's forward to addr goes in its own network.
func (tg *target) route(addr, to string) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	if tg.network == nil {
		tg.network = map[string]string{}
	}
	tg.network[addr] = to
}

// TestGatewayAddAndReach: a machine behind a gateway is added through it, its host keys learnt over a
// forward from the gateway to its address, and reached through it for sessions, commands, the tools,
// SFTP, port forwards and Check SSH. The gateway hop is Beacon's own certificate for the gateway's
// account, for forwarding alone; the session's record and recording name the gateway.
func TestGatewayAddAndReach(t *testing.T) {
	t.Parallel()
	needShell(t)
	n := newGatewayNet(t)
	e, ctx := n.e, context.Background()
	a := n.addDB(t, n.ops)
	m, _ := e.st.Machine("db-1")
	if m.Gateway != "edge-gw" || m.Address != "10.0.0.12:22" || m.HostKey != authorized(n.db.hostKey) || !strings.Contains(m.HostKeys, authorized(n.db.hostKey)) {
		t.Fatalf("the machine as added: %+v", m)
	}
	if a.Machine.Gateway != "edge-gw" || !strings.Contains(a.Setup, "beacon_ca.pub") {
		t.Errorf("what adding it answers: %+v", a)
	}
	if !slices.Contains(n.gw.forwards(), "10.0.0.12:22") {
		t.Errorf("the gateway was not asked for the machine's address as given: %v", n.gw.forwards())
	}
	if !audited(e.st, "machine_add", "db-1", "10.0.0.12:22 through the gateway edge-gw") {
		t.Errorf("the audit log: %+v", e.st.AuditLog(5))
	}
	if !strings.Contains(e.bot.all(), "added machine db-1 (10.0.0.12:22 through the gateway edge-gw)") {
		t.Errorf("the chat: %s", e.bot.all())
	}
	if d, err := e.g.Detail(n.cli, "edge-gw", ""); err != nil || !slices.Equal(d.Machine.GatewayFor, []string{"db-1"}) ||
		!strings.Contains(d.Setup, "AllowTcpForwarding") || !strings.Contains(d.Setup, "10.0.0.12:22") {
		t.Errorf("the gateway's page: %+v %v", d, err)
	}
	if l, _ := e.g.List(n.cli, ""); !slices.ContainsFunc(l.Machines, func(v MachineView) bool { return v.Name == "edge-gw" && slices.Equal(v.GatewayFor, []string{"db-1"}) }) {
		t.Errorf("the list does not say what goes through the gateway: %+v", l.Machines)
	}

	// a command through the channel, as an agent's ssh runs it
	if out, _, code := e.run(t, "db-1", "echo through"); out != "through\n" || code != 0 {
		t.Fatalf("a command through the gateway: %q %d", out, code)
	}
	recs := waitSessions(t, e.st, 1)
	if len(recs) != 1 || recs[0].Machine != "db-1" || recs[0].Gateway != "edge-gw" {
		t.Fatalf("the session's record: %+v", recs)
	}
	rc, err := e.g.Recording(recs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	head, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !strings.Contains(strings.SplitN(string(head), "\n", 2)[0], "claude-code on db-1 via gateway edge-gw") {
		t.Errorf("the recording's header does not name the route: %s", strings.SplitN(string(head), "\n", 2)[0])
	}
	// the gateway saw Beacon's own certificate for its account, for forwarding alone, naming the connection
	var hop *ssh.Certificate
	for _, c := range n.gw.accepted() {
		if strings.Contains(c.KeyId, "to db-1 (10.0.0.12:22) for claude-code via ssh") {
			hop = c
		}
	}
	if hop == nil {
		t.Fatalf("no gateway certificate for the session: %s", n.gw.ids())
	}
	if !slices.Equal(hop.ValidPrincipals, []string{"beacon"}) || hop.CriticalOptions["force-command"] != "false" ||
		len(hop.Extensions) != 1 || hop.Extensions["permit-port-forwarding"] != "" {
		t.Errorf("the gateway's certificate: principals %v, options %v, extensions %v", hop.ValidPrincipals, hop.CriticalOptions, hop.Extensions)
	}
	if ids := n.db.ids(); !strings.Contains(ids, "for claude-code via ssh") {
		t.Errorf("the machine's certificates: %s", ids)
	}

	// an interactive shell
	cl, err := e.client(t, "db-1", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var shell bytes.Buffer
	s.Stdout, s.Stdin = &shell, strings.NewReader("echo in-a-shell\nexit\n")
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	_ = s.Wait()
	if !strings.Contains(shell.String(), "in-a-shell") {
		t.Errorf("a shell through the gateway: %q", shell.String())
	}

	// a port forward through the machine, as ssh -L opens one
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		c, err := echo.Accept()
		if err == nil {
			_, _ = io.Copy(c, c)
			_ = c.Close()
		}
	}()
	fwd, err := cl.Dial("tcp", echo.Addr().String())
	if err != nil {
		t.Fatalf("a forward through the gateway's machine: %v", err)
	}
	_, _ = fwd.Write([]byte("ping"))
	got := make([]byte, 4)
	if _, err := io.ReadFull(fwd, got); err != nil || string(got) != "ping" {
		t.Errorf("the forward: %q %v", got, err)
	}
	_ = fwd.Close()
	_ = cl.Close()

	// the tools
	agent := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	if r, err := e.g.Run(ctx, agent, "db-1", RunInput{Command: "echo tool"}); err != nil || r.Stdout != "tool\n" {
		t.Errorf("run_command through the gateway: %+v %v", r, err)
	}
	if _, err := e.g.WriteFile(ctx, agent, "db-1", n.db.home+"/note.txt", "hello\n"); err != nil {
		t.Errorf("write_file through the gateway: %v", err)
	}
	if f, err := e.g.ReadFile(ctx, agent, "db-1", n.db.home+"/note.txt", 0, 0); err != nil || !strings.Contains(f.Content, "hello") {
		t.Errorf("read_file through the gateway: %+v %v", f, err)
	}

	// Check SSH, hop by hop
	if c, err := e.g.CheckSSH(ctx, agent, "db-1", "", ""); err != nil || c.Status != SSHCheckReady || c.Route != "gateway" || c.Gateway != "edge-gw" {
		t.Errorf("Check SSH through the gateway: %+v %v", c, err)
	}

	// SFTP, where the machine running the tests has an sftp-server to serve it
	if server := sftpServer(); server != "" {
		n.db.mu.Lock()
		n.db.sftp = server
		n.db.mu.Unlock()
		if _, err := e.g.UploadFile(ctx, agent, "db-1", "", "", n.db.home+"/up.txt", strings.NewReader("over sftp")); err != nil {
			t.Fatalf("an upload through the gateway: %v", err)
		}
		var down bytes.Buffer
		if err := e.g.DownloadFile(ctx, agent, "db-1", "", "", n.db.home+"/up.txt", func(int64) {}, &down); err != nil || down.String() != "over sftp" {
			t.Errorf("a download through the gateway: %q %v", down.String(), err)
		}
		l, err := e.g.ListFiles(ctx, agent, "db-1", "", "", n.db.home)
		if err != nil || !slices.ContainsFunc(l.Entries, func(f FileEntry) bool { return f.Name == "up.txt" }) {
			t.Errorf("a listing through the gateway: %+v %v", l, err)
		}
		sftp := e.st.Sessions(100, func(r store.SessionRecord) bool { return r.Kind == "sftp" })
		if len(sftp) == 0 || slices.ContainsFunc(sftp, func(r store.SessionRecord) bool { return r.Gateway != "edge-gw" }) {
			t.Errorf("the SFTP sessions do not name the gateway: %+v", sftp)
		}
	}
}

// TestGatewayThroughConnector: a machine behind NAT, reached through its own connector, is the gateway
// of a machine in its network.
func TestGatewayThroughConnector(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ca := e.g.d.CA.PublicKey()
	db := newTarget(t, ca)
	e.nat.route("10.0.0.12:22", db.addr)
	key := testutil.Signer(t)
	e.addConnector(t, "nat-box", key, authorized(e.nat.hostKey))
	e.connectOut(t, "nat-box", key)
	waitFor(t, "the connector", func() bool { return e.g.connectors.get("nat-box") != nil })
	if _, err := e.g.Add(context.Background(), e.token(t, "ops", store.AllAccess()), MachineInput{Name: "db-1", Address: "10.0.0.12:22", Gateway: "nat-box"}); err != nil {
		t.Fatalf("adding a machine behind a connector gateway: %v", err)
	}
	if out, _, code := e.run(t, "db-1", "echo via-connector"); out != "via-connector\n" || code != 0 {
		t.Fatalf("a command through a connector gateway: %q %d", out, code)
	}
}

// TestGatewayHops: a failure through a gateway says which hop failed: the gateway itself (unreachable,
// another host key, Beacon's certificate refused), the gateway's way on to the machine (refused, or no
// answer at the address), or the machine (another host key, the certificate refused); Check SSH names
// each.
func TestGatewayHops(t *testing.T) {
	t.Parallel()
	n := newGatewayNet(t)
	e, ctx := n.e, context.Background()
	n.addDB(t, n.ops)
	agent := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	db, _ := e.st.Machine("db-1")
	gw, _ := e.st.Machine("edge-gw")
	dial := func() error {
		m, _ := e.st.Machine("db-1")
		cl, err := e.g.dial(ctx, m, agent, "test")
		if err == nil {
			_ = cl.Close()
		}
		return err
	}
	check := func(want SSHCheckStatus) {
		t.Helper()
		if c, err := e.g.CheckSSH(ctx, agent, "db-1", "", ""); err != nil || c.Status != want || c.Route != "gateway" {
			t.Errorf("Check SSH: %+v %v, want %s", c, err, want)
		}
	}
	if err := dial(); err != nil {
		t.Fatalf("through a working gateway: %v", err)
	}

	// the gateway's sshd lets no one forward
	n.gw.mu.Lock()
	n.gw.prohibit = true
	n.gw.mu.Unlock()
	if err := dial(); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "the gateway edge-gw could not reach 10.0.0.12:22") ||
		!strings.Contains(err.Error(), "AllowTcpForwarding") {
		t.Errorf("a gateway that forwards nothing: %v", err)
	}
	check(SSHCheckGatewayForwardFailed)
	// nothing answers at the address in the gateway's network
	nothing := ports.Refusing(t)
	n.gw.mu.Lock()
	n.gw.prohibit = false
	n.gw.network = map[string]string{"10.0.0.12:22": nothing}
	n.gw.mu.Unlock()
	if err := dial(); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "the gateway edge-gw could not reach 10.0.0.12:22") {
		t.Errorf("a gateway that cannot reach the machine: %v", err)
	}
	check(SSHCheckGatewayForwardFailed)
	n.gw.mu.Lock()
	n.gw.network = map[string]string{"10.0.0.12:22": n.db.addr}
	n.gw.mu.Unlock()

	// the gateway itself is unreachable
	e.routes(map[string]route{"gw.example.net:22": {to: nothing}})
	if err := dial(); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "the gateway edge-gw is unreachable") {
		t.Errorf("an unreachable gateway: %v", err)
	}
	check(SSHCheckGatewayUnreachable)
	if _, err := e.g.Run(ctx, agent, "db-1", RunInput{Command: "true"}); !errors.Is(err, ErrUnreachable) || ErrorCode(err) != "machine.unreachable" ||
		!strings.Contains(err.Error(), "the gateway edge-gw is unreachable") {
		t.Errorf("a tool through an unreachable gateway: %v", err)
	}
	e.routes(map[string]route{"gw.example.net:22": {to: n.gw.addr}})

	// the gateway shows another host key than the one pinned
	if err := e.st.PutMachine(func() store.Machine { m := gw; m.HostKey, m.HostKeys = authorized(testutil.Signer(t)), ""; return m }()); err != nil {
		t.Fatal(err)
	}
	if err := dial(); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "the gateway edge-gw did not show the host key pinned for it") {
		t.Errorf("a gateway with another host key: %v", err)
	}
	check(SSHCheckGatewayHostKeyMismatch)
	if err := e.st.PutMachine(gw); err != nil {
		t.Fatal(err)
	}

	// the gateway does not trust Beacon's certificate authority
	other := newTarget(t, testutil.Signer(t).PublicKey())
	other.route("10.0.0.12:22", n.db.addr)
	if err := e.st.PutMachine(func() store.Machine { m := gw; m.HostKey, m.HostKeys = authorized(other.hostKey), ""; return m }()); err != nil {
		t.Fatal(err)
	}
	e.routes(map[string]route{"gw.example.net:22": {to: other.addr}})
	if err := dial(); !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrAuthRefused) || !strings.Contains(err.Error(), "the gateway edge-gw did not accept Beacon's certificate for beacon") {
		t.Errorf("a gateway that refuses Beacon's certificate: %v", err)
	}
	check(SSHCheckGatewayRefused)
	if err := e.st.PutMachine(gw); err != nil {
		t.Fatal(err)
	}
	e.routes(map[string]route{"gw.example.net:22": {to: n.gw.addr}})

	// the machine behind it shows another host key than the one pinned
	if err := e.st.PutMachine(func() store.Machine { m := db; m.HostKey, m.HostKeys = authorized(testutil.Signer(t)), ""; return m }()); err != nil {
		t.Fatal(err)
	}
	if err := dial(); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "db-1 (through the gateway edge-gw)") {
		t.Errorf("a machine with another host key behind the gateway: %v", err)
	}
	check(SSHCheckHostKeyMismatch)

	// the machine refuses Beacon's certificate for its account
	stranger := newTarget(t, testutil.Signer(t).PublicKey())
	n.gw.mu.Lock()
	n.gw.network = map[string]string{"10.0.0.12:22": stranger.addr}
	n.gw.mu.Unlock()
	if err := e.st.PutMachine(func() store.Machine { m := db; m.HostKey, m.HostKeys = authorized(stranger.hostKey), ""; return m }()); err != nil {
		t.Fatal(err)
	}
	if err := dial(); !errors.Is(err, ErrAuthRefused) || !strings.Contains(err.Error(), "db-1 (through the gateway edge-gw) did not accept it for beacon") {
		t.Errorf("a machine refusing the certificate behind the gateway: %v", err)
	}
	check(SSHCheckAuthenticationIncomplete)
}

// TestGatewayRules: one hop, and no machine its own gateway; a gateway in use stays until what goes
// through it drops it; a gateway is named only where it may be; and what applies to an address applies
// through a gateway: the one-record rule, Beacon's own host, critical machines.
func TestGatewayRules(t *testing.T) {
	t.Parallel()
	n := newGatewayNet(t)
	e, ctx := n.e, context.Background()
	n.addDB(t, n.ops)
	alice, bob := e.people(t)

	bad := func(what string, err error, says string) {
		t.Helper()
		if !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err := e.g.Add(ctx, n.ops, MachineInput{Name: "db-2", Address: "10.0.0.13", Gateway: "db-1"})
	bad("a gateway behind a gateway", err, "db-1 is itself behind the gateway edge-gw")
	gateway := "box"
	_, err = e.g.Update(ctx, n.ops, "edge-gw", MachineUpdate{Gateway: &gateway})
	bad("a gateway in use put behind another", err, "edge-gw is the gateway of db-1")
	self := "db-1"
	_, err = e.g.Update(ctx, n.ops, "db-1", MachineUpdate{Gateway: &self})
	bad("a machine its own gateway", err, "its own gateway")
	_, err = e.g.Add(ctx, n.ops, MachineInput{Name: "db-2", Address: "10.0.0.13", Gateway: "nope"})
	bad("a gateway that is no machine", err, `no machine called "nope"`)
	_, err = e.g.Add(ctx, n.ops, MachineInput{Name: "nat-2", Address: store.ConnectorAddress, Gateway: "edge-gw"})
	bad("a machine behind NAT behind a gateway", err, "no gateway")
	if _, ok := e.st.Machine("db-2"); ok {
		t.Fatal("a refused machine was added")
	}

	// the one-record rule holds through a gateway: an address once per gateway, a host key once in all
	_, err = e.g.Add(ctx, n.ops, MachineInput{Name: "db-2", Address: "10.0.0.12:22", Gateway: "edge-gw"})
	if !errors.Is(err, ErrAlias) || !strings.Contains(err.Error(), "db-1 is reached at 10.0.0.12:22 through the gateway edge-gw") {
		t.Errorf("a second record at the same address behind the same gateway: %v", err)
	}
	n.gw.route("10.0.0.99:22", n.db.addr) // another name for db-1 in the gateway's network
	n.gw.route("127.0.0.1:22", n.gw.addr) // the gateway's own sshd, at its own loopback
	_, err = e.g.Add(ctx, n.ops, MachineInput{Name: "db-2", Address: "10.0.0.99:22", Gateway: "edge-gw"})
	if !errors.Is(err, ErrAlias) || !strings.Contains(err.Error(), "db-1 has the host key") {
		t.Errorf("a second record for db-1 at another of its addresses: %v", err)
	}
	// behind a gateway elsewhere, a loopback address is the gateway's own host, on record already
	_, err = e.g.Add(ctx, n.ops, MachineInput{Name: "gw-self", Address: "127.0.0.1:22", Gateway: "edge-gw"})
	if !errors.Is(err, ErrAlias) || !strings.Contains(err.Error(), "edge-gw has the host key") {
		t.Errorf("the gateway's own sshd as a machine behind it: %v", err)
	}

	// a gateway on Beacon's own host is named only by beacon on the host
	local := newTarget(t, e.g.d.CA.PublicKey())
	local.route("10.0.0.20:22", newTarget(t, e.g.d.CA.PublicKey()).addr)
	if _, err := e.g.Add(ctx, n.cli, MachineInput{Name: "local-gw", Address: local.addr}); err != nil {
		t.Fatal(err)
	}
	_, err = e.g.Add(ctx, n.ops, MachineInput{Name: "inner", Address: "10.0.0.20", Gateway: "local-gw"})
	if !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "only beacon machine on the host names it as a gateway") {
		t.Errorf("a gateway on Beacon's own host, named by a credential: %v", err)
	}
	if _, err := e.g.Add(ctx, n.cli, MachineInput{Name: "inner", Address: "10.0.0.20", Gateway: "local-gw"}); err != nil {
		t.Errorf("a gateway on Beacon's own host, named on the host: %v", err)
	}
	inner := "local-gw"
	none := ""
	if _, err := e.g.Update(ctx, n.cli, "inner", MachineUpdate{Gateway: &none}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.Update(ctx, n.ops, "inner", MachineUpdate{Gateway: &inner}); !errors.Is(err, ErrForbidden) {
		t.Errorf("moving a machine behind a gateway on Beacon's own host, by a credential: %v", err)
	}

	// a critical gateway is named by an owner; what goes through it is no more critical for that
	crit := true
	if _, err := e.g.Update(ctx, n.cli, "edge-gw", MachineUpdate{Critical: &crit}); err != nil {
		t.Fatal(err)
	}
	n.gw.route("10.0.0.13:22", newTarget(t, e.g.d.CA.PublicKey()).addr)
	for who, a := range map[string]Actor{"a credential with all machines": n.ops, "an operator": bob} {
		if _, err := e.g.Add(ctx, a, MachineInput{Name: "db-2", Address: "10.0.0.13", Gateway: "edge-gw"}); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "owner") {
			t.Errorf("%s names a critical gateway: %v", who, err)
		}
	}
	if _, err := e.g.Update(ctx, n.ops, "inner", MachineUpdate{Gateway: func() *string { s := "edge-gw"; return &s }()}); !errors.Is(err, ErrForbidden) {
		t.Errorf("a credential moves a machine behind a critical gateway: %v", err)
	}
	note := "the orders database"
	if _, err := e.g.Update(ctx, n.ops, "db-1", MachineUpdate{Note: &note}); err != nil {
		t.Errorf("a machine behind a critical gateway is not critical itself: %v", err)
	}
	if _, err := e.g.Add(ctx, alice, MachineInput{Name: "db-2", Address: "10.0.0.13", Gateway: "edge-gw"}); err != nil {
		t.Errorf("an owner names a critical gateway: %v", err)
	}
	// a critical machine behind a gateway: changing its route takes an owner
	if _, err := e.g.Update(ctx, alice, "db-2", MachineUpdate{Critical: &crit}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.Update(ctx, n.ops, "db-2", MachineUpdate{Gateway: &none}); !errors.Is(err, ErrForbidden) {
		t.Errorf("a credential changes a critical machine's route: %v", err)
	}

	// a gateway in use is not removed until what goes through it drops it
	err = e.g.Remove(ctx, alice, "edge-gw")
	if !errors.Is(err, ErrGatewayInUse) || !strings.Contains(err.Error(), "edge-gw is the gateway of db-1, db-2") {
		t.Errorf("removing a gateway in use: %v", err)
	}
	if err := e.g.Remove(ctx, alice, "db-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.Update(ctx, n.ops, "db-1", MachineUpdate{Gateway: &none}); err != nil {
		t.Fatalf("dropping the gateway: %v", err)
	}
	if err := e.g.Remove(ctx, alice, "edge-gw"); err != nil {
		t.Errorf("removing a gateway no machine goes through: %v", err)
	}
}

// TestGatewayRoute: a machine's gateway is a setting with a history: changing it is audited, told to the
// chat and kept in its versions, restoring a version restores the route, and what was open on the old
// route closes.
func TestGatewayRoute(t *testing.T) {
	t.Parallel()
	needShell(t)
	n := newGatewayNet(t)
	e, ctx := n.e, context.Background()
	n.addDB(t, n.ops)
	added, _ := e.st.Machine("db-1")

	cl, err := e.client(t, "db-1", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.Output("echo open"); err != nil || string(out) != "open\n" {
		t.Fatalf("a connection on the gateway's route: %q %v", out, err)
	}

	none := ""
	v, err := e.g.Update(ctx, n.ops, "db-1", MachineUpdate{Gateway: &none})
	if err != nil || v.Gateway != "" {
		t.Fatalf("dropping the gateway: %+v %v", v, err)
	}
	if !audited(e.st, "machine_update", "db-1", "gateway edge-gw -> none") {
		t.Errorf("the audit log: %+v", e.st.AuditLog(5))
	}
	if !strings.Contains(e.bot.all(), "changed machine db-1: 10.0.0.12:22, no gateway") {
		t.Errorf("the chat: %s", e.bot.all())
	}
	// the connection opened on the old route opens nothing more
	if s, err := cl.NewSession(); err == nil {
		if _, err := s.Output("echo still"); err == nil {
			t.Error("a connection opened through the gateway went on after the route changed")
		}
	}

	h, err := e.g.MachineHistory("db-1", 0, 10)
	if err != nil || len(h.Revisions) != 2 || h.Revisions[0].Metadata.Gateway != "" || h.Revisions[1].Metadata.Gateway != "edge-gw" {
		t.Fatalf("the history: %+v %v", h, err)
	}
	if v, err := e.g.RestoreMachine(ctx, n.ops, "db-1", MachineRestore{Version: added.MetadataVersion, IfVersion: h.Version}); err != nil || v.Gateway != "edge-gw" {
		t.Fatalf("restoring the route: %+v %v", v, err)
	}
	if out, _, code := e.run(t, "db-1", "echo restored"); out != "restored\n" || code != 0 {
		t.Errorf("through the restored route: %q %d", out, code)
	}
}

// TestGatewayAccessIsTheMachines: reaching a machine through its gateway takes access to the machine
// only; the gateway hop is Beacon's certificate, never the person's or agent's, and grants nothing on the
// gateway.
func TestGatewayAccessIsTheMachines(t *testing.T) {
	t.Parallel()
	needShell(t)
	n := newGatewayNet(t)
	e := n.e
	n.addDB(t, n.ops)
	narrow := testutil.Signer(t)
	who := e.token(t, "narrow", store.NamedAccess("db-1"))
	e.giveKey(t, "narrow", narrow)
	if _, _, err := e.g.machineFor(who, "edge-gw"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("the credential reaches the gateway: %v", err)
	}
	if _, err := e.g.Run(context.Background(), who, "edge-gw", RunInput{Command: "true"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("the credential runs a command on the gateway: %v", err)
	}
	cl, err := e.client(t, "db-1", narrow)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.Output("echo reached"); err != nil || string(out) != "reached\n" {
		t.Fatalf("access to the machine alone: %q %v", out, err)
	}
	var hop bool
	for _, c := range n.gw.accepted() {
		hop = hop || strings.Contains(c.KeyId, "to db-1 (10.0.0.12:22) for narrow via ssh") && slices.Equal(c.ValidPrincipals, []string{"beacon"})
	}
	if !hop {
		t.Errorf("the gateway did not see Beacon's own certificate for the connection: %s", n.gw.ids())
	}
}

// TestGatewaySetup: Set it up for me reaches a machine behind a gateway through it, with the login
// given for the machine alone; the gateway hop is Beacon's own certificate.
func TestGatewaySetup(t *testing.T) {
	t.Parallel()
	needShell(t)
	n := newGatewayNet(t)
	e, ctx := n.e, context.Background()
	e.g.testSetupScript = func(m store.Machine) string { return "echo setting up " + m.Name + "\n" }
	fresh := newTargetWith(t, e.g.d.CA.PublicKey(), func(cfg *ssh.ServerConfig) {
		cfg.PasswordCallback = func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if c.User() == "root" && string(pw) == "hunter2" {
				return nil, nil
			}
			return nil, errors.New("no")
		}
	}, testutil.Signer(t))
	n.gw.route("10.0.0.30:22", fresh.addr)
	if _, err := e.g.Add(ctx, n.cli, MachineInput{Name: "fresh", Address: "10.0.0.30", Gateway: "edge-gw"}); err != nil {
		t.Fatal(err)
	}
	alice, _ := e.people(t)
	res, err := e.g.SetupMachine(ctx, alice, "fresh", SetupInput{Username: "root", Password: "hunter2"})
	if err != nil || !strings.Contains(res.Output, "setting up fresh") || res.Check.Status != SSHCheckReady || res.Check.Route != "gateway" {
		t.Fatalf("setting up a machine behind a gateway: %+v %v", res, err)
	}
	e.routes(map[string]route{"gw.example.net:22": {to: ports.Refusing(t)}})
	if _, err := e.g.SetupMachine(ctx, alice, "fresh", SetupInput{Username: "root", Password: "hunter2"}); !errors.Is(err, ErrUnreachable) ||
		!strings.Contains(err.Error(), "the gateway edge-gw is unreachable") || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("setting up through an unreachable gateway: %v", err)
	}
}
