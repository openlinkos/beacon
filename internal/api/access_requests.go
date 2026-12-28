package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// Access requests: whoever lacks a role, a machine or a secret asks for it where it was refused, and whoever may give
// it gives it with one act (store/access_requests.go).
//
// A request says what is wanted and holds no call. What there is to ask for is one table, accessKinds: how each is
// checked as it is asked for, whether the asker has it already, who may give it, and the operation that gives it, which
// is the one there was for it before, with the giver's own authority: a role by the change of an agent or a person,
// machines, clusters and databases by the agent's own access or an access rule, secrets by a grant of the vault, and
// the directory, which names what there is to ask for, by the change of an agent too. So
// nobody gives here what they could not give on its page, an agent that administers gives as a person does, and
// nobody answers their own. Giving access is authorisation; nothing that is done waits for it.

const accessPath = "/api/v1/access-requests"

func init() {
	Routes = append(Routes, "GET "+accessPath, "POST "+accessPath, "GET "+accessPath+"/{id}",
		"POST "+accessPath+"/{id}/grant", "POST "+accessPath+"/{id}/refuse", "POST "+accessPath+"/{id}/withdraw")
}

func (s *Server) registerAccessRequests(mux *http.ServeMux) {
	mux.Handle("GET "+accessPath, s.withPrincipal("", s.listAccessRequests))
	mux.Handle("POST "+accessPath, s.withPrincipal("", s.askAccess))
	mux.Handle("GET "+accessPath+"/{id}", s.withPrincipal("", s.getAccessRequest))
	mux.Handle("POST "+accessPath+"/{id}/grant", s.withPrincipal("", s.grantAccess))
	mux.Handle("POST "+accessPath+"/{id}/refuse", s.withPrincipal("", s.refuseAccess))
	mux.Handle("POST "+accessPath+"/{id}/withdraw", s.withPrincipal("", s.withdrawAccess))
}

const (
	defaultGrantDays = 30  // of a vault grant that names no days: every grant has an end
	maxAccessDays    = 365 // as the vault's grants
	maxAccessNames   = 50
)

// AccessAsk is what is asked for, one of a role (or scopes), of machines, clusters and databases, of a vault grant and
// of the directory.
type AccessAsk struct {
	Role             string   `json:"role,omitempty"`
	Scopes           []string `json:"scopes,omitempty"`
	All              bool     `json:"all,omitempty"`
	Machines         []string `json:"machines,omitempty"`
	Clusters         []string `json:"clusters,omitempty"`
	Databases        []string `json:"databases,omitempty"`
	Accounts         []string `json:"accounts,omitempty"`
	DatabaseAccounts []string `json:"database_accounts,omitempty"`
	Item             string   `json:"item,omitempty"`       // by id or name
	Collection       string   `json:"collection,omitempty"` // likewise
	Personal         bool     `json:"personal,omitempty"`   // the agent's own person's vault
	Mode             string   `json:"mode,omitempty"`
	Directory        bool     `json:"directory,omitempty"` // an agent's: the names of what its person has and it was not given
	Days             int      `json:"days,omitempty"`
	Reason           string   `json:"reason"`
}

// AccessRequestView is a request as its asker, the asker's person and whoever may give it read it.
type AccessRequestView struct {
	ID  string `json:"id"`
	URL string `json:"url"`
	store.AccessWant
	Summary    string     `json:"summary"` // what is asked for, in the reader's language
	AskedBy    string     `json:"asked_by"`
	Agent      string     `json:"agent,omitempty"`
	Person     string     `json:"person,omitempty"`       // who asked, or whose agent did
	Current    string     `json:"current_role,omitempty"` // of who asks for a role, while the request is open
	Reason     string     `json:"reason"`
	Run        string     `json:"run,omitempty"`
	Created    time.Time  `json:"created"`
	Expires    time.Time  `json:"expires"`
	State      string     `json:"state"` // open, granted, refused, withdrawn or expired
	AnsweredBy string     `json:"answered_by,omitempty"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
	Note       string     `json:"note,omitempty"`
	Own        bool       `json:"own"`               // the reader asked
	MayGrant   bool       `json:"may_grant"`         // the reader may give it, while it is open
	MayRefuse  bool       `json:"may_refuse"`        // likewise
	Problem    string     `json:"problem,omitempty"` // why the asker's own person cannot give it
}

// AccessProblem is why a request was not kept or answered, as the API and MCP say it.
type AccessProblem struct {
	Status    int
	Code, Msg string
}

func (p *AccessProblem) Error() string { return p.Msg }

func badAsk(format string, args ...any) error {
	return &AccessProblem{http.StatusBadRequest, "bad_input", fmt.Sprintf(format, args...)}
}

func askRefused(code, format string, args ...any) error {
	return &AccessProblem{http.StatusConflict, "access_request." + code, fmt.Sprintf(format, args...)}
}

var errNoAccessRequest = &AccessProblem{http.StatusNotFound, "access_request.not_found", "no access request with this id that you may read"}

// AccessProblemOf is err as the API and MCP answer it; nil for one of Beacon's own faults.
func AccessProblemOf(err error) *AccessProblem {
	if p, ok := errors.AsType[*AccessProblem](err); ok {
		return p
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errNoAccessRequest
	case errors.Is(err, store.ErrAccessClosed):
		return &AccessProblem{http.StatusConflict, "access_request.closed", err.Error()}
	case errors.Is(err, store.ErrTooManyAccess):
		return &AccessProblem{http.StatusTooManyRequests, "access_request.too_many", err.Error()}
	case errors.Is(err, store.ErrAccessRefused):
		return &AccessProblem{http.StatusConflict, "access_request.refused", err.Error()}
	case errors.Is(err, store.ErrSignInCovers):
		return &AccessProblem{http.StatusConflict, "access_request.sign_in", err.Error()}
	case errors.Is(err, store.ErrUnrecorded):
		return &AccessProblem{http.StatusServiceUnavailable, "audit.not_recorded", err.Error()}
	}
	return nil
}

func (s *Server) accessError(w http.ResponseWriter, err error) {
	if p := AccessProblemOf(err); p != nil {
		writeError(w, p.Status, p.Code, p.Msg)
		return
	}
	s.Log.Error("an access request failed", "err", err)
	writeError(w, http.StatusServiceUnavailable, "upstream", "the access request could not be kept or read")
}

// ---- what there is to ask for

// accessKind is one thing that can be asked for.
type accessKind struct {
	// clean puts w in its form and checks it against p, who asks: that there is such a thing, where that is no secret,
	// and that it would do p any good.
	clean func(s *Server, p store.Principal, w *store.AccessWant) error
	// holds reports whether the asker has already what r asks for.
	holds func(s *Server, r store.AccessRequest) bool
	// may is nil when p may give it, and else what the operation that gives it would answer, but for a person's recent
	// sign-in. It gives w as p reads it, a vault item by its name.
	may func(s *Server, p store.Principal, r store.AccessRequest) (store.AccessWant, error)
	// give gives it, by that operation, as who.
	give func(ctx context.Context, s *Server, p store.Principal, who bridge.Actor, r store.AccessRequest) error
	// fail answers the error of give as the operation's own route does.
	fail func(s *Server, w http.ResponseWriter, r store.AccessRequest, err error)
}

var accessKinds = map[string]accessKind{
	store.WantRole:   {cleanRole, holdsRole, mayGiveRole, giveRole, failRole},
	store.WantAccess: {cleanReach, holdsReach, mayGiveReach, giveReach, failReach},
	store.WantVault:  {cleanGrant, holdsGrant, mayGiveGrant, giveGrant, failGrant},
	// what there is to ask for
	store.WantDirectory: {cleanDirectory, holdsDirectory, mayGiveDirectory, giveDirectory, failRole},
}

// wantOf reads what is asked for: one thing, of one kind.
func wantOf(in AccessAsk) (store.AccessWant, error) {
	w := store.AccessWant{Role: strings.TrimSpace(in.Role), Scopes: names(in.Scopes), All: in.All, Machines: names(in.Machines), Clusters: names(in.Clusters),
		Databases: names(in.Databases), Accounts: names(in.Accounts), DatabaseAccounts: names(in.DatabaseAccounts), Item: store.CleanText(in.Item, 200, false),
		Collection: store.CleanText(in.Collection, 200, false), Personal: in.Personal, Mode: strings.ToLower(strings.TrimSpace(in.Mode)), Days: in.Days}
	var kinds []string
	if w.Role != "" || len(w.Scopes) > 0 {
		kinds = append(kinds, store.WantRole)
	}
	if w.All || len(w.Machines)+len(w.Clusters)+len(w.Databases) > 0 {
		kinds = append(kinds, store.WantAccess)
	}
	if w.Item != "" || w.Collection != "" || w.Personal {
		kinds = append(kinds, store.WantVault)
	}
	if in.Directory {
		kinds = append(kinds, store.WantDirectory)
	}
	switch {
	case len(kinds) != 1:
		return w, badAsk("ask for one thing at a time: a role, access to machines, clusters and databases (or all), an item, a collection or personal of the vault, or directory")
	case w.Days < 0 || w.Days > maxAccessDays:
		return w, badAsk("days is at most %d", maxAccessDays)
	case kinds[0] != store.WantAccess && len(w.Accounts)+len(w.DatabaseAccounts) > 0:
		return w, badAsk("accounts go with machines, and database_accounts with databases")
	case kinds[0] != store.WantVault && w.Mode != "":
		return w, badAsk("mode goes with a vault item, a collection or personal")
	}
	w.Kind = kinds[0]
	return w, nil
}

func names(in []string) []string {
	var out []string
	for _, n := range in {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// until is when what w asks for ends if it is given at now; zero for no end.
func until(w store.AccessWant, now time.Time) time.Time {
	if w.Days == 0 {
		return time.Time{}
	}
	return now.Add(time.Duration(w.Days) * 24 * time.Hour).UTC().Truncate(time.Second)
}

// askerRole is the role of p, a person or an agent, and the scopes it gives within the role of the agent's person, who
// is answered too; before any access rule narrows them.
func (s *Server) askerRole(p store.Principal) (role string, scopes []string, person store.Account) {
	person, _ = s.Auth.Store.Account(p.User)
	if p.Agent == "" {
		return person.Role, store.RoleScopes(person.Role), person
	}
	a, ok := s.Auth.Store.Agent(p.Agent)
	if !ok {
		return "", nil, person
	}
	allowed := append(store.RoleScopes(person.Role), store.VaultScope)
	scopes = slices.DeleteFunc(slices.Clone(store.AgentScopes(a.Preset, a.Scopes)), func(sc string) bool { return !slices.Contains(allowed, sc) })
	return a.Preset, scopes, person
}

// hasRole refuses p what its role could not use, unless a role that could is asked for already: both may be asked for
// at once.
func (s *Server) hasRole(p store.Principal, scope, what string) error {
	role, scopes, _ := s.askerRole(p)
	if slices.Contains(scopes, scope) {
		return nil
	}
	now := s.Auth.now()
	for _, r := range s.Auth.Store.AccessRequests() {
		if r.AskedBy(p) && r.StateAt(now) == store.AccessOpen && r.Want.Kind == store.WantRole &&
			(slices.Contains(r.Want.Scopes, scope) || slices.Contains(store.PresetScopes(r.Want.Role), scope) || p.Agent == "" && slices.Contains(store.RoleScopes(r.Want.Role), scope)) {
			return nil
		}
	}
	return askRefused("role", "your role, %s, uses no %s: ask for a role that does first (%s gives %s)", role, what, cmp.Or(store.WeakestPreset(scope), "a custom agent"), scope)
}

// beyondPerson refuses an agent what its own person does not have: it never does more than they do.
func beyondPerson(person, format string, args ...any) error {
	return askRefused("person_lacks", "%s, and you never do more than your person does: %s asks for it first, on the console's Access requests page", fmt.Sprintf(format, args...), person)
}

// ---- a role

func cleanRole(s *Server, p store.Principal, w *store.AccessWant) error {
	role, _, person := s.askerRole(p)
	switch {
	case w.Days != 0:
		return badAsk("a role has no end: leave days out")
	case w.Role != "" && len(w.Scopes) > 0:
		return badAsk("ask for a role or, as a custom agent, for scopes")
	case p.Agent == "" && len(w.Scopes) > 0:
		return badAsk("a person asks for a role: %s", strings.Join(store.Roles, ", "))
	case p.Agent == "" && !store.ValidRole(w.Role):
		return badAsk("role is one of %s", strings.Join(store.Roles, ", "))
	case p.Agent == "":
		return nil
	case len(w.Scopes) > 0 && role != store.PresetCustom:
		return badAsk("only a custom agent asks for scopes; yours is the %s role: ask for a role, one of %s", role, strings.Join(store.Presets, ", "))
	case w.Role != "" && !store.ValidPreset(w.Role):
		return badAsk("role is one of %s", strings.Join(store.Presets, ", "))
	case w.Role != "" && !store.PresetWithin(w.Role, person.Role):
		return beyondPerson(person.Username, "%s's role is %s", person.Username, person.Role)
	}
	allowed := append(store.RoleScopes(person.Role), store.VaultScope)
	for _, sc := range w.Scopes {
		if !slices.Contains(store.PeopleScopes, sc) {
			return badAsk("%q is no scope of an agent: %s", store.CleanText(sc, 40, false), strings.Join(store.PeopleScopes, ", "))
		}
		if !slices.Contains(allowed, sc) {
			return beyondPerson(person.Username, "%s's role is %s", person.Username, person.Role)
		}
	}
	return nil
}

func holdsRole(s *Server, r store.AccessRequest) bool {
	if r.Agent() == "" {
		a, _ := s.Auth.Store.Account(r.Person)
		return store.RoleWithin(r.Want.Role, a.Role)
	}
	a, _ := s.Auth.Store.Agent(r.Agent())
	if len(r.Want.Scopes) > 0 {
		return a.Preset == store.PresetCustom && !slices.ContainsFunc(r.Want.Scopes, func(sc string) bool { return !slices.Contains(a.Scopes, sc) })
	}
	return a.Preset == r.Want.Role || store.PresetAtMost(r.Want.Role, a.Preset)
}

// agentRole is the preset and the scopes the agent that asked would have.
func agentRole(a store.Agent, w store.AccessWant) (preset string, scopes []string) {
	if w.Role != "" {
		return w.Role, nil
	}
	return store.PresetCustom, names(append(slices.Clone(a.Scopes), w.Scopes...))
}

func mayGiveRole(s *Server, p store.Principal, r store.AccessRequest) (store.AccessWant, error) {
	who := bridge.ActorOf(p, "")
	if r.Agent() == "" {
		return r.Want, s.Bridge.MayGivePerson(who, r.Person, r.Want.Role)
	}
	a, _ := s.Auth.Store.Agent(r.Agent())
	preset, scopes := agentRole(a, r.Want)
	return r.Want, s.Bridge.MayGiveAgent(who, r.Agent(), preset, scopes, nil)
}

func giveRole(ctx context.Context, s *Server, _ store.Principal, who bridge.Actor, r store.AccessRequest) error {
	if r.Agent() == "" {
		a, _ := s.Auth.Store.Account(r.Person)
		_, err := s.Bridge.UpdateUser(ctx, who, r.Person, bridge.UserChange{Role: &r.Want.Role, IfVersion: &a.Version})
		return err
	}
	a, _ := s.Auth.Store.Agent(r.Agent())
	preset, scopes := agentRole(a, r.Want)
	_, err := s.Bridge.UpdateAgent(ctx, who, r.Agent(), bridge.AgentUpdate{Preset: &preset, Scopes: scopes, IfVersion: &a.Version})
	return err
}

func failRole(s *Server, w http.ResponseWriter, r store.AccessRequest, err error) {
	if r.Agent() == "" {
		s.peopleError(w, err, "user.not_found")
		return
	}
	s.agentError(w, err, "agent.not_found")
}

// ---- machines, clusters and databases

func cleanReach(s *Server, p store.Principal, w *store.AccessWant) error {
	st := s.Auth.Store
	named := len(w.Machines) + len(w.Clusters) + len(w.Databases)
	switch {
	case w.All && named > 0:
		return badAsk("all is every machine, cluster and database: leave their names out, or all")
	case named > maxAccessNames:
		return badAsk("name at most %d machines, clusters and databases, or ask for all", maxAccessNames)
	case len(w.Accounts) > 0 && !w.All && len(w.Machines) == 0:
		return badAsk("accounts are the machines': name the machines")
	case len(w.DatabaseAccounts) > 0 && !w.All && len(w.Databases) == 0:
		return badAsk("database_accounts are the databases': name the databases")
	}
	for _, a := range w.Accounts {
		if !store.ValidMachineUser(a) {
			return badAsk("%q is not an account name", store.CleanText(a, 40, false))
		}
	}
	for _, a := range w.DatabaseAccounts {
		if !store.ValidDatabaseAccount(a) {
			return badAsk("%q is not a database account's name", store.CleanText(a, 40, false))
		}
	}
	if w.All || len(w.Machines)+len(w.Databases) > 0 {
		if err := s.hasRole(p, "machines:ssh", "machine and no database"); err != nil {
			return err
		}
	}
	if len(w.Clusters) > 0 {
		if err := s.hasRole(p, store.ClusterKubeScope, "cluster"); err != nil {
			return err
		}
	}
	for _, n := range w.Machines {
		if _, ok := st.Machine(n); !ok {
			return badAsk("no machine is called %s", store.CleanText(n, 60, false))
		}
	}
	for _, n := range w.Clusters {
		if _, ok := st.Cluster(n); !ok {
			return badAsk("no cluster is called %s%s", store.CleanText(n, 60, false), s.namesHint(p))
		}
	}
	for _, n := range w.Databases { // whether there is one is told only to who may use it, so not here
		if !store.DatabaseName.MatchString(n) {
			return badAsk("%q is no database's name", store.CleanText(n, 60, false))
		}
	}
	if p.Agent == "" || w.All { // all is all that the agent's person has
		return nil
	}
	person, ok := st.AccountPrincipal(p.User)
	if !ok {
		return store.ErrNotFound
	}
	reach, soon := st.Reach(person), s.Auth.now().Add(time.Minute)
	lacks := func(what, name string, r store.AccessRule) error {
		if r.ValidUntil = soon; reach.Gives(r) != nil {
			hint := ""
			if what != "machine" { // every machine is in the list there is
				hint = s.namesHint(p)
			}
			return beyondPerson(p.User, "%s has no access to %s %s, or not as these accounts%s", p.User, what, name, hint)
		}
		return nil
	}
	for _, n := range w.Machines {
		if err := lacks("machine", n, store.AccessRule{Machines: store.MachineSelector{Names: []string{n}}, Accounts: w.Accounts}); err != nil {
			return err
		}
	}
	for _, n := range w.Clusters {
		if err := lacks("cluster", n, store.AccessRule{Clusters: store.MachineSelector{Names: []string{n}}}); err != nil {
			return err
		}
	}
	for _, n := range w.Databases {
		if _, ok := st.Database(n); !ok { // as one that the person has no access to
			return beyondPerson(p.User, "%s has no access to database %s, or not as these accounts%s", p.User, n, s.namesHint(p))
		}
		if err := lacks("database", n, store.AccessRule{Databases: store.MachineSelector{Names: []string{n}}, DatabaseAccounts: w.DatabaseAccounts}); err != nil {
			return err
		}
	}
	return nil
}

// namesHint tells an agent, in a refusal of a name, where the clusters and databases it may ask for are named.
func (s *Server) namesHint(p store.Principal) string {
	switch a, ok := s.Auth.Store.Agent(p.Agent); {
	case !ok:
		return ""
	case a.Directory:
		return " (may_ask_for in list_machines names those there are to ask for)"
	}
	return " (ask with directory for the names of those there are to ask for)"
}

// ruleOf is the access rule that gives what r asks for from now on, named after who asked for what.
func (s *Server) ruleOf(r store.AccessRequest) store.AccessRule {
	w := r.Want
	rule := store.AccessRule{Name: s.Bridge.AccessRuleName(r), Description: r.Reason + " (access request " + r.ID + ")", Accounts: w.Accounts,
		DatabaseAccounts: w.DatabaseAccounts, ValidUntil: until(w, s.Auth.now()), Subjects: []store.Subject{{Kind: store.SubjectPerson, Name: r.Person}}}
	if r.Agent() != "" {
		rule.Subjects = []store.Subject{{Kind: store.SubjectAgent, Name: r.Agent()}}
	}
	if w.All {
		all := store.MachineSelector{All: true}
		rule.Machines, rule.Clusters, rule.Databases = all, all, all
		return rule
	}
	rule.Machines, rule.Clusters, rule.Databases = store.MachineSelector{Names: w.Machines}, store.MachineSelector{Names: w.Clusters}, store.MachineSelector{Names: w.Databases}
	return rule
}

func holdsReach(s *Server, r store.AccessRequest) bool {
	p, ok := s.Auth.Store.AccountPrincipal(r.Person)
	if r.Agent() != "" {
		p, ok = s.Auth.Store.AgentPrincipalAnyway(r.Agent())
	}
	return ok && s.Auth.Store.Reach(p).Gives(s.ruleOf(r)) == nil
}

// ownAccess is the access of the agent that asked, on its own page, with what r asks for added; false when that cannot
// say it (a cluster, a database, one account) and takes an access rule. What was there keeps its end, and what is asked
// for has the later one.
func (s *Server) ownAccess(r store.AccessRequest) (a store.Agent, access store.MachineAccess, forever []string, ok bool) {
	w, now := r.Want, s.Auth.now()
	if r.Agent() == "" || len(w.Clusters)+len(w.Databases)+len(w.Accounts)+len(w.DatabaseAccounts) > 0 {
		return a, access, nil, false
	}
	if a, ok = s.Auth.Store.Agent(r.Agent()); !ok {
		return a, access, nil, false
	}
	if w.All {
		return a, store.AllAccess(), nil, w.Days == 0
	}
	live := a.Live(now)
	if live.IsAll() {
		return a, access, nil, false
	}
	access = store.NamedAccess(append(slices.Clone(live.Machines), w.Machines...)...)
	access.MachineUntil = map[string]time.Time{}
	for _, m := range w.Machines {
		had, end := live.Until(m), until(w, now)
		switch {
		case end.IsZero():
			forever = append(forever, m)
		case !live.Names(m) || !had.IsZero() && end.After(had):
			access.MachineUntil[m] = end
		}
	}
	return a, store.KeepEnds(access, live, forever...), forever, true
}

func mayGiveReach(s *Server, p store.Principal, r store.AccessRequest) (store.AccessWant, error) {
	who := bridge.ActorOf(p, "")
	if a, access, _, ok := s.ownAccess(r); ok && s.Bridge.MayGiveAgent(who, a.Name, a.Preset, a.Scopes, &access) == nil {
		return r.Want, nil
	}
	return r.Want, s.SSH.MayGive(gateActor(who), s.ruleOf(r))
}

func giveReach(ctx context.Context, s *Server, _ store.Principal, who bridge.Actor, r store.AccessRequest) error {
	if a, access, forever, ok := s.ownAccess(r); ok && s.Bridge.MayGiveAgent(who, a.Name, a.Preset, a.Scopes, &access) == nil {
		_, err := s.Bridge.UpdateAgent(ctx, who, a.Name, bridge.AgentUpdate{Machines: &access, Forever: forever, IfVersion: &a.Version})
		return err
	}
	_, err := s.SSH.SaveAccessRule(ctx, gateActor(who), s.ruleOf(r), 0)
	return err
}

func failReach(s *Server, w http.ResponseWriter, _ store.AccessRequest, err error) {
	if _, _, known := gateProblem(err); known {
		s.gateError(w, err)
		return
	}
	s.agentError(w, err, "agent.not_found")
}

// ---- the vault

func cleanGrant(s *Server, p store.Principal, w *store.AccessWant) error {
	named := 0
	for _, is := range []bool{w.Item != "", w.Collection != "", w.Personal} {
		if is {
			named++
		}
	}
	w.Mode, w.Days = cmp.Or(w.Mode, vault.ModeUse), cmp.Or(w.Days, defaultGrantDays)
	switch {
	case p.Agent == "":
		return badAsk("the vault's items are shared with people in collections: ask whoever manages the collection; an agent asks for a grant here")
	case s.Vault == nil:
		return &AccessProblem{http.StatusServiceUnavailable, "vault.unavailable", vault.ErrState.Error()}
	case named != 1:
		return badAsk("ask for one of an item, a collection and personal")
	case !slices.Contains(vault.Modes, w.Mode):
		return badAsk("mode is one of %s", strings.Join(vault.Modes, ", "))
	}
	if err := s.hasRole(p, store.VaultScope, "secret of the vault"); err != nil || w.Item == "" {
		return err
	}
	switch id, err := s.Vault.AskedItem(p, w.Item); {
	case errors.Is(err, vault.ErrNotFound):
		return askRefused("person_lacks", "%q is not among the vault items you may ask for: list_secrets with directory lists them (may_ask_for), those %s sees", w.Item, p.User)
	case errors.Is(err, vault.ErrInput):
		return badAsk("%s", err)
	case err == nil:
		w.Item = id
	}
	return nil // a credential that opens no vault asks for the role that does (hasRole)
}

// grantOf is the vault grant r asks for, from now on.
func (s *Server) grantOf(r store.AccessRequest) vault.GrantInput {
	w := r.Want
	return vault.GrantInput{Agent: r.Agent(), ItemID: w.Item, CollectionID: w.Collection, Personal: w.Personal, Mode: w.Mode, Until: until(w, s.Auth.now())}
}

func holdsGrant(s *Server, r store.AccessRequest) bool {
	return s.Vault != nil && s.Vault.AgentHolds(s.grantOf(r))
}

func mayGiveGrant(s *Server, p store.Principal, r store.AccessRequest) (store.AccessWant, error) {
	if s.Vault == nil {
		return r.Want, vault.ErrState
	}
	g, err := s.Vault.MayGrant(p, s.grantOf(r))
	if err != nil {
		return s.wantAs(p, r), err
	}
	return byName(r.Want, g.Name), nil
}

// wantAs is what r asks for as p reads it: a vault item that was asked for by its id by its name, where p sees it.
func (s *Server) wantAs(p store.Principal, r store.AccessRequest) store.AccessWant {
	if r.Want.Kind != store.WantVault || s.Vault == nil {
		return r.Want
	}
	return byName(r.Want, s.Vault.AskedName(p, s.grantOf(r)))
}

// byName is w, a vault grant, with the name of what it is on in place of its id, for who is told it.
func byName(w store.AccessWant, name string) store.AccessWant {
	if name != "" && w.Item != "" {
		w.Item = name
	} else if name != "" && w.Collection != "" {
		w.Collection = name
	}
	return w
}

func giveGrant(ctx context.Context, s *Server, p store.Principal, who bridge.Actor, r store.AccessRequest) error {
	if s.Vault == nil {
		return vault.ErrState
	}
	g, err := s.Vault.MayGrant(p, s.grantOf(r)) // the id of what is asked for by name
	if err != nil {
		return err
	}
	_, err = s.Vault.CreateGrant(vault.WithRun(ctx, who.Run, who.Reason), p, who.Via, g.GrantInput)
	return err
}

func failGrant(_ *Server, w http.ResponseWriter, _ store.AccessRequest, err error) {
	vaultError(w, err)
}

// ---- the directory

func cleanDirectory(_ *Server, p store.Principal, w *store.AccessWant) error {
	switch {
	case p.Agent == "":
		return badAsk("the directory is an agent's: it names what its person has")
	case w.Days != 0:
		return badAsk("the directory has no end: leave days out")
	}
	return nil
}

func holdsDirectory(s *Server, r store.AccessRequest) bool {
	a, _ := s.Auth.Store.Agent(r.Agent())
	return a.Directory
}

func mayGiveDirectory(s *Server, p store.Principal, r store.AccessRequest) (store.AccessWant, error) {
	return r.Want, s.Bridge.MayShowAgent(bridge.ActorOf(p, ""), r.Agent())
}

func giveDirectory(ctx context.Context, s *Server, _ store.Principal, who bridge.Actor, r store.AccessRequest) error {
	show := true
	_, err := s.Bridge.UpdateAgent(ctx, who, r.Agent(), bridge.AgentUpdate{Directory: &show})
	return err
}

// ---- asking

// AskAccess keeps a request for access of p's, an agent or a person, as REST's POST /access-requests and MCP's
// request_access ask for it, and tells whoever may give it. again is whether the same was asked for already and is
// open: it is answered then, and nobody is told twice.
func (s *Server) AskAccess(ctx context.Context, p store.Principal, who bridge.Actor, in AccessAsk) (v AccessRequestView, again bool, err error) {
	if !p.ActsForPerson() {
		return v, false, &AccessProblem{http.StatusForbidden, "auth.scope", "a token of its own asks for no access; an agent or a person does"}
	}
	r := store.AccessRequest{Asker: p.Key(), Reason: store.CleanText(in.Reason, store.MaxReason, false), Run: who.Run, Person: p.User}
	if r.Want, err = wantOf(in); err != nil {
		return v, false, err
	}
	if r.Reason == "" {
		return v, false, badAsk("reason says in one line what you need it for: whoever gives it reads it")
	}
	kind := accessKinds[r.Want.Kind]
	if err := kind.clean(s, p, &r.Want); err != nil {
		return v, false, err
	}
	if err := s.Auth.Store.SignInTakes(p, r.Want); err != nil {
		return v, false, err
	}
	if kind.holds(s, r) {
		return v, false, askRefused("held", "you have this already")
	}
	r, again, err = s.Auth.Store.AskAccess(p, r, func(r store.AccessRequest) []store.AuditEntry {
		return []store.AuditEntry{accessEntry(who, r, "access_request", r.Created, "", r.Reason)}
	})
	if errors.Is(err, store.ErrNotFound) {
		return v, false, &AccessProblem{http.StatusUnauthorized, "auth.invalid", "the credential you ask with has ended"}
	}
	if err != nil {
		return v, false, err
	}
	if !again {
		to, want := s.accessGivers(r)
		told := r
		told.Want = want
		s.Bridge.AccessAsked(ctx, who, told, to)
	}
	return s.accessView(p, r), again, nil
}

// accessEntry is the operation log's entry of an access request. What is asked for in the vault, which may be in a
// person's own, is said without its name, and why without the words.
func accessEntry(who bridge.Actor, r store.AccessRequest, action string, at time.Time, more, reason string) store.AuditEntry {
	detail := r.AskerName + ": " + bridge.WantWords(i18n.EN, r.Want, false)
	if r.Want.Kind == store.WantVault {
		more, reason = "", ""
	}
	if more != "" {
		detail += "; " + more
	}
	return store.AuditEntry{Run: who.Run, Reason: reason, Time: at, Actor: who.Name, Via: who.Via, Action: action, Target: r.ID, Detail: detail}
}

// accessGivers are the people to tell of r: the agent's own person when they may give it, and else everyone who may;
// and what it asks for as they read it, a vault item by its name.
func (s *Server) accessGivers(r store.AccessRequest) (out []string, want store.AccessWant) {
	want = r.Want
	for _, a := range s.Auth.Store.Accounts() {
		p, ok := s.Auth.Store.AccountPrincipal(a.Username)
		if !ok || r.AskedBy(p) {
			continue
		}
		if r.Want.Kind == store.WantVault { // which nobody opens without a session of theirs
			var g vault.AskedGrant
			if ok = false; s.Vault != nil {
				g, ok = s.Vault.PersonMayGrant(a.Username, s.grantOf(r))
			}
			if ok {
				want = byName(r.Want, g.Name)
			}
		} else {
			_, err := s.mayGiveAccess(p, r)
			ok = err == nil
		}
		if ok && a.Username == r.Person {
			return []string{a.Username}, want
		}
		if ok {
			out = append(out, a.Username)
		}
	}
	return out, want
}

// ---- reading

var errOwnAccess = &AccessProblem{http.StatusForbidden, "access_request.own", "nobody grants or refuses what they asked for themselves, or what their own person asked for; somebody else does"}

// mayGiveAccess is what r asks for as p reads it, and why p may not give it; nil when p may. It is never the asker,
// nor an agent of the person who asked.
func (s *Server) mayGiveAccess(p store.Principal, r store.AccessRequest) (store.AccessWant, error) {
	if s.ownAccessRequest(p, r) {
		return s.wantAs(p, r), errOwnAccess
	}
	return accessKinds[r.Want.Kind].may(s, p, r)
}

func (s *Server) ownAccessRequest(p store.Principal, r store.AccessRequest) bool {
	return r.AskedBy(p) || r.Agent() == "" && p.User == r.Person
}

// accessState is the state of r as it is read: one that is open while the asker has what it asks for was given on its
// own page meanwhile.
func (s *Server) accessState(r store.AccessRequest) string {
	state := r.StateAt(s.Auth.now())
	if state == store.AccessOpen && accessKinds[r.Want.Kind].holds(s, r) {
		return store.AccessGranted
	}
	return state
}

func (s *Server) accessView(p store.Principal, r store.AccessRequest) AccessRequestView {
	want, err := s.mayGiveAccess(p, r)
	own := s.ownAccessRequest(p, r)
	v := AccessRequestView{ID: r.ID, URL: s.Bridge.AccessRequestURL(r.ID), AccessWant: r.Want, Summary: bridge.WantTitle(p.Lang, want, true), AskedBy: r.AskerName, Agent: r.Agent(),
		Person: r.Person, Reason: r.Reason, Run: r.Run, Created: r.Created, Expires: r.Expires, State: s.accessState(r), AnsweredBy: r.By, Note: r.Note, Own: r.AskedBy(p)}
	if !r.Answered.IsZero() {
		v.AnsweredAt = &r.Answered
	}
	if v.State != store.AccessOpen {
		return v
	}
	if r.Want.Kind == store.WantRole {
		if a, ok := s.Auth.Store.Agent(r.Agent()); ok {
			v.Current = a.Preset
		} else if a, ok := s.Auth.Store.Account(r.Person); ok {
			v.Current = a.Role
		}
	}
	v.MayGrant = err == nil
	v.MayRefuse = !own && (err == nil || p.Person() && p.User == r.Person)
	if v.MayRefuse && !v.MayGrant {
		v.Problem = err.Error()
	}
	return v
}

// readsAccess reports whether p reads r: who asked, the person whose agent asked, and whoever may give it.
func (s *Server) readsAccess(p store.Principal, r store.AccessRequest) bool {
	if r.AskedBy(p) || p.Person() && p.User == r.Person {
		return true
	}
	_, err := s.mayGiveAccess(p, r)
	return err == nil
}

// accessRequest is the request id, for whoever reads it.
func (s *Server) accessRequest(p store.Principal, id string) (store.AccessRequest, error) {
	r, ok := s.Auth.Store.AccessRequest(id)
	if !ok || !s.readsAccess(p, r) {
		return store.AccessRequest{}, errNoAccessRequest
	}
	return r, nil
}

// AccessRequest is the request id as p reads it. Nobody else learns of it.
func (s *Server) AccessRequest(p store.Principal, id string) (AccessRequestView, error) {
	r, err := s.accessRequest(p, id)
	if err != nil {
		return AccessRequestView{}, err
	}
	return s.accessView(p, r), nil
}

// openAccess are the open requests p may give what is asked for, for the overview.
func (s *Server) openAccess(p store.Principal) (out []store.AccessRequest) {
	for _, r := range s.Auth.Store.AccessRequests() {
		if s.accessState(r) != store.AccessOpen {
			continue
		}
		if want, err := s.mayGiveAccess(p, r); err == nil {
			r.Want = want
			out = append(out, r)
		}
	}
	return out
}

// ---- the routes

func (s *Server) askAccess(w http.ResponseWriter, r *http.Request, p store.Principal) {
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	var in AccessAsk
	if !readJSON(w, r, &in) {
		return
	}
	v, again, err := s.AskAccess(r.Context(), p, who, in)
	if err != nil {
		s.accessError(w, err)
		return
	}
	status := http.StatusCreated
	if again {
		status = http.StatusOK
	}
	writeJSON(w, status, v)
}

func (s *Server) getAccessRequest(w http.ResponseWriter, r *http.Request, p store.Principal) {
	v, err := s.AccessRequest(p, r.PathValue("id"))
	if err != nil {
		s.accessError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// listAccessRequests lists the requests p reads, the newest first: of one agent with agent=, in one state with state=.
func (s *Server) listAccessRequests(w http.ResponseWriter, r *http.Request, p store.Principal) {
	agent, state := r.URL.Query().Get("agent"), r.URL.Query().Get("state")
	out := []AccessRequestView{}
	for _, x := range s.Auth.Store.AccessRequests() {
		if agent != "" && x.Agent() != agent || !s.readsAccess(p, x) {
			continue
		}
		if v := s.accessView(p, x); state == "" || v.State == state {
			out = append(out, v)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_requests": out})
}

// ---- answering

// closedAccess is why r takes no answer: it has one, it expired, or its asker has meanwhile what it asks for.
func (s *Server) closedAccess(r store.AccessRequest) error {
	if err := r.Closed(s.Auth.now()); err != nil {
		return err
	}
	if s.accessState(r) != store.AccessOpen {
		return askRefused("closed", "%s has it already", r.AskerName)
	}
	return nil
}

// grantAccess gives what a request asks for, as p, and closes it. The operation that gives it checks p as it always
// does and records it as p's act, with the request in its reason; what it refuses is answered as its route answers
// it, and leaves the request open.
func (s *Server) grantAccess(w http.ResponseWriter, r *http.Request, p store.Principal) {
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	who.Recent = s.Auth.Recent(p, 0)
	s.accessAnswer.Lock() // two who grant at once give it once
	defer s.accessAnswer.Unlock()
	x, err := s.accessRequest(p, r.PathValue("id"))
	if err == nil && s.ownAccessRequest(p, x) {
		err = errOwnAccess
	}
	if err == nil {
		err = s.closedAccess(x)
	}
	if err != nil {
		s.accessError(w, err)
		return
	}
	as, why := who, "access request "+x.ID
	if who.Reason != "" {
		why += ": " + who.Reason
	}
	as.Reason = store.CleanReason(why)
	kind := accessKinds[x.Want.Kind]
	if err := kind.give(r.Context(), s, p, as, x); err != nil {
		kind.fail(s, w, x, err)
		return
	}
	s.answerAccess(w, r, p, who, x, store.AccessGranted, "", func(x store.AccessRequest) []store.AuditEntry {
		return []store.AuditEntry{accessEntry(who, x, "access_request_grant", x.Answered, "", who.Reason)}
	})
}

// refuseAccess ends a request without giving anything, for whoever may give it and the person whose agent asked.
func (s *Server) refuseAccess(w http.ResponseWriter, r *http.Request, p store.Principal) {
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	s.accessAnswer.Lock()
	defer s.accessAnswer.Unlock()
	x, err := s.accessRequest(p, r.PathValue("id"))
	if err == nil && s.ownAccessRequest(p, x) {
		err = errOwnAccess
	}
	if err == nil {
		err = s.closedAccess(x)
	}
	if err != nil {
		s.accessError(w, err)
		return
	}
	note := store.CleanText(in.Note, store.MaxReason, false)
	s.answerAccess(w, r, p, who, x, store.AccessRefused, note, func(x store.AccessRequest) []store.AuditEntry {
		return []store.AuditEntry{accessEntry(who, x, "access_request_refuse", x.Answered, note, who.Reason)}
	})
}

// withdrawAccess ends a request for who asked.
func (s *Server) withdrawAccess(w http.ResponseWriter, r *http.Request, p store.Principal) {
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	s.accessAnswer.Lock()
	defer s.accessAnswer.Unlock()
	x, err := s.accessRequest(p, r.PathValue("id"))
	if err == nil && !x.AskedBy(p) {
		err = &AccessProblem{http.StatusForbidden, "access_request.own", "only who asked withdraws a request; refuse it instead"}
	}
	if err != nil {
		s.accessError(w, err)
		return
	}
	s.answerAccess(w, r, p, who, x, store.AccessWithdrawn, "", func(x store.AccessRequest) []store.AuditEntry {
		return []store.AuditEntry{accessEntry(who, x, "access_request_withdraw", x.Answered, "", who.Reason)}
	})
}

func (s *Server) answerAccess(w http.ResponseWriter, r *http.Request, p store.Principal, who bridge.Actor, x store.AccessRequest, state, note string,
	record func(store.AccessRequest) []store.AuditEntry) {
	x, err := s.Auth.Store.AnswerAccess(x.ID, p, state, note, record)
	if err != nil {
		s.accessError(w, err)
		return
	}
	s.Bridge.AccessAnswered(r.Context(), who, x)
	writeJSON(w, http.StatusOK, s.accessView(p, x))
}
