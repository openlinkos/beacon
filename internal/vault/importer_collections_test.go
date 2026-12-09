package vault

import (
	"slices"
	"strings"
	"testing"
)

// onePuxVaults is a 1PUX's export.data with a login in each of the vaults named.
func onePuxVaults(vaults ...string) string {
	var vs []string
	for i, v := range vaults {
		vs = append(vs, `{"attrs": {"uuid": "v`+itoa(i)+`", "name": "`+v+`", "type": "U"}, "items": [{"uuid": "i`+itoa(i)+`", "state": "active",
			"categoryUuid": "001", "details": {"loginFields": [{"value": "alice", "designation": "username"}, {"value": "Pass-`+itoa(i)+`", "designation": "password"}]},
			"overview": {"title": "Login in `+v+`", "url": "https://`+strings.ToLower(v)+`.example.com"}}]}`)
	}
	return `{"accounts": [{"attrs": {"name": "Alice Example"}, "vaults": [` + strings.Join(vs, ",") + `]}]}`
}

// TestImportOnePasswordVaultsAsCollections: a 1PUX imported into a collection brings each 1Password vault
// into a collection nested under it, made by an owner with its members; one who may not make
// collections uses those there are, and the rest stay in the collection chosen.
func TestImportOnePasswordVaultsAsCollections(t *testing.T) {
	e := newEnv(t)
	team := e.collection("Team", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	in := ImportInput{Format: FormatOnePassword1PUX, Content: onePuxVaults("Private", "Shared"), CollectionID: team.ID}

	pre, err := e.v.Import(e.ctx, e.alice, "console", in, true)
	if err != nil || pre.Total != 2 || !slices.Equal(pre.Collections, []string{"Team/Private", "Team/Shared"}) {
		t.Fatalf("preview: %+v %v", pre, err)
	}
	if cs, _ := e.v.Collections(e.alice); len(cs) != 1 {
		t.Fatalf("a preview made collections: %+v", cs)
	}
	done, err := e.v.Import(e.ctx, e.alice, "console", in, false)
	if err != nil || done.Imported != 2 || !slices.Equal(done.Collections, []string{"Team/Private", "Team/Shared"}) {
		t.Fatalf("import: %+v %v", done, err)
	}
	byName := map[string]CollectionView{}
	for _, c := range must(e.v.Collections(e.bob)) {
		byName[c.Name] = c
	}
	for _, name := range []string{"Team/Private", "Team/Shared"} {
		c, ok := byName[name]
		if !ok || c.Items != 1 || c.Permission != PermEdit || len(c.Members) != 1 || c.Members[0].Name != "bob" {
			t.Fatalf("%s: %+v (bob sees %v)", name, c, byName)
		}
		if !hasAction(e.actions(c.ID), "alice vault.collection.create "+name) {
			t.Errorf("%s: %v", name, e.actions(c.ID))
		}
	}
	if byName["Team"].Items != 0 {
		t.Fatalf("Team holds %d", byName["Team"].Items)
	}

	// bob may not make collections: Team/Private is there for him, Team/Archive stays in Team.
	in.Content = onePuxVaults("Private", "Archive")
	done, err = e.v.Import(e.ctx, e.bob, "console", in, false)
	if err != nil || done.Imported != 2 || !slices.Equal(done.Collections, []string{"Team/Private"}) {
		t.Fatalf("bob: %+v %v", done, err)
	}
	for _, c := range must(e.v.Collections(e.bob)) {
		if c.Name == "Team/Archive" || c.Name == "Team/Private" && c.Items != 2 || c.Name == "Team" && c.Items != 1 {
			t.Errorf("after bob's import: %+v", c)
		}
	}

	// Into one's own vault, the vaults change nothing.
	done, err = e.v.Import(e.ctx, e.alice, "console", ImportInput{Format: FormatOnePassword1PUX, Content: onePuxVaults("Private")}, false)
	if err != nil || done.Imported != 1 || done.Collections != nil {
		t.Fatalf("own vault: %+v %v", done, err)
	}
}
