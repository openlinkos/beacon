package oauth_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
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
