package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/openlinkos/beacon/internal/kv"
)

// guarded refuses every write as PostgreSQL does when the write guard says no.
type guarded struct {
	kv.SQL
	guard func(context.Context, *sql.Tx) error
}

func (g *guarded) SetWriteGuard(fn func(context.Context, *sql.Tx) error) { g.guard = fn }

func (g *guarded) UpdateBoth(func(kv.Tx, *sql.Tx) error) error {
	return g.guard(context.Background(), nil)
}

// TestNothingKeptWithoutTheLead: what is refused because another instance leads is not kept in memory,
// where it would win over what that instance writes.
func TestNothingKeptWithoutTheLead(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	st.db = &guarded{SQL: st.db}
	lost := errors.New("another instance leads")
	st.SetWriteGuard(func(context.Context, *sql.Tx) error { return lost })
	if err := st.KeepGroup(Group{ID: "a", Status: "firing"}, nil); !errors.Is(err, lost) || st.Unsaved() != nil {
		t.Errorf("kept: %v, %v", err, st.Unsaved())
	}
	if _, ok := st.Group("a"); ok {
		t.Error("the group is read")
	}
}
