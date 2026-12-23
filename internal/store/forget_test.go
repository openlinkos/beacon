package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestForgetAfterAKill: what a retention run deleted before the process was killed leaves the write-ahead
// log with the first run after the start, though that run deletes nothing itself.
func TestForgetAfterAKill(t *testing.T) {
	const word = "quokka-in-the-log"
	dir := t.TempDir()
	path := filepath.Join(dir, "s.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	long := bytes.Repeat([]byte("x"), 3000)
	at := time.Now().Add(-48 * time.Hour)
	s.SetClock(func() time.Time { return at })
	for range 20 {
		if err := s.Audit(AuditEntry{Time: at, Actor: "alice", Via: "api", Action: "ack", Target: "g", Detail: word + string(long)}); err != nil {
			t.Fatal(err)
		}
	}
	s.SetClock(nil)
	if n, err := s.PruneAudit(24 * time.Hour); err != nil || n == 0 {
		t.Fatalf("pruned %d: %v", n, err)
	}

	// killed here: a new process opens the files as they are
	after := filepath.Join(t.TempDir(), "s.db")
	for _, end := range []string{"", "-wal"} {
		b, err := os.ReadFile(path + end)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(after+end, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	holds := func() bool {
		b, err := os.ReadFile(after + "-wal")
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return bytes.Contains(b, []byte(word))
	}
	if !holds() {
		t.Fatal("the log does not hold what was deleted: nothing to test")
	}
	next, err := Open(after)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = next.Close() }()
	if done, err := next.Forget(context.Background()); err != nil || !done {
		t.Fatalf("the first run after the start: %v %v", done, err)
	}
	if holds() {
		t.Error("the log still holds what was deleted")
	}
}
