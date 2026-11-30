// Package web serves what people look at: the public pages at the site's root (the status pages, or a
// page that names the deployment), and under /console the console, Beacon's own workbench, with the
// pages people open from the chat (an alert's page, with its timeline and the sessions on its
// machines, and a session's page, with its replay). They are HTML from embedded templates on the
// design system @openlinkos/ui (vendored under static/ol), without a build step or a framework,
// served by beacon beside the API on the same port, in the configured language, readable on a phone.
// Every page says it runs on Beacon and links to the project (brand.go).
//
// People sign in to the console with their Beacon account, a username and a password (console.go,
// accounts.go), and what the console may do is what their role allows; signing in with a pasted token
// is kept for one release. People manage their agents there (agentpages.go), owners manage people, and
// MCP clients are allowed at /oauth/authorize (oauth.go). An alert's or a session's page also opens
// without signing in, view-only, with a signed link (package link), which the card, the chat echoes and
// the API hand out, or with a bearer credential carrying the scope the matching API route needs;
// anything else is 404, so that a wrong or expired link reveals nothing, not even that the page exists. Text from outside Beacon reaches the pages cleaned by the
// bridge and is escaped by html/template on the way out; the pages carry no inline script or style,
// and their Content-Security-Policy allows nothing from elsewhere.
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
	"net/url"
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
	"github.com/openlinkos/beacon/internal/vault"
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
// from the chat are served. Config is the configuration Beacon holds (nil: the console's configuration
// page is empty), Hooks the agent hooks configured, Reporting when each probe location last wrote
// through the gateway (nil without a gateway), and Version Beacon's own. Branding is what the public
// pages say of the deployment and of Beacon.
type Server struct {
	Bridge   *bridge.Bridge
	SSH      *sshgate.Gate
	Auth     *api.Auth
	Pages    *link.Pages
	Lang     i18n.Lang
	Location *time.Location
	Log      *slog.Logger
	Now      func() time.Time

	Store           *store.Store
	Config          *configdb.Service
	Settings        *config.Manager
	Vault           *vault.Service // its console page calls the REST API; this says whether it is on
	VaultConfigured bool
	Hooks           []config.Agent
	Reporting       func() map[string]time.Time
	// MonitorStatus is every monitor's state, for the overview (nil: none known).
	MonitorStatus func() []MonitorStatus
	// MonitorFigures are a monitor's figures for its public badges (monitor_badges.go); nil: no badges.
	MonitorFigures   func(id string) (MonitorFigures, bool)
	Version          string
	DefaultWorkspace bool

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

// forRequest returns a shallow request-scoped view of Server with live settings and any browser language preference applied.
func (s *Server) forRequest(r *http.Request) *Server {
	rt := s.runtime()
	cp := *s
	cp.Lang = rt.lang
	cp.Location = rt.location
	cp.Hooks = rt.hooks
	cp.Branding = rt.branding
	if r != nil {
		if c, err := r.Cookie(langCookie); err == nil {
			switch c.Value {
			case "zh":
				cp.Lang = i18n.ZH
			case "en":
				cp.Lang = i18n.EN
			}
		}
	}
	return &cp
}

// Register adds the pages' routes to mux: GET / is public (home.go), the console is under /console, and
// the paths the console had before it moved there send people on to their new place.
func (s *Server) Register(mux *http.ServeMux) {
	if s != nil && s.live == nil {
		s.live = new(atomic.Pointer[webRuntime])
	}
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET "+link.AlertPath("{id}"), s.workspaceEntry(s.alert))
	mux.HandleFunc("GET "+link.IncidentPath("{id}", "{episode}"), s.workspaceEntry(s.alert))
	mux.HandleFunc("GET "+link.SessionPath("{id}"), s.workspaceEntry(s.session))
	mux.HandleFunc("GET "+workspacePageRoot+"/sessions/{id}", s.workspacePage(s.session))
	mux.HandleFunc("GET "+link.RecordingPath("{id}"), s.recording)
	mux.HandleFunc("GET /static/{file}", s.static)
	mux.HandleFunc("GET /static/ol/{file}", s.static)
	mux.HandleFunc("GET /static/ol/fonts/{file}", s.static)
	s.registerMoved(mux)
	s.registerStatus(mux)
	if s.Console() {
		s.registerConsole(mux)
		registerWorkspaceFiles(mux, static)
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

// access is how a request may see a page: a console viewer, a bearer principal or an anonymous
// signed link. A recognised principal uses its own permissions even when the request carries a link.
type access struct {
	OK            bool
	Until         time.Time
	Token         string
	Viewer        *viewer
	Principal     store.Principal
	Grant         *link.Grant
	SessionDetail bool
}

func (s *Server) access(r *http.Request, scopes string) access {
	if v := s.viewer(r); v != nil {
		return access{OK: v.hasAny(scopes), Until: v.Session.Expires, Viewer: v, Principal: v.Principal, SessionDetail: v.hasAny("sessions:read|machines:ssh")}
	}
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

// relatedLink grants no access to another incident or session from the page's share link.
func (s *Server) relatedLink(path string, a access, scope string) string {
	if a.Viewer != nil && a.Viewer.hasAny(scope) {
		return path
	}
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
	if response, ok := w.(*workspacePageWriter); ok {
		response.page(status, data)
		return
	}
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
		s.missing(w, r, a.Viewer)
		return
	}
	g, ev, tl, err := s.Bridge.IncidentPageFor(r.Context(), id, episode, a.Principal)
	if err != nil {
		if errors.Is(err, bridge.ErrNotFound) && s.redirectAlertHistory(w, r, a.Viewer, id, episode) {
			return
		}
		s.missing(w, r, a.Viewer)
		return
	}
	s.render(w, alertTmpl, s.alertPage(r, ev, tl, g, a))
}

func (s *Server) redirectAlertHistory(w http.ResponseWriter, r *http.Request, v *viewer, id, episode string) bool {
	target := ""
	if episode != "" {
		outcome, err := s.Bridge.ArchivedIncidentID(id, episode)
		if err != nil {
			return false
		}
		if v != nil {
			target = outcomePath(outcome)
			if problem := r.URL.Query().Get("error"); problem == "incident_changed" || problem == "ack_changed" {
				target += "?error=" + problem
			}
		} else if s.Console() {
			target = link.SignInPath(link.IncidentPath(id, episode))
		}
	} else if v != nil {
		if prior, err := s.Bridge.IncidentOutcomes(id, "", 1); err == nil && len(prior.Outcomes) != 0 {
			target = consolePath("/incident-outcomes") + "?group=" + url.QueryEscape(id)
		}
	}
	if target == "" {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	http.Redirect(w, r, target, http.StatusSeeOther) //nolint:gosec // G710: only local console routes
	return true
}

// session is the session's page, with its replay.
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	headers(w)
	a := s.access(r, "sessions:read|machines:ssh")
	if !a.OK && a.Viewer != nil && s.SSH != nil {
		s.forbidden(w, r, a.Viewer, "sessions:read")
		return
	}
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
		s.missing(w, r, a.Viewer)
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
	"beacon-agent-form.js":              "text/javascript; charset=utf-8",
	"beacon-copy.js":                    "text/javascript; charset=utf-8",
	"beacon.css":                        "text/css; charset=utf-8",
	"status.css":                        "text/css; charset=utf-8",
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
