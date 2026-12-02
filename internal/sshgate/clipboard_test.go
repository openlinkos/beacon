package sshgate

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestTerminalClipboardAndWatermark: the console's terminal is told whether the access rules let the
// person copy and paste, and pasted input a rule does not allow never reaches the machine, read afresh
// at each paste; typed input does. The watermark follows the setting: on core machines by default, on
// every machine, or off.
func TestTerminalClipboardAndWatermark(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	inv, _, _ := e.st.CreateInvitation("operator", "", store.LinkMaker{Name: "alice", Key: "user:alice"})
	if _, err := e.st.Join(inv, "bob", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	everyone, _ := e.st.AccessRule(store.EveryoneRuleID)
	if !everyone.Allows(store.ActionCopy) || !everyone.Allows(store.ActionPaste) {
		t.Fatalf("the rule for everyone allows copy and paste: %v", everyone.Actions)
	}
	everyone.Actions = []string{store.ActionShell, store.ActionCopy}
	if _, _, err := e.st.SaveAccessRule(everyone, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	bob := Actor{Name: "bob", Via: "console", Key: "user:bob"}

	type shell struct {
		start  ShellStart
		events chan ShellEvent
		out    func() string
		done   chan error
	}
	open := func() shell {
		t.Helper()
		var mu sync.Mutex
		var buf bytes.Buffer
		sh := shell{events: make(chan ShellEvent, 8), done: make(chan error, 1)}
		started := make(chan ShellStart, 1)
		sh.out = func() string { mu.Lock(); defer mu.Unlock(); return buf.String() }
		go func() {
			_, err := e.g.InteractiveShell(context.Background(), bob, "box", ShellIO{Cols: 80, Rows: 24,
				Started: func(s ShellStart) { started <- s },
				Output:  func(p []byte) error { mu.Lock(); defer mu.Unlock(); buf.Write(p); return nil },
				Events:  sh.events})
			sh.done <- err
		}()
		select {
		case sh.start = <-started:
		case err := <-sh.done:
			t.Fatalf("the shell did not start: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("the shell did not start")
		}
		return sh
	}
	finish := func(sh shell) string {
		t.Helper()
		sh.events <- ShellEvent{Input: []byte("exit 0\n")}
		close(sh.events)
		select {
		case <-sh.done:
		case <-time.After(5 * time.Second):
			t.Fatal("the shell did not end")
		}
		return sh.out()
	}

	sh := open()
	if !sh.start.Copy || sh.start.Paste || sh.start.Account != "beacon" || sh.start.Watermark != "" {
		t.Errorf("copy without paste, no watermark on a machine that is not core: %+v", sh.start)
	}
	sh.events <- ShellEvent{Input: []byte("echo pasted-$((40+1))\n"), Paste: true}
	sh.events <- ShellEvent{Input: []byte("echo typed-$((40+2))\n")}
	time.Sleep(300 * time.Millisecond)
	out := finish(sh)
	if strings.Contains(out, "pasted-41") || !strings.Contains(out, "typed-42") || !strings.Contains(out, "do not allow pasting") {
		t.Errorf("a refused paste reached the machine, or typing did not: %q", out)
	}

	// paste allowed, and the machine core: a watermark with the person's name
	everyone, _ = e.st.AccessRule(store.EveryoneRuleID)
	everyone.Actions = slices.Clone(store.Actions)
	if _, _, err := e.st.SaveAccessRule(everyone, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	m, _ := e.st.Machine("box")
	m.Critical = true
	if err := e.st.PutMachine(m); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.SaveAccessRule(store.AccessRule{Name: "box", Subjects: []store.Subject{{Kind: store.SubjectPerson, Name: "bob"}},
		Machines: store.MachineSelector{Names: []string{"box"}}, Actions: slices.Clone(store.Actions)}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	sh = open()
	if !sh.start.Copy || !sh.start.Paste || sh.start.Watermark != "bob" {
		t.Errorf("copy, paste and a watermark on a core machine: %+v", sh.start)
	}
	sh.events <- ShellEvent{Input: []byte("echo pasted-$((40+3))\n"), Paste: true}
	time.Sleep(300 * time.Millisecond)
	if out := finish(sh); !strings.Contains(out, "pasted-43") {
		t.Errorf("an allowed paste: %q", out)
	}

	e.g.SetWatermark("off")
	sh = open()
	if sh.start.Watermark != "" {
		t.Errorf("watermark off: %+v", sh.start)
	}
	finish(sh)
	m.Critical = false
	_ = e.st.PutMachine(m)
	e.g.SetWatermark("all")
	sh = open()
	if sh.start.Watermark != "bob" {
		t.Errorf("watermark on every machine: %+v", sh.start)
	}
	finish(sh)
}
