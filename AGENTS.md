# AGENTS.md

Instructions for AI coding agents working in this repository. `CLAUDE.md` is a symlink to this file; edit `AGENTS.md` only.

## Project

Beacon · 烽火 (`beacon` and `beacon-probe`) is self-hosted operations infrastructure for people and their AI agents. People can run the work themselves, delegate within their authority and review what happened. **Monitoring** checks from where users are, routes alerts to people and agents, and exposes evidence and public status pages. **SSH access** lets people use their own identities (in the browser terminal or their local `ssh`) and agents reach machines without holding machine passwords or keys, and Kubernetes clusters with `kubectl` without holding the cluster's credential. **Identity, audit and credential custody** connect accounts, scoped agents, SSH, REST, MCP, encrypted secrets and the console. Go; metrics and rules live in VictoriaMetrics and vmalert. All runtime settings and secrets live encrypted in Beacon's own database.

**Read [docs/about/goals.md](docs/about/goals.md) before you plan a change**, and say which goal it serves. The goals rank what matters when they pull apart, and list what Beacon will not do.

## Architecture

```
beacon-probe agent ──push (text format, gzip)──▶ gateway ──▶ VictoriaMetrics ◀── vmalert (rules)
  ▲ targets, modules, settings ◀── gateway                                          │ alerts (Alertmanager API v2)
                                                                                    ▼
people ◀── Feishu cards, Pushover ◀── bridge ◀── router (group, inhibit, silence) ◀── gateway ◀── CI, Flux (change events)
agents ◀── webhook, workflow dispatch ◀── bridge (a new alert wakes them)
agents ──▶ REST /api/v1, MCP /mcp ──▶ bridge (evidence, timeline, notes), store, SSH channel
agents ──▶ ssh, scp, sftp, rsync (port 17002) ──▶ SSH channel ──▶ machines (5-minute certificates; every session recorded)
people, agents ──▶ kubectl (/k8s/CLUSTER, port 17001) ──▶ Kubernetes proxy ──▶ clusters (credentials Beacon keeps; every request audited, exec recorded)
```

One process, `beacon serve`, holds the gateway (port 17006), the router, the bridge, the API, MCP and the Kubernetes proxy (port 17001) and the SSH channel (port 17002). State is one SQLite database (`beacon.db`, buckets of keys and values plus event tables; an older bbolt `status.db` is migrated into it on the first start); recordings of SSH sessions are files beside it. Ports 17001 and 17002 are for people and agents, 17006 for machines.

| Package | What it is |
| --- | --- |
| `cmd/beacon` | The service and its CLI: `serve`, `config`, `setup`, `user`, `agent`, `token`, `enroll`, `machine`, `ssh`, `kube`, `database`, `silence`, `audit`, `storage`, `drill`, `healthcheck`. Wires everything and hot-reloads database settings on change |
| `cmd/beacon-probe` | The probe agent: `agent` (push mode), `serve` (pull, like the Blackbox Exporter), `check`, `run` |
| `cmd/beacon-oncall`, `internal/oncall` | The reference harness on the agent's machine: checks a hook's signature, starts the agent program named on its command line with the payload on stdin; `contrib/oncall` has the wrappers and the unit |
| `internal/probenow` | Probing on demand: the board of requests the gateway's long-poll serves and `probe_now` waits on |
| `internal/gateway` | The machines' door: token scopes, labels from the catalogue, write/import proxy to VictoriaMetrics, targets/modules/settings for probes, alerts from the rule engine, change events from CI and Flux, read proxy for `metrics:read` |
| `internal/router` | Alertmanager's job: grouping, `group_wait`/`group_interval`, `resolve_timeout`, inhibition, silences, Watchdog; groups survive restarts |
| `internal/bridge` | Alert groups to people: cards, acknowledgements, silences, escalation, budget, readiness and the healthchecks.io ping; and to agents: hooks that wake them (`agents.go`), evidence, notes and change events, untrusted text cleaned (`untrusted.go`); the timeline of any window, machine, actor, agent run or alert from every record, read as each reader may see it, of which an alert's timeline is a view (`timeline.go`), and the record and audit proof of its export (`export.go`) |
| `internal/feishu`, `internal/notify`, `internal/telegram`, `internal/slack` | The Feishu app (cards, long connection, buzz); Pushover, Bark and the group bot; the parts of Telegram's Bot API and of Slack's Web API and Socket Mode that alerts acted on in the chat need: messages with buttons, changed once someone acts, and the presses, by long polling and over a WebSocket of `internal/wsconn` |
| `internal/api`, `internal/mcpserver` | REST (`openapi.yaml`, with the browser terminal's and live sessions' WebSockets) and MCP, both calling the same bridge and SSH channel methods, for whoever a credential resolves to (`store.Principal`); the agent run and its reason from `X-Beacon-Run` and `X-Beacon-Reason` or MCP arguments; the incident bundle of a timeline (`bundle.go`) |
| `internal/oauth` | Beacon as the authorization server for its own `/mcp` (MCP's OAuth): the metadata, client registration and client ID metadata documents, the token and revocation endpoints; the consent page is the console's |
| `internal/webauthn` | Passkeys and security keys for people's sign-in: the options for the browser and the checks of its registrations and assertions, with a CBOR decoder and COSE keys of its own; `internal/testutil/softkey` is the software authenticator its tests use |
| `internal/status` | The public status pages: components, state and 90-day history from the probes' agreement, incidents from alert groups, maintenance windows |
| `internal/web`, `internal/web/link` | Serves the React console (`/workspace/`, sources in `frontend/src`, one module per area under `frontend/src/areas`), which calls only the REST API with its session cookie; the public status pages and badges, the alert and session pages a signed share link opens, and the OAuth consent page, the only server-rendered pages (any other `/console` address opens the console's page). Pages are named after what they manage, never "X & Y"; no tabs holding different kinds of things |
| `internal/sshgate` | The bastion: personal and agent SSH sign-in by key, the menu of machines, interactive browser sessions, access rules (who may use which machine, as which account) checked on every shell, command, SFTP operation, scp, rsync and forwarded port, what is open closed when access ends (Recheck), certificates for machines, relaying, recordings (asciicast v3), transcripts, command records and file transfers, live watch, sharing (people join to watch or type, never beyond their own access) and termination, jobs on many machines, the tools (run, search, read, write, edit, files), pausing, echoes to the chat; each command's output read from its transcript or recording (`output.go`), what each file written was and became, with a diff (`filechange.go`), the agent run from `BEACON_RUN` (`run.go`); Telnet devices, for people in the browser terminal only, with passwords kept out of the record (`telnet.go`) |
| `internal/kube` | Kubernetes clusters and the proxy at `/k8s/CLUSTER`: each cluster's credential (a token, or a client certificate and key) sealed with the master key and never answered; kubectl's requests forwarded with it after a Beacon token, `kubernetes:access` and an access rule that selects the cluster, the caller's Authorization and Impersonate-* stripped, impersonation optional; watches streamed; exec and attach relayed frame by frame over WebSocket and recorded as sessions of the bastion, port-forward by its metadata; each request audited with a write's body, Secrets' values redacted; kubeconfigs, imported (no plugins) and written; Check. The console comes in by `ServeConsole` (the API's `/api/v1/kubernetes/clusters/NAME/proxy/…`, a person's console session with its CSRF secret), after which every request takes kubectl's way |
| `internal/sqlwire`, `internal/scram`, `internal/tds`, `internal/bson`, `internal/mongowire`, `internal/resp` | The wire protocols of PostgreSQL, MySQL, SQL Server, MongoDB and Redis, by hand with the standard library, for the databases whose logins Beacon keeps (sshgate's `databases.go`): signing in with a kept login (over TLS as the database says) and running one statement or command as data, and answering a person's or an agent's own client without a password before the two connections are relayed; `scram`, `tds`, `bson`, `mongowire` and `resp` are shared with the probe, which links only what its probers use |
| `internal/kv`, `internal/events` | Under the store: buckets of keys and values on SQLite (a bbolt file is read only to migrate it); event tables with a hash chain, signed checkpoints and pruning |
| `internal/store` | On `kv` and `events`: alert groups (with notes and agent calls), silences, accounts (argon2id, two-factor, passkeys, remembered devices) and one-time links, user groups, agents and their presets, the principals every request resolves to, tokens (SHA-256, scopes, subjects, expiry, SSH keys), OAuth clients and grants, machines with their groups, labels and accounts, Kubernetes clusters (their credentials sealed by `kube`), access rules (selecting machines and clusters) and their one-time moves, the index of SSH sessions, command records, file transfers and jobs, change events, the audit and sign-in logs, drill; the agent run and its reason on what a call produced (`run.go`) |
| `internal/ctl` | The admin socket in the data directory, behind the CLI's `setup`, `user`, `agent`, `token`, `enroll`, `machine`, `access`, `ssh`, `kube`, `database`, `vault`, `config` and `drill` |
| `internal/monitor`, `internal/monitors`, `internal/channels` | Monitors (HTTP, TCP, ping, DNS, push, databases, brokers, mail, gRPC, Docker, SNMP, RADIUS, game servers, registry, git, RDAP, groups) with their schedule, retries, locations, tags and channels, compiled to probe targets and judged by Beacon itself (down when a quorum of locations fails beyond the retries, reminders, pause, maintenance, upside-down); what REST and MCP do with them; notification channels of 58 kinds with tests and a lasting queue, and the buttons of Telegram and Slack channels whose actions from the chat are on, whose presses the leading instance receives (`actions.go`) and the bridge answers for the people on call (`chat_actions.go`) |
| `internal/catalog`, `internal/targets` | Locations and resources; probe target files and the probe protocol types (`Group`, `Settings`); the checks every change passes |
| `internal/configdb` | The configuration in the database (locations, monitors, status pages): changes with versions, history and revert, import and export (`monitors/*.yaml`), the state the gateway reads |
| `internal/inventory` | CDN nodes against their clusters' DNS rotations |
| `internal/probe`, `internal/hostmetrics`, `internal/agent` | Probers (HTTP with keywords, JSON queries, proxies and OAuth 2, TCP, ICMP ping, DNS, registry, git, rdap; PostgreSQL, MySQL, SQL Server, MongoDB, Redis, MQTT, RabbitMQ, Kafka, SMTP, gRPC health, Docker, SNMP, RADIUS and game servers, each spoken by hand with the standard library) with failure reasons; host metrics from /proc; the agent's cycle and disk queue |
| `internal/vault` | The password vault: items (logins, notes, cards, identities, SSH keys, API credentials) in personal vaults and collections, folders, agents' use and read grants under a signed head, trash, generator, TOTP, browser-encrypted Send, Bitwarden-compatible import and export, health reports |
| `internal/config`, `internal/secrets`, `internal/totp`, `internal/i18n`, `internal/metrics`, `internal/vm`, `internal/clientip`, `internal/textdiff`, `internal/version` | Database-backed runtime settings and encrypted system secrets; the master key (`master.key`) and its sealing; time-based one-time passwords; translations (parts by area: `zh.go` shared, `zh_monitoring.go`, `zh_access.go`, `zh_vault.go`, `zh_platform.go`); the `/metrics` writer; VictoriaMetrics queries; client addresses; unified diffs of the files people and agents change; build info |
| `internal/alertmanager` | Only Alertmanager's data formats, which the router and the rule engine still speak |

The catalogue and the monitors (`catalog/*.yaml`, `monitors/*.yaml`, as `beacon config export` writes them and `deploy/` ships them) are described in `docs/guide/monitoring.md`.

## Commands

```bash
sh scripts/build-workspace.sh  # build the React workspace bundle into internal/web/static/workspace
go test ./...                  # unit tests; CI also runs -race and Windows
golangci-lint run ./...        # also with GOOS=linux: some files are Unix-only
pnpm --dir docs build          # verify bilingual docs, reference parity and links
```

## Rules

- **Use English** for code, comments, logs, CLI output, scripts and commit messages. British spelling, as in the docs.
- **What people read goes through `internal/i18n`**: card text, console labels, toasts and chat messages are English format strings passed to `i18n.T` or `(*Bridge).t`, with the Chinese in `internal/i18n/zh.go`, keyed by that string. `TestCatalogue` fails on a missing or unused translation, and `TestNoChinese` on Chinese anywhere outside the catalogue and `docs/zh/`. Logs, CLI output and API errors stay English.
- **API errors** are `{"error", "code"}`; codes are stable and listed in `internal/api/openapi.yaml`, which `TestOpenAPIInStep` keeps in step with the routes. Offer new programmatic operations through both REST and MCP, with the same implementation and scope checks. Record writes in audit and echo them to the alert chat. Interactive account and team credential custody forms require the person to sign in.
- **Database-backed settings and secrets**: Beacon uses no local `config.yaml` file. All runtime settings, notification credentials, SSH channel keys and vault items live encrypted in Beacon's database under `<data-dir>/master.key` and hot-reload on save. Secret values never appear in logs, errors, tool results or audit details.
- **Security first**: tokens, OAuth tokens, one-time link codes and session ids are stored as SHA-256 only, passwords as argon2id; tokens have scopes and an expiry; an agent never does more than its owner's role allows, read afresh on every request; people sign in only with Beacon's own accounts; a probe or host token writes only as its own subject, and an expired machine cannot write; the rule engine's alerts need the rules token or `alerts:send`; `/metrics` answers direct connections only; only the on-call people may act on cards. Do not weaken a check to make a test pass.
- **The probe protocol** (`/api/v1/targets`, `/modules`, `/agent`, `/import/prometheus`) is shared by agents and gateways of different versions: add fields and routes, do not change or remove them, and keep agents working against an older gateway.
- **Probe agents stay small**: they run on CDN edge nodes with little memory to spare (about 15 MB resident today, 64 MB hard limit in deployments). No new dependencies in `cmd/beacon-probe` without measuring.
- **Close to how agents work**: offer what agents already know (SSH, the shell, HTTP with JSON, Prometheus queries, MCP) rather than a protocol or configuration language of our own. MCP tools take the names and behaviour of agents' own tools (run a command, read a file, edit a file); results are clean and structured, without terminal control codes, and long ones are cut with a way to fetch the rest.
- **No approval workflows, no policies**: Beacon records and shows what agents do; deciding what to run is the agent's job, done by its own harness. Do not add approval gates, command filters, session locks or other controls on what is done; the brakes are the pause switch, ending sessions and coarse reach (access rules: who may use which machines and clusters), and none waits for a person. The strength is the record. Beacon calls no model.
- **Public repository, no internal information**: name machines by location and network, never by internal host names, vendors or real addresses; examples use `example.com`. No deployment state (how many machines or locations, which accounts exist, what is switched on), no business plans, prices or customer names. Such things live in the makers' private repositories.
- **Ask before adding dependencies**; keep `go.mod` tidy.
- **Docs**: English in `README.md` and `docs/`, Chinese in `README.zh-CN.md` and `docs/zh/`, section for section. Change both together. Record user-facing changes in `CHANGELOG.md`.

## Where it stands

`v0.3.0-rc.59` is the latest candidate. Beacon is infrastructure for people and their agents: a channel, credential custody and a record complete enough to reconstruct what happened (`docs/guide/reconstruct.md`), with no approval gates or command filters. It is three products on one identity and one record, each held to the best open-source product in its field ([the goals](docs/about/goals.md)):

- **Monitoring** (Uptime Kuma): monitors of every common type (web, a real browser with screenshots as evidence, network, databases, brokers, mail, gRPC, Docker) judged by Beacon from several locations, heartbeat bars, uptime and response-time history, 58 kinds of notification channel with tests (in Telegram and Slack with buttons the people on call press, as on Feishu's cards), status pages edited in place (push monitors and groups among their components, from Beacon's own verdict), maintenance schedules and badges.
- **The bastion** (JumpServer): machine groups, labels and accounts (with templates, and discovered from the machine), each machine's and account's connectivity checked on a schedule with its history, actions on many machines at once, access rules, the web terminal with tabs and a file manager (one session a visit, directories archived), live sessions to watch, share and end, command records with their output, file transfers with their diffs, jobs, the SSH menu, connection tokens for people's own clients and Ansible through the channel; Telnet devices, Kubernetes clusters (pods' files too) and databases (PostgreSQL, MySQL, SQL Server, MongoDB, Redis) whose credentials Beacon keeps and uses for people and agents.
- **The vault** (Vaultwarden): six item types with attachments, personal vaults and shared collections (nested by name) with permissions, actions on many items at once, an archive, TOTP, the generator, Send, emergency access, import and export, reports, passkeys kept in logins and made and signed by Beacon, and a browser extension that fills logins, answers passkey requests and reads TOTP secrets from QR codes; agents' use and read grants.

One REST API serves the console, scripts and agents; MCP has 28 tools named after what agents already do. People sign in with two-factor codes; every sign-in is logged. What remains, in order:

1. **Real delivery and handover** (goals 1 and 4). Rehearse an outage end to end on the reference deployment with real chat and phone recipients, a failed agent run and a handover to the next shift's account.
2. **The extension and clients** (goal 3). Publish the browser extension to the stores and ship its build with releases; Bitwarden-compatible mobile and desktop clients are not planned.
3. **In-chat actions** in more chats (goal 10). Feishu, Telegram and Slack have them; next are the chats that deliver a press without a public address, and the trial of Telegram's and Slack's with a real bot and app.

## Git

- Conventional Commits in English: `<type>(<scope>): <summary>`, types `feat | fix | docs | refactor | test | perf | build | ci | chore`.
- Run the tests and the linter before committing. Do not add attribution trailers such as `Co-Authored-By`.
- Releases: tag `vX.Y.Z-rc.N` first (the release workflow builds, signs and verifies), test it, then tag `vX.Y.Z`. Move the `CHANGELOG.md` entries from Unreleased to the version.
