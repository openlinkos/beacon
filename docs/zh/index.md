---
sourceHash: sha256-247fd5cb
layout: home
title: 烽火 Beacon：自托管的监控、堡垒机、密码库
titleTemplate: false
description: 几个地方一起看着你的服务。出了故障，你、同事或你授权的 Agent 上去处理，敲过的每条命令都能回放。开源，装在自己的服务器上。
---

<HomeNight>

<p class="home-kind">开源、自托管的监控、堡垒机、密码库</p>

# 夜里坏了，<br> <strong>早上看回放。</strong> {#beacon}

几个地方一起看着你的服务。出了故障，你、同事或你授权的 Agent 上去处理，敲过的每条命令都能回放。

<div class="home-actions">

[安装](/zh/guide/install) [看回放](#replay)

</div>

<HomeStart />

</HomeNight>

<HomePart ground="morning">

## 几处都说坏了，才算坏 {#monitoring}

一处失败不算。每次失败都写明在哪里、为什么。[监控文档](/zh/guide/monitors)

<template #wide>

<HomeShot name="monitor" inset alt="监控项的页面：最近几次检测、90 天可用率，以及三个拨测节点测得的响应时间" />
<HomeShot name="changes" inset over alt="状态变化：只有东京失败时是部分故障，东京和法兰克福都失败才是故障" />

</template>

</HomePart>

<HomePart ground="morning" join>

## 上机器，不用钥匙 {#bastion}

谁上哪台机器、用哪个账号，由你定。<br>登录证书五分钟作废。[堡垒机文档](/zh/guide/machines)

<template #side>

```sh
ssh -p 17002 ops@web-1@beacon.example.com
kubectl --context shop get pods
psql "host=127.0.0.1 port=15432 user=ro dbname=orders"
```

</template>

<template #wide>

<HomeShot name="rules" alt="授权规则：成员、用户组和 Agent 各能使用哪些机器、用哪个账号" />

</template>

</HomePart>

<HomePart ground="morning" join>

## 密码能用，不必看见 {#vault}

授权 Agent 用一条凭据，<br>可以只许用，不许看，到期作废。[密码库文档](/zh/guide/vault)

<template #side>

<HomeShot name="grant" alt="密码库里的一条 API 凭据，正要授权给 claude-code：使用但看不到，30 天" />

</template>

</HomePart>

<HomePart ground="night">

<p class="home-why">AI 能帮你管服务器了，<br>可你得先把密钥给它，<br>它干了什么你却看不到。<br>同事也一样。<br><strong>所以有了 Beacon。</strong></p>

## 做过的，都能回放 {#replay}

命令和输出都留着，传上去的文件能看改了哪里。

<template #wide>

<HomeReplay />
<HomeShot name="diff" night alt="Agent 在 web-1 上改过的 nginx 配置：两行，shop-2026 换成 shop-2027" />

</template>

</HomePart>

<HomePart ground="morning">

## 不审批，只录像 {#agents}

拦不住一条错命令，但每一步都看得见，<br>一个开关全部停下。[接入 Agent](/zh/guide/agents)

<template #side>

<HomeConnect />
<HomeShot name="pause" inset own alt="SSH 访问已开启，旁边是“暂停全部 SSH 访问”按钮" />

</template>

<template #wide>

<HomeShot name="timeline" inset alt="web-1 上的命令时间线：同事的、Agent 的（写着原因）和管理员的" />

</template>

</HomePart>

<HomePart ground="morning" join last>

## 装在自己的服务器上 {#install}

<HomeStart />

<template #side>

<dl class="home-facts">
<div><dt>需要</dt><dd>2 核、4 GB、Docker</dd></div>
<div><dt>云账号</dt><dd>不要</dd></div>
<div><dt>Agent</dt><dd>用你自己的</dd></div>
<div><dt>许可证</dt><dd>Apache 2.0</dd></div>
<div><dt>版本</dt><dd>0.3 候选版</dd></div>
<div><dt>界面</dt><dd>中文、英文</dd></div>
</dl>

</template>

<template #edge>

<p class="home-name">烽火：一处点火，下一处看见，有人来。</p>

<HomeChain calm />

</template>

</HomePart>
