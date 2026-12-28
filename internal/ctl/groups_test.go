package ctl

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestUserGroupsOverTheSocket: the host makes the groups that access rules and collections name, and says who is
// in them.
func TestUserGroupsOverTheSocket(t *testing.T) {
	t.Parallel()
	e, c := onHost(t, "oncall")
	ctx := t.Context()
	if g, err := c.AddUserGroup(ctx, GroupRequest{Name: "dba", Description: "Databases"}); err != nil || g.Name != "dba" || g.Description != "Databases" {
		t.Fatalf("add: %+v %v", g, err)
	}
	if _, err := c.AddUserGroup(ctx, GroupRequest{Name: "dba"}); err == nil {
		t.Error("added twice")
	}
	if g, err := c.SetGroupMembers(ctx, "dba", GroupMembersRequest{Add: []string{"alice", "bob"}}); err != nil || !slices.Equal(g.Members, []string{"alice", "bob"}) {
		t.Errorf("put: %+v %v", g, err)
	}
	if _, err := c.SetGroupMembers(ctx, "dba", GroupMembersRequest{Add: []string{"nobody"}}); err == nil || !strings.Contains(err.Error(), "no person") {
		t.Errorf("putting nobody: %v", err)
	}
	if g, err := c.SetGroupMembers(ctx, "dba", GroupMembersRequest{Remove: []string{"alice"}}); err != nil || !slices.Equal(g.Members, []string{"bob"}) {
		t.Errorf("take: %+v %v", g, err)
	}
	if _, err := c.SetGroupMembers(ctx, "dba", GroupMembersRequest{Remove: []string{"alice"}}); err == nil || !strings.Contains(err.Error(), "not in the group") {
		t.Errorf("taking someone who is not in it: %v", err)
	}
	if list, err := c.UserGroups(ctx); err != nil || len(list) != 1 || !slices.Equal(list[0].Members, []string{"bob"}) {
		t.Errorf("list: %+v %v", list, err)
	}
	if err := c.RemoveUserGroup(ctx, "dba"); err != nil {
		t.Error(err)
	}
	if err := c.RemoveUserGroup(ctx, "dba"); err == nil {
		t.Error("removed twice")
	}
	for _, action := range []string{"group_create", "group_member_add", "group_member_remove", "group_delete"} {
		if !recorded(e, action, "dba", "") {
			t.Errorf("no %s in the audit log", action)
		}
	}
}

// TestLeavingOverTheSocket: the host takes back an invitation, signs someone out, and removes them with their
// agents, but never the last owner.
func TestLeavingOverTheSocket(t *testing.T) {
	t.Parallel()
	e, c := onHost(t, "oncall")
	ctx := t.Context()
	inv, err := c.Invite(ctx, InviteRequest{Role: "viewer"})
	if err != nil {
		t.Fatal(err)
	}
	if l, err := c.WithdrawInvitation(ctx, inv.ID); err != nil || l.ID != inv.ID || !recorded(e, "user_invite_withdraw", inv.ID, "viewer") {
		t.Errorf("withdraw: %+v %v", l, err)
	}
	_, code, _ := strings.Cut(inv.URL, "code=")
	if _, err := e.Bridge.Join(ctx, code, "carol", "", "correct horse battery"); err == nil {
		t.Error("carol joined with an invitation that was withdrawn")
	}

	session, _, err := e.Store.CreateAccountSession(store.Account{Username: "bob"}, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := c.SignOutUser(ctx, "bob"); err != nil || out.Sessions != 1 || !recorded(e, "user_sessions_end", "bob", "1") {
		t.Errorf("sign out: %+v %v", out, err)
	}
	if _, err := e.Store.ConsoleSessionByID(session); err == nil {
		t.Error("bob's session still works")
	}

	made, err := c.AddAgent(ctx, AgentRequest{Name: "bobs", Owner: "bob", TTL: "30d"})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := c.RemoveUser(ctx, "bob"); err != nil || !slices.Equal(out.Agents, []string{"bobs"}) || !recorded(e, "user_delete", "bob", "with agents bobs") {
		t.Errorf("remove: %+v %v", out, err)
	}
	if _, ok := e.Store.Authenticate(made.Secret); ok {
		t.Error("the token of bob's agent still works")
	}
	if _, err := c.RemoveUser(ctx, "alice"); err == nil || !strings.Contains(err.Error(), "without an owner") {
		t.Errorf("removing the last owner: %v", err)
	}
}
