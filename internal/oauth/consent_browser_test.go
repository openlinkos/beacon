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

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/chromium"
)

// consentButton is the button of the consent page that answers with a decision, as script.
func consentButton(decision string) string {
	return fmt.Sprintf(`document.querySelector('form[action="/oauth/authorize"] button[name="decision"][value=%q]')`, decision)
}

// open opens address in the real browser as the person signed in to br, whose console cookies it puts there as the
// console's sign-in sets them.
func (br *browser) open(browser, address string) *chromium.Page {
	br.b.t.Helper()
	page := chromium.NewPage(br.b.t, browser)
	for name, value := range br.cookies {
		page.Call("Network.setCookie", map[string]any{"name": name, "value": value, "url": br.b.url, "path": "/",
			"secure": true, "httpOnly": true, "sameSite": "Strict"}, nil)
	}
	page.Navigate(address)
	if !page.WaitFor(consentButton("allow")+` !== null`, 10*time.Second) {
		br.b.t.Fatalf("no consent form to answer:\n%s", page.Text())
	}
	return page
}

// callback is a client's web server: it passes on what reaches /callback and answers it with a page, or, when
// onwards is set, with a redirect there that keeps the query.
func callback(t *testing.T, onwards string) (address string, answers chan url.Values) {
	t.Helper()
	answers = make(chan url.Values, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/callback" {
			select {
			case answers <- r.URL.Query():
			default:
			}
			if onwards != "" {
				http.Redirect(w, r, onwards+"?"+r.URL.RawQuery, http.StatusPermanentRedirect)
				return
			}
		}
		_, _ = w.Write([]byte("<!doctype html><title>Signed in</title><p>You may close this window."))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/callback", answers
}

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
	redirect, answers := callback(t, "")
	code, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "Browser client"}`)
	clientID, _ := reg["client_id"].(string)
	if code != http.StatusCreated || clientID == "" {
		t.Fatalf("register: %d %v", code, reg)
	}

	br := b.browser()
	br.signIn("bob")
	verifier := strings.Repeat("b", 50)
	q := authorizeQuery(clientID, redirect, "from-the-browser", challenge(verifier), "")
	q.Set("resource", b.url+"/mcp")
	page := br.open(browser, b.url+"/oauth/authorize?"+q.Encode())
	page.Eval(consentButton("allow")+`.click()`, nil)

	var got url.Values
	select {
	case got = <-answers:
	case <-time.After(20 * time.Second):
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

// TestConsentToAClientThatRedirectsInChromium: a client's redirect URI may redirect the browser once more, to
// another origin, as a website's that moved does. Browsers hold every redirect that answers a form to the
// form-action of the form's page, so up to rc.77 the browser stopped there and the form stayed on the screen, the
// password just typed in it. The browser must arrive at the end of the redirects, whether the person allowed the
// client, here as an agent with the owner role and with their password, or denied it.
func TestConsentToAClientThatRedirectsInChromium(t *testing.T) {
	browser := chromium.Start(t)
	b := start(t)
	b.agent(bridge.AgentInput{Name: "steward", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess()})
	end, answers := callback(t, "")
	end = strings.Replace(end, "127.0.0.1", "localhost", 1) // another host, and another port
	redirect, _ := callback(t, end)
	c := newClient(t, b, "Website", redirect)
	alice := b.browser()
	alice.signIn("alice")
	b.env.Store.SetClock(func() time.Time { return time.Now().Add(time.Hour) }) // the sign-in is no longer recent

	arrives := func(page *chromium.Page, after string) url.Values {
		t.Helper()
		select {
		case got := <-answers:
			if !page.WaitFor(fmt.Sprintf(`location.href.startsWith(%q)`, end), 10*time.Second) {
				t.Errorf("after %s the browser shows:\n%s", after, page.Text())
			}
			return got
		case <-time.After(20 * time.Second):
			var blocked string
			page.Eval(`window.blocked || ""`, &blocked)
			t.Fatalf("after %s the browser did not arrive (blocked: %q); it shows:\n%s", after, blocked, page.Text())
		}
		return nil
	}
	const watch = `document.addEventListener("securitypolicyviolation", e => { window.blocked = e.effectiveDirective + " " + e.blockedURI })`

	page := alice.open(browser, b.url+c.ask)
	page.Eval(`document.querySelector('[name="as"][value="steward"]').click()`, nil)
	page.Eval(consentButton("allow")+`.click()`, nil)
	if !page.WaitFor(`document.getElementById("confirm-password") !== null`, 10*time.Second) {
		t.Fatalf("the password is not asked for:\n%s", page.Text())
	}
	page.Eval(watch, nil)
	page.Eval(`document.getElementById("confirm-password").value = "correct horse battery"`, nil)
	page.Eval(consentButton("allow")+`.click()`, nil)
	got := arrives(page, "Allow")
	code, tok := token(t, b, url.Values{"grant_type": {"authorization_code"}, "code": {got.Get("code")}, "redirect_uri": {redirect},
		"client_id": {c.id}, "code_verifier": {c.verifier}})
	if code != http.StatusOK || tok["access_token"] == nil || got.Get("state") != "s" {
		t.Errorf("the code that arrived: %d %v, with %v", code, tok, got)
	}

	page = alice.open(browser, b.url+c.ask)
	page.Eval(watch, nil)
	page.Eval(consentButton("deny")+`.click()`, nil)
	if got := arrives(page, "Deny"); got.Get("error") != "access_denied" || got.Get("code") != "" {
		t.Errorf("denied: %v", got)
	}
}
