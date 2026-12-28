package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/passwords"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/signedhead"
)

func TestTOTPVectors(t *testing.T) {
	// RFC 6238 appendix B, eight digits
	secret := base32NoPad("12345678901234567890")
	for _, c := range []struct {
		at   int64
		code string
		alg  string
		key  string
	}{
		{59, "94287082", "SHA1", secret},
		{1111111109, "07081804", "SHA1", secret},
		{20000000000, "65353130", "SHA1", secret},
		{59, "46119246", "SHA256", base32NoPad("12345678901234567890123456789012")},
		{59, "90693936", "SHA512", base32NoPad("1234567890123456789012345678901234567890123456789012345678901234")},
	} {
		uri := fmt.Sprintf("otpauth://totp/Example:alice?secret=%s&algorithm=%s&digits=8&period=30", c.key, c.alg)
		tp, err := ParseTOTP(uri)
		if err != nil {
			t.Fatal(err)
		}
		if got := tp.At(time.Unix(c.at, 0)); got.Code != c.code {
			t.Errorf("%s at %d: %s, want %s", c.alg, c.at, got.Code, c.code)
		}
	}
	if tp, err := ParseTOTP("jbsw y3dp ehpk 3pxp"); err != nil || tp.Digits != 6 || tp.Period != 30 {
		t.Fatal(tp, err)
	}
	if _, err := ParseTOTP("not base32!"); err == nil {
		t.Fatal("bad secret accepted")
	}
}

func base32NoPad(s string) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	var out strings.Builder
	bits, n := 0, 0
	for _, c := range []byte(s) {
		bits = bits<<8 | int(c)
		n += 8
		for n >= 5 {
			out.WriteByte(alphabet[(bits>>(n-5))&31])
			n -= 5
		}
	}
	if n > 0 {
		out.WriteByte(alphabet[(bits<<(5-n))&31])
	}
	return out.String()
}

func TestGenerator(t *testing.T) {
	g, err := Generate(GeneratorInput{Length: 32, MinDigits: 4, MinSymbols: 3, AvoidAmbiguous: true})
	if err != nil || len(g.Value) != 32 || g.EntropyBits < 150 {
		t.Fatal(g, err)
	}
	digits, symbols := 0, 0
	for _, c := range g.Value {
		switch {
		case strings.ContainsRune("0123456789", c):
			digits++
		case strings.ContainsRune(symbolSet, c):
			symbols++
		}
		if strings.ContainsRune("Il1O0o", c) && c != 'o' {
			t.Fatalf("ambiguous %q in %s", c, g.Value)
		}
	}
	if digits < 4 || symbols < 3 {
		t.Fatalf("minimums: %s", g.Value)
	}
	only := false
	if g, err := Generate(GeneratorInput{Length: 12, Uppercase: &only, Lowercase: &only, Symbols: &only}); err != nil || strings.Trim(g.Value, "0123456789") != "" {
		t.Fatal(g, err)
	}
	for _, bad := range []GeneratorInput{{Length: 4}, {Length: 129}, {Uppercase: &only, Lowercase: &only, Digits: &only, Symbols: &only},
		{Length: 5, MinDigits: 4, MinSymbols: 2}, {Type: "pin"}} {
		if _, err := Generate(bad); !errors.Is(err, ErrInput) {
			t.Errorf("%+v accepted", bad)
		}
	}
	sep := " "
	p, err := Generate(GeneratorInput{Type: "passphrase", Words: 5, Separator: &sep, Capitalise: true, IncludeNumber: true})
	if err != nil || len(strings.Split(p.Value, " ")) != 5 || p.Value[0] < 'A' || p.Value[0] > 'Z' || !strings.ContainsAny(p.Value, "0123456789") {
		t.Fatal(p, err)
	}
	// A word holding the separator would not split back out: with "-", t-shirt and its like are left out.
	all, hyphen := passwords.Words(), passphraseWords("-")
	if len(hyphen) != len(all)-4 || slices.Contains(hyphen, "t-shirt") || len(passphraseWords("")) != len(all) {
		t.Fatalf("words for -: %d of %d", len(hyphen), len(all))
	}
	p, err = Generate(GeneratorInput{Type: "passphrase", Words: 3})
	if err != nil || p.EntropyBits != round1(3*math.Log2(float64(len(hyphen)))) {
		t.Fatal(p, err)
	}
}

func TestUsernameGenerator(t *testing.T) {
	inList := map[string]bool{}
	for _, w := range passwords.Words() {
		inList[w] = true
	}
	w, err := Generate(GeneratorInput{Type: "username"})
	if err != nil || !inList[w.Value] || w.EntropyBits < 12 {
		t.Fatalf("a random word: %+v %v", w, err)
	}
	w, err = Generate(GeneratorInput{Type: "username", UsernameType: UsernameWord, Capitalise: true, IncludeNumber: true})
	word, number := w.Value[:len(w.Value)-4], w.Value[len(w.Value)-4:]
	if err != nil || strings.Trim(number, "0123456789") != "" || !inList[strings.ToLower(word[:1])+word[1:]] || word[0] < 'A' || word[0] > 'Z' || w.EntropyBits < 25 {
		t.Fatalf("a capitalised word with a number: %+v %v", w, err)
	}
	plus := regexp.MustCompile(`^first\.last\+[a-z0-9]{8}@example\.com$`)
	seen := map[string]bool{}
	for range 20 {
		g, err := Generate(GeneratorInput{Type: "username", UsernameType: UsernamePlusEmail, Email: " first.last@Example.COM "})
		if err != nil || !plus.MatchString(g.Value) || g.EntropyBits < 40 {
			t.Fatalf("a plus-addressed email: %+v %v", g, err)
		}
		seen[g.Value] = true
	}
	if len(seen) < 19 {
		t.Errorf("the random parts repeat: %d of 20 differ", len(seen))
	}
	g, err := Generate(GeneratorInput{Type: "username", UsernameType: UsernameCatchAll, Domain: "@Mail.Example.org."})
	if err != nil || !regexp.MustCompile(`^[a-z0-9]{8}@mail\.example\.org$`).MatchString(g.Value) {
		t.Fatalf("a catch-all email: %+v %v", g, err)
	}
	for _, bad := range []GeneratorInput{
		{Type: "username", UsernameType: "forwarded"},
		{Type: "username", UsernameType: UsernamePlusEmail},
		{Type: "username", UsernameType: UsernamePlusEmail, Email: "@example.com"},
		{Type: "username", UsernameType: UsernamePlusEmail, Email: "name@localhost"},
		{Type: "username", UsernameType: UsernamePlusEmail, Email: "na me@example.com"},
		{Type: "username", UsernameType: UsernamePlusEmail, Email: "name@exa_mple.com"},
		{Type: "username", UsernameType: UsernameCatchAll},
		{Type: "username", UsernameType: UsernameCatchAll, Domain: "example"},
		{Type: "username", UsernameType: UsernameCatchAll, Domain: "-bad.example.com"},
		{Type: "username", UsernameType: UsernameCatchAll, Domain: "exam ple.com"},
	} {
		if _, err := Generate(bad); !errors.Is(err, ErrInput) {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestSends(t *testing.T) {
	e := newEnv(t)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	iv := make([]byte, 12)
	_, _ = rand.Read(iv)
	ct := gcm.Seal(nil, iv, []byte(`{"text":"the vault door code is 4711"}`), nil)
	b64 := base64.RawURLEncoding.EncodeToString
	in := SendInput{Name: s("door"), Ciphertext: s(b64(ct)), IV: s(b64(iv)), Password: s("open sesame"), MaxViews: intp(2),
		DeletionAt: timep(e.clock().Add(48 * time.Hour)), ExpiresAt: timep(e.clock().Add(24 * time.Hour))}
	snd, err := e.v.CreateSend(e.ctx, e.bob, "console", in)
	if err != nil || !snd.HasPassword || !snd.Available || len(snd.ID) != 22 {
		t.Fatal(snd, err)
	}
	_, err = e.v.CreateSend(e.ctx, e.agent, "mcp", in)
	want(t, err, ErrDenied, "an agent without a grant on the personal vault")
	_, err = e.v.AccessSend(e.ctx, snd.ID, "", "192.0.2.1")
	want(t, err, ErrSendPassword, "no password")
	_, err = e.v.AccessSend(e.ctx, snd.ID, "wrong", "192.0.2.1")
	want(t, err, ErrSendWrongPassword, "wrong password")
	got, err := e.v.AccessSend(e.ctx, snd.ID, "open sesame", "192.0.2.1")
	if err != nil || got.Sender != "bob" || *got.ViewsLeft != 1 {
		t.Fatal(got, err)
	}
	ct2, _ := base64.RawURLEncoding.DecodeString(got.Ciphertext)
	iv2, _ := base64.RawURLEncoding.DecodeString(got.IV)
	if plain, err := gcm.Open(nil, iv2, ct2, nil); err != nil || !strings.Contains(string(plain), "4711") {
		t.Fatal("decrypt", err)
	}
	if _, err := e.v.AccessSend(e.ctx, snd.ID, "open sesame", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.AccessSend(e.ctx, snd.ID, "open sesame", "192.0.2.1")
	want(t, err, ErrSendGone, "past max views")
	list, _ := e.v.Sends(e.bob)
	if len(list) != 1 || list[0].Views != 2 || list[0].Available {
		t.Fatalf("list: %+v", list)
	}
	if list, _ := e.v.Sends(e.alice); len(list) != 0 {
		t.Fatal("Sends are their owner's")
	}
	err = e.v.DeleteSend(e.ctx, e.alice, "console", snd.ID)
	want(t, err, ErrNotFound, "delete another's Send")
	// expiry and deletion
	other, _ := e.v.CreateSend(e.ctx, e.bob, "console", SendInput{Ciphertext: s(b64(ct)), IV: s(b64(iv)), DeletionAt: timep(e.clock().Add(time.Hour))})
	e.advance(2 * time.Hour)
	_, err = e.v.AccessSend(e.ctx, other.ID, "", "192.0.2.2")
	want(t, err, ErrSendGone, "after deletion date")
	if res, _ := e.v.Sweep(e.ctx); res.Sends != 1 {
		t.Fatalf("sweep: %+v", res)
	}
	_, err = e.v.CreateSend(e.ctx, e.bob, "console", SendInput{Ciphertext: s("bad"), IV: s(b64(iv))})
	want(t, err, ErrInput, "bad ciphertext")
}

func intp(n int) *int              { return &n }
func timep(t time.Time) *time.Time { return &t }

func TestImportExportRoundTrip(t *testing.T) {
	e := newEnv(t)
	c := e.collection("Shared", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	bw := `{"encrypted":false,"folders":[{"id":"f1","name":"Work"}],"items":[
	 {"id":"1","folderId":"f1","type":1,"reprompt":0,"name":"Mail","notes":"n","favorite":true,
	  "fields":[{"name":"pin","value":"1234","type":1},{"name":"admin","value":"true","type":2}],
	  "login":{"uris":[{"match":0,"uri":"https://mail.example.com"}],"username":"bob","password":"pw-one-1","totp":"JBSWY3DPEHPK3PXP"},
	  "passwordHistory":[{"lastUsedDate":"2026-01-01T00:00:00Z","password":"pw-zero"}]},
	 {"id":"2","type":2,"name":"Note","notes":"secret note","secureNote":{"type":0}},
	 {"id":"3","type":3,"name":"Visa","card":{"cardholderName":"Bob","brand":"Visa","number":"4111111111111111","expMonth":"12","expYear":"2030","code":"123"}},
	 {"id":"4","type":4,"name":"Me","identity":{"firstName":"Bob","lastName":"Example","ssn":"000-00-0000"}},
	 {"id":"5","type":9,"name":"Odd"},
	 {"id":"6","type":1,"name":"Gone","deletedDate":"2026-01-01T00:00:00Z"}]}`
	pre, err := e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatBitwardenJSON, Content: bw}, true)
	if err != nil || pre.Total != 4 || pre.ByType[TypeLogin] != 1 || len(pre.Problems) != 1 || pre.Imported != 0 {
		t.Fatalf("preview: %+v %v", pre, err)
	}
	if list, _ := e.v.List(e.bob, Filter{}); len(list) != 0 {
		t.Fatal("a preview imports nothing")
	}
	done, err := e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatBitwardenJSON, Content: bw}, false)
	if err != nil || done.Imported != 4 {
		t.Fatal(done, err)
	}
	list, _ := e.v.List(e.bob, Filter{Favourite: true})
	if len(list) != 1 || list[0].FolderID == "" || list[0].Summary.Username != "bob" {
		t.Fatalf("imported: %+v", list)
	}
	r, _ := e.v.Reveal(e.ctx, e.bob, "console", list[0].ID, RevealInput{})
	if str(r.Login.Password) != "pw-one-1" || len(r.PasswordHistory) != 1 || len(r.Fields) != 2 || str(r.Fields[0].Value) != "1234" {
		t.Fatalf("revealed: %+v", r.Content)
	}
	// export the personal vault, protected, and import it again into the collection
	_, err = e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportEncryptedJSON, Password: "wrong", ExportPassword: "export-pass"})
	want(t, err, ErrPassword, "export with a wrong account password")
	ex, err := e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportEncryptedJSON, Password: "password-of-bob", ExportPassword: "export-pass"})
	if err != nil || ex.Items != 4 || strings.Contains(ex.Content, "pw-one-1") || !strings.Contains(ex.Content, `"passwordProtected": true`) {
		t.Fatalf("export: %v %v", ex.Items, err)
	}
	_, err = e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatBitwardenJSON, Content: ex.Content, Password: "nope", CollectionID: c.ID}, true)
	want(t, err, ErrPassword, "wrong export password")
	back, err := e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatBitwardenJSON, Content: ex.Content, Password: "export-pass", CollectionID: c.ID}, false)
	if err != nil || back.Imported != 4 {
		t.Fatal(back, err)
	}
	shared, _ := e.v.List(e.alice, Filter{Collection: c.ID, Type: TypeCard})
	if len(shared) != 1 || shared[0].Summary.CardLast4 != "1111" {
		t.Fatalf("round trip: %+v", shared)
	}
	// an API item survives a plain export through Beacon's extension
	api, _ := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeAPI, Name: s("API"), CollectionIDs: &[]string{c.ID},
		Content: Content{API: &API{Endpoint: s("https://api.example.com"), Method: s("post"), HeaderName: s("X-Key"), Secret: s("k-0123456789")}}})
	_, err = e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportJSON, Password: "password-of-bob", CollectionID: c.ID})
	want(t, err, ErrDenied, "export a collection one only edits")
	plain, err := e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportJSON, Password: "password-of-alice", CollectionID: c.ID})
	if err != nil || !strings.Contains(plain.Content, `"headerName": "X-Key"`) || !strings.Contains(plain.Content, "k-0123456789") {
		t.Fatalf("plain export: %v", err)
	}
	var doc bwExport
	if json.Unmarshal([]byte(plain.Content), &doc) != nil || len(doc.Collections) != 1 || doc.Items[0].OrganizationID == nil {
		t.Fatal("organisation export shape")
	}
	recs, _, err := parseBitwardenJSON([]byte(plain.Content), "")
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, r := range recs {
		if str(r.in.Name) == "API" && r.in.Type == TypeAPI && str(r.in.API.Method) == "POST" && str(r.in.API.Secret) == "k-0123456789" {
			found = true
		}
	}
	if !found || api.ID == "" {
		t.Fatal("the API item did not round-trip")
	}
}

func TestCSVAndKeePassImports(t *testing.T) {
	cases := map[string]struct {
		format, content string
		n               int
	}{
		"bitwarden": {FormatBitwardenCSV, "folder,favorite,type,name,notes,fields,reprompt,login_uri,login_username,login_password,login_totp\n" +
			"Work,1,login,Mail,,\"pin: 1\",0,\"https://a.example.com,https://b.example.com\",bob,pw,\nWork,,note,Memo,hello,,,,,,\n", 2},
		"1password": {FormatOnePasswordCSV, "Title,Url,Username,Password,OTPAuth,Favorite,Archived,Tags,Notes\nMail,https://mail.example.com,bob,pw,,true,false,Work,n\nOld,,,x,,false,true,,\n", 2},
		"chrome":    {FormatChromeCSV, "name,url,username,password,note\nmail.example.com,https://mail.example.com/,bob,pw,\n", 1},
		"firefox": {FormatFirefoxCSV, `"url","username","password","httpRealm","formActionOrigin","guid","timeCreated","timeLastUsed","timePasswordChanged"` +
			"\n\"https://mail.example.com\",\"bob\",\"pw\",,\"\",\"{x}\",\"1\",\"1\",\"1\"\n", 1},
		"keepass": {FormatKeePassXML, `<?xml version="1.0" encoding="utf-8"?><KeePassFile><Root><Group><Name>Root</Name>
			<Entry><String><Key>Title</Key><Value>Mail</Value></String><String><Key>UserName</Key><Value>bob</Value></String>
			<String><Key>Password</Key><Value ProtectInMemory="True">pw</Value></String><String><Key>API key</Key><Value Protected="True">k</Value></String>
			<History><Entry><String><Key>Title</Key><Value>Old title</Value></String></Entry></History></Entry>
			<Group><Name>Servers</Name><Entry><String><Key>Title</Key><Value>db</Value></String></Entry></Group>
			<Group><Name>Recycle Bin</Name><Entry><String><Key>Title</Key><Value>gone</Value></String></Entry></Group>
			</Group></Root></KeePassFile>`, 2},
	}
	for name, c := range cases {
		recs, problems, err := parseImport(ImportInput{Format: c.format, Content: c.content})
		if err != nil || len(recs) != c.n || len(problems) != 0 {
			t.Errorf("%s: %d records, %v problems, %v", name, len(recs), problems, err)
			continue
		}
		if c.format != FormatKeePassXML && c.format != FormatBitwardenCSV && str(recs[0].in.Login.Username) != "bob" {
			t.Errorf("%s: %+v", name, recs[0].in.Login)
		}
	}
	if recs, _, _ := parseImport(ImportInput{Format: FormatOnePasswordCSV, Content: cases["1password"].content}); recs[0].archived || !recs[1].archived {
		t.Fatalf("1Password's archived item comes in archived: %+v", recs)
	}
	recs, _, _ := parseImport(ImportInput{Format: FormatKeePassXML, Content: cases["keepass"].content})
	if recs[1].folder != "Servers" || len(recs[0].in.Fields) != 1 || recs[0].in.Fields[0].Type != FieldHidden {
		t.Fatalf("keepass: %+v", recs)
	}
	if _, _, err := parseImport(ImportInput{Format: FormatChromeCSV, Content: "a,b\n1,2\n"}); !errors.Is(err, ErrInput) {
		t.Fatal("wrong columns accepted")
	}
}

func TestReports(t *testing.T) {
	e := newEnv(t)
	mk := func(name, pw, uri string) Item {
		it, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s(name),
			Content: Content{Login: &Login{Username: s("bob"), Password: s(pw), URIs: []URI{{URI: uri}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	weak := mk("Router", "password", "http://192.0.2.1")
	mk("Wiki", "x7#Kq9!vR2$mPz-long", "https://wiki.example.com")
	mk("Chat", "x7#Kq9!vR2$mPz-long", "https://chat.example.com")
	r, err := e.v.Reports(e.ctx, e.bob, "console", ReportInput{})
	if err != nil || r.Checked != 3 || len(r.Weak) != 1 || r.Weak[0].ID != weak.ID || r.Weak[0].Username != "bob" || len(r.Reused) != 1 || r.Reused[0].Count != 2 ||
		len(r.Unsecured) != 1 || len(r.Old) != 0 || r.ExposedEnabled {
		t.Fatalf("report: %+v %v", r, err)
	}
	e.advance(400 * 24 * time.Hour)
	if r, _ := e.v.Reports(e.ctx, e.bob, "console", ReportInput{}); len(r.Old) != 3 {
		t.Fatalf("old: %+v", r.Old)
	}
	_, err = e.v.Reports(e.ctx, e.bob, "console", ReportInput{Exposed: true})
	want(t, err, ErrExposedOff, "exposed check off")

	var asked []string
	hibp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		sum := sha1.Sum([]byte("password"))
		h := strings.ToUpper(hex.EncodeToString(sum[:]))
		_, _ = fmt.Fprintf(w, "%s:42\r\n0000000000000000000000000000000000A:0\r\n", h[5:])
	}))
	defer hibp.Close()
	e.v.breaches = &passwords.Breaches{Base: hibp.URL, Client: hibp.Client(), Keep: time.Hour}
	e.v.UpdateSettings(nil, true, "", nil)
	r, err = e.v.Reports(e.ctx, e.bob, "console", ReportInput{Exposed: true})
	if err != nil || len(r.Exposed) != 1 || r.Exposed[0].Count != 42 {
		t.Fatalf("exposed: %+v %v", r.Exposed, err)
	}
	for _, a := range asked {
		if len(strings.TrimPrefix(a, "/range/")) != 5 {
			t.Fatalf("more than the prefix left Beacon: %s", a)
		}
	}
}

func TestMigrationFromTeamCredentials(t *testing.T) {
	e := newEnv(t)
	// write two credentials the way earlier versions did, under the same signed head
	legacy := func(id, kind, vault, endpoint, value, policy string, grants []legacyGrant) []byte {
		box, err := secrets.SealValue(e.v.aead, []byte(value), "beacon/team-credential/value/v1\x00"+id+"\x00"+endpoint)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(legacyRow{ID: id, Name: "legacy " + kind, Kind: kind, Vault: vault, Username: "svc", Endpoint: endpoint,
			Note: "from before", Policy: policy, Version: 3, Updated: e.clock().Add(-time.Hour), Grants: grants, Ciphertext: box})
		return b
	}
	agentRec, _ := e.db.Agent("duty-agent")
	apiID, pwID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	rows := map[string][]byte{
		apiID: legacy(apiID, "api", "", "https://api.example.com/v1", "tok-0123456789", "",
			[]legacyGrant{{Agent: "duty-agent", Owner: "alice", Created: agentRec.Created, Mode: "use", Until: e.clock().Add(time.Hour)}}),
		pwID: legacy(pwID, "database", "prod", "", "db-secret-pw", "read",
			[]legacyGrant{{Agent: "duty-agent", Owner: "alice", Created: agentRec.Created, Mode: "read", Until: e.clock().Add(time.Hour)}}),
	}
	var head signedhead.Head
	err := e.db.Storage().Update(func(tx kv.Tx) error {
		for k, v := range rows {
			if err := tx.Put(bucket, []byte(k), v); err != nil {
				return err
			}
		}
		var err error
		head, err = e.v.head.Commit(tx, rows, nil)
		return err
	})
	if err != nil || e.v.head.AfterCommit(head) != nil {
		t.Fatal(err)
	}
	v := e.open() // migrates
	cs, _ := v.Collections(e.alice)
	if len(cs) != 2 || cs[0].Name != "prod" || cs[1].Name != "Team credentials" {
		t.Fatalf("collections: %+v", cs)
	}
	got, err := v.Get(e.alice, apiID)
	if err != nil || got.Type != TypeAPI || got.Summary.Endpoint != "https://api.example.com/v1" || got.Revision != 4 {
		t.Fatalf("api item: %+v %v", got, err)
	}
	list, _ := v.List(e.agent, Filter{})
	if len(list) != 2 {
		t.Fatalf("grants kept: %+v", list)
	}
	r, err := v.Reveal(e.ctx, e.agent, "mcp", pwID, RevealInput{Reason: "migration check"})
	if err != nil || r.Type != TypeLogin || str(r.Login.Password) != "db-secret-pw" || str(r.Login.Username) != "svc" || str(r.Notes) != "from before" {
		t.Fatalf("login item: %+v %v", r, err)
	}
	// opening again migrates nothing more
	v2 := e.open()
	if cs, _ := v2.Collections(e.alice); len(cs) != 2 {
		t.Fatal("migrated twice")
	}
}

// TestInactiveTwoFactorReport: with the check on, logins for sites 2fa.directory lists as offering an
// authenticator app (by host, base domain or an additional domain) and keeping no TOTP secret are
// reported with the site's page on turning it on; one with a secret is not, nor anything else. The list
// is read once a day, and a failure to read it says so without failing the report.
func TestInactiveTwoFactorReport(t *testing.T) {
	e := newEnv(t)
	login := func(name, uri, totp string) Item {
		l := &Login{Username: s("bob"), Password: s("x7#Kq9!vR2$mPz-long"), URIs: []URI{{URI: uri}}}
		if totp != "" {
			l.TOTP = s(totp)
		}
		it, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s(name), Content: Content{Login: l}})
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	shop := login("Shop", "https://www.shop.example.com/sign-in", "")
	mail := login("Mail", "https://mail.example.org", "")
	login("Bank", "https://bank.example.net", "JBSWY3DPEHPK3PXP")
	login("Intranet", "https://intranet.example.edu", "")

	reads := 0
	up := true
	dir := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reads++
		if !up {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `[["Shop",{"domain":"example.com","documentation":"https://help.example.com/2fa"}],`+
			`["Mail",{"domain":"mail.example.net","additional-domains":["mail.example.org"],"documentation":"javascript:alert(1)"}],`+
			`["Bank",{"domain":"bank.example.net","documentation":"https://bank.example.net/2fa"}],["Odd",{"documentation":"https://x.example"}]]`)
	}))
	defer dir.Close()
	e.v.web, e.v.d.TwoFactorDirectory = dir.Client(), dir.URL

	r, err := e.v.Reports(e.ctx, e.bob, "console", ReportInput{})
	if err != nil || r.TwoFactorEnabled || r.InactiveTwoFactor != nil || reads != 0 {
		t.Fatalf("off: %+v %v (read %d)", r.InactiveTwoFactor, err, reads)
	}
	e.v.SetTwoFactorCheck(true)
	r, err = e.v.Reports(e.ctx, e.bob, "console", ReportInput{})
	if err != nil || !r.TwoFactorEnabled || len(r.InactiveTwoFactor) != 2 {
		t.Fatalf("on: %+v %v", r.InactiveTwoFactor, err)
	}
	got := map[string]InactiveTwoFactorItem{}
	for _, x := range r.InactiveTwoFactor {
		got[x.ID] = x
	}
	if x := got[shop.ID]; x.Domain != "example.com" || x.Documentation != "https://help.example.com/2fa" {
		t.Errorf("by base domain: %+v", x)
	}
	if x := got[mail.ID]; x.Domain != "mail.example.org" || x.Documentation != "" {
		t.Errorf("by an additional domain, without a page that is not https: %+v", x)
	}
	if _, err := e.v.Reports(e.ctx, e.bob, "console", ReportInput{}); err != nil || reads != 1 {
		t.Fatalf("read again within the day: %d %v", reads, err)
	}
	e.advance(25 * time.Hour)
	up = false
	if r, err := e.v.Reports(e.ctx, e.bob, "console", ReportInput{}); err != nil || r.TwoFactorUnavailable || len(r.InactiveTwoFactor) != 2 || reads != 2 {
		t.Fatalf("the day-old copy when the list cannot be read: %+v %v %d", r, err, reads)
	}
	e2 := newEnv(t)
	e2.v.web, e2.v.d.TwoFactorDirectory = dir.Client(), dir.URL
	e2.v.SetTwoFactorCheck(true)
	if r, err := e2.v.Reports(e2.ctx, e2.bob, "console", ReportInput{}); err != nil || !r.TwoFactorUnavailable || r.InactiveTwoFactor != nil {
		t.Fatalf("no copy at all: %+v %v", r, err)
	}
}

// TestBreaches: without the owner's key the report is off; with it, the account goes to Have I Been
// Pwned with the key, fabricated breaches are left out, the rest come newest first, and each lists the
// caller's logins under that account for the breached site whose password is older than the breach.
// An account in no breach has none; a refusal is an upstream error; agents may not ask.
func TestBreaches(t *testing.T) {
	e := newEnv(t)
	login := func(name, user, uri string) Item {
		it, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s(name),
			Content: Content{Login: &Login{Username: s(user), Password: s("x7#Kq9!vR2$mPz-long"), URIs: []URI{{URI: uri}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	shop := login("Shop", "Bob@Example.com", "https://www.shop.example.com")
	login("Forum", "someone-else@example.com", "https://forum.example.org")
	login("Forum (bob)", "bob@example.com", "https://forum.example.org")

	if _, err := e.v.Breaches(e.ctx, e.bob, "console", "bob@example.com"); !errors.Is(err, ErrBreachOff) {
		t.Fatalf("without a key: %v", err)
	}
	var asked []string
	hibp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.EscapedPath()+" "+r.Header.Get("hibp-api-key"))
		switch r.URL.EscapedPath() {
		case "/breachedaccount/nobody@example.com":
			http.NotFound(w, r)
		case "/breachedaccount/bob@example.com":
			_, _ = io.WriteString(w, `[{"Name":"Shop","Title":"Shop","Domain":"shop.example.com","BreachDate":"2099-01-02","PwnCount":1000,"DataClasses":["Email addresses","Passwords"],"IsVerified":true},`+
				`{"Name":"Old","Title":"Old forum","Domain":"forum.example.org","BreachDate":"2001-05-06","PwnCount":50,"DataClasses":["Passwords"],"IsVerified":true},`+
				`{"Name":"Fake","Title":"Fake","Domain":"","BreachDate":"2020-01-01","IsFabricated":true}]`)
		default:
			http.Error(w, "unauthorised", http.StatusUnauthorized)
		}
	}))
	defer hibp.Close()
	e.v.web, e.v.d.BreachAPI = hibp.Client(), hibp.URL
	e.v.SetBreachKey("key-1")
	r, err := e.v.Breaches(e.ctx, e.bob, "console", " bob@example.com ")
	if err != nil || len(r.Breaches) != 2 || r.Breaches[0].Name != "Shop" || r.Breaches[1].Name != "Old" {
		t.Fatalf("breaches: %+v %v", r, err)
	}
	if b := r.Breaches[0]; len(b.Items) != 1 || b.Items[0].ID != shop.ID || !b.Verified || len(b.DataClasses) != 2 {
		t.Errorf("the shop's breach, after the password was set: %+v", b)
	}
	if b := r.Breaches[1]; len(b.Items) != 0 {
		t.Errorf("a breach older than the password: %+v", b.Items)
	}
	if len(asked) != 1 || asked[0] != "/breachedaccount/bob@example.com key-1" {
		t.Errorf("asked: %v", asked)
	}
	if r, err := e.v.Breaches(e.ctx, e.bob, "console", "nobody@example.com"); err != nil || len(r.Breaches) != 0 {
		t.Errorf("in no breach: %+v %v", r, err)
	}
	if _, err := e.v.Breaches(e.ctx, e.bob, "console", "refused@example.com"); !errors.Is(err, ErrUpstream) {
		t.Errorf("refused: %v", err)
	}
	for _, bad := range []string{"", "a/b", strings.Repeat("a", 255)} {
		if _, err := e.v.Breaches(e.ctx, e.bob, "console", bad); err == nil || errors.Is(err, ErrUpstream) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := e.v.Breaches(e.ctx, e.agent, "api", "bob@example.com"); !errors.Is(err, ErrDenied) {
		t.Errorf("an agent: %v", err)
	}
}
