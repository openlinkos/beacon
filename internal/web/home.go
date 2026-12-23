package web

import (
	"net/http"
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/web/link"
)

// The site's root, and the console's old paths. / is public: the default status page, as /status
// serves it, unless that page has a host name of its own (it lives there, and Beacon's own host is
// then the console's); otherwise a landing page with the status pages, the way into the console, and
// how to connect an agent. The console was at the root until 0.3.0; its old paths send people
// on to /console, and the links handed out until then (signed for /alerts/{id} and /sessions/{id})
// keep working until they expire.

var landingTmpl = parseStatus("landing.html")

type landingFeature struct {
	Icon, Title, Text string
}

type landingSnippet struct {
	Title, Label, Code string
}

type landingView struct {
	DocsURL        string
	DocsLabel      string
	FunctionsTitle string
	Functions      []landingFeature
	ConnectTitle   string
	Snippets       []landingSnippet
	PagesTitle     string
}

// home is the site's root: the default status page, which chooses its own language, or the landing
// page in the reader's.
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	if s.Status != nil {
		if def, ok := s.Status.Def(""); ok && def.Host == "" {
			s.current().statusPage(w, r, "", false)
			return
		}
	}
	s.landing(w, r)
}

func (s *Server) publicBaseURL(r *http.Request) string {
	if u := s.Pages.BaseURL(); u != "" {
		return u
	}
	if r != nil && r.Host != "" {
		scheme := "https"
		if strings.HasPrefix(r.Host, "localhost") || strings.HasPrefix(r.Host, "127.0.0.1") {
			scheme = "http"
		}
		return scheme + "://" + r.Host
	}
	return "https://status.example.com"
}

// landing is the page at / without a status page there: the published status pages, the way into the
// console, and how to connect an agent. It speaks the language ?lang= names, else the reader's
// (forRequest: the language they chose in the console, else their browser's), else the deployment's.
func (s *Server) landing(w http.ResponseWriter, r *http.Request) {
	l := s.Lang
	switch r.URL.Query().Get("lang") {
	case "zh", "zh-CN":
		l = i18n.ZH
	case "en":
		l = i18n.EN
	}
	name := s.Branding.Name()
	v := &statusView{Lang: l.HTML(), Title: name, Name: name, Brand: "beacon", Version: s.version(), Icons: statusSprite,
		L: statusLabelsIn(l), Root: "/", Description: i18n.T(l, "Self-hosted monitoring, bastion and password vault.")}
	v.Mark = mark(v.Brand)
	v.SignIn, v.private = s.consoleLink(r, l, false)
	if _, err := r.Cookie(langCookie); err == nil {
		v.private = true // in the language the reader chose, which no shared cache should hand another
	}
	v.Powered = s.poweredBy(l)
	for _, code := range []string{"en", "zh"} {
		lg := i18n.Lang(code)
		ll := langLink{Code: lg.HTML(), Name: lg.Name(), Href: "/?lang=" + code, HrefLang: lg.HTML(), Current: lg == l}
		v.Langs = append(v.Langs, ll)
		if ll.Current {
			v.LangName = ll.Name
		}
	}
	for _, p := range s.Status.Pages() {
		v.Pages = append(v.Pages, linkView{Title: p.Title.In(string(l)), URL: s.Status.URL(p, "")})
	}
	baseURL := s.publicBaseURL(r)
	mcpURL := baseURL + "/mcp"
	claudeCmd, codexCmd := "claude mcp add --transport http --scope user beacon "+mcpURL, "codex mcp add beacon --url "+mcpURL
	lv := &landingView{
		FunctionsTitle: i18n.T(l, "Functions"),
		Functions: []landingFeature{
			{Icon: "activity", Title: i18n.T(l, "Monitoring"), Text: i18n.T(l, "Check services from several locations and alert people when they fail")},
			{Icon: "terminal", Title: i18n.T(l, "Bastion"), Text: i18n.T(l, "Sign in to machines, clusters and databases, with recordings")},
			{Icon: "shield-check", Title: i18n.T(l, "Vault"), Text: i18n.T(l, "Keep and share passwords, keys and API credentials")},
		},
		ConnectTitle: i18n.T(l, "Connect an agent"),
		Snippets: []landingSnippet{
			{Title: "Claude Code", Label: i18n.T(l, "MCP over HTTP + OAuth"), Code: claudeCmd},
			{Title: "Codex", Label: i18n.T(l, "MCP over HTTP + OAuth"), Code: codexCmd},
			{Title: "REST API", Label: "REST / OpenAPI 3.1", Code: "curl -H \"Authorization: Bearer $BEACON_TOKEN\" " + baseURL + "/api/v1/me"},
		},
		PagesTitle: i18n.T(l, "Status pages"),
	}
	if v.Powered != nil {
		lv.DocsURL = v.Powered.Docs
		lv.DocsLabel = i18n.T(l, "Documentation")
	}
	v.Landing = lv
	s.renderPublic(w, r, landingTmpl, v)
}

// consoleLink is the public header's way into the console: Console for someone signed in, Sign in for
// anyone else, both to the console, which asks whoever is not signed in to sign in. There is none on a
// status page's own host, where the console does not answer, nor without the console. Private says the
// link names the reader's sign-in.
func (s *Server) consoleLink(r *http.Request, l i18n.Lang, onHost bool) (_ *linkView, private bool) {
	if onHost || !s.Console() {
		return nil, false
	}
	if s.viewer(r) != nil {
		return &linkView{Title: i18n.T(l, "Console"), URL: "/workspace/"}, true
	}
	return &linkView{Title: i18n.T(l, "Sign in"), URL: "/workspace/"}, false
}

// movedPaths are the console's pages as they were before it moved under /console.
var movedPaths = []string{"/sign-in", "/alerts", "/alerts/{id}", "/machines", "/machines/{name}", "/sessions", "/sessions/{id}",
	"/sessions/{id}/recording", "/tokens", "/config", "/config/history/{version}", "/agents", "/audit", "/changes"}

func (s *Server) registerMoved(mux *http.ServeMux) {
	for _, p := range movedPaths {
		mux.HandleFunc("GET "+p, s.moved)
	}
}

// moved sends a request for an old path on to the page's place under /console, with its query. A
// signed link to an alert's or a session's page names the old path inside its signature: one that
// verifies there goes on with a signature for the new path that expires when the old one does. Any
// other signature (forged, expired, for another path) is dropped, and the page then judges the request
// as it does any other: a plain 404, unless the reader is signed in or sends a token.
func (s *Server) moved(w http.ResponseWriter, r *http.Request) {
	headers(w)
	w.Header().Set("Cache-Control", "no-store")
	to, query := consolePath(r.URL.EscapedPath()), r.URL.RawQuery
	if r.URL.Path == "/agents" { // the hooks' page, which was called Agents before agents had pages of their own
		to = consolePath("/hooks")
	}
	if q := r.URL.Query(); q.Has(link.Param) {
		sig := q.Get(link.Param)
		q.Del(link.Param)
		if now, ok := link.Moved(r.URL.Path); ok && s.Pages != nil && s.Pages.Signer != nil {
			if grant, ok := s.Pages.Signer.VerifyGrant(http.MethodGet, r.URL.Path, sig); ok {
				if movedSignature := s.Pages.Signer.Derive(http.MethodGet, now, grant); movedSignature != "" {
					q.Set(link.Param, movedSignature)
				}
			}
		}
		query = q.Encode()
	}
	if query != "" {
		to += "?" + query
	}
	http.Redirect(w, r, to, http.StatusPermanentRedirect) //nolint:gosec // G710: always a path under /console on this site
}
