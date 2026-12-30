<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**Open-source, agent-native SRE infrastructure (Agent SRE Infra)**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

English | [简体中文](README.zh-CN.md) | [Documentation](https://beacon.openlinkos.com)

Your team and its agents look after the same production systems. Beacon grants each person and each agent access to the machines and credentials they need, so keys never have to be passed around the team, and every action can be replayed.

Monitoring, alerts, self-healing, a bastion and a vault share one set of accounts. What people and agents do is recorded, and you can look it up by person, agent, machine or alert.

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

## Features

**Monitoring.** Monitor websites, ports, databases, containers, scheduled jobs, and certificate and domain expiry. Several probe locations must agree before a service counts as down. Alerts go to the channels your team already uses, 58 kinds in all, including Slack, Telegram and email.

**Self-healing.** With a self-healing rule set up, an alert that fires runs a saved job, such as restarting the service, or starts your agent to log in to the machine, find the fault and fix it. Your team is still notified as usual. See [Let an agent handle alerts](https://beacon.openlinkos.com/guide/agent-alerts).

**Bastion.** People and agents all log in to machines, Kubernetes clusters and databases through Beacon, in the browser or with their own `ssh`, `kubectl` and `psql`. Nobody's key has to be kept on a machine. Access rules decide, for each person and each agent, which machines they can log in to, as which account, and until when. Every session can be replayed.

**Vault.** Your team's passwords, one-time codes, SSH keys and API credentials live in the vault, shared with the people who need them and filled in by the browser extension when they sign in to a site. When an agent has to sign in to a site or call an API, you can let it use that one credential until a date you set, and Beacon fills in the secret for it.

**Connecting an agent.** Claude Code, Codex and any other MCP client connect with one command:

```bash
claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
```

You choose what each agent can reach and for how long as it connects, and can withdraw that at any time. Beacon does not approve or block an agent's commands, and every command it runs can be replayed. See [Authorise an agent](https://beacon.openlinkos.com/guide/agents).

## Good to know

- A server with 2 CPUs, 4 GB of memory and Docker is enough, and no cloud account is needed.
- Beacon has no model built in. You connect your own agent.
- Settings and secrets are kept encrypted in Beacon's database. [What is stored, and how](https://beacon.openlinkos.com/reference/deployment).
- Version 0.3 is at the release-candidate stage. The configuration may still change before 1.0, so read [the changelog](CHANGELOG.md) before you upgrade.

[Goals](GOALS.md) · [Architecture](ARCHITECTURE.md) · [Contributing](CONTRIBUTING.md) · [Report a vulnerability](SECURITY.md) · [Apache License 2.0](LICENSE)
