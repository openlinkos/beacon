package vault

import (
	"errors"
	"strings"
	"testing"
)

// importCase is a sample file of a format and what each of its records should give (describe).
type importCase struct {
	name, format, file string
	want               []string
	problems           int
}

// checkImports reads each sample as the import does, and previews it, changing nothing.
func checkImports(t *testing.T, cases []importCase) {
	t.Helper()
	e := newEnv(t)
	for _, c := range cases {
		in := ImportInput{Format: c.format, Content: sample(t, c.file)}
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
		if err != nil || pre.Total != len(c.want) || len(pre.Problems) != c.problems || pre.Imported != 0 {
			t.Errorf("%s: preview %+v %v", c.name, pre, err)
		}
	}
	if list, _ := e.v.List(e.bob, Filter{}); len(list) != 0 {
		t.Fatal("a preview imports nothing")
	}
}

// TestXMLImportFormats: SafeInCloud, Sticky Password and Password Depot 17, as Bitwarden's importers
// read them.
func TestXMLImportFormats(t *testing.T) {
	checkImports(t, []importCase{
		{"SafeInCloud", FormatSafeInCloudXML, "safeincloud.xml", []string{
			"login Example Mail folder=Email fav user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=Account ID(text):A-1001 field=Recovery key(hidden):Recovery-key-7 notes=Recovery codes in the safe",
			"login Example Shop user=alice pw=Shop-pass-2 uri=https://shop.example.com",
			"card Travel card folder=Finance card=Alice Example//4111111111111111/123/6/2030 field=PIN(hidden):4321",
			"note Passport field=Number(text):123456789 field=Name(text):Alice Example",
			"note Office door notes=Door code 4512",
		}, 0},
		{"Sticky Password", FormatStickyXML, "stickypassword.xml", []string{
			"login Example Mail user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com field=Remark(text):Personal notes=Recovery codes\\nin the safe",
			"login Example Shop folder=Shopping/Online user=alice pw=Shop-pass-2 uri=https://shop.example.com",
			"login admin user=admin pw=Router-pass-3",
		}, 0},
		{"Password Depot", FormatPasswordDepotXML, "passworddepot.xml", []string{
			"login Example Mail fav user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com field=category(text):Email field=tags(text):personal field=Recovery PIN(hidden):2468 field=Opened(text):2025-12-09 field=Shared(boolean):true notes=Recovery codes in the safe",
			"card Travel card folder=Finance card=Alice Example//4111111111111111/123/6/2030 field=CardPIN(hidden):4321 notes=Backup card",
			"login Current account folder=Finance user=alice pw=Bank-pass-5 uri=https://bank.example.com field=ECIBAN(text):GB00EXAM00000000000000 field=TAN 1(hidden):1234 field=TAN 1 amount(text):100,00",
			"identity Alice id=/Alice/Q/Example///Exampleton///alice@example.com// field=IdentityWebsite(text):https://alice.example.com",
			"note Office door notes=Door code 4512",
		}, 0},
	})
	for _, c := range []struct{ format, content string }{
		{FormatSafeInCloudXML, sample(t, "keepass1.xml")},
		{FormatStickyXML, sample(t, "safeincloud.xml")},
		{FormatPasswordDepotXML, sample(t, "stickypassword.xml")},
		{FormatPasswordDepotXML, strings.Replace(sample(t, "passworddepot.xml"), "<version>17.0.0", "<version>16.0.0", 1)},
		{FormatPasswordDepotXML, strings.Replace(sample(t, "passworddepot.xml"), "<encrypted>False", "<encrypted>True", 1)},
	} {
		if _, _, err := parseImport(ImportInput{Format: c.format, Content: c.content}); !errors.Is(err, ErrInput) {
			t.Errorf("%s read another file: %v", c.format, err)
		}
	}
}

// TestKeePassImportFormats:KeePass 1.x's XML export, and KeePassX's CSV, which the KeePassXC reader reads.
func TestKeePassImportFormats(t *testing.T) {
	checkImports(t, []importCase{
		{"KeePass 1.x XML", FormatKeePass1XML, "keepass1.xml", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com notes=Recovery codes in the safe",
			"login Example Shop folder=Internet/Shopping/Online user=alice pw=Shop-<pass>-2 uri=https://shop.example.com field=Expires(text):2030-06-30 23:59:59 notes=Two lines\\nof notes",
			"note Office door folder=General notes=Door code 4512",
		}, 0},
		{"KeePassX CSV", FormatKeePassXCCSV, "keepassx.csv", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com notes=Recovery codes in the safe",
			"login Router user=admin pw=Router-pass-3 uri=https://router.example.com",
		}, 0},
	})
	for _, c := range []struct{ format, content string }{
		{FormatKeePass1XML, sample(t, "lastpass.csv")},
		{FormatKeePass1XML, `<?xml version="1.0"?><KeePassFile><Root/></KeePassFile>`},
	} {
		if _, _, err := parseImport(ImportInput{Format: c.format, Content: c.content}); !errors.Is(err, ErrInput) {
			t.Errorf("%s read another file: %v", c.format, err)
		}
	}
}
