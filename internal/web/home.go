package web

import (
	"net/http"
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
)

// The site's root. / is public: the default status page, as /status serves it, unless that page has a
// host name of its own (it lives there, and Beacon's own host is then the console's); otherwise a
// landing page with the status pages, the way into the console, and how to connect an agent.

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
		L: statusLabelsIn(l), Root: "/", Description: i18n.T(l, "Agent-native SRE infrastructure.")}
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
