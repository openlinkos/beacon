package vault

import (
	"bytes"
	"encoding/csv"
	"strconv"
	"strings"
)

// Bitwarden's CSV export, which its clients and Beacon's bitwarden_csv import read: a personal vault's
// columns, and an organisation's (one collection or every one, named in "collections"). As in Bitwarden, the CSV
// holds logins and secure notes only, custom fields as "name: value" lines and a login's addresses joined
// by commas; an API credential is a login (its endpoint the address, its secret the password).
var (
	csvPersonal   = []string{"folder", "favorite", "type", "name", "notes", "fields", "reprompt", "login_uri", "login_username", "login_password", "login_totp"}
	csvCollection = []string{"collections", "type", "name", "notes", "fields", "reprompt", "login_uri", "login_username", "login_password", "login_totp"}
)

// csvHolds reports whether a CSV export holds an item of typ.
func csvHolds(typ string) bool { return typ == TypeLogin || typ == TypeNote || typ == TypeAPI }

// csvLeftOut counts the rows a CSV export leaves out: cards, identities and SSH keys.
func csvLeftOut(rows []itemRow) int {
	n := 0
	for i := range rows {
		if !csvHolds(rows[i].Type) {
			n++
		}
	}
	return n
}

// exportCSV writes items, Bitwarden's form of rows, as Bitwarden's CSV named filename: with a personal
// vault's columns and the caller's folders by name, or an organisation's columns naming each item's
// collections (by name, joined by commas, as Bitwarden writes them).
func (s *Service) exportCSV(rows []itemRow, items []bwItem, folders, collections map[string]string, shared bool, filename string) (Exported, error) {
	header := csvPersonal
	if shared {
		header = csvCollection
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	if err := w.Write(header); err != nil {
		return Exported{}, err
	}
	out := Exported{Filename: filename}
	for i, it := range items {
		out.AttachmentsLeftOut += len(rows[i].Attachments)
		if !csvHolds(rows[i].Type) {
			out.ItemsLeftOut++
			continue
		}
		rec := map[string]string{"type": "login", "name": it.Name, "notes": str(it.Notes), "reprompt": strconv.Itoa(it.Reprompt)}
		if it.Type == 2 {
			rec["type"] = "note"
		}
		fields := make([]string, 0, len(it.Fields))
		for _, f := range it.Fields {
			if f.LinkedID != nil {
				continue // a link to the login's own field has no value to write
			}
			fields = append(fields, str(f.Name)+": "+str(f.Value))
		}
		rec["fields"] = strings.Join(fields, "\n")
		if l := it.Login; l != nil {
			uris := make([]string, 0, len(l.URIs))
			for _, u := range l.URIs {
				uris = append(uris, u.URI)
			}
			rec["login_uri"] = strings.Join(uris, ",")
			rec["login_username"], rec["login_password"], rec["login_totp"] = str(l.Username), str(l.Password), str(l.TOTP)
		}
		if shared {
			names := make([]string, 0, len(it.CollectionIDs))
			for _, id := range it.CollectionIDs {
				names = append(names, collections[id])
			}
			rec["collections"] = strings.Join(names, ",")
		} else {
			if it.FolderID != nil {
				rec["folder"] = folders[*it.FolderID]
			}
			if it.Favorite {
				rec["favorite"] = "1"
			}
		}
		line := make([]string, len(header))
		for j, h := range header {
			line[j] = rec[h]
		}
		if err := w.Write(line); err != nil {
			return Exported{}, err
		}
		out.Items++
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return Exported{}, err
	}
	out.Content = buf.String()
	return out, nil
}
