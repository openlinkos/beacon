package vault

import (
	"bytes"
	"encoding/csv"
	"strconv"
	"strings"
)

// Bitwarden's CSV export, which its clients and Beacon's bitwarden_csv import read: a personal vault's
// columns, and an organisation's (here one collection, named in "collections"). As in Bitwarden, the CSV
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

// exportCSV writes items, Bitwarden's form of rows, as Bitwarden's CSV: with a personal vault's
// columns and the caller's folders by name, or a collection's columns naming label.
func (s *Service) exportCSV(rows []itemRow, items []bwItem, folders map[string]string, label string, collection bool, stamp string) (Exported, error) {
	header := csvPersonal
	if collection {
		header = csvCollection
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	if err := w.Write(header); err != nil {
		return Exported{}, err
	}
	out := Exported{Filename: "beacon_vault_export_" + stamp + ".csv"}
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
		if collection {
			rec["collections"] = label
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
