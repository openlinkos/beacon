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
		return s.t("Convert token to agent")
	case "revoke_token":
		return s.t("Revoke token")
	case "create_token":
		return s.t("Create token")
	case "enroll":
		return s.t("Issue reporting token")
	case "enroll_rotate":
		return s.t("Rotate reporting token")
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
		return s.t("Pause agent access")
	case "ssh_resume":
		return s.t("Resume agent access")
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
		return s.t("Wake an agent")
	case "notify_people":
		return s.t("Send alert notification")
	case "pushover_cancel":
		return s.t("Cancel Pushover emergency")
	case "migrate":
		return s.t("Migrate database")
	case "drill":
		return s.t("Drill")
	case "drill_start":
		return s.t("Start alert drill")
	case "drill_stop":
		return s.t("Stop alert drill")
	default:
		return action
	}
}

// auditDetailText says an audit detail in words, with its UTC times in the console's time zone and format.
func (s *Server) auditDetailText(detail string) string {
	return s.localTimes(s.auditDetailWords(detail))
}

func (s *Server) auditDetailWords(detail string) string {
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
		return s.t("API token")
	case "ssh":
		return s.t("SSH private key")
	case "database":
		return s.t("Database credential")
	case "note":
		return s.t("Secure note")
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
		return s.t("Deploy")
	case "start":
		return s.t("Service start")
	case "drill":
		return s.t("Alert drill")
	case "rollback":
		return s.t("Rollback")
	case "config":
		return s.t("Configuration change")
	case "change":
		return s.t("Other change")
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
		return s.t("Check profile")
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
	// the permissions a tool needs, in words: "machines:ssh or sessions:read" reads "SSH / session recordings"
	words := func(list, sep string, join func(a, b string) string) string {
		text := ""
		for i, sc := range strings.Split(list, sep) {
			if w := s.scopeWord(strings.TrimSpace(sc)); i == 0 {
				text = w
			} else {
				text = join(text, w)
			}
		}
		return text
	}
	if scopes, ok := strings.CutPrefix(reason, "requires scope "); ok {
		return s.t("Requires permission: %s", words(scopes, " or ", func(a, b string) string { return a + " / " + b }))
	}
	if scopes, ok := strings.CutPrefix(reason, "requires scopes: "); ok {
		return s.t("Requires permissions: %s", words(scopes, ",", func(a, b string) string { return s.t("%s, %s", a, b) }))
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
		"overview":        s.t("Overview"),
		"alerts":          s.t("Alerts"),
		"incidents":       s.t("Incident history"),
		"silencesNav":     s.t("Silences"),
		"monitors":        s.t("Monitors"),
		"locations":       s.t("Probe locations"),
		"statusPages":     s.t("Status pages"),
		"maintenance":     s.t("Maintenance"),
		"machines":        s.t("Machines"),
		"sessions":        s.t("Sessions"),
		"sshKeys":         s.t("SSH keys"),
		"members":         s.t("People"),
		"agents":          s.t("Agents"),
		"tokens":          s.t("Tokens"),
		"credentials":     s.t("Credentials"),
		"mcp":             s.t("MCP"),
		"api":             s.t("API"),
		"audit":           s.t("Audit log"),
		"changesNav":      s.t("Changes"),
		"settings":        s.t("Settings"),
		"myAccount":       s.t("My account"),
		"docs":            s.t("Documentation"),
		"publicHome":      s.homeLabel(),
		"menu":            s.t("Menu"),
		"signOut":         s.t("Sign out"),
		"skip":            s.t("Skip to content"),
		"search":          s.t("Search"),
		"quickJump":       s.t("Quick jump"),
		"jumpPlaceholder": s.t("Search pages, machines or tools…"),
		"noJumpResults":   s.t("No matching items"),
		"theme":           s.t("Theme"),
		"themeLight":      s.t("Light"),
		"themeDark":       s.t("Dark"),
		"themeSystem":     s.t("System"),
		"langSwitch":      s.t("EN / ZH"),
		"sshPausedBanner": s.t("Agent SSH access is paused"),
		"loading":         s.t("Loading…"),
		"loadError":       s.t("Failed to load data"),
		"saved":           s.t("Saved"),
		"deleted":         s.t("Deleted"),
		"copied":          s.t("Copied"),
		"copy":            s.t("Copy"),
		"copyFailed":      s.t("Copy failed"),
		"refresh":         s.t("Refresh"),
		"save":            s.t("Save"),
		"cancel":          s.t("Cancel"),
		"create":          s.t("Create"),
		"add":             s.t("Add"),
		"edit":            s.t("Edit"),
		"delete":          s.t("Delete"),
		"remove":          s.t("Remove"),
		"close":           s.t("Close"),
		"confirm":         s.t("Confirm"),
		"actions":         s.t("Actions"),
		"status":          s.t("Status"),
		"state":           s.t("State"),
		"name":            s.t("Name"),
		"kind":            s.t("Type"),
		"note":            s.t("Note"),
		"time":            s.t("Time"),
		"since":           s.t("Since"),
		"expires":         s.t("Expires"),
		"created":         s.t("Created"),
		"version":         s.t("Version"),
		"none":            s.t("None"),
		"yes":             s.t("Yes"),
		"no":              s.t("No"),
		"all":             s.t("All"),
		"filters":         s.t("Filters"),
		"clearFilters":    s.t("Clear"),
		"prev":            s.t("Previous"),
		"next":            s.t("Next"),
		"noMatches":       s.t("No matching records"),
		"failed":          s.t("Request failed"),
		// Overview
		"kpiSessionsToday": s.t("Sessions (24h)"),
		"calm":             s.t("All systems operational"),
		"notifications":    s.t("Notification channels"),
		"recentSessions":   s.t("Recent sessions"),
		"noSessions":       s.t("No recorded sessions"),
		"changes":          s.t("Recent changes"),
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
		"endpointUrl": s.t("Endpoint URL"),
		"region":      s.t("Region"),
		"network":     s.t("Network"),
		"reporting":   s.t("Reporting"),
		"standby":     s.t("Standby"),
		"timeout":     s.t("Timeout"),
		// Status Pages & Maintenance
		"components": s.t("Components"),
		"publicUrl":  s.t("Public URL"),
		"startsAt":   s.t("Starts"),
		"endsAt":     s.t("Ends"),
		// Machines, Web Terminal, Sessions & SSH Keys
		"addMachine":         s.t("Add machine"),
		"checkSsh":           s.t("Check SSH"),
		"address":            s.t("Address"),
		"osUser":             s.t("OS account"),
		"hostKey":            s.t("Host key"),
		"connectorKey":       s.t("Connector public key"),
		"repinHostKey":       s.t("Re-pin the host key"),
		"replay":             s.t("Replay"),
		"transcript":         s.t("Transcript"),
		"terminalConnected":  s.t("Connected"),
		"terminalClosed":     s.t("Disconnected"),
		"terminalReconnect":  s.t("Reconnect"),
		"terminalFullscreen": s.t("Full screen"),
		"exitFullscreen":     s.t("Exit full screen"),
		"personalSshKeys":    s.t("Your SSH keys"),
		"addSshKey":          s.t("Add SSH key"),
		"publicKey":          s.t("Public key"),
		"fingerprint":        s.t("Fingerprint"),
		// People, agents, tokens and connecting
		"createAgent":       s.t("Create agent"),
		"role":              s.t("Role"),
		"owner":             s.t("Owner"),
		"issueToken":        s.t("Issue token"),
		"resetPassword":     s.t("Reset password"),
		"withdraw":          s.t("Withdraw"),
		"revoke":            s.t("Revoke"),
		"username":          s.t("Username"),
		"displayName":       s.t("Display name"),
		"currentPassword":   s.t("Current password"),
		"newPassword":       s.t("New password"),
		"confirmPassword":   s.t("Confirm password"),
		"changePassword":    s.t("Update password"),
		"mcpHub":            s.t("Connect an agent"),
		"tools":             s.t("Tools"),
		"availableOnly":     s.t("Available to me"),
		"openApiSpec":       s.t("OpenAPI document"),
		"accessWrite":       s.t("Write"),
		"accessDestructive": s.t("Destructive"),

		// Credentials
		"addCredential":  s.t("Add credential"),
		"editCredential": s.t("Edit credential"),
		"vault":          s.t("Vault"),
		"secretValue":    s.t("Secret value"),
		"newSecretValue": s.t("New secret value (leave blank to keep)"),
		"url":            s.t("Service URL"),
		"httpsEndpoint":  s.t("HTTPS endpoint"),
		"httpMethod":     s.t("HTTP method"),
		"headerName":     s.t("Header name"),
		"grantAgent":     s.t("Grant to an agent"),
		"grantMode":      s.t("Grant mode"),
		"revealSecret":   s.t("Reveal"),
		"testEndpoint":   s.t("Test HTTPS"),
		"kindPassword":   s.t("Password"),
		"kindApi":        s.t("HTTPS API"),
		"kindToken":      s.t("API token"),
		"kindSsh":        s.t("SSH private key"),
		"kindDatabase":   s.t("Database credential"),
		"kindNote":       s.t("Secure note"),

		// Audit & System Settings
		"actor":            s.t("Actor"),
		"action":           s.t("Action"),
		"via":              s.t("Channel"),
		"detail":           s.t("Detail"),
		"configured":       s.t("Configured"),
		"notConfigured":    s.t("Not set"),
		"clearSecret":      s.t("Clear stored secret"),
		"rotateRulesToken": s.t("Rotate the token"),
		"stopDrill":        s.t("Stop the drill"),
		// Sign-in & Extended Labels
		"signInHeadline":        s.t("Operations infrastructure for people and AI agents"),
		"signInTagline":         s.t("Monitoring from many locations, an SSH channel, credential custody and a full audit log."),
		"highlightProbe":        s.t("Multi-location probing"),
		"highlightSSH":          s.t("5-min SSH certificates"),
		"highlightMCP":          s.t("Native MCP + OAuth 2.1"),
		"connectionInterrupted": s.t("Connection interrupted"),
		"signIn":                s.t("Sign in"),
		"backHome":              s.homeLabel(),
		"severityCritical":      s.t("Critical"),
		"severityWarning":       s.t("Warning"),
		"severityInfo":          s.t("Info"),
		"addHeartbeat":          s.t("Add heartbeat"),
		"editHeartbeat":         s.t("Edit heartbeat"),
		"addTargetSet":          s.t("Add target set"),
		"editTargetSet":         s.t("Edit target set"),
		"componentGroup":        s.t("Group"),
		"machineHistory":        s.t("Settings history"),
		"restoreVersion":        s.t("Restore"),
		"recentCommands":        s.t("Recent commands"),
		"command":               s.t("Command"),
		"startedAt":             s.t("Started"),
		"endedAt":               s.t("Ended"),
		"customScopes":          s.t("Custom scopes"),
		"feishuOpenId":          s.t("Feishu Open ID"),
		"passwordMismatch":      s.t("New passwords do not match"),
		"timezone":              s.t("Timezone"),
		"trustedProxies":        s.t("Trusted reverse proxies (CIDR, one per line)"),
		"sshPublicAddress":      s.t("Public SSH address (host:port)"),
		"sshSourceCidrs":        s.t("Networks allowed to connect (CIDR, one per line)"),
		"sshRetention":          s.t("Session retention"),
		"poweredBy":             s.t("Show Beacon on status pages"),
		"vmUrl":                 s.t("VictoriaMetrics URL"),
		"vmUsername":            s.t("VictoriaMetrics username"),
		"vmPassword":            s.t("VictoriaMetrics password"),
		"oauthClientDocs":       s.t("Let MCP clients name themselves by a web address"),
		"allowedHosts":          s.t("Hosts a credential may be sent to (one per line)"),
		"grafanaUrl":            s.t("Grafana dashboard link for a service"),
		"runbookUrl":            s.t("Runbook link for a service"),
		"groupBy":               s.t("Alerts grouped by"),
		"groupWait":             s.t("Wait before the first notification"),
		"groupInterval":         s.t("Wait between updates to a group"),
		"resolveTimeout":        s.t("Resolved once no longer sent for"),
		"primaryChannel":        s.t("Primary channel"),
		"channelNone":           s.t("None"),
		"feishuBuzzDelay":       s.t("Feishu buzz delay"),
		"pushoverDelay":         s.t("Pushover delay"),
		"barkDelay":             s.t("Bark delay"),
		"feishuApp":             s.t("Feishu app"),
		"feishuGroupBot":        s.t("Feishu group bot"),
		"slackWebhook":          s.t("Slack incoming webhook"),
		"signedWebhook":         s.t("Signed notification webhook"),
		"bark":                  s.t("Bark push"),
		"addWakeHook":           s.t("Add a wake-up"),
		"editWakeHook":          s.t("Edit the wake-up"),
		"hookKindWebhook":       s.t("Signed webhook"),
		"hookKindGithub":        s.t("GitHub workflow dispatch"),
		"signingSecret":         s.t("Signing secret"),
		"customHeaders":         s.t("Custom headers (Name: value)"),
		"servicePattern":        s.t("Services (regular expression)"),
		"sendResolved":          s.t("Also notify on recovery"),
		"s3Storage":             s.t("S3 object storage"),
		"localStorage":          s.t("Local directory"),
		"auditRetention":        s.t("Audit log retention"),
		"checkpointInterval":    s.t("Sign the audit log every"),
		"incidentRetention":     s.t("Incident history retention"),
		"changesRetention":      s.t("Deploy change retention"),
		"ruleEngineToken":       s.t("Rule engine token"),
		"drillActive":           s.t("Drill running"),
		"drillIdle":             s.t("Idle"),
		"loadMore":              s.t("Load more"),
		"description":           s.t("Description"),
		"feishuDomain":          s.t("Platform"),
		"feishuCallback":        s.t("Callback mode"),
		"feishuChatId":          s.t("Alert group chat ID"),
		"monthlyBudget":         s.t("Monthly API budget"),
		"feishuAppId":           s.t("Feishu app ID"),
		"feishuAppSecret":       s.t("Feishu app secret"),
		"verificationToken":     s.t("Verification token"),
		"encryptKey":            s.t("Encryption key"),
		"pushoverUserKey":       s.t("Pushover user key"),
		"pushoverApiToken":      s.t("Pushover app token"),
		"s3Bucket":              s.t("Bucket"),
		"s3AccessKeyId":         s.t("S3 access key ID"),
		"s3SecretAccessKey":     s.t("S3 secret access key"),
		"ghRepository":          s.t("GitHub repository"),
		"ghWorkflow":            s.t("Workflow file"),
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
		"agentName":           s.t("Agent name"),
		"agentNameHint":       s.t("2 to 40 lower-case letters, digits, dots, dashes and underscores; the audit log names it with you, as you / name."),
		"tokenExpiresAfter":   s.t("Token expires after"),
		"machineAccess":       s.t("Machine access"),
		"allMachines":         s.t("All machines except core ones, including ones added later"),
		"noMachineOptions":    s.t("There are no machines available to select."),
		"lastActive":          s.t("Last active"),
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
		"deleteAgentHint":     s.t("Deleting ends every token, OAuth sign-in and key of the agent at once; what it did stays on record."),
		"purpose":             s.t("Purpose"),
		"convertToAgent":      s.t("Convert to agent"),
		"convertHelp":         s.t("The token becomes an agent of the person you choose. It keeps its secret and expiry; from then on that person's role limits what it may do."),
		"enrolmentNote":       s.t("The reporting tokens of probe locations and heartbeats are on their pages:"),
		"accountSshKeysHelp":  s.t("For ssh, scp and rsync to machines through Beacon."),
		"accountAgentsHelp":   s.t("Agents act for you and never do more than your role allows."),
		"agentPolicy":         s.t("Agent access"),
		"policyNever":         s.t("Agents may not use it"),
		"policyUse":           s.t("Agents may send HTTPS requests with it"),
		"policyRead":          s.t("Agents may read it (recorded)"),
		"modeUse":             s.t("Send HTTPS requests"),
		"modeRead":            s.t("Read the secret"),
		"agentsWithAccess":    s.t("Agents allowed"),
		"accessHistory":       s.t("Access history"),
		"credential":          s.t("Credential"),
		"noCredentialHistory": s.t("Nobody has used a credential yet."),
		"connectClient":       s.t("Connect a client"),
		"otherClients":        s.t("Other MCP clients"),
		"mcpTokenHint":        s.t("A program that cannot sign in sends an agent's token in the Authorization header instead; each agent's tokens are on its page."),
		"notForYou":           s.t("Not available"),
		"prompts":             s.t("Prompts"),
		"baseUrl":             s.t("Base URL"),
		"example":             s.t("Example"),
		"apiAuthHint":         s.t("Every request sends a token in the Authorization header. An agent's token is on its page; other tokens are on the Tokens page:"),
		"apiErrorsHint":       s.t("Errors come back as JSON with a message and a stable code; the codes are listed in the OpenAPI document."),
		"endpoints":           s.t("Endpoints"),
		"profile":             s.t("Profile"),
		"preset":              s.t("Permissions"),
		"namedMachines":       s.t("Selected machines"),
		"noCredentials":       s.t("No credentials yet. Keep passwords, keys and API secrets here; agents use one only as you allow."),

		// monitoring
		"noFiringAlerts":            s.t("No firing alerts"),
		"noUnacknowledgedAlerts":    s.t("No unacknowledged alerts"),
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
		"noSilencesYet":             s.t("No active silences. A silence keeps a service's or an alert's notifications from people for a while, such as during planned work."),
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
		"rotateToken":               s.t("Rotate token"),
		"tokenOnce":                 s.t("Copy the token now: it is not shown again."),
		"probeInstallHint":          s.t("On the probe location's machine, save the token as /etc/beacon-probe/token, then start beacon-probe against Beacon's gateway (port 17006):"),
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
		"noLocationsYet":            s.t("No probe locations yet. Add one, then issue its reporting token for the machine that checks from there."),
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
		"noMaintenanceSoon":         s.t("No maintenance scheduled"),
		"noExpiringSoon":            s.t("Nothing expires in the next 30 days"),
		"latestSessions":            s.t("Recent sessions"),
		"latestChanges":             s.t("Recent changes"),

		// machines and administration
		"breadcrumb":              s.t("Breadcrumb"),
		"machine":                 s.t("Machine"),
		"browserTerminal":         s.t("Browser terminal"),
		"criticalMark":            s.t("core"),
		"criticalMachine":         s.t("Core machine: only people and agents who name it can reach it"),
		"pauseHint":               s.t("Closes every open session and refuses new ones until a person resumes access."),
		"sshOff":                  s.t("The SSH channel is off, so there are no machines to show."),
		"machinesEmpty":           s.t("No machines yet. Add one, and people and agents sign in to it through Beacon; every session is recorded."),
		"sessions24h":             s.t("Sessions in 24 h"),
		"lastSession":             s.t("Last session"),
		"agentWord":               s.t("Agent"),
		"tokenWord":               s.t("Token"),
		"howToConnect":            s.t("How Beacon reaches it"),
		"modeDirectText":          s.t("Beacon connects to its SSH at an address"),
		"modeConnectorText":       s.t("It connects out to Beacon (behind NAT, no inbound port)"),
		"connectMachine":          s.t("Connect the machine to Beacon"),
		"trustBeacon":             s.t("Make the machine trust Beacon"),
		"setupHelp":               s.t("Put this on the machine, as root, before agents use it. The machines guide covers sudo and PerSourcePenaltyExemptList."),
		"useOwnSsh":               s.t("Use your own ssh"),
		"noOwnKey":                s.t("Add an SSH key of yours first; then your own ssh signs you in through Beacon."),
		"localSshConfig":          s.t("ssh configuration for this computer"),
		"machineSettings":         s.t("Machine settings"),
		"replaceConnectorKey":     s.t("Replace the connector key"),
		"allSessionsHere":         s.t("All its sessions"),
		"machineNoSessions":       s.t("Nobody has signed in to this machine through Beacon yet."),
		"noCommands":              s.t("No commands recorded yet."),
		"currentVersion":          s.t("Current"),
		"who":                     s.t("Who"),
		"what":                    s.t("What"),
		"sessionOpen":             s.t("Not ended"),
		"sessionsEmpty":           s.t("No sessions yet. Each time a person or an agent signs in to a machine through Beacon, the session is recorded here."),
		"viaWord":                 s.t("Via"),
		"recording":               s.t("Recording"),
		"downloadRecording":       s.t("Download recording"),
		"thisSession":             s.t("This session"),
		"terminalConnecting":      s.t("Connecting…"),
		"personalKeysEmpty":       s.t("No SSH keys of yours yet. With one, your own ssh, scp and rsync reach machines through Beacon."),
		"trustBeaconLocal":        s.t("Make your ssh trust Beacon"),
		"trustBeaconMachines":     s.t("Make machines trust Beacon"),
		"trustBeaconMachinesHelp": s.t("A machine's sshd accepts Beacon's 5-minute certificates once it trusts this key (TrustedUserCAKeys). The script on each machine's page sets this up."),
		"auditEmpty":              s.t("Nothing recorded yet. Every change a person or an agent makes is recorded here."),
		"source":                  s.t("Source"),
		"changesEmpty":            s.t("No deploy changes yet. CI and Flux send them to Beacon, and each alert shows the changes made around it."),
		"whatChanged":             s.t("What changed"),
		"viewChange":              s.t("View the change"),
		"undoChange":              s.t("Undo this change"),
		"olderVersions":           s.t("Older versions"),
		"newestVersions":          s.t("Newest versions"),
		"settingsGeneral":         s.t("General"),
		"settingsNotify":          s.t("Notifications"),
		"settingsSsh":             s.t("SSH"),
		"settingsStorage":         s.t("Storage"),
		"settingsSecurity":        s.t("Security"),
		"settingsProbing":         s.t("Probing"),
		"siteTitle":               s.t("Name shown in the console and on status pages"),
		"shareLinkLifetime":       s.t("Share link lifetime"),
		"grouping":                s.t("Grouping"),
		"ackLifetime":             s.t("How long an acknowledgement lasts"),
		"escalation":              s.t("Escalation"),
		"otherChannels":           s.t("Other channels"),
		"agentWakeups":            s.t("Agent wake-ups"),
		"wakeEmpty":               s.t("No agent is woken yet. Add a wake-up and Beacon calls it when an alert starts, so an agent can look first."),
		"alertLinks":              s.t("Links on alerts"),
		"livenessPing":            s.t("Liveness ping"),
		"livenessHelp":            s.t("While Beacon can deliver alerts it pings this address (Healthchecks or a similar service), which tells you when the pings stop."),
		"pingUrl":                 s.t("Ping URL"),
		"metricsStorage":          s.t("Metrics storage"),
		"recordingStorage":        s.t("Where recordings are kept"),
		"retention":               s.t("Retention"),
		"rulesTokenHelp":          s.t("The rule engine (vmalert) sends alerts with this token. A new one is shown once when you rotate it; then update the rule engine's configuration."),
		"drill5":                  s.t("Run a 5-minute drill"),
		"drill15":                 s.t("Run a 15-minute drill"),
		"drillHelp":               s.t("A drill makes Beacon's own drill service fail for a while, so a real alert runs through chat, phones and agent wake-ups."),
		"lastDrill":               s.t("Last drill"),
		"unsavedChanges":          s.t("Unsaved changes"),
		"discardChanges":          s.t("Discard changes"),
		"githubToken":             s.t("GitHub token"),
		"criticalMachineCol":      s.t("Core machine"),
		"pausedNote":              s.t("New sessions are refused until a person resumes access."),
		"actorCommandLine":        s.t("%s (command line)", "{name}"),
		"localSshConfigHelp":      s.t("Save it as %s; then ssh -F %s beacon-<machine> signs you in through Beacon.", "{path}", "{path}"),
		"versionN":                s.t("Version %s", "{n}"),
		"trustBeaconLocalHelp":    s.t("Beacon answers ssh at %s. Add this line to ~/.ssh/known_hosts and your ssh knows it is Beacon.", "{address}"),
		"versionChanges":          s.t("What version %s changed", "{n}"),
		"metricsUnavailable":      s.t("Probe results can't be read just now: the metrics store did not answer."),
		// shared controls
		"unit":        s.t("Unit"),
		"unitMinutes": s.t("minutes"),
		"unitHours":   s.t("hours"),
		"unitDays":    s.t("days"),
		"unitSeconds": s.t("seconds"),
		// round 2: access, interfaces and public pages
		// round 2: machines, administration and shell
		// round 2: monitoring
		"signsInWith":                      s.t("Signs in with"),
		"howConnects":                      s.t("How does it connect?"),
		"connectBrowser":                   s.t("Claude Code, Codex and similar"),
		"connectBrowserHelp":               s.t("Signs in through the browser, no token"),
		"connectToken":                     s.t("A script or CI job"),
		"connectTokenHelp":                 s.t("Needs a token"),
		"agentOauthHelp":                   s.t("Add Beacon to the client, then sign in from it. When your browser opens here, enter %s as the agent's name and the client signs in as this agent; there is no token to copy.", "{name}"),
		"mcpAgentsNote":                    s.t("Each client you connect signs in as one of your agents: a new one, or the one whose name you enter in the browser. You can see them and revoke their sign-ins here:"),
		"personNoAgents":                   s.t("No agents yet."),
		"serviceTokens":                    s.t("Service tokens"),
		"serviceTokensHelp":                s.t("Other systems use these to send alerts, read metrics or report changes. The console does not make them; they are made and revoked at the host's command line."),
		"makeServiceToken":                 s.t("Make one at the command line"),
		"noServiceTokens":                  s.t("No service tokens yet."),
		"tokensWithoutAgent":               s.t("Tokens without an agent"),
		"tokensWithoutAgentBanner":         s.t("No role limits these tokens; convert each to an agent of a person."),
		"revokeFromCli":                    s.t("Revoke from the command line"),
		"agentTokensNote":                  s.t("An agent's tokens are on its page:"),
		"accountSshKeysOff":                s.t("Adding a key needs the SSH channel switched on and a role that reaches machines."),
		"grantFor":                         s.t("For how long"),
		"revokeTokenTitle":                 s.t("Revoke token %s?", "{name}"),
		"revokeTokenConsequence":           s.t("The token stops working at once; programs using it get 401."),
		"revokeGrantTitle":                 s.t("Revoke the OAuth sign-in of %s?", "{name}"),
		"revokeGrantConsequence":           s.t("The client is signed out at once and has to sign in again to act as this agent."),
		"withdrawInviteTitle":              s.t("Withdraw the invitation?"),
		"withdrawInviteConsequence":        s.t("The link stops working at once; whoever has it can no longer join."),
		"withdrawResetTitle":               s.t("Withdraw the reset link?"),
		"withdrawResetConsequence":         s.t("The link stops working at once; the password stays as it is."),
		"removeKeyTitle":                   s.t("Remove SSH key %s?", "{name}"),
		"removeOwnKeyConsequence":          s.t("Your ssh, scp and rsync with this key no longer reach machines through Beacon."),
		"removeAgentKeyConsequence":        s.t("The agent's ssh, scp and rsync with this key no longer reach machines through Beacon."),
		"deleteAgentTitle":                 s.t("Delete agent %s?", "{name}"),
		"deleteCredentialTitle":            s.t("Delete credential %s?", "{name}"),
		"deleteCredentialConsequence":      s.t("The secret is deleted for good, and agents allowed to use it lose access at once."),
		"revokeCredentialGrantTitle":       s.t("Revoke %s's access to %s?", "{name}", "{credential}"),
		"revokeCredentialGrantConsequence": s.t("The agent can no longer use this credential."),
		"createdBySetup":                   s.t("Through the setup link"),
		"invitedBy":                        s.t("Invited by %s", "{name}"),
		"myLanguage":                       s.t("My language"),
		"notFoundTitle":                    s.t("Page not found"),
		"notFoundText":                     s.t("There is no page at this address. It may be an old link, or mistyped."),
		"goToOverview":                     s.t("Go to the overview"),
		"agentAccessOn":                    s.t("Agent access to machines: normal"),
		"agentAccessOff":                   s.t("Agent access to machines: paused"),
		"pauseAction":                      s.t("Pause"),
		"resumeAction":                     s.t("Resume"),
		"machineNotFound":                  s.t("There is no such machine, or it is outside your machine access."),
		"connectorKeyHelp":                 s.t("The public key the connector on the machine signs in to Beacon with, such as the content of its .pub file."),
		"confirmRemoveMachineTitle":        s.t("Remove %s?", "{name}"),
		"confirmRemoveMachineText":         s.t("People and agents can no longer reach it through Beacon. Its sessions and recordings stay on record."),
		"confirmRepinTitle":                s.t("Re-pin the host key of %s?", "{name}"),
		"confirmRepinText":                 s.t("Beacon will trust whatever host key the machine presents now. Check the fingerprint on the machine first."),
		"confirmRemoveKeyTitle":            s.t("Remove this SSH key?"),
		"confirmRemoveKeyText":             s.t("ssh, scp and rsync with this key stop signing in through Beacon at once."),
		"confirmRevokeSharesTitle":         s.t("Revoke the share links?"),
		"confirmRevokeSharesText":          s.t("Everyone who has a link to this session loses access to it at once."),
		"terminalFailed":                   s.t("The browser terminal could not open a session on the machine"),
		"deploysSection":                   s.t("Deploys"),
		"configVersionsSection":            s.t("Monitoring configuration versions"),
		"confirmUndoTitle":                 s.t("Undo the change made in version %s?", "{n}"),
		"confirmUndoText":                  s.t("The monitoring configuration goes back to what it was before this version. The undo is recorded as a new version."),
		"defaultLanguage":                  s.t("Default language (cards and notifications)"),
		"defaultLanguageHelp":              s.t("For chat cards, notifications and anyone who has not chosen their own language in the sidebar."),
		"timezoneHelp":                     s.t("Times in the console, cards and notifications are shown in this time zone."),
		"shareLinkLifetimeHelp":            s.t("How long a share link to an alert or a session keeps working."),
		"groupByHelp":                      s.t("Alerts with the same values of these labels form one group and one notification, such as alertname, service."),
		"ackLifetimeHelp":                  s.t("After this, an acknowledged alert that still fires asks for a person again."),
		"groupWaitHelp":                    s.t("A new group waits this long for related alerts before it notifies, so they arrive together."),
		"groupIntervalHelp":                s.t("A group waits this long before it notifies again about alerts added to it."),
		"resolveTimeoutHelp":               s.t("An alert the rule engine stops sending counts as resolved after this long."),
		"escalationHelp":                   s.t("Each delay counts from the first notification; at zero that step is not used."),
		"sshPublicAddressHelp":             s.t("The address people and agents give their own ssh to reach Beacon."),
		"sshRetentionHelp":                 s.t("Recordings and transcripts older than this are deleted."),
		"sshSourceCidrsHelp":               s.t("Leave empty to allow any network."),
		"sshAddressMissingHere":            s.t("The public SSH address above is not set yet, so here is Beacon's host key on its own."),
		"auditRetentionHelp":               s.t("Audit records older than this are pruned; the signed checkpoints keep the chain verifiable."),
		"checkpointIntervalHelp":           s.t("Beacon signs the audit log's hash chain this often, so a later change to an old record shows."),
		"trustedProxiesHelp":               s.t("Beacon takes a client's address from X-Forwarded-For only when the request comes through one of these networks."),
		"allowedHostsHelp":                 s.t("Agents may send a credential only to these hosts."),
		"oauthClientDocsHelp":              s.t("Clients such as Claude Code then name themselves with the HTTPS address of a document describing them, instead of registering first."),
		"confirmRotateRulesTitle":          s.t("Rotate the rule engine's token?"),
		"confirmRotateRulesText":           s.t("The current token stops working at once: the rule engine cannot send alerts until its configuration has the new one."),
		"done":                             s.t("Done"),
		"wakeDoneHelp":                     s.t("Done keeps the wake-up on the page; the Save button at the bottom saves it."),
		"noSilencedAlerts":                 s.t("No silenced alerts"),
		"startDrill":                       s.t("Start a drill"),
		"startDrillTitle":                  s.t("Start a drill?"),
		"startDrillConfirm":                s.t("For 5 minutes a real alert goes to the chat, on-call phones and agents."),
		"drillRunningUntil":                s.t("A drill is running until %s; its alert goes to the chat, on-call phones and agents.", "{time}"),
		"endDrill":                         s.t("End the drill"),
		"viewIncidentRecord":               s.t("View the incident record"),
		"newSilence":                       s.t("New silence"),
		"silenceWhat":                      s.t("What to silence"),
		"silenceByService":                 s.t("By service"),
		"silenceByAlertname":               s.t("By alert name"),
		"alertName":                        s.t("Alert name"),
		"newSilenceHelp":                   s.t("Until the silence ends, people are not notified of matching alerts; the alerts still show in the console."),
		"endSilenceTitle":                  s.t("End this silence?"),
		"endSilenceConfirm":                s.t("Matching alerts notify people again at once."),
		"withdrawShareLinks":               s.t("Withdraw share links"),
		"withdrawShareLinksTitle":          s.t("Withdraw this alert's share links?"),
		"withdrawShareLinksConfirm":        s.t("Every link shared to this alert stops working at once, including links in chat."),
		"addMonitor":                       s.t("Add a monitor"),
		"managedInSet":                     s.t("Managed in Settings › Probing › %s", "{set}"),
		"deleteMonitorTitle":               s.t("Delete the monitor %s?", "{name}"),
		"deleteHttpConfirm":                s.t("Beacon stops checking this service, and no new alert comes from it. Its incident history stays."),
		"deleteHeartbeatTitle":             s.t("Delete the heartbeat %s?", "{name}"),
		"deleteHeartbeatConfirm":           s.t("Beacon stops expecting this job to report, and no alert comes from it any more."),
		"deleteExpiringTitle":              s.t("Delete the reminder for %s?", "{name}"),
		"deleteExpiringConfirm":            s.t("Beacon no longer reminds you before it expires."),
		"deleteLocationTitle":              s.t("Delete the probe location %s?", "{name}"),
		"deleteLocationConfirm":            s.t("Beacon no longer expects this probe location to report, and the checks assigned to it stop."),
		"deleteProfileTitle":               s.t("Delete the check profile %s?", "{name}"),
		"deleteProfileConfirm":             s.t("Monitors that use this check profile must use another before Beacon can check them again."),
		"deleteTargetSetTitle":             s.t("Delete the target set %s?", "{name}"),
		"deleteTargetSetConfirm":           s.t("Beacon stops checking every target in this set."),
		"rotateTokenTitle":                 s.t("Rotate the reporting token of %s?", "{name}"),
		"rotateLocationTokenConfirm":       s.t("The old token stops working at once; the location reports nothing until its machine has the new one."),
		"rotateHeartbeatTokenConfirm":      s.t("The old token stops working at once; the job's reports fail until it uses the new one."),
		"reportingToken":                   s.t("Reporting token"),
		"notIssued":                        s.t("Not issued"),
		"designatedMachineHelp":            s.t("The machine this service runs on: its alerts link to it, so whoever responds can open it at once."),
		"maxIntervalHelp":                  s.t("Beacon alerts when no success is reported for this long."),
		"proberKind":                       s.t("Check type"),
		"validStatusCodes":                 s.t("Expected status codes"),
		"validStatusCodesHelp":             s.t("Separated by commas. Empty accepts any 2xx."),
		"advanced":                         s.t("Advanced"),
		"profileJsonHelp":                  s.t("The whole check profile in the Blackbox Exporter's form; the fields above are part of it."),
		"profileJsonInvalid":               s.t("The advanced settings are not valid JSON."),
		"removeComponentTitle":             s.t("Remove component %s?", "{name}"),
		"removeComponentConfirm":           s.t("It disappears from the public page at once."),
		"deleteStatusPageTitle":            s.t("Delete the status page %s?", "{name}"),
		"deleteStatusPageConfirm":          s.t("Its public address stops answering at once."),
		"endMaintenanceTitle":              s.t("End maintenance %s now?", "{name}"),
		"endMaintenanceConfirm":            s.t("Alerts for its services notify people again at once, and status pages show it as completed."),
		"cancelMaintenance":                s.t("Cancel maintenance"),
		"cancelMaintenanceTitle":           s.t("Cancel maintenance %s?", "{name}"),
		"cancelMaintenanceConfirm":         s.t("It will not start, and alerts for its services keep notifying people."),
		"proberRegistry":                   s.t("Container registry"),
		"proberRdap":                       s.t("Domain expiry (RDAP)"),
	}
}
