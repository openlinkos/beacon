package web

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
	"github.com/openlinkos/beacon/internal/wsconn"
)

// The console's session as the server's own pages read it. People sign in on the console (the REST API,
// POST /api/v1/sign-in), which runs in the browser at /workspace; what the server still renders for a
// signed-in person is the OAuth consent page. Every address under /console but the shared pages (an
// alert's or a session's, opened with a signed link) is the console's page of the same name.
//
// The cookie holds only the session's id, HttpOnly, Secure and SameSite=Strict; every form carries the
// session's CSRF secret.

const (
	// sessionCookie holds the session's id. __Host- keeps it to this host, Secure and on /.
	sessionCookie = api.ConsoleCookie
	// csrfField is the form field that carries the CSRF secret.
	csrfField = "csrf"
	// maxForm bounds a form's body.
	maxForm = 64 << 10
)

// viewer is the person signed in to the console: the session, and the account it is bound to, resolved
// to the principal it is now.
type viewer struct {
	ID        string
	Session   store.ConsoleSession
	Principal store.Principal
	Account   store.Account
}

// name is how the audit log names the viewer.
func (v *viewer) name() string { return v.Principal.Name() }

// actor is who the viewer is to the bridge, with whether they signed in recently (api.Auth.Recent).
func (s *Server) actor(v *viewer) bridge.Actor {
	who := bridge.ActorOf(v.Principal, "console")
	who.Recent = s.Auth.Recent(v.Principal.InConsoleSession(v.ID), 0)
	return who
}

// viewer returns the person signed in, or nil. A session whose account was disabled, or that is bound to a
// token (as signing in with a token made them in earlier releases), is ended on the way.
func (s *Server) viewer(r *http.Request) *viewer {
	if !s.Console() {
		return nil
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	cs, err := s.Store.ConsoleSessionByID(c.Value)
	if err != nil {
		return nil
	}
	if cs.User != "" {
		a, ok := s.Store.Account(cs.User)
		p, live := s.Store.AccountPrincipal(cs.User)
		if ok && live && p.Has("status:read") {
			s.Store.TouchConsoleSession(cs)
			return &viewer{ID: c.Value, Session: cs, Principal: p, Account: a}
		}
	}
	_ = s.Store.DeleteConsoleSession(c.Value)
	return nil
}

func (s *Server) registerConsole(mux *http.ServeMux) {
	mux.HandleFunc("GET /console", toWorkspace)
	mux.HandleFunc("GET /console/{path...}", toWorkspace)
	if s.OAuth != nil {
		mux.HandleFunc("GET /oauth/authorize", s.reader((*Server).authorize))
		mux.HandleFunc("POST /oauth/authorize", s.reader((*Server).consent))
	}
}

// toWorkspace sends an address under /console, as links in the chat have it, to the console's page of the
// same name, with its query.
func toWorkspace(w http.ResponseWriter, r *http.Request) {
	headers(w)
	w.Header().Set("Cache-Control", "no-store")
	to := "/workspace/" + strings.TrimPrefix(r.URL.EscapedPath(), link.Root+"/")
	if r.URL.Path == link.Root {
		to = "/workspace/"
	}
	if r.URL.RawQuery != "" {
		to += "?" + r.URL.RawQuery
	}
	redirectLocal(w, to, http.StatusFound)
}

// toSignIn sends the person to sign in, and back to where they were.
func toSignIn(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, link.SignInPath(r.URL.RequestURI()), http.StatusSeeOther) //nolint:gosec // G710: always the sign-in page on this site, coming back to this request
}

// sameOrigin reports whether the browser says the request came from Beacon's own pages, as the API judges
// it: its Sec-Fetch-Site, when it gives one, says same-origin, and its Origin, when it gives one, is this
// host. A browser that says neither is judged by the CSRF secret and the cookie's SameSite alone. A form
// sent from a page whose Referrer-Policy is no-referrer, as Beacon's own pages are, carries Origin null
// (Fetch: "serializing a request origin"), which names no site: it is judged as a browser that sends no
// Origin is, so the consent form is not refused in the browsers that send it so.
func sameOrigin(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	if site != "" && site != "same-origin" {
		return false
	}
	return strings.TrimSpace(r.Header.Get("Origin")) == "null" || wsconn.SameOrigin(r)
}

func equal(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// local keeps a next parameter that is a path on this site, and turns anything else into the console.
// Spaces, control characters and backslashes are refused outright: browsers drop or turn some of them
// into slashes, which could make "/\t/example.com" another site.
func local(next string) string {
	odd := func(r rune) bool { return r <= ' ' || r == 0x7f || r == '\\' }
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsFunc(next, odd) {
		return "/workspace/"
	}
	if u, err := url.Parse(next); err != nil || u.Host != "" || u.Scheme != "" {
		return "/workspace/"
	}
	return next
}

func redirectLocal(w http.ResponseWriter, next string, status int) {
	w.Header().Set("Location", local(next))
	w.WriteHeader(status)
}

// cookie is one of the console's cookies, until expires (zero: deleted).
func (s *Server) cookie(name, value string, expires time.Time) *http.Cookie {
	c := &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
	if expires.IsZero() {
		c.MaxAge = -1
	} else {
		c.Expires = expires.UTC()
		c.MaxAge = max(1, int(expires.Sub(s.now()).Seconds()))
	}
	return c
}
