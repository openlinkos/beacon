package web

import (
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// People's accounts on the console: setting Beacon up with its first owner, joining with an invitation,
// choosing a new password with a reset link (each a one-time link, the forms beside the brand panel like
// the sign-in), one's own account and password, and, for owners, the people: invitations, roles,
// disabling, reset links. Every change goes through the bridge, audited and echoed to the chat; links
// and passwords never are.

// registerAccounts sends the one-time links of earlier releases (/console/setup, /join, /reset) on to the
// console's pages for them.
func (s *Server) registerAccounts(mux *http.ServeMux) {
	for _, page := range []string{"/setup", "/join", "/reset"} {
		mux.HandleFunc("GET "+consolePath(page), func(w http.ResponseWriter, r *http.Request) {
			headers(w)
			to := "/workspace" + page
			if r.URL.RawQuery != "" {
				to += "?" + r.URL.RawQuery
			}
			w.Header().Set("Cache-Control", "no-store")
			redirectLocal(w, to, http.StatusFound)
		})
	}
}

// roleName is how the console names a role.
func (s *Server) roleName(role string) string {
	switch role {
	case "viewer":
		return s.t("Read only")
	case "oncall":
		return s.t("On call")
	case "operator":
		return s.t("Operator")
	case "owner":
		return s.t("Owner")
	}
	return role
}

// presetName is how the console names an agent's preset: a set of permissions, never a role's name, so
// that an agent's "on-call access" is not read as a person on call.
func (s *Server) presetName(preset string) string {
	switch preset {
	case "readonly":
		return s.t("Read-only access")
	case "oncall":
		return s.t("On-call access")
	case "operator":
		return s.t("Operator access")
	case store.PresetCustom:
		return s.t("Custom access")
	}
	return preset
}

type option struct {
	Value, Label, Help string
	Selected           bool
}

// ---- a value shown once

// oncePage shows a value once: a machine's setup, for one.
type oncePage struct {
	shell                `json:"-"`
	Value, Warning, Text string
	Snippets             []bridge.Snippet
	SnippetsTitle        string
	Back, BackHref       string
	Mono                 bool
}

var onceTmpl = parse("once.html")
