package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// User groups (teams of people; store/user_groups.go). Anyone may read them; changing them is people
// management, for whoever holds accounts:write (admin). Joining a group gives what its access rules and
// vault collections give, so an agent adds people to one only within its own (mayFill). Every change is made
// with its audit entry or not at all, and echoed to the alert chat.

// ErrNotMember means the person is not in the group.
var ErrNotMember = errors.New("the person is not in the group")

// GroupChange is what a change to a group sets; nil leaves it.
type GroupChange struct {
	Description *string   `json:"description"`
	Members     *[]string `json:"members"`
	IfVersion   *int64    `json:"if_version"` // the version it was read at (store.CheckVersion)
}

// groupError gives a store error about a group as the bridge's.
func groupError(err error, action, name string) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrUnrecorded):
		return unrecorded(action, name)
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrExists), errors.Is(err, store.ErrConflict),
		errors.Is(err, store.ErrNoSuchPerson), errors.Is(err, ErrNotMember):
		return err
	case errors.Is(err, store.ErrBadGroupName), errors.Is(err, store.ErrBadGroupDescription):
		return fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	return err
}

// UserGroups lists the groups.
func (b *Bridge) UserGroups() []store.UserGroup {
	out := b.d.Store.UserGroups()
	if out == nil {
		out = []store.UserGroup{}
	}
	return out
}

// UserGroup returns one group (store.ErrNotFound when there is none).
func (b *Bridge) UserGroup(name string) (store.UserGroup, error) {
	g, ok := b.d.Store.UserGroup(name)
	if !ok {
		return store.UserGroup{}, fmt.Errorf("%w: no group %q", store.ErrNotFound, name)
	}
	return g, nil
}

// UserGroupsOf names the groups username is in.
func (b *Bridge) UserGroupsOf(username string) []string { return b.d.Store.UserGroupsOf(username) }

func (b *Bridge) mayChangeGroups(who Actor) error { return b.needsAdmin(who, "changing groups") }

// mayFill reports whether who may add people to the group called name: an agent only when it administers,
// since the vault's collections may name the group (store.Principal.Administers), and reaches what the access
// rules that name the group give. A new group is named by nothing, and anyone else is not held to it.
func (b *Bridge) mayFill(who Actor, name string) error {
	p, ok := b.caller(who)
	if !ok || p.Agent == "" {
		return nil
	}
	if err := b.mayTakeOver(who, "adding people to a group there is"); err != nil {
		return err
	}
	return b.givesRules(p, store.Subject{Kind: store.SubjectGroup, Name: name})
}

// CreateUserGroup makes a group.
func (b *Bridge) CreateUserGroup(ctx context.Context, who Actor, name, description string, members []string) (store.UserGroup, error) {
	if err := b.mayChangeGroups(who); err != nil {
		return store.UserGroup{}, err
	}
	name = strings.TrimSpace(name)
	g, err := b.d.Store.CreateUserGroup(store.UserGroup{Name: name, Description: description, Members: members}, who.Name, func(g store.UserGroup) []store.AuditEntry {
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "group_create", Target: g.Name, Detail: membersDetail(g.Members)}}
	})
	if err := groupError(err, "group_create", name); err != nil {
		return store.UserGroup{}, err
	}
	b.echo(ctx, b.t("%s created the group %s via %s", who.Name, g.Name, b.viaName(who.Via)))
	return g, nil
}

// UpdateUserGroup changes a group's description or its members as a whole.
func (b *Bridge) UpdateUserGroup(ctx context.Context, who Actor, name string, ch GroupChange) (store.UserGroup, error) {
	if err := b.mayChangeGroups(who); err != nil {
		return store.UserGroup{}, err
	}
	g, err := b.d.Store.UpdateUserGroup(name, who.Name, func(g *store.UserGroup) error {
		if err := store.CheckVersion(ch.IfVersion, g.Version); err != nil {
			return err
		}
		if ch.Members != nil && slices.ContainsFunc(*ch.Members, func(m string) bool { return !slices.Contains(g.Members, m) }) {
			if err := b.mayFill(who, name); err != nil {
				return err
			}
		}
		if ch.Description != nil {
			g.Description = *ch.Description
		}
		if ch.Members != nil {
			g.Members = slices.Clone(*ch.Members)
		}
		return nil
	}, b.groupRecord(who, "group_update"))
	if err := groupError(err, "group_update", name); err != nil {
		return store.UserGroup{}, err
	}
	b.echo(ctx, b.t("%s changed the group %s via %s", who.Name, g.Name, b.viaName(who.Via)))
	return g, nil
}

// AddGroupMembers adds people to a group; those in it already stay as they are.
func (b *Bridge) AddGroupMembers(ctx context.Context, who Actor, name string, usernames []string) (store.UserGroup, error) {
	if err := b.mayChangeGroups(who); err != nil {
		return store.UserGroup{}, err
	}
	if len(usernames) == 0 {
		return store.UserGroup{}, fmt.Errorf("%w: name at least one person", ErrBadInput)
	}
	g, err := b.d.Store.UpdateUserGroup(name, who.Name, func(g *store.UserGroup) error {
		if err := b.mayFill(who, name); err != nil {
			return err
		}
		g.Members = append(g.Members, usernames...)
		return nil
	}, b.groupRecord(who, "group_member_add"))
	if err := groupError(err, "group_member_add", name); err != nil {
		return store.UserGroup{}, err
	}
	b.echo(ctx, b.t("%s added %s to the group %s via %s", who.Name, strings.Join(usernames, ", "), g.Name, b.viaName(who.Via)))
	return g, nil
}

// RemoveGroupMember takes a person out of a group (ErrNotMember when they are not in it).
func (b *Bridge) RemoveGroupMember(ctx context.Context, who Actor, name, username string) (store.UserGroup, error) {
	if err := b.mayChangeGroups(who); err != nil {
		return store.UserGroup{}, err
	}
	g, err := b.d.Store.UpdateUserGroup(name, who.Name, func(g *store.UserGroup) error {
		i := slices.Index(g.Members, username)
		if i < 0 {
			return fmt.Errorf("%w: %s is not in the group %s", ErrNotMember, username, name)
		}
		g.Members = slices.Delete(g.Members, i, i+1)
		return nil
	}, b.groupRecord(who, "group_member_remove"))
	if err := groupError(err, "group_member_remove", name); err != nil {
		return store.UserGroup{}, err
	}
	b.echo(ctx, b.t("%s removed %s from the group %s via %s", who.Name, username, g.Name, b.viaName(who.Via)))
	return g, nil
}

// DeleteUserGroup deletes a group: what named it no longer reaches anyone through it.
func (b *Bridge) DeleteUserGroup(ctx context.Context, who Actor, name string) error {
	if err := b.mayChangeGroups(who); err != nil {
		return err
	}
	_, err := b.d.Store.DeleteUserGroup(name, func(g store.UserGroup) []store.AuditEntry {
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "group_delete", Target: g.Name, Detail: membersDetail(g.Members)}}
	})
	if err := groupError(err, "group_delete", name); err != nil {
		return err
	}
	b.echo(ctx, b.t("%s deleted the group %s via %s", who.Name, name, b.viaName(who.Via)))
	return nil
}

// groupRecord is the audit entry for a change to a group: what changed, members as before -> after.
func (b *Bridge) groupRecord(who Actor, action string) store.Record[store.UserGroup] {
	return func(before, after store.UserGroup) []store.AuditEntry {
		var detail []string
		if before.Description != after.Description {
			detail = append(detail, "description changed")
		}
		if !slices.Equal(before.Members, after.Members) {
			detail = append(detail, membersDetail(before.Members)+" -> "+membersDetail(after.Members))
		}
		if len(detail) == 0 {
			return nil
		}
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: action, Target: after.Name, Detail: strings.Join(detail, "; ")}}
	}
}

func membersDetail(members []string) string {
	if len(members) == 0 {
		return "members: none"
	}
	return "members: " + strings.Join(members, ", ")
}
