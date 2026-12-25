package vault

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// outcome is what a bulk action did to each item, by id: "" when it was done, else the error's kind.
func outcome(t *testing.T, rs []BulkResult) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, r := range rs {
		switch {
		case r.Err == nil:
			out[r.ID] = ""
		case errors.Is(r.Err, ErrNotFound):
			out[r.ID] = "not found"
		case errors.Is(r.Err, ErrDenied):
			out[r.ID] = "denied"
		case errors.Is(r.Err, ErrInput):
			out[r.ID] = "input"
		default:
			t.Fatalf("%s: %v", r.ID, r.Err)
		}
	}
	return out
}

func (e *env) audited(action string) []string {
	var out []string
	for _, a := range e.db.AuditLog(200) {
		if a.Action == action {
			out = append(out, a.Target)
		}
	}
	slices.Sort(out)
	return out
}

func TestBulkChecksEachItemAsAlone(t *testing.T) {
	e := newEnv(t)
	bot := &recordingBot{}
	e.v.UpdateSettings(nil, false, "en", bot)
	ops := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	finance := e.collection("Finance", Member{Kind: MemberPerson, Name: "bob", Permission: PermView})
	mail := e.login(e.bob, "Mail")
	db := e.login(e.alice, "Ops DB", ops.ID)
	ledger := e.login(e.alice, "Ledger", finance.ID)
	hidden := e.login(e.alice, "Alice's own")
	ids := []string{mail.ID, db.ID, ledger.ID, hidden.ID, mail.ID}
	bulk := func(p store.Principal, in BulkInput) map[string]string {
		t.Helper()
		rs, err := e.v.Bulk(e.ctx, p, "console", in)
		if err != nil {
			t.Fatal(err)
		}
		return outcome(t, rs)
	}

	// A folder needs only that the person sees the item; nobody learns of an item they do not see. A
	// name given twice is done once.
	f, err := e.v.CreateFolder(e.ctx, e.bob, "console", "Work")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := e.v.Bulk(e.ctx, e.bob, "console", BulkInput{Action: BulkFolder, IDs: ids, FolderID: &f.ID})
	if err != nil || len(rs) != 4 || rs[0].ID != mail.ID || rs[0].Item == nil || rs[0].Item.FolderID != f.ID {
		t.Fatalf("folder: %+v %v", rs, err)
	}
	if got := outcome(t, rs); got[mail.ID] != "" || got[db.ID] != "" || got[ledger.ID] != "" || got[hidden.ID] != "not found" {
		t.Fatalf("folder: %v", got)
	}
	if list, _ := e.v.List(e.bob, Filter{Folder: f.ID}); len(list) != 3 {
		t.Fatalf("in the folder: %d", len(list))
	}

	// Collections need edit on the item and in each collection it joins or leaves; a personal item added
	// to one is shared from then on, and a shared item stays in at least one.
	got := bulk(e.bob, BulkInput{Action: BulkCollections, IDs: []string{mail.ID, db.ID, ledger.ID}, AddCollectionIDs: []string{ops.ID}})
	if got[mail.ID] != "" || got[db.ID] != "" || got[ledger.ID] != "denied" {
		t.Fatalf("add: %v", got)
	}
	if it, _ := e.v.Get(e.alice, mail.ID); it.Owner != "" || !slices.Equal(it.CollectionIDs, []string{ops.ID}) {
		t.Fatalf("bob's mail is shared in Ops now: %+v", it)
	}
	if got := bulk(e.bob, BulkInput{Action: BulkCollections, IDs: []string{db.ID}, AddCollectionIDs: []string{finance.ID}}); got[db.ID] != "denied" {
		t.Fatalf("adding to a collection bob only views: %v", got)
	}
	if got := bulk(e.bob, BulkInput{Action: BulkCollections, IDs: []string{db.ID}, RemoveCollectionIDs: []string{ops.ID}}); got[db.ID] != "input" {
		t.Fatalf("a shared item left in no collection: %v", got)
	}
	if got := bulk(e.alice, BulkInput{Action: BulkCollections, IDs: []string{db.ID, ledger.ID}, AddCollectionIDs: []string{finance.ID},
		RemoveCollectionIDs: []string{ops.ID}}); got[db.ID] != "" || got[ledger.ID] != "" {
		t.Fatalf("an owner moves them: %v", got)
	}
	if it, _ := e.v.Get(e.alice, db.ID); !slices.Equal(it.CollectionIDs, []string{finance.ID}) {
		t.Fatalf("moved: %v", it.CollectionIDs)
	}
	if updates := e.audited("vault.item.update"); !slices.Equal(updates, slices.Sorted(slices.Values([]string{mail.ID, db.ID}))) {
		t.Fatalf("one change recorded for each item changed, none for one left as it was: %v", updates)
	}

	// The trash needs edit, deleting for good manage; each is recorded per item, and the chat hears one
	// line for the shared items.
	got = bulk(e.bob, BulkInput{Action: BulkTrash, IDs: []string{mail.ID, db.ID}})
	if got[mail.ID] != "" || got[db.ID] != "denied" {
		t.Fatalf("trash: %v", got)
	}
	got = bulk(e.alice, BulkInput{Action: BulkTrash, IDs: []string{db.ID, ledger.ID, mail.ID}})
	if got[db.ID] != "" || got[ledger.ID] != "" || got[mail.ID] != "" {
		t.Fatalf("an owner's trash: %v", got)
	}
	if trashed := e.audited("vault.item.trash"); len(trashed) != 3 {
		t.Fatalf("trashed: %v", trashed)
	}
	lines := bot.lines()
	if last := lines[len(lines)-1]; !strings.Contains(last, "alice performed vault.item.trash on 2 vault items via console: Ops DB, Ledger") {
		t.Fatalf("chat: %q", lines)
	}
	if got := bulk(e.bob, BulkInput{Action: BulkPurge, IDs: []string{mail.ID}}); got[mail.ID] != "denied" {
		t.Fatalf("bob edits Ops but does not manage it: %v", got)
	}
	if got := bulk(e.alice, BulkInput{Action: BulkRestore, IDs: []string{ledger.ID}}); got[ledger.ID] != "" {
		t.Fatalf("restore: %v", got)
	}
	got = bulk(e.alice, BulkInput{Action: BulkPurge, IDs: []string{db.ID, ledger.ID, mail.ID}})
	if got[db.ID] != "" || got[ledger.ID] != "input" || got[mail.ID] != "" {
		t.Fatalf("purge: %v", got)
	}
	if _, err := e.v.Get(e.alice, db.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("purged items are gone")
	}
	if purged := e.audited("vault.item.purge"); len(purged) != 2 {
		t.Fatalf("purged: %v", purged)
	}

	// What the request names as a whole is checked first; what no grant gives an agent is not there for it.
	nowhere := strings.Repeat("0", 32)
	_, err = e.v.Bulk(e.ctx, e.bob, "console", BulkInput{Action: BulkFolder, IDs: []string{ledger.ID}, FolderID: &nowhere})
	want(t, err, ErrNotFound, "an unknown folder")
	_, err = e.v.Bulk(e.ctx, e.bob, "console", BulkInput{Action: BulkCollections, IDs: []string{ledger.ID}, AddCollectionIDs: []string{nowhere}})
	want(t, err, ErrNotFound, "an unknown collection")
	done, err := e.v.Bulk(e.ctx, e.agent, "mcp", BulkInput{Action: BulkTrash, IDs: []string{ledger.ID}})
	if err != nil || len(done) != 1 || !errors.Is(done[0].Err, ErrNotFound) {
		t.Fatalf("an agent without a grant: %+v %v", done, err)
	}
	for what, in := range map[string]BulkInput{
		"no items":          {Action: BulkTrash},
		"too many":          {Action: BulkTrash, IDs: make([]string, MaxBulk+1)},
		"no action":         {IDs: []string{ledger.ID}},
		"no folder":         {Action: BulkFolder, IDs: []string{ledger.ID}},
		"no collections":    {Action: BulkCollections, IDs: []string{ledger.ID}},
		"added and removed": {Action: BulkCollections, IDs: []string{ledger.ID}, AddCollectionIDs: []string{ops.ID}, RemoveCollectionIDs: []string{ops.ID}},
	} {
		_, err := e.v.Bulk(e.ctx, e.alice, "console", in)
		want(t, err, ErrInput, what)
	}
}
