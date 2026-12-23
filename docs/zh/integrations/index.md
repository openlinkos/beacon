---
sourceHash: sha256-b9e3fdc1
---

# 接入

## Agent 客户端 {#agent-clients}

人可以授权 Agent 接替自己的工作。Agent 通过 MCP 或 REST API 连接 Beacon，权限不超过授权人的角色。交互式客户端用 MCP 的 OAuth 在浏览器里登录，后台程序用令牌。

1. [Claude Code](claude-code.md)
2. [Codex](codex.md)
3. [Cursor](cursor.md)
4. [其他 MCP 客户端](mcp-clients.md)
5. [后台运行 Agent](headless.md)：令牌、`beacon-oncall`
6. [告警处理提示词](on-call-prompt.md)

## 通知 {#events-and-notifications}

1. [通过 Webhook 通知 Agent](webhooks.md)
2. [GitHub Actions](github-actions.md)
3. [部署事件](change-events.md)：来自 CI 和 Flux
4. [配置飞书应用](feishu.md)
5. [通过 Webhook 接收告警](notification-webhook.md)
6. [将告警发送到 Slack](slack.md)

什么情况下通知 Agent，见[故障自愈](../guide/on-call.md#wake-an-agent)。请求的每个字段见 [Webhook 参考](../reference/webhooks.md)。
