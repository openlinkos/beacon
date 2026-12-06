package vault

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/webauthn"
)

// privBytes is a P-256 private key's scalar.
func privBytes(t *testing.T, key *ecdsa.PrivateKey) []byte {
	t.Helper()
	b, err := key.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// passkeyFor makes a passkey for db.example.com in the item, and answers its credential as the relying
// party checked it.
func (e *env) passkeyFor(p store.Principal, itemID string) (PasskeyCreated, webauthn.Credential) {
	e.t.Helper()
	challenge := bytes.Repeat([]byte{1}, 32)
	out, err := e.v.CreatePasskey(e.ctx, p, "console", PasskeyInput{Origin: "https://db.example.com", RP: PasskeyRP{ID: "db.example.com", Name: "DB"},
		User: PasskeyUser{ID: webauthn.Encode([]byte("user-1")), Name: "app"}, Challenge: webauthn.Encode(challenge), ItemID: itemID})
	if err != nil {
		e.t.Fatal(err)
	}
	raw, _ := json.Marshal(out.Credential)
	reg, err := webauthn.ParseRegistration(raw)
	if err != nil {
		e.t.Fatal(err)
	}
	cred, err := dbRP.VerifyRegistration(reg, challenge, true)
	if err != nil {
		e.t.Fatal(err)
	}
	return out, cred
}

var dbRP = webauthn.RelyingParty{ID: "db.example.com", Origin: "https://db.example.com"}

// signs has p sign a sign-in with the item's passkey and checks it as the relying party would, answering
// the counter.
func (e *env) signs(p store.Principal, itemID, credID string, publicKey []byte) (uint32, error) {
	e.t.Helper()
	challenge := make([]byte, 32)
	_, _ = rand.Read(challenge)
	as, err := e.v.SignPasskey(e.ctx, p, "console", itemID, credID, PasskeySignInput{Origin: "https://db.example.com", Challenge: webauthn.Encode(challenge)})
	if err != nil {
		return 0, err
	}
	raw, _ := json.Marshal(as)
	parsed, err := webauthn.ParseAssertion(raw)
	if err != nil {
		e.t.Fatal(err)
	}
	got, err := dbRP.VerifyAssertion(parsed, challenge, publicKey, true)
	if err != nil {
		e.t.Fatalf("the relying party refuses the assertion: %v", err)
	}
	return got.SignCount, nil
}

// TestPasskeysKept: who may see, use, change and copy a login's passkeys, and that the private key is in
// no answer, whoever asks: a person's reveal, an agent's read, a clone.
func TestPasskeysKept(t *testing.T) {
	e := newEnv(t)
	ops := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit},
		Member{Kind: MemberPerson, Name: "carol", Permission: PermViewWithoutSecrets})
	db := e.login(e.alice, "Database", ops.ID)
	made, cred := e.passkeyFor(e.alice, db.ID)
	credID := made.Credential.ID
	if made.Item.ID != db.ID || len(made.Item.Summary.Passkeys) != 1 || made.Item.Summary.Passkeys[0].RPID != "db.example.com" {
		t.Fatalf("the login: %+v", made.Item)
	}
	var der []byte
	if err := e.v.read(e.alice, func(st *state, _ who) error {
		keys, err := e.v.unsealKeys(st.item(db.ID))
		der = keys[credID]
		return err
	}); err != nil || len(der) == 0 {
		t.Fatalf("the sealed key: %v", err)
	}
	key, _ := es256Key(der)
	forms := []string{base64.StdEncoding.EncodeToString(der), base64.RawURLEncoding.EncodeToString(der), hex.EncodeToString(privBytes(t, key))}
	noKey := func(what string, v any) {
		t.Helper()
		b, _ := json.Marshal(v)
		for _, f := range forms {
			if strings.Contains(string(b), f) {
				t.Fatalf("%s carries the private key: %s", what, b)
			}
		}
	}

	// bob (edit) uses it; carol (view without secrets) sees it but cannot; an agent never can.
	if n, err := e.signs(e.bob, db.ID, credID, cred.PublicKey); err != nil || n != 1 {
		t.Fatalf("bob signing: %d %v", n, err)
	}
	if _, err := e.signs(e.carol, db.ID, credID, cred.PublicKey); !errors.Is(err, ErrDenied) {
		t.Fatalf("carol signing: %v", err)
	}
	seen, err := e.v.Get(e.carol, db.ID)
	if err != nil || len(seen.Login.Passkeys) != 1 || seen.Login.Passkeys[0].UserName != "app" || seen.Login.Passkeys[0].Counter != 1 {
		t.Fatalf("carol's view: %+v %v", seen.Login, err)
	}
	noKey("carol's view", seen)
	if _, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "duty-agent", ItemID: db.ID, Mode: ModeRead, Until: e.clock().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	read, err := e.v.Reveal(e.ctx, e.agent, "mcp", db.ID, RevealInput{Reason: "check the passkey"})
	if err != nil || len(read.Login.Passkeys) != 1 || read.Login.Password == nil {
		t.Fatalf("the agent's read: %+v %v", read.Login, err)
	}
	noKey("an agent's read", read)
	listed, err := e.v.List(e.agent, Filter{})
	if err != nil || len(listed) != 1 || len(listed[0].Summary.Passkeys) != 1 {
		t.Fatalf("the agent's list: %+v %v", listed, err)
	}
	if _, err := e.signs(e.agent, db.ID, credID, cred.PublicKey); !errors.Is(err, ErrDenied) {
		t.Fatalf("an agent signing: %v", err)
	}
	if _, err := e.v.CreatePasskey(e.ctx, e.agent, "mcp", PasskeyInput{}); !errors.Is(err, ErrDenied) {
		t.Fatalf("an agent making a passkey: %v", err)
	}
	revealed, err := e.v.Reveal(e.ctx, e.alice, "console", db.ID, RevealInput{})
	if err != nil {
		t.Fatal(err)
	}
	noKey("a reveal", revealed)

	// An edit keeps the passkey and its key; a clone leaves both out.
	if _, err := e.v.UpdateItem(e.ctx, e.alice, "console", db.ID, ItemInput{Revision: revealed.Revision, Content: Content{Login: &Login{Password: s("New-Password-7")}}}); err != nil {
		t.Fatal(err)
	}
	if n, err := e.signs(e.alice, db.ID, credID, cred.PublicKey); err != nil || n != 2 {
		t.Fatalf("after an edit: %d %v", n, err)
	}
	copied, err := e.v.Clone(e.ctx, e.alice, "console", db.ID, CloneInput{})
	if err != nil || len(copied.Summary.Passkeys) != 0 {
		t.Fatalf("the clone: %+v %v", copied.Summary, err)
	}
	if _, err := e.signs(e.alice, copied.ID, credID, cred.PublicKey); !errors.Is(err, ErrNotFound) {
		t.Fatalf("signing with the clone: %v", err)
	}

	// The counter is no edit: the revision stays, so an editor open on the login still saves.
	now, _ := e.v.Get(e.alice, db.ID)
	if _, err := e.signs(e.bob, db.ID, credID, cred.PublicKey); err != nil {
		t.Fatal(err)
	}
	if after, _ := e.v.Get(e.alice, db.ID); after.Revision != now.Revision || after.Login.Passkeys[0].Counter != 3 {
		t.Fatalf("after a use: revision %d, was %d; %+v", after.Revision, now.Revision, after.Login.Passkeys)
	}

	// In the trash, nothing signs. Edit deletes a passkey, with its key; view without secrets does not.
	if _, err := e.v.Trash(e.ctx, e.alice, "console", db.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.signs(e.alice, db.ID, credID, cred.PublicKey); !errors.Is(err, ErrInput) {
		t.Fatalf("signing from the trash: %v", err)
	}
	if _, err := e.v.Restore(e.ctx, e.alice, "console", db.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.DeletePasskey(e.ctx, e.carol, "console", db.ID, credID); !errors.Is(err, ErrDenied) {
		t.Fatalf("carol deleting: %v", err)
	}
	if it, err := e.v.DeletePasskey(e.ctx, e.bob, "console", db.ID, credID); err != nil || len(it.Summary.Passkeys) != 0 {
		t.Fatalf("bob deleting: %+v %v", it, err)
	}
	if err := e.v.read(e.alice, func(st *state, _ who) error {
		if len(st.item(db.ID).Keys) != 0 {
			return fmt.Errorf("a key is left")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	entries, _, _ := e.db.AuditQuery(store.AuditFilter{Target: db.ID})
	var actions []string
	for _, en := range entries {
		if strings.HasPrefix(en.Action, "vault.passkey.") {
			actions = append(actions, en.Actor+" "+en.Action)
		}
	}
	if strings.Join(actions, ",") != "bob vault.passkey.delete,bob vault.passkey.sign,alice vault.passkey.sign,bob vault.passkey.sign,alice vault.passkey.create" {
		t.Fatalf("the records: %v", actions)
	}
}

// TestPasskeysImportExport: a passkey leaves Beacon with its private key only in a password-protected
// export, and comes back from one, or from Bitwarden's own JSON, able to sign as before.
func TestPasskeysImportExport(t *testing.T) {
	e := newEnv(t)
	ops := e.collection("Ops")
	db := e.login(e.alice, "Database", ops.ID)
	made, cred := e.passkeyFor(e.alice, db.ID)

	plain, err := e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportJSON, CollectionID: ops.ID, Password: "password-of-alice"})
	if err != nil || plain.PasskeysLeftOut != 1 || strings.Contains(plain.Content, "fido2Credentials") {
		t.Fatalf("a plain export: %+v %v", plain.PasskeysLeftOut, err)
	}
	csv, err := e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportCSV, CollectionID: ops.ID, Password: "password-of-alice"})
	if err != nil || csv.PasskeysLeftOut != 1 {
		t.Fatalf("a CSV export: %+v %v", csv.PasskeysLeftOut, err)
	}
	sealed, err := e.v.Export(e.ctx, e.alice, "console", ExportInput{Format: ExportEncryptedJSON, CollectionID: ops.ID, Password: "password-of-alice", ExportPassword: "export-pw-1"})
	if err != nil || sealed.PasskeysLeftOut != 0 {
		t.Fatalf("a protected export: %v", err)
	}
	var file bwExport
	_ = json.Unmarshal([]byte(sealed.Content), &file)
	inner, err := decryptProtected(file, "export-pw-1")
	if err != nil {
		t.Fatal(err)
	}
	var ex bwExport
	if err := json.Unmarshal(inner, &ex); err != nil {
		t.Fatal(err)
	}
	f := ex.Items[0].Login.Fido2Credentials
	if len(f) != 1 || f[0].RPID != "db.example.com" || f[0].Counter != "0" || f[0].Discoverable != "true" || f[0].KeyAlgorithm != "ECDSA" ||
		!guidRE.MatchString(f[0].CredentialID) || f[0].UserHandle == nil || *f[0].UserHandle != webauthn.Encode([]byte("user-1")) {
		t.Fatalf("the exported passkey: %+v", f)
	}

	// Into bob's own vault: the same credential, signing with the same key.
	got, err := e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatBitwardenJSON, Content: sealed.Content, Password: "export-pw-1"}, false)
	if err != nil || got.Imported != 1 || len(got.Problems) != 0 {
		t.Fatalf("the import: %+v %v", got, err)
	}
	mine, _ := e.v.List(e.bob, Filter{Collection: "personal"})
	if len(mine) != 1 || len(mine[0].Summary.Passkeys) != 1 || mine[0].Summary.Passkeys[0].CredentialID != made.Credential.ID {
		t.Fatalf("bob's login: %+v", mine)
	}
	if n, err := e.signs(e.bob, mine[0].ID, made.Credential.ID, cred.PublicKey); err != nil || n != 1 {
		t.Fatalf("signing with the imported passkey: %d %v", n, err)
	}

	// Bitwarden's own JSON: a GUID or "b64." credential ID, its values as strings, and a passkey Beacon
	// cannot keep (RSA), which is left out with the login kept.
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecDER, _ := x509.MarshalPKCS8PrivateKey(ec)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	rsaDER, _ := x509.MarshalPKCS8PrivateKey(rsaKey)
	bw := fmt.Sprintf(`{"encrypted": false, "folders": [], "items": [{"type": 1, "name": "Shop", "login": {"username": "alice", "uris": [{"uri": "https://shop.example.com"}],
		"fido2Credentials": [
		  {"credentialId": "8d0b8f7e-2c1d-4b0a-9f3e-1a2b3c4d5e6f", "keyType": "public-key", "keyAlgorithm": "ECDSA", "keyCurve": "P-256", "keyValue": %q,
		   "rpId": "shop.example.com", "userHandle": "dXNlci0y", "userName": "alice", "counter": "7", "rpName": "Shop", "userDisplayName": "Alice",
		   "discoverable": "true", "creationDate": "2024-05-01T10:00:00.000Z"},
		  {"credentialId": "b64.AQIDBA", "keyType": "public-key", "keyAlgorithm": "ECDSA", "keyCurve": "P-256", "keyValue": %q,
		   "rpId": "shop.example.com", "userHandle": null, "userName": "alice", "counter": 0, "discoverable": false, "creationDate": "2024-05-01T10:00:00Z"},
		  {"credentialId": "b64.BQYHCA", "keyType": "public-key", "keyAlgorithm": "RSA", "keyCurve": "", "keyValue": %q, "rpId": "shop.example.com",
		   "counter": "0", "discoverable": "true", "creationDate": "2024-05-01T10:00:00Z"}]}}]}`,
		base64.RawURLEncoding.EncodeToString(ecDER), base64.StdEncoding.EncodeToString(ecDER), base64.RawURLEncoding.EncodeToString(rsaDER))
	got, err = e.v.Import(e.ctx, e.alice, "console", ImportInput{Format: FormatBitwardenJSON, Content: bw}, false)
	if err != nil || got.Imported != 1 || len(got.Problems) != 1 || !strings.Contains(got.Problems[0].Message, "passkey") {
		t.Fatalf("Bitwarden's JSON: %+v %v", got, err)
	}
	shop, _ := e.v.List(e.alice, Filter{RPID: "shop.example.com"})
	if len(shop) != 1 {
		t.Fatalf("the logins for shop.example.com: %+v", shop)
	}
	full, _ := e.v.Get(e.alice, shop[0].ID)
	ks := full.Login.Passkeys
	guid, _ := hex.DecodeString("8d0b8f7e2c1d4b0a9f3e1a2b3c4d5e6f")
	if len(ks) != 2 || ks[0].CredentialID != webauthn.Encode(guid) || ks[0].Counter != 7 || !ks[0].Discoverable || ks[0].UserHandle != webauthn.Encode([]byte("user-2")) ||
		ks[1].CredentialID != webauthn.Encode([]byte{1, 2, 3, 4}) || ks[1].Discoverable || ks[0].Created.Year() != 2024 {
		t.Fatalf("the imported passkeys: %+v", ks)
	}
	cose, _ := webauthn.ES256COSE(&ec.PublicKey)
	shopRP := webauthn.RelyingParty{ID: "shop.example.com", Origin: "https://shop.example.com"}
	challenge := bytes.Repeat([]byte{3}, 32)
	as, err := e.v.SignPasskey(e.ctx, e.alice, "console", shop[0].ID, ks[0].CredentialID, PasskeySignInput{Origin: "https://shop.example.com", Challenge: webauthn.Encode(challenge)})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(as)
	parsed, _ := webauthn.ParseAssertion(raw)
	if res, err := shopRP.VerifyAssertion(parsed, challenge, cose, true); err != nil || res.SignCount != 8 {
		t.Fatalf("the imported key signs: %+v %v", res, err)
	}
	// An item's content never makes passkeys: they come from a site's ceremony or an import.
	if it, err := e.v.CreateItem(e.ctx, e.alice, "api", ItemInput{Type: TypeLogin, Name: s("x"), Content: Content{Login: &Login{Passkeys: ks}}}); err != nil || len(it.Summary.Passkeys) != 0 {
		t.Fatalf("an item made with passkeys: %+v %v", it.Summary, err)
	}
}

// TestRelyingPartyFits: a page may use its own host or a registrable domain it is under, as a browser
// allows, never a public suffix or another site.
func TestRelyingPartyFits(t *testing.T) {
	for _, c := range []struct {
		origin, rp string
		ok         bool
	}{
		{"https://example.com", "example.com", true},
		{"https://login.example.com", "example.com", true},
		{"https://login.example.com:8443", "login.example.com", true},
		{"https://a.b.example.co.uk", "example.co.uk", true},
		{"http://localhost:3000", "localhost", true},
		{"https://example.com", "com", false},
		{"https://example.co.uk", "co.uk", false},
		{"https://alice.github.io", "github.io", false},
		{"https://alice.github.io", "alice.github.io", true},
		{"https://example.com", "login.example.com", false},
		{"https://badexample.com", "example.com", false},
		{"http://example.com", "example.com", false},
		{"https://192.0.2.1", "192.0.2.1", false},
		{"https://example.com/", "example.com", true},
		{"https://example.com/login", "example.com", false},
		{"https://user@example.com", "example.com", false},
		{"https://EXAMPLE.com", "example.com", true},
	} {
		_, rp, _, err := ceremony(c.origin, c.rp, "AAAA")
		if (err == nil) != c.ok || c.ok && rp != c.rp {
			t.Errorf("%s at %s: %q %v", c.rp, c.origin, rp, err)
		}
	}
	if origin, _, _, _ := ceremony("https://EXAMPLE.com:443/", "", "AAAA"); origin != "https://example.com" {
		t.Errorf("the origin as a browser writes it: %s", origin)
	}
}
