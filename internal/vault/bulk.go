package vault

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Acting on several items at once, as Bitwarden's web vault does from its list: filing them in a
// folder, adding them to collections or taking them out, archiving them or taking them out of the
// archive, moving them to the trash, and in the trash restoring them or deleting them for good. Each
// item is checked as the action on it alone checks it, and recorded as that records it; an item that
// may not be changed is reported with the reason, and the others are changed, in one transaction. The
// alert chat hears one line for each kind of change.

// Bulk actions.
const (
	BulkFolder      = "folder"      // FolderID: one of the person's folders, or "" for none
	BulkCollections = "collections" // AddCollectionIDs and RemoveCollectionIDs
	BulkTrash       = "trash"
	BulkRestore     = "restore"
	BulkPurge       = "purge"
	BulkArchive     = "archive" // the person's own, as a favourite is
	BulkUnarchive   = "unarchive"
)

// MaxBulk is the most items one bulk action takes.
const MaxBulk = 1000

// BulkInput is one action on several items.
type BulkInput struct {
	Action              string   `json:"action"`
	IDs                 []string `json:"ids"`
	FolderID            *string  `json:"folder_id,omitempty"`
	AddCollectionIDs    []string `json:"add_collection_ids,omitempty"`
	RemoveCollectionIDs []string `json:"remove_collection_ids,omitempty"`
}

// BulkResult is what a bulk action did to one item: the item as it is now (none once deleted for
// good), or why it is as it was.
type BulkResult struct {
	ID   string
	Item *Item
	Err  error
}

func (in *BulkInput) check() error {
	if len(in.IDs) == 0 || len(in.IDs) > MaxBulk {
		return inputErr("ids names from 1 to 1000 items")
	}
	seen := map[string]bool{}
	in.IDs = slices.DeleteFunc(slices.Clone(in.IDs), func(id string) bool {
		dup := seen[id]
		seen[id] = true
		return dup
	})
	in.AddCollectionIDs = slices.Compact(slices.Sorted(slices.Values(in.AddCollectionIDs)))
	in.RemoveCollectionIDs = slices.Compact(slices.Sorted(slices.Values(in.RemoveCollectionIDs)))
	switch in.Action {
	case BulkFolder:
		if in.FolderID == nil {
			return inputErr("give the folder_id to file the items in, or \"\" for no folder")
		}
	case BulkCollections:
		if len(in.AddCollectionIDs)+len(in.RemoveCollectionIDs) == 0 {
			return inputErr("give add_collection_ids, remove_collection_ids or both")
		}
		if slices.ContainsFunc(in.AddCollectionIDs, func(id string) bool { return slices.Contains(in.RemoveCollectionIDs, id) }) {
			return inputErr("a collection is both added and removed")
		}
	case BulkTrash, BulkRestore, BulkPurge, BulkArchive, BulkUnarchive:
	default:
		return inputErr("the action is folder, collections, archive, unarchive, trash, restore or purge")
	}
	return nil
}

// Bulk does one action on several items of a person's.
func (s *Service) Bulk(ctx context.Context, p store.Principal, via string, in BulkInput) ([]BulkResult, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	var out []BulkResult
	err := s.write(ctx, &p, func(st *state, w who) error {
		if !w.person() {
			return ErrDenied
		}
		if in.FolderID != nil && *in.FolderID != "" && st.tx.Get(personal, folderKey(w.user, *in.FolderID)) == nil {
			return ErrNotFound
		}
		for _, id := range slices.Concat(in.AddCollectionIDs, in.RemoveCollectionIDs) {
			if st.colls[id] == nil {
				return ErrNotFound
			}
		}
		out = make([]BulkResult, 0, len(in.IDs))
		st.batch = map[string][]string{}
		for _, id := range in.IDs {
			r := BulkResult{ID: id}
			var it Item
			var err error
			switch in.Action {
			case BulkFolder:
				it, err = st.file(w, via, id, marks{folder: in.FolderID})
			case BulkArchive, BulkUnarchive:
				archive := in.Action == BulkArchive
				it, err = st.file(w, via, id, marks{archived: &archive})
			case BulkCollections:
				it, err = st.regroup(w, p, via, id, in.AddCollectionIDs, in.RemoveCollectionIDs)
			case BulkTrash, BulkRestore:
				it, err = st.setTrashed(w, via, id, in.Action == BulkTrash)
			case BulkPurge:
				err = st.purge(w, via, id)
			}
			switch {
			case err == nil && in.Action != BulkPurge:
				r.Item = &it
			case refusal(err):
				r.Err = err
			case err != nil: // the vault itself failed: nothing changes
				return err
			}
			out = append(out, r)
		}
		st.tellBatch(w, via)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// refusal reports whether err is the vault refusing an item, which leaves it as it was, rather than
// failing.
func refusal(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrDenied) || errors.Is(err, ErrInput) || errors.Is(err, ErrConflict)
}

// regroup adds an item to collections and takes it out of others, as a change of its collection_ids
// does: edit on the item, out of the trash, and edit in each collection it joins or leaves. A personal
// item added to a collection is shared from then on.
func (st *state) regroup(w who, p store.Principal, via, id string, add, remove []string) (Item, error) {
	it, err := st.seen(w, id)
	if err != nil {
		return Item{}, err
	}
	if err := st.changeable(w, p, it); err != nil {
		return Item{}, err
	}
	ids := slices.DeleteFunc(slices.Concat(it.Collections, add), func(c string) bool { return slices.Contains(remove, c) })
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if slices.Equal(ids, it.Collections) {
		return st.view(w, it), nil
	}
	next := *it
	if err := st.move(w, &next, ids); err != nil {
		return Item{}, err
	}
	next.Version++
	next.Updated, next.UpdatedBy = st.now, w.name()
	if err := st.saveItem(&next); err != nil {
		return Item{}, err
	}
	st.record(w.itemEvent(via, "vault.item.update", &next, next.Name, ""))
	st.echo(w, "vault.item.update", &next, via)
	return st.view(w, &next), nil
}

// tellBatch echoes a bulk action's changes to shared items: a line for each kind of change, naming
// the first ten items.
func (st *state) tellBatch(w who, via string) {
	for _, action := range slices.Sorted(maps.Keys(st.batch)) {
		names := st.batch[action]
		if len(names) == 1 {
			st.tell(i18n.T(st.lang, "%s performed %s on vault item %s via %s", w.name(), action, names[0], via))
			continue
		}
		list := strings.Join(names[:min(len(names), 10)], ", ")
		if len(names) > 10 {
			list += ", …"
		}
		st.tell(i18n.T(st.lang, "%s performed %s on %d vault items via %s: %s", w.name(), action, len(names), via, list))
	}
	st.batch = nil
}
