package store

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// TestAccessRuleConditions: a rule limited to source networks gives something only to requests from
// them, and nothing to a request whose address is not known; a rule limited to time windows gives
// something only within them, in its time zone, past midnight too; a rule without conditions is as
// before; an owner is not limited; an agent is limited by its owner's rule's conditions as well as its
// own; and the machine access narrows from an address, so that one with no machine left holds no
// machines:ssh.
func TestAccessRuleConditions(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "oncall")
	for _, m := range []Machine{
		{Name: "web", Address: "web.example.com:22", User: "beacon"},
		{Name: "db", Address: "db.example.com:22", User: "beacon"},
	} {
		if err := s.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketAccessRules, []byte(EveryoneRuleID)) }); err != nil {
		t.Fatal(err)
	}
	machine := func(name string) Machine { m, _ := s.Machine(name); return m }
	bob := func() Principal { p, _ := s.AccountPrincipal("bob"); return p }
	office, home := netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("198.51.100.7")

	// refused: bad networks, windows and zones
	for _, bad := range []AccessRule{
		{Sources: []string{"not-a-network"}},
		{Sources: []string{"fe80::1%eth0"}},
		{Windows: []TimeWindow{{From: "9:00", Until: "18:00"}}},
		{Windows: []TimeWindow{{From: "09:00", Until: "24:00"}}},
		{Windows: []TimeWindow{{Days: []int{7}, From: "09:00", Until: "18:00"}}},
		{Windows: []TimeWindow{{From: "09:00", Until: "18:00"}}, TimeZone: "Mars/Olympus"},
	} {
		bad.Name, bad.Subjects, bad.Machines, bad.Actions = "bad", []Subject{{Kind: SubjectPerson, Name: "bob"}}, MachineSelector{All: true}, []string{ActionShell}
		if _, _, err := s.SaveAccessRule(bad, 0, "alice", "test", nil); !errors.Is(err, ErrBadRule) {
			t.Errorf("%+v: %v", bad, err)
		}
	}

	_, office1, err := s.SaveAccessRule(AccessRule{Name: "web from the office", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}},
		Machines: MachineSelector{Names: []string{"web"}}, Actions: []string{ActionShell, ActionExec},
		Sources: []string{"192.0.2.10/24", "2001:db8::1", "192.0.2.0/24"}}, 0, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(office1.Sources, ",") != "192.0.2.0/24,2001:db8::1/128" {
		t.Errorf("sources are kept masked, sorted and once: %v", office1.Sources)
	}
	if !strings.Contains(RuleSummary(office1), "sources 192.0.2.0/24,2001:db8::1/128") {
		t.Errorf("the audit log's summary: %s", RuleSummary(office1))
	}
	p := bob()
	switch {
	case p.Allows(machine("web"), "beacon", ActionShell):
		t.Error("a rule limited to addresses allows a request whose address is not known")
	case !p.Reaches("web"):
		t.Error("before its address is known, the machine access counts the rule (listing what it would reach)")
	case !p.From(office).Allows(machine("web"), "beacon", ActionShell):
		t.Error("from the office")
	case !p.From(netip.MustParseAddr("::ffff:192.0.2.99")).Allows(machine("web"), "beacon", ActionShell):
		t.Error("an IPv4 address mapped into IPv6")
	case !p.From(netip.MustParseAddr("2001:db8::1")).Allows(machine("web"), "beacon", ActionExec):
		t.Error("from the one IPv6 address")
	case p.From(home).Allows(machine("web"), "beacon", ActionShell) || p.From(home).Reaches("web"):
		t.Error("from home")
	case p.From(home).Has("machines:ssh"):
		t.Error("from where no rule gives a machine, machines:ssh goes")
	case !p.AnyAddress().Allows(machine("web"), "beacon", ActionShell):
		t.Error("showing what a subject reaches counts the rule")
	}
	if got := p.From(office).Address(); got != office {
		t.Errorf("the address kept: %v", got)
	}

	// time windows: weekdays 09:00 to 18:00 in Shanghai, and Friday night past midnight
	_, _, err = s.SaveAccessRule(AccessRule{Name: "db in working hours", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}},
		Machines: MachineSelector{Names: []string{"db"}}, Actions: []string{ActionShell},
		Windows:  []TimeWindow{{Days: []int{5, 1, 2, 3, 4, 3}, From: "09:00", Until: "18:00"}, {Days: []int{5}, From: "22:00", Until: "02:00"}},
		TimeZone: "Asia/Shanghai"}, 0, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	for _, c := range []struct {
		at   string
		want bool
	}{
		{"2026-12-02 09:00", true},  // Wednesday, at the start
		{"2026-12-02 17:59", true},  // Wednesday, just before the end
		{"2026-12-02 18:00", false}, // at the end
		{"2026-12-02 08:59", false},
		{"2026-12-05 10:00", false}, // Saturday
		{"2026-12-04 23:30", true},  // Friday night
		{"2026-12-05 01:59", true},  // past midnight into Saturday
		{"2026-12-05 02:00", false},
		{"2026-12-03 23:30", false}, // Thursday night
	} {
		at, _ := time.ParseInLocation("2006-01-02 15:04", c.at, shanghai)
		*now = at.UTC()
		if got := bob().From(office).Allows(machine("db"), "beacon", ActionShell); got != c.want {
			t.Errorf("at %s Shanghai: %v, want %v", c.at, got, c.want)
		}
		if got := bob().Reaches("db"); got != c.want {
			t.Errorf("at %s Shanghai the machine access: %v, want %v", c.at, got, c.want)
		}
	}

	// an agent: its owner's rule's conditions bound it too
	if _, err := s.CreateAgent(Agent{Name: "helper", Owner: "bob", Preset: "oncall", MachineAccess: AllAccess()}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateAgentToken("helper", 30*24*time.Hour, "bob"); err != nil {
		t.Fatal(err)
	}
	agent, _ := s.AgentPrincipal("helper")
	if !agent.From(office).Allows(machine("web"), "beacon", ActionExec) || agent.From(home).Allows(machine("web"), "beacon", ActionExec) {
		t.Error("an agent from its owner's networks only")
	}

	// an owner is not limited
	alice, _ := s.AccountPrincipal("alice")
	if !alice.From(home).Allows(machine("web"), "beacon", ActionShell) {
		t.Error("an owner reaches every machine, conditions or not")
	}

	// a rule without conditions, as before
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "web anywhere", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}},
		Machines: MachineSelector{Names: []string{"web"}}, Actions: []string{ActionDownload}}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if p := bob().From(home); !p.Allows(machine("web"), "beacon", ActionDownload) || p.Allows(machine("web"), "beacon", ActionShell) {
		t.Error("from home: the unconditioned rule's download, not the office rule's shell")
	}
}

// TestClipboardActionsAdded: a database from before the copy and paste actions gives them, once, to every
// rule that allows a shell, so that nobody's terminal loses copying and pasting; a rule without a shell
// does not get them, and a rule changed afterwards keeps what it was given.
func TestClipboardActionsAdded(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "oncall")
	put := func(r AccessRule) {
		t.Helper()
		putRaw(t, s, bucketAccessRules, r.ID, r)
	}
	put(AccessRule{ID: "ar-shell", Name: "shell", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}}, Machines: MachineSelector{All: true},
		Actions: []string{ActionShell, ActionExec}, Version: 1})
	put(AccessRule{ID: "ar-exec", Name: "exec", Subjects: []Subject{{Kind: SubjectPerson, Name: "bob"}}, Machines: MachineSelector{All: true},
		Actions: []string{ActionExec}, Version: 1})
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketMeta, metaClipboardActions) }); err != nil {
		t.Fatal(err)
	}
	if err := s.addClipboardActions(); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.AccessRule("ar-shell"); strings.Join(r.Actions, ",") != "shell,exec,copy,paste" {
		t.Errorf("a rule with a shell: %v", r.Actions)
	}
	if r, _ := s.AccessRule("ar-exec"); strings.Join(r.Actions, ",") != "exec" {
		t.Errorf("a rule without a shell: %v", r.Actions)
	}
	r, _ := s.AccessRule("ar-shell")
	r.Actions = []string{ActionShell}
	if _, _, err := s.SaveAccessRule(r, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.addClipboardActions(); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.AccessRule("ar-shell"); strings.Join(r.Actions, ",") != "shell" {
		t.Errorf("once only: %v", r.Actions)
	}
}

func TestParseTimeWindow(t *testing.T) {
	for in, want := range map[string]string{
		"09:00-18:00":           "every day 09:00-18:00",
		"mon-fri 09:00-18:00":   "mon,tue,wed,thu,fri 09:00-18:00",
		"Sat,Sun 10:00-14:00":   "sun,sat 10:00-14:00",
		"fri-mon 22:00-06:00":   "sun,mon,fri,sat 22:00-06:00",
		"sun-sat 00:00-00:00":   "every day 00:00-00:00",
		"mon,wed-thu 8:00-9:00": "",
		"someday 09:00-18:00":   "",
		"mon 09:00":             "",
	} {
		w, err := ParseTimeWindow(in)
		got := ""
		if err == nil {
			got = w.String()
		}
		if got != want {
			t.Errorf("%q: %q (%v), want %q", in, got, err, want)
		}
	}
}
