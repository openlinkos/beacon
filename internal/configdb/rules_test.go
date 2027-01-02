package configdb

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/store"
)

func openRules(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/beacon.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return Open(Deps{Store: st, Lang: i18n.EN})
}

var ruleActor = Actor{Name: "test", Via: "cli"}

// The alert rules are items of the configuration: a change is a version, the history lists it and a
// revert undoes it. The built-in rules are in force without being stored.
func TestAlertRulesAreConfiguration(t *testing.T) {
	s := openRules(t)
	ctx := context.Background()
	if got := s.AlertRules(); len(got) != len(rules.Builtin()) || s.Version() != 0 {
		t.Fatalf("%d rules in force at version %d before anything is stored", len(got), s.Version())
	}
	mine := rules.Rule{ID: "app-down", Name: "AppDown", Expr: "app_up == 0", For: rules.Duration(60e9)}
	ch, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{mine}, "first", 0, true)
	if err != nil || ch.Version != 1 || len(ch.Items) != 1 || ch.Items[0].Kind != KindRule || ch.Items[0].Key != "app-down" {
		t.Fatalf("saved: %+v %v", ch, err)
	}
	got, ok := s.AlertRule("app-down")
	if !ok || got.Severity != "warning" || got.Interval.String() != "15s" || got.Builtin != "" || !s.AlertRuleChanged("app-down") {
		t.Fatalf("the rule in force: %+v", got)
	}
	if _, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{mine}, "", 0, true); !errors.Is(err, ErrConflict) {
		t.Errorf("an id in use, created again: %v", err)
	}
	if _, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{{ID: "host-rebooted", Name: "X", Expr: "up"}}, "", 0, true); !errors.Is(err, ErrConflict) {
		t.Errorf("a built-in rule's id, created: %v", err)
	}
	bad := rules.Rule{ID: "bad", Name: "Bad", Expr: "up", Severity: "loud"}
	if _, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{bad}, "", 0, false); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "severity") {
		t.Errorf("a rule that fails its checks: %v", err)
	}
	// nobody can say a rule of their own is built in
	forged := rules.Rule{ID: "forged", Name: "Forged", Expr: "up", Builtin: "host"}
	if _, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{forged}, "", 0, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AlertRule("forged"); got.Builtin != "" {
		t.Errorf("a stored rule says it is built in: %q", got.Builtin)
	}

	// change it, and revert the change
	mine.Severity = "critical"
	ch, err = s.SaveAlertRules(ctx, ruleActor, []rules.Rule{mine}, "graver", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if same, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{mine}, "", 0, false); err != nil || !same.Unchanged {
		t.Errorf("the same rule saved again: %+v %v", same, err)
	}
	if _, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{mine}, "", 1, false); !errors.Is(err, ErrConflict) {
		t.Errorf("a change over a version not seen: %v", err)
	}
	history, err := s.History(HistoryFilter{Kind: KindRule, Key: "app-down"})
	if err != nil || len(history) != 2 || history[0].Note != "graver" {
		t.Fatalf("the rule's history: %+v %v", history, err)
	}
	if _, err := s.Revert(ctx, ruleActor, ch.Version, "back"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AlertRule("app-down"); got.Severity != "warning" {
		t.Errorf("after the revert: %+v", got)
	}

	// a built-in rule changed is stored; saved as it ships, or removed, it is as it ships again
	shipped, _ := rules.BuiltinRule("host-rebooted")
	off := false
	changed := shipped
	changed.Enabled = &off
	if _, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{changed}, "", 0, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AlertRule("host-rebooted"); got.On() || got.Builtin != rules.BuiltinHost || !s.AlertRuleChanged("host-rebooted") {
		t.Fatalf("the changed built-in rule: %+v", got)
	}
	if _, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{shipped}, "", 0, false); err != nil {
		t.Fatal(err)
	}
	if s.AlertRuleChanged("host-rebooted") {
		t.Error("a built-in rule saved as it ships is stored")
	}
	if _, _, err := s.DeleteAlertRule(ctx, ruleActor, "host-rebooted", "", 0); !errors.Is(err, ErrRuleBuiltin) {
		t.Errorf("a built-in rule removed: %v", err)
	}
	if _, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{changed}, "", 0, false); err != nil {
		t.Fatal(err)
	}
	if _, reset, err := s.DeleteAlertRule(ctx, ruleActor, "host-rebooted", "", 0); err != nil || !reset {
		t.Errorf("the changed built-in rule removed: reset %v, %v", reset, err)
	}
	if got, _ := s.AlertRule("host-rebooted"); !got.On() {
		t.Error("the built-in rule is not as it ships after its change was removed")
	}
	if _, _, err := s.DeleteAlertRule(ctx, ruleActor, "nothing", "", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("a rule there is not: %v", err)
	}
	if _, reset, err := s.DeleteAlertRule(ctx, ruleActor, "app-down", "", 0); err != nil || reset {
		t.Errorf("a rule removed: reset %v, %v", reset, err)
	}
	if _, ok := s.AlertRule("app-down"); ok {
		t.Error("the removed rule is in force")
	}
}

// The stored rules travel with the configuration's files, and files without any leave the built-in
// rules in force.
func TestAlertRulesInFiles(t *testing.T) {
	s := openRules(t)
	ctx := context.Background()
	off := false
	changed, _ := rules.BuiltinRule("host-rebooted")
	changed.Enabled = &off
	if _, err := s.SaveAlertRules(ctx, ruleActor, []rules.Rule{{ID: "app-down", Name: "AppDown", Expr: "app_up == 0", Machines: []string{"web-1"},
		Effective: &rules.Effective{From: "22:00", To: "06:00", TimeZone: "Asia/Shanghai"}, NoData: &rules.NoData{}}, changed}, "", 0, false); err != nil {
		t.Fatal(err)
	}
	files, _, err := s.Export()
	if err != nil {
		t.Fatal(err)
	}
	text := files[RulesFile]
	if !strings.Contains(text, "id: app-down") || !strings.Contains(text, "id: host-rebooted") || strings.Contains(text, "host-out-of-memory") ||
		!strings.Contains(text, "timezone: Asia/Shanghai") || strings.Contains(text, "builtin") {
		t.Fatalf("the exported rules, which are the stored ones alone:\n%s", text)
	}
	// importing what was exported changes nothing
	if ch, err := s.Import(ctx, ruleActor, files, "", false); err != nil || !ch.Unchanged {
		t.Errorf("the export imported: %+v %v", ch, err)
	}
	// into another Beacon
	other := openRules(t)
	if _, err := other.Import(ctx, ruleActor, files, "", false); err != nil {
		t.Fatal(err)
	}
	got, ok := other.AlertRule("app-down")
	if !ok || got.Effective == nil || got.Effective.From != "22:00" || got.NoData == nil || got.NoData.After.String() != "5m" || len(got.Machines) != 1 {
		t.Errorf("the imported rule: %+v", got)
	}
	if r, _ := other.AlertRule("host-rebooted"); r.On() || r.Builtin != rules.BuiltinHost {
		t.Errorf("the imported change of a built-in rule: %+v", r)
	}
	// files without rules: the stored ones go, as everything the files do not hold, and the built-in ones stay
	delete(files, RulesFile)
	if _, err := other.Import(ctx, ruleActor, files, "", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := other.AlertRule("app-down"); ok {
		t.Error("a rule the files do not hold is still stored")
	}
	if all := other.AlertRules(); len(all) != len(rules.Builtin()) {
		t.Errorf("%d rules in force after an import without rules, want the %d built-in ones", len(all), len(rules.Builtin()))
	}
	if r, _ := other.AlertRule("host-rebooted"); !r.On() {
		t.Error("the built-in rule is not as it ships")
	}
	// a file whose rule fails its checks is refused whole
	files[RulesFile] = "alert_rules:\n  - {id: bad, name: Bad, expr: up, interval: 1s}\n"
	if _, err := other.Import(ctx, ruleActor, files, "", false); !errors.Is(err, ErrInvalid) {
		t.Errorf("a rule that fails its checks, imported: %v", err)
	}
}
