# Architecture

Beacon is agent-native SRE infrastructure: monitoring, alerts, self-healing, a bastion and a vault run in one process, which gives a team's people and agents access, authorisation and a record of every action.

The design goals are in [Goals](GOALS.md), and the rules for changing the code in the repository's `AGENTS.md`.

## The whole picture

```
beacon-probe: probe agent, collector on a machine ──push (text format, gzip)──▶ gateway ──▶ VictoriaMetrics ◀── alert rules (Beacon's; vmalert, if wanted)
  ▲ targets, modules, settings, collection configuration ◀── gateway ──▶ security events          │ alerts
                                                                                                  ▼
people ◀── cards, channels, Pushover ◀── notification ◀── router (group, inhibit, silence) ◀── gateway ◀── CI, Flux (change events)
machines, agents ◀── job, webhook, workflow dispatch ◀── notification (healing rules, on a new alert)
people (console), agents (REST /api/v1, MCP /mcp) ──▶ Beacon (evidence, response record, notes), store, SSH channel
people, agents ──▶ ssh, scp, sftp, rsync (port 17002) ──▶ SSH channel ──▶ machines (5-minute certificates; every session recorded)
people, agents ──▶ kubectl (/k8s/CLUSTER, port 17001) ──▶ Kubernetes proxy ──▶ clusters (credentials Beacon keeps)
```

- **Results.** Each probe pushes to the gateway, which writes to VictoriaMetrics and hands every result to Beacon's own judgement of the monitors. A machine's collector pushes its host metrics the same way, and its security events, which Beacon keeps in a list of their own.
- **Alerts.** Beacon posts what its monitors fire to the router. So do the alert rules it evaluates over the metrics, the detections over security events, and its own checks: a silent probe location, a machine whose collector went silent, and what is about to expire. vmalert, where there is one, posts what its rules fire through the gateway. The router groups it. Beacon tells people and the notification channels, and runs the healing rules.
- **Access.** People through the console, and agents over REST and MCP, read the evidence and leave notes. Both reach machines and databases over the SSH channel, and clusters through the Kubernetes proxy.

## What runs where

| Binary | Where it runs | What it does |
| --- | --- | --- |
| `beacon` | The centre (the machine Beacon runs on), beside VictoriaMetrics | The service (`serve`) and its command line: `config`, `setup`, `user`, `agent`, `token`, `enroll`, `machine`, `access`, `ssh`, `kube`, `database`, `silence`, `vault`, `audit`, `storage`, `drill`, `healthcheck`, `version` |
| `beacon-probe` | Each probe location: an edge node, a small VPS where users are. Each machine that has a collector | `agent` pushes results to the gateway, and on a machine its host metrics and security events; `serve` answers scrapes like the Blackbox Exporter; `check` validates a module file; `run` probes once |
| `beacon-oncall` | The machine where an agent runs | The reference receiver: checks a webhook's signature and starts the agent program you name, with the payload on its standard input |

The installation (`deploy/compose.yaml`) is two containers on the centre, and two more for who wants them:

| Container | Memory limit |
| --- | --- |
| Beacon | 512 MB |
| VictoriaMetrics | 1 GB |
| Caddy, for TLS (`COMPOSE_PROFILES=https`) | 128 MB |
| vmalert, for the rules in `deploy/rules` or rule files you keep for it (`compose.vmalert.yaml`) | 256 MB |

The whole installation uses about 200 MB when idle. Each probe location and each machine with a collector runs one `beacon-probe`. Its unit sets no memory limit, and what it uses is measured with `scripts/collector-measure.sh`; when memory runs short, systemd ends it before what the machine serves.

## One process, three ports

`beacon serve` is one process. It holds the gateway, the router, notification, the REST API, the MCP server, the console and the public pages, the Kubernetes proxy, and the SSH channel.

| Port | For | What answers |
| --- | --- | --- |
| 17001 | People and agents | The REST API (`/api/v1`), MCP (`/mcp`) and its OAuth (`/.well-known/…`, `/oauth/…`), the public pages (`/`, `/status`), the console (`/workspace`), the pages a signed link opens without an account (`/console/alerts/{id}`, `/console/sessions/{id}`; signed in, the console's own), the Kubernetes proxy (`/k8s/CLUSTER`), `/healthz`, `/livez`, `/readyz`, `/metrics` (direct connections only) the drill target, and what 17006 answers except metric queries |
| 17002 | People and agents, and machines behind NAT | The SSH channel: plain SSH, published directly rather than through the HTTP proxy |
| 17006 | Machines | The gateway: probes, hosts, heartbeats, the rule engine's alerts, change events, metric queries |

17001 is all that a reverse proxy needs to serve. 17002 is published as it is, and 17006 stays inside.

## Where state lives

- **One SQLite database**, `beacon.db` in the data directory (`-data-dir`, `/var/lib/beacon`), in WAL mode, with its `-wal` and `-shm` files beside it. With `-storage postgres`, PostgreSQL holds the same instead ([Run on PostgreSQL](docs/reference/deployment.md)). The bbolt file of an earlier version, `status.db`, is moved into it on the first start and kept as `status.db.pre-sql`. The database holds:
  - alert groups with their notes and what the healing rules did, silences, people's accounts (passwords as argon2id hashes), their agents, tokens and OAuth sign-ins (as SHA-256 hashes), machines, clusters and databases with their credentials (encrypted), access rules, notification channels, the index of SSH sessions, change events, the monitors and the catalogue with their history, the system settings with their secrets and the SSH channel's keys (encrypted), the vault, and the console's sign-ins;
  - the audit log: an event table with a hash chain and signed checkpoints.
- **`master.key`** beside it, made on the first start (mode 0600): the key that encrypts the settings' secrets, the SSH channel's keys, the kept credentials and the vault. Back it up with the database.
- **Recordings** of SSH sessions, as files beside it under `recordings/YYYY/MM/DD/` (or in an S3-compatible bucket, with `ssh.recordings: s3`), kept for `ssh.keep` (180 days by default).
- **The admin socket**, `ctl.sock` in the same directory, mode 0600; only the service's own user and root may connect. The command line's `setup`, `user`, `agent`, `token`, `enroll`, `machine`, `access`, `ssh`, `kube`, `database`, `silence`, `vault`, `config` and `drill` reach the service through it, with no network and no token.
- **Metrics and rules**: VictoriaMetrics stores and queries the probes' results (400 days). Beacon judges the monitors, silent locations and machines and expiring resources, and evaluates the alert rules over the metrics. vmalert is for who still wants it. Beacon keeps each monitor's state, latest checks, events and uptime counters itself.

## An alert's path

The times are those of the default settings:

1. **Probes push.** `beacon-probe agent` probes each target the gateway handed it at its monitor's interval, and pushes the samples in the Prometheus text format, with a queue on disk for when the network is down. The gateway labels what it writes with the location, region, network and host from the token and the catalogue, and with `job="probe"`, so a probe, a host or a heartbeat writes only as itself. A location whose machine has expired cannot write (`location.inactive`).
2. **Beacon decides.** It judges every monitor as results arrive, and again every 10 seconds.
   - A location counts as failing a monitor once it has failed more times in a row than the monitor's retries.
   - The monitor is down when at least two locations fail it, and they are at least half of those reporting (or the only one reporting).
   - `ServiceDown` fires at once, and goes to the router. Beacon evaluates each alert rule on its own interval against VictoriaMetrics and posts what fires the same way. vmalert, where there is one, evaluates its rules and posts what fires to the gateway's `POST /api/v2/alerts` with the rules token.
3. **The router groups.**
   - Alerts are grouped by `alertname`, `service` and `machine`, unless a route says otherwise.
   - A new group waits `group_wait` (30 seconds) before it is sent. It is then updated at most every `group_interval` (2 minutes).
   - Inhibition and silences mute what they match.
   - An alert fires until the `endsAt` the rule engine gives it. An alert sent without `endsAt` resolves `resolve_timeout` (5 minutes) after it was last sent.
   - Groups survive restarts, and so does an alert that another sender posted once and nobody was told of yet.
   - The alert named `Watchdog`, always firing, proves the pipeline works and is never shown.
4. **People are told.** A new group goes to its monitor's notification channels, or to the default ones, and becomes a card in the alert chat when the Feishu app is set up.
   - A critical one nobody acknowledges is buzzed in the Feishu app after 10 minutes, and sent to Pushover's emergency priority after 15. An acknowledgement, a person's or an agent's, holds escalation for `ack_ttl` (4 hours), or until the severity rises or another alert joins the group.
   - People are told again, and escalation starts over, when the severity rises, when another alert joins a group that somebody acknowledged and when a silence or an acknowledgement ends while the alert still fires.
   - Each notification channel, the Feishu app, the group bot, Pushover and Bark send on their own, each in the order of the alerts. One that does not answer holds up no other.
   - `info` alerts go to the chat's custom bot. Above 70% of the app's monthly budget, only critical alerts use the app.
   - While the Watchdog keeps arriving and alerts can be delivered, Beacon pings healthchecks.io every minute. When the centre or the pipeline stops, the pings stop, and healthchecks.io raises the alarm.
5. **Healing rules run** once, when a group is first notified. Notifying people does not wait for them.
   - A job runs on its own machines or on the alert's, with the rights of whoever saved the rule: at most three times an hour on one machine, and not while its run before still goes on there.
   - A signed webhook or a GitHub workflow notifies an agent, and does so again when the group resolves if the rule asks for that (`resolved`, 1 minute later by default). A call that fails is tried again after 5 seconds, 20 seconds, 1 minute and 3 minutes.

## An agent's path

People can authorise agents to take over their work. An agent never does more than its owner's role allows, read afresh on every request. It signs in with MCP's OAuth or with a token.

- **REST and MCP**: `add_note`, `ack_alert` and `silence_alert` write, and every write is in the audit log and echoed to the alert chat. `get_alert` returns:
  - each location's result and reason (from VictoriaMetrics);
  - the other alerts in the same failure domain;
  - the change events from 30 minutes before the alert started to 10 minutes after, and for an alert about an expiring resource or from Beacon's own records only those that name its service or machine;
  - the alert's response record: who was notified, acknowledgements, silences, notes, jobs and agents;
  - the sessions of the agents it called. Everything else is in its own list, filtered by machine, person, agent or run.
- **Probing on demand**: `probe_now` puts a request on a board in memory. Every probe long-polls the board through the gateway, up to 55 seconds a poll, probes, pushes the samples and posts its answer. The call waits 45 seconds by default, at most 90.
- **Machines** are reached through the SSH channel (next section).
- **Credentials**: a token can be renewed before it expires (`POST /api/v1/tokens/{name}/renew`, at most once a day). An OAuth client refreshes its own access token.

Text that comes from outside Beacon (labels, probed services' answers, change events, what machines print) is cleaned of control and invisible characters, cut when long, and named in the answer's `untrusted` object.

## Reaching a machine

People and agents sign in to the SSH channel with their own keys, registered with Beacon; people can also use a [connection token](docs/reference/ssh.md#connection-tokens). With a key, the user name is the machine's name. The channel then:

1. checks that whoever signs in may use `machines:ssh` and reaches that machine;
2. connects to the machine with its pinned host key;
3. presents a certificate it signed for that one connection.

The certificate:

- is valid for five minutes;
- is for the machine's account (`beacon` by default);
- has a key ID that names the connection, who signed in and the way in (`beacon 20261101-091724-aa8bba for alice / claude-code via ssh`);
- is limited to `ssh.source_addresses` when that is set.

The machine trusts only Beacon's certificate authority. `ssh`, `scp`, `sftp`, `rsync` and `ssh -L` go through unchanged. The MCP tools (`run_command`, `read_file`, `write_file`, `edit_file`, `search_files`) take the same path.

Every session is recorded as asciicast v3; what cannot be recorded does not pass. An interactive shell is broken down into its commands, read from its screen, as a guide; in bash 4.4 or later, marks in its output give their exit statuses. The recording keeps what passed. The commands run are echoed to the alert chat.

`beacon ssh pause` closes every session at once, and refuses new ones until `ssh resume`. When a credential is revoked or expires, an agent is deleted or narrowed, its owner is disabled or demoted, or an access rule changes, what has lost its access closes at once.

A machine Beacon cannot reach connects out with plain `ssh -R` and a key registered for it. Beacon reaches its sshd back through that connection.

## Configuration

- **Startup flags**: the data directory, the three listeners and the storage driver (`beacon serve -h`).
- **System settings**: the public address, VictoriaMetrics, the chat and phones, healing rules, routing and escalation, the SSH channel and the rest. They live in the database, their secrets encrypted under `master.key` and never shown again. They are changed in the console, each on the page it belongs to, or with `GET` and `PATCH /api/v1/settings/{section}` (and `PUT /api/v1/settings`), checked, and applied at once ([System settings](docs/reference/config.md)).
- **The monitors and the catalogue** (probe locations, expiring resources, status pages) live in the database. They are changed in the console, through the API, MCP and the command line, checked, and applied at once. Each change is a version, with who made it and the values before and after, and can be reverted. The latest 10,000 changes are kept.
- **Files** are for import and export. `beacon config import DIR` imports a directory as one change, and `config export DIR` writes the monitors and the catalogue back as files.

## Packages

| Package | What it is |
| --- | --- |
| `cmd/beacon` | The service and its command line; wires everything, and applies changed settings from the database without a restart |
| `cmd/beacon-probe` | The probe agent, and a machine's collector: `agent` (push mode), `serve` (pull mode, like the Blackbox Exporter), `check`, `run` |
| `cmd/beacon-oncall`, `internal/oncall` | The reference receiver on the agent's machine: checks a webhook's signature and starts the program named on its command line with the payload on standard input; `contrib/oncall` has the wrappers for Claude Code and Codex, the prompt and a systemd unit |
| `internal/server` | The routes on port 17001: health and readiness, `/metrics` for direct connections, Feishu's HTTP callbacks, the drill target, the REST API, MCP, the pages and the Kubernetes proxy |
| `internal/gateway` | The machines' door: token scopes, labels from the catalogue, the write and import proxy to VictoriaMetrics, targets, modules and settings for probes, the collection configuration and security events of machines' collectors, alerts from the rule engine, change events from CI and Flux, the read proxy for `metrics:read` |
| `internal/probenow` | Probing on demand: the board of requests that the gateway's long-poll serves and `probe_now` waits on |
| `internal/exercise` | Checks that a drill's failure came from Beacon's own drill endpoint |
| `internal/router` | Alertmanager's job: grouping, `group_wait` and `group_interval`, `resolve_timeout`, inhibition (inhibited alerts are kept and marked), silences by matchers and the Watchdog; groups survive restarts |
| `internal/rules`, `internal/matcher` | The alert rules Beacon evaluates over the metrics, with the built-in rules for machines and Prometheus rule files; label matchers as Alertmanager writes them |
| `internal/secevents`, `internal/hostevents`, `internal/collectors` | Machines' security events kept and judged; their collection on the machine; what each machine's collector last said |
| `internal/bridge` | Alert groups to people (cards, acknowledgements, silences, escalation, the Feishu budget, readiness, the healthchecks.io ping), the healing rules (jobs, webhooks, GitHub workflows), and what agents read and write (an alert's evidence and response record, notes, change events, untrusted text cleaned) |
| `internal/feishu`, `internal/notify`, `internal/telegram`, `internal/slack` | The Feishu app (cards, the long connection, buzz); Pushover, Bark and the group's custom bot; what acting on alerts in Telegram and Slack needs of their APIs |
| `internal/monitor`, `internal/monitors` | Monitors: their types, compiled to probe targets, and Beacon's judgement of the results; what REST and MCP do with them |
| `internal/watch` | What Beacon judges besides the monitors: a probe location that has stopped reporting (`ProbeLocationDown`), a machine whose collector has (`MachineDown`) and a resource about to expire (`ResourceExpiring`). No rule in `deploy/rules` judges them. Where vmalert still runs the rules for them from rc.66 or earlier, each is one alert |
| `internal/channels`, `internal/mail` | Notification channels with their tests and lasting queue; Beacon's own email, sent through an owner's mail server |
| `internal/api`, `internal/mcpserver` | REST (`openapi.yaml`) and MCP, both calling the same methods, for whoever a credential resolves to: a person, a person's agent, or a token of its own |
| `internal/oauth` | Beacon as the authorization server for its own `/mcp`: the metadata, client registration and client ID metadata documents, the token and revocation endpoints; the consent page is the console's |
| `internal/webauthn`, `internal/totp` | Passkeys and security keys; time-based one-time passwords |
| `internal/status` | The public status pages: components, their state now and 90 days of history from the probes' agreement, incidents from alert groups, maintenance windows |
| `internal/overview` | The overview of the last 1, 7 or 30 days, each part only for whoever may read it |
| `internal/web`, `internal/web/link` | The React console at `/workspace` (built by `scripts/build-workspace.sh` into `static/workspace`; it calls only the REST API), the browser terminal, the OAuth consent page, the public status pages on `@openlinkos/ui` (vendored under `static/ol` with only the rules these pages use, refreshed by `scripts/update-ui.sh`; asciinema-player under `static/`), and the pages a signed link opens |
| `internal/wsconn` | WebSocket connections, server and client |
| `internal/sshgate` | The SSH channel: people's and agents' sign-in by their keys, browser terminal sessions, what is open closed when access ends, certificates for machines, relaying sessions and forwarded ports, recordings (asciicast v3) and transcripts, the tools (run, search, read, write, edit), connectors for machines behind NAT, Telnet devices, databases, jobs, pausing, echoes to the chat |
| `internal/termscreen` | A small terminal emulator that keeps the text a terminal's screen shows, from which `internal/sshgate` reads the commands entered in it |
| `internal/filecapture` | Keeps recordings private until they are written in full |
| `internal/kube` | Kubernetes clusters and the proxy at `/k8s/CLUSTER`: their sealed credentials, the check of each request, its audit, and recordings of exec and attach |
| `internal/sqlwire`, `internal/scram`, `internal/tds`, `internal/bson`, `internal/mongowire`, `internal/resp` | The wire protocols of PostgreSQL, MySQL, SQL Server, MongoDB and Redis, for the databases whose logins Beacon keeps |
| `internal/vault`, `internal/passwords`, `internal/signedhead` | The vault: items, collections, agents' grants, Send, import and export, reports; the password generator's word list and strength; the signed head that protects who may see what |
| `internal/kv`, `internal/events` | Under the store: buckets of keys and values on SQLite (and a bbolt file read once, to migrate it); event tables with a hash chain, signed checkpoints and pruning that keeps the chain verifiable |
| `internal/store` | The state on top of them: groups (with notes and agent calls), silences, accounts and one-time links, agents and their presets, tokens (hashed, with scopes, subjects, expiry, SSH keys and machines), OAuth clients and grants, machines, clusters, databases, access rules, the index of SSH sessions, command records, file transfers, jobs, change events, console sign-ins, the audit log, the drill |
| `internal/ha`, `internal/s3` | The lease a primary and a standby share on PostgreSQL; the client for S3-compatible storage |
| `internal/ctl` | The admin socket in the data directory, behind the command line's `setup`, `user`, `agent`, `token`, `enroll`, `machine`, `access`, `ssh`, `kube`, `database`, `silence`, `vault`, `config` and `drill` |
| `internal/catalog`, `internal/targets` | Locations, resources, Docker hosts and status pages; the target files and the probe protocol's types; the checks every change passes |
| `internal/configdb` | The monitors and the catalogue in the database: changes with versions, history and revert, import and export, the targets and modules the gateway serves |
| `internal/probe`, `internal/hostmetrics`, `internal/agent` | The probers for every monitor type (HTTP, TCP and ping take the Blackbox Exporter's modules), with failure reasons; host metrics from `/proc`; the agent's cycle and disk queue |
| `internal/inventory` | CDN nodes against their clusters' DNS rotations |
| `internal/config`, `internal/secrets`, `internal/i18n`, `internal/metrics`, `internal/vm`, `internal/clientip`, `internal/textdiff`, `internal/version` | Settings in the database and their encrypted secrets (`master.key`); translations; the `/metrics` writer; VictoriaMetrics queries; client addresses; diffs of changed files; build information |
| `internal/alertmanager` | Only Alertmanager's data formats, which the rule engine sends and the router speaks |
| `internal/testutil` | A bridge with fake collaborators, for the tests of the packages above it |

## Rules every part keeps

- **Secrets** live encrypted in the database under `master.key`, are write-only once saved, and are never logged or put in errors.
- **Tokens** are stored as SHA-256 hashes, with scopes and an expiry, unless whoever gave one chose no end. So are OAuth tokens, one-time link codes and console session ids. Passwords are stored as argon2id hashes.
- **Failed attempts are limited.** 20 failed attempts from one client address (an IPv6 /64) within 10 minutes block that address for the rest of those 10 minutes. Only secrets Beacon did not issue count, and a credential that already worked from the address is still checked during the lockout. The API, MCP and the console's sign-in share one count. The gateway and the SSH channel keep their own, with the same limit. 10 wrong passwords block a username for the addresses that got it wrong; other addresses can still sign in.
- **A probe's or host's token** writes only as its own subject.
- **Accounts**: people sign in only with Beacon's own accounts. An agent never does more than its owner's role allows, read afresh on every request.
- **Interfaces**: the console, scripts and agents use one REST API, and the MCP tools call the same methods. Each call's scope is checked; each write is in the audit log and echoed to the alert chat. Errors are `{"error", "code"}`, with codes that stay stable ([REST API](docs/reference/api.md)).
- **The probe protocol only grows**: fields and routes are added, never changed or removed, so probes and gateways of different versions keep working together.
- **Existing protocols**: SSH, HTTP with JSON, Prometheus queries and MCP, with no protocol or configuration language of Beacon's own.
- **No approval workflow and no model.** The pause switch and each machine's access are what limits an agent.
- **What people read is translated**: cards, toasts and chat messages are in English or Chinese. Logs, command output and API errors stay English.
