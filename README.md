<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**It's 3 a.m. The agent is already on it.**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

English | [简体中文](README.zh-CN.md) | [Documentation](https://beacon.openlinkos.com)

Beacon is open-source monitoring, a bastion and a password vault for your own server, with one set of accounts and one record for all three. When an alert fires, an agent you authorised logs in to the machine and starts work on the fault, and you are notified as usual. Every command it types, like every command a colleague types, can be replayed.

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

**Monitoring.** Websites, ports, databases, containers, expiring certificates and domains, and the jobs that run every night. A failed check is tried again, and with more than one probe location a service is down only when at least two, and at least half, see it fail. Alerts go to 58 kinds of channel, among them Slack, Telegram, email and Feishu. A saved job can restart the service automatically.

**Bastion.** Machines, Kubernetes clusters and databases, in the browser or with your own `ssh`, `kubectl` and `psql`. Machines trust only the short-lived certificates Beacon signs, so nobody is handed a key. Access rules say who can use which machine, as which account, and until when. Every session can be replayed.

**Vault.** Logins, one-time codes, SSH keys and API credentials, shared in collections, with a browser extension. An agent can be granted an API credential to use without seeing it.

**Agents.** Claude Code, Codex or any MCP client connects with one command:

```bash
claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
```

Beacon approves nothing and filters no command. You choose which machines the agent can use and when its access ends, and you can withdraw it at any time. To have it start automatically when an alert fires, see [Let an agent handle alerts](https://beacon.openlinkos.com/guide/agent-alerts).

## Good to know

- 2 CPUs and 4 GB of memory are enough, and no cloud account is needed. Beacon itself calls no model.
- Settings and secrets are encrypted in Beacon's database. [What is stored, and how](https://beacon.openlinkos.com/reference/deployment).
- Version 0.3 is at the release-candidate stage. The configuration may still change before 1.0, so read [the changelog](CHANGELOG.md) before you upgrade.

[Goals](GOALS.md) · [Architecture](ARCHITECTURE.md) · [Contributing](CONTRIBUTING.md) · [Report a vulnerability](SECURITY.md) · [Apache License 2.0](LICENSE)
