package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/openlinkos/beacon/internal/kv"
)

// Favourite machines are a person's own: the machines they star come first in the console's machine
// list and terminal tree. A star is a preference, like the console's language: it gives no access, and
// a machine starred and then removed is simply left out.

var bucketFavouriteMachines = []byte("favourite_machines")

// ErrTooManyFavourites is a star past MaxFavouriteMachines.
var ErrTooManyFavourites = errors.New("too many favourite machines")

// MaxFavouriteMachines is how many machines one person may star.
const MaxFavouriteMachines = 500

func favourites(tx kv.Tx, username string) []string {
	var out []string
	if v := tx.Get(bucketFavouriteMachines, []byte(username)); v != nil {
		_ = json.Unmarshal(v, &out)
	}
	return out
}

// FavouriteMachines lists the machines username starred that still exist, by name.
func (s *Store) FavouriteMachines(username string) []string {
	out := []string{}
	_ = s.db.View(func(tx kv.Tx) error {
		for _, m := range favourites(tx, username) {
			if tx.Get(bucketMachines, []byte(m)) != nil {
				out = append(out, m)
			}
		}
		return nil
	})
	return out
}

// SetFavouriteMachine stars machine for username (on) or takes the star away, and returns the machines
// starred now. Starring takes a machine that exists.
func (s *Store) SetFavouriteMachine(username, machine string, on bool) ([]string, error) {
	err := s.db.Update(func(tx kv.Tx) error {
		if _, ok := getAccount(tx, username); !ok {
			return fmt.Errorf("%w: no person %q", ErrNotFound, username)
		}
		list := slices.DeleteFunc(favourites(tx, username), func(m string) bool {
			return m == machine || tx.Get(bucketMachines, []byte(m)) == nil // and forget the machines that went
		})
		if on {
			if tx.Get(bucketMachines, []byte(machine)) == nil {
				return fmt.Errorf("%w: no machine %q", ErrNotFound, machine)
			}
			if len(list) >= MaxFavouriteMachines {
				return fmt.Errorf("%w: at most %d", ErrTooManyFavourites, MaxFavouriteMachines)
			}
			list = append(list, machine)
		}
		slices.Sort(list)
		if len(list) == 0 {
			return tx.Delete(bucketFavouriteMachines, []byte(username))
		}
		b, err := json.Marshal(list)
		if err != nil {
			return err
		}
		return tx.Put(bucketFavouriteMachines, []byte(username), b)
	})
	if err != nil {
		return nil, err
	}
	return s.FavouriteMachines(username), nil
}
