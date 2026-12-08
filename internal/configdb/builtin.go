package configdb

import (
	"errors"
	"fmt"
	"slices"

	"github.com/openlinkos/beacon/internal/catalog"
)

// Beacon's own probe location (config.BuiltinProbe): the settings make it, not the files, so it is in the
// catalogue in force beside the stored locations but never stored, exported or imported with them. The
// gateway, the monitors' judgement, the status pages and the catalogue's metrics see it as any location.

// errBuiltinTaken refuses a stored location with the id of Beacon's own.
var errBuiltinTaken = errors.New("the id is Beacon's own probe location's: give this location another id, or turn Beacon's own probe off in the settings first")

// SetBuiltin makes l Beacon's own probe location, or takes it away (nil), in the catalogue in force at
// once. It is refused while a stored location has l's id (CheckBuiltin).
func (s *Service) SetBuiltin(l *catalog.Location) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	if l != nil {
		if _, stored := cur.entries[entryKey(KindLocation, l.ID)]; stored {
			return fmt.Errorf("location %s: %w", l.ID, errBuiltinTaken)
		}
	}
	s.builtin = l
	st := build(cur.entries, l)
	st.Version = cur.Version
	s.state.Store(st)
	return nil
}

// CheckBuiltin says why Beacon's own probe location cannot become l (nil: go) now: a stored location has
// its id, or monitors name the one it would replace.
func (s *Service) CheckBuiltin(l *catalog.Location) error {
	cur := s.state.Load()
	if l != nil {
		if _, stored := cur.entries[entryKey(KindLocation, l.ID)]; stored {
			return fmt.Errorf("builtin_probe.enabled: location %s: %w", l.ID, errBuiltinTaken)
		}
	}
	if cur.Builtin == "" || (l != nil && l.ID == cur.Builtin) {
		return nil
	}
	var naming []string
	for _, m := range cur.Monitors {
		if slices.Contains(m.Locations, cur.Builtin) {
			naming = append(naming, m.ID)
		}
	}
	if len(naming) > 0 {
		return fmt.Errorf("builtin_probe.enabled: monitors %v are checked from location %s by name; give them other locations first", naming, cur.Builtin)
	}
	return nil
}

// notBuiltin refuses a change of Beacon's own probe location as a stored item.
func (st *State) notBuiltin(kind, key string) error {
	if kind == KindLocation && key != "" && key == st.Builtin {
		return fmt.Errorf("%w: location %s is Beacon's own probe location: change its name and region, or turn it off, in the settings", ErrBadInput, key)
	}
	return nil
}

// stored are the locations of the catalogue in force that are stored: all but Beacon's own.
func (st *State) stored() []catalog.Location {
	return slices.DeleteFunc(slices.Clone(st.Catalog.Locations), func(l catalog.Location) bool { return l.ID == st.Builtin })
}
