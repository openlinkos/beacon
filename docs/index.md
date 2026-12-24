---
layout: home
title: "Beacon: open-source Agent SRE Infra"
titleTemplate: false
description: "Your team and its agents look after the same production systems. Beacon grants each person and each agent access to the machines and credentials they need, so keys never have to be passed around the team, and every action can be replayed."
---

<HomeNight>

<p class="home-kind">Open source · Agent SRE Infra</p>

# Agent-native<br> <strong>SRE infrastructure</strong> {#beacon}

Your team and its agents look after the same production systems. Beacon grants each person and each agent access to the machines and credentials they need, so keys never have to be passed around the team, and every action can be replayed.

<div class="home-actions">

[Install](/guide/install) [Watch the replay](#replay)

</div>

<HomeStart />

</HomeNight>

<HomePart ground="night">

## Watch an agent handle an outage {#replay}

This demonstration has a self-healing rule that starts Claude Code when the shop's alert fires. Below is what it did on web-1 to find and fix the fault, with every command it ran and every file it changed on record. [Let an agent handle alerts](/guide/agent-alerts)

<template #wide>

<HomeReplay />
<HomeShot name="diff" night alt="The nginx configuration the agent changed on web-1: two lines, the certificate from shop-2026 to shop-2027" />

</template>

</HomePart>

<HomePart ground="morning">

## Know the moment something breaks {#monitoring}

Monitor websites, databases, certificates and scheduled jobs. Several probe locations must agree before a service counts as down. Alerts go to the channels your team already uses, 58 kinds in all, including Slack, Telegram and email. [Monitoring docs](/guide/monitors)

<template #wide>

<HomeShot name="monitor" inset alt="The page of the monitor Shop: its latest checks, 90 days of uptime and the response time from three probe locations" />
<HomeShot name="changes" inset over alt="Its changes of state: degraded while only Tokyo fails, down once Frankfurt fails too" />

</template>

</HomePart>

<HomePart ground="morning" join>

## One place to authorise server access {#bastion}

People and agents all log in through Beacon, in the browser or with their own ssh, kubectl and psql. Nobody's key has to be kept on a server. Access rules decide, for each person and each agent, which machines they can log in to, as which account, and until when. [Bastion docs](/guide/machines)

<template #side>

```sh
ssh -p 17002 ops@web-1@beacon.example.com
kubectl --context shop get pods
ssh -N -L 15432:orders:5432 -p 17002 alice@beacon.example.com
psql "host=127.0.0.1 port=15432 user=ro dbname=orders sslmode=disable"
```

</template>

<template #wide>

<HomeShot name="rules" alt="Access rules: for each person, group or agent, which machines, as which account, until when" />

</template>

</HomePart>

<HomePart ground="morning" join>

## Agents use a credential without ever seeing it {#vault}

Your team's passwords, one-time codes, SSH keys and API credentials live in the vault, shared with the people who need them and filled in by the browser extension when they sign in to a site. When an agent has to call an API, you can let it use one API credential until a date you set. [Vault docs](/guide/vault)

<template #side>

<HomeShot name="grant" alt="An API credential in the vault, being granted to claude-code: use without seeing, for 30 days" />

</template>

</HomePart>

<HomePart ground="morning" join>

## Every agent has its own identity and access {#agents}

Claude Code, Codex, Cursor and any other MCP client connect with one command. You choose what each can reach and for how long as it connects, and can withdraw that at any time. With self-healing set up, an alert that fires starts an agent to handle it. Agents run commands without waiting for approval, and what they and your colleagues do is recorded on one timeline. [Authorise an agent](/guide/agents)

<template #side>

<HomeConnect />

</template>

<template #wide>

<HomeShot name="timeline" inset alt="The commands run on web-1: a colleague's and an agent's in one list, the agent's with its reason" />

</template>

</HomePart>

<HomePart ground="morning" join last>

## Install Beacon {#install}

<HomeStart />

<template #side>

<dl class="home-facts">
<div><dt>Needs</dt><dd>2 CPUs, 4 GB of memory, Docker</dd></div>
<div><dt>Cloud account</dt><dd>Not needed</dd></div>
<div><dt>Model</dt><dd>None built in. You connect your own agent</dd></div>
<div><dt>Licence</dt><dd>Apache 2.0</dd></div>
<div><dt>Version</dt><dd>0.3 release candidate</dd></div>
<div><dt>Languages</dt><dd>English, Chinese</dd></div>
</dl>

</template>

<template #edge>

<p class="home-name">Beacon is named after the signal fires of the Great Wall: when danger was seen, word went out, and those who could deal with it arrived in time.</p>

<HomeChain calm />

</template>

</HomePart>
