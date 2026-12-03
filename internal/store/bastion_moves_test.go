package store

import (
	"slices"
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
		if !p.Reaches("web") || !p.Allows(m, "beacon") {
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

// TestRuleActionsBecomeUse: the actions an earlier version kept on rules go. A rule that allowed some
// actions on machines lets its subjects use them in every way, so nobody loses what it gave, and the
// widening is in the audit log; one that allowed every action, as a subject's own rule does, changes
// nothing that matters and is not logged; kube becomes using the rule's clusters; a rule with no action
// left (none at all, or only the clipboard's, which went before) is removed, and the log names it. A
// rule written since, without actions, is left alone.
func TestRuleActionsBecomeUse(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "oncall")
	invite(t, s, "carol", "oncall")
	for _, m := range []Machine{
		{Name: "web", Address: "web.example.com:22", User: "deploy", Accounts: []MachineAccount{{Name: "deploy"}, {Name: "root"}}},
		{Name: "db", Address: "db.example.com:22", User: "beacon"},
	} {
		if err := s.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.AddCluster(Cluster{Name: "prod", Server: "https://k8s.example.com", Credential: CredentialToken, Sealed: []byte("sealed")},
		false, "alice", "api", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketAccessRules, []byte(EveryoneRuleID)) }); err != nil {
		t.Fatal(err)
	}
	bob := []map[string]any{{"kind": "person", "name": "bob"}}
	carol := []map[string]any{{"kind": "person", "name": "carol"}}
	every := []string{"shell", "exec", "upload", "download", "forward", "copy", "paste"}
	putRaw(t, s, bucketAccessRules, "ar-read", map[string]any{"id": "ar-read", "name": "web, reading", "subjects": bob,
		"machines": map[string]any{"names": []string{"web"}}, "accounts": []string{"deploy"}, "actions": []string{"download"}, "version": 1})
	putRaw(t, s, bucketAccessRules, "ar-all", map[string]any{"id": "ar-all", "name": "db, everything", "subjects": bob,
		"machines": map[string]any{"names": []string{"db"}}, "actions": every, "version": 1})
	putRaw(t, s, bucketAccessRules, "ar-kube", map[string]any{"id": "ar-kube", "name": "prod", "subjects": carol,
		"clusters": map[string]any{"names": []string{"prod"}}, "actions": []string{"kube"}, "version": 1})
	putRaw(t, s, bucketAccessRules, "ar-none", map[string]any{"id": "ar-none", "name": "nothing at all", "subjects": carol,
		"machines": map[string]any{"names": []string{"db"}}, "actions": []string{}, "version": 1})
	putRaw(t, s, bucketAccessRules, "ar-clip", map[string]any{"id": "ar-clip", "name": "the clipboard alone", "subjects": carol,
		"machines": map[string]any{"names": []string{"web"}}, "actions": []string{"copy", "paste"}, "version": 1})
	putRaw(t, s, bucketAccessRules, "ar-new", map[string]any{"id": "ar-new", "name": "written since", "subjects": carol,
		"machines": map[string]any{"names": []string{"db"}}, "version": 1})

	// what each could do something on before, by machine and account: the clipboard alone was nothing
	before := map[string]map[string][]string{
		"bob":   {"web": {"deploy"}, "db": {"beacon"}},
		"carol": {"db": {"beacon"}},
	}
	unsimplify(t, s)
	if err := s.SimplifyAccessRules(); err != nil {
		t.Fatal(err)
	}

	// nobody lost reach, and what each rule gave it now gives in every way
	for who, reach := range before {
		p, _ := s.AccountPrincipal(who)
		for name, accounts := range reach {
			m, _ := s.Machine(name)
			for _, account := range accounts {
				if !p.Allows(m, account) {
					t.Errorf("%s lost %s as %s", who, name, account)
				}
			}
		}
	}
	web, _ := s.Machine("web")
	bobP, _ := s.AccountPrincipal("bob")
	if !bobP.Allows(web, "deploy") || bobP.Allows(web, "root") {
		t.Errorf("bob's rule for reading web is a use rule as deploy alone: %v", bobP.Grants(web))
	}
	carolP, _ := s.AccountPrincipal("carol")
	prod, _ := s.Cluster("prod")
	if !carolP.CoversCluster(prod) {
		t.Error("kube became using the rule's clusters")
	}
	if carolP.Allows(web, "deploy") {
		t.Error("a rule with the clipboard's actions alone gives web")
	}
	for _, id := range []string{"ar-none", "ar-clip"} {
		if _, ok := s.AccessRule(id); ok {
			t.Errorf("%s, with no action left, is kept", id)
		}
	}
	if r, ok := s.AccessRule("ar-new"); !ok || r.Version != 1 {
		t.Errorf("a rule written since: %+v %v", r, ok)
	}
	var raw string
	_ = s.db.View(func(tx kv.Tx) error { raw = string(tx.Get(bucketAccessRules, []byte("ar-all"))); return nil })
	if strings.Contains(raw, "actions") {
		t.Errorf("a rule keeps its actions: %s", raw)
	}

	entries := migrationEntries(s)
	if e := entries["rule:ar-read"]; !strings.Contains(e.Detail, "actions download became use") {
		t.Errorf("the widened rule's entry: %+v", e)
	}
	if e := entries["rule:ar-none"]; !strings.Contains(e.Detail, `"nothing at all" removed`) {
		t.Errorf("the removed rule's entry: %+v", e)
	}
	if e := entries["rule:ar-clip"]; !strings.Contains(e.Detail, `"the clipboard alone" removed`) || !strings.Contains(e.Detail, "copy,paste") {
		t.Errorf("the clipboard rule's entry: %+v", e)
	}
	for _, id := range []string{"rule:ar-all", "rule:ar-kube", "rule:ar-new"} {
		if e, ok := entries[id]; ok {
			t.Errorf("%s changed nothing that matters, and is logged: %+v", id, e)
		}
	}
}

// TestCriticalGrantsBecomeRules: the critical machines an earlier version named on a person (their own
// rule) become an ordinary rule of theirs, with the same ends, so that they lose nothing, and the audit
// log says so; a rule that selects a critical machine by label now reaches it, and the log names it;
// the rule for everyone takes the name that says what it reaches.
func TestCriticalGrantsBecomeRules(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "operator")
	invite(t, s, "carol", "operator")
	for _, m := range []Machine{
		{Name: "web", Address: "web.example.com:22", User: "beacon", Labels: map[string]string{"env": "prod"}},
		{Name: "vault", Address: "vault.example.com:22", User: "beacon", Labels: map[string]string{"env": "prod"}, Critical: true},
		{Name: "ca", Address: "ca.example.com:22", User: "beacon", Critical: true},
	} {
		if err := s.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	end := now.Add(48 * time.Hour)
	// as the earlier version kept them: the rule for everyone (narrowed to web here), bob's critical
	// machine as his own rule, and carol's rule for production by label, which did not reach vault
	putRaw(t, s, bucketAccessRules, EveryoneRuleID, map[string]any{"id": EveryoneRuleID, "name": "Everyone: machines that are not critical",
		"subjects": []map[string]any{{"kind": "everyone"}}, "machines": map[string]any{"names": []string{"web"}}, "actions": []string{"shell"},
		"version": 1, "created_by": "beacon"})
	putRaw(t, s, bucketAccessRules, "direct:user:bob", map[string]any{"id": "direct:user:bob", "name": "person bob: own machine access", "origin": "user:bob",
		"subjects": []map[string]any{{"kind": "person", "name": "bob"}}, "machines": map[string]any{"names": []string{"ca"}},
		"machine_until": map[string]time.Time{"ca": end}, "actions": []string{"shell", "exec", "upload", "download", "forward"}, "version": 1})
	putRaw(t, s, bucketAccessRules, "ar-prod", map[string]any{"id": "ar-prod", "name": "production", "subjects": []map[string]any{{"kind": "person", "name": "carol"}},
		"machines": map[string]any{"labels": []map[string]any{{"key": "env", "value": "prod"}}}, "actions": []string{"shell", "exec", "upload", "download", "forward"}, "version": 1})
	unsimplify(t, s)
	if err := s.SimplifyAccessRules(); err != nil {
		t.Fatal(err)
	}

	if _, ok := s.AccessRule("direct:user:bob"); ok {
		t.Error("bob keeps a rule of his own")
	}
	var made AccessRule
	for _, r := range s.AccessRules() {
		if r.Matches("user:bob") && !r.Direct() && slices.Equal(r.Machines.Names, []string{"ca"}) {
			made = r
		}
	}
	if made.ID == "" || !made.MachineUntil["ca"].Equal(end) || made.Origin != "" {
		t.Fatalf("bob's critical machine as an ordinary rule: %+v", made)
	}
	bob, _ := s.AccountPrincipal("bob")
	ca, _ := s.Machine("ca")
	if !bob.Reaches("ca") || !bob.Allows(ca, "beacon") || !bob.Until("ca").Equal(end) {
		t.Errorf("bob lost ca, or its end: %+v", bob.MachineAccess)
	}
	carol, _ := s.AccountPrincipal("carol")
	vault, _ := s.Machine("vault")
	if !carol.Reaches("vault") || !carol.Allows(vault, "beacon") {
		t.Errorf("a label rule does not reach the critical machine it selects: %+v", carol.MachineAccess)
	}
	if r, _ := s.AccessRule(EveryoneRuleID); r.Name != everyoneName {
		t.Errorf("the rule for everyone: %q", r.Name)
	}
	entries := migrationEntries(s)
	if e := entries["rule:"+made.ID]; !strings.Contains(e.Detail, "made from the critical machines named on bob's account") {
		t.Errorf("the entry for bob's rule: %+v", e)
	}
	if e := entries["rule:ar-prod"]; !strings.Contains(e.Detail, "it now reaches the critical machines vault") {
		t.Errorf("the entry for the label rule: %+v", e)
	}
}
