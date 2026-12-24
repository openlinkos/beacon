---
layout: home
title: "Beacon: open-source monitoring, bastion and password vault"
titleTemplate: false
description: Beacon is open-source monitoring, a bastion and a password vault for your own server. When an alert fires, an agent you authorised logs in to the machine first, and every command it types can be replayed.
---

<HomeNight>

<p class="home-kind">Open-source monitoring, bastion and password vault</p>

# It's 3 a.m.<br> <strong>Let the agent get up first.</strong> {#beacon}

When an alert fires, an agent you authorised (Claude Code, Codex and the like) logs in to the machine and starts on the fault. You are told as usual, and every command it types can be replayed.

<div class="home-actions">

[Install](/guide/install) [Watch the replay](#replay)

</div>

<HomeStart />

</HomeNight>

<HomePart ground="night">

## Watch it fix one {#replay}

Paste the root password into an AI and it will fix things too. You just can't see what it did. Send it in through Beacon and you get this. [Let an agent handle alerts](/guide/agent-alerts)

<template #wide>

<HomeReplay />
<HomeShot name="diff" night alt="The nginx configuration the agent changed on web-1: two lines, the certificate from shop-2026 to shop-2027" />

</template>

</HomePart>

<HomePart ground="morning">

## One network blip is not an outage {#monitoring}

Websites, databases, expiring certificates, last night's backup. A failed check is tried again, and with more than one probe location a service is down only when at least two, and at least half, see it fail. Alerts go to Slack, Telegram, email and 58 kinds of channel in all. [Monitoring docs](/guide/monitors)

<template #wide>

<HomeShot name="monitor" inset alt="The page of the monitor Shop: its latest checks, 90 days of uptime and the response time from three probe locations" />
<HomeShot name="changes" inset over alt="Its changes of state: degraded while only Tokyo fails, down once Frankfurt fails too" />

</template>

</HomePart>

<HomePart ground="morning" join>

## Nobody is sent a machine's key {#bastion}

Open a terminal in the browser, or keep using your own ssh, kubectl and psql. Machines trust only the certificates Beacon signs, which expire after five minutes. Access rules say who may use which machine, as which account, until when. [Bastion docs](/guide/machines)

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

## The team's passwords in one place {#vault}

Logins, one-time codes, SSH keys and API credentials, shared in collections and filled in by the browser extension. An agent can be granted an API credential to use without seeing it: Beacon sends the request, and the grant ends on its date. [Vault docs](/guide/vault)

<template #side>

<HomeShot name="grant" alt="An API credential in the vault, being granted to claude-code: use without seeing, for 30 days" />

</template>

</HomePart>

<HomePart ground="morning" join>

## Authorise an agent to take over your work {#agents}

Claude Code, Codex and Cursor connect with one command. Beacon approves nothing and filters no command. You choose the agent's machines and its end date, and can take them back at any time. [Authorise an agent](/guide/agents)

<template #side>

<HomeConnect />

</template>

<template #wide>

<HomeShot name="timeline" inset alt="The commands run on web-1: a colleague's and an agent's in one list, the agent's with its reason" />

</template>

</HomePart>

<HomePart ground="morning" join last>

## On your own server {#install}

<HomeStart />

<template #side>

<dl class="home-facts">
<div><dt>Needs</dt><dd>2 CPUs, 4 GB of memory, Docker</dd></div>
<div><dt>Cloud account</dt><dd>Not needed</dd></div>
<div><dt>Model</dt><dd>None built in. Connect your own agent</dd></div>
<div><dt>Licence</dt><dd>Apache 2.0</dd></div>
<div><dt>Version</dt><dd>0.3 release candidate</dd></div>
<div><dt>Languages</dt><dd>English, Chinese</dd></div>
</dl>

</template>

<template #edge>

<p class="home-name">Beacon fires: one tower lights, the next one sees it, and somebody comes.</p>

<HomeChain calm />

</template>

</HomePart>
