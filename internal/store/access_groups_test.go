package store

import (
	"testing"

	"github.com/openlinkos/beacon/internal/kv"
)

// TestGroupSubjects: a rule for a group of people applies to its members, and goes from the rule with the
// group.
func TestGroupSubjects(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "oncall")
	invite(t, s, "carol", "oncall")
	if err := s.PutMachine(Machine{Name: "web", Address: "web.example.com:22", User: "beacon"}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketAccessRules, []byte(EveryoneRuleID)) }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUserGroup(UserGroup{Name: "ops", Members: []string{"bob"}}, "alice", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "ops", Subjects: []Subject{{Kind: SubjectGroup, Name: "ops"}},
		Machines: MachineSelector{All: true}, Actions: []string{ActionShell}}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "nobody", Subjects: []Subject{{Kind: SubjectGroup, Name: "nope"}},
		Machines: MachineSelector{All: true}, Actions: []string{ActionShell}}, 0, "alice", "test", nil); err == nil {
		t.Error("a rule for a group that does not exist")
	}
	bob, _ := s.AccountPrincipal("bob")
	carol, _ := s.AccountPrincipal("carol")
	if !bob.Reaches("web") || carol.Reaches("web") {
		t.Errorf("a member reaches, another does not: %v %v", bob.Reaches("web"), carol.Reaches("web"))
	}
	if _, err := s.DeleteUserGroup("ops", nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range s.AccessRules() {
		if r.Name == "ops" && len(r.Subjects) != 0 {
			t.Errorf("the group stays in the rule: %+v", r.Subjects)
		}
	}
	if bob, _ := s.AccountPrincipal("bob"); bob.Reaches("web") {
		t.Error("a removed group's member still reaches")
	}
}
