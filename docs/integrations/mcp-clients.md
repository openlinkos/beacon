# Other MCP clients

Beacon's MCP server speaks streamable HTTP at `/mcp`, stateless, so any client that speaks MCP over HTTP reaches it. In VS Code, for example, put this in `.vscode/mcp.json`:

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

There are two ways, and a client needs either one of them:

- **MCP's OAuth**, for a client that implements it (Claude Code, Codex and Cursor do; see their pages). Beacon publishes the protected-resource metadata of `/mcp` and the authorization server's metadata (RFC 9728, RFC 8414). It registers clients dynamically as public clients (RFC 7591), with redirect URIs on the loopback interface or `https`. Each address, and each IPv6 /64, registers at most 10 clients in 10 minutes; a registration never used to sign in is forgotten after a day, and the oldest of those makes room when the table is full. A registration made in the last 10 minutes, or whose consent page a person opened in that time, is kept: its sign-in may be under way. A client may name its client ID metadata document instead, which Beacon fetches only once a person has signed in to answer the request. It takes the authorization-code flow with PKCE (`S256`). The consent page asks what the agent may do: the same four things as for Claude Code ([Allow it on Beacon's consent page](claude-code.md#allow-it-on-beacons-consent-page)).
- **A token in the header**, `Authorization: Bearer lbt_…`, for everything else: a script, a CI job, a client without OAuth. The token is one of your agents' credentials, and it renews itself ([Headless agents and CI](headless.md#make-an-agent-and-its-token)). An OAuth access token (`lba_…`) is accepted wherever a bearer token is, so a client that has signed in can also use it as a header.

## Check it works

Ask Beacon who the token acts for:

```bash
curl -H "Authorization: Bearer lbt_…" https://status.example.com/api/v1/me
```

The answer is who the token acts for, as its holder sees it. The MCP tool `whoami` says the same. MCP itself answers plain JSON-RPC over `POST /mcp`, so you can call a tool by hand before any client is set up:

```bash
curl -H "Authorization: Bearer lbt_…" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "run_command", "arguments": {"machine": "edge-1", "command": "hostname"}}}' \
  https://status.example.com/mcp
```

The result's `structuredContent` has the command's `stdout`, its `exit_code` and the `session` it is recorded as, which **Sessions** replays.

Every tool takes a scope, checked on every call, and every call is recorded. [MCP tools](../reference/mcp.md) lists them all with what they need.
