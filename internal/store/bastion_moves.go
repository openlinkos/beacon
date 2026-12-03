package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// The one-time moves that took the bastion's controls out, each done once (a meta key marks it) and in
// the audit log in the same transaction. Beacon records what people and agents do rather than blocking
// it: reach is decided by who may use what (access_rules.go).

// bucketCommandRules held the command rules, which blocked or flagged commands by pattern. They are gone;
// the bucket is kept so that an older database copied in (migrate.go) brings them to be dropped and
// recorded here.
var bucketCommandRules = []byte("command_rules")

var metaCommandRulesDropped = []byte("command_rules_dropped_v1")

// droppedCommandRule is what the audit entry says of a command rule removed.
type droppedCommandRule struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Pattern  string `json:"pattern"`
	Action   string `json:"action"`
	Priority int    `json:"priority"`
	Disabled bool   `json:"disabled,omitempty"`
}

// dropCommandRules removes the command rules, once, with one audit entry naming each rule removed. The
// records of commands they blocked or flagged stay as they were.
func (s *Store) dropCommandRules() error {
	now := s.now().UTC()
	return s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if tx.Get(bucketMeta, metaCommandRulesDropped) != nil {
			return nil
		}
		var keys [][]byte
		var gone []droppedCommandRule
		tx.Range(bucketCommandRules, kv.Range{}, func(k, v []byte) bool {
			keys = append(keys, bytesClone(k))
			var r droppedCommandRule
			if json.Unmarshal(v, &r) != nil {
				r = droppedCommandRule{ID: string(k), Name: "(unreadable)"}
			}
			gone = append(gone, r)
			return true
		})
		for _, k := range keys {
			if err := tx.Delete(bucketCommandRules, k); err != nil {
				return err
			}
		}
		if len(gone) > 0 {
			slices.SortFunc(gone, func(a, b droppedCommandRule) int { return a.Priority - b.Priority })
			words := make([]string, 0, len(gone))
			for _, r := range gone {
				w := fmt.Sprintf("%s %q: %s /%s/ priority %d", r.ID, r.Name, r.Action, r.Pattern, r.Priority)
				if r.Disabled {
					w += " (disabled)"
				}
				words = append(words, w)
			}
			if err := s.audit.AppendTx(raw, &events.Event{Time: now, Actor: "beacon", Via: "migration", Action: "command_rules_remove",
				Object: "command_rules", Detail: fmt.Sprintf("command rules removed (%d): %s", len(gone), strings.Join(words, "; "))}); err != nil {
				return err
			}
		}
		return tx.Put(bucketMeta, metaCommandRulesDropped, []byte(now.Format(time.RFC3339Nano)))
	})
}

// ---- access rules made simple

var metaAccessRulesSimple = []byte("access_rules_simple_v1")

// storedRule is what an earlier version kept on an access rule beyond what a rule has now: the actions
// it allowed (nil: none kept, a rule written since), and its conditions, the source networks and the
// times of the week (in a time zone) outside which it allowed nothing.
type storedRule struct {
	Actions  *[]string     `json:"actions"`
	Sources  []string      `json:"sources"`
	Windows  []storedTimes `json:"windows"`
	TimeZone string        `json:"time_zone"`
}

// machineActions were the actions on machines a rule could allow; kube was the one on clusters.
// Copying and pasting in the console's terminal went before (copy, paste), and count for nothing here.
var machineActions = []string{"shell", "exec", "upload", "download", "forward"}

// actionChanges works out what becoming a use rule does to r, which allowed actions: the selectors it
// allowed nothing on are cleared, each said in changes (gone: nothing is left, and the rule goes), and a
// change says the actions it had on machines when they were fewer than every use of them.
func actionChanges(r *AccessRule, actions []string) (gone bool, changes []string) {
	onMachines := slices.ContainsFunc(actions, func(a string) bool { return slices.Contains(machineActions, a) })
	kube := slices.Contains(actions, "kube")
	if !r.Machines.Empty() && !onMachines {
		r.Machines, r.MachineUntil = MachineSelector{}, nil
		changes = append(changes, "it allowed no action on its machines, and selects none now")
	}
	if !r.Clusters.Empty() && !kube {
		r.Clusters = MachineSelector{}
		changes = append(changes, "it allowed no action on its clusters, and selects none now")
	}
	if r.Machines.Empty() && r.Clusters.Empty() {
		return true, nil
	}
	if !r.Machines.Empty() && slices.ContainsFunc(machineActions, func(a string) bool { return !slices.Contains(actions, a) }) {
		had := slices.DeleteFunc(slices.Clone(actions), func(a string) bool { return a == "kube" })
		changes = append(changes, "actions "+strings.Join(had, ",")+" became use: it now allows every way of using its machines")
	}
	return false, changes
}

// storedTimes is one of a rule's times of the week: on Days (0 Sunday; none, every day), From until
// Until.
type storedTimes struct {
	Days  []int  `json:"days"`
	From  string `json:"from"`
	Until string `json:"until"`
}

// words says the times in a line: 1,2 09:00-18:00, or every day 22:00-06:00.
func (w storedTimes) words() string {
	days := "every day"
	if len(w.Days) > 0 {
		ds := make([]string, 0, len(w.Days))
		for _, d := range w.Days {
			ds = append(ds, strconv.Itoa(d))
		}
		days = "days " + strings.Join(ds, ",")
	}
	return days + " " + w.From + "-" + w.Until
}

// conditionWords says what a stored rule's conditions were, for the audit log; empty without any.
func (o storedRule) conditionWords() string {
	var parts []string
	if len(o.Sources) > 0 {
		parts = append(parts, "sources "+strings.Join(o.Sources, ","))
	}
	if len(o.Windows) > 0 {
		ws := make([]string, 0, len(o.Windows))
		for _, w := range o.Windows {
			ws = append(ws, w.words())
		}
		zone := o.TimeZone
		if zone == "" {
			zone = "UTC"
		}
		parts = append(parts, "windows "+strings.Join(ws, ", ")+" "+zone)
	}
	return strings.Join(parts, "; ")
}

// SimplifyAccessRules moves the access rules an earlier version kept to what a rule is now, once the
// database has rules (MigrateAccessRules), so that nobody loses reach:
//
//   - a rule's actions go, and it lets its subjects use what it selects in every way: a rule that
//     allowed any action on machines uses them, and one that allowed kube uses its clusters; a rule that
//     allowed nothing on what it selected (no action at all) is removed;
//   - its conditions go, and it applies from every address at every time;
//   - the critical machines named on a person's account, which they reached by name alone, become an
//     ordinary rule for that person, with the same ends;
//   - a rule that selects all, or groups or labels, now reaches the critical machines and clusters they
//     select, as any other: the everyone rule Beacon made takes the name that says so.
//
// Each rule whose reach changed, or that was removed or made, is in the audit log (access_rule_migrate),
// in the same transaction. A database moved already is left alone.
func (s *Store) SimplifyAccessRules() error {
	now := s.now().UTC()
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	return s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if tx.Get(bucketMeta, metaAccessRulesSimple) != nil || tx.Get(bucketMeta, metaAccessRules) == nil {
			return nil
		}
		type stored struct {
			rule AccessRule
			old  storedRule
		}
		var rules []stored
		var fail error
		tx.Range(bucketAccessRules, kv.Range{}, func(_, v []byte) bool {
			var x stored
			if fail = json.Unmarshal(v, &x.rule); fail != nil {
				return false
			}
			if fail = json.Unmarshal(v, &x.old); fail != nil {
				return false
			}
			rules = append(rules, x)
			return true
		})
		if fail != nil {
			return fail
		}
		machines, facts := machineFacts(tx)
		cs := clusters(tx)
		var entries []*events.Event
		for _, x := range rules {
			r := x.rule
			var changes []string
			if owner, person := strings.CutPrefix(r.Origin, "user:"); person { // the critical machines named on an account
				if err := tx.Delete(bucketAccessRules, []byte(r.ID)); err != nil {
					return err
				}
				r.ID, r.Origin = newRuleID("ar-"), ""
				r.Name = owner + ": the critical machines named on their account"
				r.Description = "Made from the critical machines named on " + owner + "'s account, which they reached by name alone, when critical machines came to be reached as any other."
				changes = append(changes, "made from the critical machines named on "+owner+"'s account (rule "+directRuleID("user:"+owner)+")")
			}
			if r.ID == EveryoneRuleID && r.Name == "Everyone: machines that are not critical" {
				r.Name, r.Description = everyoneName, everyoneDescription
			}
			if x.old.Actions != nil {
				gone, changed := actionChanges(&r, *x.old.Actions)
				if gone {
					if err := tx.Delete(bucketAccessRules, []byte(r.ID)); err != nil {
						return err
					}
					entries = append(entries, &events.Event{Time: now, Actor: "beacon", Via: "migration", Action: "access_rule_migrate",
						Object: "rule:" + r.ID, Detail: fmt.Sprintf("%q removed: it allowed no action on what it selected (actions: %s)", r.Name,
							strings.Join(*x.old.Actions, ","))})
					continue
				}
				changes = append(changes, changed...)
			}
			if c := x.old.conditionWords(); c != "" {
				changes = append(changes, "conditions removed ("+c+"): it applies from every address at every time")
			}
			changes = append(changes, criticalReach(r, machines, cs, facts, now)...)
			if len(changes) == 0 && x.old.TimeZone == "" && x.old.Actions == nil && r.Name == x.rule.Name {
				continue
			}
			if err := putAccessRule(tx, r); err != nil {
				return err
			}
			if len(changes) > 0 {
				entries = append(entries, &events.Event{Time: now, Actor: "beacon", Via: "migration", Action: "access_rule_migrate",
					Object: "rule:" + r.ID, Detail: fmt.Sprintf("%q: %s; now %s", r.Name, strings.Join(changes, "; "), RuleSummary(r))})
			}
		}
		for _, e := range entries {
			if err := s.audit.AppendTx(raw, e); err != nil {
				return err
			}
		}
		return tx.Put(bucketMeta, metaAccessRulesSimple, []byte(now.Format(time.RFC3339Nano)))
	})
}

// criticalReach says what critical machines and clusters r now reaches that it did not when only a name
// reached one: those it selects by all, groups or labels.
func criticalReach(r AccessRule, machines []Machine, cs []Cluster, f MachineFacts, now time.Time) []string {
	var out []string
	var ms, kc []string
	for _, m := range machines {
		if m.Critical && !slices.Contains(r.Machines.Names, m.Name) && r.Selects(m, f, now) {
			ms = append(ms, m.Name)
		}
	}
	for _, c := range cs {
		if c.Critical && !slices.Contains(r.Clusters.Names, c.Name) && r.SelectsCluster(c, f, now) {
			kc = append(kc, c.Name)
		}
	}
	if len(ms) > 0 {
		out = append(out, "it now reaches the critical machines "+strings.Join(ms, ", ")+", which it selects without naming them")
	}
	if len(kc) > 0 {
		out = append(out, "it now reaches the critical clusters "+strings.Join(kc, ", ")+", which it selects without naming them")
	}
	return out
}
