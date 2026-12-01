package vault

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

// Folder is one of a person's own folders. Anyone may file any item they see in their folders; folders
// are not shared, as in Bitwarden.
type Folder struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Items     int       `json:"items"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

const maxFolders = 500

func (st *state) folders(user string) []Folder {
	out := []Folder{}
	st.tx.Range(personal, kv.Range{Prefix: []byte(user + "\x00f\x00")}, func(_, v []byte) bool {
		var f Folder
		if json.Unmarshal(v, &f) == nil {
			out = append(out, f)
		}
		return true
	})
	return out
}

// Folders lists p's folders by name, each with how many items it holds.
func (s *Service) Folders(p store.Principal) ([]Folder, error) {
	var out []Folder
	err := s.read(p, func(st *state, w who) error {
		if !w.person() {
			return ErrDenied
		}
		out = st.folders(w.user)
		counts := map[string]int{}
		st.eachItem(func(it *itemRow) {
			if it.Deleted.IsZero() && st.visible(w, it) && !st.borrowed(w, it) {
				if f := st.prefs(w.user, it.ID).Folder; f != "" {
					counts[f]++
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

func folderName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || !lineOK(name, 100) {
		return "", inputErr("a folder's name is 1 to 100 characters")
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

// CreateFolder makes a folder of p's own.
func (s *Service) CreateFolder(ctx context.Context, p store.Principal, via, name string) (Folder, error) {
	name, err := folderName(name)
	if err != nil {
		return Folder{}, err
	}
	var out Folder
	err = s.write(ctx, &p, func(st *state, w who) error {
		if !w.person() {
			return ErrDenied
		}
		if len(st.folders(w.user)) >= maxFolders {
			return inputErr("a person has at most 500 folders")
		}
		out = Folder{ID: newID(), Name: name, CreatedAt: st.now, UpdatedAt: st.now}
		st.record(w.event(via, "vault.folder.create", out.ID, name))
		return st.putFolder(w.user, out)
	})
	return out, err
}

// RenameFolder renames one of p's folders.
func (s *Service) RenameFolder(ctx context.Context, p store.Principal, via, id, name string) (Folder, error) {
	name, err := folderName(name)
	if err != nil {
		return Folder{}, err
	}
	var out Folder
	err = s.write(ctx, &p, func(st *state, w who) error {
		b := st.tx.Get(personal, folderKey(w.user, id))
		if !w.person() || b == nil || json.Unmarshal(b, &out) != nil {
			return ErrNotFound
		}
		out.Name, out.UpdatedAt = name, st.now
		st.record(w.event(via, "vault.folder.rename", id, name))
		return st.putFolder(w.user, out)
	})
	return out, err
}

// DeleteFolder deletes one of p's folders; its items stay, in no folder.
func (s *Service) DeleteFolder(ctx context.Context, p store.Principal, via, id string) error {
	return s.write(ctx, &p, func(st *state, w who) error {
		var f Folder
		b := st.tx.Get(personal, folderKey(w.user, id))
		if !w.person() || b == nil || json.Unmarshal(b, &f) != nil {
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
		st.record(w.event(via, "vault.folder.delete", id, f.Name))
		return st.tx.Delete(personal, folderKey(w.user, id))
	})
}
