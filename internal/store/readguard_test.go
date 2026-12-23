package store

import (
	"context"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
)

// Most reads of the store answer with a value alone, so a read the database refuses looks like an empty
// answer, to a test too. kv logs each of them, and here the line fails the test that caused it.
type readGuard struct {
	slog.Handler
	failed   atomic.Int64
	last     atomic.Value // string: who read, and why it failed
	expected atomic.Bool  // the running test makes one fail
}

var reads *readGuard

func guardReads() {
	reads = &readGuard{Handler: slog.NewTextHandler(os.Stderr, nil)}
	slog.SetDefault(slog.New(reads))
}

func (g *readGuard) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == "database read failed" {
		text := ""
		r.Attrs(func(a slog.Attr) bool { text += " " + a.String(); return true })
		g.last.Store(text)
		g.failed.Add(1)
		return nil
	}
	return g.Handler.Handle(ctx, r)
}

// noFailedReads fails the test when a read of the store failed in it that it did not expect.
func noFailedReads(t *testing.T) {
	t.Helper()
	before := reads.failed.Load()
	t.Cleanup(func() {
		if !reads.expected.Swap(false) && reads.failed.Load() != before {
			t.Errorf("a read of the database failed:%s", reads.last.Load())
		}
	})
}
