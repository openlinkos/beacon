---
sourceHash: sha256-0dac4ce6
---

# 其他 MCP 客户端

Beacon 的 MCP server 走流式 HTTP，地址是 `/mcp`，无状态，所以凡是会说 MCP over HTTP 的客户端都能连。以 VS Code 为例，把下面这段写进 `.vscode/mcp.json`：

```json
{
  "servers": {
    "beacon": {
      "type": "http",
      "url": "https://status.example.com/mcp",
      "headers": { "Authorization": "Bearer lbt_…" }
    }
  }
}
```

## 客户端怎样登录 {#how-a-client-signs-in}

登录有两条路，客户端走其中一条即可：

- **MCP 的 OAuth**，给实现了它的客户端（Claude Code、Codex 和 Cursor 都有，见各自页面）。Beacon 发布 `/mcp` 的受保护资源元数据和授权服务器元数据（RFC 9728、RFC 8414）。它把客户端动态注册为公开客户端（RFC 7591），回调地址只收本机回环或 `https` 的。每个地址、每个 IPv6 /64 在 10 分钟内最多注册 10 个客户端；从未用于登录的注册一天后被遗忘，注册表满时最早的那条为新注册腾出位置。10 分钟内新建的注册，或者 10 分钟内有人打开过它授权页面的注册，不会被挤掉：它的登录可能正在进行。客户端也可以改为给出它的客户端 ID 元数据文档，Beacon 只在有人登录控制台来回应这次请求之后才去抓取。授权码流程带 PKCE（`S256`）。授权页面问 Agent 可以做什么：和 Claude Code 相同的四件事（见[在 Beacon 的授权页面上允许它](claude-code.md#allow-it-on-beacons-consent-page)）。
- **放在请求头里的令牌**，`Authorization: Bearer lbt_…`，其余一切用它：脚本、CI 任务、没有 OAuth 的客户端。令牌是你的某个 Agent 的凭据，而且会自行续期（[无头 Agent 与 CI](headless.md#make-an-agent-and-its-token)）。OAuth 访问令牌（`lba_…`）在凡收 bearer 令牌的地方都可用，所以登录过的客户端也可以把它放进请求头。

## 检查是否可用 {#check-it-works}

问 Beacon 这个令牌以谁的身份行事：

```bash
curl -H "Authorization: Bearer lbt_…" https://status.example.com/api/v1/me
```

回答的是这个令牌以谁的身份行事，内容是持有者看到的样子。MCP 工具 `whoami` 说的是同样的事。MCP 本身就是 `POST /mcp` 上的普通 JSON-RPC，所以在配好任何客户端之前，就可以手动调用工具：

```bash
curl -H "Authorization: Bearer lbt_…" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "run_command", "arguments": {"machine": "edge-1", "command": "hostname"}}}' \
  https://status.example.com/mcp
```

结果的 `structuredContent` 里有命令的 `stdout`、`exit_code`，以及它被记录成的 `session`，在**会话**里可以回放。

每个工具都要作用域，每次调用都检查，每次调用都有记录。[MCP 工具](../reference/mcp.md)列出了全部工具和它们需要什么。
