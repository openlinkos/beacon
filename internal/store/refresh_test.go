package store

// The pair's shared database, on the token cache: one instance's cache is a snapshot of its open,
// so what the other made arrives by RefreshTokens — the standby that takes over verifies the
// primary's tokens at once.

import (
	"database/sql"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// beside is another instance on the database of s, with what it read there when it opened: a second process on
// PostgreSQL. SQLite's file is one process's, so there it is a second store on the same connections.
func beside(t *testing.T, s *Store) *Store {
	t.Helper()
	if currentDSN != "" {
		two, err := OpenWith(Options{Driver: "postgres", DSN: currentDSN})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = two.Close() })
		return two
	}
	two := &Store{db: s.db, now: s.now, tokens: map[string]Token{}, retired: map[string]time.Time{}, dialect: s.dialect,
		audit: s.audit, uses: s.uses, cmds: s.cmds, moves: s.moves, signIns: s.signIns}
	if err := two.load(s.db, Options{}); err != nil {
		t.Fatal(err)
	}
	return two
}

func TestRefreshTokens(t *testing.T) {
	one, _ := open(t)
	two := beside(t, one)
	secret, _, err := one.CreateToken("made-by-the-primary", []string{"status:read"}, 24*time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := two.VerifyToken(secret); ok {
		t.Fatal("the snapshot verified a token made after its open")
	}
	if err := two.RefreshTokens(); err != nil {
		t.Fatal(err)
	}
	got, ok := two.VerifyToken(secret)
	if !ok || got.Name != "made-by-the-primary" {
		t.Fatalf("after the refresh: %v %v", got, ok)
	}
	if _, ok := one.VerifyToken(secret); !ok {
		t.Fatal("the maker's own cache lost it")
	}
}

// TestRefreshTokensKeepsTheTableWhenTheReadFails: a failed Range must not swap in an empty cache.
func TestRefreshTokensKeepsTheTableWhenTheReadFails(t *testing.T) {
	s, _ := open(t)
	secret, _, err := s.CreateToken("keep-me", []string{"status:read"}, 24*time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	err = s.Storage().UpdateBoth(func(_ kv.Tx, raw *sql.Tx) error {
		_, err := raw.Exec(`ALTER TABLE kv RENAME TO kv_hidden`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = s.Storage().UpdateBoth(func(_ kv.Tx, raw *sql.Tx) error {
			_, err := raw.Exec(`ALTER TABLE kv_hidden RENAME TO kv`)
			return err
		})
	})
	reads.expected.Store(true)
	if err := s.RefreshTokens(); err == nil {
		t.Fatal("refresh should fail when the table is gone")
	}
	if _, ok := s.VerifyToken(secret); !ok {
		t.Fatal("a failed refresh dropped the cache")
	}
}

// TestRenewTokenDoesNotResurrectARevokedToken: a standby that still has the token in cache
// must not write it back after the primary revoked it.
func TestRenewTokenDoesNotResurrectARevokedToken(t *testing.T) {
	one, _ := open(t)
	two := beside(t, one)
	secret, _, err := one.CreateToken("revoked-then-renewed", []string{"status:read"}, 24*time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := two.RefreshTokens(); err != nil {
		t.Fatal(err)
	}
	if err := one.RevokeToken("revoked-then-renewed"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := two.RenewToken("revoked-then-renewed"); err == nil {
		t.Fatal("renewed a token the other instance revoked")
	}
	if _, err := two.UpdateToken("revoked-then-renewed", func(t *Token) error {
		t.MachineAccess = NamedAccess("edge-1")
		return nil
	}); err == nil {
		t.Fatal("updated a token the other instance revoked")
	}
	if err := two.RefreshTokens(); err != nil {
		t.Fatal(err)
	}
	if _, ok := two.VerifyToken(secret); ok {
		t.Fatal("the revoked token was written back")
	}
	if _, ok := one.VerifyToken(secret); ok {
		t.Fatal("the revoked token works on the instance that revoked it")
	}
}
