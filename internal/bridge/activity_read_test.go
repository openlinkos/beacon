package bridge

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// activityReader reads what was recorded since it last looked, as an activity callback does.
type activityReader struct {
	t     *testing.T
	e     *env
	kinds []string
	limit int // 100 when 0
	after string
}

// poll reads what was recorded since it last looked, however many answers that takes, and says it in words.
func (r *activityReader) poll() []string {
	r.t.Helper()
	limit := cmp.Or(r.limit, 100)
	var got []string
	for range 1000 {
		p, err := r.e.b.readActivity(context.Background(), nil, r.after, r.kinds, limit)
		if err != nil {
			r.t.Fatal(err)
		}
		if len(p.Events) > limit {
			r.t.Fatalf("%d events, asked for %d", len(p.Events), limit)
		}
		for _, e := range p.Events {
			got = append(got, e.Kind+" "+cmp.Or(e.Text, e.Type))
		}
		if r.after = p.Resume; !p.More {
			return got
		}
	}
	r.t.Fatal("there is always more")
	return nil
}

func (e *env) ran(t *testing.T, began time.Time, took time.Duration, command string) {
	t.Helper()
	if err := e.st.RecordCommand(store.CommandRecord{Time: began, Actor: "alice / codex", Via: "ssh", Session: "s1", Machine: "pve-us1", Command: command, Ms: took.Milliseconds()}); err != nil {
		t.Fatal(err)
	}
}

// TestActivityMissesNothing: a reader that comes back gets what was recorded since, however long ago it began,
// such as a command that ran for eleven minutes; and nothing twice.
func TestActivityMissesNothing(t *testing.T) {
	e := newEnv(t)
	r := &activityReader{t: t, e: e, after: e.now.Add(-time.Minute).Format(time.RFC3339)}
	e.ran(t, e.now.Add(-2*time.Hour), time.Second, "long before")
	e.ran(t, e.now.Add(-30*time.Second), time.Second, "uptime")
	if got := r.poll(); !slices.Equal(got, []string{"command uptime"}) {
		t.Fatalf("first: %q", got)
	}
	if got := r.poll(); len(got) != 0 {
		t.Fatalf("nothing new: %q", got)
	}
	e.now = e.now.Add(time.Minute)
	e.ran(t, e.now.Add(-11*time.Minute), 11*time.Minute, "pg_restore")
	if got := r.poll(); !slices.Equal(got, []string{"command pg_restore"}) {
		t.Fatalf("what ended since: %q", got)
	}
}

// TestActivityPages: read in pages of any size, each event comes once and none is left out, whichever records
// they are of and whatever kinds are asked for; a reader that asks for others goes on from the same place.
func TestActivityPages(t *testing.T) {
	e := newEnv(t)
	first := &activityReader{t: t, e: e, after: e.now.Format(time.RFC3339)}
	first.poll()
	begin := first.after
	var want []string
	for i := range 23 {
		e.now = e.now.Add(time.Second)
		text := fmt.Sprintf("n%02d", i)
		switch i % 4 {
		case 0:
			e.ran(t, e.now.Add(-time.Duration(23-i)*time.Minute), time.Duration(23-i)*time.Minute, text)
			want = append(want, "command "+text)
		case 1:
			if err := e.st.RecordTransfer(store.TransferRecord{Time: e.now, Actor: "bob", Via: "ssh", Session: "s1", Machine: "pve-us1", Operation: "upload", Path: text, Result: "ok"}); err != nil {
				t.Fatal(err)
			}
			want = append(want, "file "+text)
		case 2:
			if err := e.st.PutSession(store.SessionRecord{ID: e.now.Format("20060102-150405") + "-aaaaaa-" + fmt.Sprint(i), Agent: "bob", Via: "ssh", Machine: "pve-us1", Kind: "shell", Command: text, Started: e.now}); err != nil {
				t.Fatal(err)
			}
			want = append(want, "session "+text)
		case 3:
			if err := e.st.Audit(store.AuditEntry{Time: e.now, Actor: "bob", Via: "console", Action: "agent_disable", Target: text}); err != nil {
				t.Fatal(err)
			}
			want = append(want, "config agent_disable")
		}
	}
	e.now = e.now.Add(time.Minute)
	slices.Sort(want)
	for _, limit := range []int{1, 2, 3, 7, 23, 100} {
		r := &activityReader{t: t, e: e, after: begin, limit: limit}
		got := r.poll()
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("in pages of %d:\n%q\nwant\n%q", limit, got, want)
		}
		if again := r.poll(); len(again) != 0 {
			t.Errorf("in pages of %d, read again: %q", limit, again)
		}
	}
	r := &activityReader{t: t, e: e, after: begin, limit: 2, kinds: []string{KindFile}}
	if got := r.poll(); len(got) != 6 || slices.ContainsFunc(got, func(s string) bool { return !strings.HasPrefix(s, "file ") }) {
		t.Errorf("files alone: %q", got)
	}
	e.ran(t, e.now, 0, "later")
	r.kinds = []string{KindCommand}
	if got := r.poll(); !slices.Equal(got, []string{"command later"}) {
		t.Errorf("asked for others from there: %q", got)
	}
}

// TestActivityTellsACommandOnce: a session of one command, or of one file, is told by that record once it is
// written, and never beside it; one without a record is told itself.
func TestActivityTellsACommandOnce(t *testing.T) {
	e := newEnv(t)
	reader := &activityReader{t: t, e: e, after: e.now.Format(time.RFC3339)}
	reader.poll()
	r := store.SessionRecord{ID: e.now.Format("20060102-150405") + "-aaaaaa-1", Agent: "alice / codex", Via: "mcp", Machine: "pve-us1", Kind: "exec", Command: "uptime", Started: e.now}
	put := func(r store.SessionRecord) {
		t.Helper()
		if err := e.st.PutSession(r); err != nil {
			t.Fatal(err)
		}
	}
	put(r)
	e.now = e.now.Add(time.Minute)
	if got := reader.poll(); len(got) != 0 {
		t.Errorf("while it runs: %q", got)
	}
	r.Ended = e.now
	put(r)
	if err := e.st.RecordCommand(store.CommandRecord{Time: r.Started, Session: r.ID, Actor: r.Agent, Via: "mcp", Kind: "exec", Machine: r.Machine, Command: r.Command, Ms: 60000}); err != nil {
		t.Fatal(err)
	}
	read := r
	read.ID, read.Kind, read.Command = r.ID[:len(r.ID)-1]+"2", "file", "read /etc/hosts"
	put(read)
	if err := e.st.RecordTransfer(store.TransferRecord{Time: e.now, Session: read.ID, Actor: r.Agent, Via: "mcp", Machine: r.Machine, Operation: "download", Path: "/etc/hosts", Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	search := read
	search.ID, search.Command = r.ID[:len(r.ID)-1]+"3", "search /etc"
	put(search)
	e.now = e.now.Add(time.Minute)
	want := []string{"command uptime", "file /etc/hosts", "session search /etc"}
	got := reader.poll()
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("followed: %q, want %q", got, want)
	}
}

// TestActivityEvents: what a receiver is sent of each record, field by field, which its program may rely on.
func TestActivityEvents(t *testing.T) {
	e := newEnv(t)
	exit := 1
	at := e.now
	if err := errors.Join(
		e.st.RecordCommand(store.CommandRecord{Time: at, Session: "s1", Actor: "alice / codex", Via: "ssh", Kind: "shell", Machine: "pve-us1", Command: "make", Exit: &exit, Offset: 1.5, Run: "A1/d1", Reason: "build it"}),
		e.st.RecordCommand(store.CommandRecord{Time: at, Session: "s1", Actor: "bob", Via: "ssh", Kind: store.KindSQL, Machine: "db-1", Database: "shop", DatabaseUser: "app", Command: "SELECT 1"}),
		e.st.RecordTransfer(store.TransferRecord{Time: at, Actor: "bob", Via: "ssh", Session: "s1", Machine: "pve-us1", Operation: "upload", Path: "/etc/hosts", Result: "ok"}),
		e.st.Audit(store.AuditEntry{Time: at, Actor: "bob", Via: "console", Action: "agent_disable", Target: "x", Detail: "it slept"}),
		e.st.Audit(store.AuditEntry{Time: at, Actor: "bob", Via: "api", Action: "vault.item.reveal", Target: "i1", Detail: "password"}),
		e.st.RecordSignIn(store.SignIn{Username: "bob", Kind: "person", Method: "password", Result: "ok", Address: "192.0.2.7", Time: at}),
		e.st.PutSession(store.SessionRecord{ID: "20261030-020000-aaaaaa-1", Agent: "bob", Via: "ssh", Machine: "pve-us1", Kind: "shell", Started: at}),
	); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	page, err := e.b.readActivity(context.Background(), nil, at.Format(time.RFC3339), nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range page.Events {
		raw, _ := json.Marshal(ev)
		got = append(got, string(raw))
	}
	want := []string{
		`{"at":"2026-10-30T02:00:00Z","kind":"session","by":"bob","via":"ssh","type":"shell","machine":"pve-us1","id":"20261030-020000-aaaaaa-1","summary":"bob opened a session (shell) on pve-us1","session":"20261030-020000-aaaaaa-1"}`,
		`{"at":"2026-10-30T02:00:00Z","kind":"command","by":"alice / codex","via":"ssh","text":"make","type":"shell","machine":"pve-us1","id":"s1","exit":1,"run":"A1/d1","reason":"build it","summary":"alice / codex ran make on pve-us1 (exit 1) (why: build it)","session":"s1","command":1,"offset":1.5}`,
		`{"at":"2026-10-30T02:00:00Z","kind":"sql","by":"bob","via":"ssh","text":"SELECT 1","type":"sql","machine":"db-1","id":"s1","target":"app@shop","summary":"bob sent SQL on db-1: SELECT 1","session":"s1","command":2}`,
		`{"at":"2026-10-30T02:00:00Z","kind":"file","by":"bob","via":"ssh","text":"/etc/hosts","type":"upload","machine":"pve-us1","id":"s1","result":"ok","summary":"bob upload /etc/hosts on pve-us1","session":"s1","transfer":1}`,
		`{"at":"2026-10-30T02:00:00Z","kind":"config","by":"bob","via":"console","text":"it slept","type":"agent_disable","target":"x","summary":"bob: agent_disable x: it slept","audit":1}`,
		`{"at":"2026-10-30T02:00:00Z","kind":"secret","by":"bob","via":"api","text":"password","type":"vault.item.reveal","target":"i1","summary":"bob: vault.item.reveal i1: password","audit":2}`,
		`{"at":"2026-10-30T02:00:00Z","kind":"sign_in","by":"bob","via":"password","type":"person","result":"ok","target":"192.0.2.7","summary":"bob signed in to person: ok"}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("sent\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestActivityRefuses what it cannot follow: a time too long ago, a place it never gave, and one beyond what
// is recorded (a database put back from a backup).
func TestActivityRefuses(t *testing.T) {
	e := newEnv(t)
	e.ran(t, e.now, 0, "uptime")
	r := &activityReader{t: t, e: e, after: e.now.Format(time.RFC3339)}
	r.poll()
	for what, after := range map[string]string{
		"eight days ago":  e.now.Add(-8 * 24 * time.Hour).Format(time.RFC3339),
		"nothing":         "",
		"no place":        "yesterday",
		"a place made up": base64.RawURLEncoding.EncodeToString([]byte(`{"c":1}`)),
		"beyond the end":  base64.RawURLEncoding.EncodeToString([]byte(`{"c":900,"t":1}`)),
	} {
		if p, err := e.b.readActivity(context.Background(), nil, after, nil, 100); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: %v %v", what, p.Events, err)
		}
	}
	if _, err := newEnv(t).b.readActivity(context.Background(), nil, r.after, nil, 100); !errors.Is(err, ErrBadInput) {
		t.Errorf("a place of a longer record: %v", err)
	}
}

// TestStoredActivityPlaces: the place each agent's callback was sent everything up to is stored
// (store.AgentCallback.After), so one that an earlier version wrote is read as it meant it, and written the
// same. These two are from v0.3.0-rc.75, of the records made here: when the callback was set, and after a call.
func TestStoredActivityPlaces(t *testing.T) {
	const (
		whenSet = "eyJjIjowLCJmIjowLCJhIjowLCJpIjowLCJzIjowLCJ0IjoxNzkzMzI1NjAwMDAwMDAwMDAwLCJyIjotMX0"
		called  = "eyJjIjoyLCJmIjoxLCJhIjoxLCJpIjoxLCJzIjoxLCJ0IjoxNzkzMzI1NjU3MDAwMDAwMDAwLCJyIjoyMTQ3NDgzNjQ3fQ"
	)
	e := newEnv(t)
	began := e.now
	e.ran(t, e.now, 0, "one")
	e.ran(t, e.now, 0, "two")
	record := func(text string) {
		t.Helper()
		if err := errors.Join(
			e.st.RecordTransfer(store.TransferRecord{Time: e.now, Actor: "bob", Via: "ssh", Session: "s1", Machine: "pve-us1", Operation: "upload", Path: text, Result: "ok"}),
			e.st.Audit(store.AuditEntry{Time: e.now, Actor: "bob", Via: "console", Action: "agent_disable", Target: "x", Detail: text}),
			e.st.RecordSignIn(store.SignIn{Username: "bob", Kind: "person", Method: "password", Result: "ok", Detail: text, Time: e.now}),
			e.st.PutSession(store.SessionRecord{ID: e.now.Format("20060102-150405") + "-aaaaaa-1", Agent: "bob", Via: "ssh", Machine: "pve-us1", Kind: "shell", Command: text, Started: e.now}),
		); err != nil {
			t.Fatal(err)
		}
	}
	record("old")
	e.now = e.now.Add(time.Minute)
	e.ran(t, e.now, 0, "three")
	record("new")
	e.now = e.now.Add(time.Minute)

	of := func(text string) []string {
		return []string{"config " + text, "file " + text, "session " + text, "sign_in " + text}
	}
	for what, c := range map[string]struct {
		after string
		from  store.Place
		at    cursor
		want  []string
	}{
		"when the callback was set": {whenSet, store.Place{}, cursor{set: true, at: began, rank: -1},
			slices.Concat([]string{"command one", "command three", "command two"}, of("new"), of("old"))},
		"after a call": {called, store.Place{Commands: 2, Transfers: 1, Audit: 1, SignIns: 1, Sessions: 1},
			cursor{set: true, at: began.Add(57 * time.Second), rank: 1<<31 - 1}, slices.Concat([]string{"command three"}, of("new"))},
	} {
		f, err := e.b.following(c.after)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if f.from != c.from || f.at != c.at {
			t.Errorf("%s: read as %+v at %+v", what, f.from, f.at)
		}
		if again := f.resume(f.from, f.at); again != c.after {
			t.Errorf("%s: written as %s", what, again)
		}
		got := (&activityReader{t: t, e: e, after: c.after}).poll()
		slices.Sort(got)
		slices.Sort(c.want)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s, it goes on with\n%q, want\n%q", what, got, c.want)
		}
	}

	// A place names the source it stands at by its number.
	for n, rank := range []int{rankStarted, rankNotified, rankAck, rankNote, rankSilence, rankAgent, rankProbe, rankChange, rankSession, rankHeartbeat,
		rankResolved, rankNotifiedLater, rankMonitor, rankCommand, rankFile, rankAudit, rankSignIn} {
		if rank != n {
			t.Errorf("source %d has the number %d now", n, rank)
		}
	}
}
