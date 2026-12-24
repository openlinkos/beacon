---
sourceHash: sha256-599be7cb
layout: home
title: 烽火 Beacon：Agent 原生的运维基础设施
titleTemplate: false
description: 团队成员和 Agent 共同维护同一套线上环境。Beacon 为每个成员、每个 Agent 单独授权可访问的机器和凭据，密钥无需在团队中流转，每一次操作都可以回放。
---

<HomeNight>

<p class="home-kind">开源 · Agent SRE Infra</p>

# Agent 原生的<br> <strong>运维基础设施</strong> {#beacon}

团队成员和 Agent 共同维护同一套线上环境。Beacon 为每个成员、每个 Agent 单独授权可访问的机器和凭据，密钥无需在团队中流转，每一次操作都可以回放。

<div class="home-actions">

[安装](/zh/guide/install) [看回放](#replay)

</div>

<HomeStart />

</HomeNight>

<HomePart ground="night">

## 看 Agent 处理一次故障 {#replay}

这套演示环境配置了一条自愈规则：商城告警时启动 Claude Code。下面是它登录 web-1 排查和修复的全过程，每条命令、每处改动都有记录。[让 Agent 处理告警](/zh/guide/agent-alerts)

<template #wide>

<HomeReplay />
<HomeShot name="diff" night alt="Agent 在 web-1 上改的 nginx 配置：两行，证书从 shop-2026 换成 shop-2027" />

</template>

</HomePart>

<HomePart ground="morning">

## 故障发生时，第一时间知道 {#monitoring}

网站、数据库、证书和定时任务都可以监控。多个拨测节点交叉确认后才判定故障，一次网络波动不会造成误报。告警可以发到团队在用的飞书、钉钉、企业微信等 58 种通知渠道。[监控文档](/zh/guide/monitors)

<template #wide>

<HomeShot name="monitor" inset alt="监控项“商城”的页面：最近几次检测、90 天可用率和三个拨测节点的响应时间" />
<HomeShot name="changes" inset over alt="状态变化：只有东京失败时是部分故障，法兰克福也失败后才是故障" />

</template>

</HomePart>

<HomePart ground="morning" join>

## 登录服务器<br>不再分发密钥 {#bastion}

成员和 Agent 都通过 Beacon 登录，可以用浏览器，也可以继续用自己的 ssh、kubectl 和 psql。服务器上不需要保存任何人的密钥，每个成员、每个 Agent 能登录哪台机器、使用哪个账号、到哪天为止，都由授权规则决定。[堡垒机文档](/zh/guide/machines)

<template #side>

```sh
ssh -p 17002 ops@web-1@beacon.example.com
kubectl --context shop get pods
ssh -N -L 15432:orders:5432 -p 17002 alice@beacon.example.com
psql "host=127.0.0.1 port=15432 user=ro dbname=orders sslmode=disable"
```

</template>

<template #wide>

<HomeShot name="rules" alt="授权规则：成员、用户组和 Agent 各能用哪些机器、用哪个账号、到哪天" />

</template>

</HomePart>

<HomePart ground="morning" join>

## Agent 使用凭据<br>看不到密钥 {#vault}

团队的密码、验证码、SSH 密钥和 API 凭据集中保存在密码库里，按集合共享给需要的成员，浏览器扩展自动填写。授权给 Agent 的 API 凭据，请求由 Beacon 代为发出，到期自动收回。[密码库文档](/zh/guide/vault)

<template #side>

<HomeShot name="grant" alt="密码库里的一条 API 凭据，正在授权给 claude-code：使用但看不到，30 天" />

</template>

</HomePart>

<HomePart ground="morning" join>

## 每个 Agent<br>都有自己的身份和权限 {#agents}

Claude Code、Codex、Cursor 等支持 MCP 的 Agent 用一条命令接入，各自拥有独立的授权范围和有效期，随时可以收回。配置故障自愈后，告警会自动启动 Agent 去处理。成员和 Agent 的操作记录在同一条时间线上。Beacon 不会审批或拦截命令。[授权 Agent](/zh/guide/agents)

<template #side>

<HomeConnect />

</template>

<template #wide>

<HomeShot name="timeline" inset alt="web-1 上的命令记录：同事的和 Agent 的排在一起，Agent 的写着原因" />

</template>

</HomePart>

<HomePart ground="morning" join last>

## 安装 Beacon {#install}

<HomeStart />

<template #side>

<dl class="home-facts">
<div><dt>配置</dt><dd>2 核 4 GB，装有 Docker</dd></div>
<div><dt>云账号</dt><dd>不需要</dd></div>
<div><dt>模型</dt><dd>不内置，接入你自己的 Agent</dd></div>
<div><dt>许可证</dt><dd>Apache 2.0</dd></div>
<div><dt>版本</dt><dd>0.3 候选版</dd></div>
<div><dt>界面</dt><dd>中文、英文</dd></div>
</dl>

</template>

<template #edge>

<p class="home-name">Beacon 取名自烽火台：发现险情后把警讯传出去，让能解决问题的人及时赶到。</p>

<HomeChain calm />

</template>

</HomePart>
