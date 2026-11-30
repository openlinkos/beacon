package web

import (
	"net/http"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/i18n"
)

// The console's side of the REST API (api.Console): the API takes the console's session cookie, resolved
// here exactly as the console's pages resolve it (viewer), so that the console needs no API of its own.

var _ api.Console = (*Server)(nil)

// APISession is the request's console session: who its viewer is now, its CSRF secret and its end.
func (s *Server) APISession(r *http.Request) (api.ConsoleSession, bool) {
	v := s.viewer(r)
	if v == nil {
		return api.ConsoleSession{}, false
	}
	p := v.Principal
	if v.person() {
		p = p.InConsoleSession(v.ID) // which session: recent sign-in (api.Auth.Recent) is the session's
	}
	return api.ConsoleSession{Principal: p, CSRF: v.Session.CSRF, Expires: v.Session.Expires}, true
}

// Language is the language the console shows the request's browser.
func (s *Server) Language(r *http.Request) i18n.Lang { return s.forRequest(r).Lang }

// SetLanguage keeps the browser's choice of language for a year.
func (s *Server) SetLanguage(w http.ResponseWriter, l i18n.Lang) {
	http.SetCookie(w, s.cookie(langCookie, string(l), s.now().Add(365*24*time.Hour)))
}
