package sshgate

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// liveID waits for exactly one live session and returns its ID.
func (e *env) liveID(t *testing.T) string {
	t.Helper()
	var id string
	waitFor(t, "one live session", func() bool {
		e.g.live.mu.Lock()
		defer e.g.live.mu.Unlock()
		if len(e.g.live.by) != 1 {
			return false
		}
		for k := range e.g.live.by {
			id = k
		}
		return true
	})
	return id
}

// watched collects what a watcher of a live session sees.
type watched struct {
	mu  sync.Mutex
	evs []LiveEvent
}

func (w *watched) follow(events <-chan LiveEvent) {
	for ev := range events {
		w.mu.Lock()
		w.evs = append(w.evs, ev)
		w.mu.Unlock()
	}
}

func (w *watched) saw(typ, part string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, ev := range w.evs {
		if ev.Type == typ && strings.Contains(ev.Data, part) {
			return true
		}
	}
	return false
}

// TestLockSession: a person locks a browser terminal's session. Its user is told who locked it; what they
// type then does not reach the machine, not even after the unlock; what the machine prints is recorded
// and watched but not shown to them; after the unlock both flow again. Locking takes whoever may end the
// session, and only a session with a terminal can be locked. A locked session still ends when a person
// ends it.
func TestLockSession(t *testing.T) {
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	alice, _ := e.st.AccountPrincipal("alice")
	person := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	agent := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}

	// a tool's command has no terminal: it cannot be locked, only ended
	ran := make(chan error, 1)
	go func() {
		_, err := e.g.Run(ctx, agent, "box", RunInput{Command: "sleep 20"})
		ran <- err
	}()
	toolID := e.liveID(t)
	if _, err := e.g.Lock(ctx, person, toolID, ""); !errors.Is(err, ErrNotLockable) {
		t.Errorf("locking a tool's command: %v", err)
	}
	if err := e.g.Terminate(ctx, person, toolID, "done"); err != nil {
		t.Fatal(err)
	}
	if err := <-ran; !errors.Is(err, ErrTerminated) {
		t.Fatalf("the tool call: %v", err)
	}

	var out syncBuffer
	var notes []string
	var notesMu sync.Mutex
	events := make(chan ShellEvent, 8)
	done := make(chan error, 1)
	go func() {
		_, err := e.g.InteractiveShell(ctx, person, "box", ShellIO{Cols: 100, Rows: 30,
			Output: func(p []byte) error { _, err := out.Write(p); return err },
			Locked: func(l *SessionLock) {
				notesMu.Lock()
				defer notesMu.Unlock()
				if l == nil {
					notes = append(notes, "unlocked")
				} else {
					notes = append(notes, "locked by "+l.By)
				}
			},
			Events: events,
		})
		done <- err
	}()
	id := e.liveID(t)
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, evs, err := e.g.Watch(wctx, alice, id)
	if err != nil {
		t.Fatal(err)
	}
	var w watched
	go w.follow(evs)

	// a line that prints later, entered before the lock (its echo seen), printing while locked
	events <- ShellEvent{Input: []byte("(sleep 1; echo dur''ing-lock) &\n")}
	waitFor(t, "the echo of the line", func() bool { return strings.Contains(out.String(), "dur''ing-lock") })

	if _, err := e.g.Lock(ctx, agent, id, ""); !errors.Is(err, ErrLockForbidden) {
		t.Errorf("an agent locking someone else's session: %v", err)
	}
	if _, err := e.g.Lock(ctx, person, id, "two\nlines"); !errors.Is(err, ErrBadInput) {
		t.Errorf("a reason of two lines: %v", err)
	}
	l, err := e.g.Lock(ctx, person, id, "checking the deploy")
	if err != nil || l.By != "alice" || l.Reason != "checking the deploy" {
		t.Fatalf("lock: %+v %v", l, err)
	}
	if again, err := e.g.Lock(ctx, Actor{Name: "cli:root", Via: "cli"}, id, "other"); err != nil || again != l {
		t.Errorf("locking a locked session: %+v %v", again, err)
	}
	if got := e.g.LockOf(id); got == nil || got.By != "alice" {
		t.Errorf("LockOf: %+v", got)
	}
	if views, _ := e.g.SessionsFor(alice, SessionFilter{State: "live"}); len(views) != 1 || views[0].Locked == nil || views[0].Locked.By != "alice" {
		t.Errorf("the list of sessions: %+v", views)
	}
	waitFor(t, "the line saying who locked it", func() bool {
		return strings.Contains(out.String(), "beacon: alice locked this session: checking the deploy")
	})

	// what the machine prints while locked: recorded and watched, not shown
	waitFor(t, "the watcher to see the output", func() bool { return w.saw("o", "during-lock") })
	if strings.Contains(out.String(), "during-lock") {
		t.Errorf("the user saw output while locked: %q", out.String())
	}
	// what is typed while locked: dropped. The resize after it passes, and is recorded, once the line
	// before it was handled.
	marker := filepath.Join(t.TempDir(), "typed-while-locked")
	events <- ShellEvent{Input: []byte("touch " + marker + "\n")}
	events <- ShellEvent{Resize: true, Cols: 101, Rows: 30}
	waitFor(t, "the resize", func() bool { return w.saw("r", "101x30") })

	if err := e.g.Unlock(ctx, agent, id); !errors.Is(err, ErrLockForbidden) {
		t.Errorf("an agent unlocking: %v", err)
	}
	if err := e.g.Unlock(ctx, person, id); err != nil {
		t.Fatal(err)
	}
	if e.g.LockOf(id) != nil {
		t.Error("still locked")
	}
	events <- ShellEvent{Input: []byte("echo af''ter-unlock\n")}
	waitFor(t, "output after the unlock", func() bool { return strings.Contains(out.String(), "after-unlock") })
	if !strings.Contains(out.String(), "beacon: alice unlocked this session.") {
		t.Errorf("the user was not told: %q", out.String())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("what was typed while locked reached the machine: %v", err)
	}
	notesMu.Lock()
	if strings.Join(notes, ", ") != "locked by alice, unlocked" {
		t.Errorf("the terminal heard: %q", notes)
	}
	notesMu.Unlock()

	// locked again, it still ends when a person ends it
	if _, err := e.g.Lock(ctx, person, id, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.g.Terminate(ctx, person, id, "enough"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrTerminated) {
			t.Errorf("the shell: %v", err)
		}
	case <-time.After(testWait):
		t.Fatal("a locked session did not end when terminated")
	}
	close(events)

	rc, err := e.g.RecordingFor(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	cast, _ := io.ReadAll(rc)
	_ = rc.Close()
	for _, want := range []string{`"m","beacon: alice locked the session: checking the deploy"`, `"m","beacon: alice unlocked the session"`,
		`"m","beacon: alice locked the session"]`, "during-lock"} {
		if !strings.Contains(string(cast), want) {
			t.Errorf("the recording has no %s", want)
		}
	}
	if strings.Contains(string(cast), "typed-while-locked") {
		t.Error("the recording has input that did not reach the machine")
	}
	entries, _, _ := e.st.AuditQuery(store.AuditFilter{Limit: 50})
	var actions []string
	for _, a := range entries {
		if a.Action == "ssh_lock" || a.Action == "ssh_unlock" {
			actions = append(actions, a.Action+" "+a.Detail)
		}
	}
	if len(actions) != 3 || !strings.HasSuffix(actions[2], ": checking the deploy") || !strings.HasPrefix(actions[1], "ssh_unlock "+id) {
		t.Errorf("the audit log: %q", actions)
	}
	for _, want := range []string{"alice locked alice's session on box: checking the deploy", "alice unlocked alice's session on box"} {
		if !strings.Contains(e.bot.all(), want) {
			t.Errorf("the chat has no %q: %q", want, e.bot.all())
		}
	}
	if _, err := e.g.Lock(ctx, person, id, ""); !errors.Is(err, ErrNotLive) {
		t.Errorf("locking an ended session: %v", err)
	}
}

// TestLockedSessionOverSSH: an agent's own ssh with a terminal, locked from the host. What it types is
// dropped; after the unlock it reaches the machine again; and when the agent's access ends, Recheck closes
// the session though it is locked.
func TestLockedSessionOverSSH(t *testing.T) {
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	host := Actor{Name: "cli:root", Via: "cli"}
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RequestPty("xterm-256color", 40, 120, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	in, err := s.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	s.Stdout, s.Stderr = &out, &out
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = s.Wait(); close(done) }()
	id := e.liveID(t)
	_, _ = io.WriteString(in, "echo rea''dy\n")
	waitFor(t, "the shell", func() bool { return strings.Contains(out.String(), "ready") })

	if _, err := e.g.Lock(ctx, host, id, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the line saying who locked it", func() bool { return strings.Contains(out.String(), "beacon: cli:root locked this session.") })
	marker := filepath.Join(t.TempDir(), "typed-while-locked")
	_, _ = io.WriteString(in, "touch "+marker+"\n")
	time.Sleep(300 * time.Millisecond)
	if err := e.g.Unlock(ctx, host, id); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(in, "echo af''ter-unlock\n")
	waitFor(t, "output after the unlock", func() bool { return strings.Contains(out.String(), "after-unlock") })
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("what was typed while locked reached the machine: %v", err)
	}

	if _, err := e.g.Lock(ctx, host, id, "access review"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.UpdateToken("claude-code", func(tk *store.Token) error { tk.MachineAccess = store.NamedAccess("other"); return nil }); err != nil {
		t.Fatal(err)
	}
	e.g.Recheck()
	ended(t, done, "its access ending while locked")
}
