---
sourceHash: sha256-da23a33f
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
| Agent 的一次运行 | 会做改动的工具可以带上 `run` 和 `reason`，也可以用请求头 `X-Beacon-Run` 和 `X-Beacon-Reason`。之后用 `list_sessions` 加 `run` 查询这次运行的会话，再加 `commands` 查询命令；改用 `alert` 则查询一条告警的所有运行。文件传输和操作日志用 `call_api` 查询，[筛选参数相同](api.md#call) |

[角色](permissions.md#presets)允许时，Agent 可以在这里设置和管理 Beacon：`get_setup` 列出还没有完成的设置，`search_api` 查找需要的[接口](api.md)，`call_api` 用 Agent 自己的权限发送请求。

会话录像、附件，以及密码库的[导入](api.md#import)和导出都是文件。`call_api` 只返回地址，由 Agent 在自己的终端里发送请求，文件内容不会进入对话。

Kubernetes 用 [kubectl](../guide/kubernetes.md)。

调用 REST API 时，有的值不应由 Agent 看到，可以用 `request_input` 请成员[填写](api.md#input-requests)，Agent 只会读到调用是否成功。

Agent 因缺少角色、机器或密码库条目被拒绝时，可以用 `request_access` 提出申请，由[有权授权的人](api.md#access-requests)处理。所有者[允许它查看名称](../guide/access-requests.md#agent)后，`list_secrets` 加上 `directory`，以及 `list_machines`，会在 `may_ask_for` 里列出可以申请的内容。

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

在请求、登录、命令和文件里使用密钥而不读取，见[密码库](vault.md#use)。Agent 自己终端里的程序用 [`beacon vault run`](vault.md#vault-run)。

<McpTools area="vault" />

## API {#api}

<McpTools area="api" />

## 提示词 {#prompts}

<McpTools>
<template #triage_alert>查看告警的依据和相关机器，留下排查结论</template>
<template #verify_recovery>让所有拨测节点再检测一次，确认已经恢复</template>
</McpTools>
