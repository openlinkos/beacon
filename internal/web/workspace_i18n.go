package web

import (
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/i18n"
)

// probeReasonText localizes raw probe failure codes (e.g. status_503, connection_refused)
// so that neither English nor Chinese views display raw snake_case identifiers.
func (s *Server) probeReasonText(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return ""
	}
	if code, ok := strings.CutPrefix(reason, "status_"); ok {
		if n, err := strconv.Atoi(code); err == nil && n >= 100 && n <= 599 {
			return s.t("HTTP %d", n)
		}
	}
	switch reason {
	case "connection_refused":
		return s.t("Connection refused")
	case "connection_reset":
		return s.t("Connection reset")
	case "dns_failed":
		return s.t("DNS lookup failed")
	case "timeout":
		return s.t("Request timed out")
	case "tls_expired":
		return s.t("TLS certificate expired")
	case "tls_failed":
		return s.t("TLS handshake failed")
	case "body_mismatch":
		return s.t("Response body mismatch")
	case "header_mismatch":
		return s.t("Response header mismatch")
	case "redirect_loop":
		return s.t("Too many redirects")
	case "network_unreachable":
		return s.t("Network unreachable")
	case "host_unreachable":
		return s.t("Host unreachable")
	case "protocol_error":
		return s.t("Protocol error")
	case "bad_status":
		return s.t("Unexpected status code")
	default:
		return strings.ReplaceAll(reason, "_", " ")
	}
}

// auditActionText maps raw audit action identifiers to rigorous, localized operational terms.
func (s *Server) auditActionText(action string) string {
	switch action {
	case "ack":
		return s.t("Acknowledge alert")
	case "silence":
		return s.t("Silence alert")
	case "expire_silence":
		return s.t("End silence")
	case "note", "add_note":
		return s.t("Add alert note")
	case "probe_now":
		return s.t("On-demand probe")
	case "console_sign_in":
		return s.t("Console sign-in")
	case "setup":
		return s.t("Initialise owner account")
	case "setup_link":
		return s.t("Create setup link")
	case "user_join":
		return s.t("Account joined")
	case "user_invite":
		return s.t("Invite member")
	case "user_invite_withdraw":
		return s.t("Withdraw invitation")
	case "user_reset":
		return s.t("Password reset")
	case "user_reset_link":
		return s.t("Create reset link")
	case "user_reset_withdraw":
		return s.t("Withdraw reset link")
	case "user_role":
		return s.t("Change member role")
	case "user_update":
		return s.t("Update member")
	case "user_machines":
		return s.t("Update member machine scope")
	case "user_enable":
		return s.t("Enable member")
	case "user_disable":
		return s.t("Disable member")
	case "user_password":
		return s.t("Change password")
	case "user_profile":
		return s.t("Update profile")
	case "agent_create":
		return s.t("Create agent")
	case "agent_update":
		return s.t("Update agent")
	case "agent_delete":
		return s.t("Delete agent")
	case "agent_token":
		return s.t("Issue agent token")
	case "oauth_allow":
		return s.t("Authorize OAuth client")
	case "oauth_deny":
		return s.t("Deny OAuth client")
	case "oauth_revoke":
		return s.t("Revoke OAuth grant")
	case "oauth_token_revoke":
		return s.t("Revoke OAuth token")
	case "oauth_replay":
		return s.t("OAuth token replay blocked")
	case "ssh_key_add":
		return s.t("Add SSH key")
	case "ssh_key_remove":
		return s.t("Remove SSH key")
	case "token_ssh_key_add":
		return s.t("Add token SSH key")
	case "token_ssh_key_remove":
		return s.t("Remove token SSH key")
	case "token_machines":
		return s.t("Update token machine scope")
	case "token_renew":
		return s.t("Renew token")
	case "token_claim":
		return s.t("Claim legacy token")
	case "revoke_token":
		return s.t("Revoke token")
	case "create_token":
		return s.t("Create token")
	case "enroll":
		return s.t("Enroll gateway node")
	case "enroll_rotate":
		return s.t("Rotate gateway node token")
	case "machine_add":
		return s.t("Add machine")
	case "machine_update":
		return s.t("Update machine")
	case "machine_restore":
		return s.t("Restore machine settings")
	case "machine_remove":
		return s.t("Remove machine")
	case "machine_connector":
		return s.t("Update connector key")
	case "machine_ssh_check":
		return s.t("Check machine SSH")
	case "machine_host_key":
		return s.t("Pin machine host key")
	case "machine_host_key_refused":
		return s.t("Machine host key mismatch")
	case "machine_access_critical":
		return s.t("Grant critical machine access")
	case "machine_access_end":
		return s.t("End machine access")
	case "machine_access_migrate":
		return s.t("Migrate machine access")
	case "ssh_pause":
		return s.t("Pause SSH channel")
	case "ssh_resume":
		return s.t("Resume SSH channel")
	case "ssh_exec":
		return s.t("Run SSH command")
	case "ssh_exec_refused":
		return s.t("Refuse SSH command")
	case "ssh_refused":
		return s.t("Refuse SSH connection")
	case "ssh_subsystem":
		return s.t("Open SSH subsystem")
	case "maintenance_schedule", "maintenance":
		return s.t("Schedule maintenance")
	case "maintenance_end", "end_maintenance":
		return s.t("End maintenance")
	case "share_create", "create_page_link":
		return s.t("Create share link")
	case "share_revoke", "revoke_page_links":
		return s.t("Revoke share links")
	case "config_import", "import":
		return s.t("Import monitoring configuration")
	case "config_put", "put":
		return s.t("Update monitoring configuration")
	case "config_delete", "delete":
		return s.t("Delete monitoring configuration")
	case "config_revert", "revert":
		return s.t("Revert monitoring configuration")
	case "update_settings", "settings.update":
		return s.t("Update system settings")
	case "rotate_rules_token", "settings.rotate_rules_token":
		return s.t("Rotate rule engine token")
	case "credential.create":
		return s.t("Create credential")
	case "credential.update":
		return s.t("Update credential")
	case "credential.rotate":
		return s.t("Rotate credential secret")
	case "credential.delete":
		return s.t("Delete credential")
	case "credential.grant":
		return s.t("Grant credential to agent")
	case "credential.revoke":
		return s.t("Revoke credential grant")
	case "credential.use", "secrets_item_use":
		return s.t("Use credential")
	case "credential.reveal":
		return s.t("Reveal credential")
	case "credential.read":
		return s.t("Agent read credential")
	case "report_agent_run":
		return s.t("Report agent execution")
	case "wake_agent":
		return s.t("Dispatch wake hook")
	case "notify_people":
		return s.t("Send alert notification")
	case "pushover_cancel":
		return s.t("Cancel Pushover emergency")
	case "migrate":
		return s.t("Migrate database")
	case "drill":
		return s.t("Alert Drill")
	case "drill_start":
		return s.t("Start alert drill")
	case "drill_stop":
		return s.t("Stop alert drill")
	default:
		return action
	}
}

func (s *Server) auditDetailText(detail string) string {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		return ""
	}
	switch detail {
	case "seed default probe modules":
		return s.t("Seed default probe modules")
	case "initial reference installation":
		return s.t("Initial reference installation")
	case "revealed secret in console":
		return s.t("Revealed secret in console")
	case "with a password reset":
		return s.t("With password reset")
	case "owner", "operator", "oncall", "viewer":
		return s.roleName(detail)
	case "password":
		return s.t("Password")
	case "api":
		return s.t("HTTPS API")
	case "token":
		return s.t("Bearer / API Token")
	case "ssh":
		return s.t("SSH Private Key / Passphrase")
	case "database":
		return s.t("Database Credential")
	case "note":
		return s.t("Secure Note")
	}
	if ts, ok := strings.CutPrefix(detail, "until "); ok {
		return s.t("Valid until %s", ts)
	}
	if ts, ok := strings.CutPrefix(detail, "with a token, until "); ok {
		return s.t("Token session valid until %s", ts)
	}
	if ts, ok := strings.CutPrefix(detail, "expires "); ok {
		return s.t("Expires %s", ts)
	}
	if left, right, ok := strings.Cut(detail, " expires "); ok {
		return s.t("%s · expires %s", left, right)
	}
	if s.Lang == i18n.ZH {
		fields := strings.Fields(detail)
		if len(fields) >= 3 && (fields[1] == "readonly" || fields[1] == "oncall" || fields[1] == "operator" || fields[1] == "custom") {
			rest := strings.Join(fields[2:], " ")
			switch rest {
			case "all", "all machines":
				rest = s.t("All machines")
			case "none", "no machines":
				rest = s.t("No machines")
			}
			return fields[0] + " · " + s.presetName(fields[1]) + " · " + rest
		}
	}
	return detail
}

func (s *Server) regionText(region string) string {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "overseas":
		return s.t("Overseas")
	case "mainland":
		return s.t("Mainland China")
	case "international", "global":
		return s.t("Global")
	default:
		return region
	}
}

func (s *Server) changeKindText(kind string) string {
	switch kind {
	case "deploy":
		return s.t("deploy")
	case "start":
		return s.t("start")
	case "drill":
		return s.t("drill")
	case "rollback":
		return s.t("rollback")
	case "config":
		return s.t("config")
	case "change":
		return s.t("change")
	default:
		return kind
	}
}

func (s *Server) configKindText(kind string) string {
	switch kind {
	case "location", "locations":
		return s.t("Probe location")
	case "heartbeat", "heartbeats":
		return s.t("Heartbeat")
	case "resource", "resources":
		return s.t("Expiring resource")
	case "targets":
		return s.t("Target set")
	case "module", "modules":
		return s.t("Probe module")
	case "status_page", "status_pages":
		return s.t("Status page")
	default:
		return kind
	}
}

func (s *Server) configOpText(op string) string {
	switch op {
	case "added":
		return s.t("Add item")
	case "changed", "put":
		return s.t("Modify item")
	case "removed", "delete":
		return s.t("Remove item")
	case "import":
		return s.t("Import items")
	case "revert":
		return s.t("Revert version")
	default:
		return op
	}
}

// localizeCapabilities says the tools' and prompts' texts in the console's words and language.
func (s *Server) localizeCapabilities(caps api.Capabilities) api.Capabilities {
	for i := range caps.Domains {
		d := &caps.Domains[i]
		for j := range d.Operations {
			op := &d.Operations[j]
			op.Summary = s.toolSummaryText(op.Tool, op.Summary)
			op.UnavailableReason = s.unavailableReasonText(op.UnavailableReason)
		}
	}
	for i := range caps.Prompts {
		pr := &caps.Prompts[i]
		switch pr.Name {
		case "triage_alert":
			pr.Title = s.t("Triage firing alert")
			pr.Description = s.t("Collect evidence and timeline, correlate recent changes, inspect machines read-only and post findings.")
		case "verify_recovery":
			pr.Title = s.t("Verify service recovery")
			pr.Description = s.t("Run multi-location on-demand checks bound to the incident episode and record verification notes.")
		case "fleet_health":
			pr.Title = s.t("Fleet health review")
			pr.Description = s.t("Review active alerts, probe locations, enrolled machines, silences, maintenance and recent changes.")
		case "shift_handover":
			pr.Title = s.t("Shift handover summary")
			pr.Description = s.t("Summarise active alerts, recent episodes, machine sessions, changes and upcoming maintenance.")
		case "onboard_monitor":
			pr.Title = s.t("Onboard HTTP monitor")
			pr.Description = s.t("Add or update an HTTP monitor with version locking and verify via on-demand probing.")
		}
	}
	return caps
}

func (s *Server) toolSummaryText(tool, fallback string) string {
	switch tool {
	case "status_summary":
		return s.t("Alerting pipeline state, notification routes and firing counts by severity.")
	case "list_alerts":
		return s.t("List firing alert groups or all groups from the last 7 days.")
	case "get_alert":
		return s.t("Read one alert group's labels, acknowledgement, silence, notes and hook calls.")
	case "get_evidence":
		return s.t("Gather multi-location probe failures, linked machines, related alerts, changes and sessions.")
	case "get_timeline":
		return s.t("Read chronological incident events including changes, sessions, notifications, notes and checks.")
	case "list_incident_episodes":
		return s.t("List open and resolved alert episodes by start time within up to 31 days.")
	case "list_incident_outcomes":
		return s.t("List retained resolved incident records filtered by severity, time, origin and evidence.")
	case "get_incident_outcome":
		return s.t("Inspect one resolved episode's participation, hook deliveries and passing checks.")
	case "list_changes":
		return s.t("List reported deployment, CI and Flux change events.")
	case "list_silences":
		return s.t("List active and pending alert silences.")
	case "ack_alert":
		return s.t("Acknowledge a firing alert group with an optional note.")
	case "add_note":
		return s.t("Post a note on an alert group (prefix 'public:' for public status pages).")
	case "silence_alert":
		return s.t("Silence a firing alert group for up to 24 hours with a reason.")
	case "expire_silence":
		return s.t("End an active silence immediately.")
	case "check_drill_hook":
		return s.t("Verify a named wake hook's signing secret, filters and critical chat route.")
	case "report_agent_run":
		return s.t("Report execution state and exit code for an assigned on-call wake delivery.")
	case "probe_now":
		return s.t("Trigger immediate multi-location checks for an alert, target or service.")
	case "get_config":
		return s.t("Read monitoring configuration items and current version.")
	case "put_config":
		return s.t("Create or update one monitoring configuration item with version check.")
	case "set_target_machine":
		return s.t("Assign or clear the designated machine for an HTTP target group.")
	case "delete_config":
		return s.t("Delete one monitoring configuration item.")
	case "list_config_changes":
		return s.t("List versioned monitoring configuration changes.")
	case "get_config_change":
		return s.t("Inspect before/after values of one configuration version.")
	case "revert_config_change":
		return s.t("Revert a configuration version as a new audited commit.")
	case "get_ssh_status":
		return s.t("Read SSH channel state, public address, host key and user CA public key.")
	case "list_machines":
		return s.t("List enrolled machines, reachability, connector status and SSH jump configuration.")
	case "check_machine_ssh":
		return s.t("Verify route, pinned host key and certificate authentication on a machine.")
	case "run_command":
		return s.t("Run a shell command on an enrolled machine with recorded session output.")
	case "search_files":
		return s.t("Search text files under an absolute directory on a machine.")
	case "read_file":
		return s.t("Read numbered lines from a text file on a machine.")
	case "write_file":
		return s.t("Write a text file (up to 1 MiB) on a machine.")
	case "edit_file":
		return s.t("Replace an exact string in a text file on a machine.")
	case "list_sessions":
		return s.t("List recorded SSH and tool sessions within your machine scope.")
	case "get_session":
		return s.t("Read session transcript, command index and recording state.")
	case "add_machine":
		return s.t("Enrol a direct or NAT connector machine and pin its host key.")
	case "update_machine":
		return s.t("Update machine OS account, critical flag or note.")
	case "machine_history":
		return s.t("List metadata version history for an enrolled machine.")
	case "restore_machine":
		return s.t("Restore machine metadata from a previous version.")
	case "set_machine_connector":
		return s.t("Set or rotate the outbound SSH public key for a NAT connector machine.")
	case "remove_machine":
		return s.t("Remove an enrolled machine while keeping recorded sessions.")
	case "pause_ssh":
		return s.t("Pause agent SSH access and close active agent sessions immediately.")
	case "resume_ssh":
		return s.t("Resume agent SSH access (requires a signed-in person).")
	case "get_status_page":
		return s.t("Read live state, 90-day component availability, incidents and maintenance of a status page.")
	case "list_maintenance":
		return s.t("List scheduled, active and completed maintenance windows.")
	case "schedule_maintenance":
		return s.t("Schedule a maintenance window and silence affected services.")
	case "end_maintenance":
		return s.t("End an active maintenance window or cancel a scheduled one.")
	case "describe_capabilities":
		return s.t("Describe what Beacon offers and which of it the caller may use.")
	case "whoami":
		return s.t("Inspect caller identity, owner, preset, effective scopes, machines and credential expiry.")
	case "renew_token":
		return s.t("Renew your token for a new secret; the old one keeps working for 10 minutes.")
	case "revoke_token":
		return s.t("Revoke an agent or SSH token within your access bounds.")
	case "enroll_node":
		return s.t("Issue or rotate the write credential of a probe location, a host or a heartbeat, or the rule engine's token.")
	case "list_agents":
		return s.t("List the agents you own or manage.")
	case "get_agent":
		return s.t("Read one agent's permissions, machine access, tokens, OAuth sign-ins and SSH keys.")
	case "create_agent":
		return s.t("Make an agent within its owner's role and your own access.")
	case "update_agent":
		return s.t("Change an agent's preset, custom permissions or machine access.")
	case "delete_agent":
		return s.t("Delete an agent and end all its tokens, sign-ins and keys at once.")
	case "list_ssh_keys":
		return s.t("List your registered SSH public keys.")
	case "add_ssh_key":
		return s.t("Register an SSH public key for native ssh, scp, sftp and rsync.")
	case "remove_ssh_key":
		return s.t("Remove an SSH public key by fingerprint.")
	case "list_users":
		return s.t("List member accounts, pending invitations and reset links.")
	case "invite_user":
		return s.t("Create a 24-hour invitation link for a new member.")
	case "withdraw_link":
		return s.t("Withdraw a pending invitation or password reset link.")
	case "list_audit":
		return s.t("Query the hash-chained audit log of recorded operations.")
	case "get_settings":
		return s.t("Read runtime system settings and configured secret status.")
	case "update_settings":
		return s.t("Validate, save and hot-reload runtime system settings and secrets.")
	case "rotate_rules_token":
		return s.t("Rotate the rule engine's token.")
	case "create_share_link":
		return s.t("Create a revocable view-only share link for an alert or session.")
	case "revoke_share_links":
		return s.t("Revoke outstanding share links for an alert or session.")
	case "list_team_credentials":
		return s.t("List metadata for credentials granted to the caller.")
	case "use_team_credential":
		return s.t("Execute the configured HTTPS request for a granted credential without exposing its secret.")
	case "read_team_credential":
		return s.t("Read a granted credential's secret when permitted by policy, recording the reason in audit.")
	default:
		return fallback
	}
}

func (s *Server) unavailableReasonText(reason string) string {
	if reason == "" {
		return ""
	}
	if scopes, ok := strings.CutPrefix(reason, "requires scope "); ok {
		return s.t("Requires permission: %s", strings.ReplaceAll(scopes, " or ", " / "))
	}
	if scopes, ok := strings.CutPrefix(reason, "requires scopes: "); ok {
		return s.t("Requires permissions: %s", scopes)
	}
	switch reason {
	case "the SSH channel is disabled on this Beacon instance":
		return s.t("SSH channel is disabled")
	case "database-managed configuration is not enabled on this instance":
		return s.t("Monitoring configuration is unavailable")
	case "system settings management is not enabled on this instance":
		return s.t("System settings are unavailable")
	case "public status pages are not enabled on this instance":
		return s.t("Status pages are unavailable")
	case "on-demand probing requires the probe gateway on this instance":
		return s.t("Probe gateway is disabled")
	case "the team credential store is not enabled on this instance":
		return s.t("Credential vault is unavailable")
	case "signed share links are not configured on this instance":
		return s.t("Share links are unavailable")
	case "agent SSH access is currently paused":
		return s.t("Agent SSH access is paused")
	case "requires a person account or standalone administration credential, not a delegated agent":
		return s.t("Not available to agents")
	case "delegated agents cannot manage agent identities":
		return s.t("Agents cannot manage agents")
	case "requires a person account or a standalone credential with accounts:write":
		return s.t("Requires a member account or accounts:write")
	case "requires a person signed in, or beacon on the host":
		return s.t("Requires a signed-in member")
	default:
		return reason
	}
}

func (s *Server) workspaceLabelsMap() map[string]string {
	return map[string]string{
		// Shell & Navigation
		"overview":          s.t("Overview"),
		"navOperations":     s.t("Monitoring"),
		"navInfrastructure": s.t("Infrastructure"),
		"navIdentity":       s.t("Access"),
		"navConnect":        s.t("Connect"),
		"navAdministration": s.t("Administration"),
		"alerts":            s.t("Alerts"),
		"incidents":         s.t("Incident history"),
		"silencesNav":       s.t("Silences"),
		"monitors":          s.t("Monitors"),
		"locations":         s.t("Probe locations"),
		"statusPages":       s.t("Status pages"),
		"maintenance":       s.t("Maintenance"),
		"machines":          s.t("Machines"),
		"sessions":          s.t("Sessions"),
		"sshKeys":           s.t("SSH Keys"),
		"members":           s.t("People"),
		"agents":            s.t("Agents"),
		"tokens":            s.t("Tokens"),
		"credentials":       s.t("Credentials"),
		"mcp":               s.t("MCP"),
		"api":               s.t("API"),
		"audit":             s.t("Audit Log"),
		"changesNav":        s.t("Changes"),
		"settings":          s.t("Settings"),
		"myAccount":         s.t("My Account"),
		"docs":              s.t("Documentation"),
		"publicHome":        s.t("Public status"),
		"menu":              s.t("Menu"),
		"signOut":           s.t("Sign out"),
		"skip":              s.t("Skip to content"),
		"search":            s.t("Search"),
		"quickJump":         s.t("Quick jump"),
		"jumpPlaceholder":   s.t("Search pages, machines or tools…"),
		"noJumpResults":     s.t("No matching items"),
		"theme":             s.t("Theme"),
		"themeLight":        s.t("Light"),
		"themeDark":         s.t("Dark"),
		"themeSystem":       s.t("System"),
		"language":          s.t("Language"),
		"langSwitch":        s.t("EN / ZH"),
		"sshPausedBanner":   s.t("Agent SSH access is paused"),
		"loading":           s.t("Loading…"),
		"loadError":         s.t("Failed to load data"),
		"saved":             s.t("Saved"),
		"deleted":           s.t("Deleted"),
		"copied":            s.t("Copied"),
		"copy":              s.t("Copy"),
		"copyFailed":        s.t("Copy failed"),
		"refresh":           s.t("Refresh"),
		"save":              s.t("Save"),
		"cancel":            s.t("Cancel"),
		"create":            s.t("Create"),
		"add":               s.t("Add"),
		"edit":              s.t("Edit"),
		"delete":            s.t("Delete"),
		"remove":            s.t("Remove"),
		"close":             s.t("Close"),
		"confirm":           s.t("Confirm"),
		"actions":           s.t("Actions"),
		"status":            s.t("Status"),
		"state":             s.t("State"),
		"name":              s.t("Name"),
		"kind":              s.t("Type"),
		"note":              s.t("Note"),
		"time":              s.t("Time"),
		"since":             s.t("Since"),
		"expires":           s.t("Expires"),
		"created":           s.t("Created"),
		"version":           s.t("Version"),
		"none":              s.t("None"),
		"yes":               s.t("Yes"),
		"no":                s.t("No"),
		"all":               s.t("All"),
		"filters":           s.t("Filters"),
		"clearFilters":      s.t("Clear"),
		"prev":              s.t("Previous"),
		"next":              s.t("Next"),
		"noMatches":         s.t("No matching records"),
		"failed":            s.t("Request failed"),
		"back":              s.t("Back"),

		// Overview
		"kpiSessionsToday": s.t("Sessions (24h)"),
		"calm":             s.t("All systems operational"),
		"notifications":    s.t("Notification Channels"),
		"openAlert":        s.t("View"),
		"recentSessions":   s.t("Recent Sessions"),
		"noSessions":       s.t("No recorded sessions"),
		"changes":          s.t("Recent Changes"),
		"noChanges":        s.t("No change events"),

		// Alerts, History & Silences
		"title":             s.t("Alert"),
		"severity":          s.t("Severity"),
		"service":           s.t("Service"),
		"timeline":          s.t("Timeline"),
		"notes":             s.t("Notes"),
		"ack":               s.t("Acknowledge"),
		"takeOver":          s.t("Take over"),
		"silence":           s.t("Silence"),
		"endSilence":        s.t("End silence"),
		"probeNow":          s.t("Probe now"),
		"addNote":           s.t("Post note"),
		"silenced":          s.t("Silenced"),
		"acknowledged":      s.t("Acknowledged"),
		"duration":          s.t("Duration"),
		"reason":            s.t("Reason"),
		"location":          s.t("Location"),
		"result":            s.t("Result"),
		"target":            s.t("Target"),
		"shareLink":         s.t("Share link"),
		"createShareLink":   s.t("Create share link"),
		"revokeShareLinks":  s.t("Revoke share links"),
		"noIncidentHistory": s.t("No resolved incidents"),
		"changed":           s.t("Incident state changed; reload before retrying."),

		// Service Monitors & Configuration
		"endpointUrl":     s.t("Endpoint URL"),
		"region":          s.t("Region"),
		"network":         s.t("Network"),
		"reporting":       s.t("Reporting"),
		"standby":         s.t("Standby"),
		"rotateNodeToken": s.t("Rotate Token"),
		"timeout":         s.t("Timeout"),
		// Status Pages & Maintenance
		"components": s.t("Components"),
		"publicUrl":  s.t("Public URL"),
		"startsAt":   s.t("Starts"),
		"endsAt":     s.t("Ends"),
		// Machines, Web Terminal, Sessions & SSH Keys
		"addMachine":         s.t("Add Machine"),
		"openTerminal":       s.t("Web Terminal"),
		"cliSsh":             s.t("CLI SSH"),
		"checkSsh":           s.t("Verify SSH"),
		"pauseSsh":           s.t("Pause Agent SSH"),
		"resumeSsh":          s.t("Resume Agent SSH"),
		"address":            s.t("Address"),
		"osUser":             s.t("OS Account"),
		"critical":           s.t("Critical"),
		"connectionMode":     s.t("Connection Mode"),
		"modeDirect":         s.t("Direct SSH"),
		"modeConnector":      s.t("NAT Outbound Connector"),
		"hostKey":            s.t("Host Key"),
		"connectorKey":       s.t("Connector Public Key"),
		"repinHostKey":       s.t("Re-pin Host Key"),
		"setupScript":        s.t("Host Trust Setup Script"),
		"replay":             s.t("Replay"),
		"transcript":         s.t("Command Transcript"),
		"downloadCast":       s.t("Download .cast"),
		"terminalConnected":  s.t("Connected"),
		"terminalClosed":     s.t("Disconnected"),
		"terminalReconnect":  s.t("Reconnect"),
		"terminalFullscreen": s.t("Fullscreen"),
		"exitFullscreen":     s.t("Exit Fullscreen"),
		"personalSshKeys":    s.t("Personal SSH Keys"),
		"agentSshKeys":       s.t("Agent SSH Keys"),
		"platformSshCa":      s.t("Platform Host & User CA Keys"),
		"sshJumpConfig":      s.t("CLI Jump Host Config (~/.ssh/beacon-personal.conf)"),
		"addSshKey":          s.t("Add SSH Key"),
		"publicKey":          s.t("Public Key"),
		"fingerprint":        s.t("Fingerprint"),
		"holder":             s.t("Holder"),
		"noMachines":         s.t("No enrolled machines"),
		"noSshKeys":          s.t("No SSH public keys"),

		// People, agents, tokens and connecting
		"createAgent":       s.t("Create Agent"),
		"role":              s.t("Role"),
		"owner":             s.t("Owner"),
		"issueToken":        s.t("Issue Token"),
		"resetPassword":     s.t("Reset Password"),
		"withdraw":          s.t("Withdraw"),
		"revoke":            s.t("Revoke"),
		"username":          s.t("Username"),
		"displayName":       s.t("Display Name"),
		"currentPassword":   s.t("Current Password"),
		"newPassword":       s.t("New Password"),
		"confirmPassword":   s.t("Confirm Password"),
		"changePassword":    s.t("Update Password"),
		"oneTimeSecret":     s.t("One-Time Secret"),
		"mcpHub":            s.t("Connect an Agent"),
		"tools":             s.t("Tools"),
		"availableOnly":     s.t("Available to me"),
		"openApiSpec":       s.t("OpenAPI Spec"),
		"accessWrite":       s.t("Write"),
		"accessDestructive": s.t("Destructive"),

		// Credentials
		"addCredential":  s.t("Add Credential"),
		"editCredential": s.t("Edit Credential"),
		"vault":          s.t("Vault"),
		"secretValue":    s.t("Secret Value"),
		"newSecretValue": s.t("New Secret Value (leave blank to keep)"),
		"url":            s.t("Service URL"),
		"httpsEndpoint":  s.t("HTTPS Endpoint"),
		"httpMethod":     s.t("HTTP Method"),
		"headerName":     s.t("Header Name"),
		"grantAgent":     s.t("Grant Agent"),
		"grantMode":      s.t("Grant Mode"),
		"revealSecret":   s.t("Reveal"),
		"testEndpoint":   s.t("Test HTTPS"),
		"kindPassword":   s.t("Password"),
		"kindApi":        s.t("HTTPS API"),
		"kindToken":      s.t("Bearer / API Token"),
		"kindSsh":        s.t("SSH Private Key / Passphrase"),
		"kindDatabase":   s.t("Database Credential"),
		"kindNote":       s.t("Secure Note"),

		// Audit & System Settings
		"tabAuditLog":        s.t("Audit Log"),
		"tabDeployChanges":   s.t("Change Events"),
		"tabConfigVersions":  s.t("Config Versions"),
		"actor":              s.t("Actor"),
		"action":             s.t("Action"),
		"via":                s.t("Channel"),
		"detail":             s.t("Detail"),
		"revert":             s.t("Revert"),
		"tabGeneralSettings": s.t("General & Network"),
		"tabRoutingSettings": s.t("Alert Routing"),
		"tabNotifySettings":  s.t("Notifications & Wake Hooks"),
		"tabStorageSettings": s.t("Storage & Retention"),
		"tabDrill":           s.t("Alert Drill"),
		"configured":         s.t("Configured"),
		"notConfigured":      s.t("Not set"),
		"clearSecret":        s.t("Clear stored secret"),
		"rotateRulesToken":   s.t("Rotate Rule Engine Token"),
		"startDrill":         s.t("Start Drill"),
		"stopDrill":          s.t("Stop Drill"),

		// Sign-in & Extended Labels
		"signInHeadline":        s.t("Operations infrastructure for people and AI agents"),
		"signInTagline":         s.t("Unified monitoring, SSH jump host, credential custody and full audit."),
		"highlightProbe":        s.t("Multi-location probing"),
		"highlightSSH":          s.t("5-min SSH certificates"),
		"highlightMCP":          s.t("Native MCP + OAuth 2.1"),
		"connectionInterrupted": s.t("Connection interrupted"),
		"signIn":                s.t("Sign in"),
		"backHome":              s.t("Public status"),
		"severityCritical":      s.t("Critical"),
		"severityWarning":       s.t("Warning"),
		"severityInfo":          s.t("Info"),
		"addHeartbeat":          s.t("Add heartbeat"),
		"editHeartbeat":         s.t("Edit heartbeat"),
		"addTargetSet":          s.t("Add target set"),
		"editTargetSet":         s.t("Edit target set"),
		"componentGroup":        s.t("Group"),
		"machineHistory":        s.t("Settings History"),
		"restoreVersion":        s.t("Restore"),
		"recentCommands":        s.t("Recent Commands"),
		"command":               s.t("Command"),
		"exitCode":              s.t("Exit"),
		"startedAt":             s.t("Started"),
		"endedAt":               s.t("Ended"),
		"customScopes":          s.t("Custom Scopes"),
		"feishuOpenId":          s.t("Feishu Open ID"),
		"passwordMismatch":      s.t("New passwords do not match"),
		"timezone":              s.t("Timezone"),
		"trustedProxies":        s.t("Trusted Reverse Proxies (CIDR, one per line)"),
		"sshPublicAddress":      s.t("SSH Public Address (host:port)"),
		"sshSourceCidrs":        s.t("Allowed SSH Source CIDRs (one per line)"),
		"sshRetention":          s.t("Session Retention"),
		"brandTitle":            s.t("Console & Status Title"),
		"poweredBy":             s.t("Show Beacon Attribution"),
		"vmUrl":                 s.t("VictoriaMetrics URL"),
		"vmUsername":            s.t("VictoriaMetrics Username"),
		"vmPassword":            s.t("VictoriaMetrics Password"),
		"oauthClientDocs":       s.t("Allow HTTPS OAuth Client Metadata"),
		"allowedHosts":          s.t("Credential Allowed Hosts (one per line)"),
		"grafanaUrl":            s.t("Grafana Service URL Template"),
		"runbookUrl":            s.t("Runbook URL Template"),
		"shareLinkTtl":          s.t("Share Link TTL"),
		"ackTtl":                s.t("Acknowledgement TTL"),
		"groupBy":               s.t("Group By Labels (comma-separated)"),
		"groupWait":             s.t("Initial Group Wait"),
		"groupInterval":         s.t("Group Update Interval"),
		"resolveTimeout":        s.t("Resolve Timeout"),
		"escalationPolicy":      s.t("Escalation Policy"),
		"primaryChannel":        s.t("Primary Channel"),
		"channelNone":           s.t("None"),
		"feishuBuzzDelay":       s.t("Feishu Buzz Delay"),
		"pushoverDelay":         s.t("Pushover Delay"),
		"barkDelay":             s.t("Bark Delay"),
		"feishuApp":             s.t("Feishu App"),
		"feishuGroupBot":        s.t("Feishu Group Bot"),
		"slackWebhook":          s.t("Slack Incoming Webhook"),
		"signedWebhook":         s.t("Signed Notification Webhook"),
		"pushover":              s.t("Pushover Emergency"),
		"bark":                  s.t("Bark Push"),
		"healthchecks":          s.t("Healthchecks Dead-Man Switch"),
		"wakeHooks":             s.t("Agent Wake Hooks"),
		"addWakeHook":           s.t("Add Wake Hook"),
		"editWakeHook":          s.t("Edit Wake Hook"),
		"hookKindWebhook":       s.t("Signed Webhook"),
		"hookKindGithub":        s.t("GitHub Workflow Dispatch"),
		"signingSecret":         s.t("Signing Secret / Token"),
		"customHeaders":         s.t("Custom Headers (Name: value)"),
		"servicePattern":        s.t("Service Regex"),
		"sendResolved":          s.t("Notify on Recovery"),
		"s3Storage":             s.t("S3 Object Storage"),
		"localStorage":          s.t("Local Directory"),
		"auditRetention":        s.t("Audit Retention"),
		"checkpointInterval":    s.t("Audit Checkpoint Interval"),
		"incidentRetention":     s.t("Incident History Retention"),
		"changesRetention":      s.t("Change Event Retention"),
		"ruleEngineToken":       s.t("Rule Engine Alert Token"),
		"drillActive":           s.t("Alert Drill Active"),
		"drillIdle":             s.t("Idle"),
		"loadMore":              s.t("Load More"),
		"viewDiff":              s.t("Inspect"),
		"description":           s.t("Description"),
		"hours":                 s.t("Duration (hours)"),
		"sshAndVm":              s.t("SSH & Metrics Backend"),
		"feishuDomain":          s.t("Platform"),
		"feishuCallback":        s.t("Callback Mode"),
		"feishuChatId":          s.t("Alert Group Chat ID"),
		"monthlyBudget":         s.t("Monthly API Budget"),
		"feishuAppId":           s.t("Feishu App ID"),
		"feishuAppSecret":       s.t("Feishu App Secret"),
		"verificationToken":     s.t("Verification Token"),
		"encryptKey":            s.t("Encryption Key"),
		"pushoverUserKey":       s.t("Pushover User Key"),
		"pushoverApiToken":      s.t("Pushover App Token"),
		"s3Bucket":              s.t("Bucket"),
		"s3AccessKeyId":         s.t("S3 Access Key ID"),
		"s3SecretAccessKey":     s.t("S3 Secret Access Key"),
		"ghRepository":          s.t("GitHub Repository"),
		"ghWorkflow":            s.t("Workflow File"),
		"resDomain":             s.t("Domain"),
		"resCert":               s.t("Certificate"),
		"langZh":                s.t("Chinese (zh)"),
		"langEn":                s.t("English (en)"),
		"feishuCn":              s.t("Feishu (open.feishu.cn)"),
		"feishuLark":            s.t("Lark (open.larksuite.com)"),
		"cbWebsocket":           s.t("Long connection (WebSocket)"),
		"cbHttp":                s.t("HTTP callback"),
		"min24Chars":            s.t("At least 24 characters"),

		// access and connect
		"inviteMember":        s.t("Invite a person"),
		"inviteHelp":          s.t("The link works once, within 24 hours. Send it to the person yourself."),
		"inviteLink":          s.t("Invitation link"),
		"resetLink":           s.t("Password reset link"),
		"shownOnce":           s.t("Shown only this once; Beacon keeps only a hash of it."),
		"pendingLinks":        s.t("Pending links"),
		"linkFor":             s.t("For"),
		"createdBy":           s.t("Made by"),
		"lastSignIn":          s.t("Last sign-in"),
		"disabled":            s.t("Disabled"),
		"disableThisAccount":  s.t("Disable this account"),
		"noAgents":            s.t("No agents yet. An agent acts for one person and never does more than that person's role allows."),
		"createAgentHint":     s.t("Claude Code and Codex need no token: add Beacon to the client and sign in from it (see the MCP page)."),
		"agentName":           s.t("Agent name"),
		"agentNameHint":       s.t("2 to 40 lower-case letters, digits, dots, dashes and underscores; the audit log names it with you, as you / name."),
		"tokenExpiresAfter":   s.t("Token expires after"),
		"machineAccess":       s.t("Machine access"),
		"allMachines":         s.t("All machines that are not critical, including ones added later"),
		"noMachineOptions":    s.t("There are no machines available to select."),
		"connectsWith":        s.t("Connects with"),
		"lastActive":          s.t("Last active"),
		"mayDo":               s.t("What it may do"),
		"inAuditLog":          s.t("In the audit log"),
		"renewed":             s.t("Renewed"),
		"expired":             s.t("Expired"),
		"newToken":            s.t("New token"),
		"agentNoTokens":       s.t("No tokens. A script or a CI job needs one; Claude Code and Codex sign in instead."),
		"oauthSignIns":        s.t("OAuth sign-ins"),
		"oauthHelp":           s.t("Add Beacon to the client, then sign in from it: your browser opens here and you allow it as one of your agents. No token to copy."),
		"client":              s.t("Client"),
		"allowed":             s.t("Allowed"),
		"lastUsed":            s.t("Last used"),
		"added":               s.t("Added"),
		"agentNoKeys":         s.t("No SSH keys. With one, the agent uses its own ssh, scp and rsync."),
		"publicKeyHint":       s.t("An authorized_keys line, such as the content of ~/.ssh/id_ed25519.pub; never a private key."),
		"sshConfigFor":        s.t("For its own ssh, scp and rsync"),
		"deleteAgent":         s.t("Delete the agent"),
		"deleteAgentHint":     s.t("Deleting ends every token, OAuth sign-in and key of the agent at once; what it did stays on record."),
		"purpose":             s.t("Purpose"),
		"revokeOnHost":        s.t("Revoked on the host"),
		"convertToAgent":      s.t("Convert to agent"),
		"convertHelp":         s.t("The token becomes an agent of the person you choose. It keeps its secret and expiry; from then on that person's role limits what it may do."),
		"noTokens":            s.t("No tokens here. An agent's tokens are on its page; to give a program access, make an agent."),
		"enrolmentNote":       s.t("The write credentials of probe locations and heartbeats are managed on their pages:"),
		"accountSshKeysHelp":  s.t("For ssh, scp and rsync to machines through Beacon."),
		"accountAgentsHelp":   s.t("Agents act for you and never do more than your role allows."),
		"agentPolicy":         s.t("Agent access"),
		"policyNever":         s.t("Agents may not use it"),
		"policyUse":           s.t("Agents may send HTTPS requests with it"),
		"policyRead":          s.t("Agents may read it (recorded)"),
		"modeUse":             s.t("Send HTTPS requests"),
		"modeRead":            s.t("Read the secret"),
		"agentsWithAccess":    s.t("Agents allowed"),
		"accessHistory":       s.t("Access History"),
		"credential":          s.t("Credential"),
		"noCredentialHistory": s.t("Nobody has used a credential yet."),
		"connectClient":       s.t("Connect a client"),
		"otherClients":        s.t("Other MCP clients"),
		"mcpTokenHint":        s.t("A program that cannot sign in sends an agent's token in the Authorization header instead; tokens are on each agent's page:"),
		"notForYou":           s.t("Not available"),
		"prompts":             s.t("Prompts"),
		"baseUrl":             s.t("Base URL"),
		"example":             s.t("Example"),
		"apiAuthHint":         s.t("Every request sends a token in the Authorization header. An agent's token is on its page; other tokens are on the Tokens page:"),
		"apiErrorsHint":       s.t("Errors come back as JSON with a message and a stable code; the codes are listed in the OpenAPI document."),
		"endpoints":           s.t("Endpoints"),
		"profile":             s.t("Profile"),
		"preset":              s.t("Permission preset"),
		"namedMachines":       s.t("Selected machines"),
		"noCredentials":       s.t("No credentials yet. Keep passwords, keys and API secrets here; agents use one only as you allow."),

		// monitoring
		"noFiringAlerts":            s.t("No firing alerts"),
		"noUnacknowledgedAlerts":    s.t("No unacknowledged alerts"),
		"noResolvedAlerts":          s.t("No resolved alerts"),
		"noAlerts":                  s.t("No alerts"),
		"incident":                  s.t("Incident"),
		"resolvedAt":                s.t("Resolved at"),
		"latestRecheck":             s.t("Latest on-demand check"),
		"allSeverities":             s.t("All severities"),
		"resolvedWithin":            s.t("Resolved within"),
		"allRetained":               s.t("All retained incidents"),
		"last7Days":                 s.t("Last 7 days"),
		"last30Days":                s.t("Last 30 days"),
		"newestIncidents":           s.t("Newest incidents"),
		"olderIncidents":            s.t("Older incidents"),
		"exercise":                  s.t("Verified exercise"),
		"incidentGone":              s.t("This incident is no longer kept in history"),
		"noSilencesYet":             s.t("No active silences. An alert is silenced from its own page."),
		"incidentResponse":          s.t("Incident response"),
		"checkNow":                  s.t("Check now"),
		"checkResults":              s.t("Check results"),
		"noCheckResults":            s.t("No check results yet"),
		"noIncidentSessions":        s.t("No sessions during this incident"),
		"noNotesYet":                s.t("No notes yet"),
		"silenceFor":                s.t("Silence for"),
		"hour1":                     s.t("1 hour"),
		"hours2":                    s.t("2 hours"),
		"hours4":                    s.t("4 hours"),
		"hours8":                    s.t("8 hours"),
		"hours24":                   s.t("24 hours"),
		"typeHttp":                  s.t("HTTP"),
		"heartbeats":                s.t("Heartbeats"),
		"expiringResources":         s.t("Expiring resources"),
		"addHttpMonitor":            s.t("Add HTTP monitor"),
		"editHttpMonitor":           s.t("Edit HTTP monitor"),
		"serviceName":               s.t("Service name"),
		"checkProfile":              s.t("Check profile"),
		"designatedMachineCol":      s.t("Designated machine"),
		"designatedMachineOptional": s.t("Designated machine (optional)"),
		"lastCheckedAt":             s.t("Last checked"),
		"noHttpMonitors":            s.t("No HTTP monitors yet. Add one to check a URL from your probe locations."),
		"noHttpMonitorsNoLocations": s.t("No HTTP monitors yet. Add a probe location first: HTTP monitors are checked from there."),
		"maxInterval":               s.t("Max interval"),
		"lastSuccessAt":             s.t("Last success"),
		"machineOptional":           s.t("Machine (optional)"),
		"noHeartbeatsYet":           s.t("No heartbeats yet. Add one for a scheduled job that must report success in time."),
		"tokenCol":                  s.t("Token"),
		"enrol":                     s.t("Enrol"),
		"rotateToken":               s.t("Rotate token"),
		"notEnrolled":               s.t("Not enrolled"),
		"tokenOnce":                 s.t("Copy the token now: it is not shown again."),
		"probeInstallHint":          s.t("On the probe's machine, save the token as /etc/beacon-probe/token, then start the probe against Beacon's gateway (port 17006):"),
		"heartbeatReportHint":       s.t("When the job succeeds, report it with this token:"),
		"addExpiring":               s.t("Add expiring resource"),
		"editExpiring":              s.t("Edit expiring resource"),
		"expiryDate":                s.t("Expiry date"),
		"resServer":                 s.t("Server"),
		"resToken":                  s.t("Token"),
		"resService":                s.t("Service"),
		"noExpiringYet":             s.t("No expiring resources yet. Add a domain, certificate or server to be warned before it lapses."),
		"checkCoverage":             s.t("Check coverage"),
		"checkedTargets":            s.t("Checked targets"),
		"addProbeLocation":          s.t("Add probe location"),
		"editProbeLocation":         s.t("Edit probe location"),
		"idField":                   s.t("ID"),
		"regionMainland":            s.t("Mainland China"),
		"regionOverseas":            s.t("Overseas"),
		"notReporting":              s.t("Not reporting"),
		"lastReport":                s.t("Last report"),
		"noLocationsYet":            s.t("No probe locations yet. Add one, then enrol the probe that runs there."),
		"checkProfiles":             s.t("Check profiles"),
		"targetSets":                s.t("Target sets"),
		"addCheckProfile":           s.t("Add check profile"),
		"editCheckProfile":          s.t("Edit check profile"),
		"configJson":                s.t("Configuration (JSON)"),
		"noCheckProfiles":           s.t("No check profiles yet. Add one to say how targets are checked."),
		"noTargetSets":              s.t("No target sets yet. Add one to say what the probe locations check."),
		"createStatusPageAction":    s.t("Create status page"),
		"editStatusPageAction":      s.t("Edit status page"),
		"viewPublicPage":            s.t("View public page"),
		"pageTitle":                 s.t("Title"),
		"firstComponent":            s.t("First component"),
		"openIncidents":             s.t("Open incidents"),
		"noStatusPagesYet":          s.t("No status pages yet. Create one to show the public how your services are doing."),
		"addComponentAction":        s.t("Add component"),
		"editComponent":             s.t("Edit component"),
		"noComponents":              s.t("This page has no components yet"),
		"availability90":            s.t("90-day availability"),
		"atomFeed":                  s.t("Atom feed"),
		"svgBadgeLink":              s.t("SVG badge"),
		"scheduleMaintenanceAction": s.t("Schedule maintenance"),
		"endNow":                    s.t("End now"),
		"affectedServicesCol":       s.t("Affected services"),
		"noMaintenanceYet":          s.t("No maintenance scheduled. Schedule one to silence its services' alerts during planned work."),
		"kpiFiring":                 s.t("Firing alerts"),
		"kpiHealthy":                s.t("Healthy services"),
		"kpiReporting":              s.t("Probe locations reporting"),
		"kpiOnline":                 s.t("Machines online"),
		"kpiSessions24h":            s.t("Sessions in 24 hours"),
		"needsAttention":            s.t("Needs attention"),
		"criticalNotifications":     s.t("Critical notifications"),
		"viewAll":                   s.t("View all"),
		"viewAlerts":                s.t("View alerts"),
		"noMaintenanceSoon":         s.t("No maintenance scheduled"),
		"noExpiringSoon":            s.t("Nothing expires in the next 30 days"),
		"latestSessions":            s.t("Recent sessions"),
		"latestChanges":             s.t("Recent changes"),
	}
}
