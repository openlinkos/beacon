package vault

import (
	"errors"
	"testing"
)

// TestVaultAdmins: a person named a vault admin, or in a group so named, manages every collection and
// creates collections without being one of Beacon's owners; dropped from the list, they manage only
// what their collections give them. Agents never become admins by their owner's place on the list.
func TestVaultAdmins(t *testing.T) {
	e := newEnv(t)
	c := e.collection("Ops", Member{Kind: MemberPerson, Name: "alice", Permission: PermManage})
	if e.v.Manages(e.bob) {
		t.Fatal("bob manages the vault before being named")
	}
	_, err := e.v.CreateCollection(e.ctx, e.bob, "console", CollectionInput{Name: s("Bob's")})
	if !errors.Is(err, ErrDenied) {
		t.Fatalf("bob creates a collection: %v", err)
	}
	e.v.SetAdmins([]string{"bob"})
	if !e.v.Manages(e.bob) {
		t.Fatal("bob does not manage the vault once named")
	}
	if _, err := e.v.CreateCollection(e.ctx, e.bob, "console", CollectionInput{Name: s("Bob's")}); err != nil {
		t.Fatalf("an admin creates a collection: %v", err)
	}
	if _, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeNote, Name: s("In Ops"), CollectionIDs: &[]string{c.ID}, Content: Content{Notes: s("x")}}); err != nil {
		t.Fatalf("an admin edits a collection they are not in: %v", err)
	}
	e.v.SetAdmins(nil)
	if _, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeNote, Name: s("Again"), CollectionIDs: &[]string{c.ID}, Content: Content{Notes: s("x")}}); err == nil {
		t.Fatal("bob still edits Ops once dropped")
	}
	if e.v.Manages(e.agent) {
		t.Error("an agent without the owner preset manages the vault")
	}
	for _, bad := range [][]string{{"Bob"}, {"group:"}, {"bob smith"}} {
		if CheckAdmins(bad) == nil {
			t.Errorf("%v passed", bad)
		}
	}
	if CheckAdmins([]string{"bob", "group:ops"}) != nil {
		t.Error("a good list refused")
	}
}
