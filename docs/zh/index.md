---
sourceHash: sha256-17a94ecc
layout: home
title: 烽火 Beacon：Agent 原生运维基础设施
titleTemplate: false
description: 团队成员和 Agent 共同维护同一套线上环境。Beacon 为每个成员、每个 Agent 授权可访问的机器和凭据，密钥无需在团队中流转，每一次操作都可以回放。
---

<HomeNight>

<p class="home-kind">开源 · Agent SRE Infra</p>

# Agent 原生<br> <strong>运维基础设施</strong> {#beacon}

团队成员和 Agent 共同维护同一套线上环境。Beacon 为每个成员、每个 Agent 授权可访问的机器和凭据，密钥无需在团队中流转，每一次操作都可以回放。

<div class="home-actions">

[安装](/zh/guide/install) [看回放](#replay)

</div>

<HomeStart />

</HomeNight>

<HomePart ground="night">

## 看 Agent 处理一次故障 {#replay}

这套演示环境配置了一条自愈规则：商城告警时启动 Claude Code。下面是从发现故障到确认恢复的全过程，Beacon 和 Agent 的每一步都有记录。[让 Agent 处理告警](/zh/guide/agent-alerts)

<template #wide>

<HomeReplay />
<HomeShot name="diff" night alt="Agent 在 web-1 上修改的 nginx 配置，证书从 shop-2026 换成 shop-2027" />

</template>

</HomePart>

<HomePart ground="morning">

## 故障发生时，第一时间知道 {#monitoring}

网站、数据库、证书和定时任务都可以监控，多个拨测节点交叉确认后才判定为故障。告警可以发到团队在用的飞书、钉钉、企业微信等 58 种通知渠道。[监控文档](/zh/guide/monitors)

<template #wide>

<HomeShot name="monitor" inset alt="监控项“商城”的页面：最近几次检测、90 天可用率和三个拨测节点的响应时间" />
<HomeShot name="changes" inset over alt="状态变化：只有东京失败时是部分故障，法兰克福也失败后才是故障" />

</template>

</HomePart>

<HomePart ground="morning" join>

## 服务器访问<br>统一授权 {#bastion}

成员和 Agent 都通过 Beacon 登录，可以用浏览器，也可以继续用自己的 ssh、kubectl 和 psql。服务器上无需保存任何人的密钥，谁能登录哪台机器、使用哪个账号、到哪天为止，由授权规则决定。[堡垒机文档](/zh/guide/machines)

<template #side>

```sh
ssh -p 17002 ops@web-1@beacon.example.com
kubectl --context shop get pods
ssh -N -L 15432:orders:5432 -p 17002 alice@beacon.example.com
psql "host=127.0.0.1 port=15432 user=ro dbname=orders sslmode=disable"
```

</template>

<template #wide>

<HomeShot name="rules" alt="授权规则列表，每条规则有授权对象、机器、账号和有效期" />

</template>

</HomePart>

<HomePart ground="morning" join>

## Agent 使用凭据<br>每次都有记录 {#vault}

团队的密码、验证码、SSH 密钥和 API 凭据保存在密码库里，按需要共享给成员，登录网站时由浏览器扩展填写。Agent 需要登录网站或调用接口时，可以授权它使用其中一条凭据，并设定有效期，密钥由 Beacon 代为填写。[密码库文档](/zh/guide/vault)

<template #side>

<HomeShot name="grant" alt="密码库里的一条 API 凭据，正在授权 claude-code 使用 30 天" />

</template>

</HomePart>

<HomePart ground="morning" join>

## 每个 Agent<br>都有自己的权限 {#agents}

Claude Code、Codex、Cursor 等支持 MCP 的 Agent 用一条命令接入，授权范围和有效期在接入时选定，随时可以收回。Agent 和成员的操作都有记录，可以按成员、Agent、机器或告警查找。[授权 Agent](/zh/guide/agents)

<template #side>

<HomeConnect />

</template>

<template #wide>

<HomeShot name="commands" inset alt="web-1 的命令记录，成员和 Agent 的操作按时间排列" />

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
