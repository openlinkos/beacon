package bridge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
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
	e.ran(t, e.now, 0, "later")
	f.q = TimelineQuery{Actor: "bob"}
	if got := f.poll(); len(got) != 0 {
		t.Errorf("narrowed to somebody else from there: %q", got)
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

// TestAfterRefuses a place beside a window, a cursor or an alert. What it cannot follow otherwise:
// TestActivityRefuses.
func TestAfterRefuses(t *testing.T) {
	e := newEnv(t)
	now := e.now.Format(time.RFC3339)
	for what, q := range map[string]TimelineQuery{
		"beside a window": {After: now, From: e.now},
		"beside a cursor": {After: now, Cursor: "x"},
		"beside an alert": {After: now, Alert: "g1"},
	} {
		if p, err := e.b.TimelineTrusted(context.Background(), q); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: %v %v", what, p.Events, err)
		}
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
