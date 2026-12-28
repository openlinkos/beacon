package api

import (
	"maps"
	"slices"
)

// The tool registry: every MCP tool with the area it belongs to, whether it reads or changes, the REST
// route that does the same and the scopes it needs. MCP gives each tool this as _meta (ToolMeta). The
// console's MCP and API pages list the same tools (frontend/src/areas/platform/connect.tsx), which
// TestToolsInStep keeps in step with this table.

// The areas MCP groups its tools in, as the console names its pages.
const (
	DomainIdentity = "identity"
	DomainOverview = "overview"
	DomainAlerts   = "alerts"
	DomainMonitors = "monitors"
	DomainMachines = "machines"
	DomainSessions = "sessions"
	DomainVault    = "vault"
	DomainAPI      = "api"
)

type toolDef struct {
	domain string
	access string // read, write or destructive
	rest   string
	scopes []string // any one of them
}

var tools = map[string]toolDef{
	"whoami":         {DomainIdentity, "read", "GET /api/v1/me", nil},
	"get_overview":   {DomainOverview, "read", "GET /api/v1/overview", nil},
	"get_setup":      {DomainOverview, "read", "GET /api/v1/setup", nil},
	"request_input":  {DomainIdentity, "write", "POST /api/v1/inputs", nil},
	"request_access": {DomainIdentity, "write", "POST /api/v1/access-requests", nil},

	"list_alerts":    {DomainAlerts, "read", "GET /api/v1/alerts", []string{"status:read"}},
	"get_alert":      {DomainAlerts, "read", "GET /api/v1/alerts/{id}", []string{"status:read"}},
	"ack_alert":      {DomainAlerts, "write", "POST /api/v1/alerts/{id}/ack", []string{"alerts:write"}},
	"add_note":       {DomainAlerts, "write", "POST /api/v1/alerts/{id}/notes", []string{"alerts:write", "alerts:raise"}},
	"raise_alert":    {DomainAlerts, "write", "POST /api/v1/alerts", []string{"alerts:write", "alerts:raise"}},
	"silence_alert":  {DomainAlerts, "write", "POST /api/v1/alerts/{id}/silence", []string{"alerts:write"}},
	"expire_silence": {DomainAlerts, "destructive", "DELETE /api/v1/silences/{id}", []string{"alerts:write"}},
	"probe_now":      {DomainAlerts, "write", "POST /api/v1/probe-now", []string{"alerts:write"}},

	"list_monitors":        {DomainMonitors, "read", "GET /api/v1/monitors", []string{"status:read", "config:write"}},
	"get_monitor":          {DomainMonitors, "read", "GET /api/v1/monitors/{id}", []string{"status:read", "config:write"}},
	"save_monitor":         {DomainMonitors, "write", "PUT /api/v1/monitors/{id}", []string{"config:write"}},
	"delete_monitor":       {DomainMonitors, "destructive", "DELETE /api/v1/monitors/{id}", []string{"config:write"}},
	"schedule_maintenance": {DomainMonitors, "write", "POST /api/v1/maintenance", []string{"maintenance:write"}},

	"list_machines":  {DomainMachines, "read", "GET /api/v1/machines", []string{"status:read", "machines:ssh"}},
	"run_command":    {DomainMachines, "destructive", "POST /api/v1/machines/{name}/run", []string{"machines:ssh"}},
	"run_job":        {DomainMachines, "destructive", "POST /api/v1/alerts/{id}/jobs", []string{"machines:ssh"}},
	"get_job":        {DomainMachines, "read", "GET /api/v1/jobs/{id}", []string{"sessions:read", "machines:ssh"}},
	"read_file":      {DomainMachines, "read", "GET /api/v1/machines/{name}/files/text", []string{"machines:ssh"}},
	"write_file":     {DomainMachines, "destructive", "PUT /api/v1/machines/{name}/files/text", []string{"machines:ssh"}},
	"edit_file":      {DomainMachines, "destructive", "PATCH /api/v1/machines/{name}/files/text", []string{"machines:ssh"}},
	"search_files":   {DomainMachines, "read", "POST /api/v1/machines/{name}/search", []string{"machines:ssh"}},
	"save_machine":   {DomainMachines, "write", "POST /api/v1/machines", []string{"machines:write"}},
	"remove_machine": {DomainMachines, "destructive", "DELETE /api/v1/machines/{name}", []string{"machines:write"}},

	"list_sessions": {DomainSessions, "read", "GET /api/v1/sessions", []string{"status:read", "machines:ssh"}},
	"get_session":   {DomainSessions, "read", "GET /api/v1/sessions/{id}", []string{"sessions:read", "machines:ssh"}},
	"get_timeline":  {DomainSessions, "read", "GET /api/v1/timeline", []string{"status:read", "sessions:read", "machines:ssh", "kubernetes:access"}},

	"list_secrets":  {DomainVault, "read", "GET /api/v1/vault/items", []string{"secrets:use"}},
	"use_secret":    {DomainVault, "write", "POST /api/v1/vault/items/{id}/use", []string{"secrets:use"}},
	"read_secret":   {DomainVault, "write", "POST /api/v1/vault/items/{id}/reveal", []string{"secrets:use"}},
	"save_secret":   {DomainVault, "write", "POST /api/v1/vault/items", []string{"secrets:use"}},
	"delete_secret": {DomainVault, "destructive", "DELETE /api/v1/vault/items/{id}", []string{"secrets:use"}},

	"search_api": {DomainAPI, "read", descriptionRoute, nil},
	"call_api":   {DomainAPI, "destructive", descriptionRoute, nil}, // any route the description has
}

// also are the routes a tool does beside its own.
var also = map[string]string{
	"GET /api/v1/inputs/{id}":          "request_input",
	"GET /api/v1/access-requests/{id}": "request_access",
	"POST /api/v1/monitors":            "save_monitor",
	"PUT /api/v1/maintenance/{id}":     "schedule_maintenance",
	"DELETE /api/v1/maintenance/{id}":  "schedule_maintenance",
	"PATCH /api/v1/machines/{name}":    "save_machine",
	"PATCH /api/v1/vault/items/{id}":   "save_secret",
}

// descriptionRoute answers openapi.yaml.
const descriptionRoute = "GET /api/v1/openapi.yaml"

// ToolOf is the MCP tool that does what an operation does (METHOD /path), "" when none does it alone.
func ToolOf(operation string) string {
	if name, ok := also[operation]; ok {
		return name
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		if d := tools[name]; d.rest == operation && d.domain != DomainAPI {
			return name
		}
	}
	return ""
}

// ToolMeta returns the MCP _meta attributes of a registered tool: its area (domain), whether it reads or
// changes (access), the REST route that does the same (rest) and the scopes it needs, any one of them.
func ToolMeta(name string) map[string]any {
	tool, ok := tools[name]
	if !ok {
		return nil
	}
	meta := map[string]any{"domain": tool.domain, "access": tool.access, "rest": tool.rest}
	if len(tool.scopes) > 0 {
		meta["scopes"] = slices.Clone(tool.scopes)
	}
	return meta
}

// MCPPromptArg is an argument of an MCP prompt.
type MCPPromptArg struct {
	Name        string
	Description string
	Required    bool
}

// MCPPromptSpec is an MCP prompt: a workflow a person starts from their MCP client.
type MCPPromptSpec struct {
	Name, Title, Domain, Description string
	Arguments                        []MCPPromptArg
}

// MCPPrompts are the MCP prompts: workflows a person starts from their MCP client (a slash command in
// Claude Code), the same steps beacon-oncall gives an agent it wakes.
func MCPPrompts() []MCPPromptSpec {
	return []MCPPromptSpec{
		{
			Name: "triage_alert", Title: "Triage a firing alert", Domain: DomainAlerts,
			Description: "Investigate an alert from its evidence, look at the machines it names, and leave a finding note.",
			Arguments:   []MCPPromptArg{{Name: "alert_id", Description: "The alert group's id, from list_alerts or the notification", Required: true}},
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
