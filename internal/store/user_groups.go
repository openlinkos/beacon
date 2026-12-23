package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/kv"
)

// User groups are teams of people: a name, what the team is, and its members by username. Whatever
// gives access to a team (access rules, shared vault collections) names the group, and reaches its
// members as they are at the time. A group's name never changes, so that what names it keeps meaning
// it. Members are people with accounts: whoever is removed leaves every group with their account
// (leaveGroups), and a username that names nobody is left out when the groups are read.

var bucketUserGroups = []byte("user_groups")

// UserGroup is a team of people.
type UserGroup struct {
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Members     []string  `json:"members"` // usernames, sorted
	Created     time.Time `json:"created"`
	CreatedBy   string    `json:"created_by,omitempty"`
	Updated     time.Time `json:"updated"`
	UpdatedBy   string    `json:"updated_by,omitempty"`
	Version     int64     `json:"version"` // moves with the description and the members (versions.go)
}

var groupNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

// Errors about groups.
var (
	ErrBadGroupName        = errors.New("a group's name is 2 to 64 lower-case letters, digits, dots, dashes and underscores, starting with a letter or a digit")
	ErrBadGroupDescription = errors.New("a group's description is at most 200 characters, without control characters")
	ErrNoSuchPerson        = errors.New("no person has this username")
)

// ValidGroupName checks a group's name.
func ValidGroupName(name string) error {
	if !groupNameRe.MatchString(name) {
		return ErrBadGroupName
	}
	return nil
}

func getUserGroup(tx kv.ROTx, name string) (UserGroup, bool) {
	var g UserGroup
	v := tx.Get(bucketUserGroups, []byte(name))
	if v == nil || json.Unmarshal(v, &g) != nil {
		return UserGroup{}, false
	}
	g.Members = slices.DeleteFunc(g.Members, func(u string) bool { return tx.Get(bucketAccounts, []byte(u)) == nil })
	if g.Members == nil {
		g.Members = []string{}
	}
	return g, true
}

// UserGroups lists the groups by name.
func (s *Store) UserGroups() []UserGroup {
	var out []UserGroup
	_ = s.db.View(func(tx kv.Tx) error {
		out = userGroups(tx)
		return nil
	})
	return out
}

func userGroups(tx kv.ROTx) []UserGroup {
	var names []string
	tx.Range(bucketUserGroups, kv.Range{}, func(k, _ []byte) bool {
		names = append(names, string(k))
		return true
	})
	var out []UserGroup
	for _, name := range names {
		if g, ok := getUserGroup(tx, name); ok {
			out = append(out, g)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// UserGroup returns the group called name.
func (s *Store) UserGroup(name string) (UserGroup, bool) {
	var g UserGroup
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		g, ok = getUserGroup(tx, name)
		return nil
	})
	return g, ok
}

// UserGroupsOf names the groups username is a member of, sorted.
func (s *Store) UserGroupsOf(username string) []string {
	var out []string
	_ = s.db.View(func(tx kv.Tx) error {
		out = UserGroupsOfIn(tx, username)
		return nil
	})
	return out
}

// UserGroupsOfIn is UserGroupsOf in a transaction the caller already holds, which must not wait for
// another of the database's connections: with every connection held by a reader waiting for one more,
// none would come.
func UserGroupsOfIn(tx kv.ROTx, username string) []string {
	var out []string
	for _, g := range userGroups(tx) {
		if slices.Contains(g.Members, username) {
			out = append(out, g.Name)
		}
	}
	return out
}

// cleanGroup checks a group's description and members in tx: every member a person with an account,
// each once, sorted.
func cleanGroup(tx kv.ROTx, g *UserGroup) error {
	g.Description = strings.TrimSpace(g.Description)
	if utf8.RuneCountInString(g.Description) > 200 || strings.ContainsFunc(g.Description, unicode.IsControl) || !utf8.ValidString(g.Description) {
		return ErrBadGroupDescription
	}
	members := make([]string, 0, len(g.Members))
	for _, u := range g.Members {
		u = strings.ToLower(strings.TrimSpace(u))
		if tx.Get(bucketAccounts, []byte(u)) == nil {
			return fmt.Errorf("%w: %q", ErrNoSuchPerson, u)
		}
		members = append(members, u)
	}
	slices.Sort(members)
	g.Members = slices.Compact(members)
	return nil
}

func putUserGroup(tx kv.Tx, g UserGroup) error {
	v, err := json.Marshal(g)
	if err != nil {
		return err
	}
	return tx.Put(bucketUserGroups, []byte(g.Name), v)
}

// leaveGroups takes username, whose account goes or is only being made, out of every group: whoever takes
// the username later is in none of them.
func leaveGroups(tx kv.Tx, username string) error {
	var left []UserGroup
	tx.Range(bucketUserGroups, kv.Range{}, func(_, v []byte) bool {
		var g UserGroup
		if json.Unmarshal(v, &g) == nil && slices.Contains(g.Members, username) {
			g.Members = slices.DeleteFunc(g.Members, func(u string) bool { return u == username })
			g.Version++
			left = append(left, g)
		}
		return true
	})
	for _, g := range left {
		if err := putUserGroup(tx, g); err != nil {
			return err
		}
	}
	return nil
}

// CreateUserGroup makes the group g, by whom, writing what record gives in the same transaction:
// ErrExists when the name is taken.
func (s *Store) CreateUserGroup(g UserGroup, by string, record func(UserGroup) []AuditEntry) (UserGroup, error) {
	if err := ValidGroupName(g.Name); err != nil {
		return UserGroup{}, err
	}
	now := s.now().UTC()
	g.Created, g.CreatedBy, g.Updated, g.UpdatedBy, g.Version = now, by, now, by, 1
	if _, taken := s.UserGroup(g.Name); taken { // before anything is taken out under the name: it is another's
		return UserGroup{}, ErrExists
	}
	f, err := s.forgetNames(true, Name{NameGroup, g.Name})
	if err != nil {
		return UserGroup{}, err
	}
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if tx.Get(bucketUserGroups, []byte(g.Name)) != nil {
			return ErrExists
		}
		left, err := f.in(tx, raw) // where a group before it had the name
		if err != nil {
			return err
		}
		if err := s.appendRecords(raw, leftBehind(g.Name, left)); err != nil {
			return err
		}
		if err := cleanGroup(tx, &g); err != nil {
			return err
		}
		if err := putUserGroup(tx, g); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(g))
		}
		return nil
	})
	f.done(err == nil)
	if err != nil {
		return UserGroup{}, err
	}
	return g, nil
}

// UpdateUserGroup changes the group called name with change, which cannot rename it, by whom, writing
// what record gives (before, after) in the same transaction: ErrNotFound when there is none.
func (s *Store) UpdateUserGroup(name, by string, change func(*UserGroup) error, record Record[UserGroup]) (UserGroup, error) {
	var out UserGroup
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		before, ok := getUserGroup(tx, name)
		if !ok {
			return ErrNotFound
		}
		g := before
		g.Members = slices.Clone(before.Members)
		if err := change(&g); err != nil {
			return err
		}
		g.Name, g.Created, g.CreatedBy, g.Version = before.Name, before.Created, before.CreatedBy, before.Version
		if err := cleanGroup(tx, &g); err != nil {
			return err
		}
		if g.Description != before.Description || !slices.Equal(g.Members, before.Members) {
			g.Version++
		}
		g.Updated, g.UpdatedBy = s.now().UTC(), by
		if err := putUserGroup(tx, g); err != nil {
			return err
		}
		out = g
		if record != nil {
			return s.appendRecords(raw, record(before, g))
		}
		return nil
	})
	if err != nil {
		return UserGroup{}, err
	}
	return out, nil
}

// DeleteUserGroup deletes the group called name, writing what record gives in the same transaction:
// ErrNotFound when there is none.
func (s *Store) DeleteUserGroup(name string, record func(UserGroup) []AuditEntry) (UserGroup, error) {
	if _, ok := s.UserGroup(name); !ok {
		return UserGroup{}, ErrNotFound
	}
	f, err := s.forgetNames(false, Name{NameGroup, name})
	if err != nil {
		return UserGroup{}, err
	}
	var out UserGroup
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		g, ok := getUserGroup(tx, name)
		if !ok {
			return ErrNotFound
		}
		out = g
		words, err := f.in(tx, raw) // its place in access rules and collections
		if err != nil {
			return err
		}
		if err := tx.Delete(bucketUserGroups, []byte(name)); err != nil {
			return err
		}
		var entries []AuditEntry
		if record != nil {
			entries = record(g)
		}
		by := AuditEntry{Actor: "beacon", Via: "system"}
		if len(entries) > 0 {
			by = entries[0]
		}
		return s.appendRecords(raw, append(entries, Forgot(by, name, words)...))
	})
	f.done(err == nil)
	if err != nil {
		return UserGroup{}, err
	}
	return out, nil
}
