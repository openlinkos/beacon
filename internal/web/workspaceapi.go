package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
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
	at("GET", root+"/overview", s.workspace("status:read", (*Server).workspaceOverview))

	// Alerts, Incident History, Episodes, Silences & Share Links
	at("GET", root+"/alerts", s.workspace("status:read", (*Server).workspaceAlerts))
	at("GET", root+"/alerts/{id}", s.workspace("status:read", (*Server).workspaceIncident))
	at("GET", root+"/alerts/{id}/episodes/{episode}", s.workspace("status:read", (*Server).workspaceIncident))
	at("POST", root+"/alerts/{id}/ack", s.workspace("alerts:write", (*Server).workspaceAck))
	at("POST", root+"/alerts/{id}/notes", s.workspace("alerts:write", (*Server).workspaceNote))
	at("POST", root+"/alerts/{id}/probe-now", s.workspace("alerts:write", (*Server).workspaceProbe))
	at("POST", root+"/alerts/{id}/silence", s.workspace("alerts:write", (*Server).workspaceAlertSilence))
	at("POST", root+"/alerts/{id}/share-links", s.workspace(bridge.ShareScope, s.workspaceShareLinkCreate("alert")))
	at("DELETE", root+"/alerts/{id}/share-links", s.workspace(bridge.ShareScope, s.workspaceShareLinkRevoke("alert")))
	at("GET", root+"/incident-outcomes", s.workspace("status:read", (*Server).workspaceIncidentOutcomes))
	at("GET", root+"/incident-outcomes/{id}", s.workspace("status:read", (*Server).workspaceIncidentOutcomeDetail))
	at("GET", root+"/incident-episodes", s.workspace("status:read", (*Server).workspaceIncidentEpisodes))
	at("GET", root+"/silences", s.workspace("status:read", (*Server).workspaceSilences))
	at("POST", root+"/silences", s.workspace("alerts:write", (*Server).workspaceCreateSilence))
	at("DELETE", root+"/silences/{id}", s.workspace("alerts:write", (*Server).workspaceExpireSilence))

	// Service Monitoring, Configuration & Status Pages
	at("GET", root+"/monitors", s.workspace("status:read", (*Server).workspaceMonitoring))
	at("POST", root+"/monitors", s.workspace("config:write", (*Server).workspaceSaveMonitor))
	at("GET", root+"/monitors/{service}", s.workspace("status:read", (*Server).workspaceMonitorDetail))
	at("PUT", root+"/monitors/{service}", s.workspace("config:write", (*Server).workspaceSaveMonitor))
	at("DELETE", root+"/monitors/{service}", s.workspace("config:write", (*Server).workspaceDeleteMonitor))
	at("PUT", root+"/monitors/{service}/targets/{set}/{group}/machine", s.workspace("config:write", (*Server).workspaceSetTargetMachine))
	at("PUT", root+"/config/{kind}/{key}", s.workspace("config:write", (*Server).workspacePutConfig))
	at("DELETE", root+"/config/{kind}/{key}", s.workspace("config:write", (*Server).workspaceDeleteConfig))
	at("GET", root+"/status-pages", s.workspace("status:read", (*Server).workspaceStatusPages))
	at("POST", root+"/status-pages", s.workspace("config:write", (*Server).workspaceSaveStatusPage))
	at("GET", root+"/status-pages/{name}", s.workspace("status:read", (*Server).workspaceStatusPageDetail))
	at("PUT", root+"/status-pages/{name}", s.workspace("config:write", (*Server).workspaceSaveStatusPage))
	at("DELETE", root+"/status-pages/{name}", s.workspace("config:write", (*Server).workspaceDeleteStatusPage))
	at("POST", root+"/maintenance", s.workspace("maintenance:write", (*Server).workspaceCreateMaintenance))
	at("DELETE", root+"/maintenance/{id}", s.workspace("maintenance:write", (*Server).workspaceEndMaintenance))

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
	at("GET", root+"/ssh-keys", s.workspace("", (*Server).workspaceSSHKeys))
	at("POST", root+"/ssh-keys", s.workspace("", (*Server).workspaceAddSSHKey))
	at("DELETE", root+"/ssh-keys", s.workspace("", (*Server).workspaceRemoveSSHKey))

	// People, agents, tokens, one's own account and credentials
	at("GET", root+"/members", s.workspace("", (*Server).workspaceMembers))
	at("GET", root+"/members/{name}", s.workspace("", (*Server).workspaceMember))
	at("GET", root+"/account", s.workspace("", (*Server).workspaceAccount))
	at("GET", root+"/agents", s.workspace("", (*Server).workspaceAgents))
	at("DELETE", root+"/agents/{name}/tokens/{token}", s.workspace("", (*Server).workspaceRevokeAgentToken))
	at("GET", root+"/tokens", s.workspace("", (*Server).workspaceTokens))
	at("POST", root+"/account/profile", s.workspace("", (*Server).workspaceUpdateProfile))
	at("POST", root+"/account/password", s.workspace("", (*Server).workspaceChangePassword))
	at("POST", root+"/users/invitations", s.workspace("accounts:write", (*Server).workspaceInviteUser))
	at("PATCH", root+"/users/{name}", s.workspace("accounts:write", (*Server).workspaceUpdateUser))
	at("POST", root+"/users/{name}/reset", s.workspace("accounts:write", (*Server).workspaceResetUser))
	at("DELETE", root+"/users/links/{id}", s.workspace("accounts:write", (*Server).workspaceWithdrawLink))
	at("POST", root+"/agents", s.workspace("", (*Server).workspaceCreateAgent))
	at("GET", root+"/agents/{name}", s.workspace("", (*Server).workspaceAgentDetail))
	at("PATCH", root+"/agents/{name}", s.workspace("", (*Server).workspaceUpdateAgent))
	at("DELETE", root+"/agents/{name}", s.workspace("", (*Server).workspaceDeleteAgent))
	at("POST", root+"/agents/{name}/tokens", s.workspace("", (*Server).workspaceIssueAgentToken))
	at("DELETE", root+"/agents/{name}/grants/{id}", s.workspace("", (*Server).workspaceRevokeAgentGrant))
	at("POST", root+"/enrolments", s.workspace("machines:write", (*Server).workspaceEnrollNode))
	at("POST", root+"/tokens/{name}/claim", s.workspace("accounts:write", (*Server).workspaceClaimToken))
	at("DELETE", root+"/tokens/{name}", s.workspace("machines:write", (*Server).workspaceRevokeToken))
	at("GET", root+"/credentials", s.workspace("accounts:write", (*Server).workspaceCredentials))
	at("POST", root+"/credentials", s.workspace("accounts:write", (*Server).workspaceCreateCredential))
	at("PATCH", root+"/credentials/{id}", s.workspace("accounts:write", (*Server).workspaceUpdateCredential))
	at("DELETE", root+"/credentials/{id}", s.workspace("accounts:write", (*Server).workspaceDeleteCredential))
	at("POST", root+"/credentials/{id}/reveal", s.workspace("accounts:write", (*Server).workspaceRevealCredential))
	at("POST", root+"/credentials/{id}/test", s.workspace("accounts:write", (*Server).workspaceTestCredential))
	at("POST", root+"/credentials/{id}/grants", s.workspace("accounts:write", (*Server).workspaceGrantCredential))
	at("DELETE", root+"/credentials/{id}/grants/{agent}", s.workspace("accounts:write", (*Server).workspaceRevokeCredential))

	// Audit, Change Events, Config Versions & System Settings
	at("GET", root+"/audit", s.workspace("status:read", (*Server).workspaceAudit))
	at("GET", root+"/changes", s.workspace("status:read", (*Server).workspaceChanges))
	at("GET", root+"/config/history", s.workspace("status:read|config:write", (*Server).workspaceConfigHistory))
	at("GET", root+"/config/history/{version}", s.workspace("status:read|config:write", (*Server).workspaceConfigVersion))
	at("POST", root+"/config/history/{version}/revert", s.workspace("config:write", (*Server).workspaceRevertConfig))
	at("GET", root+"/settings", s.workspace("config:write|accounts:write", (*Server).workspaceGetSettings))
	at("PUT", root+"/settings", s.workspace("accounts:write", (*Server).workspaceUpdateSettings))
	at("POST", root+"/settings/rules-token", s.workspace("accounts:write", (*Server).workspaceRotateRulesToken))
	at("POST", root+"/drill", s.workspace("accounts:write", (*Server).workspaceDrill))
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
	if (s.Credentials != nil || s.CredentialsConfigured) && v.owner() && v.person() {
		access = append(access, navItem{Key: "credentials", Label: s.t("Credentials"), Href: "/workspace/credentials", Icon: "shield"})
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
		sc := s.serviceConfig()
		for _, svc := range sc.names {
			if len(sc.targets[svc]) > 0 {
				items = append(items, item{Kind: "monitor", Name: svc, Href: "/workspace/monitors/" + url.PathEscape(svc)})
			}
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
		SSH:             s.SSH != nil,
		SSHPaused:       s.SSH != nil && s.SSH.Paused(),
		Config:          s.Config != nil,
		Settings:        s.Settings != nil,
		Status:          s.Status != nil,
		ProbeNow:        s.Bridge != nil && s.Bridge.CanProbeNow(),
		TeamCredentials: s.Credentials != nil || s.CredentialsConfigured,
		ShareLinks:      s.Bridge != nil && s.Bridge.AlertPage("probe") != "",
		MCPEndpoint:     baseURL + "/mcp",
		OpenAPIURL:      baseURL + "/api/v1/openapi.yaml",
		DocsURL:         docsURL(s.Lang),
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
	caps.Resources = []api.MCPResourceSpec{}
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
	case api.DomainIncidents:
		return s.t("Alerts")
	case api.DomainMonitoring:
		return s.t("Monitoring")
	case api.DomainMachines:
		return s.t("Machines")
	case api.DomainStatus:
		return s.t("Status pages")
	case api.DomainIdentity:
		return s.t("Access")
	case api.DomainGovernance:
		return s.t("Administration")
	}
	return domain
}

type workspaceOverviewKPIs struct {
	FiringAlerts       int    `json:"firingAlerts"`
	CriticalAlerts     int    `json:"criticalAlerts"`
	WarningAlerts      int    `json:"warningAlerts"`
	HealthyServices    int    `json:"healthyServices"`
	TotalServices      int    `json:"totalServices"`
	ReportingLocations int    `json:"reportingLocations"`
	ExpectedLocations  int    `json:"expectedLocations"`
	OnlineMachines     int    `json:"onlineMachines"`
	TotalMachines      int    `json:"totalMachines"`
	SessionsToday      int    `json:"sessionsToday"`
	FiringTone         string `json:"firingTone"`
	ServicesTone       string `json:"servicesTone"`
	LocationsTone      string `json:"locationsTone"`
	MachinesTone       string `json:"machinesTone"`
}

func rewriteWorkspaceHref(href string) string {
	switch {
	case href == "":
		return ""
	case strings.HasPrefix(href, "/console/alerts/"):
		return "/workspace/alerts/" + strings.TrimPrefix(href, "/console/alerts/")
	case strings.HasPrefix(href, "/console/monitors/"):
		return "/workspace/monitors/" + strings.TrimPrefix(href, "/console/monitors/")
	case strings.HasPrefix(href, "/console/config#locations"):
		return "/workspace/locations"
	case strings.HasPrefix(href, "/console/machines/"):
		return "/workspace/machines/" + strings.TrimPrefix(href, "/console/machines/")
	case href == "/console/machines":
		return "/workspace/machines"
	case strings.HasPrefix(href, "/console/sessions/"):
		return "/workspace/sessions/" + strings.TrimPrefix(href, "/console/sessions/")
	case strings.HasPrefix(href, "/console/silences#maintenance"):
		return "/workspace/maintenance"
	case strings.HasPrefix(href, "/console/silences"):
		return "/workspace/silences"
	case strings.HasPrefix(href, "/console/monitors#resources"):
		return "/workspace/monitors?type=expiring"
	default:
		return href
	}
}

func (s *Server) workspaceOverview(w http.ResponseWriter, r *http.Request, v *viewer) {
	f := s.figures(v)
	sh := s.serviceHealth(r.Context())

	// Build localized queue with clean probe failure reasons and workspace links.
	for i := range sh.Trouble {
		if idx := strings.Index(sh.Trouble[i].Sub, ": "); idx >= 0 {
			prefix := sh.Trouble[i].Sub[:idx]
			rawReason := sh.Trouble[i].Sub[idx+2:]
			sh.Trouble[i].Sub = prefix + " · " + s.probeReasonText(rawReason)
		}
	}
	queue := s.attention(v, f, sh)
	for i := range queue {
		queue[i].Href = rewriteWorkspaceHref(queue[i].Href)
	}
	hl := s.healthOf(queue, sh)
	hl.Text = "" // Zero self-explaining subtext on the status banner.

	delivery := s.Bridge.Delivery()
	var notifications []deliveryRow
	if delivery.CriticalToPeople {
		last := s.Bridge.LatestCriticalDeliveries()
		for _, route := range delivery.CriticalRoutes {
			row := deliveryRow{Channel: s.channel(route.Channel), Result: s.t("Standby")}
			switch route.Channel {
			case "app":
				row.Channel = s.t("Feishu")
			case "webhook":
				row.Channel = s.t("Feishu group bot")
			}
			var sched []string
			switch route.Initial {
			case "primary":
				sched = append(sched, s.t("Immediate"))
			case "fallback":
				sched = append(sched, s.t("Fallback"))
			}
			if route.After > 0 {
				sched = append(sched, s.t("Escalate after %s", s.dur(route.After.D())))
			}
			row.Schedule = strings.Join(sched, " · ")
			if attempt, ok := last[route.Channel]; ok {
				row.Href = "/workspace/alerts/" + url.PathEscape(attempt.AlertID) + "/episodes/" + url.PathEscape(attempt.Episode)
				row.OpenLabel = s.t("View")
				row.At = s.ago(attempt.At)
				switch {
				case attempt.Destination == bridge.DeliveryPrevious:
					row.Result = s.t("Previous configuration")
				case attempt.Destination == bridge.DeliveryUnverified:
					row.Result = s.t("Destination unverified")
				case attempt.Result == "failed":
					row.Result, row.Tone = s.t("Failed"), "danger"
				default:
					row.Result, row.Tone = s.t("Delivered"), "success"
				}
			}
			notifications = append(notifications, row)
		}
	}

	permit := s.Store.SessionAccess(v.Principal)
	var sessions []feedItem
	for _, rec := range s.Store.Sessions(6, permit.Visible) {
		it := s.sessionItem(rec, permit.Details())
		fi := feedItem{
			Icon:  "terminal",
			Title: s.t("%s on %s", rec.Agent, rec.Machine),
			Href:  rewriteWorkspaceHref(it.Href),
			Sub:   it.Command,
			Mono:  it.Command != "",
			When:  s.ago(rec.Started),
		}
		if fi.Sub == "" {
			fi.Sub = it.Kind
		}
		switch {
		case it.Open:
			fi.Badge, fi.Tone = s.t("Still open"), "info"
		case it.Exit != "":
			fi.Badge, fi.Tone = it.Exit, "success"
			if it.Failed {
				fi.Tone = "danger"
			}
		}
		sessions = append(sessions, fi)
	}

	var changes []feedItem
	for _, c := range s.Store.Changes(store.ChangeFilter{Limit: 6}) {
		about := strings.TrimSpace(c.Service + " " + c.Machine)
		changes = append(changes, feedItem{Icon: "history", Title: s.changeSummaryText(c), Sub: about, Badge: c.Source, When: s.ago(c.Time)})
	}

	// Planned maintenance and expiring resources are different things, shown apart.
	var maintenance, expiring []feedItem
	for _, it := range s.coming() {
		it.Href = rewriteWorkspaceHref(it.Href)
		if it.Icon == "calendar" {
			it.Sub = s.resourceKindText(it.Sub)
			expiring = append(expiring, it)
		} else {
			maintenance = append(maintenance, it)
		}
	}

	onlineMachines := f.Machines - (f.Connectors - f.Connected)
	kpis := workspaceOverviewKPIs{
		FiringAlerts:       f.FiringTotal,
		CriticalAlerts:     f.Firing["critical"],
		WarningAlerts:      f.Firing["warning"],
		HealthyServices:    sh.OK,
		TotalServices:      sh.Total,
		ReportingLocations: f.Reporting,
		ExpectedLocations:  f.Expected,
		OnlineMachines:     onlineMachines,
		TotalMachines:      f.Machines,
		SessionsToday:      f.SessionsToday,
	}
	if f.Firing["critical"] > 0 {
		kpis.FiringTone = "danger"
	} else if f.FiringTotal > 0 {
		kpis.FiringTone = "warning"
	}
	if sh.Total > 0 && sh.OK < sh.Total {
		kpis.ServicesTone = "warning"
	}
	if f.ReportingKnown && f.Reporting < f.Expected {
		kpis.LocationsTone = "warning"
	}
	if f.Connected < f.Connectors {
		kpis.MachinesTone = "warning"
	}

	workspaceJSON(w, http.StatusOK, struct {
		Health        health                `json:"health"`
		KPIs          workspaceOverviewKPIs `json:"kpis"`
		Queue         []attentionItem       `json:"queue"`
		QueueLink     *pageRef              `json:"queueLink"`
		Notifications []deliveryRow         `json:"notifications"`
		Maintenance   []feedItem            `json:"maintenance"`
		Expiring      []feedItem            `json:"expiring"`
		Sessions      []feedItem            `json:"sessions"`
		Changes       []feedItem            `json:"changes"`
	}{
		Health:        hl,
		KPIs:          kpis,
		Queue:         queue,
		QueueLink:     s.queueLink(queue),
		Notifications: notifications,
		Maintenance:   maintenance,
		Expiring:      expiring,
		Sessions:      sessions,
		Changes:       changes,
	})
}

// alertView is one value of the alerts page's single filter row: the alerts in one state of
// ownership, with how many there are.
type alertView struct {
	Key, Label, Href, Count string
	On                      bool
}

// workspaceAlertViews are the alerts page's filter: firing (the default), firing with nobody on them,
// and firing but silenced. Resolved alerts are incidents, kept in the incident history. Each view keeps
// the search and any service or severity filter.
func (s *Server) workspaceAlertViews() []struct{ key, label, state, acknowledged, silenced string } {
	return []struct{ key, label, state, acknowledged, silenced string }{
		{key: "firing", label: s.t("Firing"), state: "firing"},
		{key: "unacknowledged", label: s.t("Unacknowledged"), state: "firing", acknowledged: "no", silenced: "no"},
		{key: "silenced", label: s.t("Silenced"), state: "firing", silenced: "yes"},
	}
}

func (s *Server) workspaceAlerts(w http.ResponseWriter, r *http.Request, v *viewer) {
	q := cloneValues(r.URL.Query())
	if q.Get("state") == "" && q.Get("acknowledged") == "" && q.Get("silenced") == "" {
		q.Set("state", "firing")
	}
	// read lists the alerts for a query; "all" is no state filter at all.
	read := func(q url.Values) alertsPage {
		in := cloneValues(q)
		if in.Get("state") == "all" {
			in.Del("state")
		}
		req := r.Clone(r.Context())
		req.URL.RawQuery = in.Encode()
		return s.alertsData(req, v)
	}
	p := read(q)
	presets := s.workspaceAlertViews()
	views := make([]alertView, 0, len(presets))
	for _, view := range presets {
		target := with(q, "state", view.state)
		target = with(target, "acknowledged", view.acknowledged)
		target = with(target, "silenced", view.silenced)
		target.Del("page")
		on := q.Get("state") == view.state && q.Get("acknowledged") == view.acknowledged && q.Get("silenced") == view.silenced
		link := cloneValues(target)
		if view.key == "firing" {
			link.Del("state") // the page opens on the firing alerts
		}
		views = append(views, alertView{Key: view.key, Label: view.label, On: on,
			Href: href("/workspace/alerts", link), Count: read(target).List.Total})
	}
	for i := range p.Rows {
		p.Rows[i].Href = rewriteWorkspaceHref(p.Rows[i].Href)
	}
	// The filter row already shows the state, ownership and silence; the other filters keep their tags.
	keep := p.List.Tags[:0]
	for _, tag := range p.List.Tags {
		if !strings.HasPrefix(tag.Label, s.t("State")+": ") && !strings.HasPrefix(tag.Label, s.t("Acknowledged")+": ") &&
			!strings.HasPrefix(tag.Label, s.t("Silenced")+": ") {
			keep = append(keep, tag)
		}
	}
	p.List.Tags = keep
	fix := func(link string) string {
		if link == "" {
			return ""
		}
		u, err := url.Parse(link)
		if err != nil {
			return link
		}
		values := u.Query()
		if values.Get("state") == "" && q.Get("state") == "all" {
			values.Set("state", "all")
		}
		if values.Get("state") == "firing" && values.Get("acknowledged") == "" && values.Get("silenced") == "" {
			values.Del("state")
		}
		if e := values.Encode(); e != "" {
			return "/workspace/alerts?" + e
		}
		return "/workspace/alerts"
	}
	for i := range p.List.Tags {
		p.List.Tags[i].Href = fix(p.List.Tags[i].Href)
	}
	p.List.Pager.Prev, p.List.Pager.Next = fix(p.List.Pager.Prev), fix(p.List.Pager.Next)
	workspaceJSON(w, http.StatusOK, struct {
		Alerts []alertRow  `json:"alerts"`
		Views  []alertView `json:"views"`
		List   list        `json:"list"`
		Drill  alertsDrill `json:"drill"`
	}{p.Rows, views, p.List, s.alertsDrill(v)})
}

// workspaceActions exposes form concurrency guards only when the current principal
// can take the corresponding action. Neither the template shell nor the store record
// is returned to the browser.
type workspaceActions struct {
	TakeOver, CanAck, CanNote, CanProbe, CanSilence, CanShare bool
	AckVersion                                                string
}

func (s *Server) workspaceIncident(w http.ResponseWriter, r *http.Request, v *viewer) {
	id, episode := r.PathValue("id"), r.PathValue("episode")
	if episode != "" && !link.ValidEpisode(episode) {
		workspaceError(w, http.StatusNotFound, "not_found", "incident not found")
		return
	}
	g, ev, tl, err := s.Bridge.IncidentPageFor(r.Context(), id, episode, v.Principal)
	if err != nil {
		if errors.Is(err, bridge.ErrNotFound) && episode != "" {
			if archived, err := s.Bridge.ArchivedIncidentID(id, episode); err == nil {
				workspaceJSON(w, http.StatusOK, struct {
					Archived string `json:"archived"`
				}{"/workspace/incidents/" + url.PathEscape(archived)})
				return
			}
		}
		s.workspaceOperationError(w, err)
		return
	}
	a := access{OK: true, Viewer: v, Principal: v.Principal, SessionDetail: v.hasAny("sessions:read|machines:ssh")}
	p := s.alertPage(r, ev, tl, g, a)
	for i := range p.Probes {
		p.Probes[i].Reason = s.probeReasonText(p.Probes[i].Reason)
	}
	for i := range p.Sessions {
		p.Sessions[i].Href = rewriteWorkspaceHref(p.Sessions[i].Href)
	}
	if p.Machines != nil {
		for i := range p.Machines.Items {
			p.Machines.Items[i].Href = rewriteWorkspaceHref(p.Machines.Items[i].Href)
		}
	}
	var actions workspaceActions
	if p.Actions != nil {
		actions = workspaceActions{
			TakeOver:   p.Actions.TakeOver,
			CanAck:     p.Actions.Ack != "",
			CanNote:    p.Actions.Note != "",
			CanProbe:   p.Actions.Probe != "",
			CanSilence: g.Status == "firing" && v.has("alerts:write"),
			CanShare:   v.owner() && v.person() && s.Pages != nil && s.Pages.Signer != nil,
			AckVersion: p.Actions.AckVersion,
		}
	}
	workspaceJSON(w, http.StatusOK, struct {
		ID, Episode, Title, Description, Status, StatusTone, Severity, SeverityTone, When string
		Ownership, Escalation, Phone, Delivery, Hook, ProbesError, Window, Legacy         string
		SilenceID, Record                                                                 string
		Actions                                                                           workspaceActions
		Machines                                                                          *alertMachineLinks
		Events                                                                            []eventRow
		Probes                                                                            []probeRow
		Sessions                                                                          []sessionRow
		Notes                                                                             []noteRow
		LatestCheck                                                                       *probeEvent
		Detail                                                                            workspaceIncidentDetails
	}{
		ID: id, Episode: g.Episode, Title: p.Heading, Description: p.Description, Status: p.Status,
		StatusTone: p.StatusClass, Severity: p.Severity, SeverityTone: p.SeverityClass, When: p.When,
		Ownership: p.Ownership, Escalation: p.Escalation, Phone: p.PhoneAcknowledgement, Delivery: p.PeopleDelivery,
		Hook: p.HookState, ProbesError: p.ProbesError, Window: p.Window, Legacy: link.IncidentPath(id, g.Episode),
		SilenceID: func() string {
			if g.Silence != nil {
				return g.Silence.ID
			}
			return ""
		}(),
		Record:  s.incidentRecordHref(id, g),
		Actions: actions, Machines: p.Machines, Events: p.Events, Probes: p.Probes, Sessions: p.Sessions, Notes: p.Notes, LatestCheck: p.LatestProbe,
		Detail: workspaceIncidentDetails{
			Labels: p.L, Related: p.Related, Changes: p.Changes, Agents: p.Agents, Channel: p.Channel, Paused: p.Paused,
			Runbook: p.Runbook, Dashboard: p.Dashboard, Share: p.ShareLinks, Services: p.Services,
			Feedback: p.Feedback, FeedbackTone: p.FeedbackTone, PhoneCancellation: p.PhoneCancellation,
			PhonePending: p.PhoneCancellationPending, Handover: p.Handover, LatestProbeHref: p.LatestProbeHref,
			AgentRun: p.AgentRun, Actions: p.Actions,
		},
	})
}

type workspaceIncidentDetails struct {
	Labels                                    labels
	Related                                   []relatedRow
	Changes                                   []changeRow
	Agents, Services                          []string
	Channel, Runbook, Dashboard, Share        string
	Feedback, FeedbackTone, PhoneCancellation string
	Paused, PhonePending                      bool
	Handover                                  handoverNote
	LatestProbeHref                           string
	AgentRun                                  *alertAgentRun
	Actions                                   *alertActions
}

type workspaceMutation struct {
	Episode    string `json:"episode"`
	AckVersion string `json:"ackVersion"`
	Text       string `json:"text"`
}

func readWorkspaceMutation(w http.ResponseWriter, r *http.Request) (workspaceMutation, bool) {
	input := workspaceMutation{}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxForm))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || !link.ValidEpisode(input.Episode) || decoder.Decode(new(any)) != io.EOF {
		workspaceError(w, http.StatusBadRequest, "bad_input", "an incident episode and valid JSON are required")
		return input, false
	}
	return input, true
}

func (s *Server) workspaceAck(w http.ResponseWriter, r *http.Request, v *viewer) {
	in, ok := readWorkspaceMutation(w, r)
	if !ok {
		return
	}
	if len(in.AckVersion) != 64 || len(in.Text) > 8000 {
		workspaceError(w, http.StatusBadRequest, "bad_input", "the current acknowledgement version and a valid note are required")
		return
	}
	_, err := s.Bridge.AckIfUnchanged(r.Context(), r.PathValue("id"), v.actor(), in.Text, in.AckVersion)
	s.workspaceOperationResult(w, err)
}

func (s *Server) workspaceNote(w http.ResponseWriter, r *http.Request, v *viewer) {
	in, ok := readWorkspaceMutation(w, r)
	if !ok {
		return
	}
	_, err := s.Bridge.AddIncidentNote(r.Context(), r.PathValue("id"), in.Episode, v.actor(), in.Text)
	s.workspaceOperationResult(w, err)
}

func (s *Server) workspaceProbe(w http.ResponseWriter, r *http.Request, v *viewer) {
	in, ok := readWorkspaceMutation(w, r)
	if !ok {
		return
	}
	_, err := s.Bridge.ProbeNow(r.Context(), v.actor(), bridge.ProbeNowInput{AlertID: r.PathValue("id"), Episode: &in.Episode})
	s.workspaceOperationResult(w, err)
}

func (s *Server) workspaceAlertSilence(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Episode  string `json:"episode"`
		Duration string `json:"duration"`
		Comment  string `json:"comment"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	d, err := time.ParseDuration(strings.TrimSpace(in.Duration))
	if err != nil || d <= 0 || d > 24*time.Hour || strings.TrimSpace(in.Comment) == "" {
		workspaceError(w, http.StatusBadRequest, "bad_input", "duration (up to 24h) and comment are required")
		return
	}
	if in.Episode != "" {
		if g, err := s.Bridge.Group(r.PathValue("id")); err == nil && g.Episode != "" && g.Episode != in.Episode {
			workspaceError(w, http.StatusConflict, "incident.changed", "incident state changed")
			return
		}
	}
	_, err = s.Bridge.Silence(r.Context(), r.PathValue("id"), d, v.actor(), in.Comment)
	s.workspaceOperationResult(w, err)
}

func (s *Server) workspaceSilences(w http.ResponseWriter, r *http.Request, v *viewer) {
	now := s.now()
	ss, err := s.Bridge.Silences(r.Context())
	problem := ""
	if err != nil {
		problem = s.t("The silences could not be read from Alertmanager")
	}
	byWindow := map[string]string{}
	for _, m := range s.Bridge.MaintenanceWindows() {
		if !m.Cancelled && m.End().After(now) {
			for _, id := range m.Silences {
				byWindow[id] = m.Title
			}
		}
	}
	alerts := map[string]bridge.GroupView{}
	for _, g := range s.Bridge.Groups(false) {
		if g.Silence != nil {
			alerts[g.Silence.ID] = g
		}
	}
	type row struct {
		ID        string `json:"id"`
		Matches   string `json:"matches"`
		Comment   string `json:"comment"`
		By        string `json:"by"`
		Starts    string `json:"starts"`
		Ends      string `json:"ends"`
		Left      string `json:"left,omitempty"`
		State     string `json:"state"`
		Tone      string `json:"tone"`
		Alert     string `json:"alert,omitempty"`
		AlertID   string `json:"alertId,omitempty"`
		Window    string `json:"window,omitempty"`
		CanExpire bool   `json:"canExpire"`
	}
	out := []row{}
	for _, x := range ss {
		if x.Status.State == "expired" {
			continue
		}
		it := row{
			ID:      x.ID,
			Matches: matchers(x.Matchers),
			Comment: x.Comment,
			By:      x.CreatedBy,
			Starts:  s.short(x.StartsAt),
			Ends:    s.short(x.EndsAt),
			State:   s.t("Active"),
			Tone:    "info",
		}
		if x.Status.State == "pending" {
			it.State, it.Tone = s.t("Pending"), "warning"
		} else {
			it.Left = s.t("%s left", s.dur(x.EndsAt.Sub(now)))
		}
		if g, ok := alerts[x.ID]; ok {
			it.Alert, it.AlertID = g.Title, g.ID
			if !store.PausesPeople(g.Silence.Kind) && it.Left != "" {
				it.State, it.Tone = s.t("Agent's silence: people are still notified"), "warning"
			}
		}
		if byWindow[x.ID] != "" || strings.HasPrefix(x.Comment, bridge.MaintenancePrefix) {
			it.Window = s.t("Ends with its maintenance window")
		} else if v.has("alerts:write") {
			it.CanExpire = true
		}
		out = append(out, it)
	}
	workspaceJSON(w, http.StatusOK, map[string]any{"silences": out, "error": problem, "choices": s.silenceChoices(v)})
}

func (s *Server) workspaceExpireSilence(w http.ResponseWriter, r *http.Request, v *viewer) {
	err := s.Bridge.ExpireSilence(r.Context(), r.PathValue("id"), v.actor())
	s.workspaceOperationResult(w, err)
}

func (s *Server) workspaceIncidentOutcomes(w http.ResponseWriter, r *http.Request, v *viewer) {
	values := r.URL.Query()
	q := bridge.OutcomeQuery{
		Group:    values.Get("group"),
		Before:   values.Get("before"),
		Severity: values.Get("severity"),
		Since:    strings.TrimSpace(values.Get("since")),
		Origin:   values.Get("origin"),
		Evidence: values.Get("evidence"),
		Limit:    50,
	}
	res, err := s.Bridge.IncidentOutcomesFor(v.Principal, q)
	if err != nil {
		s.workspaceOperationError(w, err)
		return
	}
	type item struct {
		ID           string   `json:"id"`
		Group        string   `json:"group"`
		Title        string   `json:"title"`
		Service      string   `json:"service"`
		Severity     string   `json:"severity"`
		SeverityTone string   `json:"severityTone"`
		Started      string   `json:"started"`
		Resolved     string   `json:"resolved"`
		Duration     string   `json:"duration"`
		Verification string   `json:"verification,omitempty"`
		Participants []string `json:"participants,omitempty"`
		Exercise     bool     `json:"exercise,omitempty"`
	}
	rows := make([]item, 0, len(res.Outcomes))
	for _, o := range res.Outcomes {
		r := s.outcomeRow(o)
		rows = append(rows, item{
			ID:           o.ID,
			Group:        o.Group,
			Title:        r.Title,
			Service:      r.Service,
			Severity:     r.Severity,
			SeverityTone: r.SeverityTone,
			Started:      r.Started,
			Resolved:     r.Resolved,
			Duration:     r.Duration,
			Verification: r.Verification,
			Participants: r.Participants,
			Exercise:     r.Exercise,
		})
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"outcomes":   rows,
		"nextBefore": res.Before,
	})
}

func (s *Server) workspaceIncidentOutcomeDetail(w http.ResponseWriter, r *http.Request, v *viewer) {
	out, err := s.Bridge.IncidentOutcomeFor(v.Principal, r.PathValue("id"))
	if err != nil {
		s.workspaceOperationError(w, err)
		return
	}
	p := s.outcomeDetail(out.Outcome, v)
	p.Alert = rewriteWorkspaceHref(p.Alert)
	for i := range p.Sessions {
		p.Sessions[i].Href = rewriteWorkspaceHref(p.Sessions[i].Href)
		p.Sessions[i].MachineHref = rewriteWorkspaceHref(p.Sessions[i].MachineHref)
	}
	workspaceJSON(w, http.StatusOK, struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		outcomePage
	}{out.Outcome.ID, out.Outcome.Title, p})
}

func (s *Server) workspaceIncidentEpisodes(w http.ResponseWriter, r *http.Request, _ *viewer) {
	q := r.URL.Query()
	limit := 50
	if l, err := strconv.Atoi(q.Get("limit")); err == nil && l > 0 && l <= 200 {
		limit = l
	}
	until := episodeDateInput(q.Get("until"))
	if q.Get("before") == "" && until == "" {
		until = s.now().UTC().Truncate(time.Second).Format(time.RFC3339)
	}
	res, err := s.Bridge.IncidentEpisodes(r.Context(), bridge.IncidentEpisodeQuery{
		Since:    episodeDateInput(q.Get("since")),
		Until:    until,
		Group:    q.Get("group"),
		Severity: q.Get("severity"),
		Origin:   q.Get("origin"),
		Before:   q.Get("before"),
		Limit:    limit,
	})
	if err != nil {
		s.workspaceOperationError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, res)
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
