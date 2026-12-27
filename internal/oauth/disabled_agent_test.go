package oauth_test

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestDisabledAgentKeepsItsSignIn: an OAuth sign-in of a disabled agent gets no new tokens and its access
// token opens nothing, and nobody signs a client in as that agent; the sign-in itself is kept, and goes on
// where it was once the agent is enabled.
func TestDisabledAgentKeepsItsSignIn(t *testing.T) {
	b := start(t)
	const redirect = "http://127.0.0.1:41000/callback"
	_, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "Test"}`)
	client := reg["client_id"].(string)
	verifier := strings.Repeat("v", 50)
	br := b.browser()
	br.signIn("bob")
	authorize := "/oauth/authorize?" + authorizeQuery(client, redirect, "s", challenge(verifier), "oncall offline_access").Encode()
	exchange := func() (int, map[string]any) {
		to, _ := br.consent(authorize, url.Values{"agent": {"test-client"}})
		return token(t, b, url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "redirect_uri": {redirect}, "client_id": {client}, "code_verifier": {verifier}})
	}
	code, tok := exchange()
	if code != http.StatusOK {
		t.Fatalf("signing in: %d %v", code, tok)
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok["refresh_token"].(string)}, "client_id": {client}}
	set := func(off bool) {
		t.Helper()
		if _, err := b.env.Store.UpdateAgent("test-client", func(a *store.Agent) error { a.Disabled = off; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	// a code allowed before the agent was disabled gives nothing after
	to, _ := br.consent(authorize, url.Values{"agent": {"test-client"}})
	set(true)
	if code, out := token(t, b, url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "redirect_uri": {redirect}, "client_id": {client}, "code_verifier": {verifier}}); code == http.StatusOK {
		t.Errorf("a code allowed before: %d %v", code, out)
	}
	for range 25 { // no guess, however often its client asks
		if code, out := token(t, b, refresh); code != http.StatusForbidden || out["error"] != "access_denied" {
			t.Fatalf("refreshing: %d %v", code, out)
		}
	}
	req, _ := http.NewRequest(http.MethodGet, b.url+"/api/v1/token", nil)
	req.Header.Set("Authorization", "Bearer "+tok["access_token"].(string))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("its access token: %d", res.StatusCode)
	}
	// allowing a client to act as it: not offered, and refused on the consent page
	_, page, _ := br.do(http.MethodGet, authorize, nil)
	if strings.Contains(page, `name="as" value="test-client"`) {
		t.Error("the disabled agent is offered")
	}
	form := url.Values{"decision": {"allow"}}
	for _, m := range hiddenRe.FindAllStringSubmatch(page, -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	form.Set("as", "test-client")
	form.Set("duration", "1")
	if code, body, hd := br.do(http.MethodPost, "/oauth/authorize", form); code != http.StatusBadRequest || hd.Get("Location") != "" || !strings.Contains(body, "disabled") {
		t.Errorf("allowing a client to act as it: %d %q %s", code, hd.Get("Location"), body)
	}

	set(false)
	if code, out := token(t, b, refresh); code != http.StatusOK || out["access_token"] == nil {
		t.Errorf("enabled again: %d %v", code, out)
	}
}
