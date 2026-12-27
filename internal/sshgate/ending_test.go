package sshgate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// openPTY opens a session with a terminal on box as the agent and runs command in it. Nothing reads what
// the machine sends unless the caller does.
func (e *env) openPTY(t *testing.T, command string) ssh.Channel {
	t.Helper()
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	ch, reqs, err := cl.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqs)
	pty := struct {
		Term                 string
		Cols, Rows, Wpx, Hpx uint32
		Modes                string
	}{"xterm", 80, 24, 0, 0, "\x00"}
	if ok, err := ch.SendRequest("pty-req", true, ssh.Marshal(&pty)); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := ch.SendRequest("exec", true, ssh.Marshal(struct{ C string }{command})); !ok || err != nil {
		t.Fatal(ok, err)
	}
	return ch
}

// captured is what the recordings hold now, sealed or not.
func (e *env) captured() string {
	var b strings.Builder
	_ = filepath.WalkDir(e.dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := os.ReadFile(path)
			b.Write(data)
		}
		return nil
	})
	return b.String()
}

// recordings are the files of the recordings, sealed or not.
func (e *env) recordings() (paths []string) {
	_ = filepath.WalkDir(e.dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, path)
		}
		return nil
	})
	return paths
}

// within runs f and fails when it takes longer than d.
func within(t *testing.T, what string, d time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s took longer than %v", what, d)
	}
}

// listener accepts connections on this host and answers nothing: what a forward leads to.
func listener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	return ln.Addr().String()
}

// TestStopFilesOpenSessions: as Beacon stops, every session open then is on record with its end before
// Stop returns, its recording sealed, whatever it is: a command over ssh, a forwarded port, a terminal in
// the console, a visit of the file manager, a command of the API and of a job. Nothing starts afterwards.
func TestStopFilesOpenSessions(t *testing.T) { // not beside others: what it holds against Beacon's own times leaves little for a busy machine
	needShell(t)
	e := setup(t)
	alice, _ := e.people(t)
	who := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}

	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start("echo before-the-stop; sleep 20"); err != nil {
		t.Fatal(err)
	}
	if c, err := cl.Dial("tcp", listener(t)); err != nil {
		t.Fatal(err)
	} else {
		defer func() { _ = c.Close() }()
	}
	ended := make(chan string, 3)
	go func() {
		_, _ = e.g.InteractiveShell(context.Background(), alice, "box", ShellIO{Cols: 80, Rows: 24,
			Output: func([]byte) error { return nil }, Events: make(chan ShellEvent)})
		ended <- "terminal"
	}()
	go func() {
		_, _ = e.g.Run(context.Background(), who, "box", RunInput{Command: "echo ran-by-the-api; sleep 20"})
		ended <- "command"
	}()
	job, err := e.g.StartJob(context.Background(), who, JobInput{Machines: []string{"box"}, Command: "sleep 20", Timeout: 60})
	if err != nil {
		t.Fatal(err)
	}
	want := 5
	if server := sftpServer(); server != "" {
		want++
		e.tg.mu.Lock()
		e.tg.sftp = server
		e.tg.mu.Unlock()
		if _, err := e.g.ListFiles(context.Background(), alice, "box", "", "visit-0001", "/"); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "the live sessions", func() bool {
		n := 0
		for _, r := range e.st.Sessions(100, nil) {
			if r.Ended.IsZero() {
				n++
			}
		}
		return n == want
	})
	waitFor(t, "the command's output on record", func() bool { return strings.Contains(e.captured(), "before-the-stop") })

	// What writes a record once its session has ended is waited for too: the command over ssh, the one of
	// the API, the job and its run.
	if _, work := e.g.filing.left(); work != 4 {
		t.Errorf("%d of 4 that write records are waited for", work)
	}
	at := time.Now()
	e.g.Stop()
	if d := time.Since(at); d >= stopWait {
		t.Errorf("stopping took %v: it gave up waiting", d)
	}
	recs := e.st.Sessions(100, nil)
	if len(recs) != want {
		t.Fatalf("%d sessions on record", len(recs))
	}
	for _, r := range recs {
		if r.Ended.IsZero() || r.Stopped != store.StoppedInterrupted || r.RecordingState == store.EvidenceCapturing || r.TranscriptState == store.EvidenceCapturing {
			t.Errorf("%s %q: ended %v, stopped %q, recording %s, transcript %s", r.Kind, r.Command, r.Ended, r.Stopped, r.RecordingState, r.TranscriptState)
		}
	}
	_ = filepath.WalkDir(e.dir, func(path string, _ fs.DirEntry, _ error) error {
		if strings.HasSuffix(path, activeSuffix) {
			t.Errorf("a recording is not sealed: %s", path)
		}
		return nil
	})
	cmds, _, err := e.st.CommandRecords(store.RecordFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, c := range cmds {
		kinds[c.Kind]++
	}
	if kinds["exec"] != 2 || kinds["job"] != 1 {
		t.Errorf("command records %v", kinds)
	}
	if j, _ := e.st.Job(job.ID); j.State != store.JobInterrupted || j.Results[0].State != store.JobInterrupted {
		t.Errorf("the job is %s, its run %s", j.State, j.Results[0].State)
	}
	for range 2 {
		<-ended
	}
	if _, err := e.g.Run(context.Background(), who, "box", RunInput{Command: "true"}); !errors.Is(err, ErrEvidenceUnavailable) {
		t.Errorf("a command after the stop: %v", err)
	}
	if n := len(e.st.Sessions(100, nil)); n != want {
		t.Errorf("%d sessions after the stop", n)
	}
}

// Stop waits for a record that is being written after its session's end, and for no longer than it has to.
func TestStopWaitsForRecords(t *testing.T) {
	t.Parallel()
	e := setup(t)
	id := e.killed(t, Actor{Name: "claude-code", Via: "ssh", Key: "token:claude-code"}, "exec", "true", false, nil)
	written := e.g.working()
	stopped := make(chan struct{})
	go func() {
		e.g.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("it did not wait")
	case <-time.After(300 * time.Millisecond):
	}
	written()
	select {
	case <-stopped:
	case <-time.After(testWait):
		t.Fatal("it waits on")
	}
	e.g.EndInterrupted() // Beacon is stopping: this is the next start's
	if r, _ := e.st.Session(id); !r.Ended.IsZero() {
		t.Error("a session was ended after the stop")
	}
	e.next(t).EndInterrupted()
}

// TestHoldFilesOpenSessions: an instance that gives up the lease does so once its sessions are on record.
func TestHoldFilesOpenSessions(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	e.openPTY(t, "sleep 20")
	id := e.liveID(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.g.Hold(ctx)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("it let go at once")
	case <-time.After(100 * time.Millisecond):
	}
	if r, _ := e.st.Session(id); !r.Ended.IsZero() {
		t.Fatal("a session of its own was ended as one left open")
	}
	cancel()
	<-done
	if r, _ := e.st.Session(id); r.Ended.IsZero() || r.Stopped != store.StoppedInterrupted {
		t.Errorf("it let go before the session was on record: %+v", r)
	}
	if out, _, code := e.run(t, "box", "echo again"); code != 0 || !strings.Contains(out, "again") { // it may hold the lease again
		t.Errorf("after it: %q, %d", out, code)
	}
}

// killed opens a session of kind as who and leaves it as a Beacon that is killed would: its record
// without an end, its recording a capture. It returns the session's ID.
func (e *env) killed(t *testing.T, who Actor, kind, command string, pty bool, use func(s *session)) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the capture stays open here, as a killed Beacon's does not, and is not renamed while it is")
	}
	m, _ := e.st.Machine("box")
	s := e.g.newSession(who, m, newID(time.Now())+"-1")
	s.pty = pty
	if err := s.start(kind, command); err != nil {
		t.Fatal(err)
	}
	if use != nil {
		use(s)
	}
	e.g.endLive(s.rec.ID)
	e.g.filing.end(s.rec.ID) // an earlier Beacon's
	return s.rec.ID
}

// next is the gate of the Beacon that starts after this one, on the same data.
func (e *env) next(t *testing.T) *Gate {
	t.Helper()
	d := e.g.d
	d.Files = nil
	g, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestEndInterrupted: what a Beacon that was killed left open is ended by its next start: the record has
// its end and says it was interrupted, the recording is sealed as far as it goes and played like any
// other, and a command that ran is on record as one. A session open now is left alone.
func TestEndInterrupted(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice, _ := e.people(t)
	who := Actor{Name: "claude-code", Via: "ssh", Key: "token:claude-code"}
	shell := e.killed(t, who, "shell", "", true, func(s *session) {
		s.output([]byte("$ "), false)
		s.output([]byte("on the screen\r\n"), false)
		if !s.cast.event("m", "a mark") {
			t.Fatal("no mark")
		}
	})
	command := e.killed(t, who, "exec", "deploy --all", false, func(s *session) { s.output([]byte("deploying\n"), false) })
	copied := e.killed(t, who, "exec", "scp -t /srv/app", false, nil)
	forward := e.killed(t, who, "forward", "127.0.0.1:5432", false, nil)
	done := e.killed(t, who, "exec", "true", false, nil)
	r, _ := e.st.Session(done)
	r.Ended, r.RecordingState, r.TranscriptState = r.Started.Add(time.Second), store.EvidenceComplete, store.EvidenceComplete
	if err := e.st.PutSession(r); err != nil {
		t.Fatal(err)
	}

	g := e.next(t)
	m, _ := e.st.Machine("box")
	open := g.newSession(who, m, newID(time.Now())+"-1")
	if err := open.start("exec", "still running"); err != nil {
		t.Fatal(err)
	}
	g.EndInterrupted()

	p, _ := g.principal(alice)
	for id, want := range map[string]struct{ recording, transcript store.EvidenceState }{
		shell:   {store.EvidenceTruncated, store.EvidenceUnavailable},
		command: {store.EvidenceTruncated, store.EvidenceUnavailable},
		copied:  {store.EvidenceTruncated, store.EvidenceUnavailable},
		forward: {store.EvidenceMetadataOnly, store.EvidenceMetadataOnly},
	} {
		r, _ := e.st.Session(id)
		if r.Ended.IsZero() || r.Ended.Before(r.Started) || r.Stopped != store.StoppedInterrupted || r.RecordingState != want.recording || r.TranscriptState != want.transcript {
			t.Errorf("%s: %+v", r.Kind, r)
		}
		if r.RecordingState != store.EvidenceTruncated {
			continue
		}
		rc, err := g.RecordingFor(p, id)
		if err != nil {
			t.Fatalf("%s: %v", r.Kind, err)
		}
		cast, _ := io.ReadAll(rc)
		_ = rc.Close()
		for line := range bytes.Lines(cast) {
			if !json.Valid(line) {
				t.Errorf("%s: a line of its recording is %q", r.Kind, line)
			}
		}
		if id == shell && !bytes.Contains(cast, []byte("on the screen")) {
			t.Errorf("the recording holds %s", cast)
		}
	}
	if r, _ := e.st.Session(shell); r.BytesOut != int64(len("$ on the screen\r\n")) {
		t.Errorf("%d bytes out", r.BytesOut)
	}
	cmds, _, _ := e.st.CommandRecords(store.RecordFilter{Session: command, Limit: 10})
	if len(cmds) != 1 || cmds[0].Kind != "exec" || cmds[0].Command != "deploy --all" || !strings.HasPrefix(cmds[0].Error, "interrupted") || cmds[0].Exit != nil {
		t.Errorf("the command's record: %+v", cmds)
	}
	moves, _, _ := e.st.TransferRecords(store.RecordFilter{Session: copied, Limit: 10})
	if len(moves) != 1 || moves[0].Path != "/srv/app" || moves[0].Result != store.TransferFailed || !strings.HasPrefix(moves[0].Error, "interrupted") {
		t.Errorf("the copy's record: %+v", moves)
	}
	if r, _ := e.st.Session(done); r.Stopped != "" {
		t.Errorf("a session that had ended was ended again: %+v", r)
	}
	if r, _ := e.st.Session(open.rec.ID); !r.Ended.IsZero() || !g.Live(open.rec.ID) {
		t.Errorf("a session open now was ended: %+v", r)
	}
	open.finish(nil, true)

	audits := len(e.st.AuditLog(1000))
	e.next(t).EndInterrupted() // the start after that has nothing to do
	if n := len(e.st.AuditLog(1000)); n != audits {
		t.Errorf("a second start wrote %d entries more", n-audits)
	}
}

// A session whose transcript was sealed had ended: only its record was not stored, and it is read back.
func TestEndInterruptedKeepsAFiledEnd(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "ssh", Key: "token:claude-code"}
	var before store.SessionRecord
	zero := 0
	id := e.killed(t, who, "exec", "make", false, func(s *session) {
		before = s.record()
		s.output([]byte("made\n"), false)
		s.finish(&zero, true)
	})
	if err := e.st.PutSession(before); err != nil { // as it stood while it ran
		t.Fatal(err)
	}
	e.next(t).EndInterrupted()
	r, _ := e.st.Session(id)
	if r.Ended.IsZero() || r.Stopped != "" || r.Exit == nil || *r.Exit != 0 || r.RecordingState != store.EvidenceComplete || r.TranscriptState != store.EvidenceComplete {
		t.Errorf("%+v", r)
	}
	if cmds, _, _ := e.st.CommandRecords(store.RecordFilter{Session: id, Limit: 10}); len(cmds) != 1 || cmds[0].Error != "" || cmds[0].Exit == nil {
		t.Errorf("its command's record: %+v", cmds)
	}
}

// Of a pair, an instance leaves a session alone whose recording it does not have: the other recorded it.
func TestEndInterruptedOfAPair(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "ssh", Key: "token:claude-code"}
	here := e.killed(t, who, "exec", "here", false, nil)
	there := e.killed(t, who, "exec", "there", false, func(s *session) {
		if err := (DirFiles{Dir: e.dir}).Remove(s.rec.Recording + ".cast"); err != nil {
			t.Fatal(err)
		}
	})
	g := e.next(t)
	g.SetLeader(func() bool { return true })
	g.EndInterrupted()
	if r, _ := e.st.Session(here); r.Ended.IsZero() {
		t.Error("its own was not ended")
	}
	if r, _ := e.st.Session(there); !r.Ended.IsZero() {
		t.Errorf("the other's was ended: %+v", r)
	}
	e.next(t).EndInterrupted() // alone, nobody else has it
	if r, _ := e.st.Session(there); r.Ended.IsZero() || r.RecordingState != store.EvidenceUnavailable {
		t.Errorf("alone: %+v", r)
	}
}

// TestStalledClient: a client that reads nothing any more is ended as fast as any other, and holds up
// neither a person who shares, joins or ends the session nor the end of others' access.
func TestStalledClient(t *testing.T) { // not beside others: what it holds against Beacon's own times leaves little for a busy machine
	needShell(t)
	const flood = "yes 0123456789012345678901234567890123456789; true"
	ended := func(e *env, id string) func() bool {
		return func() bool {
			r, _ := e.st.Session(id)
			return !r.Ended.IsZero() && !e.g.Live(id)
		}
	}
	// full waits until the client's window is full: the machine's output stops coming.
	full := func(t *testing.T, e *env) {
		t.Helper()
		last := -1
		waitFor(t, "the client's window to fill", func() bool {
			n := len(e.captured())
			still := n == last && n > 1<<20
			last = n
			time.Sleep(200 * time.Millisecond)
			return still
		})
	}
	t.Run("ended by a person", func(t *testing.T) {
		e := setup(t)
		alice, _ := e.people(t)
		ch := e.openPTY(t, flood)
		id := e.liveID(t)
		full(t, e)
		within(t, "ending it", 2*time.Second, func() {
			if err := e.g.Terminate(context.Background(), alice, id, "stop it"); err != nil {
				t.Error(err)
			}
		})
		waitFor(t, "its end on record", ended(e, id))
		before, _ := e.st.Session(id)
		if before.Stopped != store.StoppedTerminated || before.StoppedBy != "alice" {
			t.Errorf("%+v", before)
		}
		size := len(e.captured())
		within(t, "the client's end once it reads again", testWait, func() { _, _ = io.Copy(io.Discard, ch) })
		if after, _ := e.st.Session(id); after.BytesOut != before.BytesOut || len(e.captured()) != size {
			t.Error("what the client read after the end changed the record")
		}
	})
	t.Run("someone else's access ends", func(t *testing.T) {
		e := setup(t)
		alice, bob := e.people(t)
		e.openPTY(t, flood)
		id := e.liveID(t)
		full(t, e)
		var j *joiner
		within(t, "sharing and joining", 2*time.Second, func() {
			sh, err := e.g.Share(context.Background(), alice, id, ShareInput{Person: "bob", Mode: ShareType, Minutes: 10})
			if err == nil {
				j, err = e.join(t, bob, id, sh.ID, "")
			}
			if err != nil {
				t.Error(err)
			}
		})
		if j == nil {
			t.FailNow()
		}
		disable(t, e, "bob")
		within(t, "Recheck", 2*time.Second, func() { e.g.Recheck() })
		j.gone(t, "his account was disabled")
		if !e.g.Live(id) {
			t.Error("the session ended with bob's access")
		}
	})
	t.Run("its own access ends", func(t *testing.T) {
		e := setup(t)
		e.openPTY(t, flood)
		id := e.liveID(t)
		full(t, e)
		if _, err := e.st.UpdateToken("claude-code", func(tk *store.Token) error { tk.MachineAccess = store.NamedAccess(); return nil }); err != nil {
			t.Fatal(err)
		}
		within(t, "Recheck", closeWait+time.Second, func() { e.g.Recheck() })
		waitFor(t, "its end on record", ended(e, id))
	})
	t.Run("Beacon stops", func(t *testing.T) {
		e := setup(t)
		e.openPTY(t, flood)
		id := e.liveID(t)
		full(t, e)
		within(t, "stopping", stopWait, func() { e.g.Stop() })
		if !ended(e, id)() {
			t.Error("it is not on record")
		}
	})
	t.Run("a database's client", func(t *testing.T) {
		f := pgCustodyServer(t, "orders_ro", "pg-s3cret-Pa55")
		e := dbEnv(t, store.DatabasePostgres, f.addr, "orders_ro", "pg-s3cret-Pa55")
		alice, _ := e.people(t)
		cl, err := e.client(t, "claude-code", e.agentKey)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = cl.Close() }()
		conn, err := cl.Dial("tcp", "orders:5432")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = conn.Write(pgStartup("user", "ro", "database", "orders", "application_name", "psql"))
		pgUntilReady(t, bufio.NewReader(conn))
		_, _ = conn.Write(pgMsg('Q', cstr("SELECT flood")))
		id := e.liveID(t)
		var last int64 = -1
		waitFor(t, "the client's window to fill", func() bool {
			n := e.g.live.get(id).session.out.Load()
			still := n == last && n > 1<<20
			last = n
			time.Sleep(200 * time.Millisecond)
			return still
		})
		within(t, "ending it", 2*time.Second, func() {
			if err := e.g.Terminate(context.Background(), alice, id, "stop it"); err != nil {
				t.Error(err)
			}
		})
		waitFor(t, "its end on record", ended(e, id))
	})
	t.Run("in the console", func(t *testing.T) {
		e := setup(t)
		alice, bob := e.people(t)
		var stuck atomic.Bool
		block := make(chan struct{})
		defer close(block)
		out := make(chan error, 1)
		go func() {
			_, err := e.g.InteractiveShell(context.Background(), alice, "box", ShellIO{Cols: 80, Rows: 24, Events: make(chan ShellEvent),
				Output: func([]byte) error {
					stuck.Store(true)
					<-block
					return nil
				}})
			out <- err
		}()
		id := e.liveID(t)
		waitFor(t, "the browser to stall", stuck.Load)
		within(t, "sharing and ending it", 2*time.Second, func() {
			sh, err := e.g.Share(context.Background(), alice, id, ShareInput{Person: "bob", Mode: ShareWatch, Minutes: 10})
			if err == nil {
				_, err = e.join(t, bob, id, sh.ID, "")
			}
			if err == nil {
				err = e.g.Terminate(context.Background(), alice, id, "stop it")
			}
			if err != nil {
				t.Error(err)
			}
		})
		within(t, "its end", 2*endWait+2*time.Second, func() { <-out })
		if !ended(e, id)() {
			t.Error("it is not on record")
		}
	})
}

func disable(t *testing.T, e *env, name string) {
	t.Helper()
	if _, err := e.st.UpdateAccount(name, func(a *store.Account) error { a.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
}

// startShell starts a shell's session on box without a machine behind it: what it shows is what the test
// says.
func (e *env) startShell(t *testing.T) *session {
	t.Helper()
	m, _ := e.st.Machine("box")
	s := e.g.newSession(Actor{Name: "claude-code", Key: "token:claude-code"}, m, newID(time.Now())+"-1")
	s.pty = true
	if err := s.start("shell", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.finish(nil, true) })
	return s
}

// TestWatchingEndsWithAccess: whoever watches a live session, or joined one to watch, sees nothing more of
// it once they may see it no longer: a person whose account is disabled, a token that is revoked. Whoever
// still may goes on.
func TestWatchingEndsWithAccess(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice, bob := e.people(t)
	if _, _, err := e.st.CreateToken("reader", []string{"status:read", "sessions:read"}, time.Hour, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.UpdateToken("reader", func(tk *store.Token) error { tk.MachineAccess = store.AllAccess(); return nil }); err != nil {
		t.Fatal(err)
	}
	s := e.startShell(t)
	watch := func(who Actor) (*watched, chan struct{}) {
		p, ok := e.g.principal(who)
		if !ok {
			t.Fatal("no " + who.Name)
		}
		_, c, err := e.g.Watch(context.Background(), p, s.rec.ID)
		if err != nil {
			t.Fatal(who.Name, err)
		}
		w, closed := &watched{}, make(chan struct{})
		go func() {
			w.follow(c)
			close(closed)
		}()
		return w, closed
	}
	alices, _ := watch(alice)
	bobs, bobsEnd := watch(bob)
	readers, readersEnd := watch(Actor{Name: "reader", Key: "token:reader"})
	sh, err := e.g.Share(context.Background(), alice, s.rec.ID, ShareInput{Person: "bob", Mode: ShareWatch, Minutes: 10})
	if err != nil {
		t.Fatal(err)
	}
	j, err := e.join(t, bob, s.rec.ID, sh.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	e.g.Recheck()
	s.output([]byte("everyone sees this\r\n"), false)
	for who, w := range map[string]*watched{"alice": alices, "bob": bobs, "the token": readers, "bob in his share": &j.seen} {
		waitFor(t, who+" to see it", func() bool { return w.saw("o", "everyone sees this") })
	}

	disable(t, e, "bob")
	if err := e.st.RevokeToken("reader"); err != nil {
		t.Fatal(err)
	}
	e.g.Recheck()
	s.output([]byte("not for them\r\n"), false)
	waitFor(t, "alice to see it", func() bool { return alices.saw("o", "not for them") })
	for who, closed := range map[string]chan struct{}{"bob": bobsEnd, "the token": readersEnd, "bob in his share": j.closed} {
		select {
		case <-closed:
		case <-time.After(testWait):
			t.Errorf("%s goes on watching", who)
		}
	}
	for who, w := range map[string]*watched{"bob": bobs, "the token": readers, "bob in his share": &j.seen} {
		if w.saw("o", "not for them") {
			t.Errorf("%s saw what came after", who)
		}
		if !w.saw("n", "your access to this machine ended") {
			t.Errorf("%s was not told why it ended", who)
		}
	}
	e.g.mu.Lock()
	n := len(e.g.parts)
	e.g.mu.Unlock()
	if n != 1 {
		t.Errorf("%d watchers are kept, not alice alone", n)
	}
}

// TestLateWatcherSeesTheScreen: whoever comes late is given the newest output, however many small pieces
// it came in, and still follows what comes next.
func TestLateWatcherSeesTheScreen(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice, _ := e.people(t)
	p, _ := e.g.principal(alice)
	s := e.startShell(t)
	catchUp := func() string {
		_, c, err := e.g.Watch(context.Background(), p, s.rec.ID)
		if err != nil {
			t.Fatal(err)
		}
		if free := cap(c) - len(c); free < liveQueue/2 {
			t.Errorf("the backlog leaves room for %d events", free)
		}
		s.output([]byte("the next"), false)
		var got strings.Builder
		for !strings.HasSuffix(got.String(), "the next") {
			select {
			case ev, open := <-c:
				if !open {
					t.Fatal("the watcher was dropped")
				}
				if ev.Type == "o" {
					got.WriteString(ev.Data)
				}
			case <-time.After(testWait):
				t.Fatalf("the watcher's output ends with %q", got.String()[max(0, got.Len()-100):])
			}
		}
		return got.String()
	}
	line := func(i int) string { return fmt.Sprintf("event number %05d\r\n", i) }
	for i := range 3000 {
		s.output([]byte(line(i)), false)
	}
	if got := catchUp(); !strings.Contains(got, line(0)) || !strings.Contains(got, line(2999)) || strings.Count(got, "event number") != 3000 {
		t.Errorf("%d of 3000 lines, the last %q", strings.Count(got, "event number"), got[max(0, len(got)-40):])
	}
	for i := range 3000 { // each its own event: no output follows output
		s.output([]byte(line(i)), false)
		s.resize(80+i%2, 24)
	}
	if got := catchUp(); !strings.Contains(got, line(2999)) {
		t.Errorf("the newest line is missing between resizes: %q", got[max(0, len(got)-40):])
	}
	pad := strings.Repeat(".", 200) // more than is kept: 660 KiB of output
	for i := range 3000 {
		s.output([]byte(pad+line(i)), false)
	}
	if got := catchUp(); !strings.Contains(got, line(2999)) || len(got) > liveBacklog+livePiece {
		t.Errorf("%d bytes, the last %q", len(got), got[max(0, len(got)-40):])
	}
}
