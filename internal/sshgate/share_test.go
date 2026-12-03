package sshgate

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// joiner is a participant in a test: what they type, and what they see.
type joiner struct {
	start  Joined
	typed  chan ShellEvent
	cancel context.CancelFunc
	seen   watched
	closed chan struct{}
}

func (e *env) join(t *testing.T, who Actor, id, share, code string) (*joiner, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	j := &joiner{typed: make(chan ShellEvent, 8), cancel: cancel, closed: make(chan struct{})}
	start, events, err := e.g.Join(ctx, who, id, share, code, j.typed)
	if err != nil {
		cancel()
		return nil, err
	}
	t.Cleanup(cancel)
	j.start = start
	go func() {
		j.seen.follow(events)
		close(j.closed)
	}()
	return j, nil
}

// gone waits for a participant's place to end.
func (j *joiner) gone(t *testing.T, what string) {
	t.Helper()
	select {
	case <-j.closed:
	case <-time.After(testWait):
		t.Fatalf("the participant stayed after %s", what)
	}
}

// person adds an account with role, invited by alice.
func (e *env) person(t *testing.T, name, role string) {
	t.Helper()
	inv, _, err := e.st.CreateInvitation(role, "", store.LinkMaker{Name: "alice", Key: "user:alice"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(inv, name, "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
}

// TestShareSession: alice shares her console terminal's session. Only a person who may end it shares it;
// people join it from the console, an agent never. bob, with a shell of his own on the machine, types in
// it and the machine gets what he types; dave, whose rules give him no shell there, and carol, a viewer,
// only watch, whatever the share says, and what they type is dropped. Everyone sees a line when someone
// joins or leaves; a lock stops participants' input too; removing someone, ending a share and its expiry
// each close the places they hold, and ending the session ends everyone's. The recording marks whose
// input follows, the command records name bob for his line, the session's record lists who joined, and
// the audit log and the chat have it all.
func TestShareSession(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	ctx := context.Background()
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	e.person(t, "bob", "oncall")
	e.person(t, "dave", "oncall")
	e.person(t, "carol", "viewer")
	everyone, _ := e.st.AccessRule(store.EveryoneRuleID)
	everyone.Actions = []string{store.ActionExec}
	if _, _, err := e.st.SaveAccessRule(everyone, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.SaveAccessRule(store.AccessRule{Name: "shell on box", Subjects: []store.Subject{{Kind: store.SubjectPerson, Name: "alice"},
		{Kind: store.SubjectPerson, Name: "bob"}}, Machines: store.MachineSelector{Names: []string{"box"}}, Actions: slices.Clone(store.Actions)},
		0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	bob := Actor{Name: "bob", Via: "console", Key: "user:bob"}
	dave := Actor{Name: "dave", Via: "console", Key: "user:dave"}
	carol := Actor{Name: "carol", Via: "console", Key: "user:carol"}
	agent := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}

	var out syncBuffer
	var noteMu sync.Mutex
	var notes [][]Participant
	events := make(chan ShellEvent, 8)
	done := make(chan error, 1)
	go func() {
		_, err := e.g.InteractiveShell(ctx, alice, "box", ShellIO{Cols: 100, Rows: 30,
			Output: func(p []byte) error { _, err := out.Write(p); return err },
			Participants: func(ps []Participant) {
				noteMu.Lock()
				defer noteMu.Unlock()
				notes = append(notes, ps)
			},
			Events: events})
		done <- err
	}()
	id := e.liveID(t)
	events <- ShellEvent{Input: []byte("echo rea''dy\n")}
	waitFor(t, "the shell", func() bool { return strings.Contains(out.String(), "ready") })

	// who may share, and what
	if _, err := e.g.Share(ctx, agent, id, ShareInput{Person: "bob", Mode: ShareType, Minutes: 60}); !errors.Is(err, ErrShareForbidden) {
		t.Errorf("an agent sharing: %v", err)
	}
	if _, err := e.g.Share(ctx, bob, id, ShareInput{Person: "dave", Mode: ShareWatch, Minutes: 60}); !errors.Is(err, ErrShareForbidden) {
		t.Errorf("someone else without machines:write sharing: %v", err)
	}
	for _, in := range []ShareInput{{Person: "bob", Mode: "drive", Minutes: 60}, {Person: "bob", Mode: ShareType, Minutes: 5},
		{Person: "bob", Mode: ShareType, Minutes: 25 * 60}, {Person: "bob", Link: true, Mode: ShareWatch, Minutes: 60}, {Mode: ShareWatch, Minutes: 60},
		{Person: "nobody", Mode: ShareWatch, Minutes: 60}, {Person: "alice", Mode: ShareWatch, Minutes: 60}} {
		if _, err := e.g.Share(ctx, alice, id, in); !errors.Is(err, ErrBadInput) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	toBob, err := e.g.Share(ctx, alice, id, ShareInput{Person: "bob", Mode: ShareType, Minutes: 60})
	if err != nil || toBob.Capped != "" || toBob.Code != "" || toBob.Owner != "alice" || toBob.Machine != "box" {
		t.Fatalf("a share with bob: %+v %v", toBob, err)
	}
	toDave, err := e.g.Share(ctx, alice, id, ShareInput{Person: "dave", Mode: ShareType, Minutes: 60})
	if err != nil || toDave.Capped != "access.denied" {
		t.Fatalf("a share to type with dave, who has no shell there: %+v %v", toDave, err)
	}
	link, err := e.g.Share(ctx, alice, id, ShareInput{Link: true, Mode: ShareType, Minutes: 10})
	if err != nil || link.Code == "" || link.Person != "" {
		t.Fatalf("a link: %+v %v", link, err)
	}
	if mine := e.g.SharedWith(bob); len(mine) != 1 || mine[0].ID != toBob.ID || mine[0].Code != "" {
		t.Errorf("shared with bob: %+v", mine)
	}
	if mine := e.g.SharedWith(dave); len(mine) != 1 || mine[0].Capped != "access.denied" {
		t.Errorf("shared with dave: %+v", mine)
	}
	if len(e.g.SharedWith(carol)) != 0 {
		t.Error("the link is in carol's list")
	}

	// who may join
	if _, err := e.join(t, agent, id, link.ID, link.Code); !errors.Is(err, ErrJoinForbidden) {
		t.Errorf("an agent joining: %v", err)
	}
	if _, err := e.join(t, dave, id, toBob.ID, ""); !errors.Is(err, ErrNoShare) {
		t.Errorf("dave through bob's share: %v", err)
	}
	if _, err := e.join(t, carol, id, link.ID, "wrong"); !errors.Is(err, ErrNoShare) {
		t.Errorf("a link with the wrong code: %v", err)
	}
	if _, err := e.join(t, alice, id, link.ID, link.Code); !errors.Is(err, ErrBadInput) {
		t.Errorf("joining your own session: %v", err)
	}

	// bob types, and the machine gets it
	b, err := e.join(t, bob, id, toBob.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if b.start.You.Mode != ShareType || b.start.You.Capped != "" || !b.start.Paste || b.start.Session.ID != id || len(b.start.Participants) != 1 {
		t.Errorf("bob's start: %+v", b.start)
	}
	waitFor(t, "the line saying bob joined", func() bool {
		return strings.Contains(out.String(), "beacon: bob joined the session to watch and type.")
	})
	b.typed <- ShellEvent{Input: []byte("echo fr''om-bob\n")}
	waitFor(t, "what bob typed, run", func() bool { return strings.Contains(out.String(), "from-bob") })
	waitFor(t, "bob to see it", func() bool { return b.seen.saw("o", "from-bob") })
	events <- ShellEvent{Input: []byte("echo al''ice-again\n")}
	waitFor(t, "alice's line after bob's", func() bool { return strings.Contains(out.String(), "alice-again") })

	// dave's share says type, his rules say watch: what he types is dropped
	d, err := e.join(t, dave, id, toDave.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if d.start.You.Mode != ShareWatch || d.start.You.Capped != "access.denied" || d.start.Paste {
		t.Errorf("dave's start: %+v", d.start)
	}
	waitFor(t, "bob to see dave join", func() bool { return b.seen.saw("n", "beacon: dave joined the session to watch") })
	typedByDave := filepath.Join(t.TempDir(), "typed-by-dave")
	d.typed <- ShellEvent{Input: []byte("touch " + typedByDave + "\n")}

	// carol, a viewer, through the link to type: she watches
	c, err := e.join(t, carol, id, link.ID, link.Code)
	if err != nil {
		t.Fatal(err)
	}
	if c.start.You.Mode != ShareWatch || c.start.You.Capped != "machine.forbidden" {
		t.Errorf("carol's start: %+v", c.start)
	}
	people, err := e.g.Shares(alice, id)
	if err != nil || len(people.Shares) != 3 || len(people.Participants) != 3 || people.Shares[2].Code != "" {
		t.Fatalf("the shares: %+v %v", people, err)
	}
	if _, err := e.g.Shares(bob, id); !errors.Is(err, ErrShareForbidden) {
		t.Errorf("bob listing the shares: %v", err)
	}

	// a lock stops bob's input too
	if _, err := e.g.Lock(ctx, alice, id, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "bob to hear of the lock", func() bool { return b.seen.saw("n", "alice locked the session") && b.seen.saw("l", "") })
	typedWhileLocked := filepath.Join(t.TempDir(), "typed-while-locked")
	b.typed <- ShellEvent{Input: []byte("touch " + typedWhileLocked + "\n")}
	time.Sleep(300 * time.Millisecond)
	if err := e.g.Unlock(ctx, alice, id); err != nil {
		t.Fatal(err)
	}
	b.typed <- ShellEvent{Input: []byte("echo af''ter-unlock\n")}
	waitFor(t, "bob's line after the unlock", func() bool { return strings.Contains(out.String(), "after-unlock") })
	for _, f := range []string{typedByDave, typedWhileLocked} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s reached the machine: %v", filepath.Base(f), err)
		}
	}

	// removing dave closes his place, and he may not come back
	if err := e.g.RemoveParticipant(ctx, bob, id, "dave"); !errors.Is(err, ErrShareForbidden) {
		t.Errorf("bob removing dave: %v", err)
	}
	if err := e.g.RemoveParticipant(ctx, alice, id, "nobody"); !errors.Is(err, ErrNoParticipant) {
		t.Errorf("removing nobody: %v", err)
	}
	if err := e.g.RemoveParticipant(ctx, alice, id, "dave"); err != nil {
		t.Fatal(err)
	}
	d.gone(t, "being removed")
	if !d.seen.saw("n", "beacon: alice removed you from the session") {
		t.Errorf("dave was not told: %+v", d.seen.evs)
	}
	if _, err := e.join(t, dave, id, toDave.ID, ""); !errors.Is(err, ErrJoinForbidden) {
		t.Errorf("dave joining again: %v", err)
	}
	waitFor(t, "the line saying dave was removed", func() bool { return strings.Contains(out.String(), "beacon: alice removed dave from the session.") })

	// ending the link's share closes carol's place
	if err := e.g.EndShare(ctx, alice, id, link.ID); err != nil {
		t.Fatal(err)
	}
	c.gone(t, "the share ending")
	if err := e.g.EndShare(ctx, alice, id, link.ID); !errors.Is(err, ErrNoShare) {
		t.Errorf("ending it again: %v", err)
	}

	// bob's share expires, and he leaves; a new one, and he is back
	e.g.expireShares(time.Now().Add(2 * time.Hour))
	b.gone(t, "the share expiring")
	if !b.seen.saw("n", "beacon: the share you joined through expired") {
		t.Error("bob was not told his share expired")
	}
	if _, err := e.join(t, bob, id, toBob.ID, ""); !errors.Is(err, ErrNoShare) {
		t.Errorf("joining through an expired share: %v", err)
	}
	again, err := e.g.Share(ctx, alice, id, ShareInput{Person: "bob", Mode: ShareWatch, Minutes: 30})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := e.join(t, bob, id, again.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if b2.start.You.Mode != ShareWatch || b2.start.You.Capped != "" {
		t.Errorf("bob through a share to watch: %+v", b2.start.You)
	}
	typedByWatcher := filepath.Join(t.TempDir(), "typed-by-watcher")
	b2.typed <- ShellEvent{Input: []byte("touch " + typedByWatcher + "\n")}
	time.Sleep(300 * time.Millisecond)
	events <- ShellEvent{Input: []byte("echo st''ill-alice\n")}
	waitFor(t, "alice's line after the watcher's keys", func() bool { return strings.Contains(out.String(), "still-alice") })
	if _, err := os.Stat(typedByWatcher); !os.IsNotExist(err) {
		t.Errorf("what a watcher typed reached the machine: %v", err)
	}
	noteMu.Lock()
	last := notes[len(notes)-1]
	noteMu.Unlock()
	if len(last) != 1 || last[0].Name != "bob" {
		t.Errorf("the terminal's list of who is in it: %+v", last)
	}

	// ending the session ends everyone's place
	if err := e.g.Terminate(ctx, alice, id, "done"); err != nil {
		t.Fatal(err)
	}
	b2.gone(t, "the session ending")
	if !b2.seen.saw("end", "") {
		t.Error("bob did not hear the end")
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrTerminated) {
			t.Errorf("the shell: %v", err)
		}
	case <-time.After(testWait):
		t.Fatal("the session did not end")
	}
	close(events)

	// the record
	rc, err := e.g.Recording(id)
	if err != nil {
		t.Fatal(err)
	}
	cast, _ := io.ReadAll(rc)
	_ = rc.Close()
	for _, want := range []string{`"m","beacon: bob joined the session to watch and type"`, `"m","beacon: input from bob"`, `fr''om-bob`,
		`"m","beacon: input from alice"`, `"m","beacon: dave joined the session to watch"`, `"m","beacon: alice removed dave from the session"`,
		`"m","beacon: carol left the session: alice ended the share"`, `"m","beacon: bob left the session: the share expired"`} {
		if !strings.Contains(string(cast), want) {
			t.Errorf("the recording has no %s", want)
		}
	}
	if strings.Contains(string(cast), "typed-by-dave") || strings.Contains(string(cast), "typed-while-locked") || strings.Contains(string(cast), "typed-by-watcher") {
		t.Error("the recording has input that did not reach the machine")
	}
	if i, j := strings.Index(string(cast), "beacon: input from bob"), strings.Index(string(cast), "fr''om-bob"); i < 0 || j < i {
		t.Error("bob's input is not after the marker that names him")
	}
	r, _ := e.st.Session(id)
	var joined []string
	for _, p := range r.Participants {
		if p.Left.IsZero() {
			t.Errorf("%s has not left: %+v", p.Name, p)
		}
		joined = append(joined, p.Name+" "+p.Mode)
	}
	if strings.Join(joined, ", ") != "bob type, dave watch, carol watch, bob watch" {
		t.Errorf("the record's participants: %q", joined)
	}
	alicePrincipal, _ := e.st.AccountPrincipal("alice")
	by := map[string]string{}
	waitFor(t, "the command records", func() bool { // a shell's records are written as its commands end
		cmds, _, err := e.g.CommandRecords(alicePrincipal, store.RecordFilter{Machine: "box", Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cmds {
			by[c.Command] = c.Actor
		}
		return by["echo fr''om-bob"] == "bob" && by["echo rea''dy"] == "alice" && by["echo al''ice-again"] == "alice"
	})
	entries, _, _ := e.st.AuditQuery(store.AuditFilter{Limit: 200})
	count := map[string]int{}
	for _, a := range entries {
		if strings.HasPrefix(a.Action, "ssh_share") {
			count[a.Action]++
		}
	}
	if count["ssh_share"] != 4 || count["ssh_share_join"] != 4 || count["ssh_share_remove"] != 1 || count["ssh_share_end"] != 3 ||
		count["ssh_share_leave"] != 2 {
		t.Errorf("the audit log: %v", count)
	}
	for _, want := range []string{"alice shared alice's session on box with bob (watch and type) until", "bob joined alice's session on box (watch and type)",
		"dave joined alice's session on box (watch only)", "alice removed dave from alice's session on box",
		"alice ended the share of alice's session on box with anyone signed in with the link"} {
		if !strings.Contains(e.bot.all(), want) {
			t.Errorf("the chat has no %q", want)
		}
	}
	if _, err := e.g.Share(ctx, alice, id, ShareInput{Person: "bob", Mode: ShareWatch, Minutes: 30}); !errors.Is(err, ErrNotLive) {
		t.Errorf("sharing an ended session: %v", err)
	}
}

// TestShareSessionOverSSH: an agent's own ssh with a terminal, shared by a person who may end it. What
// the participant types reaches the shell beside what the agent types, and when the participant's own
// access ends, Recheck closes their place while the session goes on. A session without a terminal cannot
// be shared.
func TestShareSessionOverSSH(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	ctx := context.Background()
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	e.person(t, "bob", "oncall")
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	bob := Actor{Name: "bob", Via: "console", Key: "user:bob"}

	// a command without a terminal cannot be shared
	ran := make(chan error, 1)
	go func() {
		_, err := e.g.Run(ctx, Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}, "box", RunInput{Command: "sleep 20"})
		ran <- err
	}()
	toolID := e.liveID(t)
	if _, err := e.g.Share(ctx, alice, toolID, ShareInput{Person: "bob", Mode: ShareWatch, Minutes: 10}); !errors.Is(err, ErrNotShareable) {
		t.Errorf("sharing a tool's command: %v", err)
	}
	if err := e.g.Terminate(ctx, alice, toolID, "done"); err != nil {
		t.Fatal(err)
	}
	<-ran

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
	finished := make(chan struct{})
	go func() { _ = s.Wait(); close(finished) }()
	id := e.liveID(t)
	_, _ = io.WriteString(in, "echo rea''dy\n")
	waitFor(t, "the shell", func() bool { return strings.Contains(out.String(), "ready") })

	sh, err := e.g.Share(ctx, alice, id, ShareInput{Person: "bob", Mode: ShareType, Minutes: 10})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent to hear of the share", func() bool { return strings.Contains(out.String(), "beacon: alice shared this session with bob") })
	b, err := e.join(t, bob, id, sh.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if b.start.You.Mode != ShareType {
		t.Fatalf("bob's start: %+v", b.start)
	}
	b.typed <- ShellEvent{Input: []byte("echo fr''om-bob\n")}
	waitFor(t, "what bob typed, run", func() bool { return strings.Contains(out.String(), "from-bob") })

	// bob's own access ends: his place closes, the agent's session goes on
	if _, err := e.st.UpdateAccount("bob", func(a *store.Account) error { a.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	e.g.Recheck()
	b.gone(t, "his access ending")
	if !b.seen.saw("n", "beacon: your access to this machine ended") {
		t.Error("bob was not told why")
	}
	alive(t, finished, "a participant's access ending")
	_, _ = io.WriteString(in, "echo st''ill-here\n")
	waitFor(t, "the agent's shell", func() bool { return strings.Contains(out.String(), "still-here") })
	if err := e.g.Terminate(ctx, alice, id, "done"); err != nil {
		t.Fatal(err)
	}
	ended(t, finished, "being ended")
}

// TestShellLogNamesWhoEntered: with the shell integration, a command entered by someone who joined the
// session through a share names them in the transcript and goes to the command rules with them; the
// session's own user's commands name nobody, whoever typed part of the line.
func TestShellLogNamesWhoEntered(t *testing.T) {
	l := &shellLog{now: time.Now}
	var checked []string
	l.started = func(cmd string, by *Actor) string {
		if by != nil {
			checked = append(checked, cmd+" by "+by.Name)
		}
		return ""
	}
	bob := Actor{Name: "bob", Key: "user:bob"}
	l.output([]byte("\x1b]133;A\a$ \x1b]133;B\a"))
	l.input([]byte("echo "))
	l.inputBy([]byte("hi\r"), &bob)
	l.output([]byte("\x1b]133;C;echo hi\ahi\r\n\x1b]133;D;0\a\x1b]133;A\a$ \x1b]133;B\a"))
	l.inputBy([]byte("upt"), &bob)
	l.input([]byte("ime\r"))
	l.output([]byte("\x1b]133;C;uptime\aup\r\n\x1b]133;D;0\a"))
	cs, _ := l.done()
	if len(cs) != 2 || cs[0].By != "bob" || cs[0].byKey != "user:bob" || cs[1].By != "" {
		t.Errorf("commands %+v", cs)
	}
	if strings.Join(checked, ", ") != "echo hi by bob" {
		t.Errorf("the command rules were asked about %q", checked)
	}
}
