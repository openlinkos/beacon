package web

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// The access pages, one kind of thing each: people (each with a page of their own, and the invitations
// and reset links not used yet), agents (each with its tokens, OAuth sign-ins and SSH keys), tokens of
// their own (service tokens, and tokens no agent holds; never an agent's, never a probe's, host's or
// heartbeat's reporting token, which belong to the probe location or monitor they report for) and one's
// own account with one's own SSH keys. Values are in people's words, with the codes beside them.

type wsPersonRow struct {
	Username     string `json:"username"`
	DisplayName  string `json:"displayName"`
	Role         string `json:"role"`
	RoleLabel    string `json:"roleLabel"`
	RoleHelp     string `json:"roleHelp"`
	FeishuOpenID string `json:"feishuOpenId,omitempty"`
	Disabled     bool   `json:"disabled"`
	LastSignIn   string `json:"lastSignIn"`
	Created      string `json:"created,omitempty"`
	CreatedBy    string `json:"createdBy,omitempty"`
	Agents       int    `json:"agents"`
	Self         bool   `json:"self"`
}

type wsLinkRow struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	KindLabel string `json:"kindLabel"`
	For       string `json:"for"`
	Note      string `json:"note,omitempty"`
	CreatedBy string `json:"createdBy,omitempty"`
	Expires   string `json:"expires"`
}

func (s *Server) personRow(a store.Account, agents int, v *viewer) wsPersonRow {
	return wsPersonRow{
		Username:     a.Username,
		DisplayName:  a.DisplayName,
		Role:         a.Role,
		RoleLabel:    s.roleName(a.Role),
		RoleHelp:     s.roleHelp(a.Role),
		FeishuOpenID: a.FeishuOpenID,
		Disabled:     a.Disabled,
		LastSignIn:   s.clockOr(a.LastSignIn, s.t("Never")),
		Created:      s.clockOr(a.Created, ""),
		CreatedBy:    a.CreatedBy,
		Agents:       agents,
		Self:         v.person() && v.Account.Username == a.Username,
	}
}

// clockOr is t on the console's clock, or none when t is zero.
func (s *Server) clockOr(t time.Time, none string) string {
	if t.IsZero() {
		return none
	}
	return s.clock(t)
}

func (s *Server) linkRow(l bridge.LinkView) wsLinkRow {
	row := wsLinkRow{ID: l.ID, Kind: l.Kind, KindLabel: l.Kind, For: l.User, Note: l.Note, CreatedBy: l.CreatedBy, Expires: s.clock(l.Expires)}
	switch l.Kind {
	case store.LinkInvite:
		row.KindLabel, row.For = s.t("Invitation"), s.t("New person (%s)", s.roleName(l.Role))
	case store.LinkReset:
		row.KindLabel = s.t("Password reset")
		if a, ok := s.Store.Account(l.User); ok && a.DisplayName != "" && a.DisplayName != a.Username {
			row.For = a.DisplayName + " (" + a.Username + ")"
		}
	}
	return row
}

// workspaceMembers lists the people and the invitations and reset links not used yet. Someone who does
// not manage people sees only themselves.
func (s *Server) workspaceMembers(w http.ResponseWriter, _ *http.Request, v *viewer) {
	people := []wsPersonRow{}
	links := []wsLinkRow{}
	if v.owner() {
		users, invitations, err := s.Bridge.Users(v.actor())
		if err == nil {
			for _, u := range users {
				a := store.Account{Username: u.Username, DisplayName: u.DisplayName, Role: u.Role, FeishuOpenID: u.FeishuOpenID,
					Disabled: u.Disabled, LastSignIn: u.LastSignIn, Created: u.Created, CreatedBy: u.CreatedBy}
				people = append(people, s.personRow(a, len(u.Agents), v))
			}
			for _, l := range invitations {
				links = append(links, s.linkRow(l))
			}
		}
		if resets, err := s.Bridge.ResetLinks(v.actor()); err == nil {
			for _, l := range resets {
				links = append(links, s.linkRow(l))
			}
		}
	} else if v.person() {
		people = append(people, s.personRow(*v.Account, len(s.Store.Agents(v.Account.Username)), v))
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"isOwner": v.owner(),
		"people":  people,
		"links":   links,
		"roles":   s.roleOptions("oncall"),
	})
}

// workspaceMember is one person's page: their account, their agents and the reset links of theirs not
// used yet. An owner opens anyone's; anyone else only their own.
func (s *Server) workspaceMember(w http.ResponseWriter, r *http.Request, v *viewer) {
	name := r.PathValue("name")
	a, ok := s.Store.Account(name)
	if !ok || (!v.owner() && (!v.person() || v.Account.Username != name)) {
		workspaceError(w, http.StatusNotFound, "user.not_found", "no such person")
		return
	}
	agents := []wsAgentRow{}
	if list, err := s.Bridge.Agents(v.actor(), name); err == nil {
		activity := s.agentActivity()
		for _, ag := range list {
			agents = append(agents, s.agentRow(ag, activity[ag.Name]))
		}
	}
	links := []wsLinkRow{}
	if v.owner() {
		if resets, err := s.Bridge.ResetLinks(v.actor()); err == nil {
			for _, l := range resets {
				if l.User == name {
					links = append(links, s.linkRow(l))
				}
			}
		}
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"isOwner": v.owner(),
		"person":  s.personRow(a, len(agents), v),
		"agents":  agents,
		"links":   links,
		"roles":   s.roleOptions(a.Role),
	})
}

type wsAgentRow struct {
	Name          string   `json:"name"`
	Owner         string   `json:"owner"`
	OwnerName     string   `json:"ownerName"`
	Actor         string   `json:"actor"`
	Preset        string   `json:"preset"`
	PresetLabel   string   `json:"presetLabel"`
	Does          string   `json:"does"`
	Scopes        []string `json:"scopes"`
	Wanted        []string `json:"wanted"`
	MachineAccess string   `json:"machineAccess"` // all or named
	Machines      []string `json:"machines"`
	MachinesText  string   `json:"machinesText"`
	Connects      string   `json:"connects"`
	LastActive    string   `json:"lastActive"`
	Created       string   `json:"created"`
	CreatedBy     string   `json:"createdBy,omitempty"`
}

// countText says how many of a thing there are: one and many have their own words.
func countText(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// connectsText says how an agent connects: its tokens, OAuth sign-ins and SSH keys, in words.
func (s *Server) connectsText(a bridge.AgentView) string {
	var parts []string
	if n := len(a.Tokens); n > 0 {
		parts = append(parts, countText(n, s.t("1 token"), s.t("%d tokens", n)))
	}
	if n := len(a.Grants); n > 0 {
		parts = append(parts, countText(n, s.t("1 OAuth sign-in"), s.t("%d OAuth sign-ins", n)))
	}
	if n := len(a.SSHKeys); n > 0 {
		parts = append(parts, countText(n, s.t("1 SSH key"), s.t("%d SSH keys", n)))
	}
	if len(parts) == 0 {
		return s.t("Not connected yet")
	}
	return strings.Join(parts, " · ")
}

// agentActivity is when each agent last opened a session on a machine, from the newest sessions.
func (s *Server) agentActivity() map[string]time.Time {
	out := map[string]time.Time{}
	for _, r := range s.Store.Sessions(500, func(r store.SessionRecord) bool { return strings.HasPrefix(r.Principal, "agent:") }) {
		name := strings.TrimPrefix(r.Principal, "agent:")
		if r.Started.After(out[name]) {
			out[name] = r.Started
		}
	}
	return out
}

func (s *Server) agentRow(a bridge.AgentView, lastSession time.Time) wsAgentRow {
	access := "named"
	if a.Access == store.AccessAll {
		access = "all"
	}
	last := lastSession
	for _, g := range a.Grants {
		if g.LastUsed.After(last) {
			last = g.LastUsed
		}
	}
	for _, t := range a.Tokens {
		if t.Renewed.After(last) {
			last = t.Renewed
		}
	}
	owner := a.Owner
	if acc, ok := s.Store.Account(a.Owner); ok && acc.DisplayName != "" {
		owner = acc.DisplayName
	}
	machines := a.Machines
	if machines == nil {
		machines = []string{}
	}
	scopes := activeAgentScopes(a.Scopes)
	return wsAgentRow{
		Name:          a.Name,
		Owner:         a.Owner,
		OwnerName:     owner,
		Actor:         a.Actor,
		Preset:        a.Preset,
		PresetLabel:   s.presetName(a.Preset),
		Does:          s.scopePurpose(scopes),
		Scopes:        append([]string{}, scopes...),
		Wanted:        append([]string{}, activeAgentScopes(a.Wanted)...),
		MachineAccess: access,
		Machines:      machines,
		MachinesText:  s.accessText(a.MachineAccess()),
		Connects:      s.connectsText(a),
		LastActive:    s.clockOr(last, ""),
		Created:       s.clock(a.Created),
		CreatedBy:     a.CreatedBy,
	}
}

// ownerChoices are the people an owner may make an agent for, the viewer selected.
func (s *Server) ownerChoices(v *viewer) []option {
	out := []option{}
	if !v.owner() {
		return out
	}
	for _, a := range s.Store.Accounts() {
		if a.Disabled {
			continue
		}
		label := a.Username
		if a.DisplayName != "" && a.DisplayName != a.Username {
			label = a.DisplayName + " (" + a.Username + ")"
		}
		out = append(out, option{Value: a.Username, Label: label, Selected: v.person() && a.Username == v.Account.Username})
	}
	return out
}

// agentFormOptions are the choices the agent forms offer the viewer: presets within role (and custom for
// an owner who is a person), the machines the viewer may give, the token lifetimes and the owners.
func (s *Server) agentFormOptions(v *viewer, role, preset string) map[string]any {
	presets := s.presetOptions(role, preset)
	canCustom := v.owner() && v.person()
	if canCustom {
		presets = s.withCustom(presets, preset)
	}
	machines := []option{}
	for _, m := range s.Store.Machines() {
		switch {
		case m.Critical && v.owner():
			machines = append(machines, option{Value: m.Name, Label: s.t("%s (core)", m.Name)})
		case !m.Critical && v.Principal.Covers(m.Name):
			machines = append(machines, option{Value: m.Name, Label: m.Name})
		}
	}
	return map[string]any{
		"canCreate": v.person() || v.owner(),
		"canCustom": canCustom,
		"presets":   presets,
		"scopes":    s.scopeOptions(nil),
		"expiries":  s.expiryOptions(),
		"machines":  machines,
		"owners":    s.ownerChoices(v),
	}
}

// workspaceAgents lists the agents the viewer manages (an owner: everyone's, or one person's with
// ?owner=), and what the form to make one offers.
func (s *Server) workspaceAgents(w http.ResponseWriter, r *http.Request, v *viewer) {
	owner := ""
	if v.owner() {
		owner = r.URL.Query().Get("owner")
	}
	rows := []wsAgentRow{}
	if list, err := s.Bridge.Agents(v.actor(), owner); err == nil {
		activity := s.agentActivity()
		for _, a := range list {
			rows = append(rows, s.agentRow(a, activity[a.Name]))
		}
	}
	role := ""
	if v.person() {
		role = v.Account.Role
	}
	out := s.agentFormOptions(v, role, "")
	out["agents"] = rows
	out["owner"] = owner
	out["showOwner"] = v.owner()
	workspaceJSON(w, http.StatusOK, out)
}

// scopeWords name what each scope that writes, or reads more than the status, lets its holder do, in the
// order scopePurpose lists them.
func (s *Server) scopeWords() []struct{ scope, word string } {
	return []struct{ scope, word string }{
		{"machines:ssh", s.t("SSH")},
		{"alerts:write", s.t("alerts")},
		{"maintenance:write", s.t("maintenance")},
		{"machines:write", s.t("machine management")},
		{"config:write", s.t("configuration")},
		{"accounts:write", s.t("people")},
		{"secrets:use", s.t("credentials")},
		{"alerts:report", s.t("run reports")},
		{"alerts:send", s.t("sending alerts")},
		{"metrics:read", s.t("reading metrics")},
		{"changes:write", s.t("reporting changes")},
		{"probe:write", s.t("probe results")},
		{"host:write", s.t("host metrics")},
		{"heartbeat:write", s.t("heartbeats")},
		{"sessions:read", s.t("session recordings")},
		{"incidents:write", s.t("incident records")},
		{"status:read", s.t("reading status")},
	}
}

// scopeWord names one scope in a few words, or gives the scope back when it has none.
func (s *Server) scopeWord(scope string) string {
	for _, w := range s.scopeWords() {
		if w.scope == scope {
			return w.word
		}
	}
	return scope
}

// scopePurpose says in a few words what scopes let their holder do.
func (s *Server) scopePurpose(scopes []string) string {
	var parts []string
	for _, w := range s.scopeWords() {
		if w.scope == "sessions:read" || w.scope == "incidents:write" || w.scope == "status:read" {
			continue // reading is what every scope gives; these name a permission on its own
		}
		if slices.Contains(scopes, w.scope) {
			parts = append(parts, w.word)
		}
	}
	if len(parts) == 0 {
		if len(scopes) == 0 {
			return s.t("Nothing")
		}
		return s.t("Read only")
	}
	text := parts[0]
	for i := 1; i < len(parts); i++ {
		if i == len(parts)-1 {
			text = s.t("%s and %s", text, parts[i])
		} else {
			text = s.t("%s, %s", text, parts[i])
		}
	}
	return s.spaced(upperFirst(text))
}

func upperFirst(text string) string {
	r, n := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(r)) + text[n:]
}

var latinHan = regexp.MustCompile(`([A-Za-z0-9])(\p{Han})|(\p{Han})([A-Za-z0-9])`)

// spaced puts a space between Latin letters or digits and Chinese characters next to each other, as the
// Chinese catalogue writes them.
func (s *Server) spaced(text string) string {
	if s.Lang != i18n.ZH {
		return text
	}
	for {
		next := latinHan.ReplaceAllString(text, "$1$3 $2$4")
		if next == text {
			return text
		}
		text = next
	}
}

type wsAgentToken struct {
	Name    string `json:"name"`
	Created string `json:"created"`
	Expires string `json:"expires"`
	Renewed string `json:"renewed,omitempty"`
	Expired bool   `json:"expired"`
}

type wsAgentGrant struct {
	ID       string `json:"id"`
	Client   string `json:"client"`
	Allowed  string `json:"allowed"`
	Created  string `json:"created"`
	LastUsed string `json:"lastUsed,omitempty"`
	Expires  string `json:"expires"`
}

type wsAgentKey struct {
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment,omitempty"`
	Added       string `json:"added,omitempty"`
}

func (s *Server) workspaceAgentDetail(w http.ResponseWriter, r *http.Request, v *viewer) {
	a, err := s.Bridge.Agent(v.actor(), r.PathValue("name"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "agent.not_found", err.Error())
		return
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
		return
	case err != nil:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	now := s.now()
	tokens := []wsAgentToken{}
	for _, t := range a.Tokens {
		tokens = append(tokens, wsAgentToken{Name: t.Name, Created: s.clock(t.Created), Expires: s.clock(t.Expires),
			Renewed: s.clockOr(t.Renewed, ""), Expired: !now.Before(t.Expires)})
	}
	grants := []wsAgentGrant{}
	for _, g := range a.Grants {
		grants = append(grants, wsAgentGrant{ID: g.ID, Client: g.Client, Allowed: s.presetName(g.Preset) + " · " + s.accessText(g.MachineAccess()),
			Created: s.clock(g.Created), LastUsed: s.clockOr(g.LastUsed, ""), Expires: s.clock(g.Expires)})
	}
	keys := []wsAgentKey{}
	for _, k := range a.SSHKeys {
		keys = append(keys, wsAgentKey{Fingerprint: k.Fingerprint, Comment: k.Comment, Added: s.clockOr(k.Added, "")})
	}
	role := ""
	if owner, ok := s.Store.Account(a.Owner); ok {
		role = owner.Role
	}
	out := s.agentFormOptions(v, role, a.Preset)
	if v.owner() && v.person() {
		out["scopes"] = s.scopeOptions(a.Wanted)
	}
	out["agent"] = s.agentRow(a, s.agentActivity()[a.Name])
	out["tokens"] = tokens
	out["grants"] = grants
	out["keys"] = keys
	out["sshConfig"] = s.Bridge.SSHConfig(a.Name)
	out["claudeCmd"], out["codexCmd"] = mcpCommands(s.publicBaseURL(r) + "/mcp")
	workspaceJSON(w, http.StatusOK, out)
}

// mcpCommands are the commands that add Beacon at mcpURL to Claude Code (for every project of the
// person's) and to Codex: the same on the landing page, the MCP page and an agent's page, and in the
// docs. Both sign in through the browser on first use.
func mcpCommands(mcpURL string) (claude, codex string) {
	return "claude mcp add --transport http --scope user beacon " + mcpURL, "codex mcp add beacon --url " + mcpURL
}

type wsTokenRow struct {
	Name       string   `json:"name"`
	Purpose    string   `json:"purpose"`
	Scopes     []string `json:"scopes"`
	Machines   string   `json:"machines,omitempty"`
	CreatedBy  string   `json:"createdBy,omitempty"`
	Created    string   `json:"created"`
	Expires    string   `json:"expires"`
	Expired    bool     `json:"expired"`
	Self       bool     `json:"self"`
	Service    bool     `json:"service"` // a service's token (sends alerts, reads metrics, reports changes), not a person's
	CanRevoke  bool     `json:"canRevoke"`
	CanConvert bool     `json:"canConvert"`
	RevokeCmd  string   `json:"revokeCmd"` // the command that revokes it on the host, for one the console does not
	Presets    []option `json:"presets,omitempty"`
}

// enrolment reports whether t is a probe's, a host's or a heartbeat's write credential. Those are made,
// rotated and listed with the probe location or the monitor they write for, never among the tokens.
func enrolment(t store.Token) bool {
	return t.Subject != "" || slices.ContainsFunc(store.SubjectScopes, t.Has)
}

// convertPresets are the presets turning t into an agent may choose: its own scopes (custom) and every
// preset no wider than them, its closest selected. Converting never widens a token.
func (s *Server) convertPresets(t store.Token) []option {
	closest := store.ClosestPreset(t.Scopes)
	out := []option{{Value: store.PresetCustom, Label: s.t("Keep its own permissions (custom access)"), Selected: closest == store.PresetCustom}}
	for _, p := range store.Presets {
		if slices.ContainsFunc(store.PresetScopes(p), func(sc string) bool { return !t.Has(sc) }) {
			continue
		}
		out = append(out, option{Value: p, Label: s.presetName(p), Selected: p == closest})
	}
	return out
}

// workspaceTokens lists the tokens of their own, in two kinds: service tokens (alert senders, metrics
// readers, change senders), made and revoked at the host's command line, and tokens with only people's
// scopes that no agent holds, which no role limits until each becomes an agent of a person. Agents'
// tokens are on their agents' pages; probes', hosts' and heartbeats' reporting tokens stay out of this
// list and its data.
func (s *Server) workspaceTokens(w http.ResponseWriter, _ *http.Request, v *viewer) {
	all := s.Store.Tokens()
	sort.SliceStable(all, func(i, j int) bool { return all[i].Created.After(all[j].Created) })
	now := s.now()
	rows := []wsTokenRow{}
	for _, t := range all {
		if t.Agent != "" || enrolment(t) {
			continue
		}
		row := wsTokenRow{Name: t.Name, Purpose: s.scopePurpose(t.Scopes), Scopes: append([]string{}, t.Scopes...), CreatedBy: t.CreatedBy,
			Created: s.clock(t.Created), Expires: s.clock(t.Expires), Expired: !now.Before(t.Expires), Self: v.Token != nil && t.Name == v.Token.Name,
			Service: !store.Legacy(t), CanRevoke: bridge.Revocable(t) && v.has("machines:write"), CanConvert: store.Legacy(t) && v.owner(),
			RevokeCmd: "beacon token revoke " + t.Name}
		if t.Has("machines:ssh") || t.Has("machines:write") {
			row.Machines = s.accessText(t.Live(now))
		}
		if row.CanConvert {
			row.Presets = s.convertPresets(t)
		}
		rows = append(rows, row)
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"tokens": rows,
		"owners": s.ownerChoices(v),
	})
}

// workspaceAccount is the viewer's own account: a person's profile and SSH keys, or the token a
// sign-in used.
func (s *Server) workspaceAccount(w http.ResponseWriter, _ *http.Request, v *viewer) {
	if !v.person() {
		out := map[string]any{"person": false, "token": v.name(), "does": s.scopePurpose(v.Principal.Scopes)}
		if v.Token != nil {
			out["expires"] = s.clock(v.Token.Expires)
		}
		workspaceJSON(w, http.StatusOK, out)
		return
	}
	a := v.Account
	keys := []wsAgentKey{}
	if list, err := s.Bridge.SSHKeys(v.actor(), ""); err == nil {
		for _, k := range list {
			keys = append(keys, wsAgentKey{Fingerprint: k.Fingerprint, Comment: k.Comment, Added: s.clockOr(k.Added, "")})
		}
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"person":      true,
		"username":    a.Username,
		"displayName": a.DisplayName,
		"role":        a.Role,
		"roleLabel":   s.roleName(a.Role),
		"roleHelp":    s.roleHelp(a.Role),
		"created":     s.clock(a.Created),
		"lastSignIn":  s.clockOr(a.LastSignIn, s.t("Never")),
		"keys":        keys,
		"canAddKey":   s.SSH != nil && v.has("machines:ssh"),
		"agents":      len(s.Store.Agents(a.Username)),
	})
}

func (s *Server) workspaceUpdateProfile(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.person() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "person sign-in required")
		return
	}
	var in struct {
		DisplayName string `json:"displayName"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	u, err := s.Bridge.UpdateProfile(r.Context(), v.actor(), in.DisplayName)
	if err != nil {
		workspaceError(w, http.StatusBadRequest, "bad_input", s.accountProblem("", err))
		return
	}
	workspaceJSON(w, http.StatusOK, u)
}

func (s *Server) workspaceChangePassword(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.person() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "person sign-in required")
		return
	}
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	if err := s.Bridge.ChangePassword(r.Context(), v.actor(), in.Current, in.New, v.ID); err != nil {
		workspaceError(w, http.StatusBadRequest, "bad_input", s.accountProblem("", err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) workspaceInviteUser(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Role string `json:"role"`
		Note string `json:"note"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	l, err := s.Bridge.Invite(r.Context(), v.actor(), in.Role, in.Note)
	if err != nil {
		s.workspacePeopleError(w, err)
		return
	}
	workspaceJSON(w, http.StatusCreated, l)
}

func (s *Server) workspaceUpdateUser(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in bridge.UserChange
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	u, err := s.Bridge.UpdateUser(r.Context(), v.actor(), r.PathValue("name"), in)
	if err != nil {
		s.workspacePeopleError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, u)
}

func (s *Server) workspaceResetUser(w http.ResponseWriter, r *http.Request, v *viewer) {
	l, err := s.Bridge.ResetLink(r.Context(), v.actor(), r.PathValue("name"))
	if err != nil {
		s.workspacePeopleError(w, err)
		return
	}
	workspaceJSON(w, http.StatusCreated, l)
}

func (s *Server) workspaceWithdrawLink(w http.ResponseWriter, r *http.Request, v *viewer) {
	l, err := s.Bridge.WithdrawLink(r.Context(), v.actor(), r.PathValue("id"))
	if err != nil {
		s.workspacePeopleError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, l)
}

func (s *Server) workspacePeopleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	case errors.Is(err, store.ErrLastOwner):
		workspaceError(w, http.StatusConflict, "user.last_owner", s.accountProblem("", err))
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceCreateAgent(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Name          string    `json:"name"`
		Owner         string    `json:"owner"`
		Preset        string    `json:"preset"`
		Scopes        []string  `json:"scopes"`
		MachineAccess *string   `json:"machine_access"`
		Machines      *[]string `json:"machines"`
		Expires       string    `json:"expires"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	var ttl time.Duration
	if strings.TrimSpace(in.Expires) != "" {
		d, err := ctl.ParseTTL(strings.TrimSpace(in.Expires))
		if err != nil {
			workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		ttl = d
	}
	machines, err := bridge.MachineChoice(in.MachineAccess, in.Machines)
	if err != nil {
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	agIn := bridge.AgentInput{
		Name:   strings.TrimSpace(in.Name),
		Owner:  strings.TrimSpace(in.Owner),
		Preset: strings.TrimSpace(in.Preset),
		TTL:    ttl,
	}
	if machines != nil {
		agIn.Machines = *machines
	}
	if agIn.Preset == store.PresetCustom {
		agIn.Scopes = in.Scopes
		if agIn.Scopes == nil {
			agIn.Scopes = []string{}
		}
	}
	out, err := s.Bridge.CreateAgent(r.Context(), v.actor(), agIn)
	switch {
	case err == nil:
		tokName, tokExp := "", ""
		if out.Token != nil {
			tokName = out.Token.Name
			tokExp = s.clock(out.Token.Expires)
		}
		workspaceJSON(w, http.StatusCreated, map[string]any{
			"agent":         s.agentRow(out.Agent, time.Time{}),
			"name":          tokName,
			"token":         out.Secret,
			"token_expires": tokExp,
			"expires":       tokExp,
		})
	case errors.Is(err, store.ErrExists):
		workspaceError(w, http.StatusConflict, "agent.exists", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceUpdateAgent(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Preset        *string   `json:"preset"`
		Scopes        []string  `json:"scopes"`
		MachineAccess *string   `json:"machine_access"`
		Machines      *[]string `json:"machines"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	machines, err := bridge.MachineChoice(in.MachineAccess, in.Machines)
	if err != nil {
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	ag, err := s.Bridge.UpdateAgent(r.Context(), v.actor(), r.PathValue("name"), bridge.AgentUpdate{
		Preset:   in.Preset,
		Scopes:   in.Scopes,
		Machines: machines,
	})
	switch {
	case err == nil:
		workspaceJSON(w, http.StatusOK, s.agentRow(ag, time.Time{}))
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "agent.not_found", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceDeleteAgent(w http.ResponseWriter, r *http.Request, v *viewer) {
	err := s.Bridge.DeleteAgent(r.Context(), v.actor(), r.PathValue("name"))
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "agent.not_found", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceIssueAgentToken(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Expires string `json:"expires"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	exp := strings.TrimSpace(in.Expires)
	if exp == "" {
		exp = "365d"
	}
	ttl, err := ctl.ParseTTL(exp)
	if err != nil {
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	out, err := s.Bridge.NewAgentToken(r.Context(), v.actor(), r.PathValue("name"), ttl)
	switch {
	case err == nil:
		tokName, tokExp := "", ""
		if out.Token != nil {
			tokName = out.Token.Name
			tokExp = s.clock(out.Token.Expires)
		}
		workspaceJSON(w, http.StatusCreated, map[string]any{
			"name":    tokName,
			"token":   out.Secret,
			"expires": tokExp,
		})
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "agent.not_found", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceRevokeAgentGrant(w http.ResponseWriter, r *http.Request, v *viewer) {
	err := s.Bridge.RevokeGrant(r.Context(), v.actor(), r.PathValue("id"))
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

// workspaceRevokeAgentToken ends one of an agent's tokens; whoever manages the agent may.
func (s *Server) workspaceRevokeAgentToken(w http.ResponseWriter, r *http.Request, v *viewer) {
	a, err := s.Bridge.Agent(v.actor(), r.PathValue("name"))
	if err == nil && !slices.ContainsFunc(a.Tokens, func(t bridge.AgentTokenView) bool { return t.Name == r.PathValue("token") }) {
		err = store.ErrNotFound
	}
	if err == nil {
		err = s.Bridge.RevokeAgentToken(r.Context(), v.actor(), r.PathValue("token"))
	}
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "token.not_found", "no such token of this agent")
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "token.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceEnrollNode(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Kind    string `json:"kind"`
		Subject string `json:"subject"`
		Rotate  bool   `json:"rotate"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	out, err := s.Bridge.EnrollNode(r.Context(), v.actor(), in.Kind, in.Subject, in.Rotate)
	switch {
	case err == nil:
		workspaceJSON(w, http.StatusCreated, map[string]any{
			"name":    out.Token.Name,
			"token":   out.Secret,
			"kind":    in.Kind,
			"subject": in.Subject,
			"expires": s.clock(out.Token.Expires),
		})
	case errors.Is(err, store.ErrExists):
		workspaceError(w, http.StatusConflict, "enroll.exists", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceClaimToken(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Owner  string `json:"owner"`
		Agent  string `json:"agent"`
		Preset string `json:"preset"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	ag, err := s.Bridge.ClaimToken(r.Context(), v.actor(), r.PathValue("name"), in.Owner, strings.TrimSpace(in.Agent), in.Preset)
	switch {
	case err == nil:
		workspaceJSON(w, http.StatusOK, s.agentRow(ag, time.Time{}))
	case errors.Is(err, store.ErrExists):
		workspaceError(w, http.StatusConflict, "agent.exists", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceRevokeToken(w http.ResponseWriter, r *http.Request, v *viewer) {
	name := r.PathValue("name")
	err := s.Bridge.RevokeToken(r.Context(), v.actor(), name)
	if errors.Is(err, bridge.ErrForbidden) {
		// Also permit revoking an agent's token by its owner via RevokeAgentToken.
		err = s.Bridge.RevokeAgentToken(r.Context(), v.actor(), name)
	}
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "token.not_found", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "token.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

// ---- Credential Custody (Interactive Human Owner Session)

func (s *Server) workspaceCredentials(w http.ResponseWriter, _ *http.Request, v *viewer) {
	if !v.person() || !v.owner() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner sign-in required")
		return
	}
	if s.Credentials == nil {
		workspaceError(w, http.StatusServiceUnavailable, "credential.unavailable", "credential vault is unavailable")
		return
	}
	p := v.Principal.InConsoleSession(v.ID)
	items, err := s.Credentials.List(p)
	if err != nil {
		s.workspaceCredentialError(w, err)
		return
	}
	if items == nil {
		items = []secrets.Credential{}
	}
	byID := map[string]string{}
	for _, it := range items {
		byID[it.ID] = it.Name
	}
	rawHist, _ := s.Credentials.History(p, "", 100)
	type histRow struct {
		Time       string `json:"time"`
		Actor      string `json:"actor"`
		OnBehalf   string `json:"onBehalf,omitempty"`
		Via        string `json:"via"`
		Action     string `json:"action"`
		ActionCode string `json:"actionCode"`
		ObjectID   string `json:"objectId"`
		ObjectName string `json:"objectName,omitempty"`
		Detail     string `json:"detail,omitempty"`
	}
	history := make([]histRow, 0, len(rawHist))
	for _, ev := range rawHist {
		history = append(history, s.credHistRow(ev, byID))
	}
	choices := s.Credentials.AgentChoices()
	if choices == nil {
		choices = []string{}
	}
	// Each credential with the agents that may use it, how and until when, in the console's words.
	type grantRow struct {
		Agent     string `json:"agent"`
		Mode      string `json:"mode"`
		ModeLabel string `json:"modeLabel"`
		Until     string `json:"until"`
	}
	type credentialRow struct {
		secrets.Credential
		UpdatedText string     `json:"updatedText"`
		Access      []grantRow `json:"access"`
	}
	rows := make([]credentialRow, 0, len(items))
	for _, it := range items {
		row := credentialRow{Credential: it, UpdatedText: s.clock(it.Updated), Access: []grantRow{}}
		for _, g := range it.Grants {
			mode, label := g.EffectiveMode(), s.t("Send HTTPS requests")
			if mode == secrets.GrantModeRead {
				label = s.t("Read the secret")
			}
			row.Access = append(row.Access, grantRow{Agent: g.Agent, Mode: mode, ModeLabel: label, Until: s.t("Valid until %s", s.clock(g.Until))})
		}
		rows = append(rows, row)
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"credentials":  rows,
		"agentChoices": choices,
		"history":      history,
	})
}

func (s *Server) credHistRow(ev events.Event, names map[string]string) struct {
	Time       string `json:"time"`
	Actor      string `json:"actor"`
	OnBehalf   string `json:"onBehalf,omitempty"`
	Via        string `json:"via"`
	Action     string `json:"action"`
	ActionCode string `json:"actionCode"`
	ObjectID   string `json:"objectId"`
	ObjectName string `json:"objectName,omitempty"`
	Detail     string `json:"detail,omitempty"`
} {
	return struct {
		Time       string `json:"time"`
		Actor      string `json:"actor"`
		OnBehalf   string `json:"onBehalf,omitempty"`
		Via        string `json:"via"`
		Action     string `json:"action"`
		ActionCode string `json:"actionCode"`
		ObjectID   string `json:"objectId"`
		ObjectName string `json:"objectName,omitempty"`
		Detail     string `json:"detail,omitempty"`
	}{
		Time:       s.clock(ev.Time),
		Actor:      ev.Actor,
		OnBehalf:   ev.OnBehalf,
		Via:        s.via(ev.Via),
		Action:     s.auditActionText(ev.Action),
		ActionCode: ev.Action,
		ObjectID:   ev.Object,
		ObjectName: names[ev.Object],
		Detail:     s.auditDetailText(ev.Detail),
	}
}

func (s *Server) workspaceCreateCredential(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.person() || !v.owner() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner sign-in required")
		return
	}
	if s.Credentials == nil {
		workspaceError(w, http.StatusServiceUnavailable, "credential.unavailable", "credential vault is unavailable")
		return
	}
	var in secrets.NewCredential
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	c, err := s.Credentials.Create(r.Context(), v.Principal.InConsoleSession(v.ID), "console", in)
	if err != nil {
		s.workspaceCredentialError(w, err)
		return
	}
	workspaceJSON(w, http.StatusCreated, c)
}

func (s *Server) workspaceUpdateCredential(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.person() || !v.owner() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner sign-in required")
		return
	}
	if s.Credentials == nil {
		workspaceError(w, http.StatusServiceUnavailable, "credential.unavailable", "credential vault is unavailable")
		return
	}
	var in struct {
		Version int64 `json:"version"`
		secrets.UpdateCredential
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	c, err := s.Credentials.Update(r.Context(), v.Principal.InConsoleSession(v.ID), "console", r.PathValue("id"), in.Version, in.UpdateCredential)
	if err != nil {
		s.workspaceCredentialError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, c)
}

func (s *Server) workspaceDeleteCredential(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.person() || !v.owner() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner sign-in required")
		return
	}
	if s.Credentials == nil {
		workspaceError(w, http.StatusServiceUnavailable, "credential.unavailable", "credential vault is unavailable")
		return
	}
	var in struct {
		Version int64 `json:"version"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	err := s.Credentials.Delete(r.Context(), v.Principal.InConsoleSession(v.ID), "console", r.PathValue("id"), in.Version)
	if err != nil {
		s.workspaceCredentialError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) workspaceRevealCredential(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.person() || !v.owner() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner sign-in required")
		return
	}
	if s.Credentials == nil {
		workspaceError(w, http.StatusServiceUnavailable, "credential.unavailable", "credential vault is unavailable")
		return
	}
	rev, err := s.Credentials.Reveal(r.Context(), v.Principal.InConsoleSession(v.ID), "console", r.PathValue("id"))
	if err != nil {
		s.workspaceCredentialError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, rev)
}

func (s *Server) workspaceTestCredential(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.person() || !v.owner() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner sign-in required")
		return
	}
	if s.Credentials == nil {
		workspaceError(w, http.StatusServiceUnavailable, "credential.unavailable", "credential vault is unavailable")
		return
	}
	res, err := s.Credentials.Use(r.Context(), v.Principal.InConsoleSession(v.ID), "console", r.PathValue("id"))
	if err != nil {
		s.workspaceCredentialError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, res)
}

func (s *Server) workspaceGrantCredential(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.person() || !v.owner() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner sign-in required")
		return
	}
	if s.Credentials == nil {
		workspaceError(w, http.StatusServiceUnavailable, "credential.unavailable", "credential vault is unavailable")
		return
	}
	var in struct {
		Version int64  `json:"version"`
		Agent   string `json:"agent"`
		Mode    string `json:"mode"`
		Hours   int64  `json:"hours"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	if in.Hours < 1 || in.Hours > 365*24 {
		workspaceError(w, http.StatusBadRequest, "bad_input", "hours must be between 1 and 8760")
		return
	}
	c, err := s.Credentials.SetGrantWithMode(r.Context(), v.Principal.InConsoleSession(v.ID), "console", r.PathValue("id"), in.Version, in.Agent, in.Mode, s.now().Add(time.Duration(in.Hours)*time.Hour))
	if err != nil {
		s.workspaceCredentialError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, c)
}

func (s *Server) workspaceRevokeCredential(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.person() || !v.owner() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner sign-in required")
		return
	}
	if s.Credentials == nil {
		workspaceError(w, http.StatusServiceUnavailable, "credential.unavailable", "credential vault is unavailable")
		return
	}
	var in struct {
		Version int64 `json:"version"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	c, err := s.Credentials.Revoke(r.Context(), v.Principal.InConsoleSession(v.ID), "console", r.PathValue("id"), in.Version, r.PathValue("agent"))
	if err != nil {
		s.workspaceCredentialError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, c)
}

func (s *Server) workspaceCredentialError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, secrets.ErrAccess):
		workspaceError(w, http.StatusForbidden, "credential.denied", err.Error())
	case errors.Is(err, secrets.ErrInput):
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	case errors.Is(err, secrets.ErrConflict):
		workspaceError(w, http.StatusConflict, "credential.conflict", err.Error())
	case errors.Is(err, secrets.ErrUpstream):
		workspaceError(w, http.StatusBadGateway, "credential.upstream", err.Error())
	case errors.Is(err, secrets.ErrAnchorPending):
		workspaceError(w, http.StatusServiceUnavailable, "credential.anchor_pending", err.Error())
	default:
		workspaceError(w, http.StatusServiceUnavailable, "credential.unavailable", err.Error())
	}
}
