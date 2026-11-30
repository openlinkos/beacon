package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// The console's sign-in. People sign in with their Beacon account, a username and a password (no
// external sign-in of any kind), and a code from their authenticator app when they have two-factor
// sign-in (api.Auth's PasswordStep and CodeStep), and get a session bound to that account, kept in the
// store for the settings' session lifetime (12 hours by default); what the console may do is what the account's role allows, read afresh on every request, and
// disabling the account ends its sessions. For one release a person may still sign in with a Beacon
// token instead (the owner before setup, scripts): the session is bound to that token, ends when it
// expires, is revoked or replaced, and may do what the token may.
//
// The cookie holds only the session's id, HttpOnly, Secure and SameSite=Strict; every form carries the
// session's CSRF secret, and the forms that sign in carry a secret of their own. Failed sign-ins count
// against the same limits as the API's, per address and, for passwords, per username.

const (
	// sessionCookie holds the session's id. __Host- keeps it to this host, Secure and on /.
	sessionCookie = api.ConsoleCookie
	// signInCookie holds the sign-in forms' own secret, so that no other site can sign a person in with
	// an account or a token of its choosing.
	signInCookie = "__Host-beacon-sign-in"
	// csrfField is the form field that carries the CSRF secret.
	csrfField = "csrf"
	// maxForm bounds a form's body.
	maxForm = 64 << 10
)

// viewer is who is signed in to the console: the session, and the account (Account) or the token
// (Token) it is bound to, resolved to the principal it is now.
type viewer struct {
	ID        string
	Session   store.ConsoleSession
	Principal store.Principal
	Account   *store.Account
	Token     *store.Token
}

// has reports whether the viewer may use scope now.
func (v *viewer) has(scope string) bool { return v != nil && v.Principal.Has(scope) }

// hasAny reports whether the viewer may use one of the scopes ("a|b").
func (v *viewer) hasAny(scopes string) bool {
	return v != nil && slices.ContainsFunc(strings.Split(scopes, "|"), v.Principal.Has)
}

// person reports whether the viewer signed in with an account.
func (v *viewer) person() bool { return v != nil && v.Account != nil }

// owner reports whether the viewer manages people and everyone's agents.
func (v *viewer) owner() bool { return v.has("accounts:write") && v.Principal.Agent == "" }

// name is how the audit log names the viewer.
func (v *viewer) name() string { return v.Principal.Name() }

// actor is who the viewer is to the bridge.
func (v *viewer) actor() bridge.Actor { return bridge.ActorOf(v.Principal, "console") }

// gate is who the viewer is to the SSH channel.
func (v *viewer) gate() sshgate.Actor {
	return sshgate.Actor{Name: v.name(), Via: "console", Key: v.Principal.Key(), Cred: v.Principal.Cred()}
}

// viewer returns who is signed in, or nil. A session whose account was disabled, or whose token was
// revoked, replaced or has expired, is ended on the way.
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
			return &viewer{ID: c.Value, Session: cs, Principal: p, Account: &a}
		}
	} else {
		for _, t := range s.Store.Tokens() { // the session ends by the token's expiry at the latest (store.CreateConsoleSession)
			if t.Name == cs.Token && t.Created.Equal(cs.TokenCreated) {
				if p, ok := s.Store.TokenPrincipal(t); ok && p.Has("status:read") {
					return &viewer{ID: c.Value, Session: cs, Principal: p, Token: &t}
				}
			}
		}
	}
	_ = s.Store.DeleteConsoleSession(c.Value)
	return nil
}

func (s *Server) registerConsole(mux *http.ServeMux) {
	// Every route of the console is under /console; the alert's and the session's pages, which signed
	// links open too, are registered in Register. The cookies stay on / (__Host- asks for it).
	at := func(method, path string, h http.HandlerFunc) {
		entry := h
		if method == "GET" && (workspacePageRoute(path) || path == "/alerts") {
			entry = s.workspaceEntry(h)
		}
		mux.HandleFunc(method+" "+consolePath(path), entry)
		if workspacePageRoute(path) {
			mux.HandleFunc(method+" "+workspacePageRoot+path, s.workspacePage(h))
			if method == "GET" && workspaceBuilt(static) {
				registerWorkspacePageEntry(mux, path)
			}
		}
	}
	at("GET", "/sign-in", s.signInPage)
	at("POST", "/sign-in", s.signIn)
	at("POST", "/sign-out", s.action("", s.signOut))
	s.registerWorkspaceAPI(at)
	s.registerAccounts(at)
	s.registerMovedPages(mux)
	s.registerCredentials(at)
	alertShares := s.shareLinksForm("alerts", "alert")
	sessionShares := s.shareLinksForm("sessions", "session")
	at("GET", "/alerts/{id}/share-links", s.console(bridge.ShareScope, alertShares))
	at("POST", "/alerts/{id}/share-links", s.action(bridge.ShareScope, alertShares))
	at("GET", "/sessions/{id}/share-links", s.console(bridge.ShareScope, sessionShares))
	at("POST", "/sessions/{id}/share-links", s.action(bridge.ShareScope, sessionShares))

	if s.DefaultWorkspace && workspaceBuilt(static) {
		at("GET", "", func(w http.ResponseWriter, r *http.Request) {
			headers(w)
			to := "/workspace/"
			if r.URL.RawQuery != "" {
				to += "?" + r.URL.RawQuery
			}
			redirectLocal(w, to, http.StatusFound)
		})
	} else {
		at("GET", "", s.console("", s.overview))
	}
	at("GET", "/{$}", s.toOverview)
	at("GET", "/alerts", s.console("", s.alerts))
	at("GET", "/incident-outcomes", s.console("status:read", s.incidentOutcomes))
	at("GET", "/incident-outcomes/{id}", s.console("status:read", s.incidentOutcome))
	at("GET", "/incident-episodes", s.console("status:read", s.incidentEpisodes))
	at("POST", "/alerts/{id}/ack", s.action("alerts:write", s.ack))
	at("POST", "/alerts/{id}/silence", s.action("alerts:write", s.silence))
	at("POST", "/alerts/{id}/notes", s.action("alerts:write", s.note))
	at("POST", "/alerts/{id}/probe-now", s.action("alerts:write", s.probeNow))
	at("GET", "/machines", s.console("status:read|machines:ssh", s.machines))
	at("POST", "/machines", s.action("machines:write", s.addMachine))
	at("GET", "/machines/{name}", s.console("status:read|machines:ssh", s.machine))
	at("GET", "/machines/{name}/history", s.console("status:read|machines:ssh", s.machineHistory))
	at("POST", "/machines/{name}/check", s.action("machines:ssh", s.checkMachineSSH))
	at("POST", "/machines/{name}/restore", s.action("machines:write", s.restoreMachine))
	at("POST", "/machines/{name}/edit", s.action("machines:write", s.editMachine))
	at("POST", "/machines/{name}/replace", s.action("machines:write", s.replaceMachine))
	at("POST", "/machines/{name}/connector", s.action("machines:write", s.connectorMachine))
	at("POST", "/machines/{name}/remove", s.action("machines:write", s.removeMachine))
	at("POST", "/machines/pause", s.action("machines:write", s.pause(true)))
	at("POST", "/machines/resume", s.action("machines:write", s.pause(false)))
	at("GET", "/sessions", s.console("status:read|machines:ssh", s.sessionsList))
	at("GET", "/monitors", s.console("status:read", s.monitors))
	at("GET", "/monitors/add/{$}", s.console("config:write", s.monitorForm))
	at("POST", "/monitors", s.action("config:write", s.addMonitor))
	at("GET", "/monitors/{service}", s.console("status:read", s.monitor))
	at("GET", "/monitors/{service}/edit", s.console("config:write", s.editMonitorForm))
	at("POST", "/monitors/{service}/edit", s.action("config:write", s.addMonitor))
	at("POST", "/monitors/{service}/remove", s.action("config:write", s.removeMonitor))
	at("GET", "/monitors/{service}/response-machine/{set}/{group}", s.console("config:write", s.responseMachine))
	at("POST", "/monitors/{service}/response-machine/{set}/{group}", s.action("config:write", s.responseMachine))
	at("GET", "/status-pages", s.console("status:read", s.pageList))
	at("GET", statusPageCreatePath+"{$}", s.console("config:write", s.createStatusPage))
	at("POST", statusPageCreatePath+"{$}", s.action("config:write", s.createStatusPage))
	at("GET", "/status-pages/{name}", s.console("status:read", s.pageDetail))
	for _, mode := range []string{"add", "edit", "remove"} {
		path := "/status-pages/{name}/components/" + mode
		if mode != "add" {
			path = "/status-pages/{name}/components/{component}/" + mode
		}
		form := s.statusComponentForm(mode)
		at("GET", path, s.console("config:write", form))
		at("POST", path, s.action("config:write", form))
	}
	at("GET", "/silences", s.console("status:read", s.silencesPage))
	at("POST", "/silences/{id}/expire", s.action("alerts:write", s.expireSilence))
	at("GET", "/maintenance/new", s.console("maintenance:write", s.maintenanceForm))
	at("POST", "/maintenance", s.action("maintenance:write", s.planMaintenance))
	at("POST", "/maintenance/{id}/end", s.action("maintenance:write", s.endMaintenance))
	at("GET", "/config", s.console("status:read|config:write", s.configPage))
	at("GET", "/config/history/{version}", s.console("status:read|config:write", s.versionPage))
	at("POST", "/config/history/{version}/revert", s.action("config:write", s.revert))
	at("GET", "/hooks", s.console("", s.hooks))
	at("GET", "/changes", s.console("", s.changes))
	if s.OAuth != nil {
		mux.HandleFunc("GET /oauth/authorize", s.authorize)
		mux.HandleFunc("POST /oauth/authorize", s.consent)
	}
}

// registerMovedPages sends the old pages of people, agents, tokens, one's account and the audit log on to
// the console's (/workspace), keeping an agent's name. An incident's related audit entries
// (/console/audit?outcome=ID) stay where the incident history links them.
func (s *Server) registerMovedPages(mux *http.ServeMux) {
	moved := func(to func(*http.Request) string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			headers(w)
			next := to(r)
			if r.URL.RawQuery != "" {
				next += "?" + r.URL.RawQuery
			}
			redirectLocal(w, next, http.StatusMovedPermanently)
		}
	}
	fixed := func(to string) http.HandlerFunc { return moved(func(*http.Request) string { return to }) }
	mux.HandleFunc("GET "+consolePath("/people"), fixed("/workspace/members"))
	mux.HandleFunc("GET "+consolePath("/tokens"), fixed("/workspace/tokens"))
	mux.HandleFunc("GET "+consolePath("/account"), fixed("/workspace/account"))
	mux.HandleFunc("GET "+consolePath("/agents"), fixed("/workspace/agents"))
	mux.HandleFunc("GET "+consolePath("/agents/{name}"), moved(func(r *http.Request) string {
		return "/workspace/agents/" + url.PathEscape(r.PathValue("name"))
	}))
	toAudit := fixed("/workspace/audit")
	related := s.console("", func(w http.ResponseWriter, r *http.Request, v *viewer) {
		s.outcomeAudit(w, r, v, r.URL.Query().Get("outcome"))
	})
	mux.HandleFunc("GET "+consolePath("/audit"), func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("outcome") != "" {
			related(w, r)
			return
		}
		toAudit(w, r)
	})
}

// toOverview sends /console/ to /console, where the overview is.
func (s *Server) toOverview(w http.ResponseWriter, r *http.Request) {
	headers(w)
	to := consolePath("")
	if r.URL.RawQuery != "" {
		to += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, to, http.StatusPermanentRedirect) //nolint:gosec // G710: a fixed path on this site
}

// toSignIn sends the person to sign in, and back to where they were.
func toSignIn(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, consolePath("/sign-in")+"?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
}

// console guards a page of the console: signed out, it sends the person to sign in and back; without
// the scope ("a|b"; "" for anyone signed in), it says what the page needs.
func (s *Server) console(scope string, h func(http.ResponseWriter, *http.Request, *viewer)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		headers(w)
		v := s.viewer(r)
		if v == nil {
			toSignIn(w, r)
			return
		}
		if scope != "" && !v.hasAny(scope) {
			s.forbidden(w, r, v, scope)
			return
		}
		h(w, r, v)
	}
}

// action guards a form the console posts: signed in, from Beacon's own page (its CSRF secret, and the
// browser's word that the request is same-origin when it gives one), with the scope the matching API
// route needs. Every write then goes through the bridge, the SSH channel or the configuration with Via
// "console", audited and echoed to the chat like the API's.
func (s *Server) action(scope string, h func(http.ResponseWriter, *http.Request, *viewer)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		headers(w)
		v := s.viewer(r)
		if v == nil {
			http.Redirect(w, r, consolePath("/sign-in"), http.StatusSeeOther)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxForm)
		if err := r.ParseForm(); err != nil || !sameOrigin(r) || !equal(r.PostForm.Get(csrfField), v.Session.CSRF) {
			s.message(w, r, v, http.StatusForbidden, s.t("The form has expired"), s.t("Reload the page and try again."))
			return
		}
		if scope != "" && !v.hasAny(scope) {
			s.forbidden(w, r, v, scope)
			return
		}
		h(w, r, v)
	}
}

// sameOrigin reports whether the browser says the request came from Beacon's own pages; a browser that
// says nothing is judged by the CSRF secret and the cookie's SameSite alone.
func sameOrigin(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "" || site == "same-origin"
}

func equal(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// local keeps a next parameter that is a path on this site, and turns anything else into the console's
// overview. Spaces, control characters and backslashes are refused outright: browsers drop or turn
// some of them into slashes, which could make "/\t/example.com" another site.
func local(next string) string {
	odd := func(r rune) bool { return r <= ' ' || r == 0x7f || r == '\\' }
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsFunc(next, odd) {
		return consolePath("")
	}
	if u, err := url.Parse(next); err != nil || u.Host != "" || u.Scheme != "" {
		return consolePath("")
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

// ---- signing in and out

type signInLabels struct {
	Title, Help, Token, Submit, Hint, HowTo, Username, Password, WithToken, WithPassword, NoAccounts string
	Code, CodeHelp, SetupHelp, SetupKey, Verify, RecoveryHelp, Continue                              string
}

type signInPage struct {
	shell             `json:"-"`
	L                 signInLabels
	Next, Form, Error string
	WithToken         bool   // the token form rather than the password form
	NoAccounts        bool   // nobody has an account yet
	TokenHref         string // the token form, keeping next
	PasswordHref      string
	Username          string
	// The second step: the challenge to answer with a code; with Setup, the new authenticator's secret
	// and otpauth URI. RecoveryCodes, after setting one up, are shown once before going on to Next.
	Challenge     string
	Setup         bool
	Secret, URI   string
	RecoveryCodes []string
}

var signInTmpl = parse("signin.html")

func (s *Server) signInLabels() signInLabels {
	return signInLabels{
		Title: s.t("Sign in to the console"), Help: s.t("Paste a Beacon token. What you may do here is what its scopes allow; status:read at least."),
		Token: s.t("Token"), Submit: s.t("Sign in"), Hint: s.t("Beacon keeps only a session bound to the token, for 12 hours or until the token expires or is revoked; the token itself is not stored."),
		HowTo: s.t("On the host, make a token for yourself with"), Username: s.t("Username"), Password: s.t("Password"),
		WithToken: s.t("Sign in with a token instead"), WithPassword: s.t("Sign in with your username and password"),
		NoAccounts: s.t("Nobody has an account yet. Beacon wrote a one-time setup link to its log when it started; beacon setup on the host prints a new one."),
		Code:       s.t("Code"), CodeHelp: s.t("Enter the code from your authenticator app, or one of your recovery codes."),
		SetupHelp: s.t("The owner requires two-factor sign-in. Add this key to an authenticator app, then enter the code it shows."),
		SetupKey:  s.t("Key"), Verify: s.t("Verify"),
		RecoveryHelp: s.t("Keep these recovery codes somewhere safe. Each signs you in once if you lose your authenticator; they are not shown again."),
		Continue:     s.t("Continue"),
	}
}

func (s *Server) signInPage(w http.ResponseWriter, r *http.Request) {
	headers(w)
	next := local(r.URL.Query().Get("next"))
	if v := s.viewer(r); v != nil {
		http.Redirect(w, r, next, http.StatusSeeOther) //nolint:gosec // G710: next went through local, which keeps it on this site
		return
	}
	s.signInForm(w, r, http.StatusOK, next, r.URL.Query().Get("with") == "token", "", "")
}

// formSecret sets a fresh secret of the sign-in forms' own, in a cookie, and returns it for the form.
func (s *Server) formSecret(w http.ResponseWriter) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	form := base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(w, s.cookie(signInCookie, form, s.now().Add(time.Hour)))
	return form
}

// formOK checks a sign-in form's own secret against its cookie.
func formOK(r *http.Request) bool {
	c, err := r.Cookie(signInCookie)
	return err == nil && sameOrigin(r) && equal(c.Value, r.PostForm.Get("form"))
}

// signInForm shows the password form, or the token form, with a fresh secret of its own.
func (s *Server) signInForm(w http.ResponseWriter, r *http.Request, status int, next string, withToken bool, username, problem string) {
	s = s.forRequest(r) // in the language the reader chose, as the page around the form is
	p := signInPage{shell: s.bare(r, s.t("Sign in")), L: s.signInLabels(), Next: next, Form: s.formSecret(w), Error: problem,
		WithToken: withToken, NoAccounts: !s.Store.HasAccounts(), Username: username,
		TokenHref:    consolePath("/sign-in") + "?with=token&next=" + url.QueryEscape(next),
		PasswordHref: consolePath("/sign-in") + "?next=" + url.QueryEscape(next)}
	if p.NoAccounts {
		p.WithToken = true
	}
	if !p.WithToken {
		p.L.Help = s.t("Sign in with your Beacon account.")
	}
	s.renderStatus(w, status, signInTmpl, p)
}

// waitMinutes rounds a lockout's wait up to whole minutes, a minute at least.
func waitMinutes(d time.Duration) int { return max(1, int((d+time.Minute-1)/time.Minute)) }

// lockedOutFromHere is the console's words for the caller's address being locked out, with the wait.
func (s *Server) lockedOutFromHere(d time.Duration) string {
	minutes := waitMinutes(d)
	if minutes <= 1 {
		return s.t("Too many failed sign-ins from here; try again in a minute.")
	}
	return s.t("Too many failed sign-ins from here; try again in %d minutes.", minutes)
}

// lockedOut is the console's words for a sign-in refused by a lockout — the address's or the
// username's, whichever waits longer.
func (s *Server) lockedOut(r *http.Request, username string) string {
	wait := time.Duration(0)
	if s.Auth != nil {
		if d, ok := s.Auth.BlockedFor(r); ok {
			wait = d
		}
		if d, ok := s.Auth.UserBlockedFor(r, username); ok && d > wait {
			wait = d
		}
	}
	if wait == 0 { // the window ended while the request was being answered
		return s.t("Too many failed sign-ins; try again in a few minutes.")
	}
	minutes := waitMinutes(wait)
	if minutes <= 1 {
		return s.t("Too many failed sign-ins; try again in a minute.")
	}
	return s.t("Too many failed sign-ins; try again in %d minutes.", minutes)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	headers(w)
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	if err := r.ParseForm(); err != nil {
		s.signInForm(w, r, http.StatusBadRequest, consolePath(""), false, "", s.t("The form has expired"))
		return
	}
	next := local(r.PostForm.Get("next"))
	_, withToken := r.PostForm["token"]
	if !formOK(r) {
		s.signInForm(w, r, http.StatusForbidden, next, withToken, "", s.t("The form has expired; try again."))
		return
	}
	if s.Auth == nil {
		s.signInForm(w, r, http.StatusTooManyRequests, next, withToken, "", s.t("Too many failed sign-ins from here; try again in a few minutes."))
		return
	}
	if withToken { // a token that worked from here before passes the address's lockout (api.Auth)
		s.signInWithToken(w, r, next)
		return
	}
	if challenge := r.PostForm.Get("challenge"); challenge != "" {
		s.signInCode(w, r, next, challenge)
		return
	}
	if d, blocked := s.Auth.BlockedFor(r); blocked {
		s.signInForm(w, r, http.StatusTooManyRequests, next, false, "", s.lockedOutFromHere(d))
		return
	}
	username := strings.ToLower(strings.TrimSpace(r.PostForm.Get("username")))
	step, err := s.Auth.PasswordStep(r, username, r.PostForm.Get("password"), api.SignInKind(next))
	if err != nil {
		s.signInProblem(w, r, next, username, err)
		return
	}
	if step.Status != api.StepSignedIn {
		s.codeForm(w, r, http.StatusOK, next, step, "")
		return
	}
	s.startSession(w, r, step, next)
}

// signInProblem shows the form again with what was wrong.
func (s *Server) signInProblem(w http.ResponseWriter, r *http.Request, next, username string, err error) {
	switch {
	case errors.Is(err, api.ErrBlocked):
		s.signInForm(w, r, http.StatusTooManyRequests, next, false, username, s.lockedOut(r, username))
	case errors.Is(err, store.ErrDisabled):
		s.signInForm(w, r, http.StatusForbidden, next, false, username, s.t("This account is disabled; an owner can enable it."))
	case errors.Is(err, store.ErrNoChallenge):
		s.signInForm(w, r, http.StatusUnauthorized, next, false, username, s.t("The sign-in has expired; sign in again with your password."))
	case errors.Is(err, store.ErrTwoFactorUnavailable):
		s.log().Error("console sign-in failed", "err", err)
		s.signInForm(w, r, http.StatusServiceUnavailable, next, false, username, s.t("Signing in failed; try again."))
	case errors.Is(err, store.ErrBadCredentials):
		s.signInForm(w, r, http.StatusUnauthorized, next, false, username, s.t("Wrong username or password."))
	default:
		s.log().Error("console sign-in failed", "err", err)
		s.signInForm(w, r, http.StatusInternalServerError, next, false, username, s.t("Signing in failed; try again."))
	}
}

// codeForm asks for the second step of a sign-in: a code, or setting up an authenticator first.
func (s *Server) codeForm(w http.ResponseWriter, r *http.Request, status int, next string, step api.Step, problem string) {
	s = s.forRequest(r)
	p := signInPage{shell: s.bare(r, s.t("Sign in")), L: s.signInLabels(), Next: next, Form: s.formSecret(w), Error: problem,
		Username: step.Account.Username, Challenge: step.Challenge, Setup: step.Status == api.StepTwoFactorSetup, Secret: step.Secret, URI: step.URI}
	p.L.Help = p.L.CodeHelp
	if p.Setup {
		p.L.Help = p.L.SetupHelp
	}
	s.renderStatus(w, status, signInTmpl, p)
}

// signInCode is the second step of the console's sign-in.
func (s *Server) signInCode(w http.ResponseWriter, r *http.Request, next, challenge string) {
	c, cerr := s.Store.Challenge(challenge)
	step, err := s.Auth.CodeStep(r, challenge, r.PostForm.Get("code"))
	if errors.Is(err, store.ErrBadCode) && cerr == nil {
		again := api.Step{Status: api.StepTwoFactor, Challenge: challenge, Account: store.Account{Username: c.User}}
		if c.Setup {
			again.Status, again.Secret, again.URI = api.StepTwoFactorSetup, r.PostForm.Get("secret"), r.PostForm.Get("uri")
		}
		s.codeForm(w, r, http.StatusUnauthorized, next, again, s.t("The code is wrong or has been used. Enter the current code from your authenticator app, or a recovery code."))
		return
	}
	if err != nil {
		s.signInProblem(w, r, next, c.User, err)
		return
	}
	s.startSession(w, r, step, next)
}

// startSession signs an account in and sends the person on: straight to next, or, after setting up
// two-factor sign-in, by way of the recovery codes.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, step api.Step, next string) {
	id, cs, err := s.Auth.StartSession(r, step)
	if err != nil {
		s.log().Error("console sign-in failed", "err", err)
		s.signInForm(w, r, http.StatusInternalServerError, next, false, step.Account.Username, s.t("Signing in failed; try again."))
		return
	}
	_ = s.Store.Audit(store.AuditEntry{Time: s.now(), Actor: step.Account.Username, Via: "console", Action: "console_sign_in", Detail: step.Method + ", until " + cs.Expires.UTC().Format(time.RFC3339)})
	if l, ok := i18n.Parse(step.Account.Language); ok { // the language the person chose, in this browser too
		s.SetLanguage(w, l)
	}
	http.SetCookie(w, s.cookie(signInCookie, "", time.Time{}))
	http.SetCookie(w, s.cookie(sessionCookie, id, cs.Expires))
	if len(step.RecoveryCodes) > 0 {
		sr := s.forRequest(r)
		p := signInPage{shell: sr.bare(r, sr.t("Sign in")), L: sr.signInLabels(), Next: next, Username: step.Account.Username, RecoveryCodes: step.RecoveryCodes}
		p.L.Help = p.L.RecoveryHelp
		sr.renderStatus(w, http.StatusOK, signInTmpl, p)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther) //nolint:gosec // G710: next went through local, which keeps it on this site
}

func (s *Server) signInWithToken(w http.ResponseWriter, r *http.Request, next string) {
	secret := strings.TrimSpace(r.PostForm.Get("token"))
	t, wait, err := s.Auth.CheckToken(r, secret)
	if errors.Is(err, api.ErrBlocked) {
		s.Auth.NoteTokenSignIn(r, "", store.SignInLocked)
		s.signInForm(w, r, http.StatusTooManyRequests, next, true, "", s.lockedOutFromHere(wait))
		return
	}
	if err != nil {
		s.Auth.NoteTokenSignIn(r, "", store.SignInWrongPassword)
		s.signInForm(w, r, http.StatusUnauthorized, next, true, "", s.t("The token is unknown or has expired."))
		return
	}
	p, ok := s.Store.TokenPrincipal(t)
	if !ok || !p.Has("status:read") {
		s.signInForm(w, r, http.StatusForbidden, next, true, "", s.t("Token %s lacks status:read, which the console needs to show anything.", t.Name))
		return
	}
	id, cs, err := s.Store.CreateConsoleSession(t, s.Auth.SignInPolicyNow().SessionLifetime, store.SessionInfo{Address: s.clientAddress(r), UserAgent: r.UserAgent()})
	if err != nil {
		s.log().Error("console sign-in failed", "err", err)
		s.signInForm(w, r, http.StatusInternalServerError, next, true, "", s.t("Signing in failed; try again."))
		return
	}
	s.Auth.NoteTokenSignIn(r, t.Name, store.SignInSuccess)
	_ = s.Store.Audit(store.AuditEntry{Time: s.now(), Actor: p.Name(), Via: "console", Action: "console_sign_in", Detail: "with a token, until " + cs.Expires.UTC().Format(time.RFC3339)})
	http.SetCookie(w, s.cookie(signInCookie, "", time.Time{}))
	http.SetCookie(w, s.cookie(sessionCookie, id, cs.Expires))
	http.Redirect(w, r, next, http.StatusSeeOther) //nolint:gosec // G710: next went through local, which keeps it on this site
}

// clientAddress is the request's client address as the configured proxies give it.
func (s *Server) clientAddress(r *http.Request) string {
	if a := s.Auth.Client(r); a.IsValid() {
		return a.String()
	}
	return ""
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request, v *viewer) {
	_ = s.Store.DeleteConsoleSession(v.ID)
	http.SetCookie(w, s.cookie(sessionCookie, "", time.Time{}))
	http.Redirect(w, r, consolePath("/sign-in"), http.StatusSeeOther)
}
