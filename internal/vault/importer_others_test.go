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

// TestKeePassImportFormats: KeePass 1.x's XML export, and KeePassX's CSV, which the KeePassXC reader reads.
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
