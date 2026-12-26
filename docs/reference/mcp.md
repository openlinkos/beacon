---
description: "The tools an agent has on Beacon's MCP server, with their arguments and scopes."
pageClass: rf-page
---

<script setup>
import McpTools from '../.vitepress/reference/McpTools.vue'
</script>

# MCP tools

| | |
| --- | --- |
| Address | `https://beacon.example.com/mcp`, streamable HTTP |
| Connect a client | [Agents](../guide/agents.md) |
| Sign in | OAuth in the browser, or `Authorization: Bearer …` with an agent's token |
| Answer | JSON. `untrusted` names the fields with text from outside. An agent reads them as data |
| Error | `isError`. The text says what to do, and often begins with a [code](api.md#error-codes) |
| An agent's run | Tools that change something accept `run` and `reason`, and `get_timeline` can then find what the run did. The headers `X-Beacon-Run` and `X-Beacon-Reason` do the same |

For Kubernetes, use [kubectl](../guide/kubernetes.md). People, agents, access rules and settings have no tools. An agent whose [role](permissions.md#presets) allows it manages them over the [REST API](api.md) with its token.

To [import](api.md#import) passwords, an agent sends the file from its disk to the REST API, so that the secrets in it stay out of the conversation.

When a call of the REST API needs a value the agent should not see, `request_input` has a person [fill it in](api.md#input-requests).

## Identity {#identity}

<McpTools area="identity" />

## Overview {#overview}

<McpTools area="overview" />

## Alerts {#alerts}

<McpTools area="alerts" />

## Monitors {#monitors}

<McpTools area="monitors" />

## Machines {#machines}

<McpTools area="machines" />

## Sessions {#sessions}

<McpTools area="sessions" />

## Vault {#vault}

<McpTools area="vault" />

## Prompts {#prompts}

<McpTools>
<template #triage_alert>Read an alert's evidence, look at its machines and leave a note</template>
<template #verify_recovery>Have every location check again, to see that it recovered</template>
</McpTools>
