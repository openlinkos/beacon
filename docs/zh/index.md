---
sourceHash: sha256-4abc9718
layout: home
title: 烽火 Beacon：开源的监控、堡垒机和密码库
titleTemplate: false
description: 烽火 Beacon 是开源的监控、堡垒机和密码库，装在自己的服务器上。告警发出后，你授权的 Agent 先登上机器处理，它敲的每条命令都能回放。
---

<HomeNight>

<p class="home-kind">开源的监控、堡垒机和密码库</p>

# 半夜告警，<br> <strong>让 AI 先起床。</strong> {#beacon}

告警发出后，你授权的 Agent（Claude Code、Codex 这类）先登上机器排查、修复。通知照常发给你，它敲的每条命令都能回放。

<div class="home-actions">

[安装](/zh/guide/install) [看回放](#replay)

</div>

<HomeStart />

</HomeNight>

<HomePart ground="night">

## 看它修一次 {#replay}

把 root 密码发给 AI，它也能修，只是修了什么你看不到。让它从 Beacon 上机器，就是下面这样。[让 Agent 处理告警](/zh/guide/agent-alerts)

<template #wide>

<HomeReplay />
<HomeShot name="diff" night alt="Agent 在 web-1 上改的 nginx 配置：两行，证书从 shop-2026 换成 shop-2027" />

</template>

</HomePart>

<HomePart ground="morning">

## 网络抖一下，不算故障 {#monitoring}

网站、数据库、证书到期、每晚的备份都能监控。失败了先重试，拨测节点不止一个时，要至少两个、至少一半失败才算故障。告警发到飞书、钉钉、企业微信等 58 种通知渠道。[监控文档](/zh/guide/monitors)

<template #wide>

<HomeShot name="monitor" inset alt="监控项“商城”的页面：最近几次检测、90 天可用率和三个拨测节点的响应时间" />
<HomeShot name="changes" inset over alt="状态变化：只有东京失败时是部分故障，法兰克福也失败后才是故障" />

</template>

</HomePart>

<HomePart ground="morning" join>

## 机器的密钥<br>不用发给任何人 {#bastion}

在浏览器里开终端，或者照旧用自己的 ssh、kubectl、psql。机器只认 Beacon 临时签发的证书，五分钟后作废。谁能上哪台机器、用哪个账号、到哪天为止，写在授权规则里。[堡垒机文档](/zh/guide/machines)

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

## 团队的密码<br>放在一处 {#vault}

登录密码、验证码、SSH 密钥和 API 凭据，按集合共享给成员，浏览器扩展自动填写。API 凭据可以授权 Agent“使用但看不到”，请求由 Beacon 代发，到期自动收回。[密码库文档](/zh/guide/vault)

<template #side>

<HomeShot name="grant" alt="密码库里的一条 API 凭据，正在授权给 claude-code：使用但看不到，30 天" />

</template>

</HomePart>

<HomePart ground="morning" join>

## 授权 Agent<br>接手你的工作 {#agents}

Claude Code、Codex、Cursor 用一条命令连上。Beacon 不审批命令，也不过滤命令。Agent 能上哪些机器、用到哪天，你来定，随时可以收回。[授权 Agent](/zh/guide/agents)

<template #side>

<HomeConnect />

</template>

<template #wide>

<HomeShot name="timeline" inset alt="web-1 上的命令记录：同事的和 Agent 的排在一起，Agent 的写着原因" />

</template>

</HomePart>

<HomePart ground="morning" join last>

## 装在自己的服务器上 {#install}

<HomeStart />

<template #side>

<dl class="home-facts">
<div><dt>配置</dt><dd>2 核 4 GB，装有 Docker</dd></div>
<div><dt>云账号</dt><dd>不需要</dd></div>
<div><dt>模型</dt><dd>不内置，接你自己的 Agent</dd></div>
<div><dt>许可证</dt><dd>Apache 2.0</dd></div>
<div><dt>版本</dt><dd>0.3 候选版</dd></div>
<div><dt>界面</dt><dd>中文、英文</dd></div>
</dl>

</template>

<template #edge>

<p class="home-name">烽火：一处点火，下一处看见，就有人来。</p>

<HomeChain calm />

</template>

</HomePart>
