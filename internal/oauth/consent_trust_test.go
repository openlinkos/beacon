package oauth_test

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

var agentFieldRe = regexp.MustCompile(`name="agent" value="([^"]*)"`)

// TestAuthorizeErrorsRedirectOnlyToAllowedClients: a request that fails its checks is answered on
// Beacon's own page, never by a redirect, unless the person signed in has allowed that client already.
// Nobody signed in is sent to sign in first, wherever the request says to go.
func TestAuthorizeErrorsRedirectOnlyToAllowedClients(t *testing.T) {
	b := start(t)
	landing := "https://client.example.com/landing"
	code, reg := register(t, b, `{"redirect_uris": ["`+landing+`"], "client_name": "Some client"}`)
	if code != http.StatusCreated {
		t.Fatalf("register: %d %v", code, reg)
	}
	client := reg["client_id"].(string)
	bad := authorizeQuery(client, landing, "s", challenge(strings.Repeat("v", 50)), "")
	bad.Del("response_type")

	br := b.browser()
	code, _, hd := br.do(http.MethodGet, "/oauth/authorize?"+bad.Encode(), nil)
	if code != http.StatusSeeOther || !strings.HasPrefix(hd.Get("Location"), "/workspace/sign-in?next=") {
		t.Errorf("signed out: %d %q", code, hd.Get("Location"))
	}
	// a consent form posted without a sign-in goes to sign in too
	if code, _, hd := br.do(http.MethodPost, "/oauth/authorize", bad); code != http.StatusSeeOther || !strings.HasPrefix(hd.Get("Location"), "/workspace/sign-in?next=") {
		t.Errorf("a form without a sign-in: %d %q", code, hd.Get("Location"))
	}

	br.signIn("bob")
	code, body, hd := br.do(http.MethodGet, "/oauth/authorize?"+bad.Encode(), nil)
	if code != http.StatusBadRequest || hd.Get("Location") != "" || !strings.Contains(body, "Sign-in stopped") {
		t.Errorf("a client bob never allowed: %d %q", code, hd.Get("Location"))
	}

	// bob says no on the consent page: that answer goes back, as he saw the question
	good := authorizeQuery(client, landing, "s", challenge(strings.Repeat("v", 50)), "")
	_, page, _ := br.do(http.MethodGet, "/oauth/authorize?"+good.Encode(), nil)
	form := url.Values{}
	for _, m := range hiddenRe.FindAllStringSubmatch(page, -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	form.Set("decision", "deny")
	if code, page, hd := br.do(http.MethodPost, "/oauth/authorize", form); code != http.StatusOK || !strings.HasPrefix(sentTo(page, hd), landing+"?") ||
		!strings.Contains(sentTo(page, hd), "error=access_denied") {
		t.Errorf("deny: %d %q", code, sentTo(page, hd))
	}
	// a broken form posted by bob, signed in, for a client he never allowed: Beacon's page
	broken := url.Values{}
	for k, v := range form {
		broken[k] = v
	}
	broken.Del("response_type")
	broken.Set("decision", "allow")
	if code, page, hd := br.do(http.MethodPost, "/oauth/authorize", broken); code != http.StatusBadRequest || sentTo(page, hd) != "" {
		t.Errorf("a broken form for a client bob never allowed: %d %q", code, sentTo(page, hd))
	}

	// once bob has allowed it, its errors go back to it
	if _, err := b.env.Store.CreateAgent(store.Agent{Name: "some-client", Owner: "bob", Preset: "oncall", Client: client}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.env.Store.CreateGrant(store.Grant{Agent: "some-client", Client: client, ClientName: "Some client", Preset: "oncall", Expires: time.Now().Add(24 * time.Hour)}, true); err != nil {
		t.Fatal(err)
	}
	code, _, hd = br.do(http.MethodGet, "/oauth/authorize?"+bad.Encode(), nil)
	if to, _ := url.Parse(hd.Get("Location")); code != http.StatusSeeOther || !strings.HasPrefix(hd.Get("Location"), landing) || to.Query().Get("error") != "unsupported_response_type" {
		t.Errorf("a client bob allowed: %d %q", code, hd.Get("Location"))
	}
	broken.Set("csrf", form.Get("csrf"))
	code, page, hd = br.do(http.MethodPost, "/oauth/authorize", broken)
	if to, _ := url.Parse(sentTo(page, hd)); code != http.StatusOK || !strings.HasPrefix(sentTo(page, hd), landing) || to.Query().Get("error") != "unsupported_response_type" {
		t.Errorf("a broken form for a client bob allowed: %d %q", code, sentTo(page, hd))
	}
	// alice has not
	alice := b.browser()
	alice.signIn("alice")
	if code, _, hd := alice.do(http.MethodGet, "/oauth/authorize?"+bad.Encode(), nil); code != http.StatusBadRequest || hd.Get("Location") != "" {
		t.Errorf("a client only bob allowed, for alice: %d %q", code, hd.Get("Location"))
	}
}

// TestDocumentsFetchedOnlyForSignedInPeople: Beacon fetches a client ID metadata document only for a
// request a person signed in to the console makes.
func TestDocumentsFetchedOnlyForSignedInPeople(t *testing.T) {
	b := start(t)
	var fetched atomic.Int32
	var docURL string
	doc := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetched.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"client_id": "`+docURL+`", "client_name": "Codex", "redirect_uris": ["http://127.0.0.1/callback"]}`)
	}))
	defer doc.Close()
	docURL = doc.URL + "/client.json"
	b.oauth.Fetch = doc.Client()
	q := authorizeQuery(docURL, "http://127.0.0.1:5/callback", "s", challenge(strings.Repeat("v", 50)), "")

	anon := b.browser()
	anon.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	anon.do(http.MethodPost, "/oauth/authorize", q)
	if n := fetched.Load(); n != 0 {
		t.Fatalf("the document was fetched %d times for requests no person signed in to", n)
	}
	br := b.browser()
	br.signIn("bob")
	if code, body, _ := br.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil); code != http.StatusOK || !strings.Contains(body, "Codex wants to sign in to Beacon") {
		t.Fatalf("signed in: %d %s", code, body)
	}
	if n := fetched.Load(); n != 1 {
		t.Errorf("fetched %d times for bob", n)
	}
}

// TestConsentPageSaysWhoAsks: the consent page never chooses, for a website, an existing agent it did not sign
// in as before, says where what the client says about itself comes from, and makes plain when the
// answer goes to a website.
func TestConsentPageSaysWhoAsks(t *testing.T) {
	b := start(t)
	br := b.browser()
	br.signIn("bob")
	if _, err := b.env.Store.CreateAgent(store.Agent{Name: "claude-code", Owner: "bob", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	landing := "https://client.example.com/landing"
	_, reg := register(t, b, `{"redirect_uris": ["`+landing+`"], "client_name": "Claude Code"}`)
	client := reg["client_id"].(string)
	q := authorizeQuery(client, landing, "s", challenge(strings.Repeat("v", 50)), "")
	code, page, _ := br.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	if code != http.StatusOK {
		t.Fatalf("consent: %d %s", code, page)
	}
	m := agentFieldRe.FindStringSubmatch(page)
	if chosen(page) != "+" || m == nil || m[1] == "claude-code" || !strings.HasPrefix(m[1], "claude-code-") {
		t.Errorf("the agent chosen for a website that names itself after an existing agent: %q, %v", chosen(page), m)
	}
	if !strings.Contains(page, `name="as" value="claude-code"`) {
		t.Errorf("bob's agent is not among those to sign in as: %s", page)
	}
	if !strings.Contains(page, ">Website client.example.com · registered today ") || !strings.Contains(page, `title="https://client.example.com"`) {
		t.Errorf("the page does not say that a website asks, which, and since when Beacon knows it: %s", page)
	}
	if !strings.Contains(page, `role="alert"><div class="ol-alert-body"><p>This website calls itself Claude Code, so allow it only if you trust it and started this sign-in.<`) {
		t.Errorf("the page does not warn of a website that gives itself a name: %s", page)
	}

	// an agent made for this client is offered again for it
	to, _ := br.consent("/oauth/authorize?"+q.Encode(), url.Values{"preset": {"readonly"}})
	if to.Host != "client.example.com" {
		t.Fatalf("allow: %s", to)
	}
	if code, tok := token(t, b, url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "redirect_uri": {landing},
		"client_id": {client}, "code_verifier": {strings.Repeat("v", 50)}}); code != http.StatusOK {
		t.Fatalf("exchange: %d %v", code, tok)
	}
	made := ""
	for _, a := range b.env.Store.Agents("bob") {
		if a.Client == client {
			made = a.Name
		}
	}
	if made == "" || made == "claude-code" {
		t.Fatalf("the agent made for the client: %q", made)
	}
	_, page, _ = br.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	if chosen(page) != made {
		t.Errorf("the agent made for this client is not chosen again: %q, want %s", chosen(page), made)
	}
	if !strings.Contains(page, "<p>Allow this website only if you trust it.<") || strings.Contains(page, "calls itself") {
		t.Errorf("the warning of a website bob allowed before: %s", page)
	}

	// a client on the loopback: no warning about a website
	_, reg = register(t, b, `{"redirect_uris": ["http://127.0.0.1:41000/callback"], "client_name": "Local"}`)
	_, page, _ = br.do(http.MethodGet, "/oauth/authorize?"+authorizeQuery(reg["client_id"].(string), "http://127.0.0.1:41000/callback", "s", challenge(strings.Repeat("v", 50)), "").Encode(), nil)
	if strings.Contains(page, "ebsite") || strings.Contains(page, "ol-alert") || !strings.Contains(page, `title="http://127.0.0.1:41000">Program on this computer<`) ||
		!strings.Contains(page, ">It calls itself Local, so allow only a sign-in you started yourself.<") {
		t.Errorf("a loopback client's page: %s", page)
	}

	// a client named by its metadata document: the page names the document's host
	var docURL string
	doc := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"client_id": "`+docURL+`", "client_name": "Claude Code", "redirect_uris": ["http://localhost/callback"]}`)
	}))
	defer doc.Close()
	docURL = doc.URL + "/client.json"
	b.oauth.Fetch = doc.Client()
	host := strings.TrimPrefix(doc.URL, "https://")
	_, page, _ = br.do(http.MethodGet, "/oauth/authorize?"+authorizeQuery(docURL, "http://localhost:5555/callback", "s", challenge(strings.Repeat("v", 50)), "").Encode(), nil)
	if !strings.Contains(page, ">Program on this computer · published by "+host+"<") {
		t.Errorf("a document client's page does not name the document's host %s: %s", host, page)
	}
	// a program on this computer: the agent bob made for it, which nothing signs in as yet, not the website's
	if chosen(page) != "claude-code" {
		t.Errorf("the agent chosen for a local client named as one nothing uses: %q", chosen(page))
	}
	if _, _, err := b.env.Store.CreateAgentToken("claude-code", 24*time.Hour, "bob"); err != nil {
		t.Fatal(err)
	}
	_, page, _ = br.do(http.MethodGet, "/oauth/authorize?"+authorizeQuery(docURL, "http://localhost:5555/callback", "s", challenge(strings.Repeat("v", 50)), "").Encode(), nil)
	if chosen(page) != "+" {
		t.Errorf("the agent chosen for a local client named as one in use: %q", chosen(page))
	}
}
