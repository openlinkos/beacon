package vault

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

func TestExportTheOrganisation(t *testing.T) {
	e := newEnv(t)
	bot := &recordingBot{}
	e.v.UpdateSettings(nil, false, "en", bot)
	ops := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermManage})
	web := e.collection("Web")
	empty := e.collection("Empty")
	e.login(e.alice, "Database", ops.ID)
	e.login(e.alice, "Both", ops.ID, web.ID)
	e.login(e.alice, "Site", web.ID)
	e.login(e.bob, "Bob's own")
	e.login(e.alice, "Alice's own")
	gone := e.login(e.alice, "Gone", web.ID)
	if _, err := e.v.Trash(e.ctx, e.alice, "console", gone.ID); err != nil {
		t.Fatal(err)
	}

	// owners only, and not with one collection
	_, err := e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportJSON, Organization: true, Password: "password-of-bob"})
	want(t, err, ErrDenied, "a manager of one collection exporting the organisation")
	_, err = e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportJSON, Organization: true, CollectionID: ops.ID, Password: "password-of-alice"})
	want(t, err, ErrInput, "the organisation and a collection")

	out, err := e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportJSON, Organization: true, Password: "password-of-alice"})
	if err != nil || out.Items != 3 || !strings.HasPrefix(out.Filename, "beacon_vault_organisation_export_") {
		t.Fatalf("the organisation's export: %+v %v", out, err)
	}
	var doc bwExport
	if err := json.Unmarshal([]byte(out.Content), &doc); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range doc.Collections {
		names = append(names, c.Name)
		if c.OrganizationID != orgID {
			t.Fatalf("collection: %+v", c)
		}
	}
	slices.Sort(names)
	if strings.Join(names, ",") != "Empty,Ops,Web" || doc.Folders != nil || strings.Contains(out.Content, `"folders"`) {
		t.Fatalf("the collections: %v", names)
	}
	byName := map[string]bwItem{}
	for _, it := range doc.Items {
		byName[it.Name] = it
		if it.OrganizationID == nil || *it.OrganizationID != orgID || it.FolderID != nil {
			t.Fatalf("an item: %+v", it)
		}
	}
	if len(byName) != 3 || len(byName["Both"].CollectionIDs) != 2 || !slices.Contains(byName["Site"].CollectionIDs, uuidOf(web.ID)) ||
		!slices.Contains(byName["Database"].CollectionIDs, uuidOf(ops.ID)) || str(byName["Database"].Login.Password) != "Correct-Horse-9" {
		t.Fatalf("the items: %s", out.Content)
	}
	_ = empty

	// recorded, and told in the chat
	entries, _, _ := e.db.AuditQuery(store.AuditFilter{Limit: 10})
	if len(entries) == 0 || entries[0].Action != "vault.export" || entries[0].Detail != "json: 3 items of the organisation (3 collections)" {
		t.Fatalf("audit: %+v", entries)
	}
	if lines := bot.lines(); len(lines) == 0 || lines[len(lines)-1] != "alice exported every vault collection (3 items) via console" {
		t.Fatalf("chat: %v", lines)
	}

	// CSV: an organisation's columns, each item's collections by name
	csvOut, err := e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportCSV, Organization: true, Password: "password-of-alice"})
	if err != nil || csvOut.Items != 3 || !strings.HasSuffix(csvOut.Filename, ".csv") {
		t.Fatalf("csv: %+v %v", csvOut, err)
	}
	rows := readCSV(t, csvOut.Content)
	cols := map[string]string{}
	for _, r := range rows {
		if r["name"] != "" {
			cols[r["name"]] = r["collections"]
		}
	}
	if cols["Both"] != "Ops,Web" && cols["Both"] != "Web,Ops" || cols["Site"] != "Web" || cols["Database"] != "Ops" || len(cols) != 3 {
		t.Fatalf("csv collections: %v", cols)
	}
	if !strings.HasPrefix(csvOut.Content, "collections,type,name,") {
		t.Fatalf("csv header: %q", csvOut.Content[:40])
	}

	// password-protected, and read back by the import
	sealed, err := e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportEncryptedJSON, Organization: true, Password: "password-of-alice", ExportPassword: "export-pass"})
	if err != nil || strings.Contains(sealed.Content, "Correct-Horse-9") || !strings.HasPrefix(sealed.Filename, "beacon_vault_encrypted_organisation_export_") {
		t.Fatalf("encrypted: %v %v", sealed.Filename, err)
	}
	pre, err := e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatBitwardenJSON, Content: sealed.Content, Password: "export-pass"}, true)
	if err != nil || pre.Total != 3 {
		t.Fatalf("read back: %+v %v", pre, err)
	}
}
