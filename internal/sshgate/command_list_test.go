package sshgate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// A list of command records says of each what is there of its session: open, ended or gone, and whether a
// recording can be played. A record outlives its session: its output's answer then says so plainly, to
// those who may see the record, and to nobody else.
func TestCommandsSayWhatIsThereOfTheirSessions(t *testing.T) {
	t.Parallel()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	g, err := New(Deps{Store: st, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, name := range []string{"web", "db"} {
		if err := st.PutMachine(store.Machine{Name: name, Address: name + ".example.com:22", User: "deploy", Added: now.Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := st.Machine("web")
	id := func(n string) string { return now.Format("20060102-150405") + "-" + n + "-1" }
	type want struct {
		state string
		plays bool
	}
	wants := map[string]want{}
	for _, c := range []struct {
		id    string
		r     *store.SessionRecord // nil: gone
		live  bool
		plays bool
		state string
	}{
		{"aaaaa0", &store.SessionRecord{Kind: "exec", Recording: "a", Ended: now, RecordingState: store.EvidenceComplete}, false, true, "ended"},
		{"aaaaa1", &store.SessionRecord{Kind: KindDatabase, Recording: "b", Ended: now, RecordingState: store.EvidenceTruncated}, false, true, "ended"},
		{"aaaaa2", &store.SessionRecord{Kind: "forward", Recording: "c", Ended: now, RecordingState: store.EvidenceMetadataOnly}, false, false, "ended"},
		{"aaaaa3", &store.SessionRecord{Kind: "exec", Recording: "d", Ended: now, RecordingState: store.EvidenceUnavailable}, false, false, "ended"},
		{"aaaaa4", &store.SessionRecord{Kind: "shell", Recording: "e", RecordingState: store.EvidenceCapturing}, true, false, "live"},
		{"aaaaa5", nil, false, false, "gone"},
	} {
		if c.r != nil {
			c.r.ID, c.r.Machine, c.r.MachineRegistration, c.r.Started = id(c.id), "web", m.Registration(), now
			if err := st.PutSession(*c.r); err != nil {
				t.Fatal(err)
			}
			if c.live {
				g.live.by[c.r.ID] = &liveSession{rec: *c.r}
			}
		}
		wants[id(c.id)] = want{c.state, c.plays}
		if err := st.RecordCommand(store.CommandRecord{Time: now, Session: id(c.id), Actor: "alice", Via: "console", Kind: "exec", Machine: "web", Command: "uptime"}); err != nil {
			t.Fatal(err)
		}
		if err := st.RecordTransfer(store.TransferRecord{Time: now, Session: id(c.id), Actor: "alice", Via: "console", Machine: "web", Operation: "upload", Path: "/tmp/x", Result: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	alice := store.Principal{User: "alice", Scopes: []string{"sessions:read"}, MachineAccess: store.NamedAccess("web")}
	got, total, err := g.CommandRecords(alice, store.RecordFilter{})
	if err != nil || total != len(wants) {
		t.Fatalf("%d records, want %d: %v", total, len(wants), err)
	}
	moved, _, err := g.TransferRecords(alice, store.RecordFilter{})
	if err != nil || len(moved) != len(wants) {
		t.Fatalf("%d transfers, want %d: %v", len(moved), len(wants), err)
	}
	for _, x := range moved {
		if x.SessionState != wants[x.Session].state {
			t.Errorf("the transfer of %s: %q, want %q", x.Session, x.SessionState, wants[x.Session].state)
		}
	}
	var gone uint64
	for _, c := range got {
		if w := wants[c.Session]; c.SessionState != w.state || c.RecordingAvailable == nil || *c.RecordingAvailable != w.plays {
			t.Errorf("%s: %s, plays %v, want %+v", c.Session, c.SessionState, c.RecordingAvailable, w)
		}
		if c.SessionState == store.SessionGone {
			gone = c.Seq
		}
	}

	out, err := g.CommandOutputFor(t.Context(), alice, gone, "", 0, 0)
	if err != nil || out.SessionState != store.SessionGone || out.Source != SourceNone || out.Output != "" || out.Note != noSession || out.Command != "uptime" {
		t.Errorf("the output of a session that is gone: %+v %v", out, err)
	}
	for name, p := range map[string]store.Principal{
		"another machine's reader": {User: "bob", Scopes: []string{"sessions:read"}, MachineAccess: store.NamedAccess("db")},
		"no machine":               {User: "vera", Scopes: []string{"sessions:read"}, MachineAccess: store.NamedAccess()},
		"no scope":                 {Token: "status", Scopes: []string{"status:read"}, MachineAccess: store.NamedAccess("web")},
	} {
		if out, err := g.CommandOutputFor(t.Context(), p, gone, "", 0, 0); !errors.Is(err, ErrNoCommand) {
			t.Errorf("%s: %+v %v", name, out, err)
		}
	}
}

// A command's record keeps its new lines and spaces, and the time it started.
func TestCommandRecordAsGiven(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	const command = "for i in 1 2; do\n    echo  \"$i   x\"\ndone; sleep 0.3"
	res, err := e.g.Run(t.Context(), Actor{Name: "claude-code", Via: "api", Key: "token:claude-code", Address: "192.0.2.1"}, "box", RunInput{Command: command})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.st.Session(res.Session)
	if r.Address != "192.0.2.1" {
		t.Errorf("the session came from %q", r.Address)
	}
	if out, _, _ := e.run(t, "box", "true"); out != "" || !slices.ContainsFunc(waitSessions(t, e.st, 2), func(r store.SessionRecord) bool { return r.Command == "true" && r.Address == "127.0.0.1" }) {
		t.Error("an SSH client's session does not say where it came from")
	}
	recs, _, err := e.st.CommandRecords(store.RecordFilter{Session: res.Session})
	if err != nil || len(recs) != 1 {
		t.Fatalf("its records: %+v %v", recs, err)
	}
	if recs[0].Command != command || !recs[0].Time.Equal(r.Started) || recs[0].Ms < 300 {
		t.Errorf("the record: %+v, started %v", recs[0], r.Started)
	}
	cmds, err := e.g.SessionCommands(t.Context(), store.Principal{User: "alice", Scopes: []string{"sessions:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}, res.Session)
	if err != nil || len(cmds) != 1 || cmds[0].Record != recs[0].Seq {
		t.Errorf("the session's commands: %+v %v", cmds, err)
	}
}

// A command that runs is in the list of those running, with its kind, to whoever may see its machine and
// only with filters that select it; once it ends it is a record, and never both.
func TestRunningCommandsListed(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	every := store.Principal{User: "alice", Scopes: []string{"sessions:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = e.g.Run(ctx, who, "box", RunInput{Command: "sleep 30"})
	}()
	waitFor(t, "the running command", func() bool {
		l, err := e.g.Commands(every, store.RecordFilter{})
		return err == nil && len(l.Running) == 1 && l.Total == 0
	})
	l, _ := e.g.Commands(every, store.RecordFilter{})
	if c := l.Running[0]; c.Command != "sleep 30" || c.Kind != "exec" || !c.Running || c.Seq != 0 || c.SessionState != store.SessionLive || c.Machine != "box" || c.Exit != nil {
		t.Errorf("as it runs: %+v", c)
	}
	for name, n := range map[string]int{
		"one of its machine": len(e.g.RunningCommands(store.Principal{User: "bob", Scopes: []string{"sessions:read"}, MachineAccess: store.NamedAccess("box")}, store.RecordFilter{Exclude: CommandsApart})),
		"by its text":        len(e.g.RunningCommands(every, store.RecordFilter{Search: "sleep", Kind: "exec"})),
	} {
		if n != 1 {
			t.Errorf("%s: %d running", name, n)
		}
	}
	for name, n := range map[string]int{
		"someone without the machine": len(e.g.RunningCommands(store.Principal{User: "bob", Scopes: []string{"sessions:read"}, MachineAccess: store.NamedAccess()}, store.RecordFilter{})),
		"without the scope":           len(e.g.RunningCommands(store.Principal{Token: "s", Scopes: []string{"status:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}, store.RecordFilter{})),
		"those that failed":           len(e.g.RunningCommands(every, store.RecordFilter{Failed: true})),
		"another kind":                len(e.g.RunningCommands(every, store.RecordFilter{Exclude: []string{"exec"}})),
	} {
		if n != 0 {
			t.Errorf("%s: %d running", name, n)
		}
	}
	if l, err := e.g.Commands(every, store.RecordFilter{Offset: 1}); err != nil || l.Running != nil {
		t.Errorf("the second page: %+v %v", l, err)
	}
	cancel()
	<-done
	waitFor(t, "its record", func() bool {
		l, err := e.g.Commands(every, store.RecordFilter{})
		return err == nil && len(l.Running) == 0 && l.Total == 1
	})
}

// Each command of a transcript is given its own record: by where it starts first, so that the same
// command twice is never swapped, then by its text.
func TestNameRecords(t *testing.T) {
	t.Parallel()
	cs := []Command{{Command: "ls", Offset: 1}, {Command: "ls", Offset: 5}, {Command: "for i in 1; do\n  ls\ndone", Offset: 9}, {Command: "pwd"}, {Command: "who"}}
	recs := []store.CommandRecord{{Seq: 7, Command: "ls", Offset: 5.0004}, {Seq: 8, Command: "for i in 1; do ls done", Offset: 9}, {Seq: 9, Command: "ls", Offset: 1}, {Seq: 10, Command: "pwd", Offset: 12}}
	nameRecords(cs, recs)
	var got []uint64
	for _, c := range cs {
		got = append(got, c.Record)
	}
	if want := []uint64{9, 7, 8, 10, 0}; !slices.Equal(got, want) {
		t.Errorf("records %v, want %v", got, want)
	}
}

// TestKeepDeletesCommandRecords: a shorter ssh.keep deletes the command records older than it with the
// sessions and their recordings, and leaves the later ones. Nothing of what they said is left in the
// database's file, nor in its log.
func TestKeepDeletesCommandRecords(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	onDisk := func(text string) (n int) {
		for _, side := range []string{"", "-wal"} {
			b, err := os.ReadFile(path + side)
			if err != nil {
				t.Fatal(err)
			}
			n += bytes.Count(b, []byte(text))
		}
		return n
	}
	dir := t.TempDir()
	g, err := New(Deps{Store: st, Dir: dir, Keep: 180 * 24 * time.Hour, Files: DirFiles{Dir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, days := range []int{60, 40, 2} {
		at := now.Add(-time.Duration(days) * 24 * time.Hour)
		id := at.Format("20060102-150405") + "-abcdef-1"
		if err := st.PutSession(store.SessionRecord{ID: id, Machine: "web", Kind: "shell", Started: at, Ended: at, Recording: id, Command: "hunter2 " + strconv.Itoa(days)}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id+".cast"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := st.RecordCommand(store.CommandRecord{Time: at, Session: id, Actor: "alice", Kind: "shell", Machine: "web", Command: "hunter2 " + strconv.Itoa(days)}); err != nil {
			t.Fatal(err)
		}
	}
	left := func() (out []string) {
		cs, _, err := st.CommandRecords(store.RecordFilter{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cs {
			out = append(out, c.Command)
		}
		files, _ := filepath.Glob(filepath.Join(dir, "*.cast"))
		for _, f := range files {
			at, _ := time.Parse("20060102-150405", strings.TrimSuffix(filepath.Base(f), "-abcdef-1.cast"))
			out = append(out, strconv.Itoa(int(now.Sub(at).Hours()/24))+".cast")
		}
		return out
	}
	g.prune()
	if got := left(); len(got) != 6 || onDisk("hunter2 60") == 0 {
		t.Fatalf("within 180 days: %v", got)
	}
	g.UpdateSettings("", nil, 30*24*time.Hour, i18n.EN, nil)
	g.prune()
	if got := left(); !slices.Equal(got, []string{"hunter2 2", "2.cast"}) {
		t.Fatalf("within 30 days: %v", got)
	}
	if a, b, c := onDisk("hunter2 60"), onDisk("hunter2 40"), onDisk("hunter2 2"); a != 0 || b != 0 || c == 0 {
		t.Errorf("the database's files hold the deleted commands %d and %d times, the one kept %d times", a, b, c)
	}
}
