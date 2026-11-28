<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**Self-hosted operations infrastructure for people and their AI agents.**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

English | [简体中文](README.zh-CN.md) · Documentation: [beacon.openlinkos.com](https://beacon.openlinkos.com)

Beacon checks your websites and services from several places at once, the way your users reach them, and says why a check fails: DNS, connection, TLS, timeout, status code. When a service goes down, it wakes your AI agent (Claude Code, Codex, or anything that speaks MCP or HTTP) and hands it the evidence in one call: what every location sees, what changed just before, what has already been done. The agent logs in to your servers through Beacon with its own `ssh`, or with Beacon's tools for running commands and editing files, fixes what it can, has every location check again, and leaves a note on the alert. Beacon keeps the machine credentials and records the SSH sessions for replay in a browser. Your users see a status page; the people on call get a card in Feishu and, when nobody answers, a call on their phone.

People use the same console to take over an alert, set up services, plan maintenance, manage system settings and control agent access. They can connect to any enrolled machine directly in the browser's SSH terminal or from their local terminal, with every session recorded under their own account. Built-in [credential custody](docs/guide/team-credentials.md) stores encrypted passwords, API keys, SSH keys, database credentials and notes for owners, with scoped HTTPS execution and secret-read grants for agents.

> **Status: early (0.3, release candidates).** Probing, alert routing, Feishu cards and phone escalation, the SSH channel with its recordings, waking agents, evidence, probing on demand, the console and public status pages work end to end, and run the makers' own servers. Until 1.0 the configuration may change between minor versions; the [changelog](CHANGELOG.md) says what to do when it does.

## Why

AI coding agents are already good at operations work: reading logs, finding the wrong line in a configuration, restarting the right service. What keeps people from letting them do it is everything around the work.

- **The agent does not know that something broke.** Monitoring tools page people and draw dashboards. An agent hears of an outage only when someone pastes the alert into a chat, and then has to guess what the probes saw.
- **To touch a server, it needs your keys.** The usual way is to give the agent your SSH key or a root password. From then on it can reach every machine they open, from anywhere, and nothing records what it ran.
- **Afterwards, nobody can tell what happened.** The agent's commands scrolled past in a terminal nobody was watching. Reviewing them means asking the agent, which remembers nothing between sessions.

People and agents share the same operations:

- **Checked from where your users are.** A probe of under 20 MB, on any small machine, checks HTTP, TLS, TCP, container registries, Git and domain expiry, and records why each check failed. A service is down only when several locations agree, so one location's bad network wakes nobody.
- **The agent is woken with the evidence.** A signed webhook or a GitHub workflow wakes the agent you choose. One call, `get_evidence`, returns each location's result, the other alerts in the same failure domain, the deployments just before, and what people and agents have done so far.
- **Server access without handing over keys.** Agents use their own `ssh`, `scp` and `rsync` through Beacon, or its MCP tools. Beacon signs a certificate valid for five minutes for each connection, and your servers trust only Beacon. Revoke one agent, or stop them all with one switch.
- **Revisit the work.** Replay SSH sessions in the browser. Supported shell integration marks commands and exit codes in interactive sessions. The alert keeps the notes, execution reports when enabled, and recovery checks.
- **Fixed means checked again.** After a fix the agent asks every location to probe the service at once (`probe_now`) and sees their answers within a minute.
- **People stay in the loop.** A public status page for your users, a console for your team, alert cards in Feishu that can be acknowledged and silenced, and escalation to phones through Pushover when nobody answers.
- **Small, and yours.** One Go service and one probe binary, on VictoriaMetrics; a machine with 2 CPUs and 4 GB is plenty. Apache-2.0. Beacon calls no model and needs no cloud account.

## Features

- **MCP server** at `/mcp` organised into six domains (`incidents`, `monitoring`, `machines`, `status`, `identity`, `governance`) with live capability discovery (`describe_capabilities`, `GET /api/v1/capabilities`), tool `_meta` annotations, read-only `beacon://` MCP resources and templates, operational prompts (`triage_alert`, `verify_recovery`, `fleet_health`, `shift_handover`, `onboard_monitor`), and [60+ tools](docs/reference/mcp.md) covering alerts, evidence, probing on demand, SSH machines and file editing, status pages, configuration, people, agents and tokens. Claude Code and Codex sign in through the browser with MCP's OAuth 2.1. Every tool has a matching REST route under `/api/v1` and a tagged OpenAPI specification.
- **The SSH channel** on port 17002: `ssh`, `scp`, `sftp`, `rsync` and `ssh -L` to any enrolled machine, the user name naming the machine, also machines behind NAT that connect out with plain `ssh -R`.
- **Probes** (`beacon-probe`): Blackbox-compatible checks with failure reasons, host metrics and heartbeats, pushed through a queue on disk when the network is down; targets and modules come from the centre, so changing what is checked needs no redeployment.
- **Alerting** without Alertmanager: grouping, inhibition, silences and a dead man's switch inside the service; vmalert posts its alerts to Beacon as it would to Alertmanager.
- **Feishu cards** that change in place: what is wrong, since when, which locations fail and why, the agent's notes; buttons to acknowledge and silence; escalation to the Feishu app's urgent notice and to Pushover's emergency priority.
- **Waking agents**: signed webhooks and GitHub workflow dispatches for new alert groups, and `beacon-oncall`, a small harness that verifies the webhook and starts the agent program you name (wrappers for Claude Code and Codex included).
- **Public status pages** served by Beacon itself: components from the probe targets, 90 days of history, incidents from the alerts, maintenance windows, JSON, an Atom feed and badges.
- **The console** at `/workspace/` (`/console`): Overview, Operations (alerts, service monitors, status pages and planned maintenance), Infrastructure (machines with interactive browser SSH terminal, session replays, SSH keys), Identity & Custody (unified members, agents, tokens, MCP & API hub, and credential custody), and Administration (audit, changes, config history and live system settings), with instant English/Chinese switching. The site's root is public.
- **Zero local configuration files**: runtime settings, notification credentials, SSH keys, probe locations, targets, modules and status pages all live in Beacon's database, edited live through the console, REST API, MCP or CLI with optimistic version checks and instant hot-reload.

## Works with

| Agent | Connects over | Can be woken by Beacon |
|---|---|---|
| Claude Code | MCP over HTTP, its own `ssh` | Yes, with `beacon-oncall` (headless) or a GitHub workflow |
| Codex CLI | MCP over HTTP, its own `ssh` | Yes, with `beacon-oncall` |
| Any MCP client | MCP over HTTP | Yes, with a webhook |
| Bots and scripts | REST and `ssh` | Yes, with a webhook |

Beacon calls no model: what to do about an alert is the agent's decision, and every agent is welcome. See [Put an agent on call](https://beacon.openlinkos.com/guide/on-call).

## Getting started

**Try it first, in ten minutes** on the machine in front of you: Docker, one command, no domain and no certificate.

```bash
git clone https://github.com/openlinkos/beacon.git && cd beacon/deploy/try
sh up.sh
```

`up.sh` starts five containers — Beacon, VictoriaMetrics, vmalert, one probe location and a demo machine — and prints the one-time link that makes the first account. [Try it on your laptop](https://beacon.openlinkos.com/guide/quickstart) walks through the rest: connect Claude Code, break the demo service, and watch an agent repair it through the SSH channel while everything it runs is recorded.

**For production:** a Linux machine with 2 CPUs and 4 GB of memory, Docker with Compose v2, and two DNS names pointing at it.

```bash
git clone https://github.com/openlinkos/beacon.git
sudo cp -r beacon/deploy /opt/beacon && cd /opt/beacon
sudo ./install.sh        # asks for the two host names and an e-mail address for the certificates
```

`install.sh` generates the secrets, validates every file and starts Beacon, VictoriaMetrics, vmalert and Caddy. Follow [On a server](docs/self-hosting/install.md) to enrol two probes and a machine, replay a personal SSH and an Agent session, and rehearse an outage in your team’s test chat. For Feishu or Lark, arrange app approval with your organisation’s administrator before the drill.

### Connect Claude Code

```bash
docker exec beacon beacon setup    # a one-time link: open it and choose your username and password
claude mcp add --scope user --transport http beacon https://status.example.com/mcp
```

Then run `/mcp` in Claude Code and sign in through the browser: Beacon asks you to allow Claude Code as one of your agents, with what it may do and for how long, and no token is copied anywhere. Then ask, in any session: *"Is anything failing right now? Look at the evidence, check the machine, and tell me what you would do."* The agent answers from `get_evidence` and the machine itself, and everything it ran is in the console under Sessions. An agent without a browser takes a token instead: `docker exec beacon beacon agent add oncall-bot -owner alice -preset oncall`.

## Documentation

The documentation lives in [`docs/`](docs/) and is published at [beacon.openlinkos.com](https://beacon.openlinkos.com):

- [Try it on your laptop](docs/guide/quickstart.md): the whole loop in ten minutes, in Docker on your machine
- [On a server](docs/self-hosting/install.md): from a bare machine to the first probe, machine, agent and drill
- [People and their agents](docs/guide/people.md): accounts and roles, connecting Claude Code and Codex through the browser, headless agents and their tokens
- [Put an agent on call](docs/guide/on-call.md): waking an agent, the evidence, notes, the timeline, probing on demand, `beacon-oncall`
- [The SSH channel](docs/guide/machines.md): how agents reach machines without keys, recordings, machines behind NAT
- [Catalogue, targets and modules](docs/guide/monitoring.md): what is probed, from where, and how it is configured
- [Status pages](docs/guide/status-pages.md#create-a-public-page): preview and publish the services your users will see, with incidents, maintenance and badges
- [The console](docs/guide/console.md): what people see, and the links cards open
- [Feishu](docs/integrations/feishu.md): the app, the cards, the group bot
- [API](docs/reference/api.md) and [MCP tools](docs/reference/mcp.md): every route and tool, with scopes and error codes
- [Architecture](docs/about/architecture.md) and [goals](docs/about/goals.md): how it fits together, what it is for and what it leaves out
- [Changelog](CHANGELOG.md)

## How it works

```
beacon-probe (each location) ──results──▶ gateway ──▶ VictoriaMetrics ◀── vmalert (rules)
CI, Flux ──change events──▶ gateway                                          │ alerts
                                                                             ▼
people ◀── Feishu cards, phones, status page ◀── beacon (router, bridge) ──▶ agents' webhooks
agents ──▶ MCP and REST (evidence, notes, probe_now) ──▶ beacon
agents ──▶ ssh, scp, rsync (port 17002) ──▶ SSH channel ──▶ your servers (5-minute certificates, every session recorded)
```

One service, `beacon`, holds the gateway for machines, the alert router, the bridge to people and agents, the API and MCP, the console and status pages, and the SSH channel; its state is one SQLite database, with the session recordings beside it. Metrics and rules stay in VictoriaMetrics and vmalert. [Architecture](docs/about/architecture.md) has the parts.

## Security

Agents never see a machine password or host key: the SSH channel signs a short-lived certificate for every connection and the machines trust only its certificate authority. People sign in with Beacon's own accounts, their passwords kept as argon2id hashes; there is no external sign-in. An agent acts for a person and never does more than that person's role allows, checked on every request. Tokens are stored as SHA-256 hashes, carry scopes and expire; each probe and host can write only as itself. Everything an agent does is audited and echoed to the alert chat. System secrets and vaulted credentials are encrypted at rest under `master.key` and never logged. Report vulnerabilities as [SECURITY.md](SECURITY.md) describes.

## Contributing

Issues and pull requests are welcome; [CONTRIBUTING.md](CONTRIBUTING.md) explains how to build, test and propose a change, and [AGENTS.md](AGENTS.md) is the guide for AI agents working on the code.

## Licence

[Apache License 2.0](LICENSE). The LinkOS and OpenLinkOS names and marks are not covered by it.

Beacon is named after the beacon towers of the Great Wall: when a watch post saw trouble it lit a fire, the signal ran from tower to tower to the capital, and the number of fires told how serious it was.
