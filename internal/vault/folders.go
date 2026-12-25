package vault

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

// Folder is one of a person's own folders. Anyone may file any item they see in their folders; folders
// are not shared, as in Bitwarden. As in Bitwarden, a name nests a folder: "Work/Clients" is Clients
// inside Work, when there is a folder Work; renaming Work renames what is inside it too. A person's agent
// sees and keeps their folders by its grant on their personal vault.
type Folder struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Items     int       `json:"items"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

const (
	maxFolders     = 500
	maxFolderDepth = 10  // levels of a nested folder's name
	maxFolderName  = 400 // characters of a nested folder's whole name
)

func (st *state) folders(user string) []Folder {
	out := []Folder{}
	st.tx.Range(personal, kv.Range{Prefix: []byte(user + "\x00f\x00")}, func(_, v []byte) bool {
		var f Folder
		if json.Unmarshal(v, &f) == nil && !st.notTheirs(user, f.CreatedAt, f.UpdatedAt) {
			out = append(out, f)
		}
		return true
	})
	return out
}

// Folders lists p's folders by name, each with how many items it holds out of the trash and the archive.
func (s *Service) Folders(p store.Principal) ([]Folder, error) {
	var out []Folder
	err := s.read(p, func(st *state, w who) error {
		if !st.vaultAccess(w).sees() {
			return w.lacksVault(PermViewWithoutSecrets)
		}
		out = st.folders(w.user)
		counts := map[string]int{}
		st.eachItem(func(it *itemRow) {
			if it.Deleted.IsZero() && st.visible(w, it) && !st.borrowed(w, it) {
				if pr := st.prefs(w.user, it.ID); pr.Folder != "" && pr.Archived.IsZero() {
					counts[pr.Folder]++
				}
			}
		})
		for i := range out {
			out[i].Items = counts[out[i].ID]
		}
		return nil
	})
	slices.SortFunc(out, func(a, b Folder) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, err
}

// folderName tidies a folder's name: each level trimmed, between single slashes.
func folderName(name string) (string, error) {
	levels := strings.Split(name, "/")
	for i, l := range levels {
		levels[i] = strings.TrimSpace(l)
		if levels[i] == "" || !lineOK(levels[i], 100) {
			return "", inputErr("a folder's name is 1 to 100 characters a level, with / between the levels of a nested folder (Work/Clients)")
		}
	}
	if len(levels) > maxFolderDepth {
		return "", inputErr("a folder is nested at most 10 levels deep")
	}
	name = strings.Join(levels, "/")
	if utf8.RuneCountInString(name) > maxFolderName {
		return "", inputErr("a nested folder's whole name is at most 400 characters")
	}
	return name, nil
}

func (st *state) putFolder(user string, f Folder) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return st.tx.Put(personal, folderKey(user, f.ID), b)
}

// CreateFolder makes a folder among p's own, or an agent's owner's.
func (s *Service) CreateFolder(ctx context.Context, p store.Principal, via, name string) (Folder, error) {
	name, err := folderName(name)
	if err != nil {
		return Folder{}, err
	}
	var out Folder
	err = s.write(ctx, &p, func(st *state, w who) error {
		if !st.vaultAccess(w).canEdit() {
			return w.lacksVault(PermEdit)
		}
		if len(st.folders(w.user)) >= maxFolders {
			return inputErr("a person has at most 500 folders")
		}
		out = Folder{ID: newID(), Name: name, CreatedAt: st.now, UpdatedAt: st.now}
		st.record(marked(w.event(via, "vault.folder.create", out.ID, ""), store.VaultOpen))
		return st.putFolder(w.user, out)
	})
	return out, err
}

// RenameFolder renames one of p's folders, and the folders nested in it with it: renaming Work to Job
// makes Work/Clients Job/Clients.
func (s *Service) RenameFolder(ctx context.Context, p store.Principal, via, id, name string) (Folder, error) {
	name, err := folderName(name)
	if err != nil {
		return Folder{}, err
	}
	var out Folder
	err = s.write(ctx, &p, func(st *state, w who) error {
		if !st.vaultAccess(w).canEdit() {
			return w.lacksVault(PermEdit)
		}
		b := st.tx.Get(personal, folderKey(w.user, id))
		if b == nil || json.Unmarshal(b, &out) != nil {
			return ErrNotFound
		}
		old := out.Name
		all := st.folders(w.user)
		out.Name, out.UpdatedAt = name, st.now
		st.record(marked(w.event(via, "vault.folder.rename", id, ""), store.VaultOpen))
		if err := st.putFolder(w.user, out); err != nil {
			return err
		}
		if old == name {
			return nil
		}
		for _, f := range all {
			rest, inside := strings.CutPrefix(f.Name, old+"/")
			if !inside || f.ID == id {
				continue
			}
			f.Name, f.UpdatedAt = name+"/"+rest, st.now
			if strings.Count(f.Name, "/") >= maxFolderDepth || utf8.RuneCountInString(f.Name) > maxFolderName {
				return inputErr("a folder inside it would be nested more than 10 levels deep or have a name longer than 400 characters")
			}
			st.record(marked(w.event(via, "vault.folder.rename", f.ID, ""), store.VaultOpen))
			if err := st.putFolder(w.user, f); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// DeleteFolder deletes one of p's folders; its items stay, in no folder, and the folders nested in it
// stay too, under their whole names.
func (s *Service) DeleteFolder(ctx context.Context, p store.Principal, via, id string) error {
	return s.write(ctx, &p, func(st *state, w who) error {
		if !st.vaultAccess(w).canEdit() {
			return w.lacksVault(PermEdit)
		}
		var f Folder
		b := st.tx.Get(personal, folderKey(w.user, id))
		if b == nil || json.Unmarshal(b, &f) != nil {
			return ErrNotFound
		}
		var filed []string
		st.tx.Range(personal, kv.Range{Prefix: []byte(w.user + "\x00i\x00")}, func(k, v []byte) bool {
			var pr prefs
			if json.Unmarshal(v, &pr) == nil && pr.Folder == id {
				filed = append(filed, string(k[len(w.user)+3:]))
			}
			return true
		})
		for _, item := range filed {
			pr := st.prefs(w.user, item)
			pr.Folder = ""
			if err := st.setPrefs(w.user, item, pr); err != nil {
				return err
			}
		}
		st.record(marked(w.event(via, "vault.folder.delete", id, ""), store.VaultOpen))
		return st.tx.Delete(personal, folderKey(w.user, id))
	})
}
