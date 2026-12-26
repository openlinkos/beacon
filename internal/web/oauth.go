package web

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/oauth"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// /oauth/authorize, where an MCP client such as Claude Code or Codex sends a person to let it use Beacon
// (package oauth speaks the rest of the protocol). The person signs in to the console with their account
// if they have not, and sees who asks, where they will be sent back to, and what they allow: the agent it
// acts as (made, or reused by its name), its preset (the strongest their role allows unless the client
// asked for less, and they may lower it), its machines, and for how long. Allowing makes the code the
// client exchanges for its tokens; denying tells the client so. A token's sign-in cannot allow a client:
// an OAuth client always acts for a person.
//
// The machines are all of them, or only those ticked: ticking none is asked again, never taken for all.
// A reused agent's sign-in reaches no machine the agent does not, and none for longer than the agent
// does; a reused agent that reaches no machine is allowed with none.
//
// The owner preset takes a recent sign-in, as an agent's token does: without one the form comes back with
// what they chose and asks for their password, and their code when they sign in with one (consentConfirm).

type consentLabels struct {
	Agent, Preset, Machines, All, Some, Duration, Allow, Deny, Password, Code string
}

type consentPage struct {
	shell
	L                  consentLabels
	Heading            string
	Fields             []kv
	AgentName          string
	Presets, Durations []option
	Machines           []option
	AllMachines        bool
	CanAll             bool
	// NoMachines says that a reused agent reaches no machine, so that there is nothing to choose: the
	// sign-in reaches none.
	NoMachines         string
	Error, Broken      string
	BrokenWhy          string // what the checks found, in English as an API error: why a client is unknown
	SignedInAs, Return string
	CSRF               string // the session's, which the form carries
	Confirm            *consentConfirm

	// Provenance says where what the client says about itself comes from: who registered it and when,
	// or the host of its metadata document. RedirectWarning says, prominently, that the answer goes to a
	// website rather than to a program on this computer.
	Provenance, RedirectWarning string
}

// consentConfirm asks for the password again: Why, and Code when a code goes with it, CodeSent once one
// went by email.
type consentConfirm struct {
	Why      string
	Code     bool
	CodeSent string
}

var consentTmpl = parse("consent.html")

// hostRe is what the consent page's Content-Security-Policy takes from a redirect URI: an origin of
// plain host characters, nothing that could end the directive.
var hostRe = regexp.MustCompile(`^(https|http)://[A-Za-z0-9.\-]+(:[0-9]{1,5})?$|^http://\[::1\](:[0-9]{1,5})?$`)

// consentCSP lets the consent form lead to the client's redirect URI: browsers hold the redirect that
// answers a form to the page's form-action.
func consentCSP(w http.ResponseWriter, q oauth.Request) {
	origin := q.FormAction()
	if !hostRe.MatchString(origin) {
		return
	}
	w.Header().Set("Content-Security-Policy", strings.Replace(CSP, "form-action 'self'", "form-action 'self' "+origin, 1))
}

func (s *Server) oauthBroken(w http.ResponseWriter, r *http.Request, p *oauth.Problem) {
	text := s.t("The request is invalid: sign in again from the client.")
	why := ""
	if p.Code == "invalid_client" {
		text = s.t("Unknown client: it must register, or name its metadata document, first.")
		// such as a metadata document Beacon could not fetch: the person who started the sign-in, and
		// whoever reads the log, see why, so that they can put it right
		why = p.Description
		s.log().Warn("an MCP client's sign-in stopped: Beacon does not know the client", "client_id", r.URL.Query().Get("client_id"), "why", p.Description)
	} else if strings.Contains(p.Description, "redirect_uri") {
		text = s.t("The client asked to return you to an address it did not register.")
	}
	page := consentPage{shell: s.bare(s.t("Sign in")), L: s.consentLabels(), Heading: s.t("Sign-in stopped"), Broken: text, BrokenWhy: why}
	s.renderStatus(w, http.StatusBadRequest, consentTmpl, page)
}

func (s *Server) consentLabels() consentLabels {
	return consentLabels{
		Agent:  s.t("Agent name"),
		Preset: s.t("Permissions"), Machines: s.t("Machines"), Some: s.t("Only these"),
		Duration: s.t("Valid for"), Allow: s.t("Allow"), Deny: s.t("Deny"),
		All:      s.t("All machines, including ones added later"),
		Password: s.t("Password"), Code: s.t("Code"),
	}
}

// oauthProblem answers an authorization request that failed its checks. It sends the error back to the
// client only when the client's redirect URI is known good and the person signed in has allowed this
// client before (RFC 9700 section 4.11.2: no automatic redirect to a URI nobody has trusted yet);
// otherwise it shows the person a page and sends nothing anywhere.
func (s *Server) oauthProblem(w http.ResponseWriter, r *http.Request, v *viewer, q oauth.Request, p *oauth.Problem) {
	if p.Redirect != "" && s.allowedBefore(v, q.ClientID) {
		http.Redirect(w, r, p.RedirectURL(s.OAuth.Issuer(r)), http.StatusSeeOther) //nolint:gosec // G710: the client's registered redirect URI, checked by Parse, of a client the person allowed
		return
	}
	s.oauthBroken(w, r, p)
}

// allowedBefore reports whether the person signed in has a grant for this client that has not ended:
// one of their agents' OAuth sign-ins.
func (s *Server) allowedBefore(v *viewer, clientID string) bool {
	if v == nil || clientID == "" {
		return false
	}
	now := s.now()
	for _, a := range s.Store.Agents(v.Account.Username) {
		for _, g := range s.Store.Grants(a.Name) {
			if g.Client == clientID && now.Before(g.Expires) {
				return true
			}
		}
	}
	return false
}

// authorizeParams are the parameters of an authorization request, taken from a form as they came, for
// signing in and coming back to the question.
func authorizeParams(f url.Values) url.Values {
	out := url.Values{}
	for _, k := range []string{"response_type", "client_id", "redirect_uri", "state", "code_challenge", "code_challenge_method", "scope", "resource"} {
		if v := f.Get(k); v != "" {
			out.Set(k, v)
		}
	}
	return out
}

// authorize is the authorization request. The person signs in first, before the request is read: so
// nothing is fetched for a client (its metadata document) and nothing is sent to its redirect URI for a
// request nobody signed in to.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	headers(w)
	v := s.viewer(r)
	if v == nil {
		toSignIn(w, r)
		return
	}
	q, problem := s.OAuth.Parse(r, r.URL.Query())
	if problem != nil {
		s.oauthProblem(w, r, v, q, problem)
		return
	}
	if !q.Document() { // its sign-in is under way: the registration is kept while the person answers
		s.Store.AskClient(q.ClientID)
	}
	s.consentForm(w, r, v, q, http.StatusOK, s.consentDefaults(v, q))
}

// consentChoice is what the person chose, or what the form starts with: Machines all of them, or those
// ticked.
type consentChoice struct {
	Agent, Preset string
	Machines      store.MachineAccess
	Duration      int // index in oauth.Durations
	Problem       string
	Confirm       *consentConfirm
}

// consentDefaults are what the consent form starts with: the person's agent made for this client, or a
// new name after the client's (never an existing agent made for another client, or for none: the name
// is the client's own say); the strongest preset the client asked for within the person's role (or the
// role's own), never the owner's, which a person chooses knowingly; all machines (a reused agent's own, when it names them); 30 days.
func (s *Server) consentDefaults(v *viewer, q oauth.Request) consentChoice {
	c := consentChoice{Duration: 1, Machines: store.AllAccess()}
	role := v.Account.Role
	found := false
	for _, a := range s.Store.Agents(v.Account.Username) { // the person's agent for this client: the one named after it, or another
		if a.Client == q.ClientID && (!found || a.Name == store.AgentName(q.ClientName)) {
			c.Agent, found = a.Name, true
		}
	}
	if !found {
		c.Agent = s.newAgentName(store.AgentName(q.ClientName), v.Account.Username)
	}
	c.Preset = store.PresetFor(role)
	if asked := q.Presets(); len(asked) > 0 {
		best := ""
		for _, p := range store.Presets {
			if slices.Contains(asked, p) && store.PresetWithin(p, role) {
				best = p
			}
		}
		if best != "" {
			c.Preset = best
		}
	}
	if a, ok := s.Store.Agent(c.Agent); ok && a.Owner == v.Account.Username { // reused: never more than it may already do
		if a.Preset != store.PresetCustom && !store.PresetAtMost(c.Preset, a.Preset) {
			c.Preset = a.Preset
		}
		if !a.IsAll() {
			c.Machines = store.NamedAccess(a.Live(s.now()).Machines...)
		}
	}
	return c
}

// newAgentName is a name for a new agent after base that no agent has: base; base-username when someone
// else has base; then base-2 and on.
func (s *Server) newAgentName(base, username string) string {
	fit := func(n string) string {
		if len(n) > 40 {
			n = strings.TrimRight(n[:40], "-._")
		}
		return n
	}
	candidates := []string{base}
	if a, ok := s.Store.Agent(base); ok && a.Owner != username {
		candidates = append(candidates, fit(base+"-"+username))
	}
	for i := 2; i <= 99; i++ {
		candidates = append(candidates, fit(base+"-"+strconv.Itoa(i)))
	}
	for _, n := range candidates {
		if _, taken := s.Store.Agent(n); !taken {
			return n
		}
	}
	return ""
}

// consentProvenance says where what the client says about itself comes from, and whether the answer
// goes to a website: the client's name is its own say, so the page shows what Beacon knows besides.
func (s *Server) consentProvenance(page *consentPage, q oauth.Request) {
	switch {
	case q.Document():
		page.Provenance = s.t("Its name and return address come from a document on %s. Allow it only if you expect a client from that site.", q.DocumentHost())
	case !q.Registered.IsZero():
		page.Provenance = s.t("It registered itself at %s under a name it chose, as anyone can under any name. Allow it only if you just started this sign-in.", s.clock(q.Registered))
	}
	if !q.RedirectLocal() {
		page.RedirectWarning = s.t("Your answer and the sign-in code go to the website %s, not to a program on this computer. Allow it only if you trust that site.", q.FormAction())
	}
}

func (s *Server) consentForm(w http.ResponseWriter, r *http.Request, v *viewer, q oauth.Request, status int, c consentChoice) {
	name := q.ClientName
	page := consentPage{shell: s.bare(s.t("Allow %s", name)), L: s.consentLabels(), Heading: s.t("%s wants to use Beacon as you", name),
		AgentName: c.Agent, Presets: s.presetOptions(v.Account.Role, c.Preset), AllMachines: c.Machines.IsAll(), CanAll: true, Error: c.Problem, Confirm: c.Confirm,
		SignedInAs: s.t("Signed in as %s (%s).", v.Account.DisplayName, v.Account.Username),
		Return:     s.t("Either answer returns you to %s.", q.FormAction())}
	s.consentProvenance(&page, q)
	page.CSRF = v.Session.CSRF
	reused, isReused := s.Store.Agent(c.Agent)
	isReused = isReused && reused.Owner == v.Account.Username
	if isReused && reused.Preset != store.PresetCustom { // a reused agent: no preset beyond its own
		page.Presets = slices.DeleteFunc(page.Presets, func(o option) bool { return !store.PresetAtMost(o.Value, reused.Preset) })
	}
	for k, vals := range q.Fields() {
		page.Fields = append(page.Fields, kv{K: k, V: vals[0]})
	}
	slices.SortFunc(page.Fields, func(a, b kv) int { return strings.Compare(a.K, b.K) })
	agentAccess := v.Principal.MachineAccess // a new agent: what the person reaches
	if isReused {
		agentAccess = reused.Live(s.now())
		page.CanAll = agentAccess.IsAll() // a reused agent that names its machines: no more than those
		page.AllMachines = page.AllMachines && page.CanAll
	}
	for _, m := range s.Store.Machines() {
		if !agentAccess.Covers(m.Name) {
			continue // a reused agent: no machine beyond its own
		}
		page.Machines = append(page.Machines, option{Value: m.Name, Label: m.Name, Selected: !c.Machines.IsAll() && c.Machines.Names(m.Name)})
	}
	slices.SortFunc(page.Machines, func(a, b option) int { return strings.Compare(a.Value, b.Value) })
	if !page.CanAll && len(page.Machines) == 0 { // nothing to choose
		page.AllMachines = false
		page.NoMachines = s.t("Agent %s reaches no machines", c.Agent)
	}
	for i, d := range oauth.Durations {
		label := s.t("%d days", int(d.Hours()/24))
		if d.Hours() == 24 {
			label = s.t("1 day")
		}
		page.Durations = append(page.Durations, option{Value: strconv.Itoa(i), Label: label, Selected: i == c.Duration})
	}
	consentCSP(w, q)
	s.renderStatus(w, status, consentTmpl, page)
}

func (s *Server) consent(w http.ResponseWriter, r *http.Request) {
	headers(w)
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	if err := r.ParseForm(); err != nil {
		s.oauthBroken(w, r, &oauth.Problem{Code: "invalid_request"})
		return
	}
	v := s.viewer(r)
	if v == nil { // the sign-in ended meanwhile: sign in, and see the question again
		http.Redirect(w, r, link.SignInPath("/oauth/authorize?"+authorizeParams(r.PostForm).Encode()), http.StatusSeeOther)
		return
	}
	if !sameOrigin(r) || !equal(r.PostForm.Get(csrfField), v.Session.CSRF) {
		s.message(w, http.StatusForbidden, s.t("The form has expired"), s.t("Reload the page and try again."))
		return
	}
	q, problem := s.OAuth.Parse(r, r.PostForm)
	if problem != nil {
		s.oauthProblem(w, r, v, q, problem)
		return
	}
	f := r.PostForm
	if f.Get("decision") != "allow" {
		consentCSP(w, q)
		_ = s.Store.Audit(store.AuditEntry{Time: s.now(), Actor: v.name(), Via: "console", Action: "oauth_deny", Detail: q.ClientName})
		http.Redirect(w, r, s.OAuth.Denied(r, q), http.StatusSeeOther) //nolint:gosec // G710: the client's registered redirect URI, checked by Parse
		return
	}
	c := consentChoice{Agent: strings.TrimSpace(f.Get("agent")), Preset: f.Get("preset"), Machines: store.AllAccess()}
	i, err := strconv.Atoi(f.Get("duration"))
	if err != nil || i < 0 || i >= len(oauth.Durations) {
		i = 1
	}
	c.Duration = i
	access, why := s.consentMachines(f, &c)
	if why != "" {
		c.Problem = why
		s.consentForm(w, r, v, q, http.StatusBadRequest, c)
		return
	}
	who := s.actor(v)
	if c.Preset == store.PresetOwner && !who.Recent {
		if !s.confirmed(r, v, &c) {
			s.consentForm(w, r, v, q, http.StatusForbidden, c)
			return
		}
		who.Recent = true
	}
	until := s.now().Add(oauth.Durations[i])
	a, machines, err := s.Bridge.OAuthAgent(r.Context(), who, q.ClientID, q.ClientName, c.Agent, c.Preset, access, until)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrExists):
			c.Problem = s.t("That name is taken: choose another.")
		case errors.Is(err, store.ErrAgentDisabled):
			c.Problem = s.t("This agent is disabled. Enable it first, or choose another name.")
		case errors.Is(err, bridge.ErrUnrecorded):
			c.Problem = s.t("The audit log cannot be written, so nothing changed: try again later.")
		default:
			c.Problem = s.t("That did not work. Check the name (2 to 40 lower-case letters, digits, dots, dashes or underscores), the machines and the preset.")
		}
		s.consentForm(w, r, v, q, http.StatusBadRequest, c)
		return
	}
	to, err := s.OAuth.Code(r, q, a.Name, c.Preset, machines, until)
	if err != nil {
		s.log().Error("oauth: issuing a code failed", "err", err)
		c.Problem = s.t("That did not work: see the log.")
		s.consentForm(w, r, v, q, http.StatusInternalServerError, c)
		return
	}
	consentCSP(w, q)
	http.Redirect(w, r, to, http.StatusSeeOther) //nolint:gosec // G710: the client's registered redirect URI, checked by Parse
}

// confirmed takes the password, and the code, that the form asked for again, for this session as the console
// does (POST /api/v1/sign-in/confirm). Until they are right it writes into c what to ask and why, and sends
// a code to someone who has email codes alone.
func (s *Server) confirmed(r *http.Request, v *viewer, c *consentChoice) bool {
	byApp := v.Account.TwoFactorEnabled()
	byEmail := v.Account.EmailCodesOn() && !byApp
	c.Confirm = &consentConfirm{Why: s.t("This needs a recent sign-in. Enter your password again."), Code: byApp || byEmail}
	password, send := r.PostForm.Get("confirm_password"), byEmail
	if password != "" {
		err := s.Auth.Reconfirm(r, v.Account.Username, password, strings.TrimSpace(r.PostForm.Get("confirm_code")), v.Session.Hash)
		if err == nil {
			_, err = s.Store.ConfirmConsoleSession(v.ID)
		}
		send = byEmail && errors.Is(err, store.ErrEmailCodeExpired)
		switch {
		case err == nil:
			return true
		case errors.Is(err, api.ErrBlocked):
			c.Problem = s.t("Too many failed sign-ins. Try again in a few minutes.")
		case errors.Is(err, store.ErrBadCredentials):
			c.Problem = s.t("The password is wrong.")
		case byEmail:
			c.Problem = s.t("The code is wrong. Enter the latest code sent to your email.")
		case errors.Is(err, store.ErrBadCode):
			c.Problem = s.t("The code is wrong or was just used. Enter the latest one.")
		default:
			c.Problem = s.t("That did not work: see the log.")
			s.log().Error("oauth: confirming a sign-in failed", "err", err)
		}
	}
	if send {
		if _, err := s.Auth.ReconfirmEmailCode(r, v.Account, v.Session.Hash); err != nil && !errors.Is(err, store.ErrEmailCodeTooSoon) {
			s.log().Warn("oauth: no email code could be sent", "err", err)
			c.Problem = s.t("Email codes cannot be sent now. Sign in another way, or ask an owner to reset two-factor sign-in.")
			return false
		}
	}
	if byEmail {
		c.Confirm.CodeSent = s.t("The code is in your email.")
	}
	return false
}

// consentMachines reads the machines the person chose into c, and returns the grant's machine access, or
// what to ask again: no machine ticked under only these, a machine that is not enrolled. none, which the
// form sends for a reused agent that reaches no machine, is none: never all.
func (s *Server) consentMachines(f url.Values, c *consentChoice) (store.MachineAccess, string) {
	enrolled := map[string]bool{}
	for _, m := range s.Store.Machines() {
		enrolled[m.Name] = true
	}
	var names []string
	for _, name := range f["machine"] {
		if !enrolled[name] {
			return store.MachineAccess{}, s.t("Choose machines from the list.")
		}
		names = append(names, name)
	}
	switch f.Get("machines") {
	case "all":
		c.Machines = store.AllAccess()
	case "some":
		c.Machines = store.NamedAccess(names...)
		if len(names) == 0 {
			return store.MachineAccess{}, s.t("Tick at least one machine, or choose all machines.")
		}
	case "none":
		c.Machines = store.NamedAccess()
		if len(names) > 0 {
			return store.MachineAccess{}, s.t("Choose machines from the list.")
		}
	default:
		return store.MachineAccess{}, s.t("Choose which machines it reaches.")
	}
	return c.Machines, ""
}
