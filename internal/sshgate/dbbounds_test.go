package sshgate

import (
	"context"
	"database/sql"
	"encoding/binary"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/store"
)

// What a database's client or its server sends costs Beacon a bounded amount of memory and of stack,
// whatever it is, and never ends more than its own session.

// nestedExplain is a command document of levels explains, each within the one before.
func nestedExplain(levels int) []byte {
	l := 5 + 14*levels // a level is its length, its element's type and name, and its closing NUL
	out := make([]byte, 0, l)
	for range levels {
		out = binary.LittleEndian.AppendUint32(out, uint32(l))
		out = append(out, bson.TypeDocument)
		out = append(out, "explain\x00"...)
		l -= 14
	}
	out = append(out, 5, 0, 0, 0, 0)
	return append(out, make([]byte, levels)...)
}

// TestMongoExplainNested: an explain of an explain of an explain, as deep as a message holds, is read to
// the depth BSON is read to; the rest of it is said to be there, rather than read on the stack until the
// whole process ends.
func TestMongoExplainNested(t *testing.T) {
	t.Parallel()
	const cut = "[beacon: nested deeper than 100 levels]"
	for _, levels := range []int{3, bson.MaxDepth, 2000} { // 2000: the stack holds it still, so that a fault fails this test alone
		got := mongoRecord(nestedExplain(levels), nil)
		if n := strings.Count(got, "explain"); n > bson.MaxDepth+1 || strings.HasSuffix(got, cut) != (levels > bson.MaxDepth) {
			t.Fatalf("%d levels: %d of them in the record, which ends %q", levels, n, got[max(0, len(got)-60):])
		}
	}
	p := newPullProtocol("u", "d", readMongoRequests, readMongoReplies)
	defer p.close()
	p.client(mongoMsg(4, 0, nestedExplain(16<<20/14))) // the largest document MongoDB takes
	if len(p.r.pending) != 1 || p.r.done {
		t.Fatalf("the largest: %d statements wait, stopped %t %q", len(p.r.pending), p.r.done, p.r.why)
	}
}

// atRetry calls do when a write of statements has failed once and is tried again.
type atRetry struct {
	slog.Handler
	do func()
}

func (h atRetry) Handle(ctx context.Context, r slog.Record) error {
	if strings.Contains(r.Message, "trying once more") {
		h.do()
	}
	return h.Handler.Handle(ctx, r)
}

// A forward's statements that cannot be written are tried once more; when that fails too, the forward goes
// on, those after are recorded, and its record says that some are missing.
func TestForwardStatementsNotWritten(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name       string
		again      bool // the second write works
		statements []string
		unrecorded string
	}{
		{"once", true, []string{"SELECT 1", "SELECT 2", "SELECT 3"}, ""},
		{"twice", false, []string{"SELECT 1", "SELECT 3"}, store.UnrecordedWriteFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := setup(t)
			db, err := sql.Open("sqlite", e.dbPath+"?_pragma=busy_timeout(10000)")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			exec := func(q string) {
				if _, err := db.Exec(q); err != nil {
					t.Error(err)
				}
			}
			const drop = "DROP TRIGGER IF EXISTS reject_commands"
			tried := 0
			e.g.d.Log = slog.New(atRetry{slog.NewTextHandler(io.Discard, nil), func() {
				if tried++; c.again {
					exec(drop)
				}
			}})
			exec("CREATE TRIGGER reject_commands BEFORE INSERT ON ssh_commands WHEN NEW.detail = 'SELECT 2' BEGIN SELECT RAISE(ABORT, 'test write rejection'); END")

			s := &session{rec: store.SessionRecord{ID: "20261222-forward", Kind: "forward", Machine: "box", Started: time.Now()}}
			tap := e.g.newDBTap(s, store.DatabasePostgres)
			tap.feed(false, pgStartup("user", "app", "database", "shop"))
			for _, q := range []string{"SELECT 1", "SELECT 2", "SELECT 3"} {
				if !tap.feed(false, pgMsg('Q', cstr(q))) {
					t.Errorf("%s may not go on", q)
				}
			}
			d := tap.finish()
			var got []string
			for _, r := range e.statements(t, s.rec.ID) {
				got = append(got, r.Command)
			}
			if tried != 1 || !slices.Equal(got, c.statements) || d.Statements != len(c.statements) || d.Unrecorded != c.unrecorded {
				t.Errorf("tried again %d times, recorded %q, the forward's record %+v", tried, got, d)
			}
		})
	}
}
