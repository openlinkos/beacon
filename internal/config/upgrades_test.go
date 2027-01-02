package config

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/testutil/quick"
)

// TestGroupByGainsMachine: settings stored by rc.83 with the group_by of then have machine added to it when
// they are opened, once, as a version of the settings with its entry in the audit log and with everything
// else as it was stored. Routes that group by labels of their own keep them. What a person chooses
// afterwards stands, the group_by of before too.
func TestGroupByGainsMachine(t *testing.T) {
	m, open := rc83Manager(t)
	want := []string{"alertname", "service", "machine"}
	c, version := m.Current()
	if !reflect.DeepEqual(c.Routing.GroupBy, want) || c.Upgrades != settingsUpgrades {
		t.Fatalf("as opened: group_by %v, upgrades %d", c.Routing.GroupBy, c.Upgrades)
	}
	if by := c.Routing.Routes[0].GroupBy; !reflect.DeepEqual(by, []string{"alertname", "severity"}) || c.Routing.Routes[1].GroupBy != nil {
		t.Fatalf("the routes' own group_by: %+v", c.Routing.Routes)
	}
	if a := m.store.AuditLog(1)[0]; a.Action != "settings.update" || a.Actor != "beacon" || !strings.Contains(a.Detail, "routing.group_by") {
		t.Errorf("the audit entry: %+v", a)
	}
	stored, err := m.store.LoadSettings()
	if err != nil || stored.Version != version {
		t.Fatalf("stored: version %d, in force %d, %v", stored.Version, version, err)
	}
	var body, before map[string]any
	_ = json.Unmarshal(stored.Config, &body)
	_ = json.Unmarshal([]byte(rc83Settings), &before)
	before["upgrades"] = float64(settingsUpgrades)
	before["routing"].(map[string]any)["group_by"] = []any{"alertname", "service", "machine"}
	if !reflect.DeepEqual(body, before) {
		t.Errorf("the stored settings changed elsewhere:\n%s", stored.Config)
	}
	// once: a restart makes no version
	if _, v := open().Current(); v != version {
		t.Fatalf("a restart made version %d of %d", v, version)
	}
	// the count is Beacon's own, and a person's choice of the group_by of before stands over a restart
	next := m.View().Settings
	next.Routing.GroupBy, next.Upgrades = []string{"alertname", "service"}, 0
	if _, _, err := m.Update(context.Background(), "alice", "console", SettingsInput{Settings: &next, IfVersion: version}); err != nil {
		t.Fatal(err)
	}
	c, version = open().Current()
	if !reflect.DeepEqual(c.Routing.GroupBy, []string{"alertname", "service"}) || c.Upgrades != settingsUpgrades {
		t.Errorf("a person's choice: group_by %v, upgrades %d", c.Routing.GroupBy, c.Upgrades)
	}
	if _, v := open().Current(); v != version {
		t.Errorf("a restart made version %d of %d", v, version)
	}
}

// A group_by somebody chose before the upgrade is left alone, and a new installation has the new one.
func TestGroupByChosenIsKept(t *testing.T) {
	st, _ := quick.Store(t)
	key := bytes.Repeat([]byte{0x5a}, 32)
	first, err := OpenManager(st, key, Seed{})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := first.Current(); !reflect.DeepEqual(c.Routing.GroupBy, []string{"alertname", "service", "machine"}) || c.Upgrades != settingsUpgrades {
		t.Fatalf("a new installation: group_by %v, upgrades %d", c.Routing.GroupBy, c.Upgrades)
	}
	chosen := strings.Replace(rc83Settings, `"group_by":["alertname","service"],"group_wait"`, `"group_by":["service"],"group_wait"`, 1)
	if chosen == rc83Settings {
		t.Fatal("the fixture has no such group_by")
	}
	m, _ := storedManager(t, chosen)
	if c, _ := m.Current(); !reflect.DeepEqual(c.Routing.GroupBy, []string{"service"}) || c.Upgrades != settingsUpgrades {
		t.Errorf("a group_by somebody chose: %v, upgrades %d", c.Routing.GroupBy, c.Upgrades)
	}
}
