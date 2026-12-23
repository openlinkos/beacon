// Package web serves the browser: the console (a React application under /workspace, which calls the
// REST API with its session, workspacefiles.go), and the pages that must work without it. Those are the
// public ones at the site's root (the status pages and their badges, or a page that names the
// deployment), the pages people open from the chat without an account (an alert's page with its
// timeline and the sessions on its machines, a session's page with its replay; view-only, with a signed
// link from package link or a bearer credential carrying the scope the matching API route needs), and
// the page where a person allows an MCP client (oauth.go). They are HTML from embedded templates on the
// design system @openlinkos/ui (vendored under static/ol), in the configured language, readable on a
// phone; every page says it runs on Beacon and links to the project (brand.go).
//
// A wrong or expired link is a plain 404, so that it reveals nothing, not even that the page exists. A
// person signed in to the console opens the console's own page instead. Text from outside Beacon reaches
// the pages cleaned by the bridge and is escaped by html/template on the way out; the pages carry no
// inline script or style, and their Content-Security-Policy allows nothing from elsewhere.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/oauth"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/status"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

//go:embed templates/*.html
var templates embed.FS

//go:embed static
var static embed.FS

// parse makes a page's template: the shell, the shared parts, then the page's own file.
func parse(page string) *template.Template {
	return template.Must(template.New("").Funcs(funcs).ParseFS(templates, "templates/shell.html", "templates/parts.html", "templates/"+page))
}

var (
	alertTmpl   = parse("alert.html")
	sessionTmpl = parse("session.html")
)

// CSP is the pages' Content-Security-Policy: scripts, styles and fonts from Beacon itself only (the
// player's terminal runs as WebAssembly, hence wasm-unsafe-eval), no inline script or style, fetches
// and forms to Beacon only.
const CSP = "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; font-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Server serves the pages. SSH is nil when the channel is off (session pages are then 404); Auth checks
// bearer tokens (nil: only signed links open pages); Pages checks the links' signatures and signs the
// links inside pages (nil: only tokens open pages, and pages link nowhere).
//
// The console needs Store, where its sign-ins are kept: nil leaves it out, and only the pages opened
// from the chat are served. Config is the configuration Beacon holds (the badges read it), Hooks the
// agent hooks configured, and Version Beacon's own. Branding is what the public pages say of the
// deployment and of Beacon.
type Server struct {
	Bridge   *bridge.Bridge
	SSH      *sshgate.Gate
	Auth     *api.Auth
	Pages    *link.Pages
	Lang     i18n.Lang
	Location *time.Location
	Log      *slog.Logger
	Now      func() time.Time

	Store  *store.Store
	Config *configdb.Service
	Hooks  []config.Agent
	// MonitorFigures are a monitor's figures for its public badges (monitor_badges.go); nil: no badges.
	MonitorFigures func(id string) (MonitorFigures, bool)
	// MonitorUptime is a monitor's uptime and average response time over a window of the badge's own.
	MonitorUptime func(id string, window time.Duration) (share, latencyMS *float64)
	Version       string

	// Status computes the public status pages (status.go); nil leaves them out.
	Status   *status.Service
	Branding config.Branding

	// OAuth is Beacon's authorization server for MCP clients (package oauth); nil leaves /oauth/authorize out.
	OAuth *oauth.Server

	live *atomic.Pointer[webRuntime]
}

type webRuntime struct {
	lang     i18n.Lang
	location *time.Location
	hooks    []config.Agent
	branding config.Branding
}

const langCookie = "beacon-lang"

// UpdateSettings updates the web server's live language, timezone, wake hooks and branding without restarting.
func (s *Server) UpdateSettings(lang i18n.Lang, loc *time.Location, hooks []config.Agent, branding config.Branding) {
	if s.live == nil {
		return
	}
	s.live.Store(&webRuntime{
		lang:     lang,
		location: loc,
		hooks:    slices.Clone(hooks),
		branding: branding,
	})
}

func (s *Server) runtime() webRuntime {
	if s.live != nil {
		if rt := s.live.Load(); rt != nil {
			return *rt
		}
	}
	return webRuntime{
		lang:     s.Lang,
		location: s.Location,
		hooks:    s.Hooks,
		branding: s.Branding,
	}
}

// current returns a shallow view of Server with the settings as they are now (language, time zone, wake
// hooks, branding), without any reader's preference: for the public pages any cache may keep, which
// choose their own language.
func (s *Server) current() *Server {
	rt := s.runtime()
	cp := *s
	cp.Lang = rt.lang
	cp.Location = rt.location
	cp.Hooks = rt.hooks
	cp.Branding = rt.branding
	return &cp
}

// forRequest returns a shallow request-scoped view of Server with live settings and any browser language preference applied.
func (s *Server) forRequest(r *http.Request) *Server {
	cp := s.current()
	if r != nil {
		// The person's choice (the cookie), else what their browser asks for, else the deployment's.
		chosen := false
		if c, err := r.Cookie(langCookie); err == nil {
			switch c.Value {
			case "zh":
				cp.Lang, chosen = i18n.ZH, true
			case "en":
				cp.Lang, chosen = i18n.EN, true
			}
		}
		if prefs := i18n.Preferred(r.Header.Get("Accept-Language")); !chosen && len(prefs) > 0 {
			cp.Lang = prefs[0]
		}
	}
	return cp
}

// reader serves page on the request's view of the server (forRequest): with the settings as they are
// now, not as they were when Beacon started, in the language the reader chose or their browser asks for.
func (s *Server) reader(page func(*Server, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { page(s.forRequest(r), w, r) }
}

// Register adds the pages' routes to mux: GET / is public (home.go), the console is under /workspace,
// the pages a link opens under /console, and the paths those had before they moved there send people on
// to their new place.
func (s *Server) Register(mux *http.ServeMux) {
	if s != nil && s.live == nil {
		s.live = new(atomic.Pointer[webRuntime])
	}
	mux.HandleFunc("GET /{$}", s.reader((*Server).home))
	mux.HandleFunc("GET "+link.AlertPath("{id}"), s.shared((*Server).alert))
	mux.HandleFunc("GET "+link.IncidentPath("{id}", "{episode}"), s.shared((*Server).alert))
	mux.HandleFunc("GET "+link.SessionPath("{id}"), s.shared((*Server).session))
	mux.HandleFunc("GET "+link.RecordingPath("{id}"), s.reader((*Server).recording))
	mux.HandleFunc("GET /static/{file}", s.static)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) { // what browsers ask for unasked
		r.URL.Path = "/static/favicon.svg"
		s.static(w, r)
	})
	mux.HandleFunc("GET /static/ol/{file}", s.static)
	mux.HandleFunc("GET /static/ol/fonts/{file}", s.static)
	s.registerMoved(mux)
	s.registerStatus(mux)
	if s.Console() {
		s.registerConsole(mux)
		registerWorkspaceFiles(mux, static)
	}
}

// shared serves an alert's or a session's page to a reader without an account: with a signed link, or a
// bearer credential. A person signed in, and anyone with neither, goes to the console's page of the
// same name, where the console asks whoever is not signed in to sign in first.
func (s *Server) shared(page func(*Server, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		signed := r.URL.Query().Has(link.Param) && s.viewer(r) == nil
		if signed || r.Header.Get("Authorization") != "" {
			page(s.forRequest(r), w, r)
			return
		}
		q := r.URL.Query()
		q.Del(link.Param)
		r.URL.RawQuery = q.Encode()
		toWorkspace(w, r)
	}
}

// consolePath is the path of a page of the console: p under /console ("" for the overview).
func consolePath(p string) string { return link.Root + p }

// Console reports whether the console is served (it needs the store for its sign-ins).
func (s *Server) Console() bool { return s != nil && s.Store != nil && s.Bridge != nil }

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// t renders a message in the pages' language.
func (s *Server) t(format string, args ...any) string { return i18n.T(s.Lang, format, args...) }

// headers are set on every answer, pages and 404s alike.
func headers(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", CSP)
	h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
}

// notFound is the one answer for a page that does not exist, a link that does not verify and a token
// that does not do: none of them learns anything.
func notFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "404 page not found", http.StatusNotFound)
}

// access is how a request may see a page: a bearer principal or an anonymous signed link. A recognised
// principal uses its own permissions even when the request carries a link.
type access struct {
	OK            bool
	Until         time.Time
	Token         string
	Principal     store.Principal
	Grant         *link.Grant
	SessionDetail bool
}

func (s *Server) access(r *http.Request, scopes string) access {
	if secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && s.Auth != nil {
		if p, ok := s.Auth.Authenticate(r, strings.TrimSpace(secret)); ok {
			return access{OK: slices.ContainsFunc(strings.Split(scopes, "|"), p.Has), Token: p.Name(), Principal: p,
				SessionDetail: p.Has("sessions:read") || p.Has("machines:ssh")}
		}
	}
	if sig := r.URL.Query().Get(link.Param); sig != "" && s.Pages != nil && s.Pages.Signer != nil {
		if grant, ok := s.Pages.Signer.VerifyGrant(http.MethodGet, r.URL.Path, sig); ok {
			return access{OK: true, Until: grant.Until, Grant: &grant}
		}
	}
	return access{}
}

// relatedLink grants no access to another incident or session from the page's share link: the reader
// signs in to the console first.
func (s *Server) relatedLink(path string) string {
	if s.Console() {
		return link.SignInPath(path)
	}
	return ""
}

// recordingLink keeps anonymous playback within its session's original share grant.
func (s *Server) recordingLink(path string, a access) string {
	if a.Grant == nil {
		return path
	}
	if s.Pages == nil || s.Pages.Signer == nil {
		return ""
	}
	signature := s.Pages.Signer.Derive(http.MethodGet, path, *a.Grant)
	if signature == "" {
		return ""
	}
	return path + "?" + link.Param + "=" + signature
}

func (s *Server) render(w http.ResponseWriter, t *template.Template, data any) {
	s.renderStatus(w, http.StatusOK, t, data)
}

func (s *Server) renderStatus(w http.ResponseWriter, status int, t *template.Template, data any) {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		s.log().Error("page template failed", "err", err)
		http.Error(w, "500 internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// alert opens the current group or an exact incident named by the notification link.
func (s *Server) alert(w http.ResponseWriter, r *http.Request) {
	headers(w)
	a := s.access(r, "status:read")
	if !a.OK || s.Bridge == nil {
		notFound(w)
		return
	}
	id, episode := r.PathValue("id"), r.PathValue("episode")
	if episode != "" && !link.ValidEpisode(episode) {
		notFound(w)
		return
	}
	a.Principal.Lang = s.Lang // the page's
	g, ev, tl, err := s.Bridge.IncidentPageFor(r.Context(), id, episode, a.Principal)
	if err != nil {
		// An incident kept only in history is the console's, for whoever signs in.
		if errors.Is(err, bridge.ErrNotFound) && episode != "" && s.Console() {
			if _, err := s.Bridge.ArchivedIncidentID(id, episode); err == nil {
				w.Header().Set("Cache-Control", "private, no-store")
				http.Redirect(w, r, link.SignInPath(link.IncidentPath(id, episode)), http.StatusSeeOther) //nolint:gosec // G710: always the sign-in page on this site, coming back to an incident whose episode was checked
				return
			}
		}
		notFound(w)
		return
	}
	s.render(w, alertTmpl, s.alertPage(r, ev, tl, g, a))
}

// session is the session's page, with its replay.
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	headers(w)
	a := s.access(r, "sessions:read|machines:ssh")
	if !a.OK || s.SSH == nil {
		notFound(w)
		return
	}
	id := r.PathValue("id")
	var tr sshgate.Transcript
	var err error
	if a.Grant != nil {
		tr, err = s.SSH.SessionDetail(r.Context(), id)
	} else {
		tr, err = s.SSH.SessionDetailFor(r.Context(), a.Principal, id)
	}
	if err != nil {
		notFound(w)
		return
	}
	s.render(w, sessionTmpl, s.sessionPage(r, tr, a))
}

// recording streams the session's recording (asciicast v3) for the player on its page.
func (s *Server) recording(w http.ResponseWriter, r *http.Request) {
	headers(w)
	a := s.access(r, "sessions:read|machines:ssh")
	if !a.OK || s.SSH == nil {
		notFound(w)
		return
	}
	id := r.PathValue("id")
	var rc io.ReadCloser
	var err error
	if a.Grant != nil {
		rc, err = s.SSH.Recording(id)
	} else {
		rc, err = s.SSH.RecordingFor(a.Principal, id)
	}
	if err != nil {
		notFound(w)
		return
	}
	defer func() { _ = rc.Close() }()
	w.Header().Set("Content-Type", "application/x-asciicast")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = io.Copy(w, rc)
}

// staticFiles are the files served under /static, by their path there, with their content types.
// Nothing else is.
var staticFiles = map[string]string{
	"asciinema-player.min.js":           "text/javascript; charset=utf-8",
	"asciinema-player.css":              "text/css; charset=utf-8",
	"beacon-player.js":                  "text/javascript; charset=utf-8",
	"beacon-probe-result.js":            "text/javascript; charset=utf-8",
	"beacon.css":                        "text/css; charset=utf-8",
	"favicon.svg":                       "image/svg+xml",
	"pages.css":                         "text/css; charset=utf-8",
	"status.css":                        "text/css; charset=utf-8",
	"status-refresh.js":                 "text/javascript; charset=utf-8",
	"status-analytics.js":               "text/javascript; charset=utf-8",
	"ol/ui.css":                         "text/css; charset=utf-8",
	"ol/fonts/Geist-Variable.woff2":     "font/woff2",
	"ol/fonts/GeistMono-Variable.woff2": "font/woff2",
}

// etags are the static files' entity tags, from their content.
var etags = func() map[string]string {
	out := map[string]string{}
	for name := range staticFiles {
		b, err := static.ReadFile("static/" + name)
		if err != nil {
			panic(err)
		}
		sum := sha256.Sum256(b)
		out[name] = `"` + hex.EncodeToString(sum[:8]) + `"`
	}
	return out
}()

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	headers(w)
	want := strings.TrimPrefix(r.URL.Path, "/static/")
	for name, ct := range staticFiles { // the name served comes from the list, never from the request
		if name != want {
			continue
		}
		w.Header().Set("ETag", etags[name])
		w.Header().Set("Cache-Control", "public, max-age=86400")
		if r.Header.Get("If-None-Match") == etags[name] {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		b, _ := static.ReadFile("static/" + name)
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write(b)
		return
	}
	notFound(w)
}
