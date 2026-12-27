package api

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/testutil/softkey"
)

// Passkeys and security keys against the API, with a software authenticator (testutil/softkey) that
// builds the client data, the authenticator data and the attestation object itself and signs them.

const passkeyURL = "https://beacon.example.com"

func passkeyEnv(t *testing.T) (*testutil.Env, client, *SignInPolicy, *Server) {
	t.Helper()
	e, c, pol, srv := signInEnv(t)
	pol.PublicURL = passkeyURL
	people(t, e)
	return e, c, pol, srv
}

func unb64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return b
}

// optionsOf reads the challenge, and a registration's user handle, from an answer with publicKey.
func optionsOf(t *testing.T, out map[string]any) (challenge, user []byte, pk map[string]any) {
	t.Helper()
	pk, ok := out["publicKey"].(map[string]any)
	if !ok {
		t.Fatalf("no publicKey: %v", out)
	}
	challenge = unb64(t, pk["challenge"].(string))
	if u, ok := pk["user"].(map[string]any); ok {
		user = unb64(t, u["id"].(string))
	}
	return challenge, user, pk
}

func ceremonyFor(challenge []byte) softkey.Ceremony {
	return softkey.Ceremony{RPID: "beacon.example.com", Origin: passkeyURL, Challenge: challenge}
}

// signInAs signs a person in with their password alone, in a new browser.
func signInAs(t *testing.T, c client, username, agent string) *browser {
	t.Helper()
	b := &browser{c: c, agent: agent}
	if code, out := b.do("POST", "/api/v1/sign-in", `{"username": "`+username+`", "password": "correct horse battery"}`); code != 200 || out["status"] != "signed_in" {
		t.Fatalf("signing %s in: %d %v", username, code, out)
	}
	return b
}

// addKey registers k on the account signed in to b: a passkey, or a security key.
func addKey(t *testing.T, b *browser, k *softkey.Key, kind, name string, uv bool) map[string]any {
	t.Helper()
	code, out := b.do("POST", "/api/v1/me/passkeys/options", `{"kind": "`+kind+`"}`)
	if code != 200 {
		t.Fatalf("options: %d %v", code, out)
	}
	challenge, user, _ := optionsOf(t, out)
	cer := ceremonyFor(challenge)
	cer.UV, cer.Transports = uv, []string{"usb", "nfc"}
	if kind == "passkey" {
		yes := true
		cer.Discoverable = &yes
	}
	code, out = b.do("POST", "/api/v1/me/passkeys", fmt.Sprintf(`{"name": %q, "credential": %s}`, name, k.Register(cer, user)))
	if code != 201 {
		t.Fatalf("adding %s: %d %v", name, code, out)
	}
	return out
}

// passkeyAnswer begins a passkey sign-in and answers it with k, as change says.
func passkeyAnswer(t *testing.T, b *browser, k *softkey.Key, change func(*softkey.Ceremony)) string {
	t.Helper()
	code, out := b.do("POST", "/api/v1/sign-in/passkey/options", "")
	if code != 200 {
		t.Fatalf("passkey options: %d %v", code, out)
	}
	challenge, _, pk := optionsOf(t, out)
	if pk["userVerification"] != "required" || len(pk["allowCredentials"].([]any)) != 0 || pk["rpId"] != "beacon.example.com" {
		t.Fatalf("passkey options: %v", pk)
	}
	cer := ceremonyFor(challenge)
	cer.UV = true
	if change != nil {
		change(&cer)
	}
	return `{"credential": ` + string(k.Assert(cer)) + `}`
}

func lastSignIn(t *testing.T, e *testutil.Env, username string) store.SignIn {
	t.Helper()
	log, _, err := e.Store.SignIns(store.SignInFilter{Username: username, Limit: 1})
	if err != nil || len(log) == 0 {
		t.Fatalf("the sign-in log: %v %v", log, err)
	}
	return log[0]
}

func TestPasskeyRegisterAndSignIn(t *testing.T) {
	t.Parallel()
	e, c, _, _ := passkeyEnv(t)
	alice := signInAs(t, c, "alice", "Firefox/140")

	if code, out := alice.do("GET", "/api/v1/me/passkeys", ""); code != 200 || out["available"] != true || len(out["passkeys"].([]any)) != 0 {
		t.Fatalf("no passkeys yet: %d %v", code, out)
	}
	// registering: the options name Beacon's host, a random user handle and the algorithms
	code, out := alice.do("POST", "/api/v1/me/passkeys/options", `{"kind": "passkey"}`)
	challenge, user, pk := optionsOf(t, out)
	sel, _ := pk["authenticatorSelection"].(map[string]any)
	if code != 200 || pk["rp"].(map[string]any)["id"] != "beacon.example.com" || len(user) != 32 || strings.Contains(string(user), "alice") ||
		sel["residentKey"] != "required" || sel["userVerification"] != "required" || pk["attestation"] != "none" || len(pk["pubKeyCredParams"].([]any)) != 3 {
		t.Fatalf("registration options: %d %v", code, out)
	}
	if code, out := alice.do("POST", "/api/v1/me/passkeys/options", `{"kind": "fingerprint"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an unknown kind: %d %v", code, out)
	}
	// a passkey must verify the person
	k := softkey.New(softkey.ES256)
	unverified := k.Register(ceremonyFor(challenge), user)
	if code, out := alice.do("POST", "/api/v1/me/passkeys", `{"name": "Laptop", "credential": `+string(unverified)+`}`); code != 400 || out["code"] != "webauthn.invalid" {
		t.Fatalf("a passkey that did not verify the person: %d %v", code, out)
	}
	// that answer used the challenge up
	cer := ceremonyFor(challenge)
	cer.UV = true
	if code, out := alice.do("POST", "/api/v1/me/passkeys", `{"name": "Laptop", "credential": `+string(k.Register(cer, user))+`}`); code != 400 || out["code"] != "webauthn.challenge_expired" {
		t.Fatalf("a used challenge: %d %v", code, out)
	}
	got := addKey(t, alice, k, "passkey", "Laptop", true)
	if got["name"] != "Laptop" || got["discoverable"] != true || got["id"] != base64.RawURLEncoding.EncodeToString(k.ID) || got["aaguid"] == "" {
		t.Fatalf("the passkey: %v", got)
	}
	if !hasEntry(e.Store.AuditLog(20), "alice", "webauthn_add", "alice") {
		t.Errorf("audit: %+v", e.Store.AuditLog(20))
	}
	if !strings.Contains(strings.Join(e.Bot.Texts, "\n"), "alice added the passkey or security key Laptop") {
		t.Errorf("the chat: %v", e.Bot.Texts)
	}
	acc, _ := e.Store.Account("alice")
	if len(acc.WebAuthn) != 1 || acc.WebAuthn[0].PublicKey == nil || !acc.HasSecondFactor() {
		t.Fatalf("stored: %+v", acc.WebAuthn)
	}
	// another account cannot register the same key
	bob := signInAs(t, c, "bob", "Chrome/150")
	_, out = bob.do("POST", "/api/v1/me/passkeys/options", `{"kind": "passkey"}`)
	ch, u, _ := optionsOf(t, out)
	cer = ceremonyFor(ch)
	cer.UV = true
	if code, out := bob.do("POST", "/api/v1/me/passkeys", `{"credential": `+string(k.Register(cer, u))+`}`); code != 409 || out["code"] != "webauthn.exists" {
		t.Errorf("someone else's key: %d %v", code, out)
	}
	k.UserHandle = user // the authenticator keeps the account it was made for

	// signing in with it alone, in a new browser
	phone := &browser{c: c, agent: "Safari/18"}
	code, out = phone.do("POST", "/api/v1/sign-in/passkey", passkeyAnswer(t, phone, k, nil))
	if code != 200 || out["status"] != "signed_in" || phone.cookie == "" || out["user"].(map[string]any)["username"] != "alice" {
		t.Fatalf("signing in with a passkey: %d %v", code, out)
	}
	if l := lastSignIn(t, e, "alice"); l.Method != store.MethodPasskey || l.Result != store.SignInSuccess {
		t.Errorf("the sign-in log: %+v", l)
	}
	if code, out := phone.do("GET", "/api/v1/me/sessions", ""); code != 200 || !strings.Contains(fmt.Sprint(out), "method:passkey") {
		t.Errorf("the session: %d %v", code, out)
	}
	if code, out := phone.do("GET", "/api/v1/me/passkeys", ""); code != 200 || out["passkeys"].([]any)[0].(map[string]any)["last_used"] == nil {
		t.Errorf("last used: %d %v", code, out)
	}

	// refusals: each a key that is not accepted, written to the sign-in log
	refused := func(what string, change func(*softkey.Ceremony), wantCode string) {
		t.Helper()
		b := &browser{c: c, agent: "Edge/150"}
		body := passkeyAnswer(t, b, k, change)
		code, out := b.do("POST", "/api/v1/sign-in/passkey", body)
		if code == 200 || out["code"] != wantCode || b.cookie != "" {
			t.Errorf("%s: %d %v", what, code, out)
		}
		// played again, the challenge is gone
		if code, out := b.do("POST", "/api/v1/sign-in/passkey", body); out["code"] != "webauthn.challenge_expired" {
			t.Errorf("%s, played again: %d %v", what, code, out)
		}
	}
	refused("another origin", func(c *softkey.Ceremony) { c.Origin = "https://beacon.example.com.evil.example" }, "auth.bad_key")
	if l := lastSignIn(t, e, "alice"); l.Result != store.SignInWrongKey || l.Method != store.MethodPasskey || !strings.Contains(l.Detail, "origin") {
		t.Errorf("the sign-in log after another origin: %+v", l)
	}
	refused("another relying party ID", func(c *softkey.Ceremony) { c.RPID = "example.com" }, "auth.bad_key")
	refused("not verified", func(c *softkey.Ceremony) { c.UV = false }, "auth.bad_key")
	refused("a spoilt signature", func(c *softkey.Ceremony) { c.BadSignature = true }, "auth.bad_key")
	refused("another account's user handle", func(c *softkey.Ceremony) { c.UserHandle = []byte("someone else") }, "auth.bad_key")
	refused("a challenge Beacon never gave", func(c *softkey.Ceremony) { c.Challenge = make([]byte, 32) }, "webauthn.challenge_expired")
	stranger := softkey.New(softkey.EdDSA)
	b := &browser{c: c, agent: "Edge/150"}
	if code, out := b.do("POST", "/api/v1/sign-in/passkey", passkeyAnswer(t, b, stranger, nil)); code != 401 || out["code"] != "auth.bad_key" {
		t.Errorf("an unknown passkey: %d %v", code, out)
	}

	// a replayed answer: refused, the challenge was used
	body := passkeyAnswer(t, phone, k, nil)
	if code, _ := (&browser{c: c}).do("POST", "/api/v1/sign-in/passkey", body); code != 200 {
		t.Fatalf("signing in: %d", code)
	}
	if code, out := (&browser{c: c}).do("POST", "/api/v1/sign-in/passkey", body); code != 400 || out["code"] != "webauthn.challenge_expired" {
		t.Errorf("a replayed answer: %d %v", code, out)
	}

	// an expired challenge
	body = passkeyAnswer(t, phone, k, nil)
	e.Store.SetClock(func() time.Time { return time.Now().Add(store.WebAuthnChallengeTTL + time.Second) })
	code, out = (&browser{c: c}).do("POST", "/api/v1/sign-in/passkey", body)
	e.Store.SetClock(nil)
	if code != 400 || out["code"] != "webauthn.challenge_expired" {
		t.Errorf("an expired challenge: %d %v", code, out)
	}

	// a counter that goes backwards: refused, as the key may have been copied
	before := k.Count
	one := uint32(1)
	if code, out := (&browser{c: c}).do("POST", "/api/v1/sign-in/passkey", passkeyAnswer(t, phone, k, func(c *softkey.Ceremony) { c.Count = &one })); code != 401 || out["code"] != "auth.bad_key" {
		t.Errorf("a counter gone back from %d to 1: %d %v", before, code, out)
	}
	if l := lastSignIn(t, e, "alice"); l.Result != store.SignInWrongKey || !strings.Contains(l.Detail, "counter") {
		t.Errorf("the sign-in log after a counter gone back: %+v", l)
	}

	// removing needs a recent sign-in, then the passkey signs in no more
	id := got["id"].(string)
	if code, out := alice.do("DELETE", "/api/v1/me/passkeys/nope", ""); code != 404 || out["code"] != "webauthn.not_found" {
		t.Errorf("an unknown passkey: %d %v", code, out)
	}
	if code, _ := alice.do("DELETE", "/api/v1/me/passkeys/"+id, ""); code != 204 {
		t.Fatalf("removing: %d", code)
	}
	if !hasEntry(e.Store.AuditLog(20), "alice", "webauthn_remove", "alice") {
		t.Errorf("audit: %+v", e.Store.AuditLog(20))
	}
	if code, out := (&browser{c: c}).do("POST", "/api/v1/sign-in/passkey", passkeyAnswer(t, phone, k, nil)); code != 401 || out["code"] != "auth.bad_key" {
		t.Errorf("a removed passkey: %d %v", code, out)
	}
}

func TestSecurityKeySecondStepAndRememberedDevice(t *testing.T) {
	t.Parallel()
	e, c, pol, _ := passkeyEnv(t)
	alice := signInAs(t, c, "alice", "Firefox/140")
	k := softkey.New(softkey.EdDSA)
	got := addKey(t, alice, k, "security_key", "", false)
	if got["name"] != "Security key" || got["discoverable"] != false {
		t.Fatalf("the security key: %v", got)
	}

	// the password, then the key
	laptop := &browser{c: c, agent: "Chrome/150"}
	code, out := laptop.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`)
	challenge, _ := out["challenge"].(string)
	if code != 200 || out["status"] != "two_factor" || fmt.Sprint(out["methods"]) != "[security_key]" || laptop.cookie != "" {
		t.Fatalf("the first step: %d %v", code, out)
	}
	keyStep := func(b *browser, challenge string, change func(*softkey.Ceremony), remember bool) (int, map[string]any) {
		t.Helper()
		code, out := b.do("POST", "/api/v1/sign-in/two-factor/options", `{"challenge": "`+challenge+`"}`)
		if code != 200 {
			t.Fatalf("second step options: %d %v", code, out)
		}
		ch, _, pk := optionsOf(t, out)
		allow, _ := pk["allowCredentials"].([]any)
		if len(allow) != 1 || allow[0].(map[string]any)["id"] != base64.RawURLEncoding.EncodeToString(k.ID) || pk["userVerification"] != "preferred" {
			t.Fatalf("second step options: %v", pk)
		}
		cer := ceremonyFor(ch)
		cer.NoUserHandle = true
		if change != nil {
			change(&cer)
		}
		return b.do("POST", "/api/v1/sign-in/two-factor", fmt.Sprintf(`{"challenge": %q, "credential": %s, "remember": %v}`, challenge, k.Assert(cer), remember))
	}
	// a key's answer for another origin is a failed attempt; the challenge stays for a few more
	if code, out := keyStep(laptop, challenge, func(c *softkey.Ceremony) { c.Origin = "https://evil.example.com" }, false); code != 401 || out["code"] != "auth.bad_key" {
		t.Fatalf("another origin: %d %v", code, out)
	}
	if l := lastSignIn(t, e, "alice"); l.Result != store.SignInWrongKey || l.Method != store.MethodSecurityKey {
		t.Errorf("the sign-in log: %+v", l)
	}
	// a passkey sign-in's challenge does not answer the second step
	_, out = laptop.do("POST", "/api/v1/sign-in/passkey/options", "")
	other, _, _ := optionsOf(t, out)
	cer := ceremonyFor(other)
	if code, out := laptop.do("POST", "/api/v1/sign-in/two-factor", fmt.Sprintf(`{"challenge": %q, "credential": %s}`, challenge, k.Assert(cer))); code != 400 || out["code"] != "webauthn.challenge_expired" {
		t.Errorf("another ceremony's challenge: %d %v", code, out)
	}
	// the key without user verification is a second factor, with the remembered device asked for
	code, out = keyStep(laptop, challenge, nil, true)
	if code != 200 || out["status"] != "signed_in" || laptop.cookie == "" || laptop.remember == "" {
		t.Fatalf("the second step with a key: %d %v", code, out)
	}
	if l := lastSignIn(t, e, "alice"); l.Result != store.SignInSuccess || l.Method != store.MethodSecurityKey {
		t.Errorf("the sign-in log: %+v", l)
	}
	if !hasEntry(e.Store.AuditLog(20), "alice", "remembered_device_add", "alice") {
		t.Errorf("audit: %+v", e.Store.AuditLog(20))
	}
	code, out = laptop.do("GET", "/api/v1/me/remembered-devices", "")
	list, _ := out["devices"].([]any)
	if code != 200 || len(list) != 1 || list[0].(map[string]any)["current"] != true || list[0].(map[string]any)["user_agent"] != "Chrome/150" {
		t.Fatalf("remembered devices: %d %v", code, out)
	}
	if strings.Contains(fmt.Sprint(out), laptop.remember) {
		t.Fatal("the token is in the list")
	}

	// the remembered browser skips the second step, never the password
	laptop.cookie, laptop.csrf = "", ""
	if code, out := laptop.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "wrong password here"}`); code != 401 || out["code"] != "auth.bad_credentials" {
		t.Fatalf("a wrong password on a remembered device: %d %v", code, out)
	}
	code, out = laptop.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`)
	if code != 200 || out["status"] != "signed_in" || laptop.cookie == "" {
		t.Fatalf("a remembered device: %d %v", code, out)
	}
	if l := lastSignIn(t, e, "alice"); l.Method != store.MethodRememberedDevice || l.Result != store.SignInSuccess {
		t.Errorf("the sign-in log: %+v", l)
	}
	// not for another account, nor from another browser
	bobKey := softkey.New(softkey.ES256)
	addKey(t, signInAs(t, c, "bob", "Chrome/150"), bobKey, "security_key", "Bob's key", false)
	if code, out := (&browser{c: c, remember: laptop.remember}).do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`); code != 200 || out["status"] != "two_factor" {
		t.Errorf("alice's remembered device for bob: %d %v", code, out)
	}
	if code, out := (&browser{c: c}).do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`); code != 200 || out["status"] != "two_factor" {
		t.Errorf("another browser: %d %v", code, out)
	}

	// a key's second step needs a key of the account's own
	phone := &browser{c: c}
	_, out = phone.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`)
	challenge, _ = out["challenge"].(string)
	_, out = phone.do("POST", "/api/v1/sign-in/two-factor/options", `{"challenge": "`+challenge+`"}`)
	ch, _, _ := optionsOf(t, out)
	bobKey.UserHandle = nil
	cer = ceremonyFor(ch)
	cer.NoUserHandle = true
	if code, out := phone.do("POST", "/api/v1/sign-in/two-factor", fmt.Sprintf(`{"challenge": %q, "credential": %s}`, challenge, bobKey.Assert(cer))); code != 401 || out["code"] != "auth.bad_key" {
		t.Errorf("bob's key for alice: %d %v", code, out)
	}
	// a code, for an account with keys only, is a wrong code and leaves the challenge open
	if code, out := phone.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+challenge+`", "code": "123456"}`); code != 401 || out["code"] != "auth.bad_code" {
		t.Errorf("a code with keys only: %d %v", code, out)
	}
	if code, out := keyStep(phone, challenge, nil, false); code != 200 || phone.remember != "" {
		t.Errorf("after a wrong code, the key: %d %v", code, out)
	}

	// a new password forgets every remembered device
	if code, out := alice.do("PUT", "/api/v1/me/password", `{"current_password": "correct horse battery", "new_password": "another fine password"}`); code != 200 {
		t.Fatalf("a new password: %d %v", code, out)
	}
	laptop.cookie = ""
	if code, out := laptop.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "another fine password"}`); code != 200 || out["status"] != "two_factor" {
		t.Errorf("a remembered device after a new password: %d %v", code, out)
	}
	if n := len(e.Store.RememberedDevices("alice")); n != 0 {
		t.Errorf("%d remembered after a new password", n)
	}

	// forgetting one, or all, from My account
	tablet := &browser{c: c, agent: "Firefox/141"}
	_, out = tablet.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "another fine password"}`)
	if code, out := keyStep(tablet, out["challenge"].(string), nil, true); code != 200 || tablet.remember == "" {
		t.Fatalf("remembering the tablet: %d %v", code, out)
	}
	_, out = tablet.do("GET", "/api/v1/me/remembered-devices", "")
	id := out["devices"].([]any)[0].(map[string]any)["id"].(string)
	if code, out := alice.do("DELETE", "/api/v1/me/remembered-devices/nope", ""); code != 404 || out["code"] != "remembered.not_found" {
		t.Errorf("an unknown device: %d %v", code, out)
	}
	if code, _ := tablet.do("DELETE", "/api/v1/me/remembered-devices/"+id, ""); code != 204 || tablet.remember != "" {
		t.Errorf("forgetting this one: %d, cookie %q", code, tablet.remember)
	}
	if !hasEntry(e.Store.AuditLog(30), "alice", "remembered_device_remove", "alice") {
		t.Errorf("audit: %+v", e.Store.AuditLog(30))
	}
	if code, out := alice.do("DELETE", "/api/v1/me/remembered-devices", ""); code != 200 || out["forgotten"] != float64(0) {
		t.Errorf("forgetting all: %d %v", code, out)
	}

	// the last key goes only while two-factor sign-in is not required; its remembered devices with it
	pol.RequireTwoFactor = true
	keyID := got["id"].(string)
	if code, out := alice.do("DELETE", "/api/v1/me/passkeys/"+keyID, ""); code != 409 || out["code"] != "two_factor.required" {
		t.Errorf("the last factor while required: %d %v", code, out)
	}
	pol.RequireTwoFactor = false
	if code, _ := alice.do("DELETE", "/api/v1/me/passkeys/"+keyID, ""); code != 204 {
		t.Fatalf("removing the last key: %d", code)
	}
	if code, out := (&browser{c: c}).do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "another fine password"}`); code != 200 || out["status"] != "signed_in" {
		t.Errorf("with no second factor left: %d %v", code, out)
	}
}

func TestPasskeysArePeoplesOwn(t *testing.T) {
	t.Parallel()
	e, c, pol, srv := passkeyEnv(t)
	alice := signInAs(t, c, "alice", "Firefox/140")

	// a token, an agent's included, reaches none of it
	token := e.Token(t, "owner-script", store.PeopleScopes...)
	for _, r := range []string{"GET /api/v1/me/passkeys", "POST /api/v1/me/passkeys/options", "POST /api/v1/me/passkeys", "DELETE /api/v1/me/passkeys/x",
		"GET /api/v1/me/remembered-devices", "DELETE /api/v1/me/remembered-devices", "DELETE /api/v1/me/remembered-devices/x"} {
		method, path, _ := strings.Cut(r, " ")
		if code, out := c.do(method, path, token, `{"kind": "passkey"}`); code != 403 || out["code"] != "auth.person_required" {
			t.Errorf("%s with a token: %d %v", r, code, out)
		}
	}
	// the console's session, from Beacon's own pages and with its CSRF secret
	other := &browser{c: c, cookie: alice.cookie, csrf: alice.csrf, headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}
	if code, out := other.do("POST", "/api/v1/me/passkeys/options", `{"kind": "passkey"}`); code != 403 || out["code"] != "auth.cross_origin" {
		t.Errorf("from another site: %d %v", code, out)
	}
	if code, out := (&browser{c: c, cookie: alice.cookie}).do("POST", "/api/v1/me/passkeys/options", `{"kind": "passkey"}`); code != 403 || out["code"] != "auth.csrf" {
		t.Errorf("without the CSRF secret: %d %v", code, out)
	}
	for _, path := range []string{"/api/v1/sign-in/passkey/options", "/api/v1/sign-in/passkey", "/api/v1/sign-in/two-factor/options"} {
		if code, out := other.do("POST", path, `{}`); code != 403 || out["code"] != "auth.cross_origin" {
			t.Errorf("%s from another site: %d %v", path, code, out)
		}
	}

	// adding and removing need a recent sign-in
	srv.Auth.Now = func() time.Time { return time.Now().Add(DefaultPolicy.RecentSignIn + time.Minute) }
	if code, out := alice.do("POST", "/api/v1/me/passkeys/options", `{"kind": "passkey"}`); code != 403 || out["code"] != "auth.recent_sign_in" {
		t.Errorf("adding without a recent sign-in: %d %v", code, out)
	}
	if code, out := alice.do("DELETE", "/api/v1/me/passkeys/x", ""); code != 403 || out["code"] != "auth.recent_sign_in" {
		t.Errorf("removing without a recent sign-in: %d %v", code, out)
	}
	srv.Auth.Now = nil

	// a registration's challenge belongs to the session that began it
	_, out := alice.do("POST", "/api/v1/me/passkeys/options", `{"kind": "security_key"}`)
	ch, user, _ := optionsOf(t, out)
	k := softkey.New(softkey.ES256)
	elsewhere := signInAs(t, c, "alice", "Safari/18")
	if code, out := elsewhere.do("POST", "/api/v1/me/passkeys", `{"credential": `+string(k.Register(ceremonyFor(ch), user))+`}`); code != 400 || out["code"] != "webauthn.challenge_expired" {
		t.Errorf("another session's challenge: %d %v", code, out)
	}

	// without a public_url that names a host, passkeys are unavailable
	pol.PublicURL = "https://192.0.2.10"
	if code, out := alice.do("GET", "/api/v1/me/passkeys", ""); code != 200 || out["available"] != false {
		t.Errorf("listing: %d %v", code, out)
	}
	if code, out := alice.do("POST", "/api/v1/me/passkeys/options", `{"kind": "passkey"}`); code != 503 || out["code"] != "webauthn.unavailable" {
		t.Errorf("adding: %d %v", code, out)
	}
	if code, out := (&browser{c: c}).do("POST", "/api/v1/sign-in/passkey/options", ""); code != 503 || out["code"] != "webauthn.unavailable" {
		t.Errorf("signing in: %d %v", code, out)
	}
}
