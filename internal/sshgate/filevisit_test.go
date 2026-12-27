package sshgate

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// visitSFTP gives the test machine an SFTP server, or skips the test where there is none.
func visitSFTP(t *testing.T, e *env) {
	t.Helper()
	server := sftpServer()
	if server == "" {
		t.Skip("no sftp-server here")
	}
	e.tg.mu.Lock()
	e.tg.sftp = server
	e.tg.mu.Unlock()
}

// sftpSessions are the SFTP sessions on record, newest first.
func sftpSessions(e *env) []store.SessionRecord {
	return e.st.Sessions(100, func(r store.SessionRecord) bool { return r.Kind == "sftp" })
}

// waitEnded waits until the session id has ended.
func waitEnded(t *testing.T, e *env, id string) {
	t.Helper()
	deadline := time.Now().Add(testWait)
	for {
		if r, ok := e.st.Session(id); ok && !r.Ended.IsZero() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s did not end", id)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFileManagerVisitIsOneSession(t *testing.T) {
	t.Parallel()
	e := setup(t)
	visitSFTP(t, e)
	ctx := context.Background()
	who := Actor{Name: "claude-code", Via: "console", Key: "token:claude-code"}
	const visit = "visit-0001"
	home := e.tg.home

	l, err := e.g.ListFiles(ctx, who, "box", "", visit, home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.UploadFile(ctx, who, "box", "", visit, home+"/a.txt", strings.NewReader("hello")); err != nil {
		t.Fatal(err)
	}
	if err := e.g.ChangeFiles(ctx, who, "box", FileOp{Op: "mkdir", Path: home + "/d", Visit: visit}); err != nil {
		t.Fatal(err)
	}
	// operations that overlap each take a channel of their own on the visit's one connection
	var wg sync.WaitGroup
	errs := make([]error, 4)
	outs := make([]bytes.Buffer, 4)
	for i := range 4 {
		wg.Go(func() {
			errs[i] = e.g.DownloadFile(ctx, who, "box", "", visit, home+"/a.txt", func(int64) {}, &outs[i])
		})
	}
	wg.Wait()
	for i := range 4 {
		if errs[i] != nil || outs[i].String() != "hello" {
			t.Fatalf("download %d in the visit: %q %v", i, outs[i].String(), errs[i])
		}
	}
	again, err := e.g.ListFiles(ctx, who, "box", "", visit, home)
	if err != nil || again.Session != l.Session {
		t.Fatalf("a listing later in the visit: session %s, want %s (%v)", again.Session, l.Session, err)
	}
	ss := sftpSessions(e)
	if len(ss) != 1 || ss[0].ID != l.Session || !ss[0].Ended.IsZero() || ss[0].Command != "file manager" {
		t.Fatalf("a visit is one open session, file manager: %+v", ss)
	}
	moves, _, _ := e.st.TransferRecords(store.RecordFilter{Limit: 100})
	ops := map[string]int{}
	for _, x := range moves {
		if x.Session != l.Session {
			t.Errorf("a transfer of the visit in another session: %+v", x)
		}
		ops[x.Operation]++
	}
	if ops["upload"] != 1 || ops["mkdir"] != 1 || ops["download"] != 4 {
		t.Errorf("each operation of the visit is a file transfer of its session: %v", ops)
	}

	// someone else naming the same visit gets one of their own
	other := Actor{Name: "ada", Via: "console", Key: "user:ada"}
	e.g.EndFileVisit(other, "box", visit)
	if r, _ := e.st.Session(l.Session); !r.Ended.IsZero() {
		t.Fatal("ending another's visit ended this one")
	}

	// leaving ends it; the same visit named again is a new session
	e.g.EndFileVisit(who, "box", visit)
	waitEnded(t, e, l.Session)
	next, err := e.g.ListFiles(ctx, who, "box", "", visit, home)
	if err != nil || next.Session == l.Session {
		t.Fatalf("the visit named again after it ended: %s %v", next.Session, err)
	}

	// access ending closes it (Recheck), as it closes any session
	if _, err := e.st.UpdateToken("claude-code", func(tk *store.Token) error { tk.MachineAccess = store.NamedAccess("other"); return nil }); err != nil {
		t.Fatal(err)
	}
	e.g.Recheck()
	waitEnded(t, e, next.Session)
	if _, err := e.g.ListFiles(ctx, who, "box", "", visit, home); err == nil {
		t.Fatal("a visit went on after its access ended")
	}
	if _, err := e.st.UpdateToken("claude-code", func(tk *store.Token) error { tk.MachineAccess = store.AllAccess(); return nil }); err != nil {
		t.Fatal(err)
	}

	// the pause switch closes it
	paused, err := e.g.ListFiles(ctx, who, "box", "", visit, home)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.g.SetPaused(ctx, Actor{Name: "ada", Via: "cli"}, true); err != nil {
		t.Fatal(err)
	}
	waitEnded(t, e, paused.Session)
	if err := e.g.SetPaused(ctx, Actor{Name: "ada", Via: "cli"}, false); err != nil {
		t.Fatal(err)
	}

	// a person ending its session ends the visit
	ended, err := e.g.ListFiles(ctx, who, "box", "", visit, home)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.g.Terminate(ctx, Actor{Name: "ada", Via: "cli"}, ended.Session, "done here"); err != nil {
		t.Fatal(err)
	}
	waitEnded(t, e, ended.Session)
	e.g.visits.mu.Lock()
	left := len(e.g.visits.by)
	e.g.visits.mu.Unlock()
	if left != 0 {
		t.Errorf("%d visits left open after their sessions ended", left)
	}

	// without a visit, each call is a session of its own, as for scripts
	before := len(sftpSessions(e))
	if _, err := e.g.ListFiles(ctx, who, "box", "", "", home); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.ListFiles(ctx, who, "box", "", "", home); err != nil {
		t.Fatal(err)
	}
	if got := len(sftpSessions(e)); got != before+2 {
		t.Errorf("calls without a visit: %d sessions, want %d", got, before+2)
	}
	if _, err := e.g.ListFiles(ctx, who, "box", "", "bad visit!", home); err == nil {
		t.Error("a malformed visit was taken")
	}
}

func TestFileManagerVisitEndsWhenIdle(t *testing.T) { // not beside others: it changes a time all share
	e := setup(t)
	visitSFTP(t, e)
	was := fileVisitIdle
	fileVisitIdle = 100 * time.Millisecond
	t.Cleanup(func() { fileVisitIdle = was })
	who := Actor{Name: "claude-code", Via: "console", Key: "token:claude-code"}
	l, err := e.g.ListFiles(context.Background(), who, "box", "", "visit-idle", e.tg.home)
	if err != nil {
		t.Fatal(err)
	}
	waitEnded(t, e, l.Session)
}

// TestFileManagerVisitKeepsEachRun checks that a call naming another agent run, or another reason, than
// the visit was opened with is not recorded as the earlier one's: it has a visit of its own.
func TestFileManagerVisitKeepsEachRun(t *testing.T) {
	t.Parallel()
	e := setup(t)
	visitSFTP(t, e)
	ctx := context.Background()
	home := e.tg.home
	const visit = "visit-runs"
	first := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code", Run: "alert-1/delivery-1", Reason: "look at the logs"}
	l, err := e.g.ListFiles(ctx, first, "box", "", visit, home)
	if err != nil {
		t.Fatal(err)
	}
	second := first
	second.Run, second.Reason = "alert-2/delivery-2", "clear the disk"
	if _, err := e.g.UploadFile(ctx, second, "box", "", visit, home+"/b.txt", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	moves, _, _ := e.st.TransferRecords(store.RecordFilter{Limit: 100})
	var up *store.TransferRecord
	for i := range moves {
		if moves[i].Operation == store.TransferUpload {
			up = &moves[i]
		}
	}
	if up == nil {
		t.Fatal("the upload is not on record")
	}
	if up.Run != second.Run || up.Reason != second.Reason || up.Session == l.Session {
		t.Errorf("an upload for another run is recorded as the visit's first run: run %q reason %q session %s (the first's %s)",
			up.Run, up.Reason, up.Session, l.Session)
	}
	// ending the visit ends it whatever run the call to end it names
	e.g.EndFileVisit(Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}, "box", visit)
	waitEnded(t, e, l.Session)
	waitEnded(t, e, up.Session)
}
