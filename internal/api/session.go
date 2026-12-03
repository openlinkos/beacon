package api

import (
	"context"
	"crypto/subtle"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// The console calls this API with its signed-in session: the session cookie the console's sign-in set,
// resolved by the console (Console) exactly as its own pages resolve it, so that a person's role, scopes
// and machine access are read afresh on every request. A bearer credential, when a request has one, is
// what counts. The cookie is taken only from Beacon's own pages: a request the browser says came from
// another origin is refused (auth.cross_origin), and one that would change anything must also carry
// the session's CSRF secret in the X-CSRF-Token header (auth.csrf), which only Beacon's pages can read
// (GET /api/v1/me).

// ConsoleSession is a signed-in console session as the API sees it: who it is now, the session's CSRF
// secret and when the session ends.
type ConsoleSession struct {
	Principal store.Principal
	CSRF      string
	Expires   time.Time
}

// Console is the console's side of the API, which web.Server implements: the session a request's cookie
// names, and the language the console shows a browser.
type Console interface {
	// APISession resolves the request's session cookie, as the console's own pages do; false when the
	// request has none that is live.
	APISession(r *http.Request) (ConsoleSession, bool)
	// Language is the language the console shows the request's browser: its choice, else Beacon's.
	Language(r *http.Request) i18n.Lang
	// SetLanguage keeps the browser's choice of language.
	SetLanguage(w http.ResponseWriter, l i18n.Lang)
}

type sessionKey struct{}

// consoleSession is the request's console session, when the API takes one.
func (s *Server) consoleSession(r *http.Request) (ConsoleSession, bool) {
	if s.Console == nil {
		return ConsoleSession{}, false
	}
	return s.Console.APISession(r)
}

// serveSession serves h for a request that came with the console's session: from Beacon's own pages
// only, with the CSRF secret for anything but a read, and with the scope ("a|b"; "" for any).
func (s *Server) serveSession(w http.ResponseWriter, r *http.Request, cs ConsoleSession, scope string, h func(http.ResponseWriter, *http.Request, store.Principal)) {
	switch {
	case !sameOrigin(r):
		writeError(w, http.StatusForbidden, "auth.cross_origin", "the console's session is accepted only from Beacon's own pages; other clients send a bearer token")
	case !safeMethod(r.Method) && !equalSecret(r.Header.Get("X-CSRF-Token"), cs.CSRF):
		writeError(w, http.StatusForbidden, "auth.csrf", "the X-CSRF-Token header is missing or does not match the session; reload the console and try again")
	case scope != "" && !slices.ContainsFunc(strings.Split(scope, "|"), cs.Principal.Has):
		writeError(w, http.StatusForbidden, "auth.scope", ScopeProblem(cs.Principal, scope))
	default:
		// with the browser's vault unlock, which the vault checks before a secret leaves it (vault_lock.go)
		h(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, cs)), cs.Principal.WithVaultKey(vaultKeyOf(r)))
	}
}

// sessionOf is the console session the request came with, if it came with one rather than a bearer
// credential.
func sessionOf(r *http.Request) (ConsoleSession, bool) {
	cs, ok := r.Context().Value(sessionKey{}).(ConsoleSession)
	return cs, ok
}

// viaOf is how the audit log names the way the request came: the console, a browser extension
// (devices.go), or the API.
func viaOf(r *http.Request) string {
	if _, ok := sessionOf(r); ok {
		return "console"
	}
	if fromDevice(r) {
		return "extension"
	}
	return "api"
}

// safeMethod reports whether a request with method only reads.
func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// sameOrigin reports whether the browser says the request came from Beacon's own pages: its
// Sec-Fetch-Site, when it gives one, says same-origin, and its Origin, when it gives one, is this host.
// A client that gives neither is judged by the cookie's SameSite and, for writes, the CSRF secret.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func equalSecret(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
