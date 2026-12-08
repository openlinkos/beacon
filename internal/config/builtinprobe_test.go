package config

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// TestBuiltinProbe: a new install checks from itself; settings from before Beacon's own probe location
// keep it off. Its public name and region are checked, and a check of another part of Beacon can refuse
// a change of it.
func TestBuiltinProbe(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	masterKey, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := OpenManager(st, masterKey, Seed{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg, _ := mgr.Current(); cfg.BuiltinProbe != (BuiltinProbe{Enabled: true, Name: "Beacon", Region: "overseas"}) {
		t.Errorf("a new install: %+v", cfg.BuiltinProbe)
	}

	stored, err := st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(stored.Config, &raw); err != nil {
		t.Fatal(err)
	}
	delete(raw, "builtin_probe")
	old, _ := json.Marshal(raw)
	if _, err := st.CommitSettings("beacon", "test", "an earlier build's settings", stored.Version, old, nil); err != nil {
		t.Fatal(err)
	}
	mgr, err = OpenManager(st, masterKey, Seed{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg, _ := mgr.Current(); cfg.BuiltinProbe.Enabled || cfg.BuiltinProbe.Name != "Beacon" {
		t.Errorf("an install from before it: %+v", cfg.BuiltinProbe)
	}

	refused := errors.New("monitors name it")
	mgr.Check(func(c *Config) error {
		if c.BuiltinProbe.Region == "mainland" {
			return refused
		}
		return nil
	})
	for _, tc := range []struct {
		probe BuiltinProbe
		want  string
	}{
		{BuiltinProbe{Enabled: true, Name: "Germany - Frankfurt", Region: "overseas"}, ""},
		{BuiltinProbe{Enabled: true, Name: "x\ny", Region: "overseas"}, "builtin_probe.name"},
		{BuiltinProbe{Enabled: true, Name: "x", Region: "moon"}, "builtin_probe.region"},
		{BuiltinProbe{Enabled: true, Name: "x", Region: "mainland"}, refused.Error()},
	} {
		next := mgr.View().Settings
		next.BuiltinProbe = tc.probe
		_, _, err := mgr.Update(context.Background(), "alice", "console", SettingsInput{Settings: &next})
		if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%+v: %v", tc.probe, err)
		}
	}
	if cfg, _ := mgr.Current(); cfg.BuiltinProbe.Name != "Germany - Frankfurt" {
		t.Errorf("after the changes: %+v", cfg.BuiltinProbe)
	}
}
