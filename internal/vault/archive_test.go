package vault

import (
	"slices"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestArchive: as Bitwarden's archive, a person archives an item to keep it out of their lists, their
// search and their browser extension without trashing it; the archive lists it, and taking it out
// brings it back. The archive is the person's own, as favourites are: another person still sees the
// shared item, it needs only that the person sees the item, and agents are not affected. Each archive
// and unarchive is recorded.
func TestArchive(t *testing.T) {
	e := newEnv(t)
	ops := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermViewWithoutSecrets})
	shared := e.login(e.alice, "Database", ops.ID)
	mine := e.login(e.bob, "Old mail")
	kept := e.login(e.bob, "Mail")
	folder, err := e.v.CreateFolder(e.ctx, e.bob, "console", "Work")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{mine.ID, kept.ID} {
		if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", id, ItemInput{FolderID: &folder.ID, Favourite: b(true)}); err != nil {
			t.Fatal(err)
		}
	}
	names := func(p store.Principal, f Filter) []string {
		t.Helper()
		list, err := e.v.List(p, f)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, it := range list {
			out = append(out, it.Name)
		}
		return out
	}

	// bob archives his own login, and the shared one he may only see
	got, err := e.v.UpdateItem(e.ctx, e.bob, "console", mine.ID, ItemInput{Archived: b(true)})
	if err != nil || got.ArchivedAt.IsZero() || got.Revision != mine.Revision {
		t.Fatalf("archive: %+v %v", got, err)
	}
	res, err := e.v.Bulk(e.ctx, e.bob, "console", BulkInput{Action: BulkArchive, IDs: []string{shared.ID}})
	if err != nil || res[0].Err != nil || res[0].Item.ArchivedAt.IsZero() {
		t.Fatalf("bulk archive: %+v %v", res, err)
	}
	for what, f := range map[string]Filter{"all": {}, "favourites": {Favourite: true}, "folder": {Folder: folder.ID}, "search": {Search: "mail"},
		"collection": {Collection: ops.ID}, "personal": {Collection: "personal"}, "uri": {URI: "https://db.example.com/login"}} {
		if got := names(e.bob, f); slices.Contains(got, "Old mail") || slices.Contains(got, "Database") {
			t.Errorf("%s lists an archived item: %v", what, got)
		}
	}
	if got := names(e.bob, Filter{Archived: true}); !slices.Equal(got, []string{"Database", "Old mail"}) {
		t.Fatalf("the archive: %v", got)
	}
	if got := names(e.bob, Filter{Archived: true, Search: "old"}); !slices.Equal(got, []string{"Old mail"}) {
		t.Fatalf("searching the archive: %v", got)
	}
	if got := names(e.alice, Filter{}); !slices.Contains(got, "Database") {
		t.Fatalf("archived for bob is archived for alice: %v", got)
	}
	if fs, _ := e.v.Folders(e.bob); fs[0].Items != 1 {
		t.Fatalf("a folder counts the archived item: %+v", fs)
	}

	// a browser extension never lists an archived login, even when asked for the archive
	a, _ := e.db.Account("bob")
	secret, _, err := e.db.CreateDeviceSession(a, "Firefox", store.SessionInfo{}, "")
	if err != nil {
		t.Fatal(err)
	}
	device, _, ok := e.db.AuthenticateDevice(secret)
	if !ok {
		t.Fatal("device credential")
	}
	for _, f := range []Filter{{}, {Archived: true}, {URI: "https://db.example.com/"}} {
		if got := names(device, f); slices.Contains(got, "Old mail") || slices.Contains(got, "Database") {
			t.Errorf("the extension lists an archived login (%+v): %v", f, got)
		}
	}

	// trashed, it is in the trash; restored, back in the archive
	if _, err := e.v.Trash(e.ctx, e.bob, "console", mine.ID); err != nil {
		t.Fatal(err)
	}
	if got := names(e.bob, Filter{Trash: true}); !slices.Equal(got, []string{"Old mail"}) {
		t.Fatalf("the trash: %v", got)
	}
	if got := names(e.bob, Filter{Archived: true}); !slices.Equal(got, []string{"Database"}) {
		t.Fatalf("the archive holds a trashed item: %v", got)
	}
	if _, err := e.v.Restore(e.ctx, e.bob, "console", mine.ID); err != nil {
		t.Fatal(err)
	}

	// taken out of the archive, in one go
	res, err = e.v.Bulk(e.ctx, e.bob, "console", BulkInput{Action: BulkUnarchive, IDs: []string{mine.ID, shared.ID}})
	if err != nil || res[0].Err != nil || res[1].Err != nil || !res[0].Item.ArchivedAt.IsZero() {
		t.Fatalf("unarchive: %+v %v", res, err)
	}
	if got := names(e.bob, Filter{}); !slices.Equal(got, []string{"Database", "Mail", "Old mail"}) {
		t.Fatalf("back in the list: %v", got)
	}
	_, err = e.v.UpdateItem(e.ctx, e.carol, "console", shared.ID, ItemInput{Archived: b(true)})
	want(t, err, ErrNotFound, "archive an item one does not see")
	if got := e.audited("vault.item.archive"); len(got) != 2 {
		t.Errorf("archives recorded: %v", got)
	}
	if got := e.audited("vault.item.unarchive"); len(got) != 2 {
		t.Errorf("unarchives recorded: %v", got)
	}
}
