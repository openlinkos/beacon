package config

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// TestFirstOwner: a new install that was not given its language and time zone offers the first owner both
// and takes their choice, once; one that was given them, or whose settings someone changed since, keeps
// its own and does not offer them.
func TestFirstOwner(t *testing.T) {
	ctx := context.Background()
	open := func(seed Seed) (*Manager, *store.Store) {
		t.Helper()
		dir := t.TempDir()
		st, err := store.Open(filepath.Join(dir, "beacon.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		key, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
		if err != nil {
			t.Fatal(err)
		}
		m, err := OpenManager(st, key, seed)
		if err != nil {
			t.Fatal(err)
		}
		return m, st
	}
	chooses := func(m *Manager, want ...string) {
		t.Helper()
		if got, err := m.FirstOwnerChooses(); err != nil || !slices.Equal(got, want) {
			t.Errorf("the first owner chooses %v (%v), want %v", got, err, want)
		}
	}

	m, st := open(Seed{})
	chooses(m, "language", "timezone")
	chooses(m, "language", "timezone") // asking takes nothing
	if v, err := m.FirstOwner(ctx, "alice", "en", "Europe/London"); err != nil || v == 0 {
		t.Fatalf("an install not given them: %d %v", v, err)
	}
	if cfg, _ := m.Current(); cfg.Language != "en" || cfg.Timezone != "Europe/London" || cfg.Location.String() != "Europe/London" {
		t.Errorf("after the first owner: %s %s", cfg.Language, cfg.Timezone)
	}
	chooses(m)
	if v, err := m.FirstOwner(ctx, "bob", "zh", "Asia/Tokyo"); err != nil || v != 0 {
		t.Errorf("a second time: %d %v", v, err)
	}
	if left, _ := st.TakeDefaulted(); len(left) != 0 {
		t.Errorf("still defaulted: %v", left)
	}

	m, _ = open(Seed{Language: "zh", Timezone: "Asia/Shanghai"})
	chooses(m)
	if v, err := m.FirstOwner(ctx, "alice", "en", "Europe/London"); err != nil || v != 0 {
		t.Errorf("an install given them: %d %v", v, err)
	}

	// Given the language alone, only the time zone is the browser's; one it cannot load is left alone.
	m, _ = open(Seed{Language: "zh"})
	chooses(m, "timezone")
	if v, err := m.FirstOwner(ctx, "alice", "en", "Europe/London"); err != nil || v == 0 {
		t.Fatalf("an install given its language: %d %v", v, err)
	}
	if cfg, _ := m.Current(); cfg.Language != "zh" || cfg.Timezone != "Europe/London" {
		t.Errorf("an install given its language: %s %s", cfg.Language, cfg.Timezone)
	}
	m, _ = open(Seed{})
	if v, err := m.FirstOwner(ctx, "alice", "fr", "Mars/Olympus_Mons"); err != nil || v != 0 {
		t.Errorf("a language and a zone Beacon does not have: %d %v", v, err)
	}

	// Set by someone before the first owner came, the language stays theirs.
	m, _ = open(Seed{})
	next := m.View().Settings
	next.Language = "en"
	if _, _, err := m.Update(ctx, "cli:root", "cli", SettingsInput{Settings: &next}); err != nil {
		t.Fatal(err)
	}
	chooses(m, "timezone")
	if _, err := m.FirstOwner(ctx, "alice", "zh", "Europe/Paris"); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := m.Current(); cfg.Language != "en" || cfg.Timezone != "Europe/Paris" {
		t.Errorf("a language set before: %s %s", cfg.Language, cfg.Timezone)
	}
}
