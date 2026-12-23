---
layout: home
title: "Beacon: self-hosted monitoring, bastion and vault"
titleTemplate: false
description: Several places watch your services. When one breaks, you, a colleague or an agent you authorised goes in, and every command can be replayed. Open source, on your own server.
---

<HomeNight>

<p class="home-kind">Open-source, self-hosted monitoring, bastion and vault</p>

# It broke overnight.<br> <strong>Watch the replay.</strong> {#beacon}

Several places watch your services. When one breaks, you, a colleague or an agent you authorised goes in, and every command can be replayed.

<div class="home-actions">

[Install](/guide/install) [Watch the replay](#replay)

</div>

<HomeStart />

</HomeNight>

<HomePart ground="morning">

## When it says down, it's down {#monitoring}

One place failing is not enough. Every failure says where, and why. [Monitoring docs](/guide/monitors)

<template #wide>

<HomeShot name="monitor" inset alt="A monitor's page: its latest checks, 90 days of uptime, and the response time from three locations" />
<HomeShot name="changes" inset over alt="Its changes of state: degraded while Shanghai alone sees it fail, down once Shanghai and Singapore both do" />

</template>

</HomePart>

<HomePart ground="morning" join>

## In, without a key {#bastion}

You say who uses which machine, as which account. Beacon signs in with a certificate that lasts five minutes. [Bastion docs](/guide/machines)

<template #side>

```sh
ssh -p 17002 ops@web-01@beacon.example.com
kubectl --context shop get pods
psql "host=127.0.0.1 port=15432 user=ro dbname=orders"
```

</template>

<template #wide>

<HomeShot name="rules" alt="Access rules: a person, a group and an agent, the machines each may use and as which account" />

</template>

</HomePart>

<HomePart ground="morning" join>

## Used, without being seen {#vault}

An agent can be allowed to use a credential and not to see it. The permission ends by itself. [Vault docs](/guide/vault)

<template #side>

<HomeShot name="grant" alt="An API credential in the vault, being lent to the agent ops-agent: use without seeing, for 30 days" />

</template>

</HomePart>

<HomePart ground="night">

<p class="home-why">AI can look after your servers now.<br> But first you hand it the keys,<br> and then you can't see what it did.<br> Colleagues are no different.<br> <strong>So there is Beacon.</strong></p>

## All of it, replayable {#replay}

Commands keep their output. Uploaded files show what changed.

<template #wide>

<HomeReplay />
<HomeShot name="diff" night alt="The nginx configuration the agent changed on web-1: two lines, from shop-2026 to shop-2027" />

</template>

</HomePart>

<HomePart ground="morning">

## No approvals. Everything on film. {#agents}

It won't stop a wrong command. But every step can be seen, and one switch stops them all. [Connect an agent](/guide/agents)

<template #side>

<HomeConnect />
<HomeShot name="pause" inset own alt="SSH access is on, with the button Pause all SSH access" />

</template>

<template #wide>

<HomeShot name="timeline" inset alt="One timeline of the commands on web-01: a colleague's, an agent's with its reason, and an administrator's" />

</template>

</HomePart>

<HomePart ground="morning" join last>

## On your own server {#install}

<HomeStart />

<template #side>

<dl class="home-facts">
<div><dt>Needs</dt><dd>2 CPUs, 4 GB, Docker</dd></div>
<div><dt>Cloud account</dt><dd>None</dd></div>
<div><dt>Agent</dt><dd>Bring your own</dd></div>
<div><dt>Licence</dt><dd>Apache 2.0</dd></div>
<div><dt>Version</dt><dd>0.3 release candidate</dd></div>
<div><dt>Languages</dt><dd>English, Chinese</dd></div>
</dl>

</template>

<template #edge>

<p class="home-name">Beacon fires: one tower lights, the next sees it, someone comes.</p>

<HomeChain calm />

</template>

</HomePart>
