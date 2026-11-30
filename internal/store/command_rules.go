package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// Command rules: regular expressions on the commands run through the SSH channel, by priority. The first
// rule that applies decides: block refuses the command, alert lets it run and marks it high risk (the
// chat hears of it), allow lets it run (an exception to a rule below). A rule applies to its subjects
// (none: everyone, agents and tokens included; a person's rules apply to their agents too) on the
// machines it selects (none: every machine, critical ones included).
//
// They are applied exactly to commands (ssh host command, run_command, jobs) and, as far as can be told
// from what is typed, to the lines of an interactive shell: see the SSH guide for what that misses.

var bucketCommandRules = []byte("command_rules")

// Command rule actions.
const (
	CommandBlock = "block"
	CommandAlert = "alert"
	CommandAllow = "allow"
)

// CommandRule is one rule.
type CommandRule struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Pattern     string          `json:"pattern"`
	Action      string          `json:"action"`
	Priority    int             `json:"priority"`
	Subjects    []Subject       `json:"subjects,omitempty"`
	Machines    MachineSelector `json:"machines"`
	Message     string          `json:"message,omitempty"` // what whoever is refused reads
	Disabled    bool            `json:"disabled,omitempty"`
	Version     int64           `json:"version"`
	Created     time.Time       `json:"created"`
	CreatedBy   string          `json:"created_by,omitempty"`
	Updated     time.Time       `json:"updated,omitzero"`
	UpdatedBy   string          `json:"updated_by,omitempty"`
}

// ErrBadCommandRule is a command rule that cannot be saved as given.
var ErrBadCommandRule = errors.New("invalid command rule")

var patterns sync.Map // pattern -> *regexp.Regexp

func compiled(pattern string) (*regexp.Regexp, error) {
	if re, ok := patterns.Load(pattern); ok {
		return re.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	patterns.Store(pattern, re)
	return re, nil
}

// Matches reports whether the rule's pattern matches command.
func (r CommandRule) Matches(command string) bool {
	re, err := compiled(r.Pattern)
	return err == nil && re.MatchString(command)
}

// appliesTo reports whether the rule applies to a principal matching keys on m.
func (r CommandRule) appliesTo(keys []string, m Machine, f MachineFacts) bool {
	if r.Disabled {
		return false
	}
	if len(r.Subjects) > 0 && !slices.ContainsFunc(r.Subjects, func(s Subject) bool { return slices.Contains(keys, s.Key()) }) {
		return false
	}
	if r.Machines.Empty() || r.Machines.All || slices.Contains(r.Machines.Names, m.Name) {
		return true
	}
	sel := AccessRule{Machines: MachineSelector{Groups: r.Machines.Groups, Labels: r.Machines.Labels}}
	m.Critical = false // a command rule restricts; it selects critical machines by group and label too
	return sel.Selects(m, f, time.Time{})
}

func commandRules(tx kv.Tx) []CommandRule {
	var out []CommandRule
	tx.Range(bucketCommandRules, kv.Range{}, func(_, v []byte) bool {
		var r CommandRule
		if json.Unmarshal(v, &r) == nil {
			out = append(out, r)
		}
		return true
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// CommandRules lists the command rules in the order they are applied: by priority, then name.
func (s *Store) CommandRules() []CommandRule {
	var out []CommandRule
	_ = s.db.View(func(tx kv.Tx) error {
		out = commandRules(tx)
		return nil
	})
	return out
}

// CommandRule returns the command rule with id.
func (s *Store) CommandRule(id string) (CommandRule, bool) {
	var r CommandRule
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		ok = decodeKey(tx, bucketCommandRules, []byte(id), &r)
		return nil
	})
	return r, ok
}

// commandKeys are the subject keys a command rule matches for the principal key: a person's own, their
// groups' and everyone; an agent's own and its owner's; a token's own.
func commandKeys(tx kv.Tx, key string) []string {
	if name, ok := strings.CutPrefix(key, "agent:"); ok {
		keys := []string{key}
		if a, found := getAgent(tx, name); found {
			keys = append(keys, subjectKeys(tx, "user:"+a.Owner)...)
		}
		return keys
	}
	return subjectKeys(tx, key)
}

// CommandVerdict is the first command rule that applies to principal key running command on m; false
// when none does.
func (s *Store) CommandVerdict(key string, m Machine, command string) (CommandRule, bool) {
	var out CommandRule
	found := false
	_ = s.db.View(func(tx kv.Tx) error {
		rules := commandRules(tx)
		if len(rules) == 0 {
			return nil
		}
		keys := commandKeys(tx, key)
		f := MachineFacts{Descendants: GroupDescendants(machineGroups(tx))}
		for _, r := range rules {
			if r.appliesTo(keys, m, f) && r.Matches(command) {
				out, found = r, true
				return nil
			}
		}
		return nil
	})
	return out, found
}

func checkCommandRule(tx kv.Tx, r CommandRule) error {
	if r.Name == "" || utf8.RuneCountInString(r.Name) > 100 || strings.ContainsAny(r.Name, "\r\n") {
		return fmt.Errorf("%w: a rule's name is 1 to 100 characters on one line", ErrBadCommandRule)
	}
	if r.Pattern == "" || len(r.Pattern) > 1000 {
		return fmt.Errorf("%w: the pattern is a regular expression of 1 to 1000 bytes", ErrBadCommandRule)
	}
	if _, err := compiled(r.Pattern); err != nil {
		return fmt.Errorf("%w: the pattern is not a regular expression (RE2 syntax): %v", ErrBadCommandRule, err) //nolint:errorlint // one wrapped error is enough
	}
	switch r.Action {
	case CommandBlock, CommandAlert, CommandAllow:
	default:
		return fmt.Errorf("%w: the action is block, alert or allow", ErrBadCommandRule)
	}
	if r.Priority < 0 || r.Priority > 10000 {
		return fmt.Errorf("%w: the priority is 0 to 10000, the lowest applied first", ErrBadCommandRule)
	}
	if utf8.RuneCountInString(r.Message) > 300 || strings.ContainsAny(r.Message, "\r\n") {
		return fmt.Errorf("%w: the message is one line of at most 300 characters", ErrBadCommandRule)
	}
	for _, sub := range r.Subjects {
		if err := checkSubject(tx, sub); err != nil {
			return fmt.Errorf("%w: %v", ErrBadCommandRule, err) //nolint:errorlint // one wrapped error is enough
		}
	}
	for _, g := range r.Machines.Groups {
		if tx.Get(bucketMachineGroups, []byte(g)) == nil {
			return fmt.Errorf("%w: no machine group %q", ErrBadCommandRule, g)
		}
	}
	return nil
}

// SaveCommandRule adds a command rule (no ID: one is made) or replaces one, when ifVersion is its
// current version (0 skips the check). The change and its audit entry are one write.
func (s *Store) SaveCommandRule(r CommandRule, ifVersion int64, actor, via string) (CommandRule, error) {
	r.Name, r.Description, r.Message = strings.TrimSpace(r.Name), strings.TrimSpace(r.Description), strings.TrimSpace(r.Message)
	r.Machines.Names, r.Machines.Groups = compactNames(r.Machines.Names), compactNames(r.Machines.Groups)
	slices.SortFunc(r.Subjects, func(a, b Subject) int { return strings.Compare(a.Key(), b.Key()) })
	r.Subjects = slices.CompactFunc(r.Subjects, func(a, b Subject) bool { return a.Key() == b.Key() })
	now := s.now().UTC()
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		action := "command_rule_add"
		if r.ID == "" {
			r.ID = newRuleID("cr-")
			r.Version, r.Created, r.CreatedBy = 1, now, actor
		} else {
			var old CommandRule
			if !decodeKey(tx, bucketCommandRules, []byte(r.ID), &old) {
				return fmt.Errorf("%w: no command rule %q", ErrNotFound, r.ID)
			}
			if ifVersion != 0 && ifVersion != old.Version {
				return ErrConflict
			}
			action = "command_rule_update"
			r.Version, r.Created, r.CreatedBy, r.Updated, r.UpdatedBy = old.Version+1, old.Created, old.CreatedBy, now, actor
		}
		if err := checkCommandRule(tx, r); err != nil {
			return err
		}
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketCommandRules, []byte(r.ID), b); err != nil {
			return err
		}
		return s.audit.AppendTx(raw, &events.Event{Time: now, Actor: actor, Via: via, Action: action, Object: "command_rule:" + r.ID,
			Detail: fmt.Sprintf("%q: %s /%s/ priority %d", r.Name, r.Action, r.Pattern, r.Priority)})
	})
	return r, err
}

// DeleteCommandRule removes a command rule, with its audit entry in the same write.
func (s *Store) DeleteCommandRule(id, actor, via string) (CommandRule, error) {
	var old CommandRule
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if !decodeKey(tx, bucketCommandRules, []byte(id), &old) {
			return fmt.Errorf("%w: no command rule %q", ErrNotFound, id)
		}
		if err := tx.Delete(bucketCommandRules, []byte(id)); err != nil {
			return err
		}
		return s.audit.AppendTx(raw, &events.Event{Time: s.now().UTC(), Actor: actor, Via: via, Action: "command_rule_remove",
			Object: "command_rule:" + id, Detail: fmt.Sprintf("%q: %s /%s/", old.Name, old.Action, old.Pattern)})
	})
	return old, err
}

func dropGroupFromCommandRules(tx kv.Tx, id string) error {
	for _, r := range commandRules(tx) {
		if !slices.Contains(r.Machines.Groups, id) {
			continue
		}
		r.Machines.Groups = slices.DeleteFunc(r.Machines.Groups, func(g string) bool { return g == id })
		if r.Machines.Empty() { // it selected that group alone: it applied to fewer machines than all
			r.Disabled = true
		}
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketCommandRules, []byte(r.ID), b); err != nil {
			return err
		}
	}
	return nil
}

func dropSubjectFromCommandRules(tx kv.Tx, key string) error {
	for _, r := range commandRules(tx) {
		n := len(r.Subjects)
		r.Subjects = slices.DeleteFunc(r.Subjects, func(s Subject) bool { return s.Key() == key })
		if len(r.Subjects) == n {
			continue
		}
		if len(r.Subjects) == 0 { // it named that subject alone: without it, it would apply to everyone
			r.Disabled = true
		}
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketCommandRules, []byte(r.ID), b); err != nil {
			return err
		}
	}
	return nil
}
