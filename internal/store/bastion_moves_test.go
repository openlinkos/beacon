package store

import (
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// TestCommandRulesDropped: the command rules an earlier version kept are removed when the database
// opens, once, with one audit entry naming each of them; the command records stay as they were.
func TestCommandRulesDropped(t *testing.T) {
	s, path := open(t)
	if err := s.RecordCommand(CommandRecord{Session: "20261130-120000-abcdef-1", Actor: "claude-code", Principal: "token:claude-code", Via: "ssh",
		Kind: "exec", Machine: "box", Command: "rm -rf /", Risk: "blocked", Rule: "no wiping"}); err != nil {
		t.Fatal(err)
	}
	putRaw(t, s, bucketCommandRules, "cr-1", map[string]any{"id": "cr-1", "name": "no wiping", "pattern": `rm\s+-rf\s+/`, "action": "block",
		"priority": 1, "message": "wiping is done by hand", "version": 1})
	putRaw(t, s, bucketCommandRules, "cr-2", map[string]any{"id": "cr-2", "name": "restarts", "pattern": "^systemctl restart", "action": "alert",
		"priority": 2, "disabled": true, "version": 3})
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketMeta, metaCommandRulesDropped) }); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	s, err := reopen(t, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	left := 0
	_ = s.db.View(func(tx kv.Tx) error { left = tx.Count(bucketCommandRules); return nil })
	if left != 0 {
		t.Errorf("%d command rules left", left)
	}
	var entries []AuditEntry
	for _, e := range s.AuditLog(100) {
		if e.Action == "command_rules_remove" {
			entries = append(entries, e)
		}
	}
	if len(entries) != 1 || entries[0].Actor != "beacon" || entries[0].Via != "migration" ||
		!strings.Contains(entries[0].Detail, `cr-1 "no wiping": block /rm\s+-rf\s+// priority 1`) ||
		!strings.Contains(entries[0].Detail, `cr-2 "restarts": alert /^systemctl restart/ priority 2 (disabled)`) ||
		!strings.Contains(entries[0].Detail, "command rules removed (2)") {
		t.Fatalf("the audit entries: %+v", entries)
	}
	recs, total, err := s.CommandRecords(RecordFilter{})
	if err != nil || total != 1 || recs[0].Risk != "blocked" || recs[0].Rule != "no wiping" {
		t.Errorf("the command records: %d %v %+v", total, err, recs)
	}

	// once: a later start removes nothing and records nothing
	_ = s.Close()
	s, err = reopen(t, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	n := 0
	for _, e := range s.AuditLog(100) {
		if e.Action == "command_rules_remove" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d audit entries after a second start", n)
	}
}

// unsimplify makes the database one whose access rules have not been made simple yet.
func unsimplify(t *testing.T, s *Store) {
	t.Helper()
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketMeta, metaAccessRulesSimple) }); err != nil {
		t.Fatal(err)
	}
}

// migrationEntries are the audit entries of the access rules' move, by rule.
func migrationEntries(s *Store) map[string]AuditEntry {
	out := map[string]AuditEntry{}
	for _, e := range s.AuditLog(1000) {
		if e.Action == "access_rule_migrate" && e.Via == "migration" {
			out[e.Target] = e
		}
	}
	return out
}

// TestRuleConditionsDropped: a rule an earlier version limited to source networks or times of the week
// loses its conditions once, recorded in the audit log, and reaches from every address at every time
// what it reached from its networks in its windows, so that nobody loses reach; a rule without
// conditions is left as it was.
func TestRuleConditionsDropped(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "oncall")
	invite(t, s, "carol", "oncall")
	if err := s.PutMachine(Machine{Name: "web", Address: "web.example.com:22", User: "beacon"}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketAccessRules, []byte(EveryoneRuleID)) }); err != nil {
		t.Fatal(err)
	}
	putRaw(t, s, bucketAccessRules, "ar-office", map[string]any{"id": "ar-office", "name": "web from the office",
		"subjects": []map[string]any{{"kind": "person", "name": "bob"}}, "machines": map[string]any{"names": []string{"web"}},
		"actions": []string{"shell", "exec"}, "sources": []string{"192.0.2.0/24"}, "version": 1})
	putRaw(t, s, bucketAccessRules, "ar-hours", map[string]any{"id": "ar-hours", "name": "web in working hours",
		"subjects": []map[string]any{{"kind": "person", "name": "carol"}}, "machines": map[string]any{"names": []string{"web"}},
		"actions": []string{"shell"}, "windows": []map[string]any{{"days": []int{1, 2, 3, 4, 5}, "from": "09:00", "until": "18:00"}},
		"time_zone": "Asia/Shanghai", "version": 2})
	unsimplify(t, s)
	if err := s.SimplifyAccessRules(); err != nil {
		t.Fatal(err)
	}
	*now = time.Date(2026, 11, 8, 3, 0, 0, 0, time.UTC) // a Sunday, at night in Shanghai
	for _, who := range []string{"bob", "carol"} {
		p, _ := s.AccountPrincipal(who)
		m, _ := s.Machine("web")
		if !p.Reaches("web") || !p.Allows(m, "beacon", ActionShell) {
			t.Errorf("%s does not reach web from anywhere at any time", who)
		}
	}
	entries := migrationEntries(s)
	if e := entries["rule:ar-office"]; !strings.Contains(e.Detail, "conditions removed (sources 192.0.2.0/24)") || e.Actor != "beacon" {
		t.Errorf("the office rule's entry: %+v", e)
	}
	if e := entries["rule:ar-hours"]; !strings.Contains(e.Detail, "windows days 1,2,3,4,5 09:00-18:00 Asia/Shanghai") {
		t.Errorf("the hours rule's entry: %+v", e)
	}
	var raw string
	_ = s.db.View(func(tx kv.Tx) error { raw = string(tx.Get(bucketAccessRules, []byte("ar-hours"))); return nil })
	if strings.Contains(raw, "windows") || strings.Contains(raw, "time_zone") {
		t.Errorf("the rule keeps its conditions: %s", raw)
	}
	n := len(s.AuditLog(1000))
	if err := s.SimplifyAccessRules(); err != nil || len(s.AuditLog(1000)) != n {
		t.Errorf("a second move: %v, %d entries for %d", err, len(s.AuditLog(1000)), n)
	}
}
