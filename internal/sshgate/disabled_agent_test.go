package sshgate

import (
	"bufio"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// supervised makes alice, an owner, and codex, her agent on call for every machine, with a key of its own.
func (e *env) supervised(t *testing.T) (codex Actor, key ssh.Signer) {
	t.Helper()
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "codex", Owner: "alice", Preset: "operator", MachineAccess: store.AllMachines()}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.CreateAgentToken("codex", 24*time.Hour, "alice"); err != nil {
		t.Fatal(err)
	}
	key = testutil.Signer(t)
	if _, err := e.st.AddAgentSSHKey("codex", store.SSHKey{Key: string(ssh.MarshalAuthorizedKey(key.PublicKey())), Fingerprint: ssh.FingerprintSHA256(key.PublicKey())}); err != nil {
		t.Fatal(err)
	}
	return Actor{Name: "alice / codex", Via: "mcp", Key: "agent:codex"}, key
}

// disable stops codex, or lets it go on, and has the channel look again, as the bridge does.
func (e *env) disable(t *testing.T, off bool) {
	t.Helper()
	if _, err := e.st.UpdateAgent("codex", func(a *store.Agent) error { a.Disabled = off; return nil }); err != nil {
		t.Fatal(err)
	}
	e.g.Recheck()
}

// TestDisabledAgentOnTheBastion: a disabled agent signs in with no key and runs nothing with a tool, what it
// has open ends at once, and neither a saved job of its nor a healing rule with its rights runs. Enabled,
// all of it works again.
func TestDisabledAgentOnTheBastion(t *testing.T) {
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	codex, key := e.supervised(t)
	v, err := e.g.SaveSchedule(ctx, codex, store.JobSchedule{Name: "Uptime", Command: "printf ran", Machines: []string{"box"}, Every: 5, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}

	done := e.open(t, key)
	running := make(chan error, 1)
	go func() {
		_, err := e.g.Run(ctx, codex, "box", RunInput{Command: "sleep 30", Timeout: 60})
		running <- err
	}()
	e.waitOpen(t, 2)
	e.disable(t, true)
	ended(t, done, "disabling the agent")
	select {
	case <-running:
	case <-time.After(5 * time.Second):
		t.Fatal("a tool's command outlived disabling the agent")
	}

	if cl, err := e.client(t, "box", key); err == nil {
		_ = cl.Close()
		t.Error("a disabled agent signed in with its key")
	}
	if _, err := e.g.Run(ctx, codex, "box", RunInput{Command: "true"}); err == nil {
		t.Error("a disabled agent ran a command")
	}
	if _, err := e.g.StartJob(ctx, codex, JobInput{Command: "true", Machines: []string{"box"}}); err == nil {
		t.Error("a disabled agent started a job")
	}
	s, _ := e.st.JobSchedule(v.ID)
	if n := e.g.runDue(ctx, s.Next.Add(time.Second)); n != 0 {
		t.Errorf("a disabled agent's saved job ran: %d", n)
	}
	if s, _ = e.st.JobSchedule(v.ID); len(s.Runs) != 1 || s.Runs[0].State != store.RunRefused {
		t.Errorf("its run: %+v", s.Runs)
	}
	healing := Actor{Name: "alice / codex", Via: "healing", Key: "agent:codex"}
	rule := AlertJob{Job: v.ID, Trigger: store.JobTrigger{Alert: "g1", Rule: "look", Delivery: "d1"}}
	if _, err := e.g.CheckAlertJob(healing, v.ID, true); !errors.Is(err, ErrForbidden) {
		t.Errorf("a healing rule a disabled agent saved could run: %v", err)
	}
	if j, _, err := e.g.RunAlertJob(ctx, healing, rule); !errors.Is(err, ErrForbidden) || j.ID != "" {
		t.Errorf("a healing rule a disabled agent saved ran: %v", err)
	}
	if rs, _ := e.g.Reachers("box"); len(rs) == 0 || strings.Contains(reacherNames(rs), "agent:codex") {
		t.Errorf("who reaches the machine: %s", reacherNames(rs))
	}

	e.disable(t, false)
	if out, _, code := e.runWith(t, key, "printf back"); out != "back" || code != 0 {
		t.Errorf("enabled again: %q %d", out, code)
	}
	if j, _, err := e.g.RunAlertJob(ctx, healing, rule); err != nil || j.ID == "" {
		t.Errorf("its healing rule once it is enabled: %v", err)
	} else {
		e.g.AlertJobEnd(ctx, j.ID, 10*time.Second)
	}
}

// TestEndedAgentOnTheBastion: from an agent's end on what it has open closes, its key and its tools are
// refused, and its saved job does not run, as with a disabled one.
func TestEndedAgentOnTheBastion(t *testing.T) {
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	codex, key := e.supervised(t)
	if _, err := e.st.UpdateAgent("codex", func(a *store.Agent) error { a.Ends = e.clock.now().Add(time.Hour); return nil }); err != nil {
		t.Fatal(err)
	}
	v, err := e.g.SaveSchedule(ctx, codex, store.JobSchedule{Name: "Uptime", Command: "printf ran", Machines: []string{"box"}, Every: 5, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	done := e.open(t, key)
	e.waitOpen(t, 1)
	if n := e.g.Recheck(); n != 0 {
		t.Fatalf("closed before its end: %d", n)
	}
	e.clock.add(2 * time.Hour)
	e.g.Recheck() // as Tidy does every minute
	ended(t, done, "the agent's end")
	if cl, err := e.client(t, "box", key); err == nil {
		_ = cl.Close()
		t.Error("an agent past its end signed in with its key")
	}
	if _, err := e.g.Run(ctx, codex, "box", RunInput{Command: "true"}); err == nil {
		t.Error("an agent past its end ran a command")
	}
	s, _ := e.st.JobSchedule(v.ID)
	if n := e.g.runDue(ctx, s.Next.Add(time.Second)); n != 0 {
		t.Errorf("its saved job ran: %d", n)
	}
}

func reacherNames(rs []Reacher) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Subject)
	}
	return strings.Join(out, " ")
}

// TestDisabledAgentOnADatabase: disabling an agent ends its open connection to a database at once, and it
// opens no other, neither with its own client nor with a statement of a tool's.
func TestDisabledAgentOnADatabase(t *testing.T) {
	const password = "pg-s3cret-Pa55"
	f := pgCustodyServer(t, "orders_ro", password)
	e := dbEnv(t, store.DatabasePostgres, f.addr, "orders_ro", password)
	codex, key := e.supervised(t)
	if _, _, err := e.st.SaveAccessRule(store.AccessRule{Name: "codex on orders", Subjects: []store.Subject{{Kind: store.SubjectAgent, Name: "codex"}},
		Databases: store.MachineSelector{Names: []string{"orders"}}, DatabaseAccounts: []string{"ro"}}, 0, "alice", "cli", nil); err != nil {
		t.Fatal(err)
	}
	cl, err := e.client(t, "codex", key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	conn, err := cl.Dial("tcp", "orders:5432")
	if err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	_, _ = conn.Write(pgStartup("user", "ro", "database", "orders"))
	pgUntilReady(t, r)
	_, _ = conn.Write(pgMsg('Q', cstr("SELECT 1")))
	pgUntilReady(t, r)

	e.disable(t, true)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			_, _ = conn.Write(pgMsg('Q', cstr("SELECT 1")))
			if _, _, err := pgRead(r); err != nil {
				return
			}
		}
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the database connection outlived disabling the agent")
	}
	if again, err := cl.Dial("tcp", "orders:5432"); err == nil {
		_, _ = again.Write(pgStartup("user", "ro", "database", "orders"))
		if typ, _, err := pgRead(bufio.NewReader(again)); err == nil && typ != 'E' {
			t.Errorf("a disabled agent signed in to the database: %q", typ)
		}
	}
	if _, err := e.g.RunSQL(context.Background(), codex, "orders", SQLInput{Statement: "SELECT 1"}); err == nil {
		t.Error("a disabled agent ran a statement")
	}
	e.disable(t, false)
	if _, err := e.g.RunSQL(context.Background(), codex, "orders", SQLInput{Statement: "SELECT 1"}); err != nil {
		t.Errorf("enabled again: %v", err)
	}
}
