package store

import (
	"strings"
	"testing"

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
