package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// poweredLine is the public pages' line about Beacon, as the footer has it in English.
const poweredLine = `<p class="ol-site-footer-note bc-powered"><a href="https://beacon.openlinkos.com/" data-brand="beacon">`

// signedInCookie is a console session for a token with status:read, as a request's Cookie header.
func (e *statusEnv) signedInCookie() map[string]string {
	e.t.Helper()
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		e.t.Fatal(err)
	}
	acc, err := e.st.Join(code, "alice", "Alice", "correct horse battery")
	if err != nil {
		e.t.Fatal(err)
	}
	id, _, err := e.st.CreateAccountSession(acc, time.Hour, store.SessionInfo{})
	if err != nil {
		e.t.Fatal(err)
	}
	return map[string]string{"Cookie": sessionCookie + "=" + id}
}

func TestRootIsTheDefaultStatusPage(t *testing.T) {
	// a page without a host name of its own is at Beacon's root
	e := newStatusEnvWith(t, strings.Replace(statusCatalogue, "    host: uptime.example.com\n", "", 1))
	root, def := e.get("/"), e.get("/status")
	// the same page, whose language links stay where the reader is
	here := strings.NewReplacer(`href="/status"`, `href="/"`, `href="/status?lang=`, `href="/?lang=`).Replace(def.body)
	if root.code != http.StatusOK || root.body != here || !strings.Contains(root.body, `hreflang="zh-CN" href="/?lang=zh"`) {
		t.Fatalf("/ is not what /status serves: %d", root.code)
	}
	for _, h := range []string{"Content-Type", "Cache-Control", "Content-Security-Policy", "Referrer-Policy", "X-Frame-Options", "X-Robots-Tag", "Access-Control-Allow-Origin"} {
		if root.header.Get(h) != def.header.Get(h) {
			t.Errorf("%s: %q at /, %q at /status", h, root.header.Get(h), def.header.Get(h))
		}
	}
	if root.header.Get("Cache-Control") != "public, max-age=30" || root.header.Get("X-Robots-Tag") != "" {
		t.Errorf("/ is not public and cacheable: %v", root.header)
	}
	if again := e.do(http.MethodGet, "beacon.example.com", "/", map[string]string{"If-None-Match": root.header.Get("ETag")}); again.code != http.StatusNotModified {
		t.Errorf("If-None-Match at /: %d", again.code)
	}
	if zh := e.get("/?lang=zh"); !strings.Contains(zh.body, "Example Status ZH") {
		t.Error("/ takes ?lang= as the page does")
	}
}

// TestRootWithThePageOnItsOwnHost: a default page with a host name of its own lives there; Beacon's
// own host is the console's, and its root is the landing page that leads to the page and into the
// console. The page is still under /status, its canonical address on its own host.
func TestRootWithThePageOnItsOwnHost(t *testing.T) {
	e := newStatusEnv(t)
	a := e.get("/")
	if a.code != http.StatusOK {
		t.Fatalf("/: %d", a.code)
	}
	for _, want := range []string{
		`<h1 class="ol-hero-title" id="hero-title">Beacon</h1>`,
		`<a class="ol-btn ol-btn-primary ol-btn-lg" href="/workspace/">`,
		`<a class="ol-btn ol-btn-secondary ol-btn-lg bc-landing-page" href="https://uptime.example.com/">Example Status</a>`,
	} {
		if !strings.Contains(a.body, want) {
			t.Errorf("Beacon's root lacks %s", want)
		}
	}
	if strings.Contains(a.body, "Pull through the mirror") {
		t.Error("Beacon's root shows the page that has a host of its own")
	}
	if p := e.get("/status/public"); p.code != http.StatusOK || !strings.Contains(p.body, `<link rel="canonical" href="https://uptime.example.com/">`) {
		t.Errorf("/status/public: %d", p.code)
	}
	if h := e.do(http.MethodGet, "uptime.example.com", "/", nil); h.code != http.StatusOK || !strings.Contains(h.body, "Example Status") {
		t.Errorf("the page on its own host: %d", h.code)
	}
}

// TestPagesFollowTheSettingsAndTheReader: the pages Beacon renders itself take the settings as they are
// now, not as they were when it started; the landing page speaks the reader's language before the
// deployment's, and a status page keeps to its own languages in the time zone set now.
func TestPagesFollowTheSettingsAndTheReader(t *testing.T) {
	e := newStatusEnv(t)
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skip("no time zone database:", err)
	}
	e.srv.UpdateSettings(i18n.ZH, shanghai, nil, config.Branding{})
	english, chinese := "Operations infrastructure for people and AI agents", i18n.T(i18n.ZH, "Operations infrastructure for people and AI agents")
	// the deployment's language for a browser that asks for none
	if a := e.get("/"); !strings.Contains(a.body, chinese) || strings.Contains(a.body, english) {
		t.Errorf("the landing page in the deployment's language: %d", a.code)
	}
	// the browser's language before the deployment's, for any cache by Accept-Language
	a := e.do(http.MethodGet, "beacon.example.com", "/", map[string]string{"Accept-Language": "en-GB,en;q=0.9"})
	if !strings.Contains(a.body, english) || a.header.Get("Vary") != "Accept-Language" || a.header.Get("Cache-Control") != statusMaxAge {
		t.Errorf("the landing page for an English browser: %v", a.header)
	}
	// the language chosen in the console before the browser's, for no shared cache
	a = e.do(http.MethodGet, "beacon.example.com", "/", map[string]string{"Accept-Language": "zh-CN", "Cookie": langCookie + "=en"})
	if !strings.Contains(a.body, english) || a.header.Get("Cache-Control") != privateMaxAge {
		t.Errorf("the landing page in the language chosen: %v", a.header)
	}
	// a status page's times in the time zone set now: 10:00 UTC is 18:00 in Shanghai
	if a := e.get("/status/public"); !strings.Contains(a.body, "2026-11-02 18:00") {
		t.Errorf("the status page is not in the time zone set now")
	}
}

func TestPublicHeaderSignIn(t *testing.T) {
	e := newStatusEnv(t)
	signIn := `<a class="ol-btn ol-btn-ghost ol-btn-sm" href="/workspace/">Sign in</a>`
	console := `<a class="ol-btn ol-btn-ghost ol-btn-sm" href="/workspace/">Console</a>`
	// signed out: Sign in, on the pages and the incidents', all to the console
	for _, path := range []string{"/", "/status", "/status/public", "/status/public/incidents/" + e.incident} {
		a := e.get(path)
		if !strings.Contains(a.body, signIn) || strings.Contains(a.body, console) {
			t.Errorf("%s: the header has no Sign in", path)
		}
	}
	// signed in: Console, and the page is no longer for shared caches
	cookie := e.signedInCookie()
	for _, path := range []string{"/", "/status/public/incidents/" + e.incident} {
		a := e.do(http.MethodGet, "beacon.example.com", path, cookie)
		if !strings.Contains(a.body, console) || strings.Contains(a.body, signIn) || a.header.Get("Cache-Control") != "private, max-age=30" {
			t.Errorf("%s signed in: %q", path, a.header.Get("Cache-Control"))
		}
	}
	// a cookie that names no session is anyone's
	if a := e.do(http.MethodGet, "beacon.example.com", "/", map[string]string{"Cookie": sessionCookie + "=nope"}); !strings.Contains(a.body, signIn) ||
		a.header.Get("Cache-Control") != "public, max-age=30" {
		t.Error("an unknown session's cookie is taken as signed in")
	}
	// on the page's own host there is no console, and so no way into it
	for _, headers := range []map[string]string{nil, cookie} {
		for _, path := range []string{"/", "/incidents/" + e.incident} {
			if a := e.do(http.MethodGet, "uptime.example.com", path, headers); a.code != http.StatusOK || strings.Contains(a.body, `href="/console`) {
				t.Errorf("uptime.example.com%s links to the console: %d", path, a.code)
			}
		}
	}
	// without the console (no store), no link either
	e.srv.Store = nil
	if a := e.get("/status/public"); strings.Contains(a.body, `href="/console`) {
		t.Error("a link to a console that is not served")
	}
}

func TestPoweredBy(t *testing.T) {
	e := newStatusEnv(t)
	for _, host := range []string{"beacon.example.com", "uptime.example.com"} {
		a := e.do(http.MethodGet, host, "/", nil)
		if !strings.Contains(a.body, poweredLine) || !strings.Contains(a.body, "Powered by Beacon, open source") ||
			!strings.Contains(a.body, `<a href="https://github.com/openlinkos/beacon">GitHub</a>`) || !strings.Contains(a.body, `class="ol-brand-accent"`) {
			t.Errorf("%s: the footer does not say it runs on Beacon", host)
		}
		noInlineScripts(t, a.body)
	}
	zh := e.get("/status/public?lang=zh")
	if !strings.Contains(zh.body, `href="https://beacon.openlinkos.com/zh/" data-brand="beacon"`) || !strings.Contains(zh.body, i18n.T(i18n.ZH, "Powered by Beacon, open source")) {
		t.Error("the Chinese page's line is not in Chinese, or does not lead to the Chinese documentation")
	}
	// a team may leave it out of its public pages
	off := false
	e.srv.Branding = config.Branding{PoweredBy: &off}
	for _, path := range []string{"/", "/status/public/incidents/" + e.incident} {
		if a := e.get(path); a.code != http.StatusOK || strings.Contains(a.body, "Powered by Beacon") || strings.Contains(a.body, "bc-powered") {
			t.Errorf("%s says Powered by Beacon with powered_by: false", path)
		}
	}
}

func TestLandingPage(t *testing.T) {
	e := newEnv(t, i18n.EN)
	a := e.browser().get("/")
	if a.code != http.StatusOK {
		t.Fatalf("/ without status pages: %d %s", a.code, a.body)
	}
	for _, want := range []string{
		`<html lang="en">`, `data-brand="beacon"`, `class="ol-site-header"`, `class="ol-site-footer"`, "<title>Beacon</title>",
		`<h1 class="ol-hero-title" id="hero-title">Beacon</h1>`, "Self-hosted monitoring and SSH access for people and their AI agents.",
		`<a class="ol-btn ol-btn-primary ol-btn-lg" href="/workspace/">`, `<a class="ol-btn ol-btn-ghost ol-btn-sm" href="/workspace/">Sign in</a>`,
		poweredLine, `<a href="https://github.com/openlinkos/beacon">GitHub</a>`,
	} {
		if !strings.Contains(a.body, want) {
			t.Errorf("the landing page lacks %s", want)
		}
	}
	noInlineScripts(t, a.body)
	if strings.Contains(a.body, "feed.atom") || strings.Contains(a.body, `rel="canonical"`) {
		t.Error("the landing page links to a feed or a page that does not exist")
	}
	if a.header.Get("Content-Security-Policy") != statusCSP || a.header.Get("X-Robots-Tag") != "" || a.header.Get("Cache-Control") != "public, max-age=30" {
		t.Errorf("headers: %v", a.header)
	}
	// signed in, the way in says Console; the deployment's own title; and the line can go
	b := e.owner()
	off := false
	e.srv.Branding = config.Branding{Title: "Example Operations", PoweredBy: &off}
	a = b.get("/")
	if !strings.Contains(a.body, `<h1 class="ol-hero-title" id="hero-title">Example Operations</h1>`) || !strings.Contains(a.body, ">Console</a>") ||
		strings.Contains(a.body, "Powered by Beacon") || a.header.Get("Cache-Control") != "private, max-age=30" {
		t.Errorf("the landing page signed in, titled, without the line: %s", a.body)
	}
}

func TestOldPathsMove(t *testing.T) {
	e := newEnv(t, i18n.EN)
	b := e.owner()
	for _, old := range []string{
		"/sign-in?next=%2Fconsole%2Ftokens", "/alerts?state=firing&severity=critical", "/alerts/" + e.id + "?done=note", "/machines", "/machines/edge-1?page=2",
		"/sessions?agent=codex", "/sessions/" + sessionID, "/sessions/" + sessionID + "/recording", "/tokens", "/config?before=3",
		"/config/history/1", "/agents?hook=oncall", "/audit?q=add_note", "/changes?source=flux",
	} {
		for _, br := range []*browser{e.browser(), b} {
			a := br.get(old)
			want := "/console" + old
			if rest, ok := strings.CutPrefix(old, "/agents"); ok { // the hooks' page was called Agents
				want = "/console/hooks" + rest
			}
			if a.code != http.StatusPermanentRedirect || a.header.Get("Location") != want || a.header.Get("Cache-Control") != "no-store" {
				t.Errorf("%s: %d %q", old, a.code, a.header.Get("Location"))
			}
		}
	}
	// followed, the old path is the console's page of that name
	if a := b.get("/console/machines/edge-1?page=2"); a.code != http.StatusFound || a.header.Get("Location") != "/workspace/machines/edge-1?page=2" {
		t.Errorf("the moved page: %d %q", a.code, a.header.Get("Location"))
	}
	if a := b.get("/console/"); a.code != http.StatusFound || a.header.Get("Location") != "/workspace/" {
		t.Errorf("/console/: %d %q", a.code, a.header.Get("Location"))
	}
	// the forms post to the new paths only; nothing is posted to the old ones
	if a := b.post("/alerts/"+e.id+"/notes", nil); a.code != http.StatusNotFound && a.code != http.StatusMethodNotAllowed {
		t.Errorf("a form posted to the old path: %d", a.code)
	}
}

func TestOldSignedLinks(t *testing.T) {
	e := newEnv(t, i18n.EN)
	until := e.now.Add(30 * time.Minute)
	oldLink := func(path string, until time.Time) string {
		return path + "?" + link.Param + "=" + e.signer.SignUntil(http.MethodGet, path, until)
	}
	for _, c := range []struct{ old, now string }{
		{"/alerts/" + e.id, link.AlertPath(e.id)},
		{"/sessions/" + sessionID, link.SessionPath(sessionID)},
		{"/sessions/" + sessionID + "/recording", link.RecordingPath(sessionID)},
	} {
		// a link from the chat, made before the move: on to the new path, signed for it, expiring as it did
		a := e.browser().get(oldLink(c.old, until) + "&lang=en")
		u, err := url.Parse(a.header.Get("Location"))
		if a.code != http.StatusPermanentRedirect || err != nil || u.Path != c.now || u.Query().Get("lang") != "en" {
			t.Fatalf("%s: %d %q", c.old, a.code, a.header.Get("Location"))
		}
		got, ok := e.signer.Verify(http.MethodGet, u.Path, u.Query().Get(link.Param))
		if !ok || !got.Equal(until.Truncate(time.Second)) {
			t.Errorf("%s: the new link does not verify, or expires at %v rather than %v", c.old, got, until)
		}
		if a.header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: a signed redirect may be cached", c.old)
		}
		if page := e.browser().get(u.String()); page.code != http.StatusOK {
			t.Errorf("%s: following the new link: %d", c.old, page.code)
		}

		// forged, expired, for another path, or the new path's: no signature goes on, and the page is 404
		for name, bad := range map[string]string{
			"forged":       c.old + "?" + link.Param + "=" + strings.Repeat("A", 10) + ".AAAA",
			"expired":      oldLink(c.old, e.now.Add(-time.Second)),
			"another path": c.old + "?" + e.signer.Query("/alerts/other"),
			"the new path": c.old + "?" + e.signer.Query(c.now),
		} {
			a := e.browser().get(bad)
			u, _ := url.Parse(a.header.Get("Location"))
			if a.code != http.StatusPermanentRedirect || u.Path != c.now || u.Query().Has(link.Param) {
				t.Errorf("%s, %s: %d %q", c.old, name, a.code, a.header.Get("Location"))
				continue
			}
			if page := e.browser().get(u.String()); page.code == http.StatusOK {
				t.Errorf("%s, %s: the page opens", c.old, name)
			}
		}
	}
	// signed in, an expired old link still opens the alert, on the console
	b := e.owner()
	a := b.get(oldLink("/alerts/"+e.id, e.now.Add(-time.Minute)))
	if page := b.get(a.header.Get("Location")); page.code != http.StatusFound || page.header.Get("Location") != "/workspace/alerts/"+e.id {
		t.Errorf("signed in, an expired link: %d %q", page.code, page.header.Get("Location"))
	}
	// The alert sends the reader back to this incident after signing in for session history.
	_, body, _ := e.get(e.link(link.AlertPath(e.id)), "")
	if len(hrefs(body, link.SignInPath(link.AlertPath(e.id)))) == 0 || strings.Contains(body, sessionID) {
		t.Error("the alert should send its reader back to the incident without exposing session references")
	}
	if u := e.b.AlertPage(e.id); !strings.HasPrefix(u, publicURL+"/console/alerts/"+e.id+"?s=") {
		t.Errorf("the card's link: %q", u)
	}
	if u := e.b.SessionPage(sessionID); !strings.HasPrefix(u, publicURL+"/console/sessions/"+sessionID+"?s=") {
		t.Errorf("a session's link: %q", u)
	}
}

func TestConsoleFooter(t *testing.T) {
	for _, c := range []struct {
		lang i18n.Lang
		docs string
	}{{i18n.EN, "https://beacon.openlinkos.com/"}, {i18n.ZH, "https://beacon.openlinkos.com/zh/"}} {
		e := newEnv(t, c.lang)
		footer := `<footer class="ol-footer">
  <span>Beacon v0.3.0-test</span>
  <a href="` + c.docs + `">` + i18n.T(c.lang, "Documentation") + `</a>
  <a href="https://github.com/openlinkos/beacon">GitHub</a>
  <a href="https://github.com/openlinkos/beacon/issues/new/choose">` + i18n.T(c.lang, "Report an issue") + `</a>
</footer>`
		// a page opened with a link, signed out, says what it runs on
		for _, path := range []string{link.AlertPath(e.id), link.SessionPath(sessionID)} {
			if a := e.browser().get(e.link(path)); !strings.Contains(a.body, footer) {
				t.Errorf("%s %s: no footer with the version and the project's links", c.lang, path)
			}
		}
	}
	if versionText("0.3.0-rc.12") != "v0.3.0-rc.12" || versionText("dev") != "dev" {
		t.Error("versionText")
	}
}
