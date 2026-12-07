package sshgate

import (
	"net"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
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
	down := store.Machine{Name: "down", Address: gone, User: "beacon", HostKey: authorized(signer(t)), Added: time.Now()}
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
	if _, err := e.g.CheckSSH(t.Context(), Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}, "box", ""); err != nil {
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
