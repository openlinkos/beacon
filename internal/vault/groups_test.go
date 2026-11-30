package vault

import (
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// A collection shared with a group of Administration › Groups reaches its members as they are.
func TestStoreGroupsReachCollections(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.CreateUserGroup(store.UserGroup{Name: "sre", Members: []string{"carol"}}, "alice", nil); err != nil {
		t.Fatal(err)
	}
	c := e.collection("SRE", Member{Kind: MemberGroup, Name: "sre", Permission: PermView})
	it := e.login(e.alice, "Pager", c.ID)
	if got, err := e.v.Get(e.carol, it.ID); err != nil || got.Permission != PermView {
		t.Fatalf("a group's member: %+v %v", got, err)
	}
	if _, err := e.db.UpdateUserGroup("sre", "alice", func(g *store.UserGroup) error { g.Members = nil; return nil }, nil); err != nil {
		t.Fatal(err)
	}
	_, err := e.v.Get(e.carol, it.ID)
	want(t, err, ErrNotFound, "after leaving the group")
	_, err = e.v.CreateCollection(e.ctx, e.alice, "console", CollectionInput{Name: s("x"), Members: &[]Member{{Kind: MemberGroup, Name: "nobody", Permission: PermView}}})
	want(t, err, ErrInput, "an unknown group")
}
