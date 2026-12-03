package web

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// A page refreshes itself in the browser every five minutes unless it says otherwise, with Beacon's own
// script; a page that says noindex asks search engines to leave out its HTML, JSON and feed; a page's
// own stylesheet is a file of Beacon's, linked from the page and its incidents, under the same CSP.
func TestStatusPageLook(t *testing.T) {
	plain := newStatusEnv(t)
	a := plain.get("/status/public")
	if !strings.Contains(a.body, `data-refresh="300"`) || !strings.Contains(a.body, `<script src="/static/status-refresh.js?v=test" defer></script>`) ||
		strings.Contains(a.body, `name="robots"`) || strings.Contains(a.body, "/style.css") || a.header.Get("X-Robots-Tag") != "" {
		t.Errorf("a plain page: refresh every 5 minutes, indexed, no stylesheet of its own")
	}
	if js := plain.get("/static/status-refresh.js"); js.code != 200 || !strings.HasPrefix(js.header.Get("Content-Type"), "text/javascript") ||
		!strings.Contains(js.body, "data-refresh") {
		t.Errorf("the refresh script: %d", js.code)
	}
	if css := plain.get("/status/public/style.css"); css.code != http.StatusNotFound {
		t.Errorf("no stylesheet of its own: %d", css.code)
	}

	css := ":root { --ol-accent: #0b7285; }\n.bc-status-hero { border-radius: 0 }\n"
	look := strings.Replace(statusCatalogue, "    brand: linkos-status\n",
		"    brand: linkos-status\n    noindex: true\n    refresh_seconds: 60\n    css: |\n      :root { --ol-accent: #0b7285; }\n      .bc-status-hero { border-radius: 0 }\n", 1)
	e := newStatusEnvWith(t, look)
	a = e.get("/status/public")
	link := regexp.MustCompile(`<link rel="stylesheet" href="(/status/public/style\.css\?v=[0-9a-f]{12})">`).FindStringSubmatch(a.body)
	if a.code != 200 || !strings.Contains(a.body, `data-refresh="60"`) || !strings.Contains(a.body, `<meta name="robots" content="noindex, nofollow">`) ||
		a.header.Get("X-Robots-Tag") != "noindex, nofollow" || link == nil || a.header.Get("Content-Security-Policy") != statusCSP {
		t.Fatalf("a page with its own look: %d %v", a.code, a.header)
	}
	noInlineScripts(t, a.body)
	if strings.Index(a.body, link[0]) < strings.Index(a.body, "/static/status.css") {
		t.Error("the page's own stylesheet comes after Beacon's, so that it can restyle it")
	}
	s := e.get(link[1])
	if s.code != 200 || s.body != css || s.header.Get("Content-Type") != "text/css; charset=utf-8" || s.header.Get("Content-Security-Policy") != statusCSP ||
		s.header.Get("ETag") == "" {
		t.Errorf("the stylesheet: %d %q %v", s.code, s.body, s.header)
	}
	if in := e.get("/status/public/incidents/" + e.incident); !strings.Contains(in.body, link[0]) || in.header.Get("X-Robots-Tag") == "" {
		t.Error("an incident's page wears the page's look, and is left out too")
	}
	for _, path := range []string{"/status/public.json", "/status/public/feed.atom"} {
		if r := e.get(path); r.header.Get("X-Robots-Tag") != "noindex, nofollow" {
			t.Errorf("%s is not left out", path)
		}
	}
	own := e.do(http.MethodGet, "uptime.example.com", "/", nil)
	if !strings.Contains(own.body, `<link rel="stylesheet" href="/style.css?v=`) || own.header.Get("X-Robots-Tag") == "" {
		t.Error("on its own host")
	}
	if r := e.do(http.MethodGet, "uptime.example.com", "/style.css", nil); r.code != 200 || r.body != css {
		t.Errorf("the stylesheet on its own host: %d", r.code)
	}
	if r := e.do(http.MethodGet, "uptime.example.com", "/robots.txt", nil); r.body != "User-agent: *\nAllow: /\n" {
		t.Errorf("robots.txt still lets crawlers read the noindex: %q", r.body)
	}
}

// A page's web analytics: the service's script with what it reads, Beacon's starter first for Google
// Analytics and Matomo, and a Content-Security-Policy that lets that service in and no other. A page
// without analytics keeps the plain policy.
func TestStatusPageAnalytics(t *testing.T) {
	for _, c := range []struct {
		yaml, script, csp string
		start             bool
	}{
		{"{provider: plausible, site_id: status.example.com}", `<script src="https://plausible.io/js/script.js" data-domain="status.example.com" defer></script>`,
			"script-src 'self' https://plausible.io; connect-src 'self' https://plausible.io;", false},
		{"{provider: umami, url: 'https://stats.example.com/script.js', site_id: 94db1cb1-74f4-4a40-ad6c-962362670409}",
			`<script src="https://stats.example.com/script.js" data-website-id="94db1cb1-74f4-4a40-ad6c-962362670409" defer></script>`,
			"script-src 'self' https://stats.example.com; connect-src 'self' https://stats.example.com;", false},
		{"{provider: matomo, url: 'https://matomo.example.com', site_id: '7'}", `<script src="https://matomo.example.com/matomo.js" defer></script>`,
			"script-src 'self' https://matomo.example.com; connect-src 'self' https://matomo.example.com;", true},
		{"{provider: google, site_id: G-ABC123}", `<script src="https://www.googletagmanager.com/gtag/js?id=G-ABC123" defer></script>`,
			"script-src 'self' https://www.googletagmanager.com; connect-src 'self' https://*.google-analytics.com", true},
	} {
		e := newStatusEnvWith(t, strings.Replace(statusCatalogue, "    brand: linkos-status\n", "    brand: linkos-status\n    analytics: "+c.yaml+"\n", 1))
		a := e.get("/status/public")
		if a.code != 200 || !strings.Contains(a.body, c.script) || !strings.Contains(a.header.Get("Content-Security-Policy"), c.csp) {
			t.Errorf("%s: %d %q\n%s", c.yaml, a.code, a.header.Get("Content-Security-Policy"), a.body)
		}
		if start := strings.Contains(a.body, `<script src="/static/status-analytics.js?v=test"`); start != c.start ||
			start && strings.Index(a.body, "status-analytics.js") > strings.Index(a.body, c.script) {
			t.Errorf("%s: the starter: %v", c.yaml, start)
		}
	}
	plain := newStatusEnv(t).get("/status/public")
	if plain.header.Get("Content-Security-Policy") != statusCSP || strings.Contains(plain.body, "analytics") {
		t.Errorf("a page without analytics: %q", plain.header.Get("Content-Security-Policy"))
	}
	if js := newStatusEnv(t).get("/static/status-analytics.js"); js.code != 200 || !strings.Contains(js.body, "setSiteId") {
		t.Errorf("the starter: %d", js.code)
	}
}
