package web

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/status"
)

// The public status pages (package status computes them): served beside the console without signing
// in, at / and /status (the default page) and /status/<name>, with each incident's page, the page's
// JSON, an Atom feed and badges; and at / on a page's own host name, where nothing else of Beacon is
// reachable. They are on the family's site design (the site header with the family menu and the way
// into the console, a hero with the overall state, sections, the shared footer with the line about
// Beacon), need no script (Beacon's own small one reads a page again in the browser every so often,
// status-refresh.js), and are public and cacheable: a short Cache-Control and an ETag, indexed by search
// engines unless the page says noindex (robots.txt allows them), a Content-Security-Policy that allows
// nothing but Beacon's own styles, fonts and script, and the one analytics service a page may name. A page's own stylesheet is served as a file of its
// own, /status/<name>/style.css, checked to load nothing (catalog.CheckStatusCSS).

//go:embed templates/status/*.html
var statusTemplates embed.FS

func parseStatus(page string) *template.Template {
	return template.Must(template.New("").Funcs(statusFuncs).ParseFS(statusTemplates, "templates/status/layout.html", "templates/status/"+page))
}

var (
	statusPageTmpl     = parseStatus("page.html")
	statusIncidentTmpl = parseStatus("incident.html")
)

// statusCSP is the status pages' Content-Security-Policy: styles, fonts and script from Beacon only (a
// page's own stylesheet is one of Beacon's files, and the script is the refresh), what the refresh
// fetches from Beacon too, images from Beacon and the page's https logo, no forms.
const statusCSP = "default-src 'none'; style-src 'self'; font-src 'self'; script-src 'self'; connect-src 'self'; img-src 'self' data: https:; base-uri 'none'; " +
	"form-action 'none'; frame-ancestors 'none'"

// statusMaxAge is how long browsers and caches may keep a status page, its JSON, feed and badges.
// A page for someone signed in to the console, whose header says Console rather than Sign in, is
// privateMaxAge: no shared cache keeps it. (A shared cache may still hand a signed-in reader the page
// that says Sign in: both lead to /console, which knows who is signed in.)
const (
	statusMaxAge  = "public, max-age=30"
	privateMaxAge = "private, max-age=30"
)

// registerStatus adds the status pages, their JSON, feeds and badges, each served with the settings as
// they are now (current), the time zone included.
func (s *Server) registerStatus(mux *http.ServeMux) {
	mux.HandleFunc("GET /robots.txt", s.robots)
	if s.Status == nil {
		return
	}
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { s.current().statusPage(w, r, "", false) })
	mux.HandleFunc("GET /status.json", func(w http.ResponseWriter, r *http.Request) { s.current().statusJSON(w, r, "") })
	mux.HandleFunc("GET /status/{file}", func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutSuffix(r.PathValue("file"), ".json"); ok {
			s.current().statusJSON(w, r, name)
			return
		}
		s.current().statusPage(w, r, r.PathValue("file"), false)
	})
	mux.HandleFunc("GET /status/{name}/feed.atom", func(w http.ResponseWriter, r *http.Request) { s.current().statusFeed(w, r, r.PathValue("name"), false) })
	mux.HandleFunc("GET /status/{name}/style.css", func(w http.ResponseWriter, r *http.Request) { s.current().statusCSS(w, r, r.PathValue("name")) })
	mux.HandleFunc("GET /status/{name}/badge.svg", func(w http.ResponseWriter, r *http.Request) { s.current().statusBadge(w, r, r.PathValue("name"), "") })
	mux.HandleFunc("GET /status/{name}/monitors/{monitor}/badge.svg", func(w http.ResponseWriter, r *http.Request) { s.current().monitorBadge(w, r) })
	mux.HandleFunc("GET /status/{name}/components/{component}/badge.svg", func(w http.ResponseWriter, r *http.Request) {
		s.current().statusBadge(w, r, r.PathValue("name"), r.PathValue("component"))
	})
	mux.HandleFunc("GET /status/{name}/incidents/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.current().statusIncident(w, r, r.PathValue("name"), r.PathValue("id"), false)
	})
}

// Hosts serves a status page's own host name: the page at /, its incidents under /incidents/, its
// JSON, feed and badges, robots.txt and the static files the page needs; nothing else of Beacon, the
// console, the API and MCP included, answers there. Other hosts go to next.
func (s *Server) Hosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s == nil || s.Status == nil {
			next.ServeHTTP(w, r)
			return
		}
		def, ok := s.Status.ByHost(hostOnly(r.Host))
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			statusHeaders(w)
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "405 method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s := s.current() // the settings as they are now
		p := r.URL.Path
		switch {
		case p == "/":
			s.statusPage(w, r, def.Name, true)
		case p == "/status.json":
			s.statusJSON(w, r, def.Name)
		case p == "/feed.atom":
			s.statusFeed(w, r, def.Name, true)
		case p == "/badge.svg":
			s.statusBadge(w, r, def.Name, "")
		case p == "/style.css":
			s.statusCSS(w, r, def.Name)
		case p == "/robots.txt":
			statusHeaders(w)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write([]byte("User-agent: *\nAllow: /\n"))
		case strings.HasPrefix(p, "/static/"):
			s.static(w, r)
		case strings.HasPrefix(p, "/incidents/") && !strings.Contains(p[len("/incidents/"):], "/"):
			s.statusIncident(w, r, def.Name, p[len("/incidents/"):], true)
		case strings.HasPrefix(p, "/components/") && strings.HasSuffix(p, "/badge.svg"):
			c := strings.TrimSuffix(strings.TrimPrefix(p, "/components/"), "/badge.svg")
			if strings.Contains(c, "/") {
				statusNotFound(w)
				return
			}
			s.statusBadge(w, r, def.Name, c)
		default:
			statusNotFound(w)
		}
	})
}

// hostOnly is the host name of a Host header, without the port, in lower case.
func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

// robotsTxt lets search engines read the public pages (/, the status pages and what they load) and
// keeps them out of the console, the API, MCP and the old paths of the pages that signed links open.
const robotsTxt = "User-agent: *\nAllow: /\nAllow: /status\nAllow: /static/\n" +
	"Disallow: /console\nDisallow: /api/\nDisallow: /mcp\nDisallow: /alerts/\nDisallow: /sessions/\n"

func (s *Server) robots(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(robotsTxt))
}

// statusHeaders are set on every answer of the status pages: no X-Robots-Tag, unlike the console's.
func statusHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", statusCSP)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
}

func statusNotFound(w http.ResponseWriter) {
	statusHeaders(w)
	w.Header().Set("Cache-Control", "public, max-age=30")
	http.Error(w, "404 page not found", http.StatusNotFound)
}

// public writes a public answer with its entity tag, or 304 when the client has it already. Open is
// for what other sites may embed or fetch (the JSON, the feed, the badges).
func public(w http.ResponseWriter, r *http.Request, contentType string, body []byte, open bool) {
	cached(w, r, contentType, body, open, statusMaxAge, "")
}

// cached is public with the Cache-Control given, and the Content-Security-Policy given ("": statusCSP).
func cached(w http.ResponseWriter, r *http.Request, contentType string, body []byte, open bool, cacheControl, csp string) {
	statusHeaders(w)
	h := w.Header()
	if csp != "" {
		h.Set("Content-Security-Policy", csp)
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	h.Set("ETag", etag)
	h.Set("Cache-Control", cacheControl)
	if open {
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	}
	if match(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", contentType)
	_, _ = w.Write(body) //nolint:gosec // G705: the templates escape what the pages say, and a badge's text from its address is XML-escaped (drawBadge)
}

// match reports whether an If-None-Match header names the entity tag.
func match(header, etag string) bool {
	for t := range strings.SplitSeq(header, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == etag || t == "*" {
			return true
		}
	}
	return false
}

// statusOf computes the page called name ("": the default) in the language the request asks for.
func (s *Server) statusOf(r *http.Request, name string) (*status.Page, catalog.StatusPage, error) {
	def, ok := s.Status.Def(name)
	if !ok {
		return nil, def, status.ErrNotFound
	}
	return s.statusIn(r, def, r.URL.Query().Get("lang"))
}

func (s *Server) statusIn(r *http.Request, def catalog.StatusPage, lang string) (*status.Page, catalog.StatusPage, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	p, err := s.Status.Page(ctx, def.Name, lang)
	return p, def, err
}

// readerLang is the language a page's HTML is shown in, and the one its address without ?lang= shows
// this reader: the one the link names, else the first of the page's languages the browser asks for
// (Accept-Language), else the page's first. The JSON, the feed and the badges, which programs read,
// keep to the link and the page's first.
func readerLang(r *http.Request, def catalog.StatusPage) (lang, bare string) {
	bare = def.Langs()[0]
	for _, l := range i18n.Preferred(r.Header.Get("Accept-Language")) {
		if slices.Contains(def.Langs(), string(l)) {
			bare = string(l)
			break
		}
	}
	return status.Lang(def, cmp.Or(r.URL.Query().Get("lang"), bare)), bare
}

// readerPage is the page called name for someone reading it, in readerLang's language.
func (s *Server) readerPage(r *http.Request, name string) (*status.Page, catalog.StatusPage, string, error) {
	def, ok := s.Status.Def(name)
	if !ok {
		return nil, def, "", status.ErrNotFound
	}
	lang, bare := readerLang(r, def)
	p, def, err := s.statusIn(r, def, lang)
	return p, def, bare, err
}

func (s *Server) statusPage(w http.ResponseWriter, r *http.Request, name string, onHost bool) {
	p, def, bare, err := s.readerPage(r, name)
	if err != nil {
		statusNotFound(w)
		return
	}
	s.renderPublic(w, r, statusPageTmpl, s.statusView(r, p, def, bare, onHost))
}

func (s *Server) statusIncident(w http.ResponseWriter, r *http.Request, name, id string, onHost bool) {
	p, def, bare, err := s.readerPage(r, name)
	if err != nil {
		statusNotFound(w)
		return
	}
	in, ok := p.Incident(id)
	if !ok {
		statusNotFound(w)
		return
	}
	v := s.statusView(r, p, def, bare, onHost)
	iv := v.incident(in, true)
	v.Incident = &iv
	v.Title = in.Title + " – " + p.Title
	s.renderPublic(w, r, statusIncidentTmpl, v)
}

// renderPublic writes a public page: cacheable by anyone, unless it names the reader's sign-in.
func (s *Server) renderPublic(w http.ResponseWriter, r *http.Request, t *template.Template, v *statusView) {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", v); err != nil {
		s.log().Error("status page template failed", "err", err)
		statusHeaders(w)
		http.Error(w, "500 internal server error", http.StatusInternalServerError)
		return
	}
	cacheControl := statusMaxAge
	if v.private {
		cacheControl = privateMaxAge
	}
	if v.NoIndex {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	}
	if len(v.Langs) > 1 { // which language, and the links that keep to it, follow the browser's
		w.Header().Set("Vary", "Accept-Language")
	}
	csp := ""
	if v.Analytics != nil {
		csp = v.Analytics.csp
	}
	cached(w, r, "text/html; charset=utf-8", buf.Bytes(), false, cacheControl, csp)
}

func (s *Server) statusJSON(w http.ResponseWriter, r *http.Request, name string) {
	p, def, err := s.statusOf(r, name)
	if err != nil {
		statusNotFound(w)
		return
	}
	noIndex(w, def)
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		statusNotFound(w)
		return
	}
	public(w, r, "application/json; charset=utf-8", append(b, '\n'), true)
}

// noIndex asks search engines to leave out what a page that says noindex answers.
func noIndex(w http.ResponseWriter, def catalog.StatusPage) {
	if def.NoIndex {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	}
}

// statusCSS is a page's own stylesheet, checked again as it is served: a page whose stylesheet would
// load something gets none.
func (s *Server) statusCSS(w http.ResponseWriter, r *http.Request, name string) {
	def, ok := s.Status.Def(name)
	if !ok || def.CSS == "" {
		statusNotFound(w)
		return
	}
	css := def.CSS
	if err := catalog.CheckStatusCSS(css); err != nil {
		s.log().Warn("a status page's stylesheet is not served", "page", def.Name, "err", err)
		css = ""
	}
	noIndex(w, def)
	public(w, r, "text/css; charset=utf-8", []byte(css), false)
}

// cssAddress is where a page's own stylesheet is, with a digest of it so that a change is fetched at
// once; "" when it has none.
func cssAddress(def catalog.StatusPage, base string) string {
	if def.CSS == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(def.CSS))
	return base + "/style.css?v=" + hex.EncodeToString(sum[:6])
}

// ---- the view

// statusView is what the templates of the public pages read: a status page, one of its incidents, or
// the page at / without a status page (P nil). Name is the site's, in the header and the footer;
// SignIn the header's way into the console (nil where there is none); Powered the footer's line about
// Beacon (nil when the configuration leaves it out).
type statusView struct {
	Lang, Title, Name, Brand, Version string
	Mark, Icons                       template.HTML
	SignIn                            *linkView
	Powered                           *powered
	P                                 *status.Page
	L                                 statusLabels
	Root, Canonical, Feed, JSON       string
	Description                       string
	Tone, StateText                   string
	Langs                             []langLink
	LangName                          string
	Alternates                        []langLink
	Menu                              *menuView
	Pages                             []linkView // the landing page's list of the status pages
	Landing                           *landingView
	FooterLinks                       []linkView
	Updated                           string
	Active                            []incidentView
	Ongoing, Upcoming                 []windowView
	Groups                            []componentGroup
	UpcomingID                        string // the anchor of what is planned: maintenance, unless what goes on now has it
	Past                              []pastDay
	Incident                          *incidentView
	Locations                         int
	LocationCount                     string // "3 probe locations"
	Refresh                           int    // seconds between the browser's reads of the page; 0: none
	NoIndex                           bool   // search engines are asked to leave the page out
	CSS                               string // the address of the page's own stylesheet, if it has one
	Analytics                         *analyticsView

	viewState
	private  bool                        // the page names the reader's sign-in
	certDays func(status.Component) *int // the soonest certificate expiry of a component's monitors; nil: not shown
}

// analyticsView is how a page loads the web analytics it names: the service's script with the attributes
// it reads (Plausible's data-domain, Umami's data-website-id), and for Google Analytics and Matomo first
// Beacon's starter (status-analytics.js), which sets them up from its own data-* attributes. The page's
// Content-Security-Policy (csp) adds the service's address to what scripts may load and fetch.
type analyticsView struct {
	Provider, SiteID, Script string
	Domain, Website, Base    string
	Start                    bool
	csp                      string
}

func analyticsOf(a *catalog.StatusAnalytics) *analyticsView {
	if a == nil {
		return nil
	}
	origin := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		return u.Scheme + "://" + u.Host
	}
	v := &analyticsView{Provider: a.Provider, SiteID: a.SiteID}
	var scripts, connects string
	switch a.Provider {
	case "plausible":
		v.Script, v.Domain = cmp.Or(a.URL, catalog.PlausibleScript), a.SiteID
		scripts, connects = origin(v.Script), origin(v.Script)
	case "umami":
		v.Script, v.Website = a.URL, a.SiteID
		scripts, connects = origin(v.Script), origin(v.Script)
	case "matomo":
		v.Base = strings.TrimSuffix(a.URL, "/") + "/"
		v.Script, v.Start = v.Base+"matomo.js", true
		scripts, connects = origin(v.Base), origin(v.Base)
	case "google":
		v.Script, v.Start = "https://www.googletagmanager.com/gtag/js?id="+url.QueryEscape(a.SiteID), true
		scripts = "https://www.googletagmanager.com"
		connects = "https://*.google-analytics.com https://*.analytics.google.com https://*.googletagmanager.com"
	default:
		return nil
	}
	if scripts == "" {
		return nil
	}
	v.csp = strings.Replace(strings.Replace(statusCSP, "script-src 'self'", "script-src 'self' "+scripts, 1), "connect-src 'self'", "connect-src 'self' "+connects, 1)
	return v
}

// certTone is how a certificate's days left look: due within a week danger, within 30 days warning.
func certTone(days int) string {
	switch {
	case days < 7:
		return "danger"
	case days < 30:
		return "warning"
	}
	return "success"
}

type langLink struct {
	Code, Name, Href, HrefLang string
	Current                    bool
}

type linkView struct{ Title, URL string }

type menuView struct {
	Title  string
	Groups []menuGroup
}

type menuGroup struct {
	Title string
	Links []linkView
}

type componentGroup struct {
	Title, Description string
	Items              []componentView
}

type componentView struct {
	Name, Title, Description string
	State, Tone, Avail       string
	Strip                    string
	Cells                    []cellView
	RecentStrip              string
	Recent                   []cellView // its last minutes, one by one
	Cert, CertTone           string     // when the page shows certificate expiry: the soonest of its monitors'
}

type cellView struct{ Class, Title string }

// RecentDays lists the same days as the strip with the most recent first.
func (c componentView) RecentDays() []cellView {
	days := slices.Clone(c.Cells)
	slices.Reverse(days)
	return days
}

type incidentView struct {
	ID, Title, Href, Tone, Impact, State string
	ImpactTone                           string
	Components                           string
	Started, StartedISO                  string
	Resolved, ResolvedISO, Took          string
	Updates                              []updateView
}

type updateView struct {
	When, WhenISO, Kind, Text, By string
	Agent                         bool
}

type windowView struct {
	L                                statusLabels
	Title, Description, Components   string
	Starts, StartsISO, Ends, EndsISO string
	UntilEnded                       bool
}

// pastDay is a day of the page's last 30 on which something ended up in the past, with what began on it.
type pastDay struct {
	Day   string
	Items []pastItem
}

type pastItem struct {
	Title, Href, Tone, Meta string
}

// statusView builds the view of a page for a request: on its own host, or under /status. bare is the
// language the page's addresses without ?lang= show this reader, so that its links name the page's
// language only when that differs.
// locationCount says how many probe locations a page's verdicts come from, "1 probe location" or
// "3 probe locations".
func locationCount(l i18n.Lang, n int) string {
	if n == 1 {
		return i18n.T(l, "1 probe location")
	}
	return i18n.T(l, "%d probe locations", n)
}

func (s *Server) statusView(r *http.Request, p *status.Page, def catalog.StatusPage, bare string, onHost bool) *statusView {
	l := i18n.Lang(p.Language)
	base, root := "/status/"+def.Name, "/status/"+def.Name
	jsonPath := base + ".json"
	if onHost {
		base, root, jsonPath = "", "/", "/status.json"
	}
	q := ""
	if p.Language != bare {
		q = "?lang=" + url.QueryEscape(p.Language)
	}
	canonical := p.URL // each language's own address: the first's without ?lang=, so that search engines index both
	if p.URL != "" && p.Language != def.Langs()[0] {
		canonical += "?lang=" + url.QueryEscape(p.Language)
	}
	brand := def.Brand
	if brand == "" {
		brand = "beacon"
	}
	v := &statusView{Lang: l.HTML(), Title: p.Title, Name: p.Title, Brand: brand, Version: s.version(), Icons: statusSprite, P: p, L: statusLabelsIn(l),
		Root: root + q, Canonical: canonical, Feed: base + "/feed.atom", JSON: jsonPath, Description: p.Description, Locations: len(p.Locations), LocationCount: locationCount(l, len(p.Locations))}
	v.Mark = mark(brand)
	v.Refresh, v.NoIndex, v.CSS, v.Analytics = def.Refresh(), def.NoIndex, cssAddress(def, base), analyticsOf(def.Analytics)
	v.SignIn, v.private = s.consoleLink(r, l, onHost)
	v.Powered = s.poweredBy(l)
	v.base, v.q, v.l, v.loc = base, q, l, s.loc()
	v.Tone, v.StateText = stateTone(p.Status), v.stateText(p.Status)
	v.Updated = v.L.updatedAt(v.clock(p.Updated))
	// the same page in each language: the menu names the language always, since the address without it
	// follows the browser; the alternates for search engines are each language's own address, and the
	// one without ?lang= for everyone else (x-default)
	for _, code := range def.Langs() {
		lg := i18n.Lang(code)
		ll := langLink{Code: lg.HTML(), Name: lg.Name(), Href: r.URL.Path + "?lang=" + code, HrefLang: lg.HTML(), Current: code == p.Language}
		v.Langs = append(v.Langs, ll)
		if ll.Current {
			v.LangName = ll.Name
		}
		alt := ll
		if code == def.Langs()[0] {
			alt.Href = r.URL.Path
		}
		v.Alternates = append(v.Alternates, alt)
	}
	v.Alternates = append(v.Alternates, langLink{Href: r.URL.Path, HrefLang: "x-default"})
	if len(v.Langs) < 2 {
		v.Langs, v.Alternates = nil, nil
	}
	if len(def.Menu.Groups) > 0 {
		m := &menuView{Title: def.Menu.Title.In(p.Language)}
		for _, g := range def.Menu.Groups {
			mg := menuGroup{Title: g.Title.In(p.Language)}
			for _, ln := range g.Links {
				mg.Links = append(mg.Links, linkView{Title: ln.Title.In(p.Language), URL: ln.URL})
			}
			m.Groups = append(m.Groups, mg)
		}
		v.Menu = m
	}
	for _, ln := range []linkView{{v.L.Home, p.Links.Home}, {v.L.Docs, p.Links.Docs}, {v.L.Abuse, p.Links.Abuse}, {v.L.Privacy, p.Links.Privacy}} {
		if ln.URL != "" {
			v.FooterLinks = append(v.FooterLinks, ln)
		}
	}
	for _, in := range p.Incidents {
		if in.Status == "active" {
			v.Active = append(v.Active, v.incident(in, false))
		}
	}
	for _, w := range p.Maintenance {
		wv := v.window(w)
		switch w.Status {
		case "active":
			v.Ongoing = append(v.Ongoing, wv)
		case "scheduled":
			v.Upcoming = append(v.Upcoming, wv)
		}
	}
	v.UpcomingID = "maintenance"
	if len(v.Ongoing) > 0 {
		v.UpcomingID = "scheduled"
	}
	if def.ShowCertExpiry && s.MonitorFigures != nil {
		v.certDays = func(c status.Component) *int {
			var soonest *int
			for _, id := range c.Services() {
				if f, ok := s.MonitorFigures(id); ok && f.CertDays != nil && (soonest == nil || *f.CertDays < *soonest) {
					soonest = f.CertDays
				}
			}
			return soonest
		}
	}
	v.Groups = v.componentGroups(p)
	v.Past = v.past(p)
	return v
}

// The view's own state, for its helpers.
type viewState struct {
	base, q string
	l       i18n.Lang
	loc     *time.Location
}

func (v *statusView) clock(t time.Time) string { return t.In(v.loc).Format("2006-01-02 15:04 MST") }

func (v *statusView) stateText(state string) string {
	switch state {
	case status.Operational:
		return v.L.Operational
	case status.Degraded:
		return v.L.Degraded
	case status.Down:
		return v.L.Down
	case status.Maintenance:
		return v.L.InMaintenance
	}
	return v.L.NoData
}

// uptimeClass is the class of a day's or a minute's cell in a bar, by its state; none for no data.
func uptimeClass(state string) string {
	switch state {
	case status.Operational:
		return "ol-uptime-ok"
	case status.Degraded:
		return "ol-uptime-degraded"
	case status.Down:
		return "ol-uptime-down"
	case status.Maintenance:
		return "bc-uptime-maintenance"
	}
	return ""
}

// stateTone is the design system's tone of a state.
func stateTone(state string) string {
	switch state {
	case status.Operational:
		return "success"
	case status.Degraded:
		return "warning"
	case status.Down:
		return "danger"
	case status.Maintenance:
		return "info"
	}
	return ""
}

func (v *statusView) incident(in status.Incident, all bool) incidentView {
	iv := incidentView{ID: in.ID, Title: in.Title, Href: v.base + "/incidents/" + in.ID + v.q, Tone: stateTone(in.Impact), ImpactTone: stateTone(in.Impact), Impact: v.stateText(in.Impact),
		Started: v.clock(in.Started), StartedISO: in.Started.UTC().Format(time.RFC3339)}
	iv.State = v.L.Ongoing
	if in.Status == "resolved" {
		iv.State, iv.Tone = v.L.Resolved, "success"
	}
	iv.Components = v.componentTitles(in.Components)
	if in.Resolved != nil {
		iv.Resolved, iv.ResolvedISO = v.clock(*in.Resolved), in.Resolved.UTC().Format(time.RFC3339)
		iv.Took = bridge.Roughly(v.l, in.Resolved.Sub(in.Started))
	}
	for i, u := range in.Updates {
		if !all && i >= 3 {
			break
		}
		uv := updateView{When: v.clock(u.At), WhenISO: u.At.UTC().Format(time.RFC3339), Text: u.Text, Agent: u.By == "agent"}
		switch u.Kind {
		case "detected":
			uv.Kind = v.L.Detected
		case "acknowledged":
			uv.Kind = v.L.Acknowledged
		case "resolved":
			uv.Kind = v.L.Resolved
		default:
			uv.Kind = v.L.Update
			uv.By = v.L.ByPerson
			if uv.Agent {
				uv.By = v.L.ByAgent
			}
		}
		iv.Updates = append(iv.Updates, uv)
	}
	return iv
}

func (v *statusView) componentTitles(names []string) string {
	var out []string
	for _, n := range names {
		if c, ok := v.P.Component(n); ok {
			out = append(out, c.Title)
		}
	}
	return joinList(v.l, out)
}

// joinList joins items as the language does.
func joinList(l i18n.Lang, items []string) string {
	out := ""
	for i, it := range items {
		if i == 0 {
			out = it
		} else {
			out = i18n.T(l, "%s, %s", out, it)
		}
	}
	return out
}

func (v *statusView) window(w status.Window) windowView {
	return windowView{L: v.L, Title: w.Title, Description: w.Description, Components: v.componentTitles(w.Components),
		Starts: v.clock(w.Starts), StartsISO: w.Starts.UTC().Format(time.RFC3339), Ends: v.clock(w.Ends), EndsISO: w.Ends.UTC().Format(time.RFC3339),
		UntilEnded: w.UntilEnded}
}

func (v *statusView) componentGroups(p *status.Page) []componentGroup {
	view := func(c status.Component) componentView {
		cv := componentView{Name: c.Name, Title: c.Title, Description: c.Description, State: v.stateText(c.Status), Tone: stateTone(c.Status)}
		if c.Availability != nil {
			cv.Avail = v.L.percent(*c.Availability)
		}
		days := map[string]int{}
		for _, d := range c.History {
			days[d.Status]++
			cv.Cells = append(cv.Cells, cellView{Class: uptimeClass(d.Status), Title: v.L.cell(d.Date, v.stateText(d.Status), d.Availability)})
		}
		cv.Strip = v.L.strip(len(c.History), cv.Avail, days[status.Down], days[status.Degraded], days[status.Maintenance])
		minutes := map[string]int{}
		for _, m := range c.Recent {
			minutes[m.Status]++
			cv.Recent = append(cv.Recent, cellView{Class: uptimeClass(m.Status), Title: v.L.minute(m.At.In(v.loc).Format("15:04 MST"), v.stateText(m.Status))})
		}
		cv.RecentStrip = v.L.recentStrip(len(c.Recent), minutes[status.Down], minutes[status.Degraded], minutes[status.Maintenance])
		if v.certDays != nil {
			if days := v.certDays(c); days != nil {
				cv.Cert, cv.CertTone = v.L.certificate(*days), certTone(*days)
			}
		}
		return cv
	}
	// the components in no group first, without a heading, then each group under its own
	var rest componentGroup
	for _, c := range p.Components {
		if c.Group == "" {
			rest.Items = append(rest.Items, view(c))
		}
	}
	var out []componentGroup
	if len(rest.Items) > 0 {
		out = append(out, rest)
	}
	for _, g := range p.Groups {
		cg := componentGroup{Title: g.Title, Description: g.Description}
		for _, name := range g.Components {
			if c, ok := p.Component(name); ok {
				cg.Items = append(cg.Items, view(c))
			}
		}
		if len(cg.Items) > 0 {
			out = append(out, cg)
		}
	}
	return out
}

// past lists what ended in the last 30 days, incidents and maintenance, by the day it began on, the
// newest first.
func (v *statusView) past(p *status.Page) []pastDay {
	type item struct {
		at time.Time
		pastItem
	}
	at := func(t time.Time) string { return t.In(v.loc).Format("15:04 MST") } // the day heads its items
	var items []item
	for _, in := range p.Incidents {
		if in.Status != "resolved" {
			continue
		}
		meta := v.L.startedAt(at(in.Started))
		if in.Resolved != nil {
			meta = v.L.lasted(at(in.Started), bridge.Roughly(v.l, in.Resolved.Sub(in.Started)))
		}
		items = append(items, item{in.Started, pastItem{Title: in.Title, Href: v.base + "/incidents/" + in.ID + v.q, Tone: stateTone(in.Impact), Meta: meta}})
	}
	for _, w := range p.Maintenance {
		if w.Status == "completed" {
			items = append(items, item{w.Starts, pastItem{Title: v.L.maintenanceOf(w.Title), Tone: "info",
				Meta: v.L.lasted(at(w.Starts), bridge.Roughly(v.l, w.Ends.Sub(w.Starts)))}})
		}
	}
	slices.SortStableFunc(items, func(a, b item) int { return b.at.Compare(a.at) })
	var out []pastDay
	for _, it := range items {
		day := it.at.In(v.loc).Format(time.DateOnly)
		if n := len(out); n == 0 || out[n-1].Day != day {
			out = append(out, pastDay{Day: day})
		}
		d := &out[len(out)-1]
		d.Items = append(d.Items, it.pastItem)
	}
	return out
}
