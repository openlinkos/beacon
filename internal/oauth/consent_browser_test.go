package oauth_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/chromium"
)

// TestConsentInChromium answers the consent page in a real browser: a person signed in to the console
// opens a client's authorization request and presses Allow, and the browser itself sends the form, with
// the Origin, Sec-Fetch-Site and cookies it chooses for a page served with Referrer-Policy no-referrer.
// rc.58 refused that form (Chrome sends it with Origin null), which tests with hand-set headers did not
// show. The browser must arrive at the client's redirect URI with a code that the token endpoint takes.
func TestConsentInChromium(t *testing.T) {
	browser := chromium.Start(t)
	b := start(t)

	// what the consent form's POST carried, as the browser sent it
	var mu sync.Mutex
	var sent http.Header
	inner := b.srv.Config.Handler
	b.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/oauth/authorize" {
			mu.Lock()
			sent = r.Header.Clone()
			mu.Unlock()
		}
		inner.ServeHTTP(w, r)
	})

	// the client: a program on this computer waiting for the code at its loopback redirect URI
	answers := make(chan url.Values, 1)
	client := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/callback" {
			select {
			case answers <- r.URL.Query():
			default:
			}
		}
		_, _ = w.Write([]byte("<!doctype html><title>Signed in</title><p>You may close this window."))
	}))
	t.Cleanup(client.Close)
	redirect := client.URL + "/callback"
	code, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "Browser client"}`)
	clientID, _ := reg["client_id"].(string)
	if code != http.StatusCreated || clientID == "" {
		t.Fatalf("register: %d %v", code, reg)
	}

	// bob's console session, its cookies put in the browser as the console's sign-in sets them
	br := b.browser()
	br.signIn("bob")
	page := chromium.NewPage(t, browser)
	for name, value := range br.cookies {
		page.Call("Network.setCookie", map[string]any{"name": name, "value": value, "url": b.url, "path": "/",
			"secure": true, "httpOnly": true, "sameSite": "Strict"}, nil)
	}

	verifier := strings.Repeat("b", 50)
	q := authorizeQuery(clientID, redirect, "from-the-browser", challenge(verifier), "")
	q.Set("resource", b.url+"/mcp")
	page.Navigate(b.url + "/oauth/authorize?" + q.Encode())
	allow := `document.querySelector('form[action="/oauth/authorize"] button[name="decision"][value="allow"]')`
	if !page.WaitFor(allow+` !== null`, 10*time.Second) {
		t.Fatalf("no consent form to allow:\n%s", page.Text())
	}
	page.Eval(allow+`.click()`, nil)

	// the browser leaves for the client, or stays on a page of Beacon's without the form: the answer
	page.WaitFor(fmt.Sprintf(`location.href.startsWith(%q) || (location.href.startsWith(%q) && document.readyState === "complete" && %s === null)`,
		client.URL+"/", b.url+"/", allow), 20*time.Second)
	var got url.Values
	select {
	case got = <-answers:
	case <-time.After(time.Second):
		mu.Lock()
		origin, site := sent.Get("Origin"), sent.Get("Sec-Fetch-Site")
		mu.Unlock()
		t.Fatalf("the browser did not reach the client after Allow (the form went with Origin %q, Sec-Fetch-Site %q); it shows:\n%s",
			origin, site, page.Text())
	}
	mu.Lock()
	t.Logf("the consent form went with Origin %q, Sec-Fetch-Site %q", sent.Get("Origin"), sent.Get("Sec-Fetch-Site"))
	mu.Unlock()
	if got.Get("state") != "from-the-browser" || got.Get("code") == "" || got.Get("error") != "" {
		t.Fatalf("the client got %v", got)
	}
	code, tok := token(t, b, url.Values{"grant_type": {"authorization_code"}, "code": {got.Get("code")}, "redirect_uri": {redirect},
		"client_id": {clientID}, "code_verifier": {verifier}, "resource": {b.url + "/mcp"}})
	if code != http.StatusOK || tok["access_token"] == nil {
		t.Fatalf("the code from the browser: %d %v", code, tok)
	}
	if a, ok := b.env.Store.Agent("browser-client"); !ok || a.Owner != "bob" {
		t.Errorf("the agent the consent made: %+v %v", a, ok)
	}
}
