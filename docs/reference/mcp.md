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
| An agent's run | Tools that change something accept `run` and `reason`, and the headers `X-Beacon-Run` and `X-Beacon-Reason` do the same. `list_sessions` with `run` then finds the run's sessions, or with `commands` its commands. With `alert` it finds those of every run for that alert. `call_api` reads file transfers and the audit log with [the same filters](api.md#call) |

An agent whose [role](permissions.md#presets) allows it can set Beacon up and administer it from here. `get_setup` lists what is still missing, `search_api` finds the [route](api.md) for a task, and `call_api` sends the request with the agent's own permissions.

Recordings, attachments and the vault's [import](api.md#import) and export are files. `call_api` returns their address, and the agent sends the request from its own shell, so that the contents stay out of the conversation.

For Kubernetes, use [kubectl](../guide/kubernetes.md).

When a call of the REST API needs a value the agent should not see, `request_input` has a person [fill it in](api.md#input-requests). The agent then reads whether the call worked, never the value.

An agent that is refused for lack of a role, a machine or a vault item asks for it with `request_access`, and [whoever may give it](api.md#access-requests) grants it. Once its owner lets it [see the names](../guide/access-requests.md#agent), `list_secrets` with `directory` and `list_machines` list what it can ask for under `may_ask_for`.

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

To use a secret in a request, a sign-in, a command or a file without reading it, see [Vault](vault.md#use). For a program in the agent's own shell, it uses [`beacon vault run`](vault.md#vault-run).

<McpTools area="vault" />

## API {#api}

<McpTools area="api" />

## Prompts {#prompts}

<McpTools>
<template #triage_alert>Read an alert's evidence, look at its machines and leave a note</template>
<template #verify_recovery>Have every location check again, to see that it recovered</template>
</McpTools>
