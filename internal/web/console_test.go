package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// browser is a person at the console: the cookies the console set, and the CSRF secret of the last
// page that had one.
type browser struct {
	e       *env
	cookies map[string]*http.Cookie
	csrf    string
	headers map[string]string
}

func (e *env) browser() *browser {
	return &browser{e: e, cookies: map[string]*http.Cookie{}, headers: map[string]string{}}
}

type answer struct {
	code   int
	body   string
	header http.Header
}

var csrfRe = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func (b *browser) do(method, path string, form url.Values) answer {
	b.e.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range b.headers {
		req.Header.Set(k, v)
	}
	for _, c := range b.cookies {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
	rec := httptest.NewRecorder()
	b.e.mux.ServeHTTP(rec, req)
	res := rec.Result()
	defer func() { _ = res.Body.Close() }()
	for _, c := range res.Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c
		}
	}
	out, _ := io.ReadAll(res.Body)
	a := answer{code: res.StatusCode, body: string(out), header: res.Header}
	if m := csrfRe.FindStringSubmatch(a.body); m != nil {
		b.csrf = m[1]
	}
	return a
}

func (b *browser) get(path string) answer { return b.do(http.MethodGet, path, nil) }

// post sends a form with the page's CSRF secret.
func (b *browser) post(path string, form url.Values) answer {
	if form == nil {
		form = url.Values{}
	}
	if form.Get("csrf") == "" {
		form.Set("csrf", b.csrf)
	}
	return b.do(http.MethodPost, path, form)
}

// sharedPages are the pages a signed link opens, with what each must show of the test's data.
func (e *env) sharedPages() map[string][]string {
	return map[string][]string{
		link.AlertPath(e.id):        {"git.example.com is down &lt;script&gt;", "restarting the relay &lt;script&gt;", "Timeline", "relay 1.2.3 &lt;script&gt;"},
		link.SessionPath(sessionID): {"claude-code on edge-1", "systemctl restart relay", `id="player"`},
	}
}

func audited(st *store.Store, actor, action string) bool {
	for _, a := range st.AuditLog(10000) {
		if a.Actor == actor && a.Action == action && a.Via == "console" {
			return true
		}
	}
	return false
}

// shared opens path with a signed link, without an account.
func (e *env) shared(path string) answer { return e.browser().get(e.link(path)) }

var h1Re = regexp.MustCompile(`<h1[\s>]`)

// checkPage checks what every shared page has: one h1, a breadcrumb, the design system's workbench, no
// inline style or script, nothing hostile unescaped.
func checkPage(t *testing.T, path, body string) {
	t.Helper()
	if n := len(h1Re.FindAllString(body, -1)); n != 1 {
		t.Errorf("%s has %d h1", path, n)
	}
	if !strings.Contains(body, `<ol class="ol-breadcrumb">`) {
		t.Errorf("%s has no breadcrumb", path)
	}
	for _, want := range []string{`class="ol-app ol-app-workbench"`, `href="/static/ol/ui.css?v=`, `data-brand="beacon"`, `class="ol-sidebar" id="nav" popover`, `ol-nav-open`, `<symbol id="i-`} {
		if !strings.Contains(body, want) {
			t.Errorf("%s lacks %s", path, want)
		}
	}
	noInlineScript(t, body)
}

func TestShellsDifferOnlyByCSS(t *testing.T) {
	e := newEnv(t, i18n.EN)
	b := e.browser()
	clients := []map[string]string{
		{"User-Agent": "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Mobile/15E148", "Sec-CH-Viewport-Width": "360", "Viewport-Width": "360", "Sec-CH-UA-Mobile": "?1"},
		{"User-Agent": "Mozilla/5.0 (iPad; CPU OS 18_0 like Mac OS X)", "Sec-CH-Viewport-Width": "860", "Viewport-Width": "860"},
		{"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/140.0", "Sec-CH-Viewport-Width": "1200", "Viewport-Width": "1200", "Sec-CH-UA-Mobile": "?0"},
	}
	for path, wants := range e.sharedPages() {
		var first string
		for i, h := range clients {
			b.headers = h
			a := b.get(e.link(path))
			if i == 0 {
				first = a.body
				checkPage(t, path, a.body)
				for _, want := range wants {
					if !strings.Contains(a.body, want) {
						t.Errorf("%s lacks %s", path, want)
					}
				}
				if a.header.Get("Vary") != "" {
					t.Errorf("%s varies by %q", path, a.header.Get("Vary"))
				}
				continue
			}
			if a.body != first {
				t.Errorf("%s differs between a %s and a %s wide screen", path, clients[0]["Viewport-Width"], h["Viewport-Width"])
			}
		}
	}
	// the widths are the design system's: its stylesheet holds the three tiers
	css, err := static.ReadFile("static/ol/ui.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"860px", "1200px", ".ol-table-stack", ".ol-app-workbench"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("ui.css lacks %s", want)
		}
	}
}

func TestNotificationWebhookNamesInAlert(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		t.Run(string(lang), func(t *testing.T) {
			e := newEnv(t, lang)
			g, ok := e.st.Group(e.id)
			if !ok {
				t.Fatal("the fixture alert was missing")
			}
			const route = "notification_webhook"
			g.Notifications = []store.Notification{
				{At: e.now.Add(-time.Minute), Channel: route, Result: "ok"},
				{At: e.now, Channel: route, Result: "failed"},
			}
			if err := e.st.PutGroup(g); err != nil {
				t.Fatal(err)
			}
			name := i18n.T(lang, "Notification webhook")
			path := link.AlertPath(e.id)
			show := e.shared(path)
			for _, want := range []string{
				i18n.T(lang, "Notification accepted by %s", name),
				i18n.T(lang, "Notification submission to %s failed", name),
			} {
				if show.code != http.StatusOK || !strings.Contains(show.body, want) {
					t.Errorf("the alert page lacks %q", want)
				}
			}
		})
	}
}

func TestSlackNamesInAlert(t *testing.T) {
	e := newEnv(t, i18n.EN)
	g, ok := e.st.Group(e.id)
	if !ok {
		t.Fatal("the fixture alert was missing")
	}
	g.Notifications = []store.Notification{{At: e.now, Channel: config.SlackChannel, Result: "ok"}}
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	show := e.shared(link.AlertPath(g.ID))
	if show.code != http.StatusOK || !strings.Contains(show.body, "Notification accepted by Slack") {
		t.Fatalf("Slack acceptance missing from the incident timeline, got HTTP %d", show.code)
	}
}

func TestViewOnlyLinks(t *testing.T) {
	e := newEnv(t, i18n.EN)
	for _, path := range []string{link.AlertPath(e.id), link.SessionPath(sessionID)} {
		a := e.browser().get(e.link(path))
		if a.code != 200 {
			t.Fatalf("%s by link: %d", path, a.code)
		}
		checkPage(t, path, a.body)
		if strings.Contains(a.body, `method="post"`) || !strings.Contains(a.body, `href="/workspace/sign-in?next=`) {
			t.Errorf("%s by link is not view-only", path)
		}
	}
	// signed in, the same link opens the console's page, without the signature
	b := e.owner()
	if a := b.get(e.link(link.AlertPath(e.id))); a.code != http.StatusFound || a.header.Get("Location") != "/workspace/alerts/"+e.id {
		t.Errorf("signed in, the link does not open the console's page: %d %q", a.code, a.header.Get("Location"))
	}
	// without a link, the console's page, which asks whoever is not signed in to sign in
	for path, want := range map[string]string{
		link.AlertPath(e.id):               "/workspace/alerts/" + e.id,
		link.SessionPath(sessionID):        "/workspace/sessions/" + sessionID,
		"/console":                         "/workspace/",
		"/console/alerts?state=firing":     "/workspace/alerts?state=firing",
		"/console/setup?code=abc":          "/workspace/setup?code=abc",
		"/console/sign-in?next=%2Fconsole": "/workspace/sign-in?next=%2Fconsole",
		"/console/incident-outcomes/x":     "/workspace/incident-outcomes/x",
	} {
		if a := e.browser().get(path); a.code != http.StatusFound || a.header.Get("Location") != want {
			t.Errorf("%s: %d %q, want %q", path, a.code, a.header.Get("Location"), want)
		}
	}
}

// TestTimelineKinds renders the timeline's kinds people read in words, the commands of a shell and a
// heartbeat's last success among them.
func TestTimelineKinds(t *testing.T) {
	e := newEnv(t, i18n.EN)
	one := 1
	tl := bridge.Timeline{Events: []bridge.Event{
		{At: e.now, Kind: "command", By: "claude-code", Machine: "edge-1", Text: "systemctl restart relay", ID: sessionID, Exit: &one},
		{At: e.now, Kind: "heartbeat", ID: "backup", Text: "the nightly backup"},
	}}
	rows := e.srv.events(tl, access{Until: e.now.Add(time.Hour), SessionDetail: true}, e.srv.labels(), "", false)
	if rows[0].Text != "claude-code ran a command on edge-1" || rows[0].Detail != "systemctl restart relay (exit 1)" || rows[0].Href != link.SignInPath(link.SessionPath(sessionID)) {
		t.Errorf("a command: %+v", rows[0])
	}
	if rows[1].Text != "Heartbeat backup last succeeded" || rows[1].Detail != "the nightly backup" {
		t.Errorf("a heartbeat: %+v", rows[1])
	}
}

func TestIcons(t *testing.T) {
	for _, name := range iconNames {
		if !strings.Contains(string(sprite), `<symbol id="i-`+name+`"`) {
			t.Errorf("the sprite lacks %s", name)
		}
	}
	if _, err := icon("no-such-icon", ""); err == nil {
		t.Error("an unknown icon draws")
	}
	if strings.Contains(string(sprite), "<script") || strings.Contains(string(sprite), "style=") {
		t.Error("the sprite holds more than shapes")
	}
}

func TestFeishuRecoveryInAlertTimeline(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		t.Run(string(lang), func(t *testing.T) {
			e := newEnv(t, lang)
			g, ok := e.st.Group(e.id)
			if !ok {
				t.Fatal("the fixture alert was missing")
			}
			g.Status, g.ResolvedAt = "resolved", e.now.Add(-time.Minute)
			g.Notifications = append(g.Notifications,
				store.Notification{At: g.ResolvedAt, Channel: "webhook", Event: "resolved", Result: "failed"},
				store.Notification{At: e.now, Channel: "webhook", Event: "resolved", Result: "ok"})
			if err := e.st.PutGroup(g); err != nil {
				t.Fatal(err)
			}

			page := e.shared(link.AlertPath(e.id))
			channel := e.srv.channel("webhook")
			for _, want := range []string{
				i18n.T(lang, "Recovery update submission to %s failed", channel),
				i18n.T(lang, "Recovery update accepted by %s", channel),
			} {
				if page.code != http.StatusOK || !strings.Contains(page.body, want) {
					t.Errorf("the alert timeline lacks %q (HTTP %d)", want, page.code)
				}
			}
		})
	}
}
