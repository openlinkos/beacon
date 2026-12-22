# What is Beacon

Beacon is a self-hosted operations service with three functions: monitoring, a bastion and a vault. People can authorise an agent to take over their work.

## Monitoring {#monitoring}

Beacon checks your services from several locations, notifies people when one fails, and publishes status pages. See [Monitor a service](monitoring.md).

## Bastion {#bastion}

Sign in to machines, Kubernetes clusters and databases from the browser or your own client. Access rules say who may use what, and sessions are recorded. See [Manage machines](machines.md).

## Vault {#vault}

Keep passwords, keys and API credentials, and share them with your team. See [The vault](vault.md).

## Authorise an agent {#agents}

Claude Code, Codex and other agents can handle alerts and work on machines for you. You choose the agent's preset, its machines and how long it has access, and can revoke it at any time. See [Let an agent handle alerts](on-call.md).

## Get started {#get-started}

- [Try it on your laptop](quickstart.md)
- [On a server](../self-hosting/install.md)
- [Using Beacon](using-beacon.md)
