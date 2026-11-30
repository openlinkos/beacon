package vault

import "github.com/openlinkos/beacon/internal/store"

// StoreGroups is people's groups as the store keeps them (Administration › Groups): the vault's
// Groups unless Deps names another. A collection shared with a group reaches its members as they are
// at each request.
type StoreGroups struct{ Store *store.Store }

// GroupsOf names the groups username is in.
func (g StoreGroups) GroupsOf(username string) []string { return g.Store.UserGroupsOf(username) }

// GroupExists reports whether a group of this name exists.
func (g StoreGroups) GroupExists(name string) bool {
	_, ok := g.Store.UserGroup(name)
	return ok
}
