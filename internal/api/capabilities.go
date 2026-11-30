package api

import (
	"net/http"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// The tool registry: every MCP tool with the area it belongs to, whether it reads or changes, the REST
// route that does the same, the scopes it needs and what it is for. MCP gives each tool this as _meta
// (ToolMeta); the console's MCP and API pages show it with whether the caller may use each tool now.
// Each area keeps its own entries in opDefs; the registry's shape is the platform's.

// Areas group the tools as the MCP server and the console do.
const (
	DomainIdentity = "identity"
	DomainAlerts   = "alerts"
	DomainMonitors = "monitors"
	DomainMachines = "machines"
	DomainSessions = "sessions"
	DomainVault    = "vault"

	// The older names, while the areas move their entries.
	DomainIncidents  = DomainAlerts
	DomainMonitoring = DomainMonitors
	DomainStatus     = DomainMonitors
	DomainGovernance = DomainVault
)

// Features describes which optional Beacon subsystems are enabled on this instance.
type Features struct {
	SSH             bool   `json:"ssh"`
	SSHPaused       bool   `json:"ssh_paused"`
	Config          bool   `json:"config"`
	Settings        bool   `json:"settings"`
	Status          bool   `json:"status"`
	ProbeNow        bool   `json:"probe_now"`
	TeamCredentials bool   `json:"team_credentials"`
	ShareLinks      bool   `json:"share_links"`
	MCPEndpoint     string `json:"mcp_endpoint,omitempty"`
	OpenAPIURL      string `json:"openapi_url,omitempty"`
	DocsURL         string `json:"docs_url,omitempty"`
}

// CallerCapabilities summarises who the authenticated caller is and what boundaries apply right now.
type CallerCapabilities struct {
	Actor        string   `json:"actor"`
	User         string   `json:"user,omitempty"`
	Agent        string   `json:"agent,omitempty"`
	Preset       string   `json:"preset,omitempty"`
	Scopes       []string `json:"scopes"`
	MachineScope string   `json:"machine_scope"` // all, listed or none; machine_access says the same in today's words
	bridge.MachineAccessView
	Person     bool `json:"person"`
	Standalone bool `json:"standalone"`
}

// Operation describes one Beacon operation across REST and MCP, evaluated against the caller.
type Operation struct {
	Tool              string   `json:"tool"`
	REST              string   `json:"rest"`
	Domain            string   `json:"domain"`
	Access            string   `json:"access"` // read, write, destructive
	Scopes            []string `json:"scopes"`
	ScopeMode         string   `json:"scope_mode,omitempty"` // any (default), all, person
	Summary           string   `json:"summary"`
	Available         bool     `json:"available"`
	UnavailableReason string   `json:"unavailable_reason,omitempty"`
}

// Domain groups related operations with a clear workflow guide for people and AI agents.
type Domain struct {
	ID         string      `json:"id"`
	Title      string      `json:"title"`
	Tag        string      `json:"tag"`
	Summary    string      `json:"summary"`
	Workflow   string      `json:"workflow"`
	Operations []Operation `json:"operations"`
}

// MCPPromptArg describes one argument of an operational MCP prompt.
type MCPPromptArg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// MCPPromptSpec describes a reusable operational playbook exposed through MCP prompts.
type MCPPromptSpec struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Domain      string         `json:"domain"`
	Description string         `json:"description"`
	Arguments   []MCPPromptArg `json:"arguments,omitempty"`
}

// Capabilities is who the caller is and what it may use now, by area: GET /api/v1/capabilities and the
// console's MCP and API pages.
type Capabilities struct {
	Caller   CallerCapabilities `json:"caller"`
	Features Features           `json:"features"`
	Domains  []Domain           `json:"domains"`
	Prompts  []MCPPromptSpec    `json:"prompts"`
}

type opDef struct {
	tool      string
	rest      string
	domain    string
	access    string
	scopes    []string
	scopeMode string
	feature   string
	summary   string
}

type domainDef struct {
	id       string
	title    string
	tag      string
	summary  string
	workflow string
}

var domainDefs = []domainDef{
	{
		id: DomainIdentity, title: "Identity", tag: "Identity & Agents",
		summary:  "Who the caller is: the person an agent acts for, its preset and scopes now, the machines it reaches, its credential.",
		workflow: "Call whoami first. People, agents, tokens, SSH keys and settings are administration, on the console, the REST API and the command line.",
	},
	{
		id: DomainAlerts, title: "Alerts", tag: "Incidents",
		summary:  "Alert groups with their evidence from every probe location, timeline, outcome and silences; notes, acknowledgements and probing again on demand.",
		workflow: "list_alerts, then get_alert for the evidence; leave findings with add_note; after a fix, probe_now until every location agrees.",
	},
	{
		id: DomainMonitors, title: "Monitors", tag: "Monitoring",
		summary:  "What Beacon checks, from where, and the maintenance windows that pause it.",
		workflow: "list_monitors and get_monitor to read; save_monitor and delete_monitor to change; schedule_maintenance and end_maintenance around planned work.",
	},
	{
		id: DomainMachines, title: "Machines", tag: "Machines & SSH",
		summary:  "Enrolled machines reached through the SSH channel without a machine key: commands, files, search.",
		workflow: "list_machines, then run_command, read_file, edit_file, write_file and search_files on the machines the evidence names.",
	},
	{
		id: DomainSessions, title: "Sessions", tag: "Machines & SSH",
		summary:  "Every session on a machine, recorded: who, where, the commands and the transcript.",
		workflow: "list_sessions to find a session, get_session for its transcript and commands.",
	},
	{
		id: DomainVault, title: "Vault", tag: "Governance",
		summary:  "Secrets an agent may use without seeing them, or read where the grant allows.",
		workflow: "list_secrets, then use_secret for a request with the secret, or read_secret where allowed.",
	},
}

var opDefs = []opDef{
	// Incidents
	{tool: "status_summary", rest: "GET /api/v1/alerts", domain: DomainIncidents, access: "read", scopes: []string{"status:read"}, summary: "Alerting pipeline health, human notification routes, firing counts by severity and Feishu budget."},
	{tool: "list_alerts", rest: "GET /api/v1/alerts", domain: DomainIncidents, access: "read", scopes: []string{"status:read"}, summary: "List firing alert groups (or all groups including resolved in the last 7 days)."},
	{tool: "get_alert", rest: "GET /api/v1/alerts/{id}", domain: DomainIncidents, access: "read", scopes: []string{"status:read"}, summary: "Get one alert group's labels, acknowledgement, silence, notes, agent calls and signed page link."},
	{tool: "get_evidence", rest: "GET /api/v1/alerts/{id}/evidence", domain: DomainIncidents, access: "read", scopes: []string{"status:read"}, summary: "Gather full alert evidence in one call: per-location probe failures, service machines, related alerts, changes and sessions."},
	{tool: "get_timeline", rest: "GET /api/v1/alerts/{id}/timeline", domain: DomainIncidents, access: "read", scopes: []string{"status:read"}, summary: "Chronological incident timeline combining pre-alert changes, sessions, notifications, notes and checks."},
	{tool: "list_incident_episodes", rest: "GET /api/v1/incident-episodes", domain: DomainIncidents, access: "read", scopes: []string{"status:read"}, summary: "List open and resolved alert episodes by start time within a window up to 31 days."},
	{tool: "list_incident_outcomes", rest: "GET /api/v1/incident-outcomes", domain: DomainIncidents, access: "read", scopes: []string{"status:read"}, summary: "List retained resolved incident summaries filterable by severity, recovery time, origin and evidence."},
	{tool: "get_incident_outcome", rest: "GET /api/v1/incident-outcomes/{id}", domain: DomainIncidents, access: "read", scopes: []string{"status:read"}, summary: "Inspect one resolved episode's participation, hook deliveries, programme reports and passing checks."},
	{tool: "list_changes", rest: "GET /api/v1/changes", domain: DomainIncidents, access: "read", scopes: []string{"status:read"}, summary: "List reported deployment, configuration and Flux change events."},
	{tool: "list_silences", rest: "GET /api/v1/silences", domain: DomainIncidents, access: "read", scopes: []string{"status:read"}, summary: "List active and pending alert silences."},
	{tool: "ack_alert", rest: "POST /api/v1/alerts/{id}/ack", domain: DomainIncidents, access: "write", scopes: []string{"alerts:write"}, summary: "Acknowledge a firing alert group with an optional handover note."},
	{tool: "add_note", rest: "POST /api/v1/alerts/{id}/notes", domain: DomainIncidents, access: "write", scopes: []string{"alerts:write"}, summary: "Leave a note on an alert group (prefix with 'public:' for public status page updates)."},
	{tool: "silence_alert", rest: "POST /api/v1/silences", domain: DomainIncidents, access: "write", scopes: []string{"alerts:write"}, summary: "Silence a firing alert group for up to 24 hours with a required reason."},
	{tool: "expire_silence", rest: "DELETE /api/v1/silences/{id}", domain: DomainIncidents, access: "destructive", scopes: []string{"alerts:write"}, summary: "End an active silence immediately so alerts notify again."},

	// Monitoring & Configuration
	{tool: "probe_now", rest: "POST /api/v1/probe-now", domain: DomainMonitoring, access: "write", scopes: []string{"alerts:write"}, feature: "probe_now", summary: "Run immediate multi-location checks for an alert episode, target or service and return per-location results."},
	{tool: "get_config", rest: "GET /api/v1/config", domain: DomainMonitoring, access: "read", scopes: []string{"status:read", "config:write"}, feature: "config", summary: "Read current configuration (locations, heartbeats, resources, targets, modules, status pages) and version."},
	{tool: "put_config", rest: "PUT /api/v1/config/{kind}/{key}", domain: DomainMonitoring, access: "destructive", scopes: []string{"config:write"}, feature: "config", summary: "Validate and atomically create or update one configuration item using optimistic if_version locking."},
	{tool: "set_target_machine", rest: "PUT /api/v1/config/targets/{name}/groups/{group}/machine", domain: DomainMonitoring, access: "write", scopes: []string{"config:write", "machines:write"}, scopeMode: "all", feature: "config", summary: "Assign or clear the response machine linked to an HTTP target group."},
	{tool: "delete_config", rest: "DELETE /api/v1/config/{kind}/{key}", domain: DomainMonitoring, access: "destructive", scopes: []string{"config:write"}, feature: "config", summary: "Validate and remove one configuration item."},
	{tool: "list_config_changes", rest: "GET /api/v1/config/history", domain: DomainMonitoring, access: "read", scopes: []string{"status:read", "config:write"}, feature: "config", summary: "List versioned configuration changes with actor, timestamp and touched items."},
	{tool: "get_config_change", rest: "GET /api/v1/config/history/{version}", domain: DomainMonitoring, access: "read", scopes: []string{"status:read", "config:write"}, feature: "config", summary: "Inspect one configuration version's exact before and after values."},
	{tool: "revert_config_change", rest: "POST /api/v1/config/history/{version}/revert", domain: DomainMonitoring, access: "destructive", scopes: []string{"config:write"}, feature: "config", summary: "Revert a configuration change as a new audited version."},

	// Machines & SSH Channel
	{tool: "get_ssh_status", rest: "GET /api/v1/ssh", domain: DomainMachines, access: "read", scopes: []string{"status:read", "machines:ssh"}, summary: "Check whether the SSH channel is enabled, paused, its address, host key and certificate authority."},
	{tool: "list_machines", rest: "GET /api/v1/machines", domain: DomainMachines, access: "read", scopes: []string{"status:read", "machines:ssh"}, feature: "ssh", summary: "List enrolled machines, reachability, NAT connector status and ready-to-use ssh_config block."},
	{tool: "check_machine_ssh", rest: "POST /api/v1/machines/{name}/check", domain: DomainMachines, access: "read", scopes: []string{"machines:ssh"}, feature: "ssh", summary: "Verify route, pinned host key and certificate login for a machine without executing a command."},
	{tool: "run_command", rest: "POST /api/v1/machines/{name}/run", domain: DomainMachines, access: "destructive", scopes: []string{"machines:ssh"}, feature: "ssh", summary: "Execute a shell command on an enrolled machine with structured stdout/stderr and recorded session evidence."},
	{tool: "search_files", rest: "POST /api/v1/machines/{name}/search", domain: DomainMachines, access: "read", scopes: []string{"machines:ssh"}, feature: "ssh", summary: "Search literal text inside regular text files under an explicit absolute directory on a machine."},
	{tool: "read_file", rest: "GET /api/v1/machines/{name}/file", domain: DomainMachines, access: "read", scopes: []string{"machines:ssh"}, feature: "ssh", summary: "Read numbered lines from a text file on a machine with offset and limit pagination."},
	{tool: "write_file", rest: "PUT /api/v1/machines/{name}/file", domain: DomainMachines, access: "destructive", scopes: []string{"machines:ssh"}, feature: "ssh", summary: "Write an entire text file (up to 1 MiB) on a machine, preserving existing owner and mode."},
	{tool: "edit_file", rest: "PATCH /api/v1/machines/{name}/file", domain: DomainMachines, access: "destructive", scopes: []string{"machines:ssh"}, feature: "ssh", summary: "Apply an exact string replacement to a file with optimistic conflict detection."},
	{tool: "list_sessions", rest: "GET /api/v1/sessions", domain: DomainSessions, access: "read", scopes: []string{"status:read", "machines:ssh"}, feature: "ssh", summary: "List recorded SSH and tool sessions within your machine visibility scope."},
	{tool: "get_session", rest: "GET /api/v1/sessions/{id}", domain: DomainSessions, access: "read", scopes: []string{"sessions:read", "machines:ssh"}, feature: "ssh", summary: "Retrieve retained session transcript, indexed commands and recording availability."},
	{tool: "add_machine", rest: "POST /api/v1/machines", domain: DomainMachines, access: "write", scopes: []string{"machines:write"}, feature: "ssh", summary: "Enrol a direct or NAT connector machine, pin its host key and return CA setup instructions."},
	{tool: "update_machine", rest: "PATCH /api/v1/machines/{name}", domain: DomainMachines, access: "write", scopes: []string{"machines:write"}, feature: "ssh", summary: "Update a machine's OS user, critical flag or note with optional if_version check."},
	{tool: "machine_history", rest: "GET /api/v1/machines/{name}/history", domain: DomainMachines, access: "read", scopes: []string{"status:read", "machines:ssh"}, feature: "ssh", summary: "List versioned metadata history for a machine's current enrolment."},
	{tool: "restore_machine", rest: "POST /api/v1/machines/{name}/restore", domain: DomainMachines, access: "destructive", scopes: []string{"machines:write"}, feature: "ssh", summary: "Restore a machine's user, critical flag and note from an earlier metadata version."},
	{tool: "set_machine_connector", rest: "PUT /api/v1/machines/{name}/connector", domain: DomainMachines, access: "write", scopes: []string{"machines:write"}, feature: "ssh", summary: "Set or rotate the outbound SSH public key for a NAT connector machine."},
	{tool: "remove_machine", rest: "DELETE /api/v1/machines/{name}", domain: DomainMachines, access: "destructive", scopes: []string{"machines:write"}, feature: "ssh", summary: "Unenrol a machine while keeping its recorded session history."},
	{tool: "pause_ssh", rest: "POST /api/v1/ssh/pause", domain: DomainMachines, access: "destructive", scopes: []string{"machines:write"}, feature: "ssh", summary: "Emergency brake: immediately close open agent SSH sessions and refuse new ones."},
	{tool: "resume_ssh", rest: "POST /api/v1/ssh/resume", domain: DomainMachines, access: "write", scopes: []string{"machines:write"}, scopeMode: "person", feature: "ssh", summary: "Re-enable agent SSH access after pause_ssh; a person, or beacon on the host, resumes it."},

	// Status Pages & Maintenance
	{tool: "get_status_page", rest: "GET /api/v1/status/{name}", domain: DomainStatus, access: "read", scopes: []string{"status:read"}, feature: "status", summary: "Fetch a public status page's current state, 90-day component history, incidents and maintenance."},
	{tool: "list_maintenance", rest: "GET /api/v1/maintenance", domain: DomainStatus, access: "read", scopes: []string{"status:read"}, summary: "List planned, ongoing and recently completed maintenance windows."},
	{tool: "schedule_maintenance", rest: "POST /api/v1/maintenance", domain: DomainStatus, access: "write", scopes: []string{"maintenance:write"}, summary: "Schedule a public maintenance window and automatically silence affected services."},
	{tool: "end_maintenance", rest: "DELETE /api/v1/maintenance/{id}", domain: DomainStatus, access: "write", scopes: []string{"maintenance:write"}, summary: "End an ongoing maintenance window early or cancel an upcoming one."},

	// Identity
	{tool: "whoami", rest: "GET /api/v1/token", domain: DomainIdentity, access: "read", summary: "Who you act for, your preset and scopes now, the machines you reach and your credential's expiry."},

	// Vault
	{tool: "list_team_credentials", rest: "GET /api/v1/team-credentials", domain: DomainGovernance, access: "read", scopes: []string{"secrets:use"}, feature: "team_credentials", summary: "List metadata for team credentials granted to the caller."},
	{tool: "use_team_credential", rest: "POST /api/v1/team-credentials/{id}/use", domain: DomainGovernance, access: "write", scopes: []string{"secrets:use"}, feature: "team_credentials", summary: "Execute the owner-configured HTTPS request for a granted team credential without exposing its secret."},
	{tool: "read_team_credential", rest: "POST /api/v1/team-credentials/{id}/read", domain: DomainGovernance, access: "write", scopes: []string{"secrets:use"}, feature: "team_credentials", summary: "Read a granted credential's secret when explicitly permitted by owner policy, recording the reason in audit."},
}

var opIndex = func() map[string]opDef {
	m := make(map[string]opDef, len(opDefs))
	for _, op := range opDefs {
		m[op.tool] = op
	}
	return m
}()

// ToolMeta returns structured MCP _meta attributes for a registered tool name.
func ToolMeta(name string) map[string]any {
	op, ok := opIndex[name]
	if !ok {
		return nil
	}
	meta := map[string]any{
		"domain": op.domain,
		"access": op.access,
		"rest":   op.rest,
	}
	if len(op.scopes) > 0 {
		meta["scopes"] = slices.Clone(op.scopes)
	}
	return meta
}

// MCPPrompts are the MCP prompts: workflows a person starts from their MCP client (a slash command in
// Claude Code), the same steps the on-call harness gives an agent it wakes.
func MCPPrompts() []MCPPromptSpec {
	return []MCPPromptSpec{
		{
			Name: "triage_alert", Title: "Triage a firing alert", Domain: DomainAlerts,
			Description: "Investigate an alert from its evidence, look at the machines it names, and leave a finding note.",
			Arguments:   []MCPPromptArg{{Name: "alert_id", Description: "The alert group's id, from list_alerts or the wake", Required: true}},
		},
		{
			Name: "verify_recovery", Title: "Verify recovery", Domain: DomainAlerts,
			Description: "Have every probe location check again for an alert's episode and record what they agree on.",
			Arguments: []MCPPromptArg{
				{Name: "alert_id", Description: "The alert group's id", Required: true},
				{Name: "expected_episode", Description: "The episode from get_alert, so a newer episode is not mistaken for this one", Required: false},
			},
		},
	}
}

func featureEnabled(f Features, name string) (bool, string) {
	switch name {
	case "":
		return true, ""
	case "ssh":
		if !f.SSH {
			return false, "the SSH channel is disabled on this Beacon instance"
		}
		return true, ""
	case "config":
		if !f.Config {
			return false, "database-managed configuration is not enabled on this instance"
		}
		return true, ""
	case "settings":
		if !f.Settings {
			return false, "system settings management is not enabled on this instance"
		}
		return true, ""
	case "status":
		if !f.Status {
			return false, "public status pages are not enabled on this instance"
		}
		return true, ""
	case "probe_now":
		if !f.ProbeNow {
			return false, "on-demand probing requires the probe gateway on this instance"
		}
		return true, ""
	case "team_credentials":
		if !f.TeamCredentials {
			return false, "the team credential store is not enabled on this instance"
		}
		return true, ""
	case "share_links":
		if !f.ShareLinks {
			return false, "signed share links are not configured on this instance"
		}
		return true, ""
	default:
		return true, ""
	}
}

func evaluateOp(p store.Principal, f Features, op opDef) (bool, string) {
	if ok, reason := featureEnabled(f, op.feature); !ok {
		return false, reason
	}
	if op.tool == "run_command" || op.tool == "search_files" || op.tool == "read_file" || op.tool == "write_file" || op.tool == "edit_file" || op.tool == "check_machine_ssh" {
		if f.SSHPaused && p.Agent != "" {
			return false, "agent SSH access is currently paused"
		}
	}
	switch op.scopeMode {
	case "person":
		if !p.Person() {
			return false, "requires a person signed in, or beacon on the host"
		}
		if len(op.scopes) > 0 && !slices.ContainsFunc(op.scopes, p.Has) {
			return false, "requires scope " + strings.Join(op.scopes, " or ")
		}
		return true, ""
	case "all":
		var missing []string
		for _, sc := range op.scopes {
			if !p.Has(sc) {
				missing = append(missing, sc)
			}
		}
		if len(missing) > 0 {
			return false, "requires scopes: " + strings.Join(missing, ", ")
		}
		return true, ""
	default:
		if len(op.scopes) > 0 && !slices.ContainsFunc(op.scopes, p.Has) {
			return false, "requires scope " + strings.Join(op.scopes, " or ")
		}
		return true, ""
	}
}

// BuildCapabilities constructs the full caller-aware domain, operation, resource and prompt matrix.
func BuildCapabilities(p store.Principal, f Features) Capabilities {
	if f.OpenAPIURL == "" {
		f.OpenAPIURL = "/api/v1/openapi.yaml"
	}
	if f.MCPEndpoint == "" {
		f.MCPEndpoint = "/mcp"
	}
	if f.DocsURL == "" {
		f.DocsURL = DocsURL
	}
	scopes := slices.Clone(p.Scopes)
	if scopes == nil {
		scopes = []string{}
	}
	caller := CallerCapabilities{
		Actor:             p.Name(),
		User:              p.User,
		Agent:             p.Agent,
		Preset:            p.Preset,
		Scopes:            scopes,
		MachineScope:      bridge.MachineScope(p.MachineAccess),
		MachineAccessView: bridge.AccessView(p.MachineAccess),
		Person:            p.Person(),
		Standalone:        p.Agent == "" && !p.Person(),
	}

	byDomain := make(map[string][]Operation, len(domainDefs))
	for _, op := range opDefs {
		avail, reason := evaluateOp(p, f, op)
		sc := slices.Clone(op.scopes)
		if sc == nil {
			sc = []string{}
		}
		byDomain[op.domain] = append(byDomain[op.domain], Operation{
			Tool:              op.tool,
			REST:              op.rest,
			Domain:            op.domain,
			Access:            op.access,
			Scopes:            sc,
			ScopeMode:         op.scopeMode,
			Summary:           op.summary,
			Available:         avail,
			UnavailableReason: reason,
		})
	}

	domains := make([]Domain, 0, len(domainDefs))
	for _, d := range domainDefs {
		domains = append(domains, Domain{
			ID:         d.id,
			Title:      d.title,
			Tag:        d.tag,
			Summary:    d.summary,
			Workflow:   d.workflow,
			Operations: byDomain[d.id],
		})
	}

	return Capabilities{
		Caller:   caller,
		Features: f,
		Domains:  domains,
		Prompts:  MCPPrompts(),
	}
}

func init() {
	Routes = append(Routes, "GET /api/v1/capabilities")
}

func (s *Server) registerCapabilities(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/capabilities", s.withPrincipal("", s.capabilities))
}

func (s *Server) features() Features {
	return Features{
		SSH:             s.SSH != nil,
		SSHPaused:       s.SSH != nil && s.SSH.Paused(),
		Config:          s.Config != nil,
		Settings:        s.Settings != nil,
		Status:          s.Status != nil,
		ProbeNow:        s.Bridge != nil && s.Bridge.CanProbeNow(),
		TeamCredentials: s.Credentials != nil || s.CredentialsConfigured,
		ShareLinks:      s.Bridge != nil && s.Bridge.AlertPage("probe") != "",
	}
}

func (s *Server) capabilities(w http.ResponseWriter, _ *http.Request, p store.Principal) {
	writeJSON(w, http.StatusOK, BuildCapabilities(p, s.features()))
}
