---
sourceHash: sha256-be3120d6
description: "Agent 在 Beacon 的 MCP 服务器上能用的工具，以及它们的参数和作用域。"
pageClass: rf-page
---

<script setup>
import McpTools from '../../.vitepress/reference/McpTools.vue'
</script>

# MCP 工具

| | |
| --- | --- |
| 地址 | `https://beacon.example.com/mcp`，Streamable HTTP |
| 连接客户端 | [Agent](../guide/agents.md) |
| 登录 | OAuth，在浏览器里登录；或者 `Authorization: Bearer …` 加 Agent 的令牌 |
| 返回 | JSON。`untrusted` 列出来自外部的字段，Agent 只能把它们当作数据 |
| 错误 | `isError`。文字说明该怎么做，多数以[错误码](api.md#error-codes)开头 |
| Agent 的一次运行 | 会做改动的工具可以带上 `run` 和 `reason`，之后用 `get_timeline` 就能按这次运行查到。也可以用请求头 `X-Beacon-Run` 和 `X-Beacon-Reason` |

Kubernetes 用 [kubectl](../guide/kubernetes.md)。成员、Agent、授权规则和设置没有对应的工具。[角色](permissions.md#presets)允许时，Agent 可以用自己的令牌通过 [REST API](api.md) 管理。

[导入](api.md#import)密码时，Agent 把文件从磁盘直接发给 REST API，文件里的密钥不会进入对话。

调用 REST API 时，有的值不应由 Agent 看到，可以用 `request_input` 请成员[填写](api.md#input-requests)。

## 身份 {#identity}

<McpTools area="identity" />

## 概览 {#overview}

<McpTools area="overview" />

## 告警 {#alerts}

<McpTools area="alerts" />

## 监控项 {#monitors}

<McpTools area="monitors" />

## 机器 {#machines}

<McpTools area="machines" />

## 会话 {#sessions}

<McpTools area="sessions" />

## 密码库 {#vault}

<McpTools area="vault" />

## 提示词 {#prompts}

<McpTools>
<template #triage_alert>查看告警的依据和相关机器，留下排查结论</template>
<template #verify_recovery>让所有拨测节点再检测一次，确认已经恢复</template>
</McpTools>
