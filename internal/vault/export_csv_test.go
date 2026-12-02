package vault

import (
	"encoding/csv"
	"strings"
	"testing"
)

func readCSV(t *testing.T, content string) []map[string]string {
	t.Helper()
	if !strings.Contains(content, "\r\n") {
		t.Error("Bitwarden's CSV ends its lines with CRLF")
	}
	rows, err := csv.NewReader(strings.NewReader(content)).ReadAll()
	if err != nil || len(rows) == 0 {
		t.Fatalf("not CSV: %v", err)
	}
	var out []map[string]string
	for _, r := range rows[1:] {
		m := map[string]string{}
		for i, h := range rows[0] {
			m[h] = r[i]
		}
		out = append(out, m)
	}
	out = append(out, map[string]string{"\x00header": strings.Join(rows[0], ",")})
	return out
}

func TestExportCSV(t *testing.T) {
	e := newEnv(t)
	bw := `{"encrypted":false,"folders":[{"id":"f1","name":"Work"}],"items":[
	 {"id":"1","folderId":"f1","type":1,"reprompt":1,"name":"Mail","notes":"line one\nline \"two\", with a comma","favorite":true,
	  "fields":[{"name":"pin","value":"1234","type":1},{"name":"admin","value":"true","type":2}],
	  "login":{"uris":[{"uri":"https://mail.example.com"},{"uri":"https://webmail.example.com"}],"username":"bob","password":"pw,one\"1","totp":"JBSWY3DPEHPK3PXP"}},
	 {"id":"2","type":2,"name":"Note","notes":"secret note","secureNote":{"type":0}},
	 {"id":"3","type":3,"name":"Visa","card":{"cardholderName":"Bob","number":"4111111111111111","code":"123"}},
	 {"id":"4","type":4,"name":"Me","identity":{"firstName":"Bob","ssn":"000-00-0000"}}]}`
	if _, err := e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatBitwardenJSON, Content: bw}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeAPI, Name: s("Status API"),
		Content: Content{API: &API{Endpoint: s("https://api.example.com/v1"), Secret: s("sk-live-0123456789")}}}); err != nil {
		t.Fatal(err)
	}
	mail, _ := e.v.List(e.bob, Filter{Search: "Mail"})
	e.attach(e.bob, mail[0].ID, "codes.txt", []byte("recovery"))

	_, err := e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportCSV, Password: "wrong"})
	want(t, err, ErrPassword, "a CSV export with a wrong password")
	_, err = e.v.Export(e.ctx, e.agent, "api", ExportInput{Format: ExportCSV})
	want(t, err, ErrDenied, "an agent's CSV export")
	out, err := e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportCSV, Password: "password-of-bob"})
	if err != nil || out.Items != 3 || out.ItemsLeftOut != 2 || out.AttachmentsLeftOut != 1 || !strings.HasSuffix(out.Filename, ".csv") {
		t.Fatalf("the export: %+v %v", out, err)
	}
	rows := readCSV(t, out.Content)
	if h := rows[len(rows)-1]["\x00header"]; h != strings.Join(csvPersonal, ",") || h != "folder,favorite,type,name,notes,fields,reprompt,login_uri,login_username,login_password,login_totp" {
		t.Fatalf("the personal columns: %s", h)
	}
	byName := map[string]map[string]string{}
	for _, r := range rows[:len(rows)-1] {
		byName[r["name"]] = r
	}
	m := byName["Mail"]
	if m["type"] != "login" || m["folder"] != "Work" || m["favorite"] != "1" || m["reprompt"] != "1" || m["notes"] != "line one\nline \"two\", with a comma" ||
		m["fields"] != "pin: 1234\nadmin: true" || m["login_uri"] != "https://mail.example.com,https://webmail.example.com" ||
		m["login_username"] != "bob" || m["login_password"] != "pw,one\"1" || m["login_totp"] != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("the login: %v", m)
	}
	if n := byName["Note"]; n["type"] != "note" || n["notes"] != "secret note" || n["favorite"] != "" || n["reprompt"] != "0" || n["login_password"] != "" {
		t.Fatalf("the note: %v", n)
	}
	if a := byName["Status API"]; a["type"] != "login" || a["login_uri"] != "https://api.example.com/v1" || a["login_password"] != "sk-live-0123456789" {
		t.Fatalf("the API credential: %v", a)
	}
	if byName["Visa"] != nil || byName["Me"] != nil || len(byName) != 3 {
		t.Fatalf("cards and identities are not in a CSV: %v", byName)
	}
	if a := e.actions(""); !hasAction(a, "bob vault.export csv: 3 items of bob") {
		t.Errorf("the export's record: %v", a)
	}

	// It reads back as Bitwarden's CSV, folders, favourites, fields and secrets with it.
	pre, err := e.v.Import(e.ctx, e.carol, "console", ImportInput{Format: FormatBitwardenCSV, Content: out.Content}, false)
	if err != nil || pre.Imported != 3 || len(pre.Problems) != 0 {
		t.Fatalf("importing it: %+v %v", pre, err)
	}
	back, _ := e.v.List(e.carol, Filter{Search: "Mail"})
	if len(back) != 1 || !back[0].Favourite || back[0].FolderID == "" || !back[0].Reprompt {
		t.Fatalf("read back: %+v", back)
	}
	r, err := e.v.Reveal(e.ctx, e.carol, "console", back[0].ID, RevealInput{Password: "password-of-carol"})
	if err != nil || str(r.Login.Password) != "pw,one\"1" || len(r.Login.URIs) != 2 || len(r.Fields) != 2 || str(r.Fields[1].Value) != "true" {
		t.Fatalf("its content: %+v %v", r.Content, err)
	}
}

func TestExportCSVOfACollection(t *testing.T) {
	e := newEnv(t)
	c := e.collection("Ops, shared", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	e.login(e.alice, "Database", c.ID)
	e.login(e.bob, "Bob's own")
	_, err := e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportCSV, CollectionID: c.ID, Password: "password-of-bob"})
	want(t, err, ErrDenied, "an export of a collection bob only edits")
	_, err = e.v.Export(e.ctx, e.carol, "console", ExportInput{Format: ExportCSV, CollectionID: c.ID, Password: "password-of-carol"})
	want(t, err, ErrNotFound, "an export of a collection carol is not in")
	out, err := e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportCSV, CollectionID: c.ID, Password: "password-of-alice"})
	if err != nil || out.Items != 1 {
		t.Fatalf("the collection's export: %+v %v", out, err)
	}
	rows := readCSV(t, out.Content)
	if h := rows[len(rows)-1]["\x00header"]; h != "collections,type,name,notes,fields,reprompt,login_uri,login_username,login_password,login_totp" {
		t.Fatalf("the organisation's columns: %s", h)
	}
	if r := rows[0]; r["collections"] != "Ops, shared" || r["name"] != "Database" || r["login_password"] != "Correct-Horse-9" || r["login_totp"] != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("the row: %v", r)
	}
	_, err = e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: "csv_encrypted", Password: "password-of-alice"})
	want(t, err, ErrInput, "an unknown format")
}
