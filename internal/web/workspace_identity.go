package web

import (
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

type wsMemberRow struct {
	Username     string   `json:"username"`
	DisplayName  string   `json:"displayName"`
	Role         string   `json:"role"`
	RoleLabel    string   `json:"roleLabel"`
	FeishuOpenID string   `json:"feishuOpenId,omitempty"`
	Disabled     bool     `json:"disabled"`
	Created      string   `json:"created"`
	LastSignIn   string   `json:"lastSignIn,omitempty"`
	Agents       []string `json:"agents"`
	Self         bool     `json:"self"`
}

type wsAgentItem struct {
	Name          string                  `json:"name"`
	Owner         string                  `json:"owner"`
	Actor         string                  `json:"actor"`
	Preset        string                  `json:"preset"`
	PresetLabel   string                  `json:"presetLabel"`
	Scopes        []string                `json:"scopes"`
	Wanted        []string                `json:"wanted"`
	MachineAccess string                  `json:"machineAccess"`
	MachinesText  string                  `json:"machinesText"`
	Machines      []string                `json:"machines"`
	Tokens        []bridge.AgentTokenView `json:"tokens"`
	Grants        []bridge.GrantView      `json:"grants"`
	SSHKeys       []bridge.SSHKeyView     `json:"sshKeys"`
	Created       string                  `json:"created"`
}

type wsTokenItem struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"` // node, agent, legacy
	KindLabel    string   `json:"kindLabel"`
	Subject      string   `json:"subject,omitempty"`
	Agent        string   `json:"agent,omitempty"`
	Scopes       []string `json:"scopes"`
	Machines     string   `json:"machines,omitempty"`
	Created      string   `json:"created"`
	Expires      string   `json:"expires"`
	Renewed      string   `json:"renewed,omitempty"`
	Expired      bool     `json:"expired"`
	Self         bool     `json:"self"`
	Legacy       bool     `json:"legacy"`
	CanRevoke    bool     `json:"canRevoke"`
	CanClaim     bool     `json:"canClaim"`
	ClosestReset string   `json:"closestPreset,omitempty"`
}

func (s *Server) toWSAgent(a bridge.AgentView) wsAgentItem {
	access := "named"
	if a.Access == store.AccessAll {
		access = "all"
	}
	tokens := a.Tokens
	if tokens == nil {
		tokens = []bridge.AgentTokenView{}
	}
	grants := a.Grants
	if grants == nil {
		grants = []bridge.GrantView{}
	}
	keys := a.SSHKeys
	if keys == nil {
		keys = []bridge.SSHKeyView{}
	}
	machines := a.Machines
	if machines == nil {
		machines = []string{}
	}
	return wsAgentItem{
		Name:          a.Name,
		Owner:         a.Owner,
		Actor:         a.Actor,
		Preset:        a.Preset,
		PresetLabel:   s.presetName(a.Preset),
		Scopes:        activeAgentScopes(a.Scopes),
		Wanted:        activeAgentScopes(a.Wanted),
		MachineAccess: access,
		MachinesText:  s.accessText(a.MachineAccess()),
		Machines:      machines,
		Tokens:        tokens,
		Grants:        grants,
		SSHKeys:       keys,
		Created:       s.clock(a.Created),
	}
}

func (s *Server) workspaceMembers(w http.ResponseWriter, r *http.Request, v *viewer) {
	// 1. Current signed-in account profile
	var myAccount map[string]any
	if v.person() {
		a := v.Account
		lastSignIn := ""
		if !a.LastSignIn.IsZero() {
			lastSignIn = s.clock(a.LastSignIn)
		}
		myAccount = map[string]any{
			"person":       true,
			"username":     a.Username,
			"displayName":  a.DisplayName,
			"role":         a.Role,
			"roleLabel":    s.roleName(a.Role),
			"feishuOpenId": a.FeishuOpenID,
			"created":      s.clock(a.Created),
			"lastSignIn":   lastSignIn,
		}
	} else if v.Token != nil {
		myAccount = map[string]any{
			"person":  false,
			"token":   v.Token.Name,
			"scopes":  v.Principal.Scopes,
			"expires": s.clock(v.Token.Expires),
		}
	}

	// 2. Members, invitations & password reset links (owner / accounts:write)
	members := []wsMemberRow{}
	links := []bridge.LinkView{}
	if v.owner() {
		users, invs, err := s.Bridge.Users(v.actor())
		if err == nil {
			for _, u := range users {
				last := ""
				if !u.LastSignIn.IsZero() {
					last = s.clock(u.LastSignIn)
				}
				ags := u.Agents
				if ags == nil {
					ags = []string{}
				}
				members = append(members, wsMemberRow{
					Username:     u.Username,
					DisplayName:  u.DisplayName,
					Role:         u.Role,
					RoleLabel:    s.roleName(u.Role),
					FeishuOpenID: u.FeishuOpenID,
					Disabled:     u.Disabled,
					Created:      s.clock(u.Created),
					LastSignIn:   last,
					Agents:       ags,
					Self:         v.person() && v.Account.Username == u.Username,
				})
			}
			links = append(links, invs...)
		}
		if resets, err := s.Bridge.ResetLinks(v.actor()); err == nil {
			links = append(links, resets...)
		}
	} else if v.person() {
		// Show the signed-in member together with their own agents in the unified view.
		a := v.Account
		var agNames []string
		for _, ag := range s.Store.Agents(a.Username) {
			agNames = append(agNames, ag.Name)
		}
		if agNames == nil {
			agNames = []string{}
		}
		last := ""
		if !a.LastSignIn.IsZero() {
			last = s.clock(a.LastSignIn)
		}
		members = append(members, wsMemberRow{
			Username:    a.Username,
			DisplayName: a.DisplayName,
			Role:        a.Role,
			RoleLabel:   s.roleName(a.Role),
			Created:     s.clock(a.Created),
			LastSignIn:  last,
			Agents:      agNames,
			Self:        true,
		})
	}

	// 3. Delegated agents
	agents := []wsAgentItem{}
	if list, err := s.Bridge.Agents(v.actor(), ""); err == nil {
		for _, a := range list {
			agents = append(agents, s.toWSAgent(a))
		}
	}

	// 4. Tokens (gateway node tokens, legacy standalone tokens, agent tokens)
	allTokens := s.Store.Tokens()
	sort.SliceStable(allTokens, func(i, j int) bool { return allTokens[i].Created.After(allTokens[j].Created) })
	tokens := make([]wsTokenItem, 0, len(allTokens))
	now := s.now()
	for _, t := range allTokens {
		kind := "legacy"
		switch {
		case t.Agent != "":
			kind = "agent"
		case t.Subject != "" || t.Has("probe:write") || t.Has("host:write") || t.Has("heartbeat:write") || t.Has("alerts:send"):
			kind = "node"
		}
		renewed := ""
		if !t.Renewed.IsZero() {
			renewed = s.clock(t.Renewed)
		}
		mach := ""
		if t.Agent == "" && (t.Has("machines:ssh") || t.Has("machines:write")) {
			mach = s.accessText(t.Live(now))
		}
		scopes := append([]string{}, t.Scopes...)
		if t.Agent != "" && len(scopes) == 0 {
			if ag, err := s.Bridge.Agent(v.actor(), t.Agent); err == nil {
				scopes = activeAgentScopes(ag.Scopes)
			}
		}
		if scopes == nil {
			scopes = []string{}
		}
		leg := store.Legacy(t)
		tokens = append(tokens, wsTokenItem{
			Name:         t.Name,
			Kind:         kind,
			KindLabel:    s.tokenKindText(kind),
			Subject:      t.Subject,
			Agent:        t.Agent,
			Scopes:       scopes,
			Machines:     mach,
			Created:      s.clock(t.Created),
			Expires:      s.clock(t.Expires),
			Renewed:      renewed,
			Expired:      !now.Before(t.Expires),
			Self:         v.Token != nil && t.Name == v.Token.Name,
			Legacy:       leg,
			CanRevoke:    bridge.Revocable(t) && v.has("machines:write"),
			CanClaim:     leg && v.owner(),
			ClosestReset: store.ClosestPreset(t.Scopes),
		})
	}

	// 5. Form options & MCP connection commands
	role := ""
	if v.person() {
		role = v.Account.Role
	}
	presets := s.presetOptions(role, "")
	canCustom := v.owner() && v.person()
	if canCustom {
		presets = s.withCustom(presets, "")
	}
	var machineOpts []string
	for _, m := range s.Store.Machines() {
		if !m.Critical && v.Principal.Covers(m.Name) {
			machineOpts = append(machineOpts, m.Name)
		} else if m.Critical && v.owner() {
			machineOpts = append(machineOpts, m.Name)
		}
	}
	if machineOpts == nil {
		machineOpts = []string{}
	}
	var ownerChoices []option
	if v.owner() {
		for _, a := range s.Store.Accounts() {
			if !a.Disabled {
				lbl := a.Username
				if a.DisplayName != "" && a.DisplayName != a.Username {
					lbl = a.DisplayName + " (" + a.Username + ")"
				}
				ownerChoices = append(ownerChoices, option{Value: a.Username, Label: lbl, Selected: v.person() && a.Username == v.Account.Username})
			}
		}
	}
	base := s.base(r)
	var locationIDs []string
	if s.Config != nil {
		for _, loc := range s.Config.Catalog().Locations {
			locationIDs = append(locationIDs, loc.ID)
		}
	}

	workspaceJSON(w, http.StatusOK, map[string]any{
		"account":      myAccount,
		"isOwner":      v.owner(),
		"canCreate":    v.person() || v.owner(),
		"canCustom":    canCustom,
		"canEnroll":    v.Principal.Agent == "" && v.has("machines:write") && v.has("config:write"),
		"members":      members,
		"links":        links,
		"agents":       agents,
		"tokens":       tokens,
		"roles":        s.roleOptions("oncall"),
		"presets":      presets,
		"scopes":       s.scopeOptions(nil),
		"expiries":     s.expiryOptions(),
		"machines":     machineOpts,
		"owners":       ownerChoices,
		"locations":    locationIDs,
		"claudeMcpCmd": "claude mcp add --transport http beacon " + base + "/mcp\nclaude mcp login beacon",
		"codexMcpCmd":  "codex mcp add beacon --url " + base + "/mcp\ncodex mcp login beacon",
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
			"agent":         s.toWSAgent(out.Agent),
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

func (s *Server) workspaceAgentDetail(w http.ResponseWriter, r *http.Request, v *viewer) {
	ag, err := s.Bridge.Agent(v.actor(), r.PathValue("name"))
	switch {
	case err == nil:
		workspaceJSON(w, http.StatusOK, map[string]any{
			"agent":     s.toWSAgent(ag),
			"sshConfig": s.Bridge.SSHConfig(ag.Name),
		})
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "agent.not_found", err.Error())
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
		workspaceJSON(w, http.StatusOK, s.toWSAgent(ag))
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
		workspaceJSON(w, http.StatusOK, s.toWSAgent(ag))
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
	workspaceJSON(w, http.StatusOK, map[string]any{
		"credentials":  items,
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
