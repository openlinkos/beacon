package vault

import (
	"slices"
	"testing"
)

// TestNestedCollections: a collection named Ops/Databases is nested under Ops, as Bitwarden nests them.
// Filtering by Ops with nested also lists the items of the collections under it that the person sees;
// without nested, only Ops's own. Each keeps its own members: a parent's permission gives nothing in a
// child. Renaming Ops with rename_nested renames the children the person manages, each recorded, and
// leaves the others.
func TestNestedCollections(t *testing.T) {
	e := newEnv(t)
	bobView := Member{Kind: MemberPerson, Name: "bob", Permission: PermView}
	bobManage := Member{Kind: MemberPerson, Name: "bob", Permission: PermManage}
	ops := e.collection("Ops", bobManage)
	dbs := e.collection("Ops/Databases", bobView)
	prod := e.collection("Ops/Web/Prod", bobManage)
	hidden := e.collection("Ops/Secret") // owners only
	other := e.collection("Operations")  // a name that only starts like Ops
	inOps := e.login(e.alice, "Ops runbook", ops.ID)
	inDBs := e.login(e.alice, "Primary database", dbs.ID)
	inProd := e.login(e.alice, "Web server", prod.ID)
	e.login(e.alice, "Hidden", hidden.ID)
	e.login(e.alice, "Elsewhere", other.ID)

	names := func(list []Item) []string {
		out := []string{}
		for _, it := range list {
			out = append(out, it.Name)
		}
		return out
	}
	list, err := e.v.List(e.bob, Filter{Collection: ops.ID})
	if err != nil || !slices.Equal(names(list), []string{inOps.Name}) {
		t.Fatalf("Ops alone: %v %v", names(list), err)
	}
	list, err = e.v.List(e.bob, Filter{Collection: ops.ID, Nested: true})
	if err != nil || !slices.Equal(names(list), []string{inOps.Name, inDBs.Name, inProd.Name}) {
		t.Fatalf("Ops with its nested collections, for bob: %v %v", names(list), err)
	}
	if list, _ := e.v.List(e.alice, Filter{Collection: ops.ID, Nested: true}); len(list) != 4 {
		t.Fatalf("an owner sees every nested collection: %v", names(list))
	}
	if list, _ := e.v.List(e.bob, Filter{Collection: dbs.ID, Nested: true}); !slices.Equal(names(list), []string{inDBs.Name}) {
		t.Fatalf("a leaf: %v", names(list))
	}

	// Manage on Ops gives nothing in Ops/Databases, where bob has view.
	it, err := e.v.Get(e.bob, inDBs.ID)
	if err != nil || it.Permission != PermView {
		t.Fatalf("a child keeps its own permission: %+v %v", it, err)
	}
	_, err = e.v.Trash(e.ctx, e.bob, "console", inDBs.ID)
	want(t, err, ErrDenied, "trash in a child with view")

	// Renaming without rename_nested leaves the children as they are.
	cur, _ := e.v.Collection(e.bob, ops.ID)
	if _, err := e.v.UpdateCollection(e.ctx, e.bob, "console", ops.ID, CollectionInput{Name: s("Ops2"), Revision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.v.Collection(e.bob, prod.ID); c.Name != "Ops/Web/Prod" {
		t.Fatalf("renamed without asking: %s", c.Name)
	}
	cur, _ = e.v.Collection(e.bob, ops.ID)
	if _, err := e.v.UpdateCollection(e.ctx, e.bob, "console", ops.ID, CollectionInput{Name: s("Ops"), Revision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	// With it: bob manages Ops/Web/Prod, so it moves; Ops/Databases (view) and Ops/Secret (unseen) stay.
	cur, _ = e.v.Collection(e.bob, ops.ID)
	if _, err := e.v.UpdateCollection(e.ctx, e.bob, "console", ops.ID, CollectionInput{Name: s("Infra"), RenameNested: true, Revision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	for id, wantName := range map[string]string{ops.ID: "Infra", prod.ID: "Infra/Web/Prod", dbs.ID: "Ops/Databases", hidden.ID: "Ops/Secret", other.ID: "Operations"} {
		if c, _ := e.v.Collection(e.alice, id); c.Name != wantName {
			t.Errorf("after the rename: %s, want %s", c.Name, wantName)
		}
	}
	audited := false
	for _, a := range e.db.AuditLog(100) {
		if a.Action == "vault.collection.update" && a.Target == prod.ID && a.Detail == "Infra/Web/Prod" && a.Actor == "bob" {
			audited = true
		}
	}
	if !audited {
		t.Error("the nested collection's rename is not in the audit log")
	}

	// An owner renames them all.
	cur, _ = e.v.Collection(e.alice, ops.ID)
	if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", ops.ID, CollectionInput{Name: s("Ops"), RenameNested: true, Revision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.v.Collection(e.alice, prod.ID); c.Name != "Ops/Web/Prod" {
		t.Fatalf("an owner's rename: %s", c.Name)
	}
}
