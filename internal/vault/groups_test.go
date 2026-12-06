package vault

import (
	"testing"
	"time"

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

// Many people's reads at once never wait for each other: a vault transaction holds one of the
// database's few read connections, and reads people's groups in it rather than in another. The items
// page alone asks four things at once.
func TestConcurrentReadsDoNotStarveThePool(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.CreateUserGroup(store.UserGroup{Name: "sre", Members: []string{"bob"}}, "alice", nil); err != nil {
		t.Fatal(err)
	}
	e.login(e.bob, "Mail")
	done := make(chan error, 32)
	for i := range cap(done) {
		go func() {
			var err error
			switch i % 4 {
			case 0:
				_, err = e.v.List(e.bob, Filter{})
			case 1:
				_, err = e.v.Folders(e.bob)
			case 2:
				_, err = e.v.Collections(e.bob)
			default:
				_, err = e.v.Grants(e.bob, GrantFilter{})
			}
			done <- err
		}()
	}
	deadline := time.After(20 * time.Second)
	for range cap(done) {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-deadline: // not t.Fatal: closing the database would wait for the stuck reads too
			panic("the vault's reads wait for each other's connections")
		}
	}
}
