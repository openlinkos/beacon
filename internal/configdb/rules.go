package configdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/store"
)

// The alert rules Beacon evaluates (package rules) are items of the configuration like the monitors: a
// change of one is a version with its values before and after, listed in the history and reverted from
// there. Only what somebody wrote is stored. The built-in rules are in force beside the stored ones; a
// built-in rule that is changed is stored under its id, and removing that entry, by hand or by reverting
// the change, puts the built-in back as it ships. An import of configuration files that holds no alert
// rules therefore leaves the built-in ones in force.

// ErrRuleBuiltin refuses removing a built-in rule nobody changed: there is nothing stored to remove.
var ErrRuleBuiltin = errors.New("a built-in rule cannot be removed; switch it off with enabled: false")

// indexRules sorts and checks the stored alert rules and works out the rules in force.
func (st *State) indexRules() []error {
	var errs []error
	slices.SortFunc(st.storedRules, func(a, b rules.Rule) int { return strings.Compare(a.ID, b.ID) })
	for _, r := range st.storedRules {
		if err := r.Check(); err != nil {
			errs = append(errs, fmt.Errorf("alert rule %s: %w", r.ID, err))
		}
	}
	st.AlertRules = rules.InForce(st.storedRules)
	return errs
}

// AlertRule returns the alert rule in force with id.
func (st *State) AlertRule(id string) (rules.Rule, bool) {
	i, ok := slices.BinarySearchFunc(st.AlertRules, id, func(r rules.Rule, id string) int { return strings.Compare(r.ID, id) })
	if !ok {
		return rules.Rule{}, false
	}
	return st.AlertRules[i], true
}

// AlertRules are the alert rules in force, by id.
func (s *Service) AlertRules() []rules.Rule { return s.state.Load().AlertRules }

// AlertRule returns the alert rule in force with id.
func (s *Service) AlertRule(id string) (rules.Rule, bool) { return s.state.Load().AlertRule(id) }

// AlertRuleChanged reports whether the rule with id is stored: one somebody added, or their version of a
// built-in one.
func (s *Service) AlertRuleChanged(id string) bool {
	_, ok := s.state.Load().entries[entryKey(KindRule, id)]
	return ok
}

// asShipped reports whether r is a built-in rule exactly as it ships.
func asShipped(r rules.Rule) bool {
	b, ok := rules.BuiltinRule(r.ID)
	if !ok {
		return false
	}
	r.Builtin, b.Builtin = "", ""
	return reflect.DeepEqual(r, b)
}

// SaveAlertRules adds or replaces alert rules as one change, at version (0: whatever is in force). Each
// is normalised and checked with the whole configuration. With create, an id that is in force already is
// refused with ErrConflict. A built-in rule saved exactly as it ships is not stored.
func (s *Service) SaveAlertRules(ctx context.Context, who Actor, rs []rules.Rule, note string, version int64, create bool) (store.ConfigChange, error) {
	if len(rs) == 0 {
		return store.ConfigChange{}, fmt.Errorf("%w: give at least one alert rule", ErrBadInput)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	if err := expect(cur, version); err != nil {
		return store.ConfigChange{}, err
	}
	next := maps.Clone(cur.entries)
	if next == nil {
		next = map[string][]byte{}
	}
	seen := map[string]bool{}
	for _, r := range rs {
		r.Normalize()
		r.Builtin = ""
		switch {
		case !rules.ValidID(r.ID):
			return store.ConfigChange{}, fmt.Errorf("%w: id %q: lower case letters, digits, dots, underscores and dashes", ErrBadInput, r.ID)
		case seen[r.ID]:
			return store.ConfigChange{}, fmt.Errorf("%w: alert rule %s is given twice", ErrBadInput, r.ID)
		}
		seen[r.ID] = true
		if _, exists := cur.AlertRule(r.ID); exists && create {
			return store.ConfigChange{}, fmt.Errorf("%w: alert rule %s exists", ErrConflict, r.ID)
		}
		if err := r.Check(); err != nil {
			return store.ConfigChange{}, fmt.Errorf("%w: alert rule %s: %w", ErrInvalid, r.ID, err)
		}
		if asShipped(r) {
			delete(next, entryKey(KindRule, r.ID))
			continue
		}
		raw, _ := json.Marshal(r)
		if err := set(next, KindRule, r.ID, raw); err != nil {
			return store.ConfigChange{}, err
		}
	}
	return s.commitChecked(ctx, who, "put", note, 0, next, false, version, nil)
}

// DeleteAlertRule removes a stored alert rule. For somebody's version of a built-in rule that puts the
// built-in back as it ships, which reset says; a built-in rule nobody changed is ErrRuleBuiltin.
func (s *Service) DeleteAlertRule(ctx context.Context, who Actor, id, note string, version int64) (ch store.ConfigChange, reset bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	if err := expect(cur, version); err != nil {
		return store.ConfigChange{}, false, err
	}
	_, builtin := rules.BuiltinRule(id)
	if _, stored := cur.entries[entryKey(KindRule, id)]; !stored {
		if builtin {
			return store.ConfigChange{}, false, fmt.Errorf("%w: %s", ErrRuleBuiltin, id)
		}
		return store.ConfigChange{}, false, fmt.Errorf("%w: no alert rule %q", ErrNotFound, id)
	}
	next := maps.Clone(cur.entries)
	delete(next, entryKey(KindRule, id))
	ch, err = s.commitChecked(ctx, who, "delete", note, 0, next, false, version, nil)
	return ch, builtin, err
}
