package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/targets"
)

// The collection configuration of the machines' collectors: the default, and an override for a machine
// group or for a machine, each the whole configuration. The narrowest wins: the machine's own; else that of
// the machine's group, or of the nearest group above it, that has one (of several groups, the deepest, and
// of those as deep the first by ID); else the default, which is targets.DefaultCollection until someone
// sets another. Every change is kept with its version, the latest keepCollectionChanges of them.
var (
	bucketCollection        = []byte("collection")
	bucketCollectionChanges = []byte("collection_changes")
)

const keepCollectionChanges = 1000

// The scopes of a collection configuration.
const (
	CollectionDefault = "default"
	CollectionGroup   = "group"
	CollectionMachine = "machine"
)

// CollectionChange is one change to the collection configuration: the default's, a group's override or a
// machine's (Name its ID or name). Before is absent for an override that was not there, After for one removed.
type CollectionChange struct {
	Version int64               `json:"version"`
	Time    time.Time           `json:"time"`
	Actor   string              `json:"actor"`
	Via     string              `json:"via"`
	Scope   string              `json:"scope"`
	Name    string              `json:"name,omitempty"`
	Before  *targets.Collection `json:"before,omitempty"`
	After   *targets.Collection `json:"after,omitempty"`
}

func collectionKey(scope, name string) []byte {
	if scope == CollectionDefault {
		return []byte(CollectionDefault)
	}
	return []byte(scope + "/" + name)
}

func collectionIn(tx kv.Tx, scope, name string) *targets.Collection {
	raw := tx.Get(bucketCollection, collectionKey(scope, name))
	if raw == nil {
		return nil
	}
	var c targets.Collection
	if json.Unmarshal(raw, &c) != nil {
		return nil
	}
	c = c.Filled()
	return &c
}

// Collection is the configuration set for a scope: the default's (the built-in one until it is set), or the
// override of a group or a machine, nil when it has none.
func (s *Store) Collection(scope, name string) *targets.Collection {
	var out *targets.Collection
	_ = s.db.View(func(tx kv.Tx) error {
		out = collectionIn(tx, scope, name)
		return nil
	})
	if out == nil && scope == CollectionDefault {
		d := targets.DefaultCollection()
		out = &d
	}
	return out
}

// SetCollection sets the configuration of a scope, or with nil removes an override (the default goes back
// to the built-in one), and keeps the change. One that changes nothing is not kept: its version is 0.
func (s *Store) SetCollection(scope, name string, c *targets.Collection, actor, via string) (CollectionChange, error) {
	ch := CollectionChange{Time: s.now().UTC(), Actor: actor, Via: via, Scope: scope, Name: name}
	if scope == CollectionDefault {
		ch.Name = ""
	}
	err := s.db.Update(func(tx kv.Tx) error {
		switch scope {
		case CollectionDefault:
		case CollectionGroup:
			if tx.Get(bucketMachineGroups, []byte(name)) == nil {
				return fmt.Errorf("%w: no machine group %q", ErrNotFound, name)
			}
		case CollectionMachine:
			if _, err := machineIn(tx, name); err != nil {
				return err
			}
		default:
			return fmt.Errorf("no collection scope %q", scope)
		}
		key := collectionKey(scope, name)
		ch.Before, ch.After, ch.Version = collectionIn(tx, scope, name), nil, 0
		var next []byte
		if c != nil {
			filled := c.Filled()
			ch.After = &filled
			b, err := json.Marshal(filled)
			if err != nil {
				return err
			}
			next = b
		}
		was, _ := json.Marshal(ch.Before)
		if ch.Before == nil && next == nil || ch.Before != nil && bytes.Equal(was, next) {
			return nil
		}
		if next == nil {
			if err := tx.Delete(bucketCollection, key); err != nil {
				return err
			}
		} else if err := tx.Put(bucketCollection, key, next); err != nil {
			return err
		}
		seq, err := tx.NextSequence(bucketCollectionChanges)
		if err != nil {
			return err
		}
		ch.Version = int64(seq)
		b, err := json.Marshal(ch)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketCollectionChanges, versionKey(ch.Version), b); err != nil {
			return err
		}
		if old := ch.Version - keepCollectionChanges; old > 0 {
			return tx.Delete(bucketCollectionChanges, versionKey(old))
		}
		return nil
	})
	return ch, err
}

// CollectionChanges are the changes to the configuration of a scope, the newest first, at most limit.
func (s *Store) CollectionChanges(scope, name string, limit int) []CollectionChange {
	out := []CollectionChange{}
	if scope == CollectionDefault {
		name = ""
	}
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketCollectionChanges, kv.Range{Reverse: true}, func(_, v []byte) bool {
			var ch CollectionChange
			if json.Unmarshal(v, &ch) == nil && ch.Scope == scope && ch.Name == name {
				out = append(out, ch)
			}
			return len(out) < limit
		})
		return nil
	})
	return out
}

// CollectionInForce is the collection configuration in force for a machine, and where it comes from:
// Scope machine, group (Name the group's ID) or default.
type CollectionInForce struct {
	Collection targets.Collection `json:"collection"`
	Scope      string             `json:"scope"`
	Name       string             `json:"name,omitempty"`
}

// CollectionFor is the configuration in force for the machine called name; for a name that is no machine,
// the default.
func (s *Store) CollectionFor(name string) CollectionInForce {
	var out CollectionInForce
	_ = s.db.View(func(tx kv.Tx) error {
		out = collectionFor(tx, name, nil)
		return nil
	})
	return out
}

// CollectionsInForce is CollectionFor for every machine, by name, read at once.
func (s *Store) CollectionsInForce() map[string]CollectionInForce {
	out := map[string]CollectionInForce{}
	_ = s.db.View(func(tx kv.Tx) error {
		groups := machineGroups(tx)
		tx.Range(bucketMachines, kv.Range{}, func(k, _ []byte) bool {
			out[string(k)] = collectionFor(tx, string(k), groups)
			return true
		})
		return nil
	})
	return out
}

func collectionFor(tx kv.Tx, name string, groups []MachineGroup) CollectionInForce {
	if c := collectionIn(tx, CollectionMachine, name); c != nil {
		return CollectionInForce{Collection: *c, Scope: CollectionMachine, Name: name}
	}
	if m, err := machineIn(tx, name); err == nil && len(m.Groups) > 0 {
		if groups == nil {
			groups = machineGroups(tx)
		}
		parent := map[string]string{}
		for _, g := range groups {
			parent[g.ID] = g.Parent
		}
		depth := func(id string) int {
			n := 0
			for seen := map[string]bool{}; id != "" && !seen[id]; id = parent[id] {
				seen[id] = true
				n++
			}
			return n
		}
		var best *targets.Collection
		bestID, bestDepth := "", 0
		for _, id := range m.Groups {
			for seen := map[string]bool{}; id != "" && !seen[id]; id = parent[id] { // the group, then those above it
				seen[id] = true
				if _, known := parent[id]; !known {
					break
				}
				c := collectionIn(tx, CollectionGroup, id)
				if c == nil {
					continue
				}
				if d := depth(id); best == nil || d > bestDepth || d == bestDepth && strings.Compare(id, bestID) < 0 {
					best, bestID, bestDepth = c, id, d
				}
				break
			}
		}
		if best != nil {
			return CollectionInForce{Collection: *best, Scope: CollectionGroup, Name: bestID}
		}
	}
	if c := collectionIn(tx, CollectionDefault, ""); c != nil {
		return CollectionInForce{Collection: *c, Scope: CollectionDefault}
	}
	return CollectionInForce{Collection: targets.DefaultCollection(), Scope: CollectionDefault}
}

// CollectionForGroup is the configuration in force for a machine that sits in the group id and no other: the
// group's own, or that of the nearest group above it that has one, or the default.
func (s *Store) CollectionForGroup(id string) CollectionInForce {
	out := CollectionInForce{Collection: targets.DefaultCollection(), Scope: CollectionDefault}
	_ = s.db.View(func(tx kv.Tx) error {
		parent := map[string]string{}
		for _, g := range machineGroups(tx) {
			parent[g.ID] = g.Parent
		}
		for seen := map[string]bool{}; id != "" && !seen[id]; id = parent[id] {
			seen[id] = true
			if c := collectionIn(tx, CollectionGroup, id); c != nil {
				out = CollectionInForce{Collection: *c, Scope: CollectionGroup, Name: id}
				return nil
			}
		}
		if c := collectionIn(tx, CollectionDefault, ""); c != nil {
			out.Collection = *c
		}
		return nil
	})
	return out
}
