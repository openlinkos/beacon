package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
)

// The workspace API is the same-origin browser interface. It uses the console's
// session and never issues a bearer credential. The public REST and MCP
// interfaces keep their own authentication.
func (s *Server) registerWorkspaceAPI(at func(method, path string, h http.HandlerFunc)) {
	const root = "/api/v1"
	at("GET", root+"/session", s.workspace("", (*Server).workspaceSession))
	at("POST", root+"/preferences/language", s.workspace("", (*Server).workspaceSetLanguage))
	at("GET", root+"/capabilities", s.workspace("", (*Server).workspaceCapabilities))
	at("GET", root+"/jump", s.workspace("", (*Server).workspaceJump))

	// Machines, Browser SSH Terminal, Sessions & SSH Keys
	at("GET", root+"/machines", s.workspace("status:read|machines:ssh", (*Server).workspaceMachines))
	at("POST", root+"/machines", s.workspace("machines:write", (*Server).workspaceAddMachine))
	at("GET", root+"/machines/{name}", s.workspace("status:read|machines:ssh", (*Server).workspaceMachineDetail))
	at("PATCH", root+"/machines/{name}", s.workspace("machines:write", (*Server).workspaceUpdateMachine))
	at("POST", root+"/machines/{name}/replace-key", s.workspace("machines:write", (*Server).workspaceReplaceMachineKey))
	at("PUT", root+"/machines/{name}/connector", s.workspace("machines:write", (*Server).workspaceSetMachineConnector))
	at("POST", root+"/machines/{name}/check", s.workspace("machines:ssh", (*Server).workspaceCheckMachineSSH))
	at("POST", root+"/machines/{name}/restore", s.workspace("machines:write", (*Server).workspaceRestoreMachine))
	at("DELETE", root+"/machines/{name}", s.workspace("machines:write", (*Server).workspaceRemoveMachine))
	at("GET", root+"/machines/{name}/terminal", s.workspaceTerminal)
	at("POST", root+"/ssh/pause", s.workspace("machines:write", s.workspaceSSHPause(true)))
	at("POST", root+"/ssh/resume", s.workspace("machines:write", s.workspaceSSHPause(false)))
	at("GET", root+"/sessions", s.workspace("status:read|machines:ssh", (*Server).workspaceSessions))
	at("GET", root+"/sessions/{id}", s.workspace("sessions:read|machines:ssh", (*Server).workspaceSessionDetail))
	at("POST", root+"/sessions/{id}/share-links", s.workspace(bridge.ShareScope, s.workspaceShareLinkCreate("session")))
	at("DELETE", root+"/sessions/{id}/share-links", s.workspace(bridge.ShareScope, s.workspaceShareLinkRevoke("session")))

	// People, agents, tokens and one's own account
	at("POST", root+"/enrolments", s.workspace("machines:write", (*Server).workspaceEnrollNode))

	// Change events and configuration versions
	at("GET", root+"/changes", s.workspace("status:read", (*Server).workspaceChanges))
	at("GET", root+"/config/history", s.workspace("status:read|config:write", (*Server).workspaceConfigHistory))
	at("GET", root+"/config/history/{version}", s.workspace("status:read|config:write", (*Server).workspaceConfigVersion))
	at("POST", root+"/config/history/{version}/revert", s.workspace("config:write", (*Server).workspaceRevertConfig))
}

func (s *Server) workspace(scope string, serve func(*Server, http.ResponseWriter, *http.Request, *viewer)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		headers(w)
		w.Header().Set("Cache-Control", "private, no-store")
		reqSrv := s.forRequest(r)
		v := reqSrv.viewer(r)
		mutating := r.Method != http.MethodGet && r.Method != http.MethodHead
		switch {
		case v == nil:
			workspaceError(w, http.StatusUnauthorized, "auth.required", "sign in to Beacon")
		case !sameOrigin(r):
			workspaceError(w, http.StatusForbidden, "auth.forbidden", "the request must be same-origin")
		case scope != "" && !v.hasAny(scope):
			workspaceError(w, http.StatusForbidden, "auth.forbidden", "the account lacks the required permission")
		case mutating && !equal(r.Header.Get("X-CSRF-Token"), v.Session.CSRF):
			workspaceError(w, http.StatusForbidden, "csrf.invalid", "refresh the workspace before submitting")
		default:
			serve(reqSrv, w, r, v)
		}
	}
}

func workspaceJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func workspaceError(w http.ResponseWriter, status int, code, message string) {
	workspaceJSON(w, status, map[string]string{"error": message, "code": code})
}

func readWorkspaceJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil || dec.Decode(new(any)) != io.EOF {
		workspaceError(w, http.StatusBadRequest, "bad_input", "invalid JSON request body")
		return false
	}
	return true
}

func (s *Server) workspaceSetLanguage(w http.ResponseWriter, r *http.Request, _ *viewer) {
	var in struct {
		Language string `json:"language"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	lang := strings.ToLower(strings.TrimSpace(in.Language))
	if lang != "zh" && lang != "en" {
		workspaceError(w, http.StatusBadRequest, "bad_input", "language must be zh or en")
		return
	}
	http.SetCookie(w, s.cookie(langCookie, lang, s.now().Add(365*24*time.Hour)))
	workspaceJSON(w, http.StatusOK, map[string]string{"language": lang})
}

func (s *Server) workspaceNav(v *viewer) []navGroup {
	firing := 0
	for _, n := range s.Bridge.Summarize().Firing {
		firing += n
	}
	// One page manages one kind of thing and is named after it; what a thing can do lives on its page
	// (the browser terminal is part of a machine, an agent's tokens are part of the agent).
	monitoring := []navItem{
		{Key: "alerts", Label: s.t("Alerts"), Href: "/workspace/alerts", Icon: "triangle-alert", Count: count(firing)},
		{Key: "incidents", Label: s.t("Incident history"), Href: "/workspace/incidents", Icon: "history", Scope: "status:read"},
		{Key: "silences", Label: s.t("Silences"), Href: "/workspace/silences", Icon: "timer", Scope: "status:read"},
		{Key: "monitors", Label: s.t("Monitors"), Href: "/workspace/monitors", Icon: "activity", Scope: "status:read"},
		{Key: "locations", Label: s.t("Probe locations"), Href: "/workspace/locations", Icon: "radar", Scope: "status:read"},
		{Key: "status-pages", Label: s.t("Status pages"), Href: "/workspace/status-pages", Icon: "globe", Scope: "status:read"},
		{Key: "maintenance", Label: s.t("Maintenance"), Href: "/workspace/maintenance", Icon: "calendar-clock", Count: count(s.plannedWindows()), Scope: "status:read"},
	}
	infra := []navItem{
		{Key: "machines", Label: s.t("Machines"), Href: "/workspace/machines", Icon: "server", Scope: "status:read|machines:ssh"},
		{Key: "sessions", Label: s.t("Sessions"), Href: "/workspace/sessions", Icon: "terminal", Scope: "status:read|machines:ssh"},
	}
	access := []navItem{
		{Key: "members", Label: s.t("People"), Href: "/workspace/members", Icon: "users"},
		{Key: "agents", Label: s.t("Agents"), Href: "/workspace/agents", Icon: "bot"},
		{Key: "tokens", Label: s.t("Tokens"), Href: "/workspace/tokens", Icon: "key-round"},
	}
	connect := []navItem{
		{Key: "mcp", Label: s.t("MCP"), Href: "/workspace/mcp", Icon: "plug"},
		{Key: "api", Label: s.t("API"), Href: "/workspace/api", Icon: "braces"},
	}
	admin := []navItem{
		{Key: "audit", Label: s.t("Audit log"), Href: "/workspace/audit", Icon: "scroll-text", Scope: "status:read"},
		{Key: "changes", Label: s.t("Changes"), Href: "/workspace/changes", Icon: "git-commit", Scope: "status:read"},
	}
	if s.Settings != nil && v.Principal.Agent == "" && v.hasAny("config:write|accounts:write") {
		admin = append(admin, navItem{Key: "settings", Label: s.t("Settings"), Href: "/workspace/settings", Icon: "settings"})
	}

	raw := []navGroup{
		{Items: []navItem{{Key: "overview", Label: s.t("Overview"), Href: "/workspace/", Icon: "layout-dashboard"}}},
		{Label: s.t("Monitoring"), Items: monitoring},
		{Label: s.t("Infrastructure"), Items: infra},
		{Label: s.t("Access"), Items: access},
		{Label: s.t("Interfaces"), Items: connect},
		{Label: s.t("Administration"), Items: admin},
	}
	var out []navGroup
	for _, g := range raw {
		var items []navItem
		for _, it := range g.Items {
			if it.Scope == "" || v.hasAny(it.Scope) {
				items = append(items, it)
			}
		}
		if len(items) > 0 {
			out = append(out, navGroup{Label: g.Label, Items: items})
		}
	}
	return out
}

func (s *Server) workspaceSession(w http.ResponseWriter, r *http.Request, v *viewer) {
	proj := s.project()
	baseURL := s.publicBaseURL(r)
	name := v.name()
	username := ""
	displayName := ""
	role := ""
	roleLabel := s.t("Token")
	whoScopes := strings.Join(v.Principal.Scopes, " ")
	if v.person() {
		username = v.Account.Username
		displayName = v.Account.DisplayName
		role = v.Account.Role
		roleLabel = s.roleName(v.Account.Role)
		if displayName != "" {
			name = displayName
		} else {
			name = username
		}
		// Never duplicate username when displayName matches username.
		if displayName != "" && displayName != username {
			whoScopes = username + " · " + roleLabel
		} else {
			whoScopes = roleLabel
		}
	}
	langCode := "en"
	if s.Lang == i18n.ZH {
		langCode = "zh"
	}
	_, homeHref := s.publicHome() // its name is the publicHome label
	workspaceJSON(w, http.StatusOK, struct {
		Language    string            `json:"language"`
		Name        string            `json:"name"`
		Username    string            `json:"username,omitempty"`
		DisplayName string            `json:"displayName,omitempty"`
		Role        string            `json:"role,omitempty"`
		RoleLabel   string            `json:"roleLabel"`
		IsPerson    bool              `json:"isPerson"`
		IsOwner     bool              `json:"isOwner"`
		Scopes      []string          `json:"scopes"`
		WhoMeta     string            `json:"whoMeta"`
		WhoScopes   string            `json:"whoScopes"`
		CSRF        string            `json:"csrf"`
		Docs        string            `json:"docs"`
		Repo        string            `json:"repo"`
		Issues      string            `json:"issues"`
		Version     string            `json:"version"`
		MCPEndpoint string            `json:"mcpEndpoint"`
		OpenAPIHref string            `json:"openApiHref"`
		HomeHref    string            `json:"homeHref"`
		SSHEnabled  bool              `json:"sshEnabled"`
		SSHPaused   bool              `json:"sshPaused"`
		Navigation  []navGroup        `json:"navigation"`
		Labels      map[string]string `json:"labels"`
	}{
		Language:    langCode,
		Name:        name,
		Username:    username,
		DisplayName: displayName,
		Role:        role,
		RoleLabel:   roleLabel,
		IsPerson:    v.person(),
		IsOwner:     v.owner(),
		Scopes:      slices.Clone(v.Principal.Scopes),
		WhoMeta:     s.t("Signed in until %s", s.short(v.Session.Expires)),
		WhoScopes:   whoScopes,
		CSRF:        v.Session.CSRF,
		Docs:        docsURL(s.Lang),
		Repo:        proj.Repo,
		Issues:      proj.Issues,
		Version:     proj.Version,
		MCPEndpoint: baseURL + "/mcp",
		OpenAPIHref: "/api/v1/openapi.yaml",
		HomeHref:    homeHref,
		SSHEnabled:  s.SSH != nil,
		SSHPaused:   s.SSH != nil && s.SSH.Paused(),
		Navigation:  s.workspaceNav(v),
		Labels:      s.workspaceLabelsMap(),
	})
}

// workspaceJump is what quick jump finds besides the pages: the machines, agents, monitors and status
// pages the viewer may open, by name, each with its page.
func (s *Server) workspaceJump(w http.ResponseWriter, _ *http.Request, v *viewer) {
	type item struct {
		Kind string `json:"kind"` // machine, agent, monitor or statusPage
		Name string `json:"name"`
		Sub  string `json:"sub,omitempty"`
		Href string `json:"href"`
	}
	items := []item{}
	if v.hasAny("status:read|machines:ssh") {
		for _, m := range s.machineList(v) {
			items = append(items, item{Kind: "machine", Name: m.Name, Sub: m.Note, Href: "/workspace/machines/" + url.PathEscape(m.Name)})
		}
	}
	if agents, err := s.Bridge.Agents(v.actor(), ""); err == nil {
		for _, a := range agents {
			items = append(items, item{Kind: "agent", Name: a.Name, Sub: a.Owner, Href: "/workspace/agents/" + url.PathEscape(a.Name)})
		}
	}
	if v.has("status:read") {
		for _, svc := range s.monitorIDs() {
			items = append(items, item{Kind: "monitor", Name: svc, Href: "/workspace/monitors/" + url.PathEscape(svc)})
		}
		if s.Status != nil {
			for _, def := range s.Status.Pages() {
				items = append(items, item{Kind: "statusPage", Name: s.pageTitle(def), Sub: def.Name, Href: "/workspace/status-pages/" + url.PathEscape(def.Name)})
			}
		}
	}
	workspaceJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) workspaceFeatures(r *http.Request) api.Features {
	baseURL := s.publicBaseURL(r)
	return api.Features{
		SSH:         s.SSH != nil,
		SSHPaused:   s.SSH != nil && s.SSH.Paused(),
		Config:      s.Config != nil,
		Settings:    s.Settings != nil,
		Status:      s.Status != nil,
		ProbeNow:    s.Bridge != nil && s.Bridge.CanProbeNow(),
		Vault:       s.Vault != nil || s.VaultConfigured,
		ShareLinks:  s.Bridge != nil && s.Bridge.AlertPage("probe") != "",
		MCPEndpoint: baseURL + "/mcp",
		OpenAPIURL:  baseURL + "/api/v1/openapi.yaml",
		DocsURL:     docsURL(s.Lang),
	}
}

// workspaceCapabilities is what the MCP and API pages show: the tools and endpoints by area, named as
// the sidebar names them, what the viewer may use in one sentence, and the commands that connect a client.
func (s *Server) workspaceCapabilities(w http.ResponseWriter, r *http.Request, v *viewer) {
	caps := s.localizeCapabilities(api.BuildCapabilities(v.Principal, s.workspaceFeatures(r)))
	available, total := 0, 0
	for i := range caps.Domains {
		d := &caps.Domains[i]
		d.Title, d.Tag, d.Summary, d.Workflow = s.areaName(d.ID), "", "", ""
		for _, op := range d.Operations {
			total++
			if op.Available {
				available++
			}
		}
	}
	var summary string
	switch {
	case v.person() && available == total:
		summary = s.t("You (%s) can use all %d tools. An agent you connect never gets more than you have.", s.roleName(v.Account.Role), total)
	case v.person():
		summary = s.t("You (%s) can use %d of the %d tools. An agent you connect never gets more than you have.", s.roleName(v.Account.Role), available, total)
	case available == total:
		summary = s.t("This sign-in can use all %d tools.", total)
	default:
		summary = s.t("This sign-in can use %d of the %d tools.", available, total)
	}
	base := s.publicBaseURL(r)
	claudeCmd, codexCmd := mcpCommands(base + "/mcp")
	workspaceJSON(w, http.StatusOK, struct {
		api.Capabilities
		Summary   string `json:"summary"`
		ClaudeCmd string `json:"claudeCmd"`
		CodexCmd  string `json:"codexCmd"`
		APIBase   string `json:"apiBase"`
	}{caps, summary, claudeCmd, codexCmd, base + "/api/v1"})
}

// areaName names a group of tools and endpoints as the sidebar names the pages they act on.
func (s *Server) areaName(domain string) string {
	switch domain {
	case api.DomainIdentity:
		return s.t("Identity")
	case api.DomainAlerts:
		return s.t("Alerts")
	case api.DomainMonitors:
		return s.t("Monitors")
	case api.DomainMachines:
		return s.t("Machines")
	case api.DomainSessions:
		return s.t("Sessions")
	case api.DomainVault:
		return s.t("Vault")
	}
	return domain
}

func (s *Server) workspaceShareLinkCreate(kind string) func(*Server, http.ResponseWriter, *http.Request, *viewer) {
	return func(s *Server, w http.ResponseWriter, r *http.Request, v *viewer) {
		if !v.owner() || !v.person() {
			workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner sign-in required")
			return
		}
		shared, err := s.Bridge.CreateShareLink(r.Context(), v.actor(), kind, r.PathValue("id"))
		if err != nil {
			s.workspaceOperationError(w, err)
			return
		}
		workspaceJSON(w, http.StatusCreated, shared)
	}
}

func (s *Server) workspaceShareLinkRevoke(kind string) func(*Server, http.ResponseWriter, *http.Request, *viewer) {
	return func(s *Server, w http.ResponseWriter, r *http.Request, v *viewer) {
		if !v.owner() || !v.person() {
			workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner sign-in required")
			return
		}
		err := s.Bridge.RevokeShareLinks(r.Context(), v.actor(), kind, r.PathValue("id"))
		s.workspaceOperationResult(w, err)
	}
}

func (s *Server) workspaceOperationResult(w http.ResponseWriter, err error) {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.workspaceOperationError(w, err)
}

func (s *Server) workspaceOperationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bridge.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "not_found", "incident not found")
	case errors.Is(err, bridge.ErrAckChanged), errors.Is(err, bridge.ErrEpisodeChanged), errors.Is(err, bridge.ErrNotFiring):
		workspaceError(w, http.StatusConflict, problemCode(err), "incident state changed")
	case errors.Is(err, bridge.ErrBadInput), errors.Is(err, bridge.ErrProbeNotFound):
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	case errors.Is(err, bridge.ErrProbeUnavailable), errors.Is(err, bridge.ErrProbeBusy), errors.Is(err, bridge.ErrProbeNotRecorded):
		workspaceError(w, http.StatusServiceUnavailable, "probe_unavailable", "the check could not be completed and recorded")
	case errors.Is(err, bridge.ErrShareDisabled):
		workspaceError(w, http.StatusServiceUnavailable, "share.unavailable", err.Error())
	case errors.Is(err, bridge.ErrShareNotFound):
		workspaceError(w, http.StatusNotFound, "share.not_found", err.Error())
	default:
		s.log().Error("workspace operation failed", "err", err)
		workspaceError(w, http.StatusInternalServerError, "failed", "the requested operation failed")
	}
}
