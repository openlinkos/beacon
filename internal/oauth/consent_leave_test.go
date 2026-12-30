package oauth_test

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/web"
)

var continueRe = regexp.MustCompile(`<a class="[^"]*" href="([^"]*)">Continue</a>`)

// TestConsentGoesOnFromAPage: the consent form is answered with a page of Beacon's that sends the browser on to
// exactly the client's redirect URI with the answer, whatever is in that URI, and never with a redirect: the
// browser would hold it, and each one the client adds, to the form-action of the form's page, which is Beacon alone.
// The page's URL holds the code, so nothing keeps it, frames it or is told of it.
func TestConsentGoesOnFromAPage(t *testing.T) {
	b := start(t)
	bob := b.browser()
	bob.signIn("bob")
	for i, c := range []struct{ redirect, base string }{ // base: the redirect URI as a URL writes it
		{"https://client.example.com/callback", "https://client.example.com/callback"},
		{"http://127.0.0.1:41000/callback", "http://127.0.0.1:41000/callback"},
		{"http://localhost:41000/callback", "http://localhost:41000/callback"},
		{"http://[::1]:41000/callback", "http://[::1]:41000/callback"},
		{`https://client.example.com/it's;url=(a)&b/callback`, `https://client.example.com/it's;url=(a)&b/callback`},
		{`https://client.example.com/"><script>alert(1)</script>/callback`, "https://client.example.com/%22%3E%3Cscript%3Ealert%281%29%3C/script%3E/callback"},
	} {
		in, _ := json.Marshal(map[string]any{"redirect_uris": []string{c.redirect}, "client_name": "Some <client>"})
		code, reg := register(t, b, string(in))
		if code != http.StatusCreated {
			t.Fatalf("register %s: %d %v", c.redirect, code, reg)
		}
		ask := "/oauth/authorize?" + authorizeQuery(reg["client_id"].(string), c.redirect, `s"&<t>`, challenge(strings.Repeat("v", 50)), "").Encode()
		_, consent, hd := bob.do(http.MethodGet, ask, nil)
		if csp := hd.Get("Content-Security-Policy"); csp != web.CSP || !strings.Contains(csp, "form-action 'self';") {
			t.Errorf("%s: the consent page's policy: %q", c.redirect, csp)
		}
		form := url.Values{"duration": {"1"}, "as": {"+"}, "agent": {fmt.Sprintf("client-%d", i)}, "preset": {"readonly"}, "machines": {"all"}}
		for _, m := range hiddenRe.FindAllStringSubmatch(consent, -1) {
			if m[1] != "as" {
				form.Set(m[1], html.UnescapeString(m[2]))
			}
		}
		for _, decision := range []string{"deny", "allow"} {
			form.Set("decision", decision)
			code, page, hd := bob.do(http.MethodPost, "/oauth/authorize", form)
			to := sentTo(page, hd)
			u, err := url.Parse(to)
			if err != nil {
				t.Fatal(err)
			}
			want := url.Values{"state": {`s"&<t>`}, "iss": {b.url}}
			if decision == "deny" {
				want.Set("error", "access_denied")
				want.Set("error_description", "the person did not allow it")
			} else {
				if u.Query().Get("code") == "" {
					t.Fatalf("%s: no code in %q: %s", c.redirect, to, page)
				}
				want.Set("code", u.Query().Get("code"))
			}
			if code != http.StatusOK || hd.Get("Location") != "" || to != c.base+"?"+want.Encode() {
				t.Errorf("%s, %s: %d, sent to %q, want %q", c.redirect, decision, code, to, c.base+"?"+want.Encode())
			}
			// the link leads there too: html/template writes quotes and brackets in a link as their codes
			link := continueRe.FindStringSubmatch(page)
			if link == nil {
				t.Fatalf("%s, %s: no link: %s", c.redirect, decision, page)
			}
			if got, err := url.Parse(html.UnescapeString(link[1])); err != nil || got.Host != u.Host || got.Path != u.Path || got.RawQuery != u.RawQuery {
				t.Errorf("%s, %s: the link leads to %q", c.redirect, decision, link[1])
			}
			if !strings.Contains(page, "Returning to Some &lt;client&gt;…") || strings.Contains(page, "<script") || strings.Contains(page, "<form") {
				t.Errorf("%s, %s: the page: %s", c.redirect, decision, page)
			}
			if hd.Get("Content-Security-Policy") != web.CSP || !strings.Contains(web.CSP, "frame-ancestors 'none'") || hd.Get("X-Frame-Options") != "DENY" ||
				hd.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(hd.Get("Cache-Control"), "no-store") {
				t.Errorf("%s, %s: headers %v", c.redirect, decision, hd)
			}
		}
	}
}
