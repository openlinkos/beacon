package sshgate

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// TestRuleConditionsOnTheChannel: a person whose rule is limited to networks they are not in cannot sign
// in to the SSH channel (their key is refused as an unknown one is), nor reach a machine through the
// tools from such an address; from a network the rule names they can. A rule limited to a time window
// lets a session open within it, and the session closes when the window ends (Recheck, which Beacon
// runs every minute), after which no new one opens.
func TestRuleConditionsOnTheChannel(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	e.run(t, "box", "true") // the channel serves (and has read the store's clock as it started): the clock may change
	e.waitOpen(t, 0)
	// the session leaves the open list before it writes its audit entry, which reads the clock
	waitFor(t, "the first session's audit entry", func() bool { a := e.st.AuditLog(1); return len(a) == 1 && a[0].Action == "ssh_exec" })
	var mu sync.Mutex
	clock := time.Now().UTC()
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	e.st.SetClock(now)
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	inv, _, _ := e.st.CreateInvitation("operator", "", store.LinkMaker{Name: "alice", Key: "user:alice"})
	if _, err := e.st.Join(inv, "bob", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	key := signer(t)
	k, _ := store.ParseSSHKey(string(ssh.MarshalAuthorizedKey(key.PublicKey())))
	if err := e.st.AddAccountSSHKey("bob", k); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DeleteAccessRule(store.EveryoneRuleID, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	_, rule, err := e.st.SaveAccessRule(store.AccessRule{Name: "box from the office", Subjects: []store.Subject{{Kind: store.SubjectPerson, Name: "bob"}},
		Machines: store.MachineSelector{Names: []string{"box"}}, Actions: []string{store.ActionShell, store.ActionExec},
		Sources: []string{"192.0.2.0/24"}}, 0, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	save := func(change func(r *store.AccessRule)) {
		t.Helper()
		change(&rule)
		_, after, err := e.st.SaveAccessRule(rule, rule.Version, "alice", "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		rule = after
	}

	// from 127.0.0.1, which the rule does not name: the key is refused at sign-in
	if c, err := e.client(t, "box", key); err == nil {
		_ = c.Close()
		t.Fatal("signed in from an address the rule does not name")
	}
	bob := Actor{Name: "bob", Via: "api", Key: "user:bob"}
	ctx := context.Background()
	from := func(a string) Actor { w := bob; w.From = netip.MustParseAddr(a); return w }
	if _, err := e.g.Run(ctx, from("198.51.100.7"), "box", RunInput{Command: "true"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("a tool from an address the rule does not name: %v", err)
	}
	if _, err := e.g.Run(ctx, bob, "box", RunInput{Command: "true"}); !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrDenied) {
		t.Errorf("a tool without an address: %v", err)
	}
	if res, err := e.g.Run(ctx, from("192.0.2.44"), "box", RunInput{Command: "printf office"}); err != nil || res.Stdout != "office" {
		t.Errorf("a tool from the office: %+v %v", res, err)
	}
	if l, _ := e.g.List(from("198.51.100.7"), ""); len(l.Machines) != 1 || l.Machines[0].Reachable {
		t.Errorf("the list from elsewhere: %+v", l.Machines)
	}

	// from 127.0.0.0/8 and within a window of two hours around now
	at := func(d time.Duration) string { return clock.Add(d).Format("15:04") }
	save(func(r *store.AccessRule) {
		r.Sources = []string{"127.0.0.0/8"}
		r.Windows = []store.TimeWindow{{From: at(-time.Hour), Until: at(time.Hour)}}
	})
	if out, _, status := e.runWith(t, key, "printf inside"); status != 0 || out != "inside" {
		t.Fatalf("within the window: %d %q", status, out)
	}
	done := e.open(t, key)
	alive(t, done, "a recheck within the window")
	mu.Lock()
	clock = clock.Add(90 * time.Minute)
	mu.Unlock()
	if n := e.g.Recheck(); n != 1 {
		t.Errorf("Recheck after the window closed %d, want 1", n)
	}
	ended(t, done, "the end of its window")
	if c, err := e.client(t, "box", key); err == nil {
		_ = c.Close()
		t.Error("signed in after the window ended")
	}
}
