---
layout: home
title: Self-hosted monitoring, bastion and vault
---

<OlHero command="git clone https://github.com/openlinkos/beacon.git && cd beacon/deploy/try && sh up.sh">
  <template #title>Self-hosted monitoring, bastion and vault</template>
  <template #actions>
    <a href="/guide/quickstart">Try it</a>
    <a class="ghost" href="/self-hosting/install">Install</a>
    <a class="ghost" href="https://github.com/openlinkos/beacon">GitHub</a>
  </template>
</OlHero>

## Functions {#functions}

### Monitoring {#monitoring}

Check services from several locations. Notify people when one fails. Publish status pages. [Monitor a service](/guide/monitoring).

### Bastion {#bastion}

Sign in to machines, Kubernetes clusters and databases from the browser or your own client. Access follows rules, and sessions are recorded. [Manage machines](/guide/machines).

### Vault {#vault}

Keep passwords, keys and API credentials, and share them with your team. [The vault](/guide/vault).

## Authorise an agent {#agents}

An agent can take over your work: handle alerts, work on machines and use credentials from the vault. [Let an agent handle alerts](/guide/on-call).

<OlLogos label="Agents and tools Beacon works with" :items="[
  { name: 'Claude Code', href: '/integrations/claude-code' },
  { name: 'Codex', href: '/integrations/codex' },
  { name: 'Cursor', href: '/integrations/cursor' },
  { name: 'Any MCP client', href: '/integrations/mcp-clients' },
  { name: 'Webhooks', href: '/integrations/webhooks' },
  { name: 'GitHub Actions', href: '/integrations/github-actions' },
  { name: 'Feishu', href: '/integrations/feishu' },
]" />

## Install {#install}

A Linux machine with 2 CPUs and 4 GB, Docker, and two DNS names. [On a server](/self-hosting/install).

```bash
git clone https://github.com/openlinkos/beacon.git
sudo cp -r beacon/deploy /opt/beacon && cd /opt/beacon
sudo ./install.sh
```
