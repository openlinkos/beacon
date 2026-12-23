---
sourceHash: sha256-ac59e596
---

# 其他 MCP 客户端

Beacon 的 MCP server 地址是 `/mcp`，使用 streamable HTTP，无状态。以 VS Code 为例，写进 `.vscode/mcp.json`：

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

- **MCP 的 OAuth**：用于支持它的客户端，例如 Claude Code、Codex 和 Cursor。授权时要填写的内容见[授权页面](claude-code.md#allow-it-on-beacons-consent-page)。
  - Beacon 发布受保护资源元数据和授权服务器元数据（RFC 9728、RFC 8414），使用带 PKCE（`S256`）的授权码流程。
  - 客户端可以动态注册为公开客户端（RFC 7591），也可以给出客户端 ID 元数据文档；文档在有人登录控制台处理这次请求后才会抓取。
  - 回调地址只能是本机回环地址或 `https`。
  - 每个地址（IPv6 按 /64）10 分钟内最多注册 10 个客户端。从未用于登录的注册一天后删除；注册表满时先删其中最早的，10 分钟内新建的或有人打开过授权页面的除外。
- **请求头里的令牌**：`Authorization: Bearer lbt_…`，用于脚本、CI 任务和不支持 OAuth 的客户端。令牌属于你的某个 Agent（[后台运行 Agent](headless.md#make-an-agent-and-its-token)）。OAuth 访问令牌（`lba_…`）也可以放在请求头里。

## 检查是否可用 {#check-it-works}

查看令牌对应的身份，MCP 工具 `whoami` 返回同样的内容：

```bash
curl -H "Authorization: Bearer lbt_…" https://status.example.com/api/v1/me
```

用 JSON-RPC 直接调用一个工具：

```bash
curl -H "Authorization: Bearer lbt_…" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "run_command", "arguments": {"machine": "edge-1", "command": "hostname"}}}' \
  https://status.example.com/mcp
```

结果的 `structuredContent` 里有命令的 `stdout`、`exit_code` 和 `session`，可以在**会话**里回放。

每个工具需要的作用域见 [MCP 工具](../reference/mcp.md)。
