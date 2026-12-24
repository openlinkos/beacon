package web

import (
	"html/template"
	"net/http"

	"github.com/openlinkos/beacon/internal/version"
	"github.com/openlinkos/beacon/internal/web/link"
)

// The shell of the pages a link opens: a bar with the brand and what kind of page this is, a heading with
// its state and the way to sign in, and the project's footer; and, for consent and messages, one card.

type badge struct{ Text, Tone string }

// shellLabels are the shell's own texts.
type shellLabels struct {
	Skip, Breadcrumb string
}

type shell struct {
	Lang, Title, Heading string
	Badges               []badge
	Crumbs               []string
	Version              string
	Access               string // how a page opened without signing in was opened
	S                    shellLabels
	Mark, Icons          template.HTML
	Bare                 bool // consent and messages: one card
	Home                 string
	SignInHref           string  // the sign-in page, returning to the unsigned path for this object
	Project              project // Beacon's version and the project's links, at the foot of every page
}

func (s *Server) shellLabels() shellLabels {
	return shellLabels{Skip: s.t("Skip to content"), Breadcrumb: s.t("Breadcrumb")}
}

func (s *Server) version() string {
	if s.Version != "" {
		return s.Version
	}
	return version.Version
}

func (s *Server) baseShell(title string) shell {
	return shell{Lang: s.Lang.HTML(), Title: title + " – Beacon", Heading: title, S: s.shellLabels(), Mark: mark("beacon"), Icons: sprite, Version: s.version(),
		Home: "/workspace/", Project: s.project()}
}

// viewOnly is the shell of an alert's or a session's page opened without signing in, with a signed link
// or a token: the page alone, and a way to sign in for the rest.
func (s *Server) viewOnly(r *http.Request, kind, title string, a access) shell {
	sh := s.baseShell(title)
	sh.Crumbs = []string{kind}
	if a.Token != "" {
		sh.Access = s.t("Opened with API access")
	} else {
		sh.Access = s.t("This link is valid until %s", s.clock(a.Until))
	}
	if s.Console() {
		sh.SignInHref = link.SignInPath(local(r.URL.EscapedPath()))
	}
	return sh
}

// bare is the shell of the consent page and of a message.
func (s *Server) bare(title string) shell {
	sh := s.baseShell(title)
	sh.Bare = true
	return sh
}

// ---- pages that only say something

type messagePage struct {
	shell                `json:"-"`
	Text, Back, BackHref string
}

var messageTmpl = parse("message.html")

// message is a page that says what went wrong, on a card as the consent page is.
func (s *Server) message(w http.ResponseWriter, status int, title, text string) {
	p := messagePage{shell: s.bare(title), Text: text, Back: s.t("Back to the console"), BackHref: "/workspace/"}
	s.renderStatus(w, status, messageTmpl, p)
}
