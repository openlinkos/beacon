package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// describe writes a record as one line, to compare with what each sample file should give.
func describe(r importRecord) string {
	var b strings.Builder
	add := func(k, v string) {
		if v != "" {
			b.WriteString(" " + k + "=" + v)
		}
	}
	b.WriteString(r.in.Type + " " + str(r.in.Name))
	add("folder", r.folder)
	if r.favourite {
		b.WriteString(" fav")
	}
	if r.archived {
		b.WriteString(" archived")
	}
	if l := r.in.Login; l != nil && r.in.Type == TypeLogin {
		add("user", str(l.Username))
		add("pw", str(l.Password))
		if str(l.TOTP) != "" {
			b.WriteString(" totp")
		}
		for _, u := range l.URIs {
			add("uri", u.URI+strings.TrimSuffix("("+u.Match+")", "()"))
		}
	}
	if c := r.in.Card; c != nil && r.in.Type == TypeCard {
		add("card", strings.Join([]string{str(c.CardholderName), str(c.Brand), str(c.Number), str(c.Code), str(c.ExpMonth), str(c.ExpYear)}, "/"))
	}
	if x := r.in.Identity; x != nil && r.in.Type == TypeIdentity {
		add("id", strings.Join([]string{str(x.Title), str(x.FirstName), str(x.MiddleName), str(x.LastName), str(x.Company), str(x.Address1),
			str(x.City), str(x.PostalCode), str(x.Country), str(x.Email), str(x.Phone), str(x.PassportNumber)}, "/"))
	}
	for _, f := range r.in.Fields {
		add("field", f.Name+"("+f.Type+"):"+str(f.Value))
	}
	add("notes", strings.ReplaceAll(str(r.in.Notes), "\n", `\n`))
	return b.String()
}

func TestMoreImportFormats(t *testing.T) {
	const mail = "login Example Mail folder=Email"
	cases := []struct {
		format, file string
		want         []string
		problems     int
	}{
		{FormatLastPassCSV, "lastpass.csv", []string{
			mail + " fav user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com/login notes=Recovery codes in the safe",
			"login Example Shop folder=Shopping/Online user=alice pw=Shop-pass-2 uri=https://shop.example.com",
			"card Travel card folder=Finance card=Alice Example//4111111111111111/123/6/2030 field=Language(text):en-US field=Type(text):Visa notes=Backup card\\nfor travel",
			"identity Home address id=Ms/Alice//Example/Example Ltd/1 Example Street/Exampleton/EX1 2MP/GB/alice@example.com// field=Language(text):en-US",
			"note Office door notes=Door code 4512",
			"login Router user=admin pw=Router-pass-3",
		}, 0},
		{FormatAppleCSV, "apple.csv", []string{
			"login mail.example.com (alice@example.com) user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com/ notes=Recovery codes\\nin the safe",
			"login shop.example.com user=alice pw=Shop-pass-2 uri=https://shop.example.com/",
		}, 0},
		{FormatDashlaneCSV, "dashlane/credentials.csv", []string{
			mail + " user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=username2(text):alice notes=Recovery codes in the safe",
			"login Example Shop folder=Shopping user=alice pw=Shop-pass-2 uri=https://shop.example.com",
			"note Wi-Fi notes notes=Guest network is example-guest",
		}, 0},
		{FormatProtonCSV, "protonpass.csv", []string{
			"login Example Mail folder=Personal user=alice pw=Mail-pass-1 totp uri=https://mail.example.com uri=https://webmail.example.com/login(exact) field=Email(text):alice@example.com notes=Recovery codes in the safe",
			"login Example Shop folder=Shopping user=alice@example.com pw=Shop-pass-2 uri=https://shop.example.com uri=https://store.example.com",
			"note Office door folder=Personal notes=Door code 4512",
			"card Travel card folder=Personal card=Alice Example//4111111111111111/123/6/2030 field=PIN(hidden):4321 notes=Backup card",
			"identity Alice folder=Personal id=/Alice/Q/Example/Example Ltd/1 Example Street/Exampleton/EX1 2MP/GB/alice@example.com/+44 20 7946 0000/123456789",
		}, 1},
		{FormatNordPassCSV, "nordpass.csv", []string{
			mail + " user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com uri=https://webmail.example.com field=Recovery PIN(hidden):2468 field=Account ID(text):A-1001 notes=Recovery codes in the safe",
			"card Travel card folder=Finance card=Alice Example//4111111111111111/123/6/2030 notes=Backup card",
			"note Office door notes=Door code 4512",
			"identity Home address id=/Alice/Q/Example//1 Example Street/Exampleton/EX1 2MP/GB/alice@example.com/+44 20 7946 0000/",
		}, 0},
		{FormatKeeperCSV, "keeper.csv", []string{
			mail + " user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=Recovery PIN(text):2468 notes=Recovery codes in the safe",
			"login Example Shop folder=Shopping/Online user=alice pw=Shop-pass-2 uri=https://shop.example.com",
			"login Router user=admin pw=Router-pass-3 uri=https://router.example.com",
		}, 0},
		{FormatKeePassXCCSV, "keepassxc.csv", []string{
			"login Example Mail user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com notes=Recovery codes in the safe",
			"login db1 folder=Servers/Databases user=postgres pw=Db-pass-4 uri=https://db1.example.com",
		}, 0},
		{FormatEnpassJSON, "enpass.json", []string{
			"login Example Mail folder=Work/Clients fav user=alice pw=Mail-pass-1 totp uri=https://mail.example.com field=E-mail(text):alice@example.com field=Security answer(hidden):blue notes=Recovery codes in the safe",
			"card Travel card card=Alice Example/Visa/4111111111111111/123/6/2030 field=PIN(hidden):4321 notes=Backup card",
			"note Office door notes=Door code 4512",
		}, 0},
		{FormatRoboFormCSV, "roboform.csv", []string{
			mail + " user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com/ notes=Recovery codes in the safe",
			"login Example Bank folder=Finance/Banks user=alice pw=Bank-pass-5 uri=https://bank.example.com/ field=Memorable word(hidden):ocean field=Customer number(text):12,345",
			"note Office door notes=Door code 4512",
		}, 0},
		{FormatZohoVaultCSV, "zohovault.csv", []string{
			mail + " fav user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=Recovery PIN(text):2468 field=Description(text):Personal mail notes=Recovery codes in the safe",
			"login Example Shop folder=Shopping/Online user=alice pw=Shop-pass-2 uri=https://shop.example.com",
			"note Office door notes=Door code 4512",
		}, 0},
	}
	e := newEnv(t)
	for _, c := range cases {
		raw, err := os.ReadFile(filepath.Join("testdata", "import", c.file))
		if err != nil {
			t.Fatal(err)
		}
		in := ImportInput{Format: c.format, Content: string(raw)}
		recs, problems, err := parseImport(in)
		if err != nil || len(problems) != c.problems {
			t.Errorf("%s: %v problems, %v", c.format, problems, err)
			continue
		}
		var got []string
		for _, r := range recs {
			got = append(got, describe(r))
		}
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n got %s\nwant %s", c.format, strings.Join(got, "\n     "), strings.Join(c.want, "\n     "))
		}
		// The preview checks every record as the import will, changing nothing.
		pre, err := e.v.Import(e.ctx, e.bob, "console", in, true)
		if err != nil || pre.Total != len(c.want) || len(pre.Problems) != c.problems || pre.Imported != 0 {
			t.Errorf("%s: preview %+v %v", c.format, pre, err)
		}
	}
	if list, _ := e.v.List(e.bob, Filter{}); len(list) != 0 {
		t.Fatal("a preview imports nothing")
	}
	// one of them imported for real: folders by name, secrets sealed, favourites kept
	raw, _ := os.ReadFile(filepath.Join("testdata", "import", "enpass.json"))
	done, err := e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatEnpassJSON, Content: string(raw)}, false)
	if err != nil || done.Imported != 3 {
		t.Fatal(done, err)
	}
	favs, _ := e.v.List(e.bob, Filter{Favourite: true})
	if len(favs) != 1 || favs[0].Name != "Example Mail" || favs[0].FolderID == "" || !favs[0].Summary.HasTOTP {
		t.Fatalf("imported: %+v", favs)
	}
	if fs, _ := e.v.Folders(e.bob); len(fs) == 0 {
		t.Fatal("no folder made")
	}
}

func TestImportFormatsRefuseOtherFiles(t *testing.T) {
	chrome := "name,url,username,password,note\nmail.example.com,https://mail.example.com/,bob,pw,\n"
	for _, f := range []string{FormatLastPassCSV, FormatAppleCSV, FormatDashlaneCSV, FormatProtonCSV, FormatNordPassCSV, FormatKeePassXCCSV,
		FormatRoboFormCSV, FormatZohoVaultCSV, FormatKeeperCSV, FormatEnpassJSON} {
		if _, _, err := parseImport(ImportInput{Format: f, Content: chrome}); !errors.Is(err, ErrInput) {
			t.Errorf("%s read a Chrome export: %v", f, err)
		}
	}
	// a TOTP in a form Beacon does not read is kept, hidden, rather than losing the login
	recs, _, err := parseImport(ImportInput{Format: FormatAppleCSV, Content: "Title,URL,Username,Password,Notes,OTPAuth\nA,https://a.example.com,u,p,,not-a-totp!\n"})
	if err != nil || len(recs) != 1 {
		t.Fatal(recs, err)
	}
	keepOddTOTP(&recs[0])
	if recs[0].in.Login.TOTP != nil || len(recs[0].in.Fields) != 1 || recs[0].in.Fields[0].Type != FieldHidden || str(recs[0].in.Fields[0].Value) != "not-a-totp!" {
		t.Fatalf("odd TOTP: %+v", recs[0].in)
	}
}

func TestCardExpiry(t *testing.T) {
	for in, want := range map[string]string{"06/30": "6/2030", "6/2030": "6/2030", "06 / 30": "6/2030", "2030-06": "6/2030", "June,2030": "6/2030",
		"12-2031": "12/2031", "062030": "6/2030", "13/30": "/", ",": "/", "": "/", "soon": "/"} {
		if m, y := expiry(in); m+"/"+y != want {
			t.Errorf("%q: %s/%s, want %s", in, m, y, want)
		}
	}
}
