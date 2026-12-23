package config

import (
	"context"
	"maps"
	"slices"
	"time"
)

// inhibitMoved marks that the stored inhibit rules were looked at once.
const inhibitMoved = "inhibit-rule-names-the-machine"

// Migrate brings stored settings to what a new install has where nobody chose otherwise, once; the instance
// that leads does it. It reports whether it changed them.
//
// The rule by which a critical alert mutes a warning compared alertname and service alone: it muted another
// machine's warning too when the rules name no service, or one for all machines. An install that still has it
// as it came gets the rule that names the machine. One that somebody changed stays.
func (m *Manager) Migrate(ctx context.Context) (bool, error) {
	if !m.store.Time(inhibitMoved).IsZero() {
		return false, nil
	}
	m.mu.RLock()
	next, version := stripRuntime(m.raw), m.version
	m.mu.RUnlock()
	rules := slices.Clone(next.Routing.Inhibit)
	moved := false
	critical, warning := map[string]string{"severity": "critical"}, map[string]string{"severity": "warning"}
	for i, r := range rules {
		if maps.Equal(r.Source, critical) && maps.Equal(r.Target, warning) && slices.Equal(r.Equal, []string{"alertname", "service"}) {
			rules[i].Equal, moved = slices.Clone(sameThing), true
		}
	}
	if moved {
		next.Routing.Inhibit = rules
		if _, _, err := m.Update(ctx, "beacon", "start", SettingsInput{Settings: &next, IfVersion: version,
			Note: "a critical alert mutes the warning of the same machine only"}); err != nil {
			return false, err
		}
	}
	return moved, m.store.SetTime(inhibitMoved, time.Now())
}

// ExpectRuleEngine notes that a rule engine is in use, once its Watchdog arrives: from then on Beacon is
// not ready without it, until an owner says in the settings (rule_engine.expected) that it is gone. It
// reports whether that is news.
func (m *Manager) ExpectRuleEngine(ctx context.Context) (bool, error) {
	m.mu.RLock()
	next, version := stripRuntime(m.raw), m.version
	m.mu.RUnlock()
	if next.RuleEngine.InUse() {
		return false, nil
	}
	in := true
	next.RuleEngine.Expected = &in
	_, _, err := m.Update(ctx, "beacon", "gateway", SettingsInput{Settings: &next, IfVersion: version, Note: "a rule engine sent its first Watchdog"})
	return err == nil, err
}
