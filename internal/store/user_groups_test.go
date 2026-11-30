package store

import (
	"errors"
	"slices"
	"testing"

	"github.com/openlinkos/beacon/internal/kv"
)

func TestUserGroups(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "olivia")
	invite(t, s, "victor", "viewer")

	for _, bad := range []string{"", "a", "Ops", "-ops", "ops team", "o/ps"} {
		if _, err := s.CreateUserGroup(UserGroup{Name: bad}, "olivia", nil); !errors.Is(err, ErrBadGroupName) {
			t.Errorf("name %q: %v", bad, err)
		}
	}
	if _, err := s.CreateUserGroup(UserGroup{Name: "ops", Members: []string{"nobody"}}, "olivia", nil); !errors.Is(err, ErrNoSuchPerson) {
		t.Errorf("a member who is nobody: %v", err)
	}
	var recorded []AuditEntry
	g, err := s.CreateUserGroup(UserGroup{Name: "ops", Description: " On call ", Members: []string{"victor", "Olivia", "victor"}}, "olivia",
		func(g UserGroup) []AuditEntry {
			recorded = append(recorded, AuditEntry{Actor: "olivia", Action: "group_create", Target: g.Name})
			return recorded
		})
	if err != nil || g.Description != "On call" || !slices.Equal(g.Members, []string{"olivia", "victor"}) || g.CreatedBy != "olivia" || g.Created.IsZero() {
		t.Fatalf("created: %+v %v", g, err)
	}
	if _, err := s.CreateUserGroup(UserGroup{Name: "ops"}, "olivia", nil); !errors.Is(err, ErrExists) {
		t.Errorf("a taken name: %v", err)
	}
	if _, err := s.CreateUserGroup(UserGroup{Name: "dba", Members: []string{"olivia"}}, "olivia", nil); err != nil {
		t.Fatal(err)
	}
	if got := s.UserGroupsOf("olivia"); !slices.Equal(got, []string{"dba", "ops"}) {
		t.Errorf("olivia's groups: %v", got)
	}
	if got := s.UserGroupsOf("victor"); !slices.Equal(got, []string{"ops"}) {
		t.Errorf("victor's groups: %v", got)
	}

	// A change cannot rename the group, and its members are people.
	g, err = s.UpdateUserGroup("ops", "victor", func(g *UserGroup) error {
		g.Name, g.Members = "renamed", []string{"victor"}
		return nil
	}, nil)
	if err != nil || g.Name != "ops" || !slices.Equal(g.Members, []string{"victor"}) || g.UpdatedBy != "victor" || g.CreatedBy != "olivia" {
		t.Fatalf("updated: %+v %v", g, err)
	}
	if _, err := s.UpdateUserGroup("ops", "olivia", func(g *UserGroup) error { g.Members = append(g.Members, "ghost"); return nil }, nil); !errors.Is(err, ErrNoSuchPerson) {
		t.Errorf("adding nobody: %v", err)
	}
	if _, err := s.UpdateUserGroup("none", "olivia", func(*UserGroup) error { return nil }, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("a group that is not there: %v", err)
	}

	// Someone who no longer has an account drops out of every group.
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Delete(bucketAccounts, []byte("victor")) }); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.UserGroup("ops"); len(g.Members) != 0 {
		t.Errorf("a removed person stays a member: %v", g.Members)
	}
	if got := s.UserGroupsOf("victor"); len(got) != 0 {
		t.Errorf("a removed person's groups: %v", got)
	}

	if _, err := s.DeleteUserGroup("ops", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.UserGroup("ops"); ok {
		t.Error("the deleted group is still there")
	}
	if _, err := s.DeleteUserGroup("ops", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting it again: %v", err)
	}
	if got := s.UserGroups(); len(got) != 1 || got[0].Name != "dba" {
		t.Errorf("groups left: %+v", got)
	}
}
