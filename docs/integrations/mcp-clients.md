# Other MCP clients

Beacon's MCP server speaks streamable HTTP at `/mcp`, stateless. In VS Code, for example, put this in `.vscode/mcp.json`:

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

## How a client signs in

- **MCP's OAuth**, for a client that implements it, such as Claude Code, Codex and Cursor. [Allow it on Beacon's consent page](claude-code.md#allow-it-on-beacons-consent-page) says what the person fills in.
  - Beacon publishes the protected-resource metadata and the authorization server's metadata (RFC 9728, RFC 8414), and takes the authorization-code flow with PKCE (`S256`).
  - A client registers dynamically as a public client (RFC 7591), or names its client ID metadata document, which Beacon fetches only once a person has signed in to answer the request.
  - Redirect URIs are on the loopback interface or `https`.
  - Each address, and each IPv6 /64, registers at most 10 clients in 10 minutes. A registration never used to sign in is forgotten after a day, and the oldest of those makes room when the table is full, except one made, or whose consent page a person opened, in the last 10 minutes.
- **A token in the header**, `Authorization: Bearer lbt_…`, for a script, a CI job or a client without OAuth. The token is one of your agents' credentials ([Run agents in the background](headless.md#make-an-agent-and-its-token)). An OAuth access token (`lba_…`) is accepted in the header too.

## Check it works

Ask Beacon who the token acts for; the MCP tool `whoami` says the same:

```bash
curl -H "Authorization: Bearer lbt_…" https://status.example.com/api/v1/me
```

Call a tool by hand, as plain JSON-RPC:

```bash
curl -H "Authorization: Bearer lbt_…" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "run_command", "arguments": {"machine": "edge-1", "command": "hostname"}}}' \
  https://status.example.com/mcp
```

The result's `structuredContent` has the command's `stdout`, its `exit_code` and the `session` it is recorded as, which **Sessions** replays.

[MCP tools](../reference/mcp.md) lists the scope each tool needs.
