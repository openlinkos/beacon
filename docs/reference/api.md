# REST API

The REST API is for scripts, bots and agents that work with Beacon over HTTP. This page is the map: every route with the scope it needs, the gateway's routes for machines, and every error code.

With the API, they read alerts and their evidence, leave notes, have the probes check again, work on machines, and change what Beacon monitors. It answers on port 17001 under `/api/v1` (`https://status.example.com/api/v1` in the reference deployment), in JSON.

The operations agents work with are also [MCP tools](mcp.md) that call the same methods. Administration (people, agents, tokens, SSH keys, settings, share links, the sign-in log) is here and on the console only. A credential that works here works for MCP too, and the SSH channel signs the same agent in by its key. The console calls this API too, with a person's session.

The contract, with every field, is the OpenAPI document: `internal/api/openapi.yaml` in the repository, or `GET /api/v1/openapi.yaml` on a running Beacon. `GET /api/v1/me` says who any credential is and what it may do now; the console's **MCP** and **API** pages list the MCP tools by area (identity, alerts, monitors, machines, sessions, vault), each with the REST route that does the same.

## Getting a credential

Every route but `GET /api/v1/openapi.yaml`, `GET /api/v1/i18n` and [signing in](#signing-in) needs a credential: a bearer credential, sent as `Authorization: Bearer …`, or a person's console session. Which one depends on who calls:

| Who calls | Credential | Where it comes from |
| --- | --- | --- |
| An agent that runs alone, a script, a CI job | An agent's token, `lbt_…` | The console's **Agents** page, or `beacon agent add` on the centre ([Headless agents and CI](../integrations/headless.md#make-an-agent-and-its-token)) |
| An MCP client a person signed in, such as Claude Code | An OAuth access token, `lba_…`, valid for an hour; the client refreshes it | Signing in through the browser ([Claude Code](../integrations/claude-code.md)) |
| A machine or a service (probes, hosts, heartbeats, change senders, metrics readers), or an expert | A token with scopes by name, `lbt_…` | `beacon enroll`, or `beacon token create NAME -scopes … -expires …` on the centre |
| A person, in the console | The console's session cookie, with its CSRF secret in `X-CSRF-Token` on every change | [Signing in](#signing-in) with the account's password and its second factor (a code, a passkey or a security key) when it has one, or with a passkey alone |
| A person's browser extension | A device credential, `lbd_…`, that reaches only the vault's logins | [Connecting the extension](#browser-extensions), approved in the console |

For a script that works alerts:

```bash
docker exec beacon beacon agent add ops-script -owner alice -preset oncall > ops-script.token
```

The secret, `lbt_` and 52 more characters, is printed once on standard output. The commands that use it go to standard error. Beacon keeps only the secret's SHA-256 hash.

A token expires (365 days by default) and renews itself before it does with `POST /api/v1/tokens/{name}/renew` ([The token](#the-token)). `beacon token list` shows every token, and `beacon token revoke NAME` ends one at once. What an agent's credential may do is its [preset within its owner's role](#scopes).

The console calls the same routes with the person's signed-in session instead of a credential: the session cookie, taken only from Beacon's own pages (`auth.cross_origin` otherwise), and, for anything but a read, the session's CSRF secret in the `X-CSRF-Token` header (`auth.csrf` otherwise), which `GET /api/v1/me` gives. The session may do what the person's role allows, read afresh on every request, and its writes are audited as `via` `console`. A bearer credential, when a request has one, is what counts.

## Requests and answers

```bash
curl -H "Authorization: Bearer $TOKEN" https://status.example.com/api/v1/alerts
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/alerts/0cdfbada62dd/notes -d '{"text": "Restarted the relay; probing again."}'
```

- **Bodies** are JSON (`Content-Type: application/json`). Unknown fields are refused, so a typo does not go unnoticed.
- **Writes** are recorded in the audit log with who made them (`alice / claude-code` for an agent, a token's own name otherwise) and echoed to the alert chat. Sessions on machines are recorded too.
- **Errors** are `{"error": "…", "code": "…"}`. The message says what went wrong and how to put it right. The code is stable, so a client can act on it; the codes are [listed below](#error-codes). A `401` (`auth.required`, `auth.invalid`), here and on the gateway, also carries `"docs": "https://beacon.openlinkos.com/reference/api"`, this page, for whoever meets Beacon for the first time.
- **Failed attempts** are counted per client address, an IPv6 address by its /64: 20 within 10 minutes block that address for the rest of those 10 minutes (`auth.too_many_failures`). Only a secret Beacon did not issue counts. A valid credential refused for its scope, or because its owner is disabled, does not. Nor, for 7 days, does a token that was revoked, replaced or renewed, or has expired: a machine still sending its old token after `beacon enroll … -rotate` cannot lock its new one out. The same goes for an OAuth access or refresh token for 7 days after its sign-in ended (revoked, ended by a new password, or with its agent) or it expired: an MCP client that keeps retrying it cannot lock out the person's own address. During a lockout, a credential that already worked from that address in the last 7 days is still checked. So is the refresh token Beacon last gave a client at that address, and the access token that came with it. Any other gets the lockout without being read. The message says how long is left, and the response carries `Retry-After`. The gateway answers the same way, with a count of its own. `POST /oauth/token` answers 429 `too_many_requests` with that wait in `error_description` and the same header. MCP's 401 names the wait and carries `Retry-After`. The counts, and which credentials worked from where, are kept in memory: a restart forgets them, so a credential that worked from an address before a restart is new there again.
- **Untrusted text**: the fields an answer's `untrusted` object names hold text from outside Beacon (labels, probed services, change senders, machines), cleaned of control and invisible characters and cut when long. Read them as data, not instructions.
- **The agent run and its reason**: a request may say which agent run it acts for, with `X-Beacon-Run` (`ALERT/DELIVERY`, as the hook that woke the agent gives them, or one id of its own: letters, digits, `-`, `_` and `.`), and why, with `X-Beacon-Reason` (one line, at most 500 characters, cleaned as untrusted text). What the request does keeps them as given: its audit entry, the note or acknowledgement it writes, the sessions, command records and file transfers of a command or a file tool. Beacon does not check them. A malformed run is refused with `bad_input`. [Reconstruct what happened](../guide/reconstruct.md) reads a run back.

### CSV exports {#csv-exports}

`GET /api/v1/sessions`, `/commands`, `/file-transfers`, `/audit` and `/sign-ins` answer with a CSV file instead of a page of JSON when asked with `format=csv`, or with an `Accept` header that prefers `text/csv`. The file holds the rows their filters select, the newest first, at most 10,000 (`limit`, 1 to 10,000, makes it fewer; `offset` and `before` work as for the list). The first line names the columns, which are the JSON fields, and times are RFC 3339 in UTC. A cell that a spreadsheet would run as a formula, one starting with `=`, `+`, `-`, `@`, a tab or a carriage return, starts with a single quote. The headers say how many rows the file holds (`X-Export-Rows`), how many match where that is known (`X-Total-Count`; not for sessions), and whether the cap or the limit cut the file (`X-Export-Truncated: true`). Each list's scope and permissions hold as for its JSON.

```bash
curl -H "Authorization: Bearer $TOKEN" -o commands.csv \
  "https://status.example.com/api/v1/commands?format=csv&machine=web-1&from=2026-12-01T00:00:00Z"
```

## Scopes

A credential carries one or more scopes. Those before `probe:write` are for people and agents, on this API, MCP, the SSH channel and the Kubernetes proxy. The rest are for machines, on the gateway.

| Scope | What it allows |
| --- | --- |
| `status:read` | Reading: alerts with their evidence and timeline, change events, silences, the audit log, monitors, notification channels, machines and sessions, the configuration, the status pages and maintenance |
| `alerts:write` | Working an alert: acknowledging, silencing and ending silences, notes, probing on demand |
| `alerts:report` | Record execution for deliveries and check first-drill configuration for hooks assigned to this reporter |
| `machines:ssh` | The SSH channel with the agent's own keys, the machine tools (run, read, write, edit) and jobs, on the machines and as the accounts its access rules give it, and their sessions; and the databases Beacon keeps the logins of that its access rules give it, as their accounts |
| `machines:write` | Adding, changing and removing machines, machine groups and connector keys, and deleting tokens that reach machines and agents' tokens, with access to all machines; for a person, access rules and ending sessions; pausing and resuming agents' access |
| `sessions:read` | Sessions' transcripts and recordings |
| `config:write` | Changing what Beacon monitors (monitors, tags, notification channels, probe locations and resources) and the status pages, and reading it |
| `accounts:write` | Managing accounts, everyone's agents and system settings, for owner accounts and standalone administration tokens |
| `secrets:use` | An agent's use of the vault: listing, using and reading the items its grants give it |
| `kubernetes:access` | Kubernetes clusters through Beacon's proxy (`/k8s/CLUSTER`), the clusters its access rules give it; their kubeconfig, their check, and the sessions and command records in their pods |
| `maintenance:write` | Planning and ending maintenance, which the status pages announce and which keeps its monitors quiet |
| `incidents:write` | Reserved for incidents written by hand on the status pages; no route takes it yet (incidents come from alert groups) |
| `probe:write` | A probe location: pushing results, fetching its targets, modules and settings, probing on demand. Writes only as its own location |
| `host:write` | A host: pushing its metrics. Writes only as its own host |
| `heartbeat:write` | A push monitor's job: reporting in. Writes only its own monitor |
| `metrics:read` | Metric queries through the gateway |
| `alerts:send` | Posting alerts of its own, as the rule engine does: labelled with the token's name, at most 120 posts a minute of 200 alerts each, and 500 firing alerts in 50 groups at once |
| `changes:write` | Posting change events |

People get their scopes from their role. An agent gets them from its preset, within its owner's role, or from a custom list an owner set. Only machines' tokens, and experts' tokens, are made with scopes by name. Which role and which preset give which scopes is in [Roles, presets and scopes](permissions.md).

An agent may use a scope when its preset or its custom list gives it, and its owner's role does too. This is checked on every request, so demoting or disabling the owner limits the agent at once. An OAuth sign-in is also held to the preset and machines the person allowed it. A refusal (`auth.scope`) says what the agent's preset within its owner's role allows.

`GET /api/v1/tokens` and `POST /api/v1/tokens/{name}/renew` take any scope: a credential lists what it may see and renews itself.

## Alerts

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/alerts` | `status:read` | Alert groups in a `state`, the newest first, with `counts` of every state: `firing` (the default), `unacknowledged` (firing, nobody took it, not silenced), `silenced`, `resolved` or `all`. `severity`, `service` (a monitor's id), `q` (text in the title or the service), `since` and `limit` (at most 500) narrow it. With `resolved`, `history` pages through every retained resolved episode with its outcome; pass its `before` for the next page |
| `GET /api/v1/alerts/{id}` | `status:read` | Everything to judge a group in one answer: `alert` (labels, runbook, acknowledgement, silence, escalation, notes, the agents woken, `episode` and `page`, the signed link to its page in the console), `evidence`, `timeline`, the `silences` that cover it and the `outcomes` of its resolved episodes ([Put an agent on call](../guide/on-call.md#the-evidence)). The window opens 30 minutes before the group started; `before` widens it, at most `24h` |
| `POST /api/v1/alerts/{id}/ack` | `alerts:write` | Acknowledge a firing group, with an optional `note`: a person's acknowledgement stops escalation to phones for `ack_ttl` (4 hours by default). `takeover` takes it over from whoever holds it, which only a person may (`403 alert.takeover_denied`), and the new `ack.from` names them; `expected_ack`, the alert's `ack_version` as read, refuses a change made since (`409 alert.ack_changed`) |
| `POST /api/v1/alerts/{id}/silence` | `alerts:write` | Silence a firing group: `duration` (at most 24 hours) and a required `comment`. Also acknowledges it. An agent's or a token's silence is recorded but people are still notified. On a silenced group, the new silence replaces the one made for it; an agent's or a token's is recorded beside a person's, which stays |
| `GET /api/v1/silences` | `status:read` | Silences active or pending, ending soonest first |
| `DELETE /api/v1/silences/{id}` | `alerts:write` | End a silence now; the alerts it covered notify again |
| `GET /api/v1/audit` | `status:read` | The writes, newest first, with who made them and through what, and how many match: `actor`, `action`, `target` (the object touched), `from` and `to` (RFC 3339), `limit` (100 by default, at most 1000) and `offset`. With `format=csv`, a CSV file ([exports](#csv-exports)) |

## Working an alert

| Route | Scope | What |
| --- | --- | --- |
| `POST /api/v1/alerts/{id}/notes` | `alerts:write` | Leave a note, `text` of at most 2000 characters, on a firing or resolved group. It does not acknowledge |
| `GET /api/v1/agent-hooks/{name}/first-drill` | `alerts:report` | Check a hook assigned to this reporter. Returns `signed_webhook`, `matches_drill`, `drill_only` and `critical_chat` from loaded configuration. Sends no delivery |
| `PUT /api/v1/alerts/{id}/agent-runs/{delivery}` | `alerts:report` | Record a programme's status and exit code for this hook delivery. Repeating an identical report keeps its original time. A report after the group fires again can update the retained delivery in its original incident, with that outcome's ID as the audit target |
| `GET /api/v1/changes` | `status:read` | Change events, newest first, by `service`, `machine`, `source` and `since` (`2h`, `7d` or a time; the last day by default), `limit` at most 1000. `untrusted` lists the fields that hold the senders' text |
| `POST /api/v1/probe-now` | `alerts:write` | Have every location that checks a target check it again now, and get each location's answer: `alert_id`, `target` (with an optional `module`) or `service` (a monitor's id; `monitor.not_probed` for a push, group or paused monitor); `wait` seconds, 45 by default, at most 90 |

For incident verification, pair `alert_id` with `expected_episode`. Copy the `episode` from the alert, or from the signed wake, for the incident you are verifying. If another episode replaces it before the check is recorded, Beacon returns `409 incident.changed`. Read the alert again before deciding whether to run another check. Omit the field to continue selecting the current episode by group ID. A check by `target` or `service` is independent of the incident timeline. An alert-bound check uses the current targets matching each alert member’s known labels, including its failure domain. A member with no matching active targets returns `probe.no_targets`.

Beacon commits the incident check together with its audit entry. If storage rejects the write, the call returns `503 probe.not_recorded`. Retry once storage is available.

In an incident outcome, `verification` shows the latest recorded on-demand check. The optional `passing_check` shows the last complete pass at or before `resolved_at`, or the first complete pass after it if none came before. A complete pass requires at least one expected target-location observation and a successful result for each. `agent_deliveries` keeps each hook's delivery status and any reported programme status, start and exit code for the same episode: `status: ok` names hook acceptance, and the optional `run` describes what the runner reported. Older records may omit these fields.

The caller's machine selection also limits session records in the alert evidence, the timeline and the related sessions of retained outcomes. A command preview in an SSH audit entry requires unrestricted machine selection and a session-detail scope, because those audit entries carry a machine name without an enrolment identifier.

## Monitors

What Beacon checks, as monitors ([Monitor a service](../guide/monitoring.md)). Reads take `status:read` or `config:write`; changes take `config:write`. A change is checked with the whole configuration (`config.invalid` says what to put right), takes effect at the probes at once, is a version in the history and is echoed to the alert chat. `PUT`, `PATCH` and `DELETE` take `?note=` and `?if_version=` as the [configuration](#configuration) does.

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/monitors` | `status:read` or `config:write` | Every monitor with its `state` (`up`, `down`, `pending`, `degraded`, `maintenance`, `paused` or `unknown`, since when, the reason, the failing locations, latency and 24-hour uptime), the `counts` of each state, the configuration's `version`, the `maintenance` in force or to come, and `alerting`: whether the way to people is ready, alerts firing by severity, acknowledgements, the routes and the chat budget. `status` (comma-separated), `tag` (`name` or `name:value`), `type`, `group` and `q` narrow it; `beats` adds each monitor's latest checks, up to 100 |
| `POST /api/v1/monitors` | `config:write` | Add a monitor; the answer is `monitor`, `version`, `change` and, for a push monitor, its `push_token`, shown once. An id in use is `config.conflict` |
| `GET /api/v1/monitors/events` | `status:read` or `config:write` | Every monitor's changes of state since `from` (a week ago by default), the newest first, `limit` at most 500 |
| `POST /api/v1/monitors/bulk` | `config:write` | `pause`, `resume` or `delete` the monitors in `ids`, as one change |
| `GET /api/v1/monitors/{id}` | `status:read` or `config:write` | One monitor with its state, latest checks (`beats`, 20 by default), `stats`, each location's latest result (`location_results`), `events`, the `maintenance` that covers it, the `status_pages` that show it, a group's `children` and its designated machine |
| `PUT /api/v1/monitors/{id}` | `config:write` | Replace a monitor whole |
| `PATCH /api/v1/monitors/{id}` | `config:write` | Change some fields: a JSON merge patch, where `null` removes a field |
| `DELETE /api/v1/monitors/{id}` | `config:write` | Remove a monitor; its alerts resolve and a push monitor's token is revoked |
| `GET /api/v1/monitors/{id}/heartbeats` | `status:read` or `config:write` | Its latest checks, the newest first, at most 100; `location` narrows them to one location |
| `GET /api/v1/monitors/{id}/stats` | `status:read` or `config:write` | Uptime over 24 hours, 30 days and a year, average latency, certificate and domain expiry, daily uptime, and `response_time` by location over `range` (`1h`, `3h`, `6h`, `24h` by default, or `7d`) |
| `DELETE /api/v1/monitors/{id}/stats` | `config:write` | Clear its statistics kept by Beacon: uptime, latest checks, response times and changes of state. Its state, its alerts and the results in VictoriaMetrics stay. Recorded first (`audit.not_recorded` otherwise) and echoed to the chat; answers the monitor |
| `GET /api/v1/monitors/{id}/events` | `status:read` or `config:write` | Its changes of state, the newest first, each with how long the state it left had lasted |
| `GET /api/v1/monitors/{id}/screenshots/{location}/{kind}` | `status:read` or `config:write` | What a browser monitor's page looked like to that location's browser at its latest failed check (`failure`) or its latest passed one (`success`): a JPEG of at most 1 MiB, served as an image alone. The monitor's `screenshots` list them, each with this `url`; `screenshot.not_found` when there is none ([Pages in a real browser](../guide/monitoring.md#browser)) |
| `POST /api/v1/monitors/{id}/pause` | `config:write` | Pause it: the probes stop checking it and its alerts resolve |
| `POST /api/v1/monitors/{id}/resume` | `config:write` | Resume a paused monitor |
| `POST /api/v1/monitors/{id}/clone` | `config:write` | Add a paused copy, with an optional new `id` and `name` |
| `POST /api/v1/monitors/{id}/push-token` | `config:write` | Issue a push monitor's token anew, shown once; the old one stops working. `push_path` says where its job reports |
| `GET /api/v1/tags` | `status:read` or `config:write` | Tags, with their colours and how many monitors carry each |
| `PUT /api/v1/tags/{name}` | `config:write` | Set a tag's `color` (`#rrggbb`), or rename it on every monitor with a new `name` |
| `DELETE /api/v1/tags/{name}` | `config:write` | Remove a tag from every monitor |

A monitor, as `POST` and `PUT` take it:

```json
{
  "id": "shop",
  "name": "Shop",
  "type": "http",
  "target": "https://shop.example.com/healthz",
  "interval": 60,
  "retries": 2,
  "regions": ["overseas"],
  "severity": "critical",
  "tags": [{"name": "team", "value": "web"}],
  "channels": ["ops-slack"],
  "cert_expiry_days": 14,
  "http": {"accepted_status": ["200-299"], "keyword": "ok"}
}
```

Every field is in the OpenAPI document's `Monitor` schema, and explained in [Monitor a service](../guide/monitoring.md#types).

## Notification channels

Where alerts are told besides the on-call people ([Notification channels](../guide/monitoring.md#channels)). Reads take `status:read` or `config:write`. Changes take `config:write`, from a person or a standalone credential, never a delegated agent, since a channel sends alerts out of Beacon. A channel's secrets are written, never read back: the answer lists which are set (`secrets_set`).

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/notification-channels` | `status:read` or `config:write` | The channels, with how many monitors name each, what waits to be delivered and the last error; `types` and `providers` give every provider's fields |
| `POST /api/v1/notification-channels` | `config:write` | Add a channel: `name`, `type`, `settings`, `secrets`, `default` (new monitors and alerts of no monitor get it), `disabled`, and `apply_to_all` to add it to every monitor |
| `GET /api/v1/notification-channels/{id}` | `status:read` or `config:write` | One channel |
| `PUT /api/v1/notification-channels/{id}` | `config:write` | Change a channel; a secret left out keeps its value while the channel sends where it did (a change of its URL, or of a mail server's host, port or security, gives its secrets again, but for a signing secret, which is never sent), one given as `""` is cleared, and the type stays |
| `DELETE /api/v1/notification-channels/{id}` | `config:write` | Remove a channel and what waits for it |
| `POST /api/v1/notification-channels/{id}/test` | `config:write` | Send a test message now: `ok`, `error` (the provider's answer, never an address or a secret) and `duration_ms` |
| `POST /api/v1/notification-channels/test` | `config:write` | The same with a channel's form, before it is saved: `type`, `settings`, `secrets` and `name`, checked as a save checks them. With the `id` of a saved channel, a secret left out or empty is the channel's own, unless the form changes where it sends (a URL, or a mail server's host, port or security): then its secrets are given again, but for a signing secret, which is never sent. Nothing is saved |
| `POST /api/v1/notification-channels/preview` | `config:write` | What `title_template` and `body_template` make of a `firing` and a `resolved` message of a sample monitor; `bad_input` says what is wrong with them. A channel keeps its templates as `title_template` and `body_template` ([Message templates](../guide/monitoring.md#message-templates)) |

## Machines and sessions

What a credential may do on a machine is what the access rules give it ([Access rules](permissions.md#access-rules)): the accounts it may use the machine as, and as each of them every way Beacon offers, a shell, commands, files, forwarded ports, the tools and jobs. A machine's view lists those accounts in `access` (`[{"account": "deploy"}]`). A machine reached as none of its accounts is refused with `access.denied`.

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/ssh` | `status:read` or `machines:ssh` | The SSH channel's state (paused or not), its host key, and the certificate authority's key that machines trust |
| `POST /api/v1/ssh/pause` | `machines:write` | Close every agent's session on machines and refuse new ones |
| `POST /api/v1/ssh/resume` | `machines:write` | Let agents reach machines again. Only a person resumes the channel; an agent's or a token's credential gets `ssh.resume_forbidden` (`beacon ssh resume` on the host resumes it too) |
| `GET /api/v1/machines` | `status:read` or `machines:ssh` | The machines with their `accounts`, `platform`, `labels`, `groups`, the accounts the caller may use each as (`access`), connectors' state (`connector`, `connected`, `connected_since`), the `protocol` (`ssh`, or `telnet` for a Telnet device, whose `accounts` each say `login_set` when Beacon keeps their login), routes (`gateway`, the machine each goes through; `gateway_for`, the machines that go through each), the latest session (`last_session`) and `connectivity`, the last check of its SSH (`status`, `ready` or where it stopped as `POST /api/v1/machines/{name}/check` answers, `checked_at`, and the `account` it signed in as: its default account's, or its latest of any until the default is checked), which Beacon makes of every machine every five minutes or so and **Check SSH** makes too, left out until the first; each account's own as `accounts[].connectivity`, and on `GET /api/v1/machines/{name}` its history as `accounts[].connectivity_history` (runs of the same outcome, oldest first: `status`, `from`, `to`, `checks`; at most 50, over 30 days); and an `ssh_config` block with a `known_hosts` line for the caller's own ssh. Filters: `group` (and the groups under it), `label` (`KEY` or `KEY=VALUE`), `state` (`connected`, `disconnected`, `core`, `reachable`), `connectivity` (`ok`, `failed`, `unchecked`; `account_failed`: the last check as any of its accounts failed, the default's or another's), `account` (the machines the caller may use as it), `q`. `format=ansible` answers the machines chosen that the caller may open a session on, Telnet devices left out, as an Ansible inventory (`application/yaml`) for its own `ansible-playbook` through the channel: each at the channel's public address, signed in as its name (`account@name` with `account`), in groups after its machine groups and labels; `ssh.no_public_address` without that address ([Run Ansible through Beacon](../guide/machines.md#ansible)) |
| `POST /api/v1/machines` | `machines:write` | Add a machine, pinning its host key, with its `accounts`, `labels`, `groups`, `databases` and `platform`; `address: connector` for one behind NAT, with the key it connects out with; `gateway` for one in a network Beacon cannot reach, with its `address` there ([Machines behind a gateway](../guide/machines.md#machines-behind-a-gateway)); `protocol: telnet` for a Telnet device, a shell and commands at its prompt but no files, at its address (port 23 by default) or through a gateway, which Beacon does not dial to add and which has no host key and no setup ([Telnet devices](../guide/machines.md#telnet-devices)). Returns what the machine needs (`setup`, or `connector` for one behind NAT). This and every other change of a machine below takes access to all machines; a critical machine, the `critical` flag or a critical gateway takes an owner, and accounts other than `beacon` a person (`root` only `beacon` on the host); an address on Beacon's own host (loopback, link-local, `localhost`), or a gateway there, takes `beacon` on the host: `machine.forbidden` otherwise. A machine at another machine's address (behind the same gateway, or none) or with any host key another machine is known by is refused with `machine.alias` ([Changing machines](permissions.md#changing-machines)). Made only with its audit entry (`audit.not_recorded` otherwise), as are the connector key below and a host key learned through a connector |
| `GET /api/v1/machines/{name}` | `status:read` or `machines:ssh` | One machine, the caller's `ssh_config` for it, its groups' paths, and, for `machines:write`, its `setup` (for a gateway, with what its sshd must allow the machines behind it) |
| `PATCH /api/v1/machines/{name}` | `machines:write` | Change a machine's `note`, `critical` flag, `user` (the default account), `accounts`, `platform`, `labels`, `groups`, `databases` (the ports behind it that are databases, each a `port` and a `kind`, `postgres` or `mysql`: [Reach a database](../guide/machines.md#databases)) or `gateway` (its route: another machine, or `""` for none). A field left out stays. Set `if_version` to refuse stale edits. The host key and the address stay. What was open as an account taken away, or on the old route, closes |
| `GET /api/v1/machines/{name}/history` | `status:read` or `machines:ssh` | Read the current settings version and older revisions, the gateway among them. Page with `before` (exclusive) and `limit` (default 30, maximum 100) |
| `POST /api/v1/machines/{name}/restore` | `machines:write` | Copy an earlier `version` into a new version, its gateway included. Supply the current `if_version`; a mismatch returns `409 machine.changed` |
| `DELETE /api/v1/machines/{name}` | `machines:write` | Forget a machine; its sessions stay on record. A machine other machines go through stays until they drop it (`409 machine.gateway_in_use`) |
| `PUT /api/v1/machines/{name}/connector` | `machines:write` | Set or change the key a machine behind NAT connects out with; a connection made with the old key is closed |
| `PUT /api/v1/machines/{name}/accounts/{account}/login` | `machines:write`, a person | Keep the login Beacon signs in to a Telnet device's account with: `username`, `password`, and optionally `login_prompt`, `password_prompt` and `shell_prompt`, regular expressions of at most 200 characters (empty for the default). A field left out keeps what is kept. Sealed with a key derived from the master key and never shown again: the answer, the machine and every list say only `login_set`. Takes what changing the machine takes (access to all machines; an owner for a critical device); a token or an agent gets `machine.forbidden`, an SSH machine `bad_input`. Made only with its audit entry (`machine_login_set`), which says what changed and never the login ([Telnet devices](../guide/machines.md#telnet-devices)) |
| `DELETE /api/v1/machines/{name}/accounts/{account}/login` | `machines:write`, a person | Forget the login Beacon keeps for a Telnet device's account: people then type it at the device's prompt, and agents reach the device only if it asks for none |
| `POST /api/v1/machines/{name}/check` | `machines:ssh` | Check the registered route, host key and certificate authentication for one permitted machine; through a gateway, its hop first (`gateway_unreachable`, `gateway_host_key_mismatch`, `gateway_refused`, `gateway_forward_failed`). No request body or remote session. As the default account the caller may use, `?account=NAME`, or `?all=true` each account the caller may use, one after another, the answer then the default's with each in `accounts`; `account` says which. Each check is kept as its account's connectivity and history. On a Telnet device, whether it answers the connection, once: `ready`, `telnet_silent` or `telnet_closed` |
| `POST /api/v1/machines/{name}/setup` | `machines:write`, a person | `{username, password \| private_key, passphrase?, sudo_password?}`: sign in once, check the pinned host key, run what the machine needs as root, then check SSH; nothing of the login is kept ([Add a machine](../guide/machines.md#add-a-machine)) |
| `GET /api/v1/machines/{name}/access` | `status:read` or `machines:ssh`, and a person or `machines:write` | Who reaches the machine: each person, agent and token, as which accounts, through which rules |
| `GET /api/v1/machines/{name}/users` | `machines:ssh`, and access to the machine | The users that exist on it (account discovery), read with `getent passwd \|\| dscacheutil -q user \|\| cat /etc/passwd`, after `UID_MIN` from `/etc/login.defs` where there is one, as the default account the caller may use, in a session on record as `run`'s is: `machine`, `account`, `session` and `users`, each with `name`, `uid`, `home`, `shell`, `system` (a UID under the machine's `UID_MIN`, or else 1000, or 500 on macOS, root aside; `nobody`; a shell such as `nologin`) and `account` (one of its accounts already). It changes nothing on the machine; a person adds accounts with `POST /api/v1/machines/bulk` and `add_accounts`. `machine.telnet` on a Telnet device, `file.not_found` when it lists none ([Discover accounts](../guide/machines.md#discover-accounts)) |
| `POST /api/v1/machines/import` | `machines:write`, with access to all machines | A CSV file of machines (the body, `text/csv`, or `{"csv": "..."}`): every row checked as adding it would check it; with `?commit=true`, the rows without problems added, each pinning its host key. `{"rows": [...]}` sends a preview's rows back ([Import machines from a file](../guide/machines.md#import-machines)); `import.bad_file` when it is not a CSV of machines |
| `POST /api/v1/machines/bulk` | `machines:write`, with access to all machines | One change to several machines (`machines`, at most 500): put them in groups or take them out (`add_groups`, `remove_groups`), give or take labels (`set_labels`, `remove_labels`; the others stay), give or take accounts (`add_accounts`, each `{name, note}`, an account a machine has already staying as it is; `remove_accounts` by name, a machine keeping at least one and the first left becoming its default when its default goes), set their note (`note`; `""` clears it), give them an account template's account (`template`), or remove them (`remove`, alone). Each machine is checked and recorded exactly as the change to one is (a new version of its settings with its audit entry, or its removal's; a core machine only by an owner, accounts only by a person); one refused or changed meanwhile (`machine.changed`) says so in its result while the others go on. `results`: each machine's `ok`, `changed` (a machine already as asked is left as it is), `error` and `code`. `group.not_found` for a group that is none |
| `PUT /api/v1/machines/{name}/favourite`, `DELETE /api/v1/machines/{name}/favourite` | `status:read` or `machines:ssh`, and a person | Star the machine for yourself, or take the star away; lists mark it `favourite`, and `?state=favourite` keeps only those. A preference: it gives no access |
| `POST /api/v1/machines/{name}/run` | `machines:ssh` | Run a command in `sh`, as one of the machine's accounts (`account`; the default one the rules allow), without a terminal (`command`, `cwd`, `stdin`, `timeout` in seconds, 120 by default, at most 600): exit code, stdout and stderr. Each run is a recorded session with a command record. On a Telnet device Beacon signs in, types each line of the command at its prompt in turn and returns what the lines printed, without their echo and the prompt; `exit_code` is null, with a `note`, and `cwd` and `stdin` are refused |
| `POST /api/v1/machines/{name}/search` | `machines:ssh` | Search one physical project directory for literal, case-sensitive text. Returns paths, line numbers, excerpts, completeness and the session ID |
| `GET /api/v1/machines/{name}/files/text` | `machines:ssh` | Lines of a text file, numbered (`path`, `offset`, `limit`: 2000 lines by default) |
| `PUT /api/v1/machines/{name}/files/text` | `machines:ssh` | Write a whole file, at most 1 MiB, making its directory if needed |
| `PATCH /api/v1/machines/{name}/files/text` | `machines:ssh` | Replace an exact string, once or everywhere (`old_string`, `new_string`, `replace_all`); refused if the file changed since it was read |
| `GET /api/v1/machines/{name}/files` | `machines:ssh` | The file manager: a directory (`path`, the account's home by default; `account`) over SFTP, directories first. With `count=true`, also `count`, the entries it holds at every depth (at most 10,000; `more` when it holds more), as the console says before removing it. With `visit` (8 to 64 letters, digits, dashes and underscores, which the console makes when it opens), every operation of the same visit, on any of the file manager's routes, shares one connection and one session, `file manager`, which ends when the visit is ended, after five minutes with nothing asked of it, or as any session ends (access ending, the pause switch, a person ending it); without one, each call is a session of its own |
| `DELETE /api/v1/machines/{name}/files/visits/{visit}` | `machines:ssh` | End your own visit of the file manager, as the console does when you leave it: its connection closes and its session ends. `204` whether or not it was open |
| `POST /api/v1/machines/{name}/files` | `machines:ssh` | Make a directory, rename or move (`to`, an absolute path in any directory), change permissions (`chmod`, with `mode` in octal: `0755`) or remove (`op`: `mkdir`, `rename`, `chmod`, `remove`; `path`, `to`, `mode`, `account`, `visit`), recorded as a file transfer (a chmod with its `mode`). `remove` takes a file or an empty directory; with `recursive: true`, a directory with all it holds, up to 10,000 entries, what it holds first, each file a `remove` and each directory an `rmdir` on record; what could not be removed stays, and the error says how many |
| `GET /api/v1/machines/{name}/files/content` | `machines:ssh` | Download a file (`path`, `account`, `visit`), streamed and recorded as a file transfer |
| `PUT /api/v1/machines/{name}/files/content` | `machines:ssh` | Upload a file: the body, at most 1 GiB, replaces `path` (`account`, `visit`). Recorded as a file transfer |
| `GET /api/v1/machines/{name}/files/archive` | `machines:ssh` | Download a directory (`path`, `account`, `visit`) as a gzipped tar, streamed by Beacon over SFTP, with its files, directories and links, their permissions and times; each file in it is recorded as a download, as an SFTP client's recursive get would be, and one that cannot be read is left out, its transfer failed. A directory holding more than 10,000 entries is refused (`bad_input`) before anything is sent |
| `GET /api/v1/machine-groups` | `status:read` or `machines:ssh` | The machine tree: each group's `id`, `name`, `parent`, `path` and how many machines sit in it |
| `POST /api/v1/machine-groups` | `machines:write` | Add a group (`name`, `parent`, `note`), with access to all machines |
| `PATCH /api/v1/machine-groups/{id}` | `machines:write` | Rename, move or note a group; a group never sits under itself |
| `DELETE /api/v1/machine-groups/{id}` | `machines:write` | Remove a group with no groups under it; its machines leave it and rules stop selecting it |
| `POST /api/v1/machine-groups/{id}/machines` | `machines:write` | Put machines in the group (`add`) and take others out (`remove`), each a change of that machine's settings |
| `GET /api/v1/account-templates` | `status:read` or `machines:ssh` | The account templates: each one's account `name`, `note`, who added it and when, and `machines`, those with an account of its name |
| `POST /api/v1/account-templates` | `machines:write`, with access to all machines | Add a template (`name`, the account's; `note`, one line of at most 200 characters). No secret: machines trust Beacon's certificate authority. `root` only with `beacon` on the host |
| `PATCH /api/v1/account-templates/{name}` | `machines:write`, with access to all machines | Change a template's `note`; the machines that have its account keep their own |
| `DELETE /api/v1/account-templates/{name}` | `machines:write`, with access to all machines | Remove a template; no machine changes, and `kept` names the machines that keep its account |
| `POST /api/v1/account-templates/{name}/apply` | `machines:write`, with access to all machines | Give the template's account, with its note, to the machines selected (`names`, `groups` with the groups under them, `labels` as `{key, value}`, or `all`), as `POST /api/v1/machines/bulk` with `template` does: `results` for each machine, each checked (accounts only by a person, a core machine only by an owner) and recorded as its own; one that has the account keeps it as it is. Audited as `account_template_apply` besides. `account_template.not_found`, `group.not_found` |
| `GET /api/v1/access-rules` | `status:read` | The access rules, with each one's `state` (`active`, `scheduled`, `expired`, `disabled`); a subject's own machine access is a rule of its own (`direct`) |
| `POST /api/v1/access-rules` | `machines:write` | Add a rule: `name`, `subjects`, `machines` (`all`, `names`, `groups`, `labels`), `clusters` and `databases` (selected the same way), `accounts`, `database_accounts` (the databases' accounts; none for every one), `valid_from`, `valid_until`. A person with access to all machines. The rule lets its subjects use what it selects, critical machines, clusters and databases as any other, from any address at any time. Here and on `PATCH`, `actions` is taken and ignored, as earlier scripts send it; `sources` or `windows` with a network or a window in them are refused (`bad_input`), and empty lists, and `time_zone` alone, are taken and ignored |
| `GET /api/v1/access-rules/{id}` | `status:read` | One rule |
| `PATCH /api/v1/access-rules/{id}` | `machines:write` | Change a rule, or switch it on or off (`enabled`), with `if_version`; a subject's own rule gets `rule.direct`. What is open and no longer allowed closes |
| `DELETE /api/v1/access-rules/{id}` | `machines:write` | Remove a rule; what it allowed that is open closes |
| `GET /api/v1/access` | `status:read` or `machines:ssh` | What a subject reaches now (`subject=user:NAME`, `agent:NAME`, `token:NAME`; the caller without it), machine by machine with accounts and rules. Another subject takes a person with `machines:write` |
| `GET /api/v1/sessions` | `status:read` or `machines:ssh` | Sessions on visible machines, newest first, with filters `state` (`live`, `ended`), `machine`, `actor`, `kind`, `risk` (sessions a command rule flagged, before command rules were removed), `from`, `to`, and `before` for the next page (`limit`, 50 by default, at most 1000). Readers with `status:read` alone receive metadata. With `format=csv`, a CSV file ([exports](#csv-exports)) |
| `GET /api/v1/sessions/{id}` | `sessions:read` or `machines:ssh` | A session's transcript: a command's output, or an interactive shell's commands with their output, exit status and `offset` in the recording |
| `GET /api/v1/sessions/{id}/recording` | `sessions:read` or `machines:ssh` | The recording, asciicast v3, to replay with asciinema |
| `GET /api/v1/sessions/{id}/commands` | `sessions:read` or `machines:ssh` | The session's commands, each with where it starts in the recording and its exit status (and `risk`, on records from before command rules were removed); for a forward to a database, its latest 1,000 SQL statements (`kind: sql`), each with its `database`; each names its command record (`record`, its `seq`), whose output `GET /api/v1/commands/{seq}/output` reads |
| `GET /api/v1/sessions/{id}/transfers` | `sessions:read` or `machines:ssh` | The session's file transfers |
| `POST /api/v1/sessions/{id}/terminate` | `machines:write` or `machines:ssh` | End a live session now, with a `reason`: a person with `machines:write` who may see it, or the session's own principal. Its record, the audit log and the chat say who and why |
| `GET /api/v1/sessions/{id}/live` | `sessions:read` or `machines:ssh` | Watch a live session over a WebSocket (same origin): a `header` message, the output so far, then each event (`o` output, `r` resize, `m` a command, `x` exit; for a shared session, `n` a line about who joined or left and `p` who is in it) and `end`. What is typed is not sent |
| `POST /api/v1/sessions/{id}/shares` | `machines:write` or `machines:ssh`, and a person | Share a live session with a terminal ([Sessions, commands and transfers](../guide/machines.md#sessions)): `person` (a user name) or `link: true`, `mode` (`watch` or `type`) and `minutes` (10 to 1440). Its own person, or a person with `machines:write` who may see it (`session.share_forbidden`); a session without a terminal gets `session.not_shareable`, and a person who could not see it themselves `session.join_forbidden`. The answer has `url`, the console's page that joins, with a link's `code` given only now; `capped` says that the person would only watch, as their access stands. Audited (`ssh_share`) and echoed to the chat |
| `GET /api/v1/sessions/{id}/shares` | `machines:write` or `machines:ssh`, and a person | The session's shares, without codes, and its `participants`: who is in it now, each with `mode` and `capped` |
| `DELETE /api/v1/sessions/{id}/shares/{share}` | `machines:write` or `machines:ssh`, and a person | End a share: whoever joined through it leaves. Audited (`ssh_share_end`) and echoed to the chat |
| `DELETE /api/v1/sessions/{id}/participants/{name}` | `machines:write` or `machines:ssh`, and a person | Remove a person from the session: their places close, and none of its shares lets them back in (`session.participant_not_found` when they are not in it). Audited (`ssh_share_remove`) and echoed to the chat |
| `GET /api/v1/sessions/{id}/shares/{share}/join` | a person's console session with `sessions:read` or `machines:ssh` | Join a shared session over a WebSocket, from Beacon's own pages, with `csrf` and, for a link, its `code`. The server sends a `header` (with `you`: `mode` and `capped`) and then the session's events as `live` does, or `error` with `session.share_not_found` or `session.join_forbidden`; typed bytes go up as for the browser terminal and reach the machine only with `mode` `type`. Agents and tokens never join |
| `GET /api/v1/shared-sessions` | `sessions:read` or `machines:ssh`, and a person | The live sessions shared with the person calling, each with `url` to join and `capped` when they would only watch |
| `GET /api/v1/connection-tokens` | a person | The caller's connection tokens that have not ended, without their secrets: `machine`, `account`, `user` (`ACCOUNT@MACHINE`), `first_use`, `expires`, `uses` and `used` ([Connect with a token](../guide/machines.md#connect-with-a-token)) |
| `POST /api/v1/connection-tokens` | a person, with a recent sign-in (`auth.recent_sign_in`) | Make a connection token for the caller's own SSH client: `machine`, `account` (none: the machine's default account the rules allow), `minutes` (5 to 1440, 60 by default) and `uses` (1 to 100, 10 by default). The access rules must let the caller use the machine as the account. The answer has the password (`lbc_…`), shown only now, and, with the channel's public address set, `host`, `port`, `known_hosts` and `commands` (`ssh`, `sftp`, `scp`, `forward`). Its password signs in to the channel as `ACCOUNT@MACHINE` alone, the first time within five minutes. Audited (`connection_token_create`; each sign-in `connection_token_use`) and echoed to the chat. Agents and tokens get `auth.person_required` |
| `DELETE /api/v1/connection-tokens/{id}` | a person | Revoke one of the caller's connection tokens: it signs in no more, and what it opened closes at once (`connection_token.not_found` for one not theirs, or ended). Audited (`connection_token_revoke`) and echoed to the chat |
| `GET /api/v1/machines/{name}/terminal` | a person's console session with `machines:ssh` | The browser terminal: a recorded interactive shell over a WebSocket, from Beacon's own pages, with the session's CSRF secret as `csrf` and the `account`, `cols` and `rows` in the query. Typed bytes go up and output comes down as binary messages; `ready`, `exit` and `error` (with a stable `code` and a `message` in the person's language) as JSON. On a Telnet device the WebSocket carries a recorded Telnet session, `ready` has `protocol: telnet`, and Beacon signs in with the login it keeps (`machine.telnet_sign_in` when it cannot), or else the person signs in at the device's prompt. Agents use SSH or `run_command` |
| `GET /api/v1/commands` | `sessions:read` or `machines:ssh` | Command records across sessions, newest first: time, who, machine, account, command, exit status, and on records from before command rules were removed their `risk` (`high`, `blocked`) and `rule`. SQL statements sent through a forward are records of `kind` `sql`, with `database`, `database_user` and `prepared` ([Reach a database](../guide/machines.md#databases)). Filters `person` (with their agents), `actor`, `machine`, `kind`, `risk`, `q`, `from`, `to`; `limit` and `offset`, with `total`. With `format=csv`, a CSV file ([exports](#csv-exports)) |
| `GET /api/v1/file-transfers` | `sessions:read` or `machines:ssh` | Files moved to and from machines: SFTP operation by operation, scp and rsync copies and the file tools, with direction, path, size and result (`ok`, `failed`, `denied`). A file written keeps `sha256_before` and `sha256_after` when Beacon can know them, `new_file`, and `diff` when a diff is kept (`diff_omitted` says why not: `secret`, `binary`, `too_large`, `unknown`). Filters as for commands, with `operation` and `result`. With `format=csv`, a CSV file ([exports](#csv-exports)) |
| `GET /api/v1/jobs` | `sessions:read` or `machines:ssh` | Jobs, newest first: the caller's own and those whose machines' sessions it may see |
| `POST /api/v1/jobs` | `machines:ssh` | Run a `command` on several `machines` and the machines in `groups` (at most 100), ten at a time, each a recorded session checked as `run` is. Answers `202` at once |
| `GET /api/v1/jobs/{id}` | `sessions:read` or `machines:ssh` | A job with each machine's state, exit code and output so far (the latest 64 KiB) |
| `POST /api/v1/jobs/{id}/stop` | `machines:ssh` or `machines:write` | Stop a job: whoever started it, or a person with `machines:write` |
| `POST /api/v1/jobs/files` | `machines:ssh` | Send the body, a file of at most 64 MiB, to `path` on several `machines` and the machines in `groups` (comma-separated), ten at a time, each over SFTP where the access rules give it and each a recorded session with its file transfer ([Send a file to many machines](../guide/machines.md#send-a-file)). Answers `202` with the job |
| `GET /api/v1/job-schedules`, `GET /api/v1/job-schedules/{id}` | `sessions:read` or `machines:ssh` | Scheduled jobs with their latest runs: the caller's own, or every one for a person with `machines:write`. `GET /api/v1/jobs?schedule=ID` lists a schedule's jobs |
| `POST /api/v1/job-schedules` | `machines:ssh`, and a person | Schedule a `command` on `machines` and `groups`: `cron` (five fields in `time_zone`) or `every` (minutes). It runs as its maker, checked again at each run ([Scheduled jobs](../guide/machines.md#scheduled-jobs)) |
| `PATCH /api/v1/job-schedules/{id}`, `DELETE /api/v1/job-schedules/{id}` | `machines:ssh` or `machines:write` | Change or remove a schedule: what it runs only its maker; a person with `machines:write` switches anyone's off or on, or removes it |
| `POST /api/v1/job-schedules/{id}/run` | `machines:ssh` | Run a schedule now, outside its times: its maker only. Answers `202` with the job |

Machine-restricted credentials see sessions from the current enrolments they are allowed to access. Beacon applies those restrictions before `limit`. A transcript or recording outside the caller's access returns the same `404 session.not_found` as an unknown session. The `page` field sends people to sign in to the console.

The SSH check returns `200` with `check_id`, `machine`, `route` (`direct` or `connector`), `status` and `checked_at`. Only `ready` confirms both a host key match and acceptance of Beacon's certificate. A timed-out check or a failed handshake is an observation in `status`. Authorisation, pause, standby, a changed machine or an unavailable audit produce HTTP errors. The result describes Beacon's connection to the machine. A workstation's key or network requires its own test. Search the audit log for `machine_ssh_check` and the returned ID.

Each session reports `recording_state` and `transcript_state` independently. `complete` means the evidence was kept, `truncated` means it reached its own size limit, and `unavailable` means it could not be kept or read. `capturing` means Beacon has yet to record the end of capture. `metadata_only` describes activity with no replay or structured transcript for that artifact. Older records may omit the states. Forwarded ports and SFTP record session metadata. Interactive command indexing needs a supported Bash shell with terminal integration.

On detail reads, `recording_available` says whether this instance could open the recording. It can be false even when capture finished successfully. The optional `recording_publication` and `transcript_publication` separately report known shared-storage publication, such as `pending` while a sealed artifact is still on its original centre. An omitted publication state means the response has no local publication evidence. The replay endpoint returns `404 session.recording_unavailable` for an authorised session whose recording cannot be opened.

For file search, send `{"directory":"/srv/example","query":"upstream refused","limit":20}`. The directory must be absolute, physical and below the filesystem root. Search uses the enrolled machine's usual OS user. It skips hidden entries, symbolic links, non-regular files and files with binary NUL bytes in the examined prefix. It checks up to 256 entries, four levels and the first 64 KiB of each file. Limit defaults to 25 and accepts up to 50. A search has a ten-second deadline. `limited` signals an incomplete search, including a timeout, byte cap or an unreadable location. Paths and excerpts are untrusted machine data. Use `read_file` or the file API to read the original lines, and the returned session ID to open retained evidence.

Beacon refuses a new machine action with `ssh.evidence_unavailable` when it cannot start the required record. A recording that cannot be written while the action runs stops it with the same code, naming the session, whose `stopped` is `recording_failed`. If storage fails only as the evidence is sealed, after the action ended, its actual result and the evidence states are returned separately. The tool response's `truncated` concerns its output. Check the session for what was retained.

Nothing passes a session unrecorded. A machine action whose recording reaches its 16 MiB limit, counted as the bytes that passed, is stopped and returns `ssh.recording_limit`, naming the session; the session's `stopped` is `recording_limit`. A command's transcript keeps its `stdin` as well as its output. A shell's `commands` are split by shell-integration marks in its output, which programs in the session can also print, so `commands_advisory` marks them as a guide: the recording keeps what was typed and printed.

Alert evidence and timeline include command text and links to the signed-in session page only for callers with `sessions:read` or `machines:ssh`. Other callers with `status:read` can still read the permitted session metadata there.

## What happened {#what-happened}

The record of any window, in time order, and what lies behind each event ([Reconstruct what happened](../guide/reconstruct.md)). Each reader sees what the records' own routes show them: alerts, changes, monitors and the audit log with `status:read` (the audit log as `GET /api/v1/audit` shows it); sessions by their machine access, with their commands and replays only with `sessions:read` or `machines:ssh`; command records and file transfers on the machines the reader covers; sign-ins every one for an administrator, a person's own for a person, none for an agent or a token. An agent sees what its owner may see, capped by its own access.

| Route | Scope | What it does |
| --- | --- | --- |
| `GET /api/v1/timeline` | `status:read`, `sessions:read`, `machines:ssh` or `kubernetes:access` | Events in time order: the alert groups and what was done about them (acknowledgements, notes, silences, agents woken, their runs), changes, monitors' changes of state, sessions, each command and SQL statement, each file moved, each request to a Kubernetes cluster, uses of the vault, sign-ins and every other change on the audit log. Each event has `kind`, `at`, `by`, `via`, `run`, `reason`, `machine` or `target`, a one-line `summary` (a `monitor` event, a monitor's change of state, has the state it took in `result` and the one it left in `type`, the monitor's name in `target_name`, and why and where in parts: `failure_reason`, and `locations` and `location_names`, the locations failing by id and by public name, or a group's monitors failing; in a group monitor's alert, a member's change says the group it is in as `member_of`; a `screenshot` event, of kind `monitor`, has the `url` of what a browser saw, and its check in parts: `location`, `location_name`, `failure_reason` and `http_status`), and the ids to read more: `session` (with `replay`), `command`, `transfer` (with `diff`) and `audit`; on a cluster, `cluster` and `page`, the console's page of what it touched (the object, a pod's logs, the kind listed, a session's pod, or the cluster). Filters: `from` and `to` (RFC 3339; the last hour by default, at most 7 days), `machine` (several, or comma-separated), `cluster`, `database` (a database Beacon keeps the login of; not with `cluster`), `actor` (a person with their agents, `person / agent`, an agent or a token), `run` (over its alert's window when `from` and `to` are left out), `alert` (its window, opening `before` its start, and its machines and services) and `kinds` (`alert`, `monitor`, `change`, `session`, `command`, `file`, `sql`, `kube`, `secret`, `sign_in`, `config`, `note`). Pages of `limit` events (100 by default, at most 1000): `next` is the `cursor` of the next |
| `GET /api/v1/commands/{seq}/output` | `sessions:read`, `machines:ssh` or `kubernetes:access` | One command record's output, cleaned of terminal codes: from its session's sealed transcript (a command, a job's, a line at a Telnet device, a shell command the shell integration delimited), or from the recording between this command and the session's next. `stream` is `stdout` (the default) or `stderr` for a command; `offset` and `limit` (30,000 characters by default, at most 200,000) page it, and `next_offset` continues it. A SQL statement on a database Beacon keeps the login of has as its output the result Beacon showed (a statement it ran), or a line with its rows or its error and its time (one a client sent through the SSH channel); one sent through a forward to a machine's port has none on record, and `note` says so. `command.not_found` for a command whose session the caller may not see in detail |
| `GET /api/v1/file-transfers/{id}/diff` | `sessions:read` or `machines:ssh` | What a file transfer kept of the file it wrote: `sha256_before`, `sha256_after`, `new_file` and the unified `diff`, kept for a text file of at most 256 KiB written through the tools, the console's file manager or an SFTP or scp upload. A file whose name says it holds secrets keeps its hashes only (`diff_omitted: secret`). `transfer.not_found` for one whose session the caller may not see in detail |
| `POST /api/v1/timeline/export` | as `GET /api/v1/timeline` | The incident bundle of the timeline the JSON body chooses (the same filters: `from`, `to`, `machines`, `cluster`, `database`, `actor`, `run`, `alert`, `before`, `kinds`; an empty body is the last hour): a zip with `timeline.json`; for each session in it `sessions/ID/recording.cast`, `transcript.json` and `commands/SEQ.txt` (and `SEQ.stderr.txt`); `diffs/SEQ.diff`; `audit/entries.json`, `audit/chain.json` and `audit/checkpoint.json`; and `MANIFEST.json` with the SHA-256 of every file and how to check them. At most 20,000 events and 256 MiB: what was cut is named in the manifest. The export is on the audit log (`timeline_export`) before the zip is sent; `audit.not_recorded` when it cannot be |

The audit entries in a bundle are as the hash chain keeps them, with `seq`, `prev_hash` and `hash`. An entry's hash is the SHA-256 of a version mark, its sequence and time, and each field with its length; `audit/chain.json` lists every record from the first entry to the nearest signed checkpoint (or from the checkpoint to the last entry) by its hashes, so the entries can be followed to the checkpoint's `head`. An entry with fields the reader may not see is marked `redacted`: its hash can be followed, not computed. A checkpoint's signature is an HMAC only Beacon can check, with `beacon audit verify` on the host.

## Kubernetes clusters {#kubernetes-clusters}

The clusters whose credentials Beacon keeps, which people and agents use with `kubectl` through the proxy ([Kubernetes clusters](../guide/kubernetes.md)). The credential is written and never answered: a cluster says only its `credential` `kind` (`token`, `client_certificate`) and that it is `set`.

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/kubernetes/clusters` | `status:read`, `kubernetes:access` or `machines:write` | The clusters: every one for whoever may change them and for owners, else those an access rule gives the caller. Each has its `server`, `ca`, `labels`, `groups`, `critical`, `impersonate`, its `url` through Beacon, and `use`, whether the caller may use it now |
| `POST /api/v1/kubernetes/clusters` | `machines:write`, with access to all machines | Add a cluster: `name`, `server` (https), `ca` (PEM) or `insecure_skip_tls_verify`, and a `token` or a `client_certificate` and `client_key`; or a `kubeconfig` alone, with its `context` (a user that runs a plugin gets `kube.plugin`). `impersonate`, `labels`, `groups`, `critical` (an owner), `note`, `replace`. Audited (`cluster_add`) and echoed to the chat |
| `GET /api/v1/kubernetes/clusters/{name}` | `status:read`, `kubernetes:access` or `machines:write` | One cluster; `kube.no_cluster` for one the caller may not see |
| `PATCH /api/v1/kubernetes/clusters/{name}` | `machines:write`, with access to all machines | Change what is given; a `token`, or a `client_certificate` and `client_key`, replaces the credential. `if_version` refuses a stale change (`kube.changed`). A critical cluster, or the mark, takes an owner. Audited (`cluster_update`) |
| `DELETE /api/v1/kubernetes/clusters/{name}` | `machines:write`, with access to all machines | Remove a cluster and its credential: what is open on it closes. Audited (`cluster_remove`) |
| `POST /api/v1/kubernetes/clusters/{name}/check` | `kubernetes:access` or `machines:write` | Ask the cluster for `/version`, `/api` and a SelfSubjectReview with the credential Beacon keeps: `reachable`, `authenticated`, `version`, `user`, `problem`. Audited (`cluster_check`) |
| `GET /api/v1/kubernetes/clusters/{name}/kubeconfig` | `kubernetes:access` or `machines:write` | A kubeconfig (YAML) whose server is `https://BEACON/k8s/NAME`: `namespace`, `token_file` (kubectl reads the token from it), `run` (`ALERT/DELIVERY`, in the server's path). A person in the console gets a credential of their own for kubectl in it (`lbk_…`, that cluster only, 12 hours), which takes a recent sign-in (`auth.recent_sign_in`) and is audited (`kube_credential_issue`); anyone else a placeholder for the Beacon token they have |
| `GET /api/v1/kubernetes/clusters/{name}/proxy/{path}`, `POST /api/v1/kubernetes/clusters/{name}/proxy/{path}`, `PUT /api/v1/kubernetes/clusters/{name}/proxy/{path}`, `PATCH /api/v1/kubernetes/clusters/{name}/proxy/{path}`, `DELETE /api/v1/kubernetes/clusters/{name}/proxy/{path}` | the console's session, a person | The console's way to the proxy: `path` is the Kubernetes API's own path, as `kubectl` sends it to `/k8s/NAME/…`, served by the proxy the same way for the person signed in (`kubernetes:access`, a rule that selects the cluster, the pause switch, an audit entry via `console`, an exec recorded as a session). A request with a bearer credential gets `auth.required`. Every request, reads included, comes from Beacon's own pages (`auth.cross_origin`) with the session's CSRF secret in `X-CSRF-Token` (`auth.csrf`); an exec's WebSocket gives it in `csrf`, which neither the cluster nor the record sees. Beacon's refusals are errors as everywhere here; the cluster's answers pass with only the headers that describe the body, under a policy that runs nothing |
| `GET /api/v1/kubernetes/clusters/{name}/pods/{namespace}/{pod}/files` | `kubernetes:access` | A pod's file manager: a directory of the container (`container`; `path`, absolute, none for its working directory), directories first, each entry with its `name`, `type`, `size`, `mode` and `modified`, and the `session` that read it. Beacon runs `sh` with `stat` (or `ls`) in the container, an exec through the proxy checked and recorded as `kubectl`'s (a rule that selects the cluster, the pause switch, an audit entry with the user agent `beacon-file-manager`, a session of kind `kube_exec`, a command record). The cluster's refusal is `kube.exec_refused` with its message; a container without a shell `kube.no_shell` (422); what else the container says `kube.file_failed`; a command Beacon closed as it ran (access ended, the pause switch, the session ended) `kube.closed` |
| `GET /api/v1/kubernetes/clusters/{name}/pods/{namespace}/{pod}/files/content`, `PUT /api/v1/kubernetes/clusters/{name}/pods/{namespace}/{pod}/files/content` | `kubernetes:access` | Download a file of the container (`cat`; `file.not_found`, `file.not_regular`), or upload one, replacing it (the body with its `Content-Length`, at most 1 GiB, written with `head -c`, so a cluster that speaks only `v4.channel.k8s.io` takes it); each also a file transfer, an upload's with the SHA-256 of what was written. The recording keeps a marker of the bytes that passed, not the file |

The proxy itself is `https://BEACON/k8s/CLUSTER/…`, on port 17001, outside `/api/v1`: the Kubernetes API's own paths and methods, with a Beacon token in `Authorization: Bearer` (an agent's or a token's `lbt_…`, or a person's `lbk_…`; never an OAuth access token), `kubernetes:access` and an access rule that selects the cluster. `/k8s/CLUSTER/run/ALERT/DELIVERY/…`, or the `X-Beacon-Run` header, names the agent run. It answers as the Kubernetes API does: a refusal is a `Status` (`reason` `Forbidden`, `Unauthorized`, `NotFound`…) with Beacon's code among its `details.causes` and in the `X-Beacon-Code` header. exec and attach upgrade to WebSocket only (`kube.spdy` for SPDY); port-forward to WebSocket or SPDY.

What was done is read with the record's routes: each request is an audit entry of action `kube_request` (a watch or logs followed also `kube_stream` as it starts), target `cluster:NAME`, via `kube` (`console` for the console's), whose `kube` field has `verb`, `api_group`, `api_version`, `resource`, `subresource`, `namespace`, `name`, `path`, `status`, `duration_ms`, `bytes_in`, `bytes_out`, `run`, `session`, `impersonated`, `user_agent`, `refused`, `error`, and for a write its `body` with Secrets' values `(redacted)` (`body_omitted`: `too_large`, `not_json`). Sessions of kind `kube_exec`, `kube_attach` and `kube_port_forward` have machine `cluster:NAME` with `cluster`, `namespace`, `pod` and `container`; an exec's command is a command record of kind `kube_exec`. `kubernetes:access` reads these sessions and command records, as `sessions:read` and `machines:ssh` do.

## Databases {#databases}

The PostgreSQL, MySQL, SQL Server, MongoDB and Redis databases whose logins Beacon keeps, which people and agents use through Beacon without holding the password ([Databases](../guide/databases.md)). A login is written and never answered: each account says only `login_set`, `login_set_at` and `login_set_by`.

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/databases` | `status:read` or `machines:ssh` | The databases: every one for whoever may change them and for owners, else those an access rule gives the caller. Each has its `engine`, `address`, `via`, `tls`, `default_database`, `auth_source` (MongoDB's), `accounts` (each with `use`, whether the caller may use it as it), `labels`, `groups`, `critical`, `use`, and `forward`, the `ssh` command that forwards a local port to it for the caller's own client |
| `POST /api/v1/databases` | `machines:write`, with access to all machines | Add a database: `name`, `engine` (`postgres`, `mysql`, `sqlserver`, `mongodb`, `redis`), `address` (`host` or `host:port`, the engine's port by default), `via` (a machine it is reached through), `tls` (`off`, `require`, `verify`), `ca` (PEM, for `verify`), `tls_server_name`, `default_database` (for Redis, a number), `auth_source` (MongoDB's: the database its users are defined in; none: `admin`), `accounts` (names and notes), `labels`, `groups`, `critical` (an owner), `note`, `replace`. A database at this host's own address, reached from Beacon's host, is refused (`machine.forbidden`). Audited (`database_add`) and echoed to the chat |
| `GET /api/v1/databases/{name}` | `status:read` or `machines:ssh` | One database; `database.not_found` for one the caller may not see |
| `PATCH /api/v1/databases/{name}` | `machines:write`, with access to all machines | Change what is given. A change of `address`, `via` or TLS forgets every login it keeps (a change of `auth_source` does not: it is the same server); an account kept by name keeps its login. `if_version` refuses a stale change (`database.changed`). Audited (`database_update`) |
| `DELETE /api/v1/databases/{name}` | `machines:write`, with access to all machines | Remove a database and its logins: what is open on it closes. Audited (`database_remove`) |
| `PUT /api/v1/databases/{name}/accounts/{account}/login` | `machines:write`, a person | Keep the login Beacon signs in to the account with: `user` and `password` (either left out keeps the one kept). Sealed, never answered. Audited (`database_login_set`) and echoed to the chat |
| `DELETE /api/v1/databases/{name}/accounts/{account}/login` | `machines:write`, a person | Forget the account's login. Audited (`database_login_clear`) |
| `POST /api/v1/databases/{name}/accounts/{account}/check` | `machines:ssh` and a rule that gives the database as the account, or `machines:write` with access to all machines | Sign in as the account with the login Beacon keeps, the way a statement goes (from Beacon's host or through the machine it goes through, with its TLS settings), and sign out at once: nothing runs and no session opens. `status` is `ready`, `no_login`, `unreachable`, `tls_failed`, `login_refused` or `protocol_error`, with `server_version` once signed in and `problem` otherwise; never the login. Audited (`database_check`) before and after; `database.check_unavailable` when it cannot be |
| `POST /api/v1/databases/{name}/run` | `machines:ssh`, and a rule that gives the database as the account | Run one statement: `statement` (for MongoDB a command document as JSON, for Redis a command line), `account` (none: the one the caller may use), `database` (on the server; MongoDB's none: the default, else `admin`), `timeout` (60 seconds by default, at most 600), `rows` (in the answer: 100 by default, at most 1000; MongoDB's documents, Redis's elements). The answer has `columns`, `rows` (text; null for NULL) or, for MongoDB and Redis, `reply` (JSON: MongoDB's relaxed Extended JSON) and `reply_type` (Redis's), `row_count`, `tag`, the server's `error`, `timed_out`, `duration_ms`, `session`, `command` (its record, whose output is the whole result as text) and `next` when the answer holds fewer rows than the statement returned. `database.no_login`, `database.sign_in`, `database.unreachable`, `access.denied`. The REST twin of MCP's `run_command` with `database` |

Each connection is a session of kind `database`, machine `database:NAME`, account the database's account, its audit entry `database_session`; each statement or command a command record of kind `sql` with `rows` (MongoDB's documents), `reply` (a Redis reply's type and size) or `error` and `duration_ms` (0 for under a millisecond), read with `GET /api/v1/commands?machine=database:NAME&kind=sql` and on the timeline with `database=NAME`.

## Manage share links

Both routes require a standalone credential with `accounts:write`. Use `alert` or `session` for `kind`, and supply the alert group ID or SSH session ID. Creating a session share also requires `sessions:read` or `machines:ssh` and access to that enrolment. Treat the returned URL as a credential. The audit log and alert chat record the action and its target.

| Route | What |
| --- | --- |
| `POST /api/v1/share-links/{kind}/{id}` | Create a read-only URL and return `url` and `expires_at`. An alert link opens the current incident. A session link opens the session and its recording. |
| `POST /api/v1/share-links/{kind}/{id}/revoke` | Revoke outstanding links for that alert group, including all its incidents, or that SSH session and its recording. Returns `{"ok":true}`. |

## Configuration

The probe locations, expiring resources and status pages, each item in the shape of its file, and the history of every change, monitors included ([Monitor a service](../guide/monitoring.md)). Reads take `status:read` or `config:write`, and changes take `config:write`.

`PUT` and `DELETE` take `?note=`, which is kept with the change and shown in the chat. They also take `?if_version=`: the change is refused with `config.conflict` when a later version is in force. A change that would not pass the checks is refused with `config.invalid`, and nothing changes.

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/config` | `status:read` or `config:write` | Everything, with the version in force: locations, monitors, tags, resources and status pages |
| `GET /api/v1/config/locations` | `status:read` or `config:write` | Probe locations, by id |
| `GET /api/v1/config/locations/{id}` | `status:read` or `config:write` | One location |
| `PUT /api/v1/config/locations/{id}` | `config:write` | Add or replace a location |
| `DELETE /api/v1/config/locations/{id}` | `config:write` | Remove a location |
| `GET /api/v1/config/resources` | `status:read` or `config:write` | Expiring resources, by name |
| `GET /api/v1/config/resources/{name}` | `status:read` or `config:write` | One resource |
| `PUT /api/v1/config/resources/{name}` | `config:write` | Add or replace a resource |
| `DELETE /api/v1/config/resources/{name}` | `config:write` | Remove a resource |
| `GET /api/v1/config/status_pages` | `status:read` or `config:write` | The public status pages, by name ([Status pages](../guide/status-pages.md)) |
| `GET /api/v1/config/status_pages/{name}` | `status:read` or `config:write` | One status page's definition |
| `PUT /api/v1/config/status_pages/{name}` | `config:write` | Add or replace a status page; components whose monitors do not exist are taken, with a warning |
| `DELETE /api/v1/config/status_pages/{name}` | `config:write` | Remove a status page |
| `GET /api/v1/config/docker_hosts` | `status:read` or `config:write` | The Docker hosts `docker` monitors may name, by name ([On a Docker host](../guide/monitoring.md#docker-hosts)) |
| `GET /api/v1/config/docker_hosts/{name}` | `status:read` or `config:write` | One Docker host |
| `PUT /api/v1/config/docker_hosts/{name}` | `config:write` | Add or replace a Docker host; its TLS files are file names in the probes' secrets directory |
| `DELETE /api/v1/config/docker_hosts/{name}` | `config:write` | Remove a Docker host; refused while a monitor names it |
| `GET /api/v1/config/history` | `status:read` or `config:write` | Changes, newest first, without their values (`kind`, `key`, `before` a version, `limit` at most 1000); the latest 10,000 are kept |
| `GET /api/v1/config/history/{version}` | `status:read` or `config:write` | One change, with every item's value before and after |
| `POST /api/v1/config/history/{version}/revert` | `config:write` | Undo one change as a new change; `config.conflict` when a later change touched one of its items |

## System settings {#system-settings}

Runtime operational settings, escalation policies, Agent wake hooks and encrypted secrets stored in Beacon's database ([System settings](config.md)). Notification channels have routes of their own ([Monitors](#monitors)). Delegated agent credentials cannot read or modify system settings; only human accounts or standalone administration tokens may call these routes.

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/settings` | `config:write` or `accounts:write` | Current settings `version`, `settings` object, boolean `configured_secrets` summary and `ssh_identity` public keys (never secret values) |
| `PUT /api/v1/settings` | `accounts:write` and `config:write` | Atomically validate, encrypt, store and hot-reload `settings` and/or `secrets` against `if_version` (`settings.conflict` on version mismatch, `settings.invalid` on validation error). `settings` replaces all the settings in force, so send back the whole object `GET` returned; leave it out to change only secrets. The hooks' `agent_secrets` are merged hook by hook, here and in the `alerting` section's `PATCH` ([Agent hooks](config.md#agent-hooks)) |
| `POST /api/v1/settings/rules-token` | `accounts:write` | Generate, store and hot-reload a new bearer token for the rule engine, returning `{"rules_token": "…"}` once |
| `GET /api/v1/settings/{section}` | `config:write` or `accounts:write` | One section as the console's Settings page shows it: `general` (public URL, proxies, language, time zone, branding, links, share-link lifetime, OAuth), `security` (two-factor sign-in required, session lifetime, recent sign-in), `alerting` (routing, escalation, acknowledgement, the Feishu app, Pushover, Bark, healthchecks.io, agents' hooks, change events, and the older notification webhook and Slack settings), `ssh`, `storage`, `vault` (the hosts API credentials may be sent to, the exposed-password check) or `email` (the system mailer, with `mail`: how many messages wait, when one last went, the last failure); its secrets only as set or not (`settings.no_section` for another name) |
| `PATCH /api/v1/settings/{section}` | `accounts:write` and `config:write` | Change one section: `settings` is a JSON merge patch of the section's keys, `secrets` sets its secrets, `if_version` guards against a change made meanwhile (`settings.not_in_section` for a key of another section). In `alerting`, `secrets.agent_secrets` sets hooks' secrets, merged hook by hook, for hooks the changed `agents` lists; the section answers which hooks have one in `configured_agent_secrets` |
| `POST /api/v1/settings/email/test` | `config:write`, a person | Send a test email at once to the caller's own address with the saved **Settings › Email**: `{ok, to}`, or `mail.failed` naming the step that failed (`mail.off`, `mail.no_address`); audited |
| `POST /api/v1/agent-hooks/{name}/test` | `accounts:write` and `config:write` | Try a saved hook: one signed call whose `event` is `test`, about no alert, or for a GitHub hook a read of its workflow. Answers `ok`, the receiver's `status` and `error`; audited, not retried ([Try a hook](config.md#try-a-hook)) |

## Status pages and maintenance

The public pages themselves need no token ([below](#other-routes-on-port-17001)). These routes give agents the same, and let them plan work ([Status pages](../guide/status-pages.md)).

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/status/{name}` | `status:read` | A status page as its public JSON has it: each component's state now and over 90 days, the incidents and their public updates, the maintenance windows; `?lang=` |
| `GET /api/v1/maintenance` | `status:read` | Maintenance, the latest to start first, with whether it is `active` now and its `next_start` and `next_end`; ended maintenance is kept for 91 days |
| `POST /api/v1/maintenance` | `maintenance:write` | Plan maintenance on some monitors: `services` (their ids), `title`, `description`, `starts_at` (now when left out), `ends_at`, and an optional `schedule`. Without one it is a single window of at most 7 days; `schedule.strategy` is `manual` (until ended), `interval` (every `interval_days` days, 1 to 365, counted from the day it starts), `weekly` (`weekdays`, 0 for Sunday), `monthly` (`days_of_month`, -1 for the last) or `cron` (five fields), each occurrence lasting `minutes` from `start_time` in `timezone`. The pages announce it, and a person's maintenance keeps its monitors quiet |
| `DELETE /api/v1/maintenance/{id}` | `maintenance:write` | End maintenance now, or call it off before it begins |

## Signing in {#signing-in}

People sign in with their account. The console does it through these routes, and so can a person's own script; agents use their own credentials instead. Signing in sets the console's session cookie (`__Host-beacon-console`, HttpOnly, Secure, SameSite=Strict) for the session lifetime in the security settings, 12 hours by default. Every change made with the session sends its CSRF secret in `X-CSRF-Token`; a browser that says the request came from another site is refused (`auth.csrf`).

With a second factor on the account, the first step answers `{"status": "two_factor", "challenge": …, "methods": […]}`, and the second takes the code from the authenticator app or one of the ten recovery codes (`totp`), a passkey's or security key's answer (`security_key`), or a code sent by email (`email`, [Email codes](../guide/people.md#email-codes)). Email codes are offered only while a mail server is set and the address is confirmed; when they are the account's only second factor and none can be sent, the first step is refused with `two_factor.email_unavailable` until an owner resets the person's two-factor sign-in. A browser remembered for the account (the `__Host-beacon-remember` cookie) skips the second step. When the owner requires two-factor sign-in (`security.require_two_factor`) and the person has none yet, the first step answers `two_factor_setup` with the new authenticator's `secret` and `otpauth_uri` (show it as a QR code), and the second step takes its first code and answers the recovery codes, shown once. Wrong passwords, codes and keys count per address and per username, as for tokens. Every attempt goes to the sign-in log.

Passkeys and security keys are WebAuthn credentials bound to the host of `public_url` ([Passkeys and security keys](../guide/people.md#passkeys)). An options route answers `{"publicKey": …}`, the options for `navigator.credentials.create()` or `get()` in WebAuthn's JSON form, binary fields in base64url; send the browser's answer back as `credential`, in the same form (`PublicKeyCredential.toJSON()`). Each challenge works once, for five minutes. These routes are a person's own: no token, agent or MCP client reaches them.

| Route | Who | What |
| --- | --- | --- |
| `GET /api/v1/sign-in` | anyone | What the sign-in page needs first: `setup_required`, true while Beacon has no account. The first, an owner, is made with the link `beacon setup` prints on the centre, not by signing in |
| `POST /api/v1/sign-in` | anyone | The first step: `username`, `password`, and `next` (a path on this site; `/oauth/authorize…` marks a sign-in for an MCP client's consent). Answers the finished sign-in (`status: signed_in`, the `user`, `csrf`, `expires`, the `session`) or the second step (`auth.bad_credentials`, `auth.disabled`, `auth.too_many_failures`) |
| `POST /api/v1/sign-in/two-factor` | anyone | The second step: `challenge` and `code`, or `challenge` and a key's `credential`; with `method` `email`, the code sent by email (an account without an authenticator app takes it without `method`); with `remember`, this browser skips the second step for 30 days. A code works once; a wrong one is `auth.bad_code`, an email code that expired or was never sent `auth.code_expired`, a key not accepted `auth.bad_key`, and after five, or five minutes, the challenge ends (`auth.challenge_expired`). A key's challenge used or expired is `webauthn.challenge_expired` |
| `POST /api/v1/sign-in/two-factor/email` | anyone | Send a code by email for the second step: the `challenge` from the first step. Six digits to the confirmed address, valid for ten minutes, the latest only, kept as SHA-256 bound to this sign-in; the challenge stays open while it works. Answers where it went, masked (`email`), `expires`, `next_at` and how many are `left`. At most five for a sign-in, 30 seconds apart, ten to an account in ten minutes (`two_factor.email_limit`, `two_factor.email_too_soon`); `two_factor.email_off`, `two_factor.email_unavailable` |
| `POST /api/v1/sign-in/two-factor/options` | anyone | The options for the second step with a key: the `challenge` from the first step; the account's keys as `allowCredentials`, user verification preferred (`webauthn.not_found` without keys) |
| `POST /api/v1/sign-in/passkey/options` | anyone | The options to sign in with a passkey: no `allowCredentials`, user verification required. At most 60 from an address in ten minutes (`webauthn.busy`); `webauthn.unavailable` when `public_url` names no host for passkeys |
| `POST /api/v1/sign-in/passkey` | anyone | Sign in with a passkey alone: its `credential` and `next`. It counts as both factors, and answers as the first step does when it signs in (`auth.bad_key`, `webauthn.challenge_expired`, `auth.disabled`) |
| `POST /api/v1/sign-out` | the session | End this session |
| `GET /api/v1/links/{code}` | anyone | What a one-time link is for, without its code: a setup link (`beacon setup`), an invitation (its `role`, `note`, `invited_by`, and the `email` it was sent to), a password reset (the `user`, and the `tokens` of their agents a new password leaves working) or the link that confirms an address (`verify`: the `user` and the `email`). One that does not work is `link.not_found` (and counts as a failed attempt), `link.expired`, `link.withdrawn` or, once Beacon has an account, `setup.done` |
| `POST /api/v1/links/{code}` | anyone | Use it: `username`, `display_name` and `password` to set up or join, `password` and `revoke_tokens` to reset. Answers the finished sign-in, or `status: sign_in` when the account has two-factor sign-in or the owner requires it (`user.bad_username`, `user.reserved`, `user.exists`, `password.weak`). Joining with an invitation sent by email gives the account that address, confirmed. A `verify` link takes `{}`, confirms the address and answers `status: confirmed`, signing nobody in |
| `POST /api/v1/sign-in/confirm` | the session | Enter the `password` again, with a `code` under two-factor sign-in (the authenticator's, a recovery code, or the email code sent for this session): sensitive actions then work in this session for the recent sign-in window (`security.recent_sign_in`, 10 minutes by default). Before it they answer `auth.recent_sign_in`. With email codes alone and no code sent, `auth.code_expired` |
| `POST /api/v1/sign-in/confirm/email` | the session | Send a code by email for entering the password again in this session, there and wherever the password and a code are asked (unlocking the vault, two-factor changes). Answers `email`, `expires`, `next_at`, `left`. At most five in ten minutes, 30 seconds apart (`two_factor.email_off`, `two_factor.email_unavailable`, `two_factor.email_limit`, `two_factor.email_too_soon`) |
| `PATCH /api/v1/me` | the session | Change your `display_name`, or your `email` (`""` removes it) with a recent sign-in: a new address is unconfirmed until you open the link sent there, and the confirmed address it replaces is told. While email codes are on, the address can change but not go (`two_factor.email_on`) |
| `POST /api/v1/me/email/verify` | your own credential | Send the link that confirms your address again: `{email, expires}` (`mail.off`, `email.nothing_to_confirm`, `mail.too_soon`) |
| `PUT /api/v1/me/password` | the session | Change your password (`current_password`, `new_password`); your other sessions end, and your agents' OAuth sign-ins (`auth.bad_password`, `password.weak`) |
| `GET /api/v1/me/two-factor` | the session | Whether two-factor sign-in is on, since when, how many recovery codes are left, how many keys you have, whether email codes are on (`email_codes`, since `email_codes_since`) and can be sent now (`email_codes_available`: a mail server and a confirmed address), and whether the owner requires it |
| `POST /api/v1/me/two-factor` | the session | Set up an authenticator, with the `password` (and a `code` from the current one, to replace it): answers its `secret` and `otpauth_uri`. Nothing changes until it is confirmed, within 30 minutes |
| `POST /api/v1/me/two-factor/confirm` | the session | The new authenticator's first `code`: two-factor sign-in is on, and the answer holds ten recovery codes, shown once |
| `POST /api/v1/me/two-factor/recovery-codes` | the session | New recovery codes, with the `password` and a `code`; the old ones stop working |
| `DELETE /api/v1/me/two-factor` | the session | Turn it off, with the `password` and a `code`; not while the owner requires it and you have no key or email codes (`two_factor.required`). Your remembered devices are forgotten |
| `POST /api/v1/me/two-factor/email` | the session, with a recent sign-in | Begin turning email codes on: a code goes to your confirmed address (`mail.off`, `mail.no_address`, `two_factor.email_on`, and the limits of `POST /api/v1/sign-in/confirm/email`). Nothing changes until it is confirmed |
| `POST /api/v1/me/two-factor/email/confirm` | the session, with a recent sign-in | The `code` sent: email codes are on. A wrong one is `auth.bad_code` and counts like a failed sign-in; one expired or used `auth.code_expired`. Audited (`two_factor_email_enable`), echoed, and told to your address |
| `DELETE /api/v1/me/two-factor/email` | the session, with a recent sign-in | Turn email codes off; not your last second factor while the owner requires two-factor sign-in (`two_factor.required`). Your remembered devices are forgotten. Audited (`two_factor_email_disable`), echoed, and told to your address |
| `GET /api/v1/me/passkeys` | the session | Your passkeys and security keys: `id`, `name`, `discoverable`, `transports`, `aaguid`, `created`, `last_used`; and whether `public_url` lets them be used (`available`) |
| `POST /api/v1/me/passkeys/options` | the session, with a recent sign-in | The options to add one: `kind` `passkey` (discoverable, verifying you) or `security_key`. The challenge belongs to this session (`auth.recent_sign_in`, `webauthn.unavailable`, `webauthn.too_many`) |
| `POST /api/v1/me/passkeys` | the session, with a recent sign-in | Add it: the browser's `credential` and a `name`. An answer that does not hold is `webauthn.invalid`; one registered already `webauthn.exists`. At most 20 |
| `DELETE /api/v1/me/passkeys/{id}` | the session, with a recent sign-in | Remove one (`webauthn.not_found`); not your last second factor while the owner requires two-factor sign-in (`two_factor.required`) |
| `GET /api/v1/me/remembered-devices` | the session | The browsers that skip your second step: `id`, `current`, `address`, `user_agent`, `created`, `last_used`, `expires` |
| `DELETE /api/v1/me/remembered-devices/{id}` | the session | Forget one (`remembered.not_found`) |
| `DELETE /api/v1/me/remembered-devices` | the session | Forget them all; answers how many were `forgotten` |
| `GET /api/v1/me/sessions` | the session | Your sessions: device (`user_agent`), `address`, how it signed in, when, when last used, and which is this one; `kind` `extension` for a browser extension, with its `name`; `kind` `connection_token` for a connection token, with the `machine` and `account` it signs in to, the sign-ins it allows (`uses`) and has made (`used`), and `first_use` |
| `DELETE /api/v1/me/sessions/{id}` | the session | End one of your sessions |
| `DELETE /api/v1/me/sessions` | the session | Sign out everywhere else |
| `GET /api/v1/sign-ins` | an owner, `accounts:write`, or a person for their own | The sign-in log, newest first: `username`, `kind` (`console`, `oauth`, `ssh`, `extension`), `result` (`success`, `wrong_password`, `wrong_code`, `wrong_key`, `locked`, `disabled`, `refused`), `from`, `to`, `limit`, `offset`. Each attempt has its time, method (`password`, `totp`, `recovery_code`, `security_key`, `passkey`, `remembered_device` and the SSH channel's), address and user agent. Agents read none. With `format=csv`, a CSV file ([exports](#csv-exports)) |

### Browser extensions {#browser-extensions}

A person's [browser extension](../guide/vault.md#browser) fills logins with a device credential of its own, `lbd_…`, sent as `Authorization: Bearer`. Connecting is OAuth's authorization code flow with PKCE: the extension opens `/workspace/connect-extension?challenge=…&state=…&name=…` in a tab, the person approves there, and the console hands a one-time code, valid two minutes, to that tab's fragment (`/workspace/connect-extension/done#code=…&state=…`), which the extension exchanges with its code verifier. The credential acts for the person, reaches only `GET /api/v1/vault`, `POST /api/v1/vault/verify`, `GET /api/v1/vault/items` (logins only, never archived ones), `POST /api/v1/vault/items/{id}/reveal` (a login's `password` or `totp`, to `copy` or `fill`) and `/api/v1/devices/current`; for the offer to save or update a login after a sign-in form, `POST /api/v1/vault/logins`, `PUT /api/v1/vault/items/{id}/password` and `POST /api/v1/vault/items/{id}/password/compare`; to keep a TOTP secret it read from a QR code on the page, `PUT /api/v1/vault/items/{id}/totp`; and for a site's [passkeys](../guide/vault.md#passkeys), `POST /api/v1/vault/passkeys` and `POST /api/v1/vault/items/{id}/passkeys/{credential}/sign`. It answers `auth.device_scope` anywhere else. It lasts 30 days from its last use, is listed with the person's sessions, and ends with them: a new password, a reset, signing out everywhere, or a disabled account. Reveals keep the vault's rules (a recent sign-in, the password for a reprompt item) and are audited with `via` `extension`.

| Route | Who | What |
| --- | --- | --- |
| `POST /api/v1/devices/authorise` | the session, with a recent sign-in | Approve an extension: its PKCE `challenge` (S256) and `name`. Answers the one-time `code` and when it `expires` (`auth.recent_sign_in`) |
| `POST /api/v1/devices/token` | anyone | Exchange the `code` and the `code_verifier` for the credential: `token`, `expires`, the `device` and the `user`, shown once. A wrong, used or expired code is `device.code_invalid` and counts as a failed attempt; a code used twice revokes what it bought |
| `GET /api/v1/devices` | the session | Your connected extensions: `id`, `name`, `address`, `user_agent`, `created`, `last_seen`, `expires` |
| `DELETE /api/v1/devices/{id}` | the session | Disconnect one (`device.not_found`) |
| `GET /api/v1/devices/current` | the device credential | The extension's own `device` and its `user` |
| `DELETE /api/v1/devices/current` | the device credential | The extension disconnects itself |

## People and SSH keys

The people who sign in to Beacon, for an owner's credential, and the caller's own SSH keys for the SSH channel ([Invite your team](../guide/people.md)).

Account and Agent administration requires an owner account, an independent token with `accounts:write`, or the local administrator command line. An Agent credential cannot administer accounts or Agent identities, even when an older custom scope includes `accounts:write`. Agents with SSH access can manage their own SSH keys here. None of this is an MCP tool.

A token invites, resets or changes only people whose role's scopes it holds, and gives only such roles; anything else is `auth.scope` ([Roles, presets and scopes](permissions.md#presets)).

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/users` | `accounts:write` | The people (username, display name, role, last sign-in, whether disabled, whether they use two-factor sign-in, their agents; never a password or its hash), the invitations not yet used, and the password reset links not yet used (`reset_links`), never with their codes |
| `GET /api/v1/users/{name}` | `accounts:write`, or the person | One person |
| `PATCH /api/v1/users/{name}` | `accounts:write` | Change a person's `role`, `display_name`, `feishu_open_id` (a contact field, never used to sign in) or `email` (unconfirmed until they open the link sent there), or set `disabled`; it takes effect at once on their sessions and agents. Beacon always keeps an enabled owner (`user.last_owner`) |
| `POST /api/v1/users/{name}/email/verify` | `accounts:write` | Send the link that confirms the person's address again (`mail.off`, `email.nothing_to_confirm`, `mail.too_soon`) |
| `DELETE /api/v1/users/{name}` | `accounts:write` | Remove a person with their agents and every credential those have, their sessions and the links they made; what they did stays on record. Nobody removes their own account, and Beacon keeps an enabled owner |
| `POST /api/v1/users/{name}/reset` | `accounts:write` | A one-time password reset link, valid for 30 minutes, in the answer only; with `{"send": true}` it goes to the person's confirmed address instead (`mail.off`, `mail.no_address`). The new password ends the person's console sign-ins and their agents' OAuth sign-ins, and removes the person's own SSH keys; a person with two-factor sign-in still signs in with a code afterwards |
| `DELETE /api/v1/users/{name}/reset` | `accounts:write` | Withdraw the person's pending reset links |
| `DELETE /api/v1/users/{name}/two-factor` | `accounts:write` | Reset two-factor sign-in for someone who lost their authenticator and recovery codes; their sessions end (`two_factor.off` when they have none) |
| `GET /api/v1/users/{name}/sessions` | `accounts:write` | The person's console sessions |
| `DELETE /api/v1/users/{name}/sessions` | `accounts:write` | Sign the person out everywhere; they may sign in again |
| `GET /api/v1/invitations` | `accounts:write` | The invitations not yet used, never with their codes |
| `POST /api/v1/invitations` | `accounts:write` | Invite someone with a `role` and a `note`: a one-time link, valid for 24 hours, in the answer only; with `email`, sent to that address instead and shown to nobody (`mail.off`) |
| `DELETE /api/v1/invitations/{id}` | `accounts:write` | Withdraw a pending invitation or reset link by its `id` (`link.not_found` when none is pending) |
| `GET /api/v1/groups` | `status:read` | The user groups: teams of people that access rules and shared vault collections name at once, each with its `name`, `description` and `members` (usernames) |
| `GET /api/v1/groups/{name}` | `status:read` | One group (`group.not_found` when there is none) |
| `POST /api/v1/groups` | `accounts:write` | Make a group: `name` (lower-case; it never changes, `group.exists` when taken), `description`, `members` (`group.member_unknown` for a username that names nobody) |
| `PATCH /api/v1/groups/{name}` | `accounts:write` | Change a group's `description`, or its `members` as a whole; a field left out stays |
| `DELETE /api/v1/groups/{name}` | `accounts:write` | Delete a group; what named it no longer reaches anyone through it |
| `POST /api/v1/groups/{name}/members` | `accounts:write` | Add people by `usernames`; those in it already stay |
| `DELETE /api/v1/groups/{name}/members/{username}` | `accounts:write` | Take a person out of a group (`group.not_member` when they are not in it) |
| `GET /api/v1/ssh-keys` | `machines:ssh` | The caller's own SSH keys; an agent's are its agent's, whichever of its credentials asks, and a key the agent registered itself says through which (`via`: `token:NAME` or `grant:ID`) |
| `POST /api/v1/ssh-keys` | `machines:ssh` | Register a public key: `key` (an `authorized_keys` line) and `comment`. An agent's key belongs to the credential it came with: it works while that token or OAuth sign-in does, and is removed with it. A key belongs to one agent or token, never to a machine's connector (`key.exists`) |
| `DELETE /api/v1/ssh-keys` | `machines:ssh` | Remove one, `?fingerprint=SHA256:…`; connections signed in with it are closed |
| `GET /api/v1/agents` | owner or person (never an agent) | List visible agents with owner, preset, effective scopes and machine access (`?owner=` for administrators) |
| `GET /api/v1/agents/{name}` | owner or person (never an agent) | Read one agent's effective scopes, machine access, tokens, OAuth grants and SSH keys |
| `POST /api/v1/agents` | any credential; the bridge decides | Make an agent: `name`, `owner`, `preset`, `scopes`, `machine_access` (`all` or `named`), `machines`, `expires`. Without `machine_access` and `machines` the agent reaches no machine; only a person gives `all`, every machine, machines added later included ([Machine access](permissions.md#machine-access)). Custom scopes need `accounts:write` from a person or a legacy token, never an agent, within the owner's role and within what the caller may do. A caller never gives an agent a scope or a machine it does not hold itself. `expires` (such as `90d`) returns the token's secret once (`agent.exists` when the name is taken) |
| `PATCH /api/v1/agents/{name}` | any credential; the bridge decides | Change `preset`, `scopes`, or `machine_access` with `machines`. A field left out stays; an empty `machines` list names none, so the agent reaches no machine. Custom scopes follow the same rule. A caller never gives an agent a scope or a machine it does not hold itself; narrowing an agent stays allowed. An unknown name, including a legacy token, is `agent.not_found` |
| `DELETE /api/v1/agents/{name}` | owner or person (never an agent) | Remove an agent together with its tokens, OAuth sign-ins and SSH keys, closing any open SSH sessions |
| `POST /api/v1/agents/{name}/tokens` | the agent's owner, or an owner | Another token for the agent (`expires`, 30 days by default): the secret is in the answer only |
| `DELETE /api/v1/agents/{name}/grants/{id}` | the agent's owner, or an owner | End one of the agent's OAuth sign-ins (`grant.not_found` for one that is not this agent's) |
| `GET /api/v1/agents/{name}/ssh-keys` | the agent's owner, an owner, or the agent | The agent's SSH keys |
| `POST /api/v1/agents/{name}/ssh-keys` | the agent's owner, or an owner | Register a public key for the agent (`key`, `comment`): how an MCP client signed in through the browser gets one for its own ssh, scp and rsync |
| `DELETE /api/v1/agents/{name}/ssh-keys` | the agent's owner, an owner, or the agent | Remove one, `?fingerprint=SHA256:…`; connections signed in with it close |
| `POST /api/v1/enrolments` | `machines:write` and `config:write` | Enrol or rotate a gateway node credential (`kind`: `probe`, `host`, `heartbeat` or `rules`, `subject`, `rotate`), returning the token secret once (`enroll.exists` when already enrolled without `rotate`) |

## Vault {#vault}

The [vault](../guide/vault.md): people reach it with their console session, agents with a token or OAuth grant holding `secrets:use` and a grant on the item or its collection. Beacon checks every permission itself; an agent never gets more than its owner.

| Operation | Who | What it does |
| --- | --- | --- |
| `GET /api/v1/vault` | person or agent | Whether a recent sign-in is in force (`verified_until`), the window, the import formats, whether the exposed-password check is on, and in the console the vault's `lock` there (`timeout`, `locked`, `locks_at`) |
| `POST /api/v1/vault/verify` | person | Take the password again (`password`); grants, emergency access and the browser extension's reveals need a sign-in or this within 15 minutes |
| `POST /api/v1/vault/unlock` | the session | [Unlock the vault](../guide/vault.md#lock) in this browser with the `password`, and a `code` under two-factor sign-in (`auth.bad_password`, `auth.bad_code`, `auth.too_many_failures`); sets a cookie without an expiry, and counts as a recent sign-in. Signing in unlocks it too |
| `POST /api/v1/vault/unlock/options` | the session | Begin [unlocking the vault](../guide/vault.md#lock) with a passkey or a security key: the options for `navigator.credentials.get()`, the person verified; then `POST /api/v1/vault/unlock` with `credential` (`auth.bad_key`, `webauthn.none`) |
| `POST /api/v1/vault/lock` | the session | Lock the vault in this browser at once |
| `POST /api/v1/vault/activity` | the session | The person is at work in the console: an unlocked vault stays unlocked for the timeout from now; a locked one stays locked |
| `GET /api/v1/vault/preferences` | person | Their `lock_timeout`, their own `equivalent_domains`, the `global_equivalent_domains` and those they excluded (`excluded_global_equivalent_domains`), and the email forwarding services (`forwarders`) with whether they saved a token for each |
| `PATCH /api/v1/vault/preferences` | person | Change them; what is left out stays. `lock_timeout` is `1m`, `5m`, `15m`, `30m`, `1h`, `4h` or `browser_restart`; `equivalent_domains` replaces their own groups (at most 100, each of 2 to 50 domains); `excluded_global_equivalent_domains` replaces the global groups they exclude, by `id`; `forwarders` saves, replaces or removes (`null`) the API `token` of an email forwarding service, with its `domain` for `addy_io` and `forward_email`, which needs the vault unlocked. `GET` gives `forwarders` with `token_set`, never the token |
| `GET /api/v1/vault/items` | person or agent | Items without their content, by name; `?type=`, `?folder=` (or `none`), `?collection=` (or `personal`; with `?nested=true` also the collections nested under it by name that the caller is in), `?favourite=true`, `?archived=true` (only the items the caller archived, which every other list leaves out), `?trash=true`, `?search=`, and `?uri=` a web page's address: only logins with an address that [matches it](../guide/vault.md#matching), with the person's equivalent domains, each saying whether it matches on the page's own host (`same_host`); `?rp_id=` a relying party ID: only logins with a passkey for it. An agent sees only its granted items, never the trash; a browser extension only logins, never archived ones |
| `POST /api/v1/vault/items` | person | Add an item (`type`, `name`, `notes`, `fields`, `login`, `card`, `identity`, `ssh_key`, `api`, `reprompt`, `collection_ids`, `folder_id`, `favourite`, `generate_key`) to their own vault or collections they may edit |
| `POST /api/v1/vault/items/bulk` | person | One action on up to 1000 items (`ids`), as Bitwarden's web vault takes them from its list: `folder` (`folder_id`, `""` for none), `collections` (`add_collection_ids`, `remove_collection_ids`), `archive` or `unarchive` (the caller's own archive), `trash`, `restore` or `purge`. Each item is checked and recorded as the action on it alone; `results` gives each as it is now (`item`), or why it was left as it was (`code`, `error`), with how many were `done` and how many `failed` |
| `GET /api/v1/vault/items/{id}` | person or agent | One item with its content, without secrets |
| `PATCH /api/v1/vault/items/{id}` | person with `edit` | Change an item at its `revision`; what is left out stays. Folder, favourite and `archived` (the person's own archive, recorded) need only that the person sees it |
| `DELETE /api/v1/vault/items/{id}` | person with `edit` | Move it to the trash |
| `POST /api/v1/vault/items/{id}/restore` | person with `edit` | Bring it back from the trash |
| `POST /api/v1/vault/items/{id}/purge` | person with `manage` | Delete a trashed item for good |
| `PUT /api/v1/vault/items/{id}/password` | person with `edit`, or their browser extension | Change a login's `password`, the old one to its history; never a reprompt login from the extension |
| `POST /api/v1/vault/items/{id}/password/compare` | person with `view`, or their browser extension | Whether `password` differs from the login's (`changed`), under a reveal's rules; nothing leaves Beacon, nothing is recorded |
| `POST /api/v1/vault/logins` | person, or their browser extension | Save a login from a sign-in form (`uri`, `username`, `password`, `name`) in their own vault, with the page's origin as its address |
| `PUT /api/v1/vault/items/{id}/totp` | person with `edit`, or their browser extension | Keep a TOTP secret in a login (`totp`: base32, or an `otpauth://totp/` URI), nothing else; never a reprompt login from the extension |
| `POST /api/v1/vault/passkeys` | person, or their browser extension | Make a [passkey](../guide/vault.md#passkeys) for a site: `origin`, `rp`, `user`, `challenge`, `algorithms`, `exclude_credentials`, `cred_props`, kept in a login they may edit (`item_id`) or a new one in their own vault (`name`), with `password` for a reprompt login. Asks what a reveal asks; answers the `item` and the site's `credential` (WebAuthn's RegistrationResponseJSON). The private key never leaves Beacon |
| `POST /api/v1/vault/items/{id}/passkeys/{credential}/sign` | person with `view`, or their browser extension | Sign a site's sign-in with the login's passkey: `origin`, `rp_id`, `challenge`, and `password` for a reprompt login. Asks what a reveal asks; answers WebAuthn's AuthenticationResponseJSON, recorded first, the counter moved on |
| `DELETE /api/v1/vault/items/{id}/passkeys/{credential}` | person with `edit` | Delete a passkey from a login, with its private key |
| `POST /api/v1/vault/items/{id}/clone` | person who sees it | A new item with everything they may see of this one: its secrets only with `view`, `edit` or `manage` (then the vault unlocked, and `password` for a reprompt item), never its attachments or password history. Into their own vault or `collection_ids` they may edit, with `name` and `folder_id`. Not through emergency access, nor from the trash |
| `POST /api/v1/vault/items/{id}/reveal` | person with `view`, or agent with `read` | The item whole, with its password history and current TOTP code. A person gives `field` and `purpose` (`view`, `copy` or `fill`), and `password` for a reprompt item; an agent gives its `reason`. A browser extension gets only the login's username, addresses and the one secret its `field` names (`password`, or `totp` for the current code) |
| `POST /api/v1/vault/items/{id}/totp` | person with `view` | The current code, its period and the seconds left |
| `GET /api/v1/vault/items/{id}/history` | person | What was done with the item, newest first |
| `POST /api/v1/vault/items/{id}/use` | person, or agent with `use` or `read` | Send an API credential's request with its secret (`path`, `query`, `body`, `content_type`); returns `status`, `content_type` and the answer's text with the secret taken out |
| `GET /api/v1/vault/items/{id}/attachments` | person | The item's files: `id`, `name`, `size`, `uploaded_at`, `uploaded_by` |
| `POST /api/v1/vault/items/{id}/attachments` | person with `edit` | Attach a file: the body is the file, `?name=` its name. At most `credentials.attachment_max_mib`, within the vault's room |
| `POST /api/v1/vault/items/{id}/attachments/{attachment}/download` | person with `view` | The file, as a reveal: the vault unlocked, and `password` for a reprompt item |
| `DELETE /api/v1/vault/items/{id}/attachments/{attachment}` | person with `edit` | Delete a file |
| `GET /api/v1/vault/folders` | person | Their folders, each with how many items it holds |
| `POST /api/v1/vault/folders` | person | Add a folder (`name`); `Work/Clients` nests Clients inside Work |
| `PATCH /api/v1/vault/folders/{id}` | person | Rename it, and the folders nested in it with it |
| `DELETE /api/v1/vault/folders/{id}` | person | Delete it; its items stay, in no folder |
| `GET /api/v1/vault/collections` | person | The collections they are in (an owner: all), with their permission and members |
| `POST /api/v1/vault/collections` | owner | Add a collection (`name`, `description`, `members`) |
| `GET /api/v1/vault/collections/{id}` | member | One collection |
| `PATCH /api/v1/vault/collections/{id}` | person with `manage` | Rename it or replace its `members` (`kind` `person` or `group`, `name`, `permission`) at its `revision`; with a new `name`, `rename_nested: true` renames the collections nested under the old one that the person manages too |
| `DELETE /api/v1/vault/collections/{id}` | person with `manage` | Delete it, with its grants, when no item is only in it |
| `GET /api/v1/vault/grants` | person | The agents' grants on what they manage, and those to their own agents; `?item=`, `?collection=`, `?agent=` |
| `POST /api/v1/vault/grants` | person with `manage` | Give an agent (`agent`) an item (`item_id`) or a collection (`collection_id`) in `use` or `read` mode `until` a time within 365 days |
| `DELETE /api/v1/vault/grants/{id}` | person with `manage`, or the agent's owner | End a grant at once |
| `GET /api/v1/vault/emergency-access` | person | The emergency contacts they named (`trusted`), the people who named them (`designated`), and for an owner every relationship (`all`) |
| `POST /api/v1/vault/emergency-access` | person | Name a trusted emergency contact (`grantee`, `level` `view` or `takeover`, `wait_days` 1 to 90); needs a recent sign-in |
| `PATCH /api/v1/vault/emergency-access/{id}` | the grantor | Change `level` or `wait_days` at its `revision`, before the contact asks for access |
| `DELETE /api/v1/vault/emergency-access/{id}` | the grantor or the contact | End it at once |
| `POST /api/v1/vault/emergency-access/{id}/accept` | the contact | Accept being one |
| `POST /api/v1/vault/emergency-access/{id}/request` | the contact | Ask for access: granted when the grantor approves, or by itself when the wait time runs out |
| `POST /api/v1/vault/emergency-access/{id}/approve` | the grantor | Grant a pending request now |
| `POST /api/v1/vault/emergency-access/{id}/reject` | the grantor | Reject a pending request, or revoke access granted |
| `GET /api/v1/vault/emergency-access/{id}/items` | the contact, access granted | The grantor's personal items, read-only; each opens through its own routes |
| `POST /api/v1/vault/emergency-access/{id}/takeover` | the contact, takeover granted | Move all the grantor's personal items into their own vault or a collection they edit (`collection_id`); needs `password` |
| `POST /api/v1/vault/generate` | person or agent | A password (`length`, `uppercase`, `lowercase`, `digits`, `symbols`, `avoid_ambiguous`, `min_digits`, `min_symbols`) a passphrase (`type: passphrase`, `words`, `separator`, `capitalise`, `include_number`), or a username (`type: username`, `username_type` `word` with `capitalise` and `include_number`, `plus_email` with `email`, `catch_all` with `domain`, or `forwarded` with `forwarder` and an optional `website`: a new alias from the person's email forwarding service), with its entropy |
| `GET /api/v1/vault/sends` | person | Their Sends, each with its `link_key` unless the vault is locked in this console session |
| `POST /api/v1/vault/sends` | person | Store a Send the browser encrypted (`ciphertext`, `iv`, `name`, `notes`, its owner's private note of at most 1000 characters, never the recipient's, `password`, `hide_sender`, `hide_text`, a text Send's text hidden until the recipient shows it, `disabled`, `max_views`, `expires_at`, `deletion_at`, and `link_key`, the Send's key as the browser wrapped it under a key of its own, which Beacon keeps without opening: [Send](../guide/vault.md#send)); a file Send with `type: file` and `file_size`, the encrypted file's length, within `credentials.send_file_max_mib` |
| `PATCH /api/v1/vault/sends/{id}` | its owner | Change it at its `revision`: its name, `notes`, deletion date, expiry, password (an empty one removes it), `max_views`, `hide_sender`, `hide_text`, `disabled` or `link_key`, without its content |
| `DELETE /api/v1/vault/sends/{id}` | its owner | Delete it, with its file; the link stops working |
| `PUT /api/v1/vault/sends/{id}/file` | its owner | A file Send's encrypted file, once: the body, exactly `file_size` bytes. The link opens when it has arrived |
| `POST /api/v1/vault/sends/{id}/access` | none | Open a Send: its `type`, `ciphertext`, `iv`, `sender` (unless hidden), `hide_text` (show the text only when the recipient asks), dates and views left; never its private note. Counts a view of a text; a file Send's answer (its name and size, encrypted, and `file_size`) counts none |
| `POST /api/v1/vault/sends/{id}/access/file` | none | A file Send's encrypted file, with `password` if it has one. Counts a view |
| `POST /api/v1/vault/import/preview` | person | What a file (`format`, `content`, `collection_id`, `password`) holds and what cannot be imported, changing nothing: items by type, `attachments` (Bitwarden's zip), `folders`, and the `collections` nested under the one chosen that 1Password's vaults go to |
| `POST /api/v1/vault/import` | person | Import it into their own vault or a collection they may edit, with the attachments, and the collections an owner makes for 1Password's vaults |
| `POST /api/v1/vault/export` | person | Their own vault, a collection they manage (`collection_id`) or, for an owner, every collection (`organization: true`), in Bitwarden's JSON (`format` `json` or `encrypted_json` with `export_password`) or CSV (`csv`: logins and secure notes; `items_left_out` counts the rest); needs `password` |
| `GET /api/v1/vault/reports` | person | Weak, reused, unsecured and old passwords; exposed ones with `?exposed=true` when the check is on; logins without two-step login when `credentials.two_factor_directory_check` is on. `?old_days=` (365) |
| `POST /api/v1/vault/reports/breaches` | person | `{account}`: the breaches Have I Been Pwned knows the account was in, with the caller's logins to change; needs an owner's `hibp_api_key` |

### Vault errors {#vault-errors}

| Code | HTTP | Meaning |
| --- | --- | --- |
| `vault.not_found` | 404 | No such item, collection, folder or grant, or it is not shared with the caller. An agent is told how to get a grant, in the same words whether the item exists or not |
| `vault.denied` | 403 | The caller's permission does not allow this, or the caller has no vault (a token of its own, an agent without `secrets:use`, which is named) |
| `vault.use_only` | 403 | An agent asked to read an item its grant gives it for use only: the message says what it may do with the item and what a read would take (a `read` grant from someone who manages it, and its owner seeing the item's secrets) |
| `vault.conflict` | 409 | It changed since the `revision` given; read it again |
| `vault.reauth_required` | 403 | This needs a sign-in or the password entered again (`POST /api/v1/vault/verify`) within 15 minutes |
| `vault.locked` | 403 | The vault is locked in this browser: unlock it (`POST /api/v1/vault/unlock`) |
| `vault.password_wrong` | 403 | The password is not right |
| `vault.rate_limited` | 429 | Too many reveals, uses or wrong passwords; wait a few minutes |
| `vault.collection_not_empty` | 409 | Items are only in this collection; move or delete them first |
| `vault.exposed_check_off` | 409 | An owner has not switched `credentials.exposed_password_check` on |
| `vault.breach_check_off` | 409 | No owner has saved a Have I Been Pwned API key (`hibp_api_key`) for the breach report |
| `vault.upstream` | 503 | The API credential's service could not be reached |
| `vault.forwarder` | 502 | The email forwarding service made no alias; the message says what it said, never the token |
| `vault.anchor_pending` | 503 | A change was written; its rollback anchor is awaiting verification |
| `vault.unavailable` | 503 | The vault cannot be verified or is not available on this Beacon |
| `vault.attachment_too_large` | 413 | The file is larger than `credentials.attachment_max_mib` allows |
| `vault.storage_full` | 413 | The vault's attachments would hold more than `credentials.attachment_vault_max_mib` |
| `vault.emergency_state` | 409 | The emergency access is not in a state that allows this (not yet accepted, nothing asked, not granted); read it again |
| `vault.passkey_exists` | 409 | The site already has a passkey in Beacon for this account (it named it among the credentials to exclude): sign in with it, or use another authenticator |
| `send.not_found` | 404 | The Send does not exist or is no longer available |
| `send.password_required` | 401 | The Send is protected by a password |
| `send.password_wrong` | 403 | The Send's password is not right |
| `send.file_too_large` | 413 | The file is larger than `credentials.send_file_max_mib` allows |

## The token

| Route | Scope | What |
| --- | --- | --- |
| `GET /api/v1/token` | any | The caller: who it is (`actor`, `user`, `agent`, `preset`), its credential (`token`, or `oauth` with the `client`), what it may do now, its machine access (`machine_access`: `all`, `named` or `none`, with `machines`, `machine_until` and `machine_summary`; `machine_scope` says the same as `all`, `listed` or `none`), SSH key fingerprints, expiry, lifetime, the last renewal, whether and when it may renew; never the secret. Deprecated: kept for the on-call harness of earlier releases; `GET /api/v1/me` says the same, and `beacon-oncall check` reads it now |
| `GET /api/v1/tokens` | any | The tokens the caller may see: an owner every token; a person their agents'; an agent its own; a token of its own itself. Each with its `kind` (`agent`, `machine`, `standalone`), scopes, machine access, expiry, whether it is the caller's (`current`) and whether the caller may delete it (`revocable`); never a secret |
| `POST /api/v1/tokens/{name}/renew` | the token itself | A new secret, shown once, expiring the token's lifetime from now; the old secret keeps working for ten minutes. Sent with the token it names (`token.not_yours` otherwise). At most once every 24 hours; never for an enrolled machine's token, nor for an OAuth access token, which its client refreshes |
| `POST /api/v1/tokens/{name}/claim` | `accounts:write` | Make a legacy token an agent's (`owner`, `agent`, `preset`), never widening what it may do |
| `DELETE /api/v1/tokens/{name}` | the agent, its owner or an owner for an agent's token; `machines:write` otherwise | Delete a token. An agent's token is deleted by the agent itself, its owner or an owner, as on the agent's page. A token of its own is deleted here only when it reaches machines (`machines:ssh`), by a caller with `machines:write` and access to all machines that holds every scope and machine it holds ([Deleting tokens](permissions.md#deleting-tokens)). What it has open on machines is closed at once, and an agent keeps its other credentials. The tokens of probes, hosts, heartbeats, the rule engine, change senders and metrics readers are revoked on the centre only. A token the caller may not delete gets the same answer as one that does not exist (`token.not_found`) |
| `GET /api/v1/me` | any, or the console's session | The caller: `kind` (`person`, `agent` or `token`), `username`, `display_name`, `role`, `scopes`, machine access, the person's `groups`, `language`, which `features` are on, `version`, `links` to the documentation, this API's description, the MCP endpoint and the public site (`home`), and with the console's session its `csrf` secret and when it ends |
| `PUT /api/v1/me/preferences` | a person, or the console's session | Keep the person's console `language` (`en` or `zh`) on their account and in the browser, and how the console's terminal looks, `terminal`: `font_size` (10 to 24), `font_family` (`jetbrains-mono`, `fira-code`, `source-code-pro`, `cascadia-mono`, `menlo`, `consolas`, `dejavu-sans-mono`) and `theme` (`dark`, `light`, `solarized-dark`, `solarized-light`, `high-contrast`), each empty for Beacon's own, and `copy_on_select` (what is selected is copied, and a right click pastes; off by default). Either or both; `GET /api/v1/me` gives them back. An agent or a token has none (`auth.person_required`) |
| `GET /api/v1/i18n` | none | The catalogue the console looks its words up in, for `?lang=`, else the browser's console language: `language`, `entries` keyed by the English, and the `languages`, each named in itself |
| `GET /api/v1/openapi.yaml` | none | The OpenAPI document |

`machine_scope` is `all`, `listed` or `none`. In `listed`, `machines` names the effective selection. `none` includes an OAuth grant and an agent whose selections have no machine in common. Each operation still requires its own scope.

## The gateway

The gateway answers on port 17006 (`https://metrics.example.com` in the reference deployment). It is for machines: probes, hosts, heartbeats, the rule engine and senders of change events. [Sources](sources.md) describes what each sends.

Each sends with a token of its own:

- `beacon enroll` makes those of probes, hosts and heartbeats.
- `beacon token create` makes those of change senders and metrics readers.
- The rule engine uses the rules token (`beacon config rules-token` or `POST /api/v1/settings/rules-token`).

| Route | Scope | What |
| --- | --- | --- |
| `POST /api/v1/import/prometheus` | `probe:write`, `host:write`, `heartbeat:write` | Samples in the Prometheus text format (what `beacon-probe` pushes), and heartbeats, labelled with the token's subject and kind (`job`); at most 200,000 samples an import. Lines the gateway does not pass are dropped ([Sources](sources.md#what-the-gateway-passes)) |
| `POST /api/v1/write` | `probe:write`, `host:write` | Prometheus remote write, version 1, compressed with snappy; at most 16 MiB decompressed |
| `GET /api/v1/targets` | `probe:write` | The targets this probe's location checks, with each group's interval. A probe gets the targets whose modules it can read, for the protocol it asks with (`?protocol=6` for every target); one that names none gets those of the first protocol |
| `GET /api/v1/modules` | `probe:write` | The probe module file the monitors compile to, for the protocol the probe asks with |
| `GET /api/v1/agent` | `probe:write` | The location's settings: its id, probe timeout and retries |
| `GET /api/v1/agent/requests` | `probe:write` | Probing on demand: a long-poll (`?wait=25s`, at most 55 seconds) for targets to probe now |
| `POST /api/v1/agent/requests/{id}` | `probe:write` | What the probe found for a request |
| `POST /api/v1/screenshots` | `probe:write` | A probe's screenshot of a page it checked in a browser: a JPEG of at most 1 MiB (`Content-Type: image/jpeg`), with `monitor`, `at` (unix milliseconds, within the last hour), `ok` (`1` or `0`), `reason` and `status` in the query. Kept for the token's location only, of a monitor it checks in a browser; at most 30 a minute from a location. Answers 204 |
| `POST /api/v1/agent/exercise-observations` | `probe:write` | The enrolled probe submits the receipt from a deliberate response at its assigned built-in drill target |
| `GET /api/v1/push/{token}`, `POST /api/v1/push/{token}` | a push monitor's token (`heartbeat:write`) | A job reports in for its push monitor: `status` (`up`, the default, or `down`), `msg` and `ping` (milliseconds), in the query or a form. Answers `{"ok": true}` |
| `POST /api/v1/push` | a push monitor's token (`heartbeat:write`) | The same, with the token as a bearer instead of in the path |
| `POST /api/v2/alerts` | the rules token, or `alerts:send` | Alerts, in Alertmanager's API v2 form. An `alerts:send` token's are labelled `sender` with its name, at most 120 posts a minute and 200 alerts a post; it holds at most 500 firing alerts in 50 groups at once ([Sources](sources.md#the-rule-engine)) |
| `POST /api/v1/changes` | `changes:write` | A change event: a deployment, a configuration change. At most 60 a minute per token |
| `POST /api/v1/changes/flux` | `changes:write` | Flux's notification-controller events, from its `generic` provider |
| `GET /api/v1/query`, `query_range`, `series`, `labels`, `label/{name}/values`, `metadata`, `status/{what}`, `export`, `rules`, `alerts` | `metrics:read` | Queries passed to VictoriaMetrics and vmalert, without the token, on the path of the route itself. A `{name}` or `{what}` that is not a plain name (letters, digits, `_`, `.`, `:`, `-`) is refused with `bad_input` |

## Other routes on port 17001

| Route | What |
| --- | --- |
| `/mcp` | The MCP server, streamable HTTP, with the same bearer tokens or OAuth access tokens; a `401` names where to sign in (`WWW-Authenticate: Bearer resource_metadata="…"`) ([MCP tools](mcp.md)) |
| `/k8s/{cluster}/…` | The Kubernetes proxy: the cluster's API through Beacon, with a Beacon token and `kubernetes:access` ([Kubernetes clusters](#kubernetes-clusters)) |
| `GET /` | Public: the default status page, as `/status` serves it; without status pages, a page that names the deployment, with **Sign in** ([Status pages](../guide/status-pages.md#branding)) |
| `GET /workspace/` and the pages under it | The console, a React application that calls only this REST API with its session cookie, for people signed in with their account ([The console](../guide/console.md)); other `/console/...` paths lead there |
| `GET /.well-known/oauth-protected-resource/mcp`, `GET /.well-known/oauth-protected-resource`, `GET /.well-known/oauth-authorization-server` | The OAuth metadata MCP clients discover Beacon by (RFC 9728, RFC 8414) |
| `POST /oauth/register`, `GET /oauth/authorize`, `POST /oauth/token`, `POST /oauth/revoke` | Beacon as the authorization server for MCP clients: registration, the consent page, tokens and revocation ([How a client signs in](../integrations/mcp-clients.md#how-a-client-signs-in)) |
| `GET /console/alerts/{id}`, `GET /console/sessions/{id}` | The pages people open from a card, with a signed link or a token ([The console](../guide/console.md#signed-links)) |
| `GET /alerts/{id}`, `GET /sessions/{id}`, `GET /sign-in` and the console's other old paths | `308` to the same path under `/console`, with the query; a link signed for the old path gets a signature for the new one, expiring when it did |
| `GET /status`, `GET /status/{name}`, `GET /status/{name}/incidents/{id}` | The public status pages and their incidents, without a token ([Status pages](../guide/status-pages.md)); on a page's own host name, `/` and `/incidents/{id}` |
| `GET /status.json`, `GET /status/{name}.json`, `GET /status/{name}/feed.atom`, `GET /status/{name}/badge.svg`, `GET /status/{name}/components/{component}/badge.svg` | A page's JSON, Atom feed and badges, public and cacheable |
| `GET /status/{name}/monitors/{monitor}/badge.svg` | A badge of one monitor the page shows: `?kind=` `status` (the default), `uptime` (24 hours), `uptime-30d`, `response` or `cert` (days left) |
| `GET /robots.txt` | Lets search engines read `/`, `/status` and `/static/`, and keeps them out of `/console`, `/api/`, `/mcp`, `/alerts/` and `/sessions/` |
| `GET /healthz` | For the load balancer: `ok` on the leader, `503 standby` on a standby |
| `GET /livez` | For Docker's health check: `ok` on the leader, `standby` (200) on a healthy standby, `503 unhealthy` when this instance cannot reach PostgreSQL |
| `GET /readyz` | Readiness: the Watchdog seen, the Feishu connection up, budget left |
| `GET /metrics` | Beacon's own metrics in the Prometheus format, for direct connections only |
| `POST /hooks/feishu` | Feishu's card callbacks, when `feishu.callback: http` |
| `GET /drill/healthz` | 200, or 503 during a drill (`beacon drill fail 15m`) |

## Error codes

| Code | Status | Meaning |
| --- | --- | --- |
| `auth.required` | 401 | No bearer token was sent |
| `auth.invalid` | 401 | The token is unknown or has expired |
| `auth.scope` | 403 | The credential lacks the scope the route needs; the message names it, and for an agent says what its preset within its owner's role allows |
| `auth.too_many_failures` | 429 | Too many failed attempts from this address, or for this username; the message says how long to wait, and the response carries `Retry-After` |
| `auth.bad_credentials` | 401 | Signing in: wrong username or password (the answer does not say which) |
| `auth.bad_code` | 401, 400 | The code from the authenticator, or the recovery code, is wrong or was used already |
| `auth.bad_password` | 403 | The password given to confirm a change is wrong |
| `auth.challenge_expired` | 401 | The second step of a sign-in is over (five minutes, or five wrong codes): sign in again with the password |
| `auth.code_expired` | 401 | The email code expired or was used, or none was sent: ask for a new one |
| `auth.disabled` | 403 | The account is disabled; an owner can enable it |
| `auth.csrf` | 403 | A write with the console's session lacks its CSRF secret in `X-CSRF-Token`, or sends another; reload the console |
| `auth.failed` | 500 | Signing in failed on Beacon's side; try again |
| `auth.recent_sign_in` | 403 | A sensitive action needs the password again: `POST /api/v1/sign-in/confirm` |
| `auth.device_scope` | 403 | A browser extension's device credential reaches only the vault's logins; other clients use a token |
| `device.code_invalid` | 400 | Connecting a browser extension: the code is unknown, used or expired, or the code verifier does not match; connect again |
| `device.not_found` | 404 | No such browser extension of yours, or the request did not come with one's credential |
| `auth.bad_key` | 401 | Signing in: the passkey or security key is unknown, or its answer did not hold (another origin or relying party ID, nobody present, not verified where it must be, a signature or a sign counter that does not hold) |
| `webauthn.unavailable` | 503 | `public_url` names no host passkeys can be bound to: set it to Beacon's `https` address with a domain name |
| `webauthn.challenge_expired` | 400 | The passkey request's challenge is unknown, used already, expired, or of another session or sign-in: ask for options again |
| `webauthn.busy` | 429, 503 | Too many passkey sign-ins from this address, or under way at once; the response carries `Retry-After` |
| `webauthn.invalid` | 400 | Adding a key: its answer is malformed or does not hold; the message says what |
| `webauthn.not_found` | 404 | No such passkey or security key of yours, or the account has none for the second step |
| `webauthn.none` | 409 | Unlocking the vault with a passkey needs one: add a passkey or a security key on My account first |
| `webauthn.exists` | 409 | The passkey or security key is registered already |
| `webauthn.too_many` | 409 | An account holds at most 20 passkeys and security keys |
| `remembered.not_found` | 404 | No such remembered device of yours |
| `two_factor.unavailable` | 503 | Beacon cannot seal authenticator secrets now |
| `two_factor.not_pending` | 409 | There is no new authenticator to confirm, or it waited more than 30 minutes; set it up again |
| `two_factor.off` | 409 | The account has no two-factor sign-in |
| `two_factor.required` | 409 | The owner requires two-factor sign-in, so it cannot be turned off; set up a new authenticator instead |
| `two_factor.failed` | 500 | The two-factor change failed on Beacon's side |
| `password.weak` | 400 | The new password is shorter than 10 characters, is the username, or is one of the commonest |
| `two_factor.email_off` | 409 | The account has no email codes |
| `two_factor.email_on` | 409 | Email codes are on already, or the address cannot be removed while they are: change it, or turn them off first |
| `two_factor.email_unavailable` | 503 | No email code can be sent: Beacon has no mail server, or the address is not confirmed. Sign in another way, or ask an owner to reset two-factor sign-in |
| `two_factor.email_too_soon` | 429 | A code was sent less than 30 seconds ago; the response carries `Retry-After` |
| `two_factor.email_limit` | 429 | As many codes went as Beacon sends: five for a sign-in (sign in again), or ten to an account in ten minutes |
| `sign_ins.unavailable` | 500 | The sign-in log cannot be read |
| `auth.cross_origin` | 403 | The console's session came from a page that is not Beacon's own; other clients send a bearer credential |
| `auth.person_required` | 403 | Only a person has this: an agent or a token has no preferences, favourite machines, sessions shared with it or connection tokens (it signs in to the SSH channel with its own key) |
| `bad_input` | 400, 415 | The request is not what the route takes: not JSON, an unknown field, a value out of range. The message says which |
| `upstream` | 503 | Something Beacon relies on did not answer (VictoriaMetrics, the store), or this Beacon does not take the request |
| `share.not_found` | 404 | No alert group or SSH session with this ID |
| `share.unavailable` | 503 | Beacon cannot create or revoke a signed link right now |
| `audit.unavailable` | 500 | The audit log cannot be read |
| `audit.not_recorded` | 503 | A change that gives access (an account, an agent, a token or its renewal, an SSH key, an invitation, a reset link, a raised role, an enabled account, a wider agent, a machine added or registered again, a connector key) was not made because its audit entry could not be written. Retry once storage is available |
| `incident.not_found` | 404 | No incident outcome with that ID is retained |
| `incident.unavailable` | 500 | Incident outcomes cannot be read |
| `incident.changed` | 409 | The incident being verified is no longer the current episode of its alert group |
| `alert.not_found` | 404 | No alert group with this id |
| `alert.not_firing` | 409 | The group is not firing, so it cannot be acknowledged or silenced |
| `alert.takeover_denied` | 403 | Only a person can take an alert over; acknowledge without `takeover` |
| `alert.ack_changed` | 409 | The acknowledgement changed since `expected_ack` was read; read the alert again |
| `agent_hook.not_found` | 404 | The named live hook is absent or is not assigned to this reporter |
| `agent_run.not_found` | 404 | No matching reportable hook delivery is available for this alert |
| `agent_run.conflict` | 409 | The reported outcome conflicts with a previously recorded phase |
| `ssh.disabled` | 503 | The SSH channel is not configured |
| `ssh.check_unavailable` | 503 | Beacon could not prepare or audit the machine SSH check |
| `ssh.evidence_unavailable` | 503 | Beacon could not start the required session record, or stopped the operation when its recording could not be written |
| `ssh.search_unavailable` | 503 | The enrolled machine lacks a standard shell utility needed for file search |
| `ssh.recording_limit` | 413 | The session's recording reached its 16 MiB limit, and Beacon stopped the operation |
| `ssh.no_public_address` | 409 | The SSH channel's public address is not set (`ssh.public_address`), and the Ansible inventory needs it |
| `ssh.paused` | 409 | Agents' access to machines is paused |
| `ssh.resume_forbidden` | 403 | Only a person, or `beacon ssh resume` on the host, resumes the SSH channel |
| `ssh.standby` | 503 | This instance is the standby; tools run on the primary |
| `machine.not_found` | 404 | No machine with this name |
| `machine.version_not_found` | 404 | That machine settings revision is unavailable |
| `machine.forbidden` | 403 | The caller may not reach this machine, or may not make this change to it |
| `access.denied` | 403 | The access rules do not give the machine as this account, or as any of its accounts; the message names the accounts the caller may use there |
| `rule.not_found` | 404 | No access rule with this ID |
| `rule.changed` | 409 | The rule changed since it was read; read it again |
| `rule.direct` | 409 | The rule is a subject's own machine access; change it through the agent or the token |
| `group.not_found` | 404 | No machine group with this ID |
| `subject.not_found` | 404 | No person, agent or token with this key |
| `session.not_live` | 409 | The session is not open (any more) |
| `session.terminate_forbidden` | 403 | Ending this session takes a person with `machines:write` who may see it, or its own principal |
| `session.share_forbidden` | 403 | Sharing a session, and seeing or ending its shares, takes a person who may end it: its own person, or a person with `machines:write` who may see it |
| `session.not_shareable` | 409 | Only a live session with a terminal can be shared |
| `session.share_not_found` | 404 | No such share for you: it ended, expired, was made for someone else, or the link's code is wrong |
| `session.join_forbidden` | 403 | The person may not see the session themselves, or was removed from it: a share widens nobody's access |
| `session.participant_not_found` | 404 | Nobody of that name is in the session |
| `connection_token.not_found` | 404 | No connection token of yours with this ID: it was revoked, it ended, or it is someone else's |
| `session.terminated` | 409 | A person ended the session the call ran in |
| `job.not_found` | 404 | No job with this ID that the caller may see |
| `schedule.not_found` | 404 | No scheduled job with this ID that the caller may see |
| `import.bad_file` | 400 | The file is not a CSV of machines: no header row with `name` and `address`, a column Beacon does not know, not UTF-8, more than 500 machines or 1 MiB |
| `records.unavailable` | 503 | The command records or file transfers cannot be read now |
| `auth.forbidden` | 403 | The request is not same-origin, as a WebSocket must be |
| `machine.unreachable` | 503 | Beacon could not connect to the machine; for a machine behind a gateway, the message says which hop failed (the gateway, or the gateway's way on to the machine's address) |
| `machine.auth_refused` | 503 | The machine answered with its pinned host key but refused Beacon's certificate for the account: the account does not exist there, or its sshd does not trust Beacon's certificate authority ([Add a machine](../guide/machines.md#add-a-machine)) |
| `machine.setup_failed` | 503 | **Set it up for me** did not finish: the machine refused the login or sudo, or a line failed; the message says what the machine said |
| `machine.disconnected` | 503 | The machine is behind NAT and its connector is not connected |
| `machine.exists` | 409 | A machine with this name exists; replace it explicitly |
| `machine.alias` | 409 | Another machine has this address or host key: one machine has one record |
| `machine.gateway_in_use` | 409 | Other machines go through this one as their gateway; give them another gateway, or none, before removing it |
| `machine.telnet` | 409 | The machine is a Telnet device, which has a shell and no files: the file tools, the file manager, a command over `ssh`, `scp`, `sftp` and forwards do not reach it; its shell and `run_command` do |
| `machine.telnet_sign_in` | 503 | Beacon could not sign in to the Telnet device: the device refused the login Beacon keeps, did not ask for one, or showed no shell prompt in time; or it asks for a login and Beacon keeps none for the account |
| `machine.changed` | 409 | The machine settings changed after you opened them. Read the current version and retry |
| `database.not_found` | 404 | No such database, or none the caller may see |
| `database.exists` | 409 | A database with this name exists; replace it explicitly |
| `database.changed` | 409 | The database changed since it was read (`if_version`) |
| `database.no_login` | 409 | Beacon keeps no login for the account: a person sets one (or it cannot be opened with this master key, and is set again) |
| `database.sign_in` | 503 | The database server refused the login Beacon keeps for the account |
| `database.unreachable` | 503 | Beacon could not reach the database server, directly or through the machine it goes through, or it did not answer in time |
| `database.check_unavailable` | 503 | Beacon could not record the check of a database's login in the audit log, so it did not make it or cannot answer it |
| `kube.no_cluster` | 404 | No such Kubernetes cluster, or none the caller may see; on the proxy, also a path that names none |
| `kube.forbidden` | 403 | Changing clusters takes `machines:write` with access to all machines (an owner for a critical one); on the proxy, no access rule lets the caller use the cluster |
| `kube.plugin` | 400 | The kubeconfig's user runs an `exec` or `auth-provider` plugin for its credential: give a token or a client certificate and key |
| `kube.exists` | 409 | A cluster with this name exists; replace it explicitly |
| `kube.changed` | 409 | The cluster changed since it was read (`if_version`) |
| `kube.unavailable` | 503 | The Kubernetes proxy is off (the SSH channel, which records its sessions, is off), or the cluster's credential cannot be opened |
| `kube.paused` | 403 | On the proxy: access through Beacon is paused |
| `kube.credential` | 401, 403 | On the proxy: an OAuth access token or a browser extension's credential, which reach no cluster; or a person's credential for another cluster |
| `kube.spdy` | 400 | On the proxy: exec or attach over SPDY, which Beacon does not record; use kubectl 1.30 or later |
| `kube.upgrade` | 400 | On the proxy: an upgrade other than a pod's exec, attach or port-forward |
| `kube.unreachable` | 502 | On the proxy: Beacon could not reach the cluster's API server |
| `file.not_found` | 404 | No such file |
| `file.not_regular` | 400 | The path is not a regular file |
| `file.binary` | 415 | The file is not text |
| `file.too_large` | 413 | The file or the content is over the limit |
| `file.changed` | 409 | The file changed since it was read; read it again |
| `edit.no_match` | 422 | `old_string` does not occur in the file |
| `edit.ambiguous` | 422 | `old_string` occurs more than once; give more context, or set `replace_all` |
| `session.not_found` | 404 | No visible session with this ID |
| `command.not_found` | 404 | No command record with this sequence number in a session the caller may see in detail |
| `transfer.not_found` | 404 | No file transfer with this id in a session the caller may see in detail |
| `session.recording_unavailable` | 404 | The visible session’s recording cannot be opened |
| `monitor.not_found` | 404 | No monitor with this id |
| `screenshot.not_found` | 404 | The monitor has no screenshot of that kind from that location: it is not a browser monitor, or its probe sent none yet, or it was pruned |
| `monitor.unavailable` | 503 | This Beacon cannot do that for monitors now, such as issue a push token without its bridge |
| `monitor.not_probed` | 409 | A push, group or paused monitor cannot be checked on demand |
| `channel.not_found` | 404 | No notification channel with this id |
| `channel.exists` | 409 | A notification channel has this id |
| `config.not_found` | 404 | No such configuration item or change |
| `config.invalid` | 422 | The change would not pass the checks; the message says why, and nothing changed |
| `config.conflict` | 409 | A later version is in force, or a later change touched the same item; read again and decide afresh |
| `settings.unavailable` | 503 | System settings storage is unavailable on this instance |
| `settings.invalid` | 422 | The system settings or secrets update failed validation; nothing changed |
| `settings.conflict` | 409 | System settings changed since `if_version`; read `GET /api/v1/settings` and retry |
| `settings.no_section` | 404 | No settings section of that name; the sections are `general`, `security`, `alerting`, `ssh`, `storage`, `vault` and `email` |
| `settings.not_in_section` | 400 | A key or secret that belongs to another section |
| `enroll.exists` | 409 | A gateway node with this kind and subject is already enrolled; set `rotate: true` to replace its token |
| `status.not_found` | 404 | No status page of that name |
| `maintenance.not_found` | 404 | No maintenance window with this id |
| `maintenance.ended` | 409 | The maintenance window has ended, or was called off, already |
| `token.too_soon` | 429 | The token renewed itself less than 24 hours ago, and is still good |
| `token.not_renewable` | 403 | An enrolled machine's token, which `beacon enroll … -rotate` replaces; or an OAuth access token, which its client refreshes |
| `token.not_found` | 404 | No token of that name that the caller may delete here; machines' and services' tokens are revoked with `beacon token revoke` on the centre |
| `token.not_revocable` | 403 | Kept for older clients; deleting now answers `token.not_found` instead |
| `token.forbidden` | 403 | The caller may delete no token: it lacks `machines:write`, or names its machines rather than reaching all of them |
| `token.not_yours` | 403 | A token renews only itself: send the request with the token the path names |
| `grant.not_found` | 404 | No such OAuth sign-in of this agent |
| `user.not_found` | 404 | No person of that name |
| `user.last_owner` | 409 | The change would leave Beacon without an enabled owner; make someone else owner first |
| `link.not_found` | 404 | No pending invitation or reset link with that ID; a one-time link that was used already, or is wrong |
| `link.expired` | 410 | The one-time link's time is up; ask for a new one (`beacon setup` for a setup link) |
| `link.withdrawn` | 410 | Whoever made the link may no longer make such a link, so it no longer works |
| `link.failed` | 500 | Using the link failed on Beacon's side; try again |
| `mail.off` | 409 | No mail server is set in **Settings › Email**, so Beacon sends no email |
| `mail.no_address` | 409 | The person has no email address, or none they confirmed, to send to |
| `mail.queue_full` | 503 | Too many messages are waiting for the mail server; try again later |
| `mail.too_soon` | 429 | A link to confirm this address was sent less than a minute ago |
| `mail.failed` | 502 | The mail server did not take the test email; the message names the step that failed, never what the server said |
| `email.nothing_to_confirm` | 409 | The address is confirmed already, or there is none |
| `setup.done` | 409 | Beacon has an account already: sign in, or ask an owner for an invitation |
| `user.bad_username` | 400 | The username is not 2 to 32 lower-case letters, digits, dots, dashes and underscores, starting with a letter or a digit |
| `user.reserved` | 400 | The username is reserved |
| `user.exists` | 409 | Someone has this username |
| `group.not_found` | 404 | No user group with this name |
| `group.exists` | 409 | A user group with this name exists |
| `group.member_unknown` | 400 | A member's username names nobody with an account |
| `group.not_member` | 404 | The person is not in the group |
| `key.not_found` | 404 | The caller has no SSH key with that fingerprint |
| `key.exists` | 409 | The key belongs to another agent or token, or is a machine's connector key |
| `agent.not_found` | 404 | No agent with this name. A legacy token is not an agent, and this route does not widen it |
| `agent.exists` | 409 | An agent with this name exists |
| `probe.busy` | 429 | The target was probed on demand less than 15 seconds ago, or the token has three requests in flight |
| `probe.not_found` | 404 | No active location probes this target |
| `probe.unavailable` | 503 | This Beacon has no gateway to probe through |
| `probe.not_recorded` | 503 | Beacon could not save the incident check and its audit entry |
| `location.inactive` | 403 | Gateway: the probe's location is not in the catalogue, or its machine has expired |
| `changes.too_many` | 429 | Gateway: the token posted more than 60 change events this minute |
| `alerts.too_many` | 429 | Gateway: the `alerts:send` token posted alerts more than 120 times this minute |
| `import.too_large` | 400 | Gateway: the import carries more samples or text than one import may (200,000 samples and 64 MiB; a heartbeat's 100 samples and 64 KiB), or a remote-write request holds more than 16 MiB once decompressed |
| `heartbeat.metric` | 400 | Gateway: a push monitor's token sent a metric other than `beacon_heartbeat_last_success_timestamp_seconds`, or named its metric with a `__name__` label |
| `write.encoding` | 415 | Gateway: remote write compressed other than with snappy, such as VictoriaMetrics' own protocol; vmagent goes back to Prometheus' on this answer |
| `write.protocol` | 415 | Gateway: remote write in a protocol other than version 1, such as remote write 2.0 (`proto=io.prometheus.write.v2.Request`); nothing of it is stored |
| `heartbeat.unnamed` | 403 | Gateway: the token names no push monitor; issue one with `POST /api/v1/monitors/{id}/push-token`, or `beacon enroll heartbeat <id>` on the centre |
| `request.not_found` | 404 | Gateway: the probing request is unknown or has expired |
| `exercise.invalid_receipt` | 400 | Gateway: the drill receipt is invalid or expired for this probe and target |
| `exercise.not_current` | 409 | Gateway: the drill changed while recording the observation or reached its observation limit |
| `not_found` | 404 | Gateway: no such route |
| `screenshot.not_checked` | 400 | Gateway: the probe's location does not check that monitor in a browser |
| `screenshot.type` | 415 | Gateway: a screenshot is a JPEG, sent as `image/jpeg` |
| `screenshot.too_large` | 413 | Gateway: a screenshot holds at most 1 MiB |
| `screenshot.too_many` | 429 | Gateway: the location sent more than 30 screenshots this minute |
