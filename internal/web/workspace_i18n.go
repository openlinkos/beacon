package web

import (
	"strings"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/i18n"
)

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
		}
	}
	return caps
}

func (s *Server) toolSummaryText(tool, fallback string) string {
	switch tool {
	case "list_alerts":
		return s.t("List alert groups by state: firing, unacknowledged, silenced or resolved.")
	case "get_alert":
		return s.t("Read one alert group with its evidence from every location, timeline, silences and outcomes.")
	case "list_monitors":
		return s.t("List monitors with their state, failing locations and 24-hour uptime.")
	case "get_monitor":
		return s.t("Read one monitor's settings, latest checks, uptime, locations and events.")
	case "save_monitor":
		return s.t("Add or change a monitor, checked and versioned.")
	case "delete_monitor":
		return s.t("Remove a monitor; its alerts resolve.")
	case "ack_alert":
		return s.t("Acknowledge a firing alert group with an optional note.")
	case "add_note":
		return s.t("Post a note on an alert group (prefix 'public:' for public status pages).")
	case "silence_alert":
		return s.t("Silence a firing alert group for up to 24 hours with a reason.")
	case "expire_silence":
		return s.t("End an active silence immediately.")
	case "probe_now":
		return s.t("Trigger immediate multi-location checks for an alert, target or service.")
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
	case "schedule_maintenance":
		return s.t("Schedule a maintenance window and silence affected services.")
	case "end_maintenance":
		return s.t("End an active maintenance window or cancel a scheduled one.")
	case "whoami":
		return s.t("Inspect caller identity, owner, preset, effective scopes, machines and credential expiry.")
	case "revoke_token":
		return s.t("Revoke an agent or SSH token within your access bounds.")
	case "list_secrets":
		return s.t("List the vault items granted to the caller, without their secrets.")
	case "use_secret":
		return s.t("Send a granted API credential's request with its secret, which the caller never sees.")
	case "read_secret":
		return s.t("Read a vault item's secrets and current TOTP code under a read grant, recording the reason in audit.")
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
	case "the vault is not enabled on this instance":
		return s.t("The vault is unavailable")
	case "signed share links are not configured on this instance":
		return s.t("Share links are unavailable")
	case "agent SSH access is currently paused":
		return s.t("Agent SSH access is paused")
	case "requires a person signed in, or beacon on the host":
		return s.t("Requires a signed-in member")
	default:
		return reason
	}
}

func (s *Server) workspaceLabelsMap() map[string]string {
	return map[string]string{
		// Shell & Navigation
		"overview":     s.t("Overview"),
		"alerts":       s.t("Alerts"),
		"incidents":    s.t("Incident history"),
		"monitors":     s.t("Monitors"),
		"locations":    s.t("Probe locations"),
		"maintenance":  s.t("Maintenance"),
		"machines":     s.t("Machines"),
		"sessions":     s.t("Sessions"),
		"members":      s.t("People"),
		"agents":       s.t("Agents"),
		"tokens":       s.t("Tokens"),
		"mcp":          s.t("MCP"),
		"api":          s.t("API"),
		"audit":        s.t("Audit log"),
		"changesNav":   s.t("Changes"),
		"settings":     s.t("Settings"),
		"docs":         s.t("Documentation"),
		"menu":         s.t("Menu"),
		"skip":         s.t("Skip to content"),
		"search":       s.t("Search"),
		"loading":      s.t("Loading…"),
		"loadError":    s.t("Failed to load data"),
		"saved":        s.t("Saved"),
		"copied":       s.t("Copied"),
		"copy":         s.t("Copy"),
		"save":         s.t("Save"),
		"cancel":       s.t("Cancel"),
		"create":       s.t("Create"),
		"add":          s.t("Add"),
		"edit":         s.t("Edit"),
		"delete":       s.t("Delete"),
		"remove":       s.t("Remove"),
		"close":        s.t("Close"),
		"actions":      s.t("Actions"),
		"status":       s.t("Status"),
		"state":        s.t("State"),
		"name":         s.t("Name"),
		"kind":         s.t("Type"),
		"note":         s.t("Note"),
		"time":         s.t("Time"),
		"since":        s.t("Since"),
		"expires":      s.t("Expires"),
		"created":      s.t("Created"),
		"version":      s.t("Version"),
		"none":         s.t("None"),
		"yes":          s.t("Yes"),
		"no":           s.t("No"),
		"all":          s.t("All"),
		"clearFilters": s.t("Clear"),
		"prev":         s.t("Previous"),
		"next":         s.t("Next"),
		"noMatches":    s.t("No matching records"),
		"failed":       s.t("Request failed"),
		// Overview
		"changes": s.t("Recent changes"),

		// Alerts, History & Silences
		"title":            s.t("Alert"),
		"severity":         s.t("Severity"),
		"service":          s.t("Service"),
		"timeline":         s.t("Timeline"),
		"notes":            s.t("Notes"),
		"ack":              s.t("Acknowledge"),
		"silence":          s.t("Silence"),
		"silenced":         s.t("Silenced"),
		"acknowledged":     s.t("Acknowledged"),
		"duration":         s.t("Duration"),
		"reason":           s.t("Reason"),
		"location":         s.t("Location"),
		"result":           s.t("Result"),
		"target":           s.t("Target"),
		"shareLink":        s.t("Share link"),
		"createShareLink":  s.t("Create share link"),
		"revokeShareLinks": s.t("Revoke share links"),
		"changed":          s.t("Incident state changed; reload before retrying."),

		// Service Monitors & Configuration
		"region":  s.t("Region"),
		"network": s.t("Network"),
		"timeout": s.t("Timeout"),
		// Status Pages & Maintenance
		"components": s.t("Components"),
		"endsAt":     s.t("Ends"),
		// Machines, Web Terminal, Sessions & SSH Keys
		"addMachine":   s.t("Add machine"),
		"checkSsh":     s.t("Check SSH"),
		"address":      s.t("Address"),
		"osUser":       s.t("OS account"),
		"hostKey":      s.t("Host key"),
		"connectorKey": s.t("Connector public key"),
		"repinHostKey": s.t("Re-pin the host key"),
		"replay":       s.t("Replay"),
		"transcript":   s.t("Transcript"),
		"addSshKey":    s.t("Add SSH key"),
		"fingerprint":  s.t("Fingerprint"),
		// People, agents, tokens and connecting
		"role":              s.t("Role"),
		"owner":             s.t("Owner"),
		"username":          s.t("Username"),
		"tools":             s.t("Tools"),
		"availableOnly":     s.t("Available to me"),
		"openApiSpec":       s.t("OpenAPI document"),
		"accessWrite":       s.t("Write"),
		"accessDestructive": s.t("Destructive"),

		// Credentials
		"url": s.t("Service URL"),

		// Audit & System Settings
		"actor":  s.t("Actor"),
		"action": s.t("Action"),
		"via":    s.t("Channel"),
		"detail": s.t("Detail"),
		// Sign-in & Extended Labels
		"signInHeadline": s.t("Operations infrastructure for people and AI agents"),
		"signInTagline":  s.t("Monitoring from many locations, an SSH channel, a password vault and a full audit log."),
		"highlightProbe": s.t("Multi-location probing"),
		"highlightSSH":   s.t("5-min SSH certificates"),
		"highlightMCP":   s.t("Native MCP + OAuth 2.1"),
		"backHome":       s.homeLabel(),
		"machineHistory": s.t("Settings history"),
		"restoreVersion": s.t("Restore"),
		"recentCommands": s.t("Recent commands"),
		"command":        s.t("Command"),
		"startedAt":      s.t("Started"),
		"endedAt":        s.t("Ended"),
		"timezone":       s.t("Timezone"),
		"bark":           s.t("Bark push"),
		"description":    s.t("Description"),

		// access and connect
		"createdBy":     s.t("Made by"),
		"disabled":      s.t("Disabled"),
		"renewed":       s.t("Renewed"),
		"expired":       s.t("Expired"),
		"oauthHelp":     s.t("Add Beacon to the client, then sign in from it: your browser opens here and you allow it as one of your agents. No token to copy."),
		"client":        s.t("Client"),
		"added":         s.t("Added"),
		"connectClient": s.t("Connect a client"),
		"otherClients":  s.t("Other MCP clients"),
		"mcpTokenHint":  s.t("A program that cannot sign in sends an agent's token in the Authorization header instead; each agent's tokens are on its page."),
		"notForYou":     s.t("Not available"),
		"prompts":       s.t("Prompts"),
		"baseUrl":       s.t("Base URL"),
		"example":       s.t("Example"),
		"apiAuthHint":   s.t("Every request sends a token in the Authorization header. An agent's token is on its page; other tokens are on the Tokens page:"),
		"apiErrorsHint": s.t("Errors come back as JSON with a message and a stable code; the codes are listed in the OpenAPI document."),
		"endpoints":     s.t("Endpoints"),
		"profile":       s.t("Profile"),
		"preset":        s.t("Permissions"),

		// monitoring
		"incident":   s.t("Incident"),
		"exercise":   s.t("Verified exercise"),
		"heartbeats": s.t("Heartbeats"),

		// machines and administration
		"machine":             s.t("Machine"),
		"browserTerminal":     s.t("Browser terminal"),
		"criticalMark":        s.t("core"),
		"criticalMachine":     s.t("Core machine: only people and agents who name it can reach it"),
		"pauseHint":           s.t("Closes every open session and refuses new ones until a person resumes access."),
		"sshOff":              s.t("The SSH channel is off, so there are no machines to show."),
		"machinesEmpty":       s.t("No machines yet. Add one, and people and agents sign in to it through Beacon; every session is recorded."),
		"sessions24h":         s.t("Sessions in 24 h"),
		"lastSession":         s.t("Last session"),
		"agentWord":           s.t("Agent"),
		"tokenWord":           s.t("Token"),
		"howToConnect":        s.t("How Beacon reaches it"),
		"modeDirectText":      s.t("Beacon connects to its SSH at an address"),
		"modeConnectorText":   s.t("It connects out to Beacon (behind NAT, no inbound port)"),
		"connectMachine":      s.t("Connect the machine to Beacon"),
		"trustBeacon":         s.t("Make the machine trust Beacon"),
		"setupHelp":           s.t("Put this on the machine, as root, before agents use it. The machines guide covers sudo and PerSourcePenaltyExemptList."),
		"useOwnSsh":           s.t("Use your own ssh"),
		"noOwnKey":            s.t("Add an SSH key of yours first; then your own ssh signs you in through Beacon."),
		"localSshConfig":      s.t("ssh configuration for this computer"),
		"machineSettings":     s.t("Machine settings"),
		"replaceConnectorKey": s.t("Replace the connector key"),
		"allSessionsHere":     s.t("All its sessions"),
		"machineNoSessions":   s.t("Nobody has signed in to this machine through Beacon yet."),
		"noCommands":          s.t("No commands recorded yet."),
		"currentVersion":      s.t("Current"),
		"who":                 s.t("Who"),
		"what":                s.t("What"),
		"sessionOpen":         s.t("Not ended"),
		"sessionsEmpty":       s.t("No sessions yet. Each time a person or an agent signs in to a machine through Beacon, the session is recorded here."),
		"viaWord":             s.t("Via"),
		"recording":           s.t("Recording"),
		"downloadRecording":   s.t("Download recording"),
		"source":              s.t("Source"),
		"changesEmpty":        s.t("No deploy changes yet. CI and Flux send them to Beacon, and each alert shows the changes made around it."),
		"whatChanged":         s.t("What changed"),
		"viewChange":          s.t("View the change"),
		"undoChange":          s.t("Undo this change"),
		"olderVersions":       s.t("Older versions"),
		"newestVersions":      s.t("Newest versions"),
		"criticalMachineCol":  s.t("Core machine"),
		"pausedNote":          s.t("New sessions are refused until a person resumes access."),
		"actorCommandLine":    s.t("%s (command line)", "{name}"),
		"versionN":            s.t("Version %s", "{n}"),
		"versionChanges":      s.t("What version %s changed", "{n}"),
		// shared controls
		"unit":        s.t("Unit"),
		"unitMinutes": s.t("minutes"),
		"unitHours":   s.t("hours"),
		"unitDays":    s.t("days"),
		"unitSeconds": s.t("seconds"),
		// round 2: monitoring
		"mcpAgentsNote":             s.t("Each client you connect signs in as one of your agents: a new one, or the one whose name you enter in the browser. You can see them and revoke their sign-ins here:"),
		"agentAccessOn":             s.t("Agent access to machines: normal"),
		"agentAccessOff":            s.t("Agent access to machines: paused"),
		"pauseAction":               s.t("Pause"),
		"resumeAction":              s.t("Resume"),
		"machineNotFound":           s.t("There is no such machine, or it is outside your machine access."),
		"connectorKeyHelp":          s.t("The public key the connector on the machine signs in to Beacon with, such as the content of its .pub file."),
		"confirmRemoveMachineTitle": s.t("Remove %s?", "{name}"),
		"confirmRemoveMachineText":  s.t("People and agents can no longer reach it through Beacon. Its sessions and recordings stay on record."),
		"confirmRepinTitle":         s.t("Re-pin the host key of %s?", "{name}"),
		"confirmRepinText":          s.t("Beacon will trust whatever host key the machine presents now. Check the fingerprint on the machine first."),
		"confirmRevokeSharesTitle":  s.t("Revoke the share links?"),
		"confirmRevokeSharesText":   s.t("Everyone who has a link to this session loses access to it at once."),
		"deploysSection":            s.t("Deploys"),
		"configVersionsSection":     s.t("Monitoring configuration versions"),
		"confirmUndoTitle":          s.t("Undo the change made in version %s?", "{n}"),
		"confirmUndoText":           s.t("The monitoring configuration goes back to what it was before this version. The undo is recorded as a new version."),
		"done":                      s.t("Done"),
	}
}
