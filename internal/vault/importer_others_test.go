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

// TestCSVImportFormats: Passbolt, mSecure, Avira, True Key, Myki, Buttercup and Padlock, as Bitwarden's
// importers read them, the columns they have no place for kept as custom fields.
func TestCSVImportFormats(t *testing.T) {
	checkImports(t, []importCase{
		{"Passbolt", FormatPassboltCSV, "passbolt.csv", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com notes=Recovery codes in the safe",
			"login Example Shop folder=Shopping/Online user=alice pw=Shop-pass-2 uri=https://shop.example.com",
		}, 0},
		{"mSecure", FormatMSecureCSV, "msecure.csv", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com field=Security answer(hidden):blue notes=Recovery codes\\nin the safe",
			"login Example Shop user=alice || shop pw=Shop|pass|2 uri=https://shop.example.com",
			"card Travel card folder=Finance card=Alice Example//4111111111111111/123/6/2030 field=PIN(hidden):4321 field=Issuing Bank(text):Example Bank notes=Backup card",
			"note Bank Accounts: Current account folder=Finance field=Account Number(hidden):12345678 field=Branch(text):Exampleton",
		}, 0},
		{"Avira", FormatAviraCSV, "avira.csv", []string{
			"login Example Mail user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com field=Secondary username(text):alice",
			"login shop.example.com user=alice pw=Shop-pass-2 uri=https://shop.example.com",
		}, 0},
		{"True Key", FormatTrueKeyCSV, "truekey.csv", []string{
			"login Example Mail fav user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com notes=Recovery codes in the safe",
			"card Travel card card=Alice Example//4111111111111111//6/2030 notes=Backup card",
			"note Office door notes=Door code 4512",
			"note Driving licence field=number(text):DL-1234 notes=Renew in May",
		}, 0},
		{"Myki accounts", FormatMykiCSV, "myki/accounts.csv", []string{
			"login Example Mail user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=tags(text):personal notes=Recovery codes in the safe",
		}, 0},
		{"Myki cards", FormatMykiCSV, "myki/cards.csv", []string{"card Travel card card=Alice Example//4111111111111111/123/6/2030 notes=Backup card"}, 0},
		{"Myki ID cards", FormatMykiCSV, "myki/idcards.csv", []string{
			"identity Passport id=/Alice/Q/Example/////GB///123456789 field=idIssuanceDate(text):01/01/2025 field=idExpirationDate(text):01/01/2035",
			"identity Tax number id=/Alice/Q/Example/////GB/// field=Tax Number(hidden):TX-555",
		}, 0},
		{"Buttercup", FormatButtercupCSV, "buttercup.csv", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=Recovery PIN(hidden):2468 field=Account ID(text):A-1001 notes=Recovery codes in the safe",
			"login Example Shop folder=Shopping/Online user=alice pw=Shop-pass-2 uri=https://shop.example.com",
		}, 0},
		{"Padlock", FormatPadlockCSV, "padlock.csv", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com field=Recovery PIN(hidden):2468 field=Account ID(text):A-1001",
			"login Example Shop user=alice pw=Shop-pass-2 uri=https://shop.example.com",
		}, 0},
	})
	// Each refuses a Chrome export, which is none of them.
	chrome := "name,url,username,password,note\nmail.example.com,https://mail.example.com/,bob,pw,\n"
	for _, f := range []string{FormatMSecureCSV, FormatAviraCSV, FormatTrueKeyCSV, FormatMykiCSV, FormatButtercupCSV, FormatPadlockCSV, FormatPassboltCSV} {
		if _, _, err := parseImport(ImportInput{Format: f, Content: chrome}); !errors.Is(err, ErrInput) {
			t.Errorf("%s read a Chrome export: %v", f, err)
		}
	}
}

// TestJSONAndTextImportFormats: Psono and Password Boss (its current export and the older one) JSON,
// and Kaspersky Password Manager's text export, as Bitwarden's importers read them.
func TestJSONAndTextImportFormats(t *testing.T) {
	checkImports(t, []importCase{
		{"Psono", FormatPsonoJSON, "psono.json", []string{
			"login Example Shop 2FA totp notes=Backup codes in the safe",
			"note Office door notes=Door code 4512",
			"note Deploy settings field=REGION(text):eu-west field=API_SECRET(hidden):Api-secret-8 notes=For the staging deploy",
			"note Mail key field=Name(text):Alice Example field=Email(text):alice@example.com field=Private key(hidden):-----BEGIN PGP PRIVATE KEY BLOCK-----\nexample\n-----END PGP PRIVATE KEY BLOCK----- notes=-----BEGIN PGP PUBLIC KEY BLOCK-----\\nexample\\n-----END PGP PUBLIC KEY BLOCK-----",
			"login Example Docs uri=https://docs.example.com",
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com field=auto_submit(boolean):true field=url_filter(text):mail.example.com notes=Recovery codes in the safe",
			"login Example VPN folder=Email/Work user=alice pw=Vpn-pass-6",
		}, 0},
		{"Password Boss", FormatPasswordBossJSON, "passwordboss.json", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=email(text):alice.backup@example.com field=accountType(text):personal field=Recovery PIN(hidden):2468 field=Account ID(text):A-1001 field=Tags(text):personal, mail notes=Recovery codes in the safe",
			"card Travel card card=Alice Example//4111111111111111/123/6/2030 field=Issuing Bank(text):Example Bank field=PIN(hidden):4321 notes=Backup card",
			"note Office door notes=Door code 4512",
		}, 0},
		{"Password Boss's older export", FormatPasswordBossJSON, "passwordboss_legacy.json", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com field=Account ID(text):A-1001 notes=Recovery codes\\nin the safe",
			"card Travel card card=Alice Example//4111111111111111/123/6/2030",
		}, 0},
		{"Passman", FormatPassmanJSON, "passman.json", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=Email(text):alice.backup@example.com field=Recovery PIN(hidden):2468 field=Account ID(text):A-1001 notes=Recovery codes in the safe",
			"login Example Shop user=alice@example.com pw=Shop-pass-2 uri=https://shop.example.com",
		}, 1},
		{"Kaspersky", FormatKasperskyTXT, "kaspersky.txt", []string{
			"login Example Mail: Personal user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com notes=Recovery codes in the safe\\nand a second line",
			"login Example Shop user=alice pw=Shop-pass-2 uri=https://shop.example.com",
			"login Example VPN user=alice pw=Vpn-pass-6",
			"note Office door notes=Door code 4512\\nBack door: 7788",
		}, 0},
	})
	// A TOTP of another period, length and algorithm is kept with them.
	recs, _, err := parseImport(ImportInput{Format: FormatPsonoJSON, Content: sample(t, "psono.json")})
	if err != nil {
		t.Fatal(err)
	}
	if totp, err := ParseTOTP(str(recs[0].in.Login.TOTP)); err != nil || totp.Period != 60 || totp.Digits != 8 || totp.Algorithm != "SHA256" {
		t.Fatalf("TOTP: %+v %v", totp, err)
	}
	for _, c := range []struct{ format, content string }{
		{FormatPsonoJSON, sample(t, "enpass.json")},
		{FormatPsonoJSON, "[]"},
		{FormatPasswordBossJSON, sample(t, "psono.json")},
		{FormatPassmanJSON, sample(t, "psono.json")},
		{FormatPassmanJSON, "[]"},
		{FormatKasperskyTXT, sample(t, "lastpass.csv")},
		{FormatKasperskyTXT, sample(t, "psono.json")},
	} {
		if _, _, err := parseImport(ImportInput{Format: c.format, Content: c.content}); !errors.Is(err, ErrInput) {
			t.Errorf("%s read another file: %v", c.format, err)
		}
	}
}

// TestTeamImportFormats: Delinea Secret Server, Netwrix Password Secure, Password Safe, Codebook and
// LogMeOnce, as Bitwarden's importers read them.
func TestTeamImportFormats(t *testing.T) {
	checkImports(t, []importCase{
		{"Delinea", FormatDelineaCSV, "delinea.csv", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com notes=Recovery codes in the safe",
			"note db1 folder=Servers/Databases field=Username(text):postgres field=Password(hidden):Db-pass-4 field=Domain(text):example.com field=Machine(text):db1.example.com notes=Primary database",
		}, 0},
		{"Netwrix", FormatNetwrixCSV, "netwrix.csv", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 totp uri=https://mail.example.com field=DataTags(text):mail field=EMail-Adresse(text):alice@example.com notes=Recovery codes in the safe",
			"login Router folder=Servers user=admin pw=Router-pass-3 uri=https://router.example.com",
		}, 0},
		{"Password Safe", FormatPasswordSafeXML, "pwsafe.xml", []string{
			"login Example Mail folder=Personal/Email user=alice pw=Mail-pass-1 uri=https://mail.example.com field=Email(text):alice@example.com notes=Recovery codes\\nin the safe",
			"login Example Shop user=alice@example.com pw=Shop-pass-2 uri=https://shop.example.com",
		}, 0},
		{"Codebook", FormatCodebookCSV, "codebook.csv", []string{
			"login Example Mail folder=Email fav user=alice pw=Mail-pass-1 totp uri=https://mail.example.com field=Email(text):alice@example.com field=PIN(hidden):2468 notes=Recovery codes in the safe",
			"login Example Shop folder=Shopping user=alice@example.com pw=Shop-pass-2 uri=https://shop.example.com field=Phone(text):+44 20 7946 0000 field=Account(text):A-1001 field=Date(text):2025-12-01",
		}, 0},
		{"LogMeOnce", FormatLogMeOnceCSV, "logmeonce.csv", []string{
			"login Example Mail folder=Email user=alice@example.com pw=Mail-pass-1 uri=https://mail.example.com field=note(text):Recovery codes in the safe",
			"login Example Shop user=alice pw=Shop-pass-2 uri=https://shop.example.com",
		}, 0},
	})
	// A Netwrix export with each row quoted once more as a whole is read inside.
	wrapped := "\"Organisationseinheit;Beschreibung;Benutzername;Passwort\"\n\"Email;\"\"Example Mail\"\";alice;Mail-pass-1\"\n"
	recs, _, err := parseImport(ImportInput{Format: FormatNetwrixCSV, Content: wrapped})
	if err != nil || len(recs) != 1 || describe(recs[0]) != "login Example Mail folder=Email user=alice pw=Mail-pass-1" {
		t.Fatalf("wrapped Netwrix: %v %v", recs, err)
	}
	chrome := "name,url,username,password,note\nmail.example.com,https://mail.example.com/,bob,pw,\n"
	for _, c := range []struct{ format, content string }{
		{FormatDelineaCSV, chrome}, {FormatNetwrixCSV, chrome}, {FormatCodebookCSV, chrome}, {FormatLogMeOnceCSV, chrome},
		{FormatPasswordSafeXML, sample(t, "keepass1.xml")},
	} {
		if _, _, err := parseImport(ImportInput{Format: c.format, Content: c.content}); !errors.Is(err, ErrInput) {
			t.Errorf("%s read another file: %v", c.format, err)
		}
	}
}

// TestImportedSecretsStayHidden: a hidden field's value of several lines, or long, stays a hidden field
// rather than going to the notes as a plain one's does.
func TestImportedSecretsStayHidden(t *testing.T) {
	r := newRecord(TypeNote, "Deploy key")
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\n" + strings.Repeat("A", 300) + "\n-----END OPENSSH PRIVATE KEY-----"
	r.field("Private key", key, true)
	r.field("Comment", "line one\nline two", false)
	r.field("Huge", strings.Repeat("x", 6000), true) // beyond a field: the notes, as before
	if len(r.in.Fields) != 1 || r.in.Fields[0].Type != FieldHidden || str(r.in.Fields[0].Value) != key {
		t.Fatalf("fields: %+v", r.in.Fields)
	}
	if n := str(r.in.Notes); !strings.HasPrefix(n, "Comment: line one\nline two\nHuge: x") || strings.Contains(n, "PRIVATE KEY") {
		t.Fatalf("notes: %q", n[:min(len(n), 80)])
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
