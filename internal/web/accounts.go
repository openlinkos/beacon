package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// People's accounts on the console: setting Beacon up with its first owner, joining with an invitation,
// choosing a new password with a reset link (each a one-time link, the forms beside the brand panel like
// the sign-in), one's own account and password, and, for owners, the people: invitations, roles,
// disabling, reset links. Every change goes through the bridge, audited and echoed to the chat; links
// and passwords never are.

func (s *Server) registerAccounts(at func(method, path string, h http.HandlerFunc)) {
	at("GET", "/setup", s.accountFormPage(store.LinkSetup))
	at("POST", "/setup", s.accountFormPost(store.LinkSetup))
	at("GET", "/join", s.accountFormPage(store.LinkInvite))
	at("POST", "/join", s.accountFormPost(store.LinkInvite))
	at("GET", "/reset", s.accountFormPage(store.LinkReset))
	at("POST", "/reset", s.accountFormPost(store.LinkReset))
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

// roleHelp says what a role may do.
func (s *Server) roleHelp(role string) string {
	switch role {
	case "viewer":
		return s.t("Sees everything: alerts, machines, sessions and their replays, the configuration, the audit log.")
	case "oncall":
		return s.t("Acts on alerts and reaches machines through the SSH channel.")
	case "operator":
		return s.t("Adds and removes machines, pauses SSH access and schedules maintenance.")
	case "owner":
		return s.t("And changes the configuration, invites people, sets roles and manages every agent.")
	}
	return ""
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

func (s *Server) roleOptions(selected string) []option {
	var out []option
	for _, r := range store.Roles {
		out = append(out, option{Value: r, Label: s.roleName(r), Help: s.roleHelp(r), Selected: r == selected})
	}
	return out
}

// accountProblem says what went wrong with an account form, in the console's words. kind is the link's,
// so an expired setup link can say to run beacon setup: there is no owner yet to ask.
func (s *Server) accountProblem(kind string, err error) string {
	switch {
	case errors.Is(err, store.ErrBadUsername):
		return s.t("The username: use 2 to 32 lower-case letters, digits, dots, dashes and underscores, starting with a letter or a digit.")
	case errors.Is(err, store.ErrReservedUsername):
		return s.t("That username is reserved; choose another.")
	case errors.Is(err, store.ErrBadDisplayName):
		return s.t("The display name is at most 64 characters.")
	case errors.Is(err, store.ErrPasswordShort):
		return s.t("The password is shorter than 10 characters.")
	case errors.Is(err, store.ErrPasswordLong):
		return s.t("The password is too long.")
	case errors.Is(err, store.ErrPasswordUsername):
		return s.t("The password may not be the username.")
	case errors.Is(err, store.ErrPasswordCommon):
		return s.t("That password is one of the commonest; choose another.")
	case errors.Is(err, store.ErrExists):
		return s.t("Someone has this username; choose another.")
	case errors.Is(err, store.ErrLinkWithdrawn):
		return s.t("This link no longer works: whoever made it may no longer make such a link. Ask an owner for a new one.")
	case errors.Is(err, store.ErrLinkExpired):
		if kind == store.LinkSetup {
			return s.t("This link has expired. Run beacon setup to make a new one.")
		}
		return s.t("This link has expired; ask an owner for a new one.")
	case errors.Is(err, store.ErrBadLink):
		return s.t("This link does not work: it was used already, or it is wrong. Ask an owner for a new one.")
	case errors.Is(err, store.ErrHasAccounts):
		return s.t("Beacon is set up already: sign in, or ask an owner for an invitation.")
	case errors.Is(err, store.ErrBadCredentials):
		return s.t("The current password is wrong.")
	case errors.Is(err, store.ErrLastOwner):
		return s.t("Beacon would be left without an owner; make someone else owner first.")
	case errors.Is(err, bridge.ErrUnrecorded):
		return s.t("The audit log cannot be written now, so nothing was changed; try again once it can.")
	}
	return s.t("That did not work; the log says why.")
}

// ---- setting up, joining, resetting

type accountFormLabels struct {
	Username, UsernameHint, DisplayName, DisplayHint, Password, PasswordHint, Again, Submit, SignIn, RevokeTokens string
}

type accountFormPage struct {
	shell                           `json:"-"`
	L                               accountFormLabels
	Kind, Action, Code, Form, Error string
	Heading, Intro, Note            string
	Username, DisplayName           string
	Broken                          bool // the link does not work: nothing to fill in
	AskUsername                     bool
	SignInHref                      string
	// Tokens, for a reset, are the tokens of the person's agents, which a new password leaves working
	// unless the person ticks RevokeTokens; TokensNote names them.
	Tokens     []string
	TokensNote string
}

var accountFormTmpl = parse("accountform.html")

func (s *Server) accountFormLabels(kind string) accountFormLabels {
	l := accountFormLabels{Username: s.t("Username"), UsernameHint: s.t("2 to 32 lower-case letters, digits, dots, dashes and underscores. It names you in the audit log and cannot change later."),
		DisplayName: s.t("Display name"), DisplayHint: s.t("How the console shows you; your username when empty."),
		Password: s.t("Password"), PasswordHint: s.t("At least 10 characters; not your username, not one of the commonest passwords."),
		Again: s.t("Password again"), SignIn: s.t("Sign in"), RevokeTokens: s.t("Also revoke these tokens now")}
	switch kind {
	case store.LinkSetup:
		l.Submit = s.t("Set Beacon up")
	case store.LinkInvite:
		l.Submit = s.t("Join")
	default:
		l.Password, l.Submit = s.t("New password"), s.t("Change the password")
	}
	return l
}

func linkPath(kind string) string {
	switch kind {
	case store.LinkSetup:
		return consolePath("/setup")
	case store.LinkInvite:
		return consolePath("/join")
	}
	return consolePath("/reset")
}

// accountForm shows the form a one-time link opens, with a fresh secret of the sign-in forms'.
func (s *Server) accountForm(w http.ResponseWriter, r *http.Request, status int, kind, code, username, displayName, problem string) {
	p := accountFormPage{shell: s.bare(r, s.t("Sign in")), L: s.accountFormLabels(kind), Kind: kind, Action: linkPath(kind), Code: code,
		Form: s.formSecret(w), Error: problem, Username: username, DisplayName: displayName, AskUsername: kind != store.LinkReset,
		SignInHref: consolePath("/sign-in")}
	l, err := s.Store.Link(kind, code)
	if kind == store.LinkSetup && s.Store.HasAccounts() {
		err = store.ErrHasAccounts
	}
	if err != nil {
		p.Broken, p.Error = true, s.accountProblem(kind, err)
	}
	switch kind {
	case store.LinkSetup:
		p.Heading, p.Title = s.t("Set Beacon up"), s.t("Set Beacon up")+" – Beacon"
		p.Intro = s.t("Make the first account. It is an owner: it invites people, sets their roles and manages every agent.")
	case store.LinkInvite:
		p.Heading, p.Title = s.t("Join Beacon"), s.t("Join Beacon")+" – Beacon"
		if !p.Broken {
			p.Intro = s.t("%s invites you as %s: %s", l.CreatedBy, s.roleName(l.Role), s.roleHelp(l.Role))
			p.Note = l.Note
		}
	default:
		p.Heading, p.Title = s.t("Choose a new password"), s.t("Choose a new password")+" – Beacon"
		if !p.Broken {
			p.Intro = s.t("For %s. Every console sign-in of this account ends, and so does every OAuth sign-in of its agents. The account's own SSH keys are removed, and what was open with them closes: add a key again afterwards.", l.User)
			for _, t := range s.Bridge.PersonTokens(l.User) {
				p.Tokens = append(p.Tokens, t.Name)
			}
			if len(p.Tokens) > 0 {
				p.TokensNote = s.t("These tokens of its agents keep working unless you revoke them: %s.", strings.Join(p.Tokens, ", "))
			}
		}
	}
	s.renderStatus(w, status, accountFormTmpl, p)
}

func (s *Server) accountFormPage(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		headers(w)
		s.accountForm(w, r, http.StatusOK, kind, r.URL.Query().Get("code"), "", "", "")
	}
}

func (s *Server) accountFormPost(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		headers(w)
		r.Body = http.MaxBytesReader(w, r.Body, maxForm)
		if err := r.ParseForm(); err != nil {
			s.accountForm(w, r, http.StatusBadRequest, kind, "", "", "", s.t("The form has expired"))
			return
		}
		f := r.PostForm
		code, username, display := f.Get("code"), strings.ToLower(strings.TrimSpace(f.Get("username"))), f.Get("display_name")
		if !formOK(r) {
			s.accountForm(w, r, http.StatusForbidden, kind, code, username, display, s.t("The form has expired; try again."))
			return
		}
		if s.Auth != nil {
			if d, blocked := s.Auth.BlockedFor(r); blocked {
				s.accountForm(w, r, http.StatusTooManyRequests, kind, code, username, display, s.lockedOutFromHere(d))
				return
			}
		}
		if f.Get("password") != f.Get("again") {
			s.accountForm(w, r, http.StatusBadRequest, kind, code, username, display, s.t("The passwords differ."))
			return
		}
		var (
			a   store.Account
			err error
		)
		if kind == store.LinkReset {
			a, err = s.Bridge.Reset(r.Context(), code, f.Get("password"), f.Get("revoke_tokens") == "1")
		} else {
			a, err = s.Bridge.Join(r.Context(), code, username, display, f.Get("password"))
		}
		if err != nil {
			if errors.Is(err, store.ErrBadLink) && s.Auth != nil {
				s.Auth.Fail(r) // guessing codes counts like guessing tokens
			}
			s.accountForm(w, r, http.StatusBadRequest, kind, code, username, display, s.accountProblem(kind, err))
			return
		}
		// With two-factor sign-in on the account, or required of everyone, the person signs in with the
		// new password and the second step: a reset link alone never passes the second factor.
		if s.Auth == nil || a.TwoFactorEnabled() || s.Auth.SignInPolicyNow().RequireTwoFactor {
			http.Redirect(w, r, consolePath("/sign-in"), http.StatusSeeOther)
			return
		}
		s.startSession(w, r, api.Step{Status: api.StepSignedIn, Account: a, Method: store.MethodPassword, Kind: store.SignInConsole}, consolePath(""))
	}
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
