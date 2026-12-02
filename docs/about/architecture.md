# Architecture

This page says which part of Beacon does what. When an alert does not arrive, or an agent cannot reach a machine, it tells you where to look. It is for people who run Beacon, and for contributors.

It answers, in the order things happen:

- what runs where;
- where state lives;
- the path an alert takes from a probe to people and agents;
- the path an agent takes to the evidence and to a machine;
- where the configuration lives;
- which package holds which part;
- the rules every part keeps.

[Goals](goals.md) says why Beacon is built this way. `AGENTS.md` in the repository has the rules for changing the code.

## The whole picture

```
beacon-probe agent ──push (text format, gzip)──▶ gateway ──▶ VictoriaMetrics ◀── vmalert (rules)
  ▲ targets, modules, settings ◀── gateway                                          │ alerts (Alertmanager API v2)
                                                                                    ▼
people ◀── Feishu cards, Pushover ◀── bridge ◀── router (group, inhibit, silence) ◀── gateway ◀── CI, Flux (change events)
agents ◀── webhook, workflow dispatch ◀── bridge (a new alert wakes them)
agents ──▶ REST /api/v1, MCP /mcp ──▶ bridge (evidence, timeline, notes), store, SSH channel
agents ──▶ ssh, scp, sftp, rsync (port 17002) ──▶ SSH channel ──▶ machines (5-minute certificates; every session recorded)
```

Read it as three flows:

- **Results go up.** Each probe pushes to the gateway, which writes to VictoriaMetrics and hands every result to Beacon's own judgement of the monitors.
- **Alerts come back.** Beacon judges each monitor and posts what fires to the router, as vmalert does for the other rules through the gateway. The router groups it, and the bridge tells people, the notification channels and agents.
- **Agents come in**: over REST and MCP for the evidence and the notes, and over the SSH channel to the machines.

## What runs where

Three binaries, all in Go without cgo:

| Binary | Where it runs | What it does |
| --- | --- | --- |
| `beacon` | The centre (the machine Beacon runs on), beside VictoriaMetrics and vmalert | The service (`serve`) and its command line: `config`, `setup`, `user`, `agent`, `token`, `enroll`, `machine`, `access`, `ssh`, `silence`, `vault`, `audit`, `storage`, `drill`, `healthcheck`, `version` |
| `beacon-probe` | Each probe location: an edge node, a small VPS where users are | `agent` pushes results to the gateway; `serve` answers scrapes like the Blackbox Exporter; `check` validates a module file; `run` probes once |
| `beacon-oncall` | The machine where an agent runs | The reference harness: checks a hook's signature and starts the agent program you name, with the payload on its standard input |

The reference deployment (`deploy/`) is four containers on the centre:

| Container | Memory limit |
| --- | --- |
| Beacon | 256 MB |
| VictoriaMetrics | 1 GB |
| vmalert | 256 MB |
| Caddy, in front for TLS | 128 MB |

The whole installation uses about 200 MB when idle. Each probe machine runs one `beacon-probe`, about 15 to 20 MB resident, under a systemd limit of 64 MB.

## One process, three ports

`beacon serve` is one process. It holds the gateway, the router, the bridge, the REST API, the MCP server, the console and the public pages, and the SSH channel. It listens on three ports:

| Port | For | What answers |
| --- | --- | --- |
| 17001 | People and agents | The REST API (`/api/v1`), MCP (`/mcp`) and its OAuth (`/.well-known/…`, `/oauth/…`), the public pages (`/`, `/status`), the console (`/workspace`), the pages a signed link opens without an account (`/console/alerts/{id}`, `/console/sessions/{id}`; signed in, the console's own), `/healthz`, `/livez`, `/readyz`, `/metrics` (direct connections only) and the drill target |
| 17002 | Agents, and machines behind NAT | The SSH channel: plain SSH, published directly rather than through the HTTP proxy |
| 17006 | Machines | The gateway: probes, hosts, heartbeats, the rule engine's alerts, change events, metric queries |

In the reference deployment, Caddy serves 17001 as `https://status.example.com` and 17006 as `https://metrics.example.com`. 17002 is published as it is.

## Where state lives

- **One SQLite database**, `beacon.db` in the data directory (`-data-dir`, `/var/lib/beacon`). It is written in WAL mode, so beside it are its `-wal` and `-shm` files. With `-storage postgres`, PostgreSQL holds the same instead ([Run on PostgreSQL](../self-hosting/postgres.md)). A centre that ran an earlier version moves its bbolt file, `status.db`, into it on the first start, and keeps the old file as `status.db.pre-sql`. The database holds:
  - as keys and values, in the buckets they always had: alert groups with their notes and agent calls, silences, people's accounts (passwords as argon2id hashes), their agents, tokens and OAuth sign-ins (as SHA-256 hashes), machines, the index of SSH sessions, change events, the monitors and the catalogue with their history, the system settings with their secrets and the SSH channel's keys (encrypted), the vault, and the console's sign-ins;
  - the audit log: an event table with a hash chain and signed checkpoints.
- **`master.key`** beside it, made on the first start (mode 0600): the key the settings' secrets, the SSH channel's keys and the vault are encrypted under. Back it up with the database.
- **Recordings** of SSH sessions, as files beside it under `recordings/YYYY/MM/DD/` (or in an S3-compatible bucket, with `ssh.recordings: s3`), kept for `ssh.keep` (180 days by default).
- **The admin socket**, `ctl.sock` in the same directory, mode 0600. The command line reaches the running service through it, so `setup`, `user`, `agent`, `token`, `enroll`, `machine`, `access`, `ssh`, `silence`, `vault`, `config` and `drill` need no network and no token. Only the service's own user and root may connect. Machines' tokens are made there, and so is the setup link that makes the first account.
- **Metrics and rules are not Beacon's**: VictoriaMetrics stores and queries the probes' results (400 days in the reference deployment), and vmalert evaluates the rules other than the monitors'. Beacon keeps each monitor's state, latest checks, events and uptime counters itself.

## An alert's path

From a service breaking to people and agents hearing of it, with the reference rules and the default settings:

1. **Probes push.** Every minute, `beacon-probe agent` probes the targets the gateway handed it. It pushes the samples in the Prometheus text format, and keeps a queue on disk for when the network is down. Its token names its location. The gateway labels everything it writes with the location, region, network and host from the catalogue, and with `job="probe"`, the kind of its token. So a probe cannot speak for another, a host or a heartbeat cannot pass for a probe, and a location whose machine has expired cannot write at all (`location.inactive`).
2. **Beacon decides.** It judges every monitor as results arrive, and again every 10 seconds.
   - A location counts as failing a monitor once it has failed more times in a row than the monitor's retries.
   - The monitor is down when at least two locations fail it, and they are at least half of those reporting (or the only one reporting).
   - `ServiceDown` fires at once, and goes to the router as the rule engine's alerts do. Delivery also depends on probe cadence and the alert route. vmalert still evaluates the other rules and posts what fires to the gateway's `POST /api/v2/alerts` with the rules token.
3. **The router groups.** It does Alertmanager's job inside Beacon:
   - Alerts are grouped by `alertname` and `service`, unless a route says otherwise.
   - A new group waits `group_wait` (30 seconds) for more alerts before it is sent. It is then updated at most every `group_interval` (2 minutes).
   - Inhibition and silences mute what they match.
   - An alert fires until the `endsAt` the rule engine gives it. vmalert sets `endsAt` in the past when the alert resolves. An alert sent without `endsAt` resolves `resolve_timeout` (5 minutes) after it was last sent.
   - Groups survive restarts.
   - The alert named `Watchdog`, always firing, proves the pipeline works and is never shown.
4. **The bridge tells people.** A new group becomes a card in the alert chat, through the Feishu app.
   - A critical one nobody acknowledges is buzzed in the Feishu app after 10 minutes, and sent to Pushover's emergency priority after 15. An acknowledgement holds escalation for `ack_ttl` (4 hours).
   - `info` alerts go to the chat's custom bot, which costs no API calls. Above 70% of the app's monthly budget, only critical alerts use the app.
   - While the Watchdog keeps arriving and alerts can be delivered, the bridge pings healthchecks.io every minute. When the centre or any part of the pipeline stops, the pings stop, and healthchecks.io raises the alarm from outside.
5. **The bridge wakes agents.** The hooks in the settings (a signed webhook, or a GitHub workflow dispatch) are called once when a group is first notified. They are called again when it resolves, if the hook asks for that (`resolved`, 1 minute later by default). The calls run beside delivery, which never waits for them. They are tried again after 5 seconds, 20 seconds, 1 minute and 3 minutes.

## An agent's path

An agent acts for a person, its owner. It never does more than its owner's role allows, read afresh on every request. Woken by a hook or asked by a person, it signs in once: through the browser with MCP's OAuth, or with a token. That identity opens every door:

- **REST and MCP** call the same bridge methods. `add_note`, `ack_alert` and `silence_alert` write, and every write is in the audit log and echoed to the alert chat. `get_alert` gathers in one answer, over a window that opens 30 minutes before the alert started:
  - each location's result and reason (from VictoriaMetrics);
  - the other alerts in the same failure domain;
  - the change events just before;
  - what people and agents have done.
- **Probing on demand.** `probe_now` puts a request on a board in memory. Every probe long-polls the board through the gateway, up to 55 seconds a poll. The locations that probe the target do so at once, push the samples as in their cycle, and post their answers. The call returns them within its wait: 45 seconds by default, at most 90.
- **Machines** are reached through the SSH channel (next section).
- **Its credentials** look after themselves. A token renews itself before it expires (`POST /api/v1/tokens/{name}/renew`, at most once a day). An OAuth client refreshes its own access token. So nobody has to hand an agent a long-lived one.

Text that comes from outside Beacon (labels, probed services' answers, change events, what machines print) is cleaned of control and invisible characters, and cut when long. Every answer that carries such text names it in an `untrusted` object.

## Reaching a machine

An agent signs in to the SSH channel with its own key, registered with Beacon. The user name it gives is the machine it wants. The channel then:

1. checks that the agent may use `machines:ssh` and reaches that machine;
2. connects to the machine with its pinned host key;
3. presents a certificate it signed for that one connection.

The certificate:

- is valid for five minutes;
- is for the machine's account (`beacon` by default);
- has a key ID that names the connection, the agent and the way in (`beacon 20261101-091724-aa8bba for alice / claude-code via ssh`);
- is limited to `ssh.source_addresses` when that is set.

The machine trusts only Beacon's certificate authority. The agent's `ssh`, `scp`, `sftp`, `rsync` and `ssh -L` go through unchanged. The MCP tools (`run_command`, `read_file`, `write_file`, `edit_file`, `search_files`) take the same path.

Every session is recorded as asciicast v3 for replay, and nothing passes unrecorded. An interactive shell is broken down into its commands and their exit statuses, through shell-integration marks, as a guide; the recording keeps what passed. The alert chat hears what ran.

`beacon ssh pause` closes every session at once, and refuses new ones until `ssh resume`. When one agent's access ends, what that agent has open closes at once. Access ends when a credential is revoked or expires, the agent is deleted or narrowed, or its owner is disabled or demoted.

A machine Beacon cannot reach connects out with plain `ssh -R` and a key registered for it. Beacon reaches its sshd back through that connection.

## Configuration

- **Startup flags** name only what the process needs before it opens its database: the data directory, the three listeners and the storage driver (`beacon serve -h`).
- **System settings** name everything else: the public address, VictoriaMetrics, the chat and phones, hooks, routing and escalation, the SSH channel. They live in the database, their secrets encrypted under `master.key` and never shown again. They are changed in the console's **Settings**, or with `GET` and `PATCH /api/v1/settings/{section}` (and `PUT /api/v1/settings`), checked before they are saved, and applied at once, without a restart ([System settings](../reference/config.md)).
- **What Beacon monitors** lives in the database: the monitors and the catalogue (probe locations, expiring resources, status pages). Monitors compile to the targets and modules the probes read. It is changed in the console, through the API, MCP and the command line. Every change is checked as the files always were, and takes effect at once. Each change is a version, with who made it and the values before and after, and can be reverted. The latest 10,000 changes are kept.
- **Files are for import and export.** `beacon config import DIR` imports a directory as one change (the reference deployment's `install.sh` does so once, at installation), and `config export DIR` writes the monitors and the catalogue back as files.

## Packages

| Package | What it is |
| --- | --- |
| `cmd/beacon` | The service and its command line; wires everything, and applies changed settings from the database without a restart |
| `cmd/beacon-probe` | The probe agent: `agent` (push mode), `serve` (pull mode, like the Blackbox Exporter), `check`, `run` |
| `cmd/beacon-oncall`, `internal/oncall` | The reference harness on the agent's machine: checks a hook's signature and starts the program named on its command line with the payload on standard input; `contrib/oncall` has the wrappers for Claude Code and Codex, the prompt and a systemd unit |
| `internal/server` | The routes on port 17001: health and readiness, `/metrics` for direct connections, Feishu's HTTP callbacks, the drill target, the REST API, MCP and the pages |
| `internal/gateway` | The machines' door: token scopes, labels from the catalogue, the write and import proxy to VictoriaMetrics, targets, modules and settings for probes, alerts from the rule engine, change events from CI and Flux, the read proxy for `metrics:read` |
| `internal/probenow` | Probing on demand: the board of requests that the gateway's long-poll serves and `probe_now` waits on |
| `internal/router` | Alertmanager's job: grouping, `group_wait` and `group_interval`, `resolve_timeout`, inhibition, silences and the Watchdog; groups survive restarts |
| `internal/bridge` | Alert groups to people (cards, acknowledgements, silences, escalation, the Feishu budget, readiness, the healthchecks.io ping) and to agents (the hooks that wake them, evidence, timeline, notes, change events, untrusted text cleaned) |
| `internal/feishu`, `internal/notify` | The Feishu app (cards, the long connection, buzz); Pushover, Bark and the group's custom bot |
| `internal/api`, `internal/mcpserver` | REST (`openapi.yaml`) and MCP, both calling the same bridge and SSH channel methods, for whoever a credential resolves to: a person, a person's agent, or a token of its own |
| `internal/oauth` | Beacon as the authorization server for its own `/mcp`: the metadata, client registration and client ID metadata documents, the token and revocation endpoints; the consent page is the console's |
| `internal/status` | The public status pages: components, their state now and 90 days of history from the probes' agreement, incidents from alert groups, maintenance windows |
| `internal/web`, `internal/web/link` | The React console at `/workspace` (built by `scripts/build-workspace.sh` into `static/workspace`; it calls only the REST API), the browser terminal, the OAuth consent page, the public status pages on `@openlinkos/ui` (vendored under `static/ol`, refreshed by `scripts/update-ui.sh`; asciinema-player under `static/`), and the pages a signed link opens |
| `internal/sshgate` | The SSH channel: people's and agents' sign-in by their keys, browser terminal sessions, what is open closed when access ends, certificates for machines, relaying sessions and forwarded ports, recordings (asciicast v3) and transcripts, the tools (run, search, read, write, edit), connectors for machines behind NAT, pausing, echoes to the chat |
| `internal/kv`, `internal/events` | Under the store: buckets of keys and values on SQLite (and a bbolt file read once, to migrate it); event tables with a hash chain, signed checkpoints and pruning that keeps the chain verifiable |
| `internal/store` | The state on top of them: groups (with notes and agent calls), silences, accounts and one-time links, agents and their presets, tokens (hashed, with scopes, subjects, expiry, SSH keys and machines), OAuth clients and grants, machines, the index of SSH sessions, change events, console sign-ins, the audit log, the drill |
| `internal/ctl` | The admin socket in the data directory, behind the command line's `setup`, `user`, `agent`, `token`, `enroll`, `machine`, `ssh`, `silence`, `config` and `drill` |
| `internal/catalog`, `internal/targets` | Locations, heartbeats, resources and status pages; the target files and the probe protocol's types; the checks every change passes |
| `internal/configdb` | The monitors and the catalogue in the database: changes with versions, history and revert, import and export, the targets and modules the gateway serves |
| `internal/probe`, `internal/hostmetrics`, `internal/agent` | The probers (Blackbox-compatible, plus container registries, Git over HTTP and RDAP) with failure reasons; host metrics from `/proc`; the agent's cycle and disk queue |
| `internal/inventory` | CDN nodes against their clusters' DNS rotations |
| `internal/config`, `internal/secrets`, `internal/i18n`, `internal/metrics`, `internal/vm`, `internal/clientip`, `internal/version` | Settings in the database and their encrypted secrets (`master.key`); translations; the `/metrics` writer; VictoriaMetrics queries; client addresses; build information |
| `internal/alertmanager` | Only Alertmanager's data formats, which the rule engine sends and the router speaks |
| `internal/testutil` | A bridge with fake collaborators, for the tests of the packages above it |

## Rules every part keeps

- **Secrets live encrypted in the database** under `master.key`, are write-only once saved, and are never logged or put in errors.
- **Tokens are stored as SHA-256 hashes**, with scopes and an expiry. So are OAuth tokens, one-time link codes and console session ids. Passwords are stored as argon2id hashes.
- **Failed attempts are limited.** 20 failed attempts from one client address (an IPv6 /64) within 10 minutes block that address for the rest of those 10 minutes. Only secrets Beacon did not issue count, and a credential that already worked from the address is still checked during the lockout. The API, MCP and the console's sign-in share one count. The gateway and the SSH channel keep their own, with the same limit. 10 wrong passwords block a username for the addresses that got it wrong. Other addresses, the person's own among them, can still sign in.
- **A probe's or host's token writes only as its own subject.**
- **People sign in only with Beacon's own accounts, and an agent never does more than its owner's role allows**, read afresh on every request.
- **Every operation is both a REST route and an MCP tool**, through the same method, with a scope check, an audit entry and an echo to the alert chat. Errors are `{"error", "code"}`, with codes that stay stable ([REST API](../reference/api.md)).
- **The probe protocol only grows**: fields and routes are added, never changed or removed, so probes and gateways of different versions keep working together.
- **Close to how agents work**: SSH, the shell, HTTP with JSON, Prometheus queries and MCP, rather than a protocol or configuration language of Beacon's own.
- **No approval workflow and no model**: Beacon records and shows what agents do. Deciding is the agent's, and the pause switch and each machine's access are the only brakes.
- **What people read is translated**: cards, toasts and chat messages are in English or Chinese. Logs, command output and API errors stay English.
