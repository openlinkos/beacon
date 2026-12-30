package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/oauth"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// /oauth/authorize, where an MCP client such as Claude Code or Codex sends a person to let it use Beacon
// (package oauth speaks the rest of the protocol). The person signs in to the console with their account
// if they have not, and sees who asks, where they will be sent back to, and what they allow: the agent it
// acts as, one of theirs or a new one, and for how long. Allowing makes the code the client exchanges for its
// tokens; denying tells the client so. A token's sign-in cannot allow a client: an OAuth client always acts
// for a person.
//
// An agent they have stays as it is, and the page says what it may do. For a new one they choose its name, its
// role (the strongest their own allows unless the client asked for less, never an owner's by itself) and its
// machines: all of them, or only those ticked, where ticking none is asked again, never taken for all. What is
// sent of these with an agent they have is not read. The form says which state of each agent it showed
// (bridge.AgentShown): one that has changed when they allow is given nothing, and shown again as it is now.
//
// An agent with the owner role takes a recent sign-in, as an agent's token does: without one the form comes
// back with what they chose and asks for their password, and their code when they sign in with one
// (consentConfirm). None is chosen for them.

type consentLabels struct {
	Agent, New, Name, Role, Machines, All, Some, Duration, Allow, Deny, Password, Code string
}

type consentPage struct {
	shell
	L                consentLabels
	Heading          string
	Choose           string // what is missing when no agent is chosen; Unchosen: they answered without
	Unchosen         bool
	Fields           []kv
	Agents           []option // the person's, to act as; none: the client gets a new one
	Shown            []kv     // the state each of them is shown in, by its field
	New              bool     // a new agent is chosen
	AgentName        string
	Roles, Durations []option
	Machines         []option
	AllMachines      bool
	Error, Broken    string
	BrokenWhy        string // what the checks found, in English as an API error: why a client is unknown
	SignedInAs       string
	CSRF             string // the session's, which the form carries
	Confirm          *consentConfirm

	// Provenance is a line on where the answer goes, a website and which or this computer (at Address), and what
	// Beacon knows of the client. Warning says, prominently, what allowing a website takes; Unknown says of a
	// program on this computer that the person has not allowed before that its name is its own say.
	Provenance, Address, Warning, Unknown string
}

// consentConfirm asks for the password again: Why, and Code when a code goes with it, CodeSent once one
// went by email.
type consentConfirm struct {
	Why      string
	Code     bool
	CodeSent string
}

var (
	consentTmpl = parse("consent.html")
	leaveTmpl   = parse("leave.html")
)

// leavePage sends the browser on to a client, at To, by itself and with a link.
type leavePage struct {
	shell
	To, Continue string
}

// leave answers the consent form by sending the browser on to the client: to is the client's registered redirect
// URI, checked by Parse, with the code or the error. It is a page and not a redirect, for browsers (Chrome and
// Safari) hold every redirect that follows a form to the form-action of the form's page, and a client's address may
// redirect once more, to a host Beacon cannot know: the browser would stop there, the form still on the screen.
// Going on from a page is no form's navigation. The URL holds the code, so nothing keeps the page (renderStatus),
// and the browser's history has the client's in its place.
func (s *Server) leave(w http.ResponseWriter, q oauth.Request, to string) {
	s.renderStatus(w, http.StatusOK, leaveTmpl, leavePage{shell: s.bare(s.t("Returning to %s…", q.ClientName)), To: to, Continue: s.t("Continue")})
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
		Agent: s.t("Agent"), New: s.t("New agent"), Name: s.t("Name"),
		Role: s.t("Role"), Machines: s.t("Machines"), Some: s.t("Selected machines"),
		Duration: s.t("Valid for"), Allow: s.t("Allow"), Deny: s.t("Deny"),
		All:      s.t("All machines, clusters and databases, including those added later"),
		Password: s.t("Password"), Code: s.t("Code"),
	}
}

// oauthProblem answers an authorization request that failed its checks. It sends the error back to the
// client only when the client's redirect URI is known good and the person signed in has allowed this
// client before (RFC 9700 section 4.11.2: no automatic redirect to a URI nobody has trusted yet);
// otherwise it shows the person a page and sends nothing anywhere.
func (s *Server) oauthProblem(w http.ResponseWriter, r *http.Request, v *viewer, q oauth.Request, p *oauth.Problem) {
	if p.Redirect != "" && s.allowedBefore(v, q.ClientID) {
		to := p.RedirectURL(s.OAuth.Issuer(r))
		if r.Method == http.MethodPost {
			s.leave(w, q, to)
			return
		}
		http.Redirect(w, r, to, http.StatusSeeOther) //nolint:gosec // G710: the client's registered redirect URI, checked by Parse, of a client the person allowed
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
			if g.Client == clientID && !g.Expired(now) {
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
	for _, k := range []string{"response_type", "client_id", "redirect_uri", "state", "code_challenge", "code_challenge_method", "scope", "resource", "login_hint"} {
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

// consentChoice is what the person chose, or what the form starts with: As is the agent of theirs the client
// acts as, asNew for a new one, and "" while they have to choose. Name, Preset and Machines are the new one's,
// Machines all of them, or those ticked.
type consentChoice struct {
	As, Name, Preset string
	Machines         store.MachineAccess
	Duration         int // index in oauth.Durations
	Problem          string
	Unchosen         bool // they allowed it without choosing an agent
	Confirm          *consentConfirm
}

// shownField begins the name of the form's field for the state an agent is shown in, which its name ends.
const shownField = "shown."

// asNew is the form's value for a new agent: no agent has such a name (store.ValidAgentName).
const asNew = "+"

// consentDefaults are what the consent form starts with: the agent of the person's the client is expected to
// act as (expectedAgent), or a new one named after the client; for that one the strongest preset the client
// asked for within the person's role (or the role's own), never the owner's, and everything they reach; 30 days. An
// agent with the owner role is never chosen for them: where one is expected, they choose.
func (s *Server) consentDefaults(v *viewer, q oauth.Request) consentChoice {
	role := v.Account.Role
	c := consentChoice{As: asNew, Duration: 1, Machines: store.AllAccess(), Preset: store.PresetFor(role)}
	if a, ok := s.expectedAgent(v, q); ok {
		c.As = a.Name
		if a.Preset == store.PresetOwner {
			c.As = ""
		}
	}
	c.Name = s.newAgentName(store.AgentName(q.ClientName), v.Account.Username)
	asked := q.Presets()
	for _, p := range store.Presets { // the strongest last
		if slices.Contains(asked, p) && store.PresetWithin(p, role) {
			c.Preset = p
		}
	}
	return c
}

// expectedAgent is the agent of the person's that a client asking to sign in is taken to be: the one it
// signed in as before, the one named after it first. A program on the person's own computer may also say which it is
// (Request.Hint, as beacon login does for an agent that has its sign-in elsewhere), or be the one they just made for
// it: an agent no credential of which works, named after the client, or else the last one made within the hour that no
// client signed in as. A website gets no such guess, since its name is its own say.
func (s *Server) expectedAgent(v *viewer, q oauth.Request) (store.Agent, bool) {
	now, named := s.now(), store.AgentName(q.ClientName)
	var before, waiting []store.Agent
	for _, a := range s.Store.Agents(v.Account.Username) {
		switch {
		case a.Ended(now) || a.Disabled:
		case q.RedirectLocal() && a.Name == q.Hint:
			return a, true
		case a.Client == q.ClientID:
			before = append(before, a)
		case q.RedirectLocal() && (a.Name == named || a.Client == "" && now.Sub(a.Created) < time.Hour) && !s.credentialed(a.Name, now):
			waiting = append(waiting, a)
		}
	}
	for _, list := range [][]store.Agent{before, waiting} {
		if len(list) > 0 {
			slices.SortFunc(list, func(a, b store.Agent) int {
				if (a.Name == named) != (b.Name == named) {
					if a.Name == named {
						return -1
					}
					return 1
				}
				return b.Created.Compare(a.Created)
			})
			return list[0], true
		}
	}
	return store.Agent{}, false
}

// credentialed reports whether some credential of the agent works at now.
func (s *Server) credentialed(agent string, now time.Time) bool {
	return slices.ContainsFunc(s.Store.AgentTokens(agent), func(t store.Token) bool { return !t.Expired(now) }) ||
		slices.ContainsFunc(s.Store.Grants(agent), func(g store.Grant) bool { return !g.Expired(now) })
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

// consentProvenance says where the answer goes and what Beacon knows of the client besides its name, which is its
// own say: when it registered, or the host of its metadata document. A website is warned of each time. That the name
// is the client's own is said until the person has allowed it once; a client that registers again is a new one.
func (s *Server) consentProvenance(page *consentPage, v *viewer, q oauth.Request) {
	local, known := q.RedirectLocal(), s.allowedBefore(v, q.ClientID)
	page.Address = q.RedirectOrigin()
	_, host, _ := strings.Cut(page.Address, "://")
	facts := []string{s.t("Website %s", host)}
	if local {
		facts[0] = s.t("Program on this computer")
	}
	switch {
	case q.Document() && (local || q.DocumentHost() != host):
		facts = append(facts, s.t("published by %s", q.DocumentHost()))
	case !local && !q.Registered.IsZero():
		facts = append(facts, s.t("registered %s", s.day(q.Registered)))
	}
	page.Provenance = strings.Join(facts, " · ")
	switch {
	case !local && known:
		page.Warning = s.t("Allow this website only if you trust it.")
	case !local:
		page.Warning = s.t("This website calls itself %s, so allow it only if you trust it and started this sign-in.", q.ClientName)
	case !known:
		page.Unknown = s.t("It calls itself %s, so allow only a sign-in you started yourself.", q.ClientName)
	}
}

// day is when something was or will be, in few words: its day, or its time when that is today.
func (s *Server) day(t time.Time) string {
	const day = "2006-01-02"
	t = t.In(s.loc())
	if t.Format(day) == s.now().In(s.loc()).Format(day) {
		return s.t("today %s", t.Format("15:04"))
	}
	return t.Format(day)
}

// manyAgents is how many of the person's agents the page lists in full; with more, the list scrolls (beacon.css).
const manyAgents = 5

func (s *Server) consentForm(w http.ResponseWriter, r *http.Request, v *viewer, q oauth.Request, status int, c consentChoice) {
	name := q.ClientName
	page := consentPage{shell: s.bare(s.t("Allow %s", name)), L: s.consentLabels(), Heading: s.t("%s wants to sign in to Beacon", name),
		New: c.As == asNew, AgentName: c.Name, Roles: s.presetOptions(v.Account.Role, c.Preset), AllMachines: c.Machines.IsAll(), Error: c.Problem, Confirm: c.Confirm,
		SignedInAs: s.t("Signed in as %s", v.Account.Username)}
	if name := v.Account.DisplayName; name != "" && name != v.Account.Username {
		page.SignedInAs = s.t("Signed in as %s (%s)", name, v.Account.Username)
	}
	s.consentProvenance(&page, v, q)
	page.CSRF = v.Session.CSRF
	for k, vals := range q.Fields() {
		page.Fields = append(page.Fields, kv{K: k, V: vals[0]})
	}
	slices.SortFunc(page.Fields, func(a, b kv) int { return strings.Compare(a.K, b.K) })
	for _, a := range s.Store.Agents(v.Account.Username) {
		if !a.Ended(s.now()) && !a.Disabled {
			may, machines := s.agentWords(a)
			page.Agents = append(page.Agents, option{Value: a.Name, Label: a.Name, Also: a.DisplayName, Help: may, Title: machines, Selected: a.Name == c.As})
			page.Shown = append(page.Shown, kv{K: shownField + a.Name, V: bridge.AgentShown(a)})
		}
	}
	if len(page.Agents) > manyAgents { // the chosen one is in sight, wherever the list is scrolled to
		slices.SortStableFunc(page.Agents, func(a, b option) int {
			switch {
			case a.Selected == b.Selected:
				return 0
			case a.Selected:
				return -1
			}
			return 1
		})
	}
	page.New = page.New || len(page.Agents) == 0
	if !page.New && !slices.ContainsFunc(page.Agents, func(o option) bool { return o.Selected }) {
		page.Choose, page.Unchosen = s.t("Choose which agent it signs in as."), c.Unchosen
	}
	for _, m := range s.Store.Machines() {
		if v.Principal.Covers(m.Name) { // a new agent: what the person reaches
			page.Machines = append(page.Machines, option{Value: m.Name, Label: m.Name, Selected: !c.Machines.IsAll() && c.Machines.Names(m.Name)})
		}
	}
	slices.SortFunc(page.Machines, func(a, b option) int { return strings.Compare(a.Value, b.Value) })
	for i, d := range oauth.Durations {
		label := s.t("%d days", int(d.Hours()/24))
		switch d {
		case 24 * time.Hour:
			label = s.t("1 day")
		case store.NoEnd:
			label = s.t("No end")
		}
		page.Durations = append(page.Durations, option{Value: strconv.Itoa(i), Label: label, Selected: i == c.Duration})
	}
	s.renderStatus(w, status, consentTmpl, page)
}

// agentWords says in few words what an agent may do now, its role, its reach and its end, and names the machines
// it only counts.
func (s *Server) agentWords(a store.Agent) (may, machines string) {
	access := a.Live(s.now())
	words := []string{s.presetName(a.Preset)}
	switch {
	case access.IsEverything():
		words = append(words, s.t("All machines, clusters and databases"))
	case access.IsAll():
		words = append(words, s.t("All machines"))
	case access.None():
		words = append(words, s.t("No machines"))
	case len(access.Machines) == 1:
		words = append(words, access.Machines[0])
	default:
		words = append(words, s.t("%d machines", len(access.Machines)))
		machines = strings.Join(access.Machines, ", ")
	}
	if !a.Ends.IsZero() {
		words = append(words, s.t("until %s", s.day(a.Ends)))
	}
	return strings.Join(words, " · "), machines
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
		_ = s.Store.Audit(store.AuditEntry{Time: s.now(), Actor: v.name(), Via: "console", Action: "oauth_deny", Detail: q.ClientName})
		s.leave(w, q, s.OAuth.Denied(r, q))
		return
	}
	c := consentChoice{As: f.Get("as"), Name: strings.TrimSpace(f.Get("agent")), Preset: f.Get("preset"), Machines: store.AllAccess()}
	if f.Get("machines") == "some" { // what they chose stays chosen, whatever else is asked again
		c.Machines = store.NamedAccess(f["machine"]...)
	}
	i, err := strconv.Atoi(f.Get("duration"))
	if err != nil || i < 0 || i >= len(oauth.Durations) {
		i = 1
	}
	c.Duration = i
	again := func(status int, problem string) {
		c.Problem = problem
		s.consentForm(w, r, v, q, status, c)
	}
	changed := func() {
		problem := s.t("Agent %s changed meanwhile. Check it and choose again.", c.As)
		c.As = "" // to be chosen as it is now
		again(http.StatusConflict, problem)
	}
	owner := false
	if c.As == asNew {
		if why := s.consentNew(v, f, &c); why != "" {
			again(http.StatusBadRequest, why)
			return
		}
		owner = c.Preset == store.PresetOwner
	} else {
		a, ok := s.Store.Agent(c.As)
		switch {
		case c.As == "":
			c.Unchosen = true
			again(http.StatusBadRequest, "")
			return
		case !ok || a.Owner != v.Account.Username: // somebody else's is not there either
			again(http.StatusBadRequest, s.t("You have no agent called %s. Choose another.", c.As))
			return
		case a.Ended(s.now()):
			again(http.StatusBadRequest, s.t("Agent %s has ended. Choose another.", c.As))
			return
		case a.Disabled:
			again(http.StatusBadRequest, s.consentProblem(store.ErrAgentDisabled, c))
			return
		case bridge.AgentShown(a) != f.Get(shownField+c.As):
			changed()
			return
		}
		owner = a.Preset == store.PresetOwner
	}
	who := s.actor(v)
	if owner && !who.Recent {
		if !s.confirmed(r, v, &c) {
			s.consentForm(w, r, v, q, http.StatusForbidden, c)
			return
		}
		who.Recent = true
	}
	var until time.Time // without an end
	if d := oauth.Durations[i]; d != store.NoEnd {
		until = s.now().Add(d)
	}
	var a store.Agent
	if c.As == asNew {
		a, err = s.Bridge.OAuthAgent(r.Context(), who, q.ClientID, q.ClientName, c.Name, c.Preset, c.Machines, until)
	} else {
		a, err = s.Bridge.SignInAgent(r.Context(), who, q.ClientID, q.ClientName, c.As, f.Get(shownField+c.As), until)
	}
	if errors.Is(err, bridge.ErrAgentChanged) {
		changed()
		return
	}
	if err != nil {
		again(http.StatusBadRequest, s.consentProblem(err, c))
		return
	}
	to, err := s.OAuth.Code(r, q, a.Name, until)
	if err != nil {
		s.log().Error("oauth: issuing a code failed", "err", err)
		again(http.StatusInternalServerError, s.t("That did not work: see the log."))
		return
	}
	s.leave(w, q, to)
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

// consentNew checks what the person chose for a new agent, and reads its machines into c; it returns what is
// wrong with it, for them to put right.
func (s *Server) consentNew(v *viewer, f url.Values, c *consentChoice) string {
	if store.ValidAgentName(c.Name) != nil {
		return s.t("Use 2 to 40 lower-case letters, digits, dots, dashes or underscores in the name.")
	}
	if a, taken := s.Store.Agent(c.Name); taken {
		if a.Owner == v.Account.Username {
			return s.t("You have an agent called %s. Choose it in the list, or another name.", c.Name)
		}
		return s.t("That name is taken: choose another.")
	}
	if !store.PresetWithin(c.Preset, v.Account.Role) {
		return s.t("Choose a role from the list.")
	}
	if c.Preset == store.PresetAuditor { // which signs in to no machine, and is asked for none
		c.Machines = store.NamedAccess()
		return ""
	}
	return s.consentMachines(v, f, c)
}

// consentMachines reads the machines the person chose into c, and returns what to ask again: no machine ticked
// under selected machines, a machine that is not enrolled or that they do not reach.
func (s *Server) consentMachines(v *viewer, f url.Values, c *consentChoice) string {
	reached := map[string]bool{}
	for _, m := range s.Store.Machines() {
		reached[m.Name] = v.Principal.Covers(m.Name)
	}
	names := f["machine"]
	for _, name := range names {
		if !reached[name] {
			return s.t("Choose machines from the list.")
		}
	}
	switch f.Get("machines") {
	case "all":
		c.Machines = store.AllAccess()
	case "some":
		c.Machines = store.NamedAccess(names...)
		if len(names) == 0 {
			return s.t("Tick at least one machine, or choose all machines.")
		}
	default:
		return s.t("Choose which machines it reaches.")
	}
	return ""
}

// consentProblem says why a client was not allowed after all, though what the person chose was right when it was
// checked: somebody took the name, or changed the agent, meanwhile.
func (s *Server) consentProblem(err error, c consentChoice) string {
	switch {
	case errors.Is(err, store.ErrExists):
		return s.t("That name is taken: choose another.")
	case errors.Is(err, store.ErrNotFound):
		return s.t("You have no agent called %s. Choose another.", c.As)
	case errors.Is(err, store.ErrAgentDisabled):
		return s.t("This agent is disabled. Enable it first, or choose another.")
	case errors.Is(err, bridge.ErrUnrecorded):
		return s.t("The audit log cannot be written, so nothing changed: try again later.")
	case errors.Is(err, bridge.ErrForbidden), errors.Is(err, bridge.ErrRecentSignIn):
		return s.t("Your role or your machines changed meanwhile. Try again.")
	}
	s.log().Error("oauth: allowing a client failed", "err", err)
	return s.t("That did not work: see the log.")
}
