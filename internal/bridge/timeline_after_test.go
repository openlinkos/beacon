package bridge

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// follower polls the timeline by after, as a supervisor does.
type follower struct {
	t     *testing.T
	e     *env
	q     TimelineQuery
	after string
	seen  []string
}

// poll reads what was recorded since it last looked, however many answers that takes, and says it in words.
func (f *follower) poll() []string {
	f.t.Helper()
	var got []string
	for range 1000 {
		q := f.q
		q.After = f.after
		p, err := f.e.b.TimelineTrusted(context.Background(), q)
		if err != nil {
			f.t.Fatal(err)
		}
		if q.Limit > 0 && len(p.Events) > q.Limit {
			f.t.Fatalf("%d events, asked for %d", len(p.Events), q.Limit)
		}
		for _, e := range p.Events {
			got = append(got, e.Kind+" "+cmp.Or(e.Text, e.Type))
		}
		f.after = p.Resume
		if !p.More {
			f.seen = append(f.seen, got...)
			return got
		}
	}
	f.t.Fatal("there is always more")
	return nil
}

func (e *env) ran(t *testing.T, began time.Time, took time.Duration, command string) {
	t.Helper()
	if err := e.st.RecordCommand(store.CommandRecord{Time: began, Actor: "alice / codex", Via: "ssh", Session: "s1", Machine: "pve-us1", Command: command, Ms: took.Milliseconds()}); err != nil {
		t.Fatal(err)
	}
}

// TestAfterMissesNothing: whoever comes back with resume gets what was recorded since, however long ago it
// began: a command that ran for eleven minutes, a deployment told of an hour late. The same reader with a
// window that begins where the last one ended misses both.
func TestAfterMissesNothing(t *testing.T) {
	e := newEnv(t)
	f := &follower{t: t, e: e, after: e.now.Add(-time.Minute).Format(time.RFC3339)}
	e.ran(t, e.now.Add(-2*time.Hour), time.Second, "long before")
	e.ran(t, e.now.Add(-30*time.Second), time.Second, "uptime")
	if got := f.poll(); !slices.Equal(got, []string{"command uptime"}) {
		t.Fatalf("first: %q", got)
	}
	if got := f.poll(); len(got) != 0 {
		t.Fatalf("nothing new: %q", got)
	}
	last := e.now
	e.now = e.now.Add(time.Minute)
	e.ran(t, e.now.Add(-11*time.Minute), 11*time.Minute, "pg_restore")
	if _, err := e.b.RecordChange(context.Background(), store.Change{Source: "ci", Kind: "deploy", Machine: "pve-us1", Summary: "relay 1.4.2", Time: e.now.Add(-time.Hour)}, ""); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(10 * time.Second)
	got := f.poll()
	if len(got) < 2 || !slices.Contains(got, "command pg_restore") || !slices.Contains(got, "change relay 1.4.2") {
		t.Fatalf("what ended, and what was told of, since: %q", got)
	}
	page, err := e.b.TimelineTrusted(context.Background(), TimelineQuery{From: last, To: e.now})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range page.Events {
		if x.Text == "pg_restore" {
			t.Error("a window has the long command now: this test proves nothing")
		}
	}
}

// TestAfterPages: read in pages of any size, each event comes once and none is left out, whichever records
// they are of and however they are narrowed; a reader that narrows it otherwise goes on from the same place.
func TestAfterPages(t *testing.T) {
	e := newEnv(t)
	first := &follower{t: t, e: e, after: e.now.Format(time.RFC3339)}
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
		f := &follower{t: t, e: e, after: begin, q: TimelineQuery{Limit: limit}}
		got := f.poll()
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("in pages of %d:\n%q\nwant\n%q", limit, got, want)
		}
		if again := f.poll(); len(again) != 0 {
			t.Errorf("in pages of %d, read again: %q", limit, again)
		}
	}
	f := &follower{t: t, e: e, after: begin, q: TimelineQuery{Limit: 2, Kinds: []string{KindFile}}}
	if got := f.poll(); len(got) != 6 || slices.ContainsFunc(got, func(s string) bool { return !strings.HasPrefix(s, "file ") }) {
		t.Errorf("files alone: %q", got)
	}
	e.ran(t, e.now, 0, "later")
	f.q = TimelineQuery{Actor: "alice"}
	if got := f.poll(); !slices.Equal(got, []string{"command later"}) {
		t.Errorf("narrowed otherwise from there: %q", got)
	}
}

// TestAfterTellsACommandOnce: a session of one command, or of one file, is told by that record once it is
// written, and never beside it; one without a record is told itself.
func TestAfterTellsACommandOnce(t *testing.T) {
	e := newEnv(t)
	f := &follower{t: t, e: e, after: e.now.Format(time.RFC3339)}
	f.poll()
	r := store.SessionRecord{ID: e.now.Format("20060102-150405") + "-aaaaaa-1", Agent: "alice / codex", Via: "mcp", Machine: "pve-us1", Kind: "exec", Command: "uptime", Started: e.now}
	put := func(r store.SessionRecord) {
		t.Helper()
		if err := e.st.PutSession(r); err != nil {
			t.Fatal(err)
		}
	}
	put(r)
	e.now = e.now.Add(time.Minute)
	if got := f.poll(); len(got) != 0 {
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
	got := f.poll()
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("followed: %q, want %q", got, want)
	}
	page, err := e.b.TimelineTrusted(context.Background(), TimelineQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(kindsOf(page.Events), " "); got != "session command file" {
		t.Errorf("the window: %s", got)
	}
}

// TestSessionsPageBeyondCommands: narrowed to sessions, a page is full however many sessions of one command
// stand between them.
func TestSessionsPageBeyondCommands(t *testing.T) {
	e := newEnv(t)
	for i := range 60 {
		at := e.now.Add(time.Duration(i-60) * time.Second)
		r := store.SessionRecord{ID: at.Format("20060102-150405") + "-aaaaaa-1", Agent: "alice / codex", Via: "mcp", Machine: "pve-us1", Kind: "exec", Command: "uptime", Started: at, Ended: at}
		if i%20 == 19 {
			r.Kind, r.Command = "shell", fmt.Sprint("shell ", i)
		} else if err := e.st.RecordCommand(store.CommandRecord{Time: at, Session: r.ID, Actor: r.Agent, Via: "mcp", Kind: "exec", Machine: r.Machine, Command: r.Command}); err != nil {
			t.Fatal(err)
		}
		if err := e.st.PutSession(r); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	q := TimelineQuery{Kinds: []string{KindSession}, Limit: 2}
	for range 5 {
		page, err := e.b.TimelineTrusted(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range page.Events {
			got = append(got, ev.Text)
		}
		if q.Cursor = page.Next; q.Cursor == "" {
			break
		}
	}
	if want := []string{"shell 19", "shell 39", "shell 59"}; !slices.Equal(got, want) {
		t.Errorf("sessions: %q, want %q", got, want)
	}
}

// TestAfterRefuses what it cannot follow: a time too long ago, a place it never gave or beyond what is
// recorded (a database put back from a backup), and one beside a window.
func TestAfterRefuses(t *testing.T) {
	e := newEnv(t)
	e.ran(t, e.now, 0, "uptime")
	f := &follower{t: t, e: e, after: e.now.Format(time.RFC3339)}
	f.poll()
	other := newEnv(t)
	now := e.now.Format(time.RFC3339)
	for what, q := range map[string]TimelineQuery{
		"eight days ago":  {After: e.now.Add(-8 * 24 * time.Hour).Format(time.RFC3339)},
		"no place":        {After: "yesterday"},
		"a place made up": {After: base64.RawURLEncoding.EncodeToString([]byte(`{"c":1}`))},
		"beyond the end":  {After: base64.RawURLEncoding.EncodeToString([]byte(`{"c":900,"t":1}`))},
		"beside a window": {After: now, From: e.now},
		"beside a cursor": {After: now, Cursor: "x"},
		"beside an alert": {After: now, Alert: "g1"},
	} {
		if p, err := e.b.TimelineTrusted(context.Background(), q); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: %v %v", what, p.Events, err)
		}
	}
	if _, err := other.b.TimelineTrusted(context.Background(), TimelineQuery{After: f.after}); !errors.Is(err, ErrBadInput) {
		t.Errorf("a place of a longer record: %v", err)
	}
}

// TestAfterWaitsForWhatIsBeingWritten: what has no sequence of its own is told of once it is a few seconds
// old, so that nothing lands behind the reader; it is told of once.
func TestAfterWaitsForWhatIsBeingWritten(t *testing.T) {
	e := newEnv(t)
	f := &follower{t: t, e: e, after: e.now.Add(-time.Minute).Format(time.RFC3339), q: TimelineQuery{Kinds: []string{KindChange}}}
	change := func(text string) {
		t.Helper()
		if _, err := e.b.RecordChange(context.Background(), store.Change{Source: "ci", Kind: "deploy", Summary: text}, ""); err != nil {
			t.Fatal(err)
		}
	}
	change("one")
	if got := f.poll(); len(got) != 0 {
		t.Errorf("at once: %q", got)
	}
	e.now = e.now.Add(2 * time.Second)
	change("two")
	e.now = e.now.Add(2 * time.Second)
	if got := f.poll(); !slices.Equal(got, []string{"change one"}) {
		t.Errorf("a few seconds later: %q", got)
	}
	e.now = e.now.Add(2 * time.Second)
	if got := f.poll(); !slices.Equal(got, []string{"change two"}) {
		t.Errorf("and later: %q", got)
	}
}
