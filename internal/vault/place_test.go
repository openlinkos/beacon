package vault

import (
	"slices"
	"testing"
	"time"
)

// TestPlaceIsForWhoSeesIt: where an item is kept, and who reads it there, is for a person who sees the item or the
// collections; to another it is as if there were none.
func TestPlaceIsForWhoSeesIt(t *testing.T) {
	e := newEnv(t)
	own := e.login(e.bob, "Bob's own")
	ops := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermViewWithoutSecrets})
	shared := e.login(e.alice, "Shared", ops.ID)
	e.give(e.alice, "duty-agent", ModeRead, GrantInput{CollectionID: ops.ID, Until: e.clock().Add(time.Hour)})

	at, err := e.v.PlaceOf("bob", own.ID)
	if err != nil || at.Name != "Bob's own" || at.Owner != "bob" || !slices.Equal(at.Readers, []string{"bob"}) || at.UpdatedBy == "" {
		t.Errorf("bob's own, for bob: %+v %v", at, err)
	}
	for _, viewer := range []string{"alice", "nobody", ""} {
		at, err := e.v.PlaceOf(viewer, own.ID)
		want(t, err, ErrNotFound, "bob's own item, for "+viewer)
		if at.Name != "" || at.Readers != nil {
			t.Errorf("for %q: %+v", viewer, at)
		}
		_, err = e.v.PlaceIn(viewer, "bob", nil)
		want(t, err, ErrNotFound, "bob's own vault, for "+viewer)
	}

	// who reads it: not bob, who uses it without its secrets, and the agent once its grant lets it read
	at, err = e.v.PlaceOf("bob", shared.ID)
	if err != nil || !slices.Equal(at.Collections, []string{"Ops"}) || slices.Contains(at.Readers, "bob") || !slices.Contains(at.Readers, "alice") || !slices.Contains(at.Readers, e.agent.Name()) {
		t.Errorf("shared, for bob: %+v %v", at, err)
	}
	e.advance(2 * time.Hour)
	if at, _ := e.v.PlaceOf("bob", shared.ID); slices.Contains(at.Readers, e.agent.Name()) {
		t.Errorf("a grant that ended still reads: %v", at.Readers)
	}
	for _, viewer := range []string{"nobody", ""} {
		_, err := e.v.PlaceIn(viewer, "alice", []string{ops.ID})
		want(t, err, ErrNotFound, "a collection, for "+viewer)
	}
	_, err = e.v.PlaceIn("alice", "alice", []string{"no-such"})
	want(t, err, ErrNotFound, "no collection")
}
