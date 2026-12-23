# Cursor

Put this in Cursor's MCP configuration, or add it from Cursor's settings, under **MCP**. The global file adds Beacon everywhere. The file in a project's `.cursor/` directory adds it to that project only.

::: code-group

```json [~/.cursor/mcp.json]
{
  "mcpServers": {
    "beacon": {
      "url": "https://status.example.com/mcp"
    }
  }
}
```

```json [.cursor/mcp.json]
{
  "mcpServers": {
    "beacon": {
      "url": "https://status.example.com/mcp"
    }
  }
}
```

:::

## Sign in

On the first connection, Cursor opens Beacon's consent page: [Allow it on Beacon's consent page](claude-code.md#allow-it-on-beacons-consent-page) says how to fill it in. The agent is named `cursor` unless you name it otherwise.

The redirect address is a `localhost` port on your machine for the desktop app, and an `https` address on `www.cursor.com` from the web.

To revoke the sign-in, open the agent's page in the console and choose **Revoke** under **Credentials › OAuth sign-ins**.

## Or send a token

To connect without OAuth, make a token on the console's **Agents** page or with `beacon agent add` ([Run agents in the background](headless.md#make-an-agent-and-its-token)), and add it to the configuration:

```json
{
  "mcpServers": {
    "beacon": {
      "url": "https://status.example.com/mcp",
      "headers": { "Authorization": "Bearer ${env:BEACON_TOKEN}" }
    }
  }
}
```

Cursor fills `${env:…}` from your environment, so the token itself stays out of the file.
