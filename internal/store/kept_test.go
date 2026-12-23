package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestKeptWhileFull: a group that the database refuses is read from memory, a later write takes it along
// and wins over it, one that a person makes is refused, and what is forgotten is gone.
func TestKeptWhileFull(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	severity := func(id string) string { g, _ := st.Group(id); return g.Severity }
	group := func(id, severity string) store.Group {
		return store.Group{ID: id, Status: "firing", Severity: severity, StartsAt: time.Now()}
	}
	if err := st.PutGroup(group("a", "info")); err != nil {
		t.Fatal(err)
	}
	room := testutil.FullDisk(t, path)
	if err := st.PutGroup(group("a", "warning")); err == nil || severity("a") != "info" || st.Unsaved() != nil {
		t.Fatalf("a change that is not to be kept: %v, %s", err, severity("a"))
	}
	for _, g := range []store.Group{group("a", "critical"), group("b", "critical")} {
		if err := st.KeepGroup(g, nil); err != nil {
			t.Fatal(err)
		}
	}
	if severity("a") != "critical" || severity("b") != "critical" || len(st.Groups()) != 2 || st.Unsaved() == nil {
		t.Fatalf("kept: %v %v", st.Groups(), st.Unsaved())
	}
	if st.SaveKept() == nil {
		t.Error("saved on a full disk")
	}
	room()
	if err := st.PutGroup(group("a", "warning")); err != nil || severity("a") != "warning" || severity("b") != "critical" || st.Unsaved() != nil {
		t.Fatalf("the next write: %v, a %s, b %s, %v", err, severity("a"), severity("b"), st.Unsaved())
	}

	testutil.FullDisk(t, path)
	if err := st.KeepGroup(group("c", "critical"), nil); err != nil {
		t.Fatal(err)
	}
	st.ForgetKept()
	if severity("c") != "" || severity("b") != "critical" {
		t.Errorf("forgotten: b %q, c %q", severity("b"), severity("c"))
	}
}
