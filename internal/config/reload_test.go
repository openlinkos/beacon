package config

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// twoManagers are the settings of two instances on one database.
func twoManagers(t *testing.T) (m, other *Manager) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "status.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if m, err = OpenManager(st, make([]byte, 32), Seed{}); err != nil {
		t.Fatal(err)
	}
	if other, err = OpenManager(st, make([]byte, 32), Seed{}); err != nil {
		t.Fatal(err)
	}
	return m, other
}

// named saves the settings with url as the public address, on version, and answers the version made.
func named(t *testing.T, m *Manager, version int64, url string) int64 {
	t.Helper()
	next := m.View().Settings
	next.PublicURL = url
	_, view, err := m.Update(t.Context(), "alice", "api", SettingsInput{IfVersion: version, Settings: &next})
	if err != nil {
		t.Fatalf("a save on version %d: %v", version, err)
	}
	return view.Version
}

// TestReloadBesideASave: settings saved while they are read again stay in force, and the next save is made on them.
func TestReloadBesideASave(t *testing.T) {
	m, _ := twoManagers(t)
	read := make(chan error, 1)
	m.Check(func(*Config) error { // a save has the lock here, and has stored nothing yet
		go func() { read <- m.Reload() }()
		time.Sleep(50 * time.Millisecond) // for the reading to come as far as it can; too short, it proves less
		return nil
	})
	_, version := m.Current()
	for _, url := range []string{"https://a.example.com", "https://b.example.com", "https://c.example.com"} {
		version = named(t, m, version, url)
		if err := <-read; err != nil {
			t.Fatal(err)
		}
		if cfg, now := m.Current(); now != version || cfg.PublicURL != url {
			t.Fatalf("version %d of %s was saved, and version %d of %s is in force", version, url, now, cfg.PublicURL)
		}
	}
}

// TestReloadKeepsWhatCameMeanwhile: what was read is not put in force over what another reading put there since.
func TestReloadKeepsWhatCameMeanwhile(t *testing.T) {
	m, other := twoManagers(t)
	_, version := other.Current()
	version = named(t, other, version, "https://a.example.com")
	slow, err := m.read()
	if err != nil || slow == nil || slow.version != version {
		t.Fatalf("the other instance's change: %+v %v", slow, err)
	}
	version = named(t, other, version, "https://b.example.com")
	told := 0
	m.OnChange(func(*Config) { told++ })
	if err := m.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.apply(slow); ok {
		t.Error("the slower reading was put in force")
	}
	if cfg, now := m.Current(); now != version || cfg.PublicURL != "https://b.example.com" || told != 1 {
		t.Errorf("version %d of %s is in force, not %d; told %d times", now, cfg.PublicURL, version, told)
	}
	if err := m.Reload(); err != nil || told != 1 {
		t.Errorf("nothing new: %v, told %d times", err, told)
	}
	named(t, m, version, "https://c.example.com")
}
