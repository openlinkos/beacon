# Integrations

## Agent clients {#agent-clients}

People can authorise agents to take over their work. An agent reaches Beacon over MCP or the REST API, and never does more than its person's role allows. An interactive client signs in through the browser with MCP's OAuth. A program that runs alone uses a token.

1. [Claude Code](claude-code.md)
2. [Codex](codex.md)
3. [Cursor](cursor.md)
4. [Other MCP clients](mcp-clients.md)
5. [Run agents in the background](headless.md): tokens and `beacon-oncall`
6. [The alert prompt](on-call-prompt.md)

## Notifications {#events-and-notifications}

1. [Notify agents by webhook](webhooks.md)
2. [GitHub Actions](github-actions.md)
3. [Deployment events](change-events.md): change events from CI and Flux
4. [Set up the Feishu app](feishu.md)
5. [Receive alerts by webhook](notification-webhook.md)
6. [Send alerts to Slack](slack.md)

For when agents are notified, see [Self-healing](../guide/on-call.md#wake-an-agent). For every field of a request, see the [Webhooks reference](../reference/webhooks.md).
