package sshgate

import (
	"context"
	"errors"
	"fmt"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// The collection configuration of the machines' collectors (store/collection.go): the default, and an
// override for a machine group or a machine. Whoever may change machines sets it; a collector takes it with
// its settings, within a minute.

// CollectionView is the collection configuration of a scope. For the default, Override is what is set and
// InForce the same. For a group or a machine, Override is its own (null: it has none) and InForce what a
// collector there is given, with the scope it comes from.
type CollectionView struct {
	Scope    string                  `json:"scope"`
	Name     string                  `json:"name,omitempty"`
	Override *targets.Collection     `json:"override"`
	InForce  store.CollectionInForce `json:"in_force"`
}

// collectionScope checks that the group or the machine of a scope exists.
func (g *Gate) collectionScope(scope, name string) error {
	switch scope {
	case store.CollectionDefault:
	case store.CollectionGroup:
		if _, ok := g.d.Store.MachineGroup(name); !ok {
			return fmt.Errorf("%w %q", ErrNoGroup, name)
		}
	case store.CollectionMachine:
		if _, ok := g.d.Store.Machine(name); !ok {
			return fmt.Errorf("%w called %q", ErrNoMachine, name)
		}
	default:
		return fmt.Errorf("%w: no collection scope %q", ErrBadInput, scope)
	}
	return nil
}

// Collection returns the collection configuration of a scope (store.CollectionDefault, CollectionGroup with
// the group's ID, CollectionMachine with the machine's name).
func (g *Gate) Collection(scope, name string) (CollectionView, error) {
	if g == nil {
		return CollectionView{}, ErrDisabled
	}
	if err := g.collectionScope(scope, name); err != nil {
		return CollectionView{}, err
	}
	v := CollectionView{Scope: scope, Name: name, Override: g.d.Store.Collection(scope, name)}
	switch scope {
	case store.CollectionGroup:
		v.InForce = g.d.Store.CollectionForGroup(name)
	case store.CollectionMachine:
		v.InForce = g.d.Store.CollectionFor(name)
	default:
		v.Name, v.InForce = "", store.CollectionInForce{Collection: *v.Override, Scope: store.CollectionDefault}
	}
	return v, nil
}

// SetCollection sets the collection configuration of a scope; nil removes a group's or a machine's override,
// and puts the default back to the built-in one. It is recorded and told to the chat.
func (g *Gate) SetCollection(ctx context.Context, who Actor, scope, name string, c *targets.Collection) (CollectionView, error) {
	if g == nil {
		return CollectionView{}, ErrDisabled
	}
	if err := g.mayChange(who, machineChange{}); err != nil {
		return CollectionView{}, err
	}
	if err := g.collectionScope(scope, name); err != nil {
		return CollectionView{}, err
	}
	if c != nil {
		if err := c.Check(); err != nil {
			return CollectionView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
		}
	}
	ch, err := g.d.Store.SetCollection(scope, name, c, who.Name, who.Via)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return CollectionView{}, fmt.Errorf("%w: %v", ErrNoMachine, err) //nolint:errorlint // one wrapped error is enough
		}
		return CollectionView{}, err
	}
	if ch.Version > 0 {
		target := scope
		if scope != store.CollectionDefault {
			target += ":" + name
		}
		if c == nil {
			_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "collection_remove", Target: target})
		} else {
			on := 0
			for _, v := range ch.After.Plugins {
				if v {
					on++
				}
			}
			detail := fmt.Sprintf("version %d: every %d s, %d plugins, %d processes, %d watched files", ch.Version, ch.After.IntervalSeconds, on,
				len(ch.After.Processes), len(ch.After.Security.Files))
			_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "collection_set", Target: target, Detail: detail})
		}
		l := g.lang()
		switch {
		case scope == store.CollectionMachine && c == nil:
			g.post(ctx, i18n.T(l, "%s removed the collection configuration of machine %s", who.Name, name))
		case scope == store.CollectionMachine:
			g.post(ctx, i18n.T(l, "%s changed the collection configuration of machine %s", who.Name, name))
		case scope == store.CollectionGroup && c == nil:
			g.post(ctx, i18n.T(l, "%s removed the collection configuration of machine group %s", who.Name, g.groupName(name)))
		case scope == store.CollectionGroup:
			g.post(ctx, i18n.T(l, "%s changed the collection configuration of machine group %s", who.Name, g.groupName(name)))
		case c == nil:
			g.post(ctx, i18n.T(l, "%s reset the default collection configuration", who.Name))
		default:
			g.post(ctx, i18n.T(l, "%s changed the default collection configuration", who.Name))
		}
	}
	return g.Collection(scope, name)
}

func (g *Gate) groupName(id string) string {
	if gr, ok := g.d.Store.MachineGroup(id); ok {
		return gr.Name
	}
	return id
}

// CollectionHistory lists the changes to the collection configuration of a scope, the newest first.
func (g *Gate) CollectionHistory(scope, name string, limit int) ([]store.CollectionChange, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	if err := g.collectionScope(scope, name); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return g.d.Store.CollectionChanges(scope, name, limit), nil
}
