package vault

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLinkedFields(t *testing.T) {
	e := newEnv(t)
	fields := []Field{
		{Name: "j_username", Type: FieldLinked, Value: s(LinkedUsername)},
		{Name: "id=j_secret", Type: FieldLinked, Value: s(LinkedPassword)},
		{Name: "pin", Type: FieldHidden, Value: s("4321")},
	}
	it, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s("Odd site"), Content: Content{Fields: fields,
		Login: &Login{Username: s("bob"), Password: s("odd-password-1"), URIs: []URI{{URI: "https://odd.example.com"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	// a linked field carries no secret: shown in a detail, kept by edit except secrets
	got, err := e.v.Get(e.bob, it.ID)
	if err != nil || len(got.Fields) != 3 || got.Fields[1].Type != FieldLinked || str(got.Fields[1].Value) != LinkedPassword || got.Fields[2].Value != nil {
		t.Fatalf("the detail: %+v %v", got.Content, err)
	}
	if secrets := secretsOf(&Content{Fields: fields}); len(secrets) != 1 || secrets[0] != "4321" {
		t.Fatalf("a linked field is no secret: %v", secrets)
	}

	for what, in := range map[string]ItemInput{
		"a linked field on a note": {Type: TypeNote, Name: s("Note"), Content: Content{Fields: []Field{{Name: "x", Type: FieldLinked, Value: s(LinkedUsername)}}}},
		"a link to the TOTP":       {Type: TypeLogin, Name: s("L"), Content: Content{Fields: []Field{{Name: "x", Type: FieldLinked, Value: s("totp")}}}},
		"a link without a name":    {Type: TypeLogin, Name: s("L"), Content: Content{Fields: []Field{{Name: " ", Type: FieldLinked, Value: s(LinkedPassword)}}}},
		"a link to nothing":        {Type: TypeLogin, Name: s("L"), Content: Content{Fields: []Field{{Name: "x", Type: FieldLinked}}}},
	} {
		_, err := e.v.CreateItem(e.ctx, e.bob, "console", in)
		want(t, err, ErrInput, what)
	}

	// Bitwarden's JSON: type 3, no value, linkedId 100 for the username and 101 for the password
	ex, err := e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportJSON, Password: "password-of-bob"})
	if err != nil {
		t.Fatal(err)
	}
	var doc bwExport
	if err := json.Unmarshal([]byte(ex.Content), &doc); err != nil || len(doc.Items) != 1 {
		t.Fatal(err)
	}
	f := doc.Items[0].Fields
	if len(f) != 3 || f[0].Type != 3 || f[0].Value != nil || f[0].LinkedID == nil || *f[0].LinkedID != 100 ||
		f[1].Type != 3 || f[1].LinkedID == nil || *f[1].LinkedID != 101 || f[2].Type != 1 || f[2].LinkedID != nil {
		t.Fatalf("exported fields: %s", ex.Content)
	}
	recs, problems, err := parseImport(ImportInput{Format: FormatBitwardenJSON, Content: ex.Content})
	if err != nil || len(recs) != 1 || len(problems) != 0 {
		t.Fatal(recs, problems, err)
	}
	if back := recs[0].in.Fields; len(back) != 3 || back[0] != (Field{Name: "j_username", Type: FieldLinked, Value: back[0].Value}) ||
		str(back[0].Value) != LinkedUsername || str(back[1].Value) != LinkedPassword || back[1].Name != "id=j_secret" {
		t.Fatalf("imported fields: %+v", back)
	}
	// Bitwarden's links on cards and identities, and unknown ones, are left out
	other := `{"encrypted":false,"items":[{"type":3,"name":"Card","card":{"brand":"Visa"},"fields":[{"name":"n","value":null,"type":3,"linkedId":303}]},
	 {"type":1,"name":"L","login":{"username":"u"},"fields":[{"name":"t","value":null,"type":3,"linkedId":102}]}]}`
	recs, _, _ = parseImport(ImportInput{Format: FormatBitwardenJSON, Content: other})
	if len(recs) != 2 || len(recs[0].in.Fields) != 0 || len(recs[1].in.Fields) != 0 {
		t.Fatalf("other links: %+v", recs)
	}

	// CSV writes no link: it has no value
	csvOut, err := e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportCSV, Password: "password-of-bob"})
	if err != nil || strings.Contains(csvOut.Content, "j_username") || !strings.Contains(csvOut.Content, "pin: 4321") {
		t.Fatalf("csv: %q %v", csvOut.Content, err)
	}

	// what a browser extension gets to fill: the links with the password, nothing else of the fields
	r := e.v.deviceReveal(Item{}, Content{Fields: fields, Login: &Login{Username: s("bob"), Password: s("odd-password-1")}}, "password")
	if len(r.Fields) != 2 || r.Fields[0].Type != FieldLinked || r.Fields[1].Type != FieldLinked || str(r.Login.Password) != "odd-password-1" {
		t.Fatalf("filling: %+v", r.Content)
	}
	if r := e.v.deviceReveal(Item{}, Content{Fields: fields, Login: &Login{TOTP: s("JBSWY3DPEHPK3PXP")}}, "totp"); len(r.Fields) != 0 {
		t.Fatalf("a TOTP code comes without the links: %+v", r.Content)
	}
}
