package store

// The move from SQLite to PostgreSQL, tested against a live PostgreSQL when
// BEACON_TEST_POSTGRES_DSN names one (CI's service container): a store with groups, tokens,
// accounts and audit entries moves in one piece, the counts and the audit chain verify on the far
// side, and a second move over a full database copies nothing.

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// TestTheMoveReadsEverything: what the move copies and counts is what the database holds, not lists kept by
// hand, which the vault, the commands and others were missing from.
func TestTheMoveReadsEverything(t *testing.T) {
	db, err := kv.OpenSQLite(kv.SQLiteOptions{Path: filepath.Join(t.TempDir(), "s.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Update(func(tx kv.Tx) error {
		for _, name := range []string{"vault_personal", "accounts", "of a later release"} {
			if err := tx.Put([]byte(name), []byte("k"), []byte("v")); err != nil {
				return err
			}
		}
		return tx.SetSequence([]byte("numbered"), 3)
	}); err != nil {
		t.Fatal(err)
	}
	for _, log := range []string{"audit_events", "of_a_later_release"} {
		if _, err := events.Open(db.Handle(), db.WriteHandle(), log, events.Options{}); err != nil {
			t.Fatal(err)
		}
	}
	r, err := newSQLReader(db)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, name := range r.Buckets() {
		got = append(got, string(name))
	}
	if want := []string{"accounts", "numbered", "of a later release", "vault_personal"}; !slices.Equal(got, want) {
		t.Errorf("the move reads the buckets %q, not %q", got, want)
	}
	tables, err := sourceTables(db)
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, table := range tables {
		if table.log() {
			got = append(got, table.name+" (a log)")
		} else {
			got = append(got, table.name)
		}
	}
	if want := []string{"audit_events (a log)", "event_checkpoints", "event_keys", "event_prunes", "of_a_later_release (a log)"}; !slices.Equal(got, want) {
		t.Errorf("the move reads the tables %q, not %q", got, want)
	}
}

func TestMigrateToPostgres(t *testing.T) {
	if os.Getenv("BEACON_TEST_POSTGRES_DSN") == "" {
		t.Skip("BEACON_TEST_POSTGRES_DSN names the PostgreSQL server this test moves into")
	}
	path := filepath.Join(t.TempDir(), "s.db") // the SQLite source this test fills and then moves
	src, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 4, 9, 30, 0, 0, time.UTC)
	src.SetClock(func() time.Time { return now })
	// records that retention has removed since: their mark comes over, or the chain would read as broken
	for range 3 {
		if err := src.Audit(AuditEntry{Time: now.Add(-48 * time.Hour), Actor: "alice", Via: "api", Action: "old"}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 5 {
		if err := src.PutGroup(Group{ID: string(rune('a' + i)), Status: "firing", StartsAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := src.CreateToken("probe-edge", []string{"status:read"}, 24*time.Hour, "cli:test"); err != nil {
		t.Fatal(err)
	}
	for i := range 7 {
		if err := src.Audit(AuditEntry{Actor: "alice", Via: "api", Action: "test", Detail: string(rune('a' + i))}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := src.RevokePageLinks("alert", "c", AuditEntry{Actor: "alice", Via: "api"}); err != nil {
		t.Fatal(err)
	}
	if n, err := src.PruneAudit(24 * time.Hour); err != nil || n != 3 {
		t.Fatalf("pruned %d of 3 old records: %v", n, err)
	}
	if err := src.RecordCommand(CommandRecord{Time: now, Session: "s1", Machine: "web", Actor: "alice", Command: "uptime"}); err != nil {
		t.Fatal(err)
	}
	if err := src.RecordTransfer(TransferRecord{Time: now, Session: "s1", Machine: "web", Actor: "alice", Path: "/etc/hosts"}); err != nil {
		t.Fatal(err)
	}
	// what other packages keep in the same database, as the vault does
	vault, sequence := []byte("vault_personal"), []byte("a_sequence_alone")
	if err := src.Storage().Update(func(tx kv.Tx) error {
		if err := tx.Put(vault, []byte("item"), []byte("sealed")); err != nil {
			return err
		}
		return tx.SetSequence(sequence, 9)
	}); err != nil {
		t.Fatal(err)
	}
	held, err := src.Storage().Buckets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.CheckpointAudit(); err != nil {
		t.Fatal(err)
	}
	want, _, err := src.AuditQuery(AuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	groups, tokens := len(src.Groups()), len(src.Tokens())
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}

	dst := Options{Driver: "postgres", DSN: testDatabase(t, os.Getenv("BEACON_TEST_POSTGRES_DSN"))}
	moved, err := MigrateToPostgres(Options{Path: path}, dst)
	if err != nil {
		t.Fatalf("the move: %v", err)
	}
	if !moved {
		t.Fatal("nothing was moved")
	}

	// the far side: what moved reads back, and the chain verifies
	s, err := OpenWith(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if got := len(s.Groups()); got != groups {
		t.Errorf("groups: %d of %d", got, groups)
	}
	if got := len(s.Tokens()); got != tokens {
		t.Errorf("tokens: %d of %d", got, tokens)
	}
	if got, _, err := s.AuditQuery(AuditFilter{}); err != nil || len(got) != len(want)+1 { // the genesis record
		t.Fatalf("audit: %d of %d (err %v)", len(got), len(want)+1, err)
	}
	if res, err := s.VerifyAudit(); err != nil || res.Events != uint64(len(want)+1) {
		t.Fatalf("the chain on the far side: %v %+v", err, res)
	}
	if got, _, err := s.CommandRecords(RecordFilter{}); err != nil || len(got) != 1 || got[0].Command != "uptime" {
		t.Errorf("commands: %+v (err %v)", got, err)
	}
	if got, _, err := s.TransferRecords(RecordFilter{}); err != nil || len(got) != 1 || got[0].Path != "/etc/hosts" {
		t.Errorf("file transfers: %+v (err %v)", got, err)
	}
	for _, log := range []*events.Log{s.cmds, s.moves} {
		if res, err := log.Verify(); err != nil || res.Events != 1 {
			t.Errorf("a log of the bastion on the far side: %v %+v", err, res)
		}
	}
	if got, err := s.Storage().Buckets(t.Context()); err != nil || !slices.Equal(got, held) {
		t.Errorf("buckets: %v of %v (err %v)", got, held, err)
	}
	if err := s.Storage().View(func(tx kv.Tx) error {
		if got := tx.Get(vault, []byte("item")); string(got) != "sealed" {
			t.Errorf("an item of the vault came over as %q", got)
		}
		if got := tx.Sequence(sequence); got != 9 {
			t.Errorf("a sequence came over as %d, not 9", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Group("c"); !ok {
		t.Error("a group the source held is gone")
	}
	if generation, err := s.PageLinkGeneration("alert", "c"); err != nil || generation != 1 {
		t.Errorf("revocation generation did not survive migration: %d, %v", generation, err)
	}

	// a full destination copies nothing
	if moved, err := MigrateToPostgres(Options{Path: path}, dst); err != nil || moved {
		t.Fatalf("the second move: moved=%v err=%v", moved, err)
	}
}

// TestMigrateToPostgresBolt: the bbolt migration lands in PostgreSQL as it does in SQLite.
func TestMigrateToPostgresBolt(t *testing.T) {
	if os.Getenv("BEACON_TEST_POSTGRES_DSN") == "" {
		t.Skip("BEACON_TEST_POSTGRES_DSN names the PostgreSQL server this test moves into")
	}
	dir := t.TempDir()
	boltPath := filepath.Join(dir, "status.db")
	fixture(t, boltPath)
	dst := Options{Driver: "postgres", DSN: testDatabase(t, os.Getenv("BEACON_TEST_POSTGRES_DSN"))}
	migrated, err := Migrate(boltPath, dst)
	if err != nil {
		t.Fatalf("the move: %v", err)
	}
	if !migrated {
		t.Fatal("nothing was moved")
	}
	s, err := OpenWith(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if res, err := s.VerifyAudit(); err != nil {
		t.Fatalf("the chain on the far side: %v (res %+v)", err, res)
	}
	if got := len(s.Groups()); got == 0 {
		t.Error("no groups came over")
	}
}
