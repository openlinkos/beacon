package vault

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// zipOf is files zipped and base64-encoded, as the console sends a zip file.
func zipOf(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func sample(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "import", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestZippedImportFormats: 1Password's 1PUX (a zip with export.data, or that file alone) and 1PIF,
// Proton Pass's JSON (data.json, alone or in its zip) and Dashlane's whole CSV export (a zip of its
// files, or any one of them), each read as Bitwarden's importer for it reads it.
func TestZippedImportFormats(t *testing.T) {
	const (
		mail  = "login Example Mail"
		card  = "card Travel card"
		note  = "note Office door"
		alice = "Alice/Q/Example"
	)
	onePux := []string{
		mail + " folder=email fav user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=Recovery PIN(hidden):2468 field=Account ID(text):A-1001 notes=Recovery codes in the safe",
		card + " folder=finance card=Alice Example/visa/4111111111111111/123/6/2030 field=PIN(hidden):4321 notes=Backup card",
		"identity Passport id=/" + alice + "////////123456789 field=expiry date(text):2030-12-31",
		"ssh_key Deploy key notes=Deploy key",
		note + " archived notes=Door code 4512",
	}
	export := sample(t, "1password_export.data")
	dashlane := map[string]string{}
	for _, f := range []string{"credentials.csv", "securenotes.csv", "payments.csv", "ids.csv", "personalInfo.csv"} {
		dashlane["dashlane-export/"+f] = sample(t, "dashlane/"+f)
	}
	dashlane["dashlane-export/README.txt"] = "not read"
	proton := []string{
		mail + " folder=Personal fav user=alice pw=Mail-pass-1 totp uri=https://mail.example.com uri=https://webmail.example.com field=Email(text):alice@example.com field=Recovery PIN(hidden):2468 field=Account ID(text):A-1001 notes=Recovery codes in the safe",
		card + " folder=Personal card=Alice Example//4111111111111111/123/6/2030 field=PIN(hidden):4321 notes=Backup card",
		"identity Alice folder=Work id=/" + alice + "/Example Ltd/1 Example Street/Exampleton/EX1 2MP/GB/alice@example.com/+44 20 7946 0000/123456789",
		"note Office Wi-Fi folder=Work field=SSID(text):example-office field=Password(hidden):Wifi-pass-6 notes=Second floor",
		"ssh_key Deploy key folder=Work",
	}
	cases := []struct {
		name, format, content string
		want                  []string
		problems              int
	}{
		{"1PUX", FormatOnePassword1PUX, zipOf(t, map[string]string{"export.attributes": `{"version":3}`, "export.data": export, "files/scan.pdf": "%PDF"}), onePux, 1},
		{"1PUX's export.data", FormatOnePassword1PUX, export, onePux, 1},
		{"1PIF", FormatOnePassword1PIF, sample(t, "1password.1pif"), []string{
			mail + " folder=email fav user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=Account ID(text):A-1001 notes=Recovery codes in the safe",
			"login Router pw=Router-pass-3",
			card + " card=Alice Example/visa/4111111111111111/123/6/2030 notes=Backup card",
			"identity Home id=/Alice//Example/Example Ltd/1 Example Street/Exampleton/EX1 2MP/GB//+44 20 7946 0000/",
		}, 0},
		{"Proton Pass JSON", FormatProtonJSON, sample(t, "protonpass.json"), proton, 1},
		{"Proton Pass zip", FormatProtonJSON, zipOf(t, map[string]string{"Proton Pass/data.json": sample(t, "protonpass.json")}), proton, 1},
		{"Dashlane zip", FormatDashlaneCSV, zipOf(t, dashlane), []string{
			mail + " folder=Email user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=username2(text):alice notes=Recovery codes in the safe",
			"login Example Shop folder=Shopping user=alice pw=Shop-pass-2 uri=https://shop.example.com",
			"note Wi-Fi notes notes=Guest network is example-guest",
			"identity Alice Q Example id=/" + alice + "////////123456789 field=Issued(text):2025-01-01 field=Expires(text):2035-01-01 field=Place of issue(text):London",
			card + " card=Alice Example//4111111111111111/123/6/2030 notes=Backup card",
			"note Current account field=Account holder(text):Alice Example field=Account number(hidden):12345678 field=Routing number(hidden):000000 field=Bank(text):Example Bank field=Country(text):GB",
			"identity Alice id=Ms/Alice//Example//////// field=Date of birth(text):1990-01-01 field=Job title(text):Engineer",
			"identity Home id=/////1 Example Street/Exampleton/EX1 2MP/GB///",
			note + " notes=Door code 4512",
		}, 0},
		{"Dashlane's secure notes alone", FormatDashlaneCSV, sample(t, "dashlane/securenotes.csv"), []string{note + " notes=Door code 4512"}, 0},
	}
	e := newEnv(t)
	for _, c := range cases {
		in := ImportInput{Format: c.format, Content: c.content}
		recs, problems, err := parseImport(in)
		if err != nil || len(problems) != c.problems {
			t.Errorf("%s: %+v problems, %v", c.name, problems, err)
			continue
		}
		var got []string
		for _, r := range recs {
			got = append(got, describe(r))
		}
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n got %s\nwant %s", c.name, strings.Join(got, "\n     "), strings.Join(c.want, "\n     "))
		}
		pre, err := e.v.Import(e.ctx, e.bob, "console", in, true)
		if err != nil || pre.Total != len(c.want) || len(pre.Problems) != c.problems {
			t.Errorf("%s: preview %+v %v", c.name, pre, err)
		}
	}

	// A 1PUX for real: the password history comes too, and the SSH key's public key and fingerprint.
	done, err := e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatOnePassword1PUX, Content: export}, false)
	if err != nil || done.Imported != 5 {
		t.Fatal(done, err)
	}
	for _, it := range must(e.v.List(e.bob, Filter{})) {
		switch it.Name {
		case "Example Mail":
			if r, err := e.v.Reveal(e.ctx, e.bob, "console", it.ID, RevealInput{}); err != nil || len(r.PasswordHistory) != 1 || r.PasswordHistory[0].Password != "Mail-pass-0" {
				t.Errorf("history: %+v %v", r.PasswordHistory, err)
			}
		case "Deploy key":
			if it.Summary.Fingerprint != "SHA256:K3reo7enaTGuChQAnwaPKwwkYA6XPUM3iJaH1pYvViQ" {
				t.Errorf("the key's fingerprint: %q", it.Summary.Fingerprint)
			}
		}
	}

	// files of another kind are refused, saying so
	for _, c := range []struct{ format, content string }{
		{FormatOnePassword1PUX, zipOf(t, map[string]string{"data.json": "{}"})},
		{FormatOnePassword1PUX, sample(t, "protonpass.json")},
		{FormatOnePassword1PIF, "name,url\nx,y\n"},
		{FormatProtonJSON, export},
		{FormatProtonJSON, `{"encrypted":true,"vaults":{}}`},
		{FormatDashlaneCSV, zipOf(t, map[string]string{"notes.txt": "x"})},
	} {
		if _, _, err := parseImport(ImportInput{Format: c.format, Content: c.content}); !errors.Is(err, ErrInput) {
			t.Errorf("%s read another file: %v", c.format, err)
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
