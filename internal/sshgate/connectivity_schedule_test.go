package sshgate

import (
	"errors"
	"net"
	"slices"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// connectivity is each machine's last check as the list shows it.
func connectivity(t *testing.T, e *env) map[string]*Connectivity {
	t.Helper()
	l, err := e.g.List(Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}, "")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*Connectivity{}
	for _, v := range l.Machines {
		out[v.Name] = v.Connectivity
	}
	return out
}

// TestScheduledConnectivity checks that Beacon's own check of every machine keeps each one's outcome
// and time, as Check SSH does and with no session; that it checks nothing while paused or on a standby;
// and that a machine added again, or removed, keeps no earlier outcome.
func TestScheduledConnectivity(t *testing.T) {
	e := setup(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := ln.Addr().String()
	_ = ln.Close() // nothing listens there: unreachable
	down := store.Machine{Name: "down", Address: gone, User: "beacon", HostKey: authorized(testutil.Signer(t)), Added: time.Now()}
	if err := e.st.PutMachine(down); err != nil {
		t.Fatal(err)
	}
	if c := connectivity(t, e); c["box"] != nil || c["down"] != nil {
		t.Fatalf("machines never checked: %+v", c)
	}
	if v := (MachineView{}); !v.ConnectivityIs("unchecked") || v.ConnectivityIs("ok") || v.ConnectivityIs("failed") {
		t.Error("a machine never checked is unchecked")
	}

	e.g.CheckConnectivity(t.Context())
	c := connectivity(t, e)
	if c["box"] == nil || c["box"].Status != SSHCheckReady || c["box"].CheckedAt.IsZero() {
		t.Errorf("a machine that answers: %+v", c["box"])
	}
	if c["down"] == nil || c["down"].Status != SSHCheckUnreachable {
		t.Errorf("a machine that does not: %+v", c["down"])
	}
	if !(MachineView{Connectivity: c["box"]}).ConnectivityIs("ok") || !(MachineView{Connectivity: c["down"]}).ConnectivityIs("failed") {
		t.Error("the filters of connectivity")
	}
	if len(e.st.Sessions(1, nil)) != 0 || len(e.st.AuditLog(10)) != 0 {
		t.Error("Beacon's own checks opened a session or wrote the audit log")
	}
	checked := c["box"].CheckedAt

	// paused, or on a standby, nothing is checked and what was kept stays
	if err := e.g.SetPaused(t.Context(), Actor{Name: "ada", Via: "cli"}, true); err != nil {
		t.Fatal(err)
	}
	e.g.CheckConnectivity(t.Context())
	if err := e.g.SetPaused(t.Context(), Actor{Name: "ada", Via: "cli"}, false); err != nil {
		t.Fatal(err)
	}
	e.g.SetLeader(func() bool { return false })
	e.g.CheckConnectivity(t.Context())
	e.g.SetLeader(nil)
	if got := connectivity(t, e)["box"]; got == nil || !got.CheckedAt.Equal(checked) {
		t.Errorf("checked while paused or on a standby: %+v", got)
	}

	// someone's Check SSH keeps its outcome too
	time.Sleep(time.Millisecond)
	if _, err := e.g.CheckSSH(t.Context(), Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}, "box", "", ""); err != nil {
		t.Fatal(err)
	}
	if got := connectivity(t, e)["box"]; got == nil || !got.CheckedAt.After(checked) || got.Status != SSHCheckReady {
		t.Errorf("Check SSH did not keep its outcome: %+v", got)
	}

	// a machine added again starts unchecked; one removed keeps nothing
	down.Added = time.Now().Add(time.Second)
	if err := e.st.PutMachine(down); err != nil {
		t.Fatal(err)
	}
	if got := connectivity(t, e)["down"]; got != nil {
		t.Errorf("a machine added again kept the outcome of the one before: %+v", got)
	}
	if err := e.st.DeleteMachine("box"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.st.MachineConnectivity()["box"]; ok {
		t.Error("a machine removed kept its connectivity")
	}
}

// TestConnectivityByAccount checks connectivity account by account: Beacon's own checks sign in as each
// machine's default account unless the setting says all; Check SSH checks the account asked for, or each
// the caller may use; each account keeps its last outcome, and its history in runs of the same outcome;
// the machine's is its default account's.
func TestConnectivityByAccount(t *testing.T) {
	e := setup(t)
	refuseOps := true
	tg := newTargetWith(t, e.g.d.CA.PublicKey(), func(cfg *ssh.ServerConfig) {
		accept := cfg.PublicKeyCallback
		cfg.PublicKeyCallback = func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == "ops" && refuseOps {
				return nil, errors.New("no such user")
			}
			return accept(c, k)
		}
	}, testutil.Signer(t))
	two := store.Machine{Name: "two", Address: tg.addr, User: "beacon", HostKey: authorized(tg.hostKey), Added: time.Now(),
		Accounts: []store.MachineAccount{{Name: "beacon"}, {Name: "deploy"}, {Name: "ops", Note: "on call"}}}
	if err := e.st.PutMachine(two); err != nil {
		t.Fatal(err)
	}
	who := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	signIns := func() int {
		tg.mu.Lock()
		defer tg.mu.Unlock()
		return len(tg.keyIDs)
	}
	accounts := func() map[string]AccountView {
		d, err := e.g.Detail(who, "two", "")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]AccountView{}
		for _, a := range d.Machine.Accounts {
			out[a.Name] = a
		}
		if c := d.Machine.Connectivity; c == nil || c.Account != "beacon" {
			t.Errorf("the machine's connectivity is its default account's: %+v", c)
		}
		return out
	}

	// by default, Beacon's own checks sign in as the default account alone
	e.g.CheckConnectivity(t.Context())
	if a := accounts(); signIns() != 1 || a["beacon"].Connectivity == nil || a["beacon"].Connectivity.Status != SSHCheckReady ||
		a["deploy"].Connectivity != nil || a["ops"].Connectivity != nil {
		t.Fatalf("the default account checked: %d sign-ins, %+v", signIns(), a)
	}
	// all: each account, one after another
	e.g.SetConnectivityAccounts(true)
	e.g.CheckConnectivity(t.Context())
	e.g.SetConnectivityAccounts(false)
	a := accounts()
	if signIns() != 3 || a["deploy"].Connectivity.Status != SSHCheckReady || a["ops"].Connectivity.Status != SSHCheckAuthenticationIncomplete {
		t.Fatalf("each account checked: %d sign-ins, %+v", signIns(), a)
	}

	// Check SSH as an account, and as each
	c, err := e.g.CheckSSH(t.Context(), who, "two", "", "ops")
	if err != nil || c.Account != "ops" || c.Status != SSHCheckAuthenticationIncomplete {
		t.Fatalf("Check SSH as ops: %+v %v", c, err)
	}
	if _, err := e.g.CheckSSH(t.Context(), who, "two", "", "nobody"); !errors.Is(err, ErrDenied) {
		t.Errorf("an account the machine has not: %v", err)
	}
	refuseOps = false
	c, err = e.g.CheckSSHAccounts(t.Context(), who, "two")
	if err != nil || c.Account != "beacon" || c.Status != SSHCheckReady || len(c.Accounts) != 3 || c.Accounts[2].Account != "ops" || c.Accounts[2].Status != SSHCheckReady {
		t.Fatalf("Check SSH as each account: %+v %v", c, err)
	}
	audit := e.st.AuditLog(6)
	if len(audit) != 6 || audit[0].Detail != c.Accounts[2].ID+" ready as ops" || audit[5].Detail != c.Accounts[0].ID+" started as beacon" {
		t.Errorf("each account's check audited: %+v", audit)
	}

	// each account's history: runs of the same outcome, oldest first
	a = accounts()
	ops := a["ops"].History
	if len(ops) != 2 || ops[0].Status != string(SSHCheckAuthenticationIncomplete) || ops[0].Checks != 2 || ops[1].Status != string(SSHCheckReady) ||
		ops[1].Checks != 1 || !ops[1].From.Equal(ops[1].To) || ops[0].To.After(ops[1].From) {
		t.Errorf("ops's history: %+v", ops)
	}
	if b := a["beacon"].History; len(b) != 1 || b[0].Checks != 3 {
		t.Errorf("beacon's history: %+v", b)
	}
	if l, err := e.g.List(who, ""); err != nil || l.Machines[slices.IndexFunc(l.Machines, func(v MachineView) bool { return v.Name == "two" })].Accounts[2].History != nil {
		t.Error("the list carries the history, which is the machine's page's")
	}

	// an account taken away takes its history with it at the next check
	if _, _, err := e.g.patchMachine(Actor{Name: "ada", Via: "cli"}, "two", MachineUpdate{Accounts: &[]store.MachineAccount{{Name: "beacon"}, {Name: "deploy"}}}, 0); err != nil {
		t.Fatal(err)
	}
	e.g.CheckConnectivity(t.Context())
	if _, ok := e.st.MachineConnectivity()["two"].Accounts["ops"]; ok {
		t.Error("an account taken away kept its history")
	}
}

// TestConnectivityHistoryBounds: an account's history keeps at most store.ConnectivityRuns runs, and
// none that ended more than store.ConnectivityKeep ago but its last.
func TestConnectivityHistoryBounds(t *testing.T) {
	e := setup(t)
	m, _ := e.st.Machine("box")
	at := time.Now().Add(-40 * 24 * time.Hour)
	for i := range store.ConnectivityRuns + 10 {
		status := "ready"
		if i%2 == 1 {
			status = "unreachable"
		}
		if _, _, err := e.st.SetMachineConnectivity("box", m.Registration(), "beacon", status, at.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if runs := e.st.MachineConnectivity()["box"].Accounts["beacon"]; len(runs) != store.ConnectivityRuns {
		t.Errorf("runs kept: %d", len(runs))
	}
	if _, _, err := e.st.SetMachineConnectivity("box", m.Registration(), "beacon", "timed_out", time.Now()); err != nil {
		t.Fatal(err)
	}
	if runs := e.st.MachineConnectivity()["box"].Accounts["beacon"]; len(runs) != 1 || runs[0].Status != "timed_out" {
		t.Errorf("runs over 30 days old kept: %+v", runs)
	}
	if _, _, err := e.st.SetMachineConnectivity("box", "another-registration", "beacon", "ready", time.Now()); err != nil {
		t.Fatal(err)
	}
	if runs := e.st.MachineConnectivity()["box"].Accounts["beacon"]; len(runs) != 1 || runs[0].Status != "timed_out" {
		t.Errorf("a check of an enrolment no longer there kept: %+v", runs)
	}
}

// TestConnectivityFilters: account_failed keeps a machine whose last check as any of its accounts failed,
// another than its default too, which failed does not; a machine never checked is in neither.
func TestConnectivityFilters(t *testing.T) {
	ready := &Connectivity{Status: SSHCheckReady}
	refused := &Connectivity{Status: SSHCheckAuthenticationIncomplete}
	for _, c := range []struct {
		name         string
		v            MachineView
		failed, some bool
	}{
		{"never checked", MachineView{Accounts: []AccountView{{}}}, false, false},
		{"all ready", MachineView{Connectivity: ready, Accounts: []AccountView{{Connectivity: ready}, {Connectivity: ready}}}, false, false},
		{"another account failing", MachineView{Connectivity: ready, Accounts: []AccountView{{Connectivity: ready}, {Connectivity: refused}}}, false, true},
		{"the default failing", MachineView{Connectivity: refused, Accounts: []AccountView{{Connectivity: refused}, {}}}, true, true},
		{"checked before accounts", MachineView{Connectivity: refused}, true, true},
	} {
		if c.v.ConnectivityIs("failed") != c.failed || c.v.ConnectivityIs("account_failed") != c.some {
			t.Errorf("%s: failed %v, account_failed %v", c.name, c.v.ConnectivityIs("failed"), c.v.ConnectivityIs("account_failed"))
		}
	}
	if !ValidConnectivity("account_failed") || !ValidConnectivity("") || ValidConnectivity("accounts") {
		t.Error("ValidConnectivity")
	}
}

// TestConnectivityEvery: Beacon checks every machine every five minutes unless ssh.connectivity_check
// says otherwise, and not at all when it says off, until it is set again.
func TestConnectivityEvery(t *testing.T) {
	g := &Gate{}
	if d := g.connectivityEvery(); d != connectivityDefault {
		t.Errorf("unset: %v", d)
	}
	g.SetConnectivityEvery(time.Hour)
	if d := g.connectivityEvery(); d != time.Hour {
		t.Errorf("an hour: %v", d)
	}
	g.SetConnectivityEvery(-1)
	if d := g.connectivityEvery(); d >= 0 {
		t.Errorf("off: %v", d)
	}
}
