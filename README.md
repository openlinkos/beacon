<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**Self-hosted monitoring, bastion and password vault.**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

English | [简体中文](README.zh-CN.md) · Documentation: [beacon.openlinkos.com](https://beacon.openlinkos.com)

Beacon is one service for operations teams. People can authorise an agent to take over their work.

> **Early (0.3, release candidates).** Until 1.0 the configuration may change between minor versions; see the [changelog](CHANGELOG.md).

## Monitoring

- Monitors for HTTP, TCP, ping, DNS, certificates, domains, push, databases, brokers, mail, gRPC, Docker, container registries and Git.
- Checks from several locations. With several locations reporting, a monitor is down when at least two of them, and at least half, fail it.
- Uptime, response times and the reason of every failure.
- Notifications through 58 kinds of channel, among them email, Slack, Telegram, Feishu, DingTalk, WeCom, PagerDuty and webhooks.
- Self-healing: an alert runs a saved job, calls an HTTP address or starts a GitHub workflow.
- Status pages, planned maintenance and badges.

## Bastion

- Machines in groups with labels and several accounts, behind NAT too.
- Access rules for people, groups and agents.
- A web terminal with a file manager, or your own `ssh`, `scp`, `sftp` and `rsync`.
- Kubernetes clusters with `kubectl`, and PostgreSQL, MySQL, SQL Server, MongoDB and Redis with your own client.
- Live sessions, recordings, command records, file transfers and jobs on many machines.

## Password vault

- Logins, notes, cards, identities, SSH keys and API credentials, with attachments, password history and TOTP codes.
- Collections shared with people and groups at four permission levels.
- A browser extension, a generator, Send, emergency access and health reports.
- Import from Bitwarden, 1Password, KeePass, the browsers and others; export in Bitwarden's format.

[How it compares](docs/about/compare.md) lists what Beacon has and lacks beside Uptime Kuma, Nightingale, BlueKing Monitor, JumpServer and Vaultwarden.

## Agents

An authorised agent can handle alerts, work on machines and use vault credentials. You choose its preset, its machines and how long it has access.

| Agent | Connects over | How it is notified |
|---|---|---|
| Claude Code | MCP, `ssh` | `beacon-oncall` or a GitHub workflow |
| Codex CLI | MCP, `ssh` | `beacon-oncall` |
| Other MCP clients | MCP | Webhook |
| Scripts | REST, `ssh` | Webhook |

There are [30 MCP tools](docs/reference/mcp.md) and one [REST API](docs/reference/api.md). See [Let an agent handle alerts](docs/guide/on-call.md#wake-an-agent).

## Install

To try it on your laptop with Docker:

```bash
git clone https://github.com/openlinkos/beacon.git && cd beacon/deploy/try
sh up.sh
```

It prints a one-time link that makes the first account. See [Try it on your laptop](docs/guide/quickstart.md).

On a server you need Linux with 2 CPUs and 4 GB of memory, Docker with Compose v2, and two DNS names:

```bash
git clone https://github.com/openlinkos/beacon.git
sudo cp -r beacon/deploy /opt/beacon && cd /opt/beacon
sudo ./install.sh        # asks for the two host names and an e-mail address for the certificates
docker exec beacon beacon setup    # prints a one-time link that makes the first account
```

See [On a server](docs/self-hosting/install.md), or [Without Docker](docs/self-hosting/install.md#without-docker).

To connect Claude Code, run this, then `/mcp` in Claude Code to sign in:

```bash
claude mcp add --transport http --scope user beacon https://status.example.com/mcp
```

## Documentation

[beacon.openlinkos.com](https://beacon.openlinkos.com), or in [`docs/`](docs/):

- [Using Beacon](docs/guide/using-beacon.md)
- [Integrations](docs/integrations/index.md)
- [Self-hosting](docs/self-hosting/index.md)
- [Reference](docs/reference/index.md)
- [Architecture](docs/about/architecture.md) and [goals](docs/about/goals.md)
- [Changelog](CHANGELOG.md)

## Security

- People sign in with Beacon's own accounts, with two-factor codes and passkeys. Every sign-in is logged.
- Passwords are stored as argon2id hashes and tokens as SHA-256 hashes. Tokens have scopes and expire.
- Settings, credentials and vault items are encrypted in the database with `master.key`.
- Machines are reached with certificates valid for five minutes. Beacon does not remove an account's existing keys or password on the machine; remove them yourself if only Beacon should have access.
- An agent never does more than its owner's role allows. What it does is recorded and sent to the alert chat.

Report vulnerabilities as [SECURITY.md](SECURITY.md) describes.

## Contributing

Issues and pull requests are welcome; [CONTRIBUTING.md](CONTRIBUTING.md) explains how to build, test and propose a change, and [AGENTS.md](AGENTS.md) is the guide for AI agents working on the code.

## Licence

[Apache License 2.0](LICENSE). The LinkOS and OpenLinkOS names and marks are not covered by it.

Beacon is named after the beacon towers of the Great Wall.
