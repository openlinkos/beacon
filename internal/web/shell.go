package web

import (
	"html/template"
	"net/http"
	"strings"

	"github.com/openlinkos/beacon/internal/version"
	"github.com/openlinkos/beacon/internal/web/link"
)

// The shell every page shares: the design system's workbench (.ol-app-workbench), with the sections in
// a task-based sidebar, a breadcrumb bar, a page heading with actions, and a project footer. The
// same HTML serves a sidebar on wider screens and a navigation sheet on narrow ones.

type crumb struct{ Label, Href string }

type navItem struct {
	Key, Label, Href, Icon, Count string
	Current                       bool
	Scope                         string
}

type navGroup struct {
	Label string
	Items []navItem
}

type badge struct{ Text, Tone string }

// sideStatus is the line at the foot of the sidebar: how the SSH channel stands.
type sideStatus struct{ Text, Tone, Href string }

// shellLabels are the shell's own texts.
type shellLabels struct {
	Skip, Menu, Sections, Breadcrumb, SignOut, Close, Filters, Clear, Pages, Previous, Next string
	Account, Scopes, YourAccount                                                            string
}

type shell struct {
	Lang, Title, Heading, Count string
	Badges                      []badge
	Crumbs                      []crumb
	Nav                         []navGroup
	SignedIn                    bool
	Who, WhoMeta, WhoScopes     string
	CSRF, Version               string
	Access                      string // how a page opened without signing in was opened
	Side                        sideStatus
	Toast, ToastTone            string
	Problem                     string // what went wrong with the form just sent
	S                           shellLabels
	Icons                       template.HTML
	Bare                        bool // the sign-in page: the form beside the brand panel
	Statement, Host             string
	Home, SignOut, AccountHref  string
	SignInHref                  string  // the sign-in page, returning to the unsigned path for this object
	Project                     project // Beacon's version and the project's links, at the foot of every page
}

func (s *Server) shellLabels() shellLabels {
	return shellLabels{
		Skip: s.t("Skip to content"), Menu: s.t("Menu"), Sections: s.t("Sections"), Breadcrumb: s.t("Breadcrumb"),
		SignOut: s.t("Sign out"), Close: s.t("Close"), Filters: s.t("Filters"),
		Clear: s.t("Clear"), Pages: s.t("Pages"), Previous: s.t("Previous page"), Next: s.t("Next page"), Account: s.t("Your account"),
		Scopes: s.t("Scopes"), YourAccount: s.t("Your account"),
	}
}

func (s *Server) version() string {
	if s.Version != "" {
		return s.Version
	}
	return version.Version
}

func (s *Server) baseShell(title string) shell {
	return shell{Lang: s.Lang.HTML(), Title: title + " – Beacon", Heading: title, S: s.shellLabels(), Icons: sprite, Version: s.version(),
		Home: consolePath(""), SignOut: consolePath("/sign-out"), AccountHref: consolePath("/account"), Project: s.project()}
}

// viewOnly is the shell of an alert's or a session's page opened without signing in, with a signed link
// or a token: the page alone, and a way to sign in for the rest.
func (s *Server) viewOnly(r *http.Request, kind, title string, a access) shell {
	sh := s.baseShell(title)
	sh.Crumbs = []crumb{{Label: kind}}
	if a.Token != "" {
		sh.Access = s.t("Opened with API access")
	} else {
		sh.Access = s.t("This link is valid until %s", s.clock(a.Until))
	}
	if s.Console() {
		sh.SignInHref = link.SignInPath(local(r.URL.EscapedPath()))
		sh.Nav = []navGroup{{Items: []navItem{{Key: "sign-in", Label: s.t("Sign in"), Href: sh.SignInHref, Icon: "log-in"}}}}
	}
	return sh
}

// bare is the shell of the sign-in page.
func (s *Server) bare(r *http.Request, title string) shell {
	sh := s.baseShell(title)
	sh.Bare = true
	sh.Statement = s.t("Sign in to see your services, alerts and servers, and everything your agents did on them.")
	if u := s.Pages.BaseURL(); u != "" {
		sh.Host = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	} else {
		sh.Host = r.Host
	}
	return sh
}

// ---- pages that only say something

type messagePage struct {
	shell                `json:"-"`
	Text, Back, BackHref string
}

var messageTmpl = parse("message.html")

// message is a page that says what went wrong, beside the brand panel as the consent page is.
func (s *Server) message(w http.ResponseWriter, r *http.Request, status int, title, text string) {
	p := messagePage{shell: s.bare(r, title), Text: text, Back: s.t("Back to the console"), BackHref: "/workspace/"}
	s.renderStatus(w, status, messageTmpl, p)
}
