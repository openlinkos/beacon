package api

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
	"github.com/openlinkos/beacon/internal/webauthn"
)

// A site's passkey made and used through the browser extension, end to end: Beacon makes the key pair,
// answers the registration and signs the assertions, and a relying party's own checks (internal/webauthn,
// as Beacon checks people's passkeys) take both. The private key is never in an answer.
func TestDevicePasskeys(t *testing.T) {
	d := newDeviceEnv(t)
	alice := &browser{c: d.c, agent: "Firefox/140"}
	token := d.connect(t, alice)
	acc := mustAccount(t, d.e.Store, "alice")
	sid, _, _ := d.e.Store.CreateAccountSession(acc, time.Hour, store.SessionInfo{})
	p, _ := d.e.Store.AccountPrincipal("alice")
	p = unlockedIn(t, d.e.Store, p.InConsoleSession(sid))

	// The site: a page on login.example.com whose relying party ID is example.com.
	rp := webauthn.RelyingParty{ID: "example.com", Origin: "https://login.example.com"}
	challenge := bytes.Repeat([]byte{0x5a}, 32)
	userID := []byte("user-handle-0042")
	b64 := webauthn.Encode
	create := fmt.Sprintf(`{"origin": "https://login.example.com", "rp": {"id": "example.com", "name": "Example"},
		"user": {"id": %q, "name": "alice@example.com", "display_name": "Alice"}, "challenge": %q, "algorithms": [-8, -7, -257], "cred_props": true}`,
		b64(userID), b64(challenge))
	code, out := d.c.do("POST", "/api/v1/vault/passkeys", token, create)
	if code != 201 {
		t.Fatalf("making a passkey: %d %v", code, out)
	}
	raw, _ := json.Marshal(out["credential"])
	reg, err := webauthn.ParseRegistration(raw)
	if err != nil {
		t.Fatal(err)
	}
	cred, err := rp.VerifyRegistration(reg, challenge, true)
	if err != nil {
		t.Fatalf("the relying party refuses the registration: %v", err)
	}
	if cred.Format != "none" || cred.Alg != webauthn.AlgES256 || !bytes.Equal(cred.AAGUID, vault.AAGUID[:]) || !cred.BackupEligible ||
		!cred.UserVerified || cred.SignCount != 0 || cred.Discoverable == nil || !*cred.Discoverable || len(cred.ID) != 16 {
		t.Fatalf("the credential: %+v", cred)
	}
	// What the response offers ready to read agrees with the attestation object.
	resp := out["credential"].(map[string]any)["response"].(map[string]any)
	att, err := webauthn.DecodeAll(reg.Response.AttestationObject)
	if err != nil {
		t.Fatal(err)
	}
	authData, _ := att.GetText("authData")
	if resp["authenticatorData"] != b64(authData.Bytes) || resp["publicKeyAlgorithm"] != float64(-7) {
		t.Fatalf("the response: %v", resp)
	}
	spkiRaw, _ := base64.RawURLEncoding.DecodeString(resp["publicKey"].(string))
	spki, err := x509.ParsePKIXPublicKey(spkiRaw)
	if err != nil {
		t.Fatal(err)
	}
	item := out["item"].(map[string]any)
	id := item["id"].(string)
	credID := b64(cred.ID)
	if item["name"] != "Example" || item["owner"] != "alice" || fmt.Sprint(item["summary"].(map[string]any)["passkeys"]) !=
		"[map[credential_id:"+credID+" rp_id:example.com user_name:alice@example.com]]" {
		t.Fatalf("the new login: %v", item)
	}

	// Signing a sign-in: the relying party's own check takes it, with the counter moved on each time.
	sign := func(origin, rpID string, challenge []byte, extra string) (int, map[string]any) {
		t.Helper()
		body := fmt.Sprintf(`{"origin": %q, "rp_id": %q, "challenge": %q%s}`, origin, rpID, b64(challenge), extra)
		return d.c.do("POST", "/api/v1/vault/items/"+id+"/passkeys/"+credID+"/sign", token, body)
	}
	for want := uint32(1); want <= 2; want++ {
		challenge := bytes.Repeat([]byte{byte(want)}, 32)
		code, out := sign("https://login.example.com", "example.com", challenge, "")
		if code != 200 {
			t.Fatalf("signing: %d %v", code, out)
		}
		raw, _ := json.Marshal(out)
		as, err := webauthn.ParseAssertion(raw)
		if err != nil {
			t.Fatal(err)
		}
		got, err := rp.VerifyAssertion(as, challenge, cred.PublicKey, true)
		if err != nil || got.SignCount != want || !got.UserVerified || !bytes.Equal(as.Response.UserHandle, userID) {
			t.Fatalf("the relying party's check: %+v %v", got, err)
		}
		// and with the public key the registration gave in SPKI form
		sum := sha256.Sum256(as.Response.ClientDataJSON)
		hash := sha256.Sum256(append(slices.Clone(as.Response.AuthenticatorData), sum[:]...))
		if !ecdsa.VerifyASN1(spki.(*ecdsa.PublicKey), hash[:], as.Response.Signature) {
			t.Fatal("the signature does not verify with the SPKI public key")
		}
	}
	entries, _, _ := d.e.Store.AuditQuery(store.AuditFilter{Target: id})
	var actions []string
	for _, e := range entries {
		if e.Via == "extension" {
			actions = append(actions, e.Action+" "+e.Detail)
		}
	}
	if strings.Join(actions, ",") != "vault.passkey.sign example.com,vault.passkey.sign example.com,vault.passkey.create example.com,vault.item.create Example" {
		t.Fatalf("the records: %v", actions)
	}

	// The relying party must be the page's: never another site, never a public suffix.
	for _, c := range []struct{ origin, rpID string }{
		{"https://example.net", "example.com"},
		{"https://login.example.com.evil.example", "example.com"},
		{"http://login.example.com", "example.com"},
		{"https://login.example.com/path", "example.com"},
		{"https://192.0.2.1", "192.0.2.1"},
		{"https://example.com", "com"},
	} {
		if code, out := sign(c.origin, c.rpID, challenge, ""); code != 400 || out["code"] != "bad_input" {
			t.Errorf("signing for %s at %s: %d %v", c.rpID, c.origin, code, out)
		}
	}
	// a page that may use its own host, but this passkey is for example.com
	if code, out := sign("https://other.example.org", "", challenge, ""); code != 400 {
		t.Errorf("another site's sign-in: %d %v", code, out)
	}
	for _, body := range []string{
		`{"origin": "https://alice.github.io", "rp": {"id": "github.io"}, "user": {"id": "dQ"}, "challenge": "AAAA"}`,
		`{"origin": "https://example.com", "rp": {"id": "example.com"}, "user": {"id": "dQ"}, "challenge": "AAAA", "algorithms": [-257]}`,
		`{"origin": "https://example.com", "rp": {"id": "example.com"}, "user": {"id": ""}, "challenge": "AAAA"}`,
	} {
		if code, out := d.c.do("POST", "/api/v1/vault/passkeys", token, body); code != 400 || out["code"] != "bad_input" {
			t.Errorf("making %s: %d %v", body, code, out)
		}
	}
	// an account the site already has a passkey of Beacon's for
	again := strings.Replace(create, `"cred_props": true`, `"exclude_credentials": ["`+credID+`"]`, 1)
	if code, out := d.c.do("POST", "/api/v1/vault/passkeys", token, again); code != 409 || out["code"] != "vault.passkey_exists" {
		t.Fatalf("a passkey the site already has: %d %v", code, out)
	}

	// A passkey made into a login of the person's: a reprompt login asks for the password every time.
	bank, err := d.v.CreateItem(t.Context(), p, "console", vault.ItemInput{Type: vault.TypeLogin, Name: ptrTo("Bank"), Reprompt: ptrTo(true),
		Content: vault.Content{Login: &vault.Login{Username: ptrTo("alice"), Password: ptrTo("pw-bank-1")}}})
	if err != nil {
		t.Fatal(err)
	}
	into := fmt.Sprintf(`{"origin": "https://bank.example.org", "rp": {"id": "bank.example.org"}, "user": {"id": "YWxpY2U"}, "challenge": %q, "item_id": %q`,
		b64(challenge), bank.ID)
	if code, out := d.c.do("POST", "/api/v1/vault/passkeys", token, into+`}`); code != 403 || out["code"] != "vault.password_wrong" {
		t.Fatalf("into a reprompt login without the password: %d %v", code, out)
	}
	code, out = d.c.do("POST", "/api/v1/vault/passkeys", token, into+`, "password": "correct horse battery"}`)
	if code != 201 || out["item"].(map[string]any)["id"] != bank.ID || out["item"].(map[string]any)["revision"] != float64(2) {
		t.Fatalf("into a reprompt login: %d %v", code, out)
	}
	bankCred := out["credential"].(map[string]any)["id"].(string)
	bankSign := fmt.Sprintf(`{"origin": "https://bank.example.org", "challenge": %q`, b64(challenge))
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+bank.ID+"/passkeys/"+bankCred+"/sign", token, bankSign+`}`); code != 403 || out["code"] != "vault.password_wrong" {
		t.Fatalf("signing with a reprompt login's passkey: %d %v", code, out)
	}
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+bank.ID+"/passkeys/"+bankCred+"/sign", token, bankSign+`, "password": "correct horse battery"}`); code != 200 {
		t.Fatalf("with the password: %d %v", code, out)
	}

	// The extension finds the logins with a passkey for a site.
	if code, out := d.c.do("GET", "/api/v1/vault/items?rp_id=example.com", token, ""); code != 200 || len(out["items"].([]any)) != 1 ||
		out["items"].([]any)[0].(map[string]any)["id"] != id {
		t.Fatalf("the logins for example.com: %d %v", code, out)
	}

	// The private key is in no answer: not the login's, not a reveal's, not the extension's.
	exp, err := d.v.Export(t.Context(), p, "console", vault.ExportInput{Format: vault.ExportEncryptedJSON, Password: "correct horse battery", ExportPassword: "export-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := d.v.Export(t.Context(), p, "console", vault.ExportInput{Format: vault.ExportJSON, Password: "correct horse battery"})
	if err != nil || plain.PasskeysLeftOut != 2 || strings.Contains(plain.Content, "fido2Credentials") {
		t.Fatalf("a plain export: %d passkeys left out, %v", plain.PasskeysLeftOut, err)
	}
	keyValue := exportedKey(t, exp.Content, "export-password-1")
	var answers []string
	got, err := d.v.Get(p, id)
	if err != nil {
		t.Fatal(err)
	}
	revealed, err := d.v.Reveal(t.Context(), p, "console", id, vault.RevealInput{})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{got, revealed} {
		b, _ := json.Marshal(v)
		answers = append(answers, string(b))
	}
	_, devReveal := d.c.do("POST", "/api/v1/vault/items/"+id+"/reveal", token, `{"field": "password", "purpose": "fill"}`)
	b, _ := json.Marshal(devReveal)
	answers = append(answers, string(b), plain.Content)
	der, _ := base64.RawURLEncoding.DecodeString(keyValue)
	for _, a := range answers {
		for _, form := range []string{keyValue, base64.StdEncoding.EncodeToString(der), fmt.Sprintf("%x", der[len(der)-32:])} {
			if strings.Contains(a, form) {
				t.Fatalf("the private key is in an answer: %s", a)
			}
		}
	}
	if pk := revealed.Login.Passkeys; len(pk) != 1 || pk[0].Counter != 2 || pk[0].RPID != "example.com" || pk[0].UserDisplayName != "Alice" {
		t.Fatalf("the revealed passkeys: %+v", pk)
	}

	// A change of the item leaves its passkeys as they are, whatever it names; the extension deletes none.
	changed, err := d.v.UpdateItem(t.Context(), p, "console", id, vault.ItemInput{Revision: revealed.Revision,
		Content: vault.Content{Login: &vault.Login{Username: ptrTo("alice2"), Passkeys: []vault.Passkey{}}}})
	if err != nil || len(changed.Summary.Passkeys) != 1 || changed.Summary.Username != "alice2" {
		t.Fatalf("a change naming passkeys: %+v %v", changed.Summary, err)
	}
	revealed.Revision = changed.Revision
	if code, out := d.c.do("DELETE", "/api/v1/vault/items/"+id+"/passkeys/"+credID, token, ""); code != 403 || out["code"] != "auth.device_scope" {
		t.Fatalf("the extension deleting a passkey: %d %v", code, out)
	}
	// The console deletes it, with its key; then there is nothing to sign with.
	if it, err := d.v.DeletePasskey(t.Context(), p, "console", id, credID); err != nil || len(it.Summary.Passkeys) != 0 || it.Revision != revealed.Revision+1 {
		t.Fatalf("deleting a passkey: %+v %v", it, err)
	}
	if code, out := sign("https://login.example.com", "example.com", challenge, ""); code != 404 {
		t.Fatalf("signing with a deleted passkey: %d %v", code, out)
	}

	// Long after the sign-in, a passkey needs the password again, as a reveal does.
	*d.vaultNow = time.Hour
	if code, out := d.c.do("POST", "/api/v1/vault/passkeys", token, create); code != 403 || out["code"] != "vault.reauth_required" {
		t.Fatalf("an old sign-in: %d %v", code, out)
	}
}

func ptrTo[T any](v T) *T { return &v }

// exportedKey reads example.com's passkey's keyValue from a password-protected export, opened here as
// Bitwarden's clients open one: PBKDF2-SHA256 of the password with the salt, stretched with HKDF into an
// encryption key and a MAC key, and AES-256-CBC.
func exportedKey(t *testing.T, content, password string) string {
	t.Helper()
	var file struct {
		Salt          string `json:"salt"`
		KdfIterations int    `json:"kdfIterations"`
		Data          string `json:"data"`
	}
	if err := json.Unmarshal([]byte(content), &file); err != nil {
		t.Fatal(err)
	}
	master, _ := pbkdf2.Key(sha256.New, password, []byte(file.Salt), file.KdfIterations, 32)
	enc, _ := hkdf.Expand(sha256.New, master, "enc", 32)
	mac, _ := hkdf.Expand(sha256.New, master, "mac", 32)
	parts := strings.Split(strings.TrimPrefix(file.Data, "2."), "|")
	iv, _ := base64.StdEncoding.DecodeString(parts[0])
	ct, _ := base64.StdEncoding.DecodeString(parts[1])
	sum, _ := base64.StdEncoding.DecodeString(parts[2])
	h := hmac.New(sha256.New, mac)
	h.Write(iv)
	h.Write(ct)
	if !hmac.Equal(sum, h.Sum(nil)) {
		t.Fatal("the export's MAC does not verify")
	}
	block, _ := aes.NewCipher(enc)
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ct)
	plain = plain[:len(plain)-int(plain[len(plain)-1])]
	var ex struct {
		Items []struct {
			Login *struct {
				Fido2Credentials []struct {
					KeyValue string `json:"keyValue"`
					RPID     string `json:"rpId"`
				} `json:"fido2Credentials"`
			} `json:"login"`
		} `json:"items"`
	}
	if err := json.Unmarshal(plain, &ex); err != nil {
		t.Fatal(err)
	}
	for _, it := range ex.Items {
		if it.Login != nil {
			for _, f := range it.Login.Fido2Credentials {
				if f.RPID == "example.com" {
					return f.KeyValue
				}
			}
		}
	}
	t.Fatalf("no passkey in the export: %s", plain)
	return ""
}
