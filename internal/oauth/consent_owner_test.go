package oauth_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/totp"
)

// TestConsentOwnerPreset: the owner preset is offered to an owner alone, chosen on purpose: a client that
// asks for it gets the operator's until the person ticks it. With it the sign-in administers Beacon.
func TestConsentOwnerPreset(t *testing.T) {
	b := start(t)
	redirect := "http://127.0.0.1:41000/callback"
	_, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "Fixture", "grant_types": ["authorization_code", "refresh_token"]}`)
	client := reg["client_id"].(string)
	verifier := strings.Repeat("v", 50)
	ask := "/oauth/authorize?" + authorizeQuery(client, redirect, "s", challenge(verifier), "owner offline_access").Encode()
	exchange := func(to *url.URL) string {
		t.Helper()
		_, tok := token(t, b, url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "redirect_uri": {redirect}, "client_id": {client}, "code_verifier": {verifier}})
		return tok["access_token"].(string)
	}

	alice := b.browser()
	alice.signIn("alice")
	to, page := alice.consent(ask, url.Values{"agent": {"plain"}})
	if !strings.Contains(page, `name="preset" value="operator" checked`) || !strings.Contains(page, `name="preset" value="owner"`) || strings.Contains(page, `value="owner" checked`) {
		t.Errorf("the presets offered to an owner: %s", page)
	}
	if p, ok := b.env.Store.Authenticate(exchange(to)); !ok || p.Preset != "operator" || p.Administers() || p.Has("accounts:write") {
		t.Errorf("a sign-in the person left as it was: %+v %v", p, ok)
	}
	to, _ = alice.consent(ask, url.Values{"agent": {"steward"}, "preset": {"owner"}})
	if p, ok := b.env.Store.Authenticate(exchange(to)); !ok || p.Preset != "owner" || !p.Administers() || !p.Has("accounts:write") {
		t.Errorf("a sign-in with the owner preset: %+v %v", p, ok)
	}

	bob := b.browser()
	bob.signIn("bob")
	if _, page, _ := bob.do(http.MethodGet, ask, nil); strings.Contains(page, `value="owner"`) {
		t.Error("the owner preset is offered to someone who is no owner")
	}
}

// TestConsentOwnerPresetTakesARecentSignIn: what a client gets with the owner preset does what the person's
// password protects, so a session left open does not give it: the page asks for the password again, with what
// was chosen kept, and gives no code until it is right. The other presets ask for nothing.
func TestConsentOwnerPresetTakesARecentSignIn(t *testing.T) {
	b := start(t)
	redirect := "http://127.0.0.1:41000/callback"
	_, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "Fixture", "grant_types": ["authorization_code", "refresh_token"]}`)
	client := reg["client_id"].(string)
	verifier := strings.Repeat("v", 50)
	ask := "/oauth/authorize?" + authorizeQuery(client, redirect, "s", challenge(verifier), "owner offline_access").Encode()

	alice := b.browser()
	alice.signIn("alice")
	b.env.Store.SetClock(func() time.Time { return time.Now().Add(time.Hour) })
	if _, page := alice.consent(ask, url.Values{"agent": {"plain"}}); strings.Contains(page, "confirm_password") {
		t.Error("the page asks for the password before the owner preset is chosen")
	}

	_, page, _ := alice.do(http.MethodGet, ask, nil)
	form := url.Values{"decision": {"allow"}, "as": {"+"}, "duration": {"0"}, "agent": {"steward"}, "preset": {"owner"}, "machines": {"all"}}
	for _, m := range hiddenRe.FindAllStringSubmatch(page, -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	for password, says := range map[string]string{"": "Enter your password again.", "a wrong password": "The password is wrong."} {
		form.Set("confirm_password", password)
		code, page, hd := alice.do(http.MethodPost, "/oauth/authorize", form)
		if code != http.StatusForbidden || hd.Get("Location") != "" || !strings.Contains(page, says) || !strings.Contains(page, `name="confirm_password"`) ||
			!strings.Contains(page, `value="steward"`) || !strings.Contains(page, `value="owner" checked`) || strings.Contains(page, "a wrong password") {
			t.Errorf("with the password %q: %d %s", password, code, page)
		}
	}
	if _, ok := b.env.Store.Agent("steward"); ok {
		t.Error("an agent was made without the password")
	}
	form.Set("confirm_password", "correct horse battery")
	code, page, hd := alice.do(http.MethodPost, "/oauth/authorize", form)
	to, err := url.Parse(hd.Get("Location"))
	if code != http.StatusSeeOther || err != nil || to.Query().Get("code") == "" || strings.Contains(hd.Get("Location"), "horse") {
		t.Fatalf("with the password: %d %s %s", code, hd.Get("Location"), page)
	}
	if a, ok := b.env.Store.Agent("steward"); !ok || a.Preset != store.PresetOwner {
		t.Errorf("the agent: %+v", a)
	}
	alice.consent(ask, url.Values{"agent": {"another"}, "preset": {"owner"}}) // the session counts as recent now

	// to sign in as an agent that has the role is the same: it is never chosen for the person, and takes the
	// password once the session is no longer recent
	b.env.Store.SetClock(func() time.Time { return time.Now().Add(3 * time.Hour) })
	if err := b.env.Store.DeleteAgent("plain"); err != nil {
		t.Fatal(err)
	}
	_, page, _ = alice.do(http.MethodGet, ask, nil)
	if chosen(page) != "" || !strings.Contains(page, `name="as" value="steward"`) {
		t.Errorf("an agent with the owner role is chosen for the person: %q", chosen(page))
	}
	for _, m := range hiddenRe.FindAllStringSubmatch(page, -1) { // the form of this page, which shows it
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	form.Set("as", "")
	form.Del("confirm_password")
	if code, page, hd := alice.do(http.MethodPost, "/oauth/authorize", form); code != http.StatusBadRequest || hd.Get("Location") != "" || !strings.Contains(page, "Choose which agent it signs in as.") {
		t.Errorf("no agent chosen: %d %s", code, page)
	} else if strings.Contains(page, " required") || !strings.Contains(page, " novalidate>") || !strings.Contains(page, `role="alert">Choose which`) {
		t.Errorf("what is missing is said by the browser and not by the page: %s", page)
	}
	form.Set("as", "steward")
	form.Set("preset", "readonly") // what is sent with an agent they have changes nothing
	if code, page, hd := alice.do(http.MethodPost, "/oauth/authorize", form); code != http.StatusForbidden || hd.Get("Location") != "" || !strings.Contains(page, "Enter your password again.") || chosen(page) != "steward" {
		t.Errorf("signing in as an agent with the owner role in an old session: %d %s", code, page)
	}
	form.Set("confirm_password", "correct horse battery")
	if code, page, _ := alice.do(http.MethodPost, "/oauth/authorize", form); code != http.StatusSeeOther {
		t.Errorf("and with the password: %d %s", code, page)
	}
}

// TestConsentAsksForTheCode: whoever signs in with a second step gives it with the password: a code from
// their app, or one sent by email for this session.
func TestConsentAsksForTheCode(t *testing.T) {
	b := start(t)
	st := b.env.Store
	block, err := aes.NewCipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	seal, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	st.SetTwoFactorKey(seal)
	redirect := "http://127.0.0.1:41000/callback"
	_, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "Fixture", "grant_types": ["authorization_code", "refresh_token"]}`)
	ask := "/oauth/authorize?" + authorizeQuery(reg["client_id"].(string), redirect, "s", challenge(strings.Repeat("v", 50)), "owner offline_access").Encode()
	alice := b.browser()
	alice.signIn("alice")
	session, err := st.ConsoleSessionByID(alice.cookies[api.ConsoleCookie])
	if err != nil {
		t.Fatal(err)
	}
	post := func(agent, code string) (int, string) {
		t.Helper()
		_, page, _ := alice.do(http.MethodGet, ask, nil)
		form := url.Values{"decision": {"allow"}, "as": {"+"}, "duration": {"0"}, "agent": {agent}, "preset": {"owner"}, "machines": {"all"}}
		for _, m := range hiddenRe.FindAllStringSubmatch(page, -1) {
			form.Set(m[1], html.UnescapeString(m[2]))
		}
		if code != "" {
			form.Set("confirm_password", "correct horse battery")
			form.Set("confirm_code", code)
		}
		status, page, _ := alice.do(http.MethodPost, "/oauth/authorize", form)
		return status, page
	}
	now := time.Now().Add(time.Hour)
	st.SetClock(func() time.Time { return now })

	if _, _, err := st.SetEmail("alice", "alice@example.com", nil); err != nil {
		t.Fatal(err)
	}
	link, _, err := st.CreateVerifyLink("alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.VerifyEmail(link, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnableEmailCodes("alice", nil); err != nil {
		t.Fatal(err)
	}
	if status, page := post("mailed", ""); status != http.StatusForbidden || !strings.Contains(page, `name="confirm_code"`) || !strings.Contains(page, "Email codes cannot be sent now.") {
		t.Errorf("email codes without a mail server: %d %s", status, page)
	}
	right, _, err := st.NewEmailCode("alice", store.EmailCodeConfirm, session.Hash, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if status, page := post("mailed", "not it"); status != http.StatusForbidden || !strings.Contains(page, "Enter the latest code sent to your email.") {
		t.Errorf("a wrong code from the email: %d %s", status, page)
	}
	if status, page := post("mailed", right); status != http.StatusSeeOther {
		t.Errorf("the code from the email: %d %s", status, page)
	}

	now = now.Add(time.Hour)
	setup, err := st.BeginTwoFactor("alice", "Beacon")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := totp.Decode(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	step := now.Unix() / 30
	if _, err := st.ConfirmTwoFactor("alice", totp.New(raw, "", "").At(step-1), nil); err != nil {
		t.Fatal(err)
	}
	if status, page := post("app", ""); status != http.StatusForbidden || !strings.Contains(page, `name="confirm_code"`) || strings.Contains(page, "email") {
		t.Errorf("an authenticator app: %d %s", status, page)
	}
	if status, page := post("app", "000000"); status != http.StatusForbidden || !strings.Contains(page, "The code is wrong or was just used.") {
		t.Errorf("a wrong code from the app: %d %s", status, page)
	}
	if status, page := post("app", totp.New(raw, "", "").At(step)); status != http.StatusSeeOther {
		t.Errorf("the code from the app: %d %s", status, page)
	}
}
