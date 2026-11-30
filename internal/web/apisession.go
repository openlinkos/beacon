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
	// The principal carries the session it came with, so that the vault can recheck it in its own transaction.
	return api.ConsoleSession{Principal: v.Principal.InConsoleSession(v.ID), CSRF: v.Session.CSRF, Expires: v.Session.Expires}, true
}

// Language is the language the console shows the request's browser.
func (s *Server) Language(r *http.Request) i18n.Lang { return s.forRequest(r).Lang }

// SetLanguage keeps the browser's choice of language for a year.
func (s *Server) SetLanguage(w http.ResponseWriter, l i18n.Lang) {
	http.SetCookie(w, s.cookie(langCookie, string(l), s.now().Add(365*24*time.Hour)))
}
