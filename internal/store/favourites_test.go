package store

import (
	"errors"
	"slices"
	"testing"
)

// TestFavouriteMachinesStore: a person's stars are theirs alone, kept by name, sorted, once each; a
// machine that does not exist cannot be starred, and one removed drops out of the list.
func TestFavouriteMachinesStore(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "oncall")
	for _, m := range []Machine{{Name: "web", Address: "web.example.com:22", User: "beacon"}, {Name: "db", Address: "db.example.com:22", User: "beacon"}} {
		if err := s.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []string{"web", "db", "web"} {
		if _, err := s.SetFavouriteMachine("alice", m, true); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.FavouriteMachines("alice"); !slices.Equal(got, []string{"db", "web"}) {
		t.Errorf("alice's favourites: %v", got)
	}
	if got := s.FavouriteMachines("bob"); len(got) != 0 {
		t.Errorf("bob's are his own: %v", got)
	}
	if _, err := s.SetFavouriteMachine("alice", "nothing", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("a machine that does not exist: %v", err)
	}
	if _, err := s.SetFavouriteMachine("nobody", "web", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("a person who does not exist: %v", err)
	}
	if err := s.DeleteMachine("db"); err != nil {
		t.Fatal(err)
	}
	if got := s.FavouriteMachines("alice"); !slices.Equal(got, []string{"web"}) {
		t.Errorf("a removed machine drops out: %v", got)
	}
	if got, err := s.SetFavouriteMachine("alice", "web", false); err != nil || len(got) != 0 {
		t.Errorf("taking the star away: %v %v", got, err)
	}
}
