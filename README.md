<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**It broke overnight. Watch the replay.**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

English | [简体中文](README.zh-CN.md) | [Documentation](https://beacon.openlinkos.com)

Beacon is self-hosted monitoring, a bastion and a password vault in one. It watches your services from several places. When one fails, you, a colleague or an agent you authorised logs in and deals with it, and every command typed can be replayed.

![A replay: the terminal on the left, the commands on the right](docs/public/media/guide/replay-en.webp)

## Install

On a machine with Docker:

```bash
mkdir beacon && cd beacon
curl -fsSLO https://beacon.openlinkos.com/compose.yaml
docker compose up -d
docker compose exec beacon beacon setup    # prints the link that makes your account
```

[Your own domain with HTTPS](https://beacon.openlinkos.com/guide/https) · [The first ten minutes](https://beacon.openlinkos.com/guide/start)

## What it does

**Monitoring.** Websites, ports, databases, containers, certificates, domains and nightly jobs. One place failing does not count: a service is down when several places say so. Alerts go to 58 kinds of channel, among them Slack, Telegram, email and Feishu. A saved job can bring the service back by itself.

**Bastion.** Machines, Kubernetes and databases, in the browser or with your own `ssh`, `kubectl` and `psql`. Nobody holds a key. You say who may use which machine, and until when.

**Vault.** Passwords, one-time codes and API credentials, shared in collections, with a browser extension. An agent can use a credential without seeing it.

**Agents.** Connect Claude Code, Codex or any MCP client:

```bash
claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
```

There are no approvals. Everything is on film, and one switch stops it all.

## Good to know

- Beacon runs on 2 CPUs and 4 GB, on your own server. It needs no cloud account and calls no model.
- Settings and secrets are encrypted in its database. [What is stored, and how](https://beacon.openlinkos.com/reference/deployment).
- It is at 0.3, in release candidates. The configuration may still change before 1.0: read [the changelog](CHANGELOG.md) before you upgrade.

[Goals](GOALS.md) · [Architecture](ARCHITECTURE.md) · [Contributing](CONTRIBUTING.md) · [Report a vulnerability](SECURITY.md) · [Apache License 2.0](LICENSE)
