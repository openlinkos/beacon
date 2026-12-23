package config

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// TestInhibitRuleAtTheUpgrade: the rule that an install got when it was new, and nobody changed since, names
// the machine from the upgrade on; one that somebody changed stays as it is, and so does the old rule when
// somebody sets it afterwards. A self-healing rule keeps its id and its owner.
func TestInhibitRuleAtTheUpgrade(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, err := secrets.LoadOrCreateKey(filepath.Join(t.TempDir(), "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := OpenManager(st, key, Seed{})
	if err != nil {
		t.Fatal(err)
	}
	_, job, err := st.SaveJobSchedule(store.JobSchedule{Name: "Restart web", Command: "true", Machines: []string{"web-1"}, Creator: "user:alice", CreatorName: "alice"}, 0, "alice", "api", nil)
	if err != nil {
		t.Fatal(err)
	}
	old := Inhibit{Source: map[string]string{"severity": "critical"}, Target: map[string]string{"severity": "warning"}, Equal: []string{"alertname", "service"}}
	changed := Inhibit{Source: old.Source, Target: old.Target, Equal: []string{"alertname"}}
	first := Defaults().Routing.Inhibit[0]
	set := func(rules ...Inhibit) {
		t.Helper()
		cfg := m.View().Settings
		cfg.Routing.Inhibit = rules
		cfg.Agents = []Agent{{Name: "restart-web", Kind: RuleJob, Job: job.ID}}
		if _, _, err := m.Update(ctx, "alice", "api", SettingsInput{Settings: &cfg, By: "user:alice"}); err != nil {
			t.Fatal(err)
		}
	}
	set(first, old, changed)
	before, _ := m.Current()
	moved, err := m.Migrate(ctx)
	if err != nil || !moved {
		t.Fatalf("moved %v: %v", moved, err)
	}
	after, _ := m.Current()
	want := []Inhibit{first, Defaults().Routing.Inhibit[1], changed}
	if got := after.Routing.Inhibit; !reflect.DeepEqual(got, want) {
		t.Errorf("rules: %+v", got)
	}
	if !reflect.DeepEqual(after.Agents, before.Agents) || after.Agents[0].SavedBy != "user:alice" || after.Agents[0].ID == "" {
		t.Errorf("the self-healing rule: %+v, was %+v", after.Agents, before.Agents)
	}

	set(first, old)
	reopened, err := OpenManager(st, key, Seed{})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []*Manager{m, reopened} {
		if moved, err := m.Migrate(ctx); err != nil || moved {
			t.Errorf("a second time: %v %v", moved, err)
		}
		if c, _ := m.Current(); !slices.Equal(c.Routing.Inhibit[1].Equal, old.Equal) {
			t.Errorf("a rule that somebody set back: %+v", c.Routing.Inhibit[1])
		}
	}
}
