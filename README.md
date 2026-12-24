<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**Open-source, agent-native SRE infrastructure (Agent SRE Infra)**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

English | [简体中文](README.zh-CN.md) | [Documentation](https://beacon.openlinkos.com)

Your team and its agents look after the same production systems. Beacon grants each person and each agent access to the machines and credentials they need, so keys never have to be passed around the team, and every action can be replayed.

Beacon puts what this takes into one system on your own server: monitoring and alerts, self-healing, a bastion and a vault.

![A replay: the terminal on the left, the commands on the right](docs/public/media/guide/replay-en.webp)

## Install

On a machine with Docker:

```bash
mkdir beacon && cd beacon
curl -fsSLO https://beacon.openlinkos.com/compose.yaml
docker compose up -d
docker compose exec beacon beacon setup    # prints the link for setting up your account
```

[Your own domain with HTTPS](https://beacon.openlinkos.com/guide/https) · [Quick start](https://beacon.openlinkos.com/guide/start)

## What it does

**Monitoring and alerts.** Monitor websites, ports, databases, containers, certificate and domain expiry, and the jobs that run every night. A failed check is retried first. With several probe locations, a service counts as down only when at least two of them, and at least half, see it fail, so one network blip raises no false alarm. Alerts go to 58 kinds of channel, including Slack, Telegram, email and Feishu.

**Self-healing.** When an alert fires, Beacon can run a saved job, such as restarting the service, or start your agent to find the fault and fix it. People are still notified as usual. See [Let an agent handle alerts](https://beacon.openlinkos.com/guide/agent-alerts).

**Bastion.** Colleagues and agents all log in to machines, Kubernetes clusters and databases through Beacon, in the browser or with their own `ssh`, `kubectl` and `psql`. Machines trust only the short-lived certificates Beacon signs, so no key has to be handed to anyone. Access rules decide who can log in to which machine, as which account, and until when, and every session can be replayed.

**Vault.** Your team's logins, one-time codes, SSH keys and API credentials are kept in the vault, shared in collections and filled in by the browser extension. When you grant an agent an API credential, Beacon sends the request for it, so the agent gets the result and never sees the key.

**Connecting an agent.** Claude Code, Codex and any other MCP client connect with one command:

```bash
claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
```

You decide which machines the agent can reach and for how long, and you can withdraw access at any time. Beacon does not approve or block its commands.

## Good to know

- A server with 2 CPUs, 4 GB of memory and Docker is enough, and no cloud account is needed. Beacon has no model built in: you connect your own agent.
- Settings and secrets are kept encrypted in Beacon's own database. [What is stored, and how](https://beacon.openlinkos.com/reference/deployment).
- Version 0.3 is at the release-candidate stage. The configuration may still change before 1.0, so read [the changelog](CHANGELOG.md) before you upgrade.

[Goals](GOALS.md) · [Architecture](ARCHITECTURE.md) · [Contributing](CONTRIBUTING.md) · [Report a vulnerability](SECURITY.md) · [Apache License 2.0](LICENSE)
