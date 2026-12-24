# Authorise an agent

Once an agent such as Claude Code or Codex is connected to Beacon, it can check alerts, log in to machines and run commands for you, within the limits you set. Everything it does is recorded, and you can withdraw its access at any time.

## Connect Claude Code {#connect}

1. Click your initial at the top right, open **Personal settings › MCP**, copy the Claude Code command and run it in a terminal:

   ```bash
   claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
   ```

2. Then sign in:

   ```bash
   claude mcp login beacon
   ```

3. A page opens in your browser. **Agent name** is already filled in from the client, for example `claude-code`, and you can change it. Choose its **Permissions**, the **Machines** it can use and how long it is **Valid for**, then click **Allow**.

   ![The page that asks what the agent may do, on which machines and for how long](/media/guide/agent-consent-en.webp)

4. Back in Claude Code, try it. For example, ask: "List the machines in Beacon, and check how much disk web-1 has left."

Other clients work the same way, and signing in opens the same page:

| Client | Add | Sign in |
| --- | --- | --- |
| Codex | `codex mcp add beacon --url https://beacon.example.com/mcp` | `codex mcp login beacon` |
| Cursor | Put `{"mcpServers": {"beacon": {"url": "https://beacon.example.com/mcp"}}}` in `~/.cursor/mcp.json` | In its MCP settings |
| Any other | The address `https://beacon.example.com/mcp` | As the client asks |

A program that cannot open a web page, such as a script on a server, needs a token instead. Under **User management › Agents**, click **New agent** and choose **Token** under **How it connects**.

An agent that signed in through the browser cannot use Kubernetes clusters. To let an agent use `kubectl`, give it a token as well.

## Let it use items in the vault {#secrets}

An agent can only use the items you have explicitly given it.

Open the item in the **Vault** and unfold **Access**. Under **Agent**, enter the agent's name, the one on the page where you allowed it, for example `claude-code`. Choose what it may do and for how long, then click **Give access**.

![An item's Access, being given to an agent](/media/guide/agent-secret-en.webp)

There are two kinds of access:

- **Use without seeing** is for API credentials. Beacon adds the secret and sends the request, and the agent gets only the result. It never sees the secret.
- **Read the secrets** is for the other kinds of item. The agent can read the contents, and every read is recorded.

## See what it did {#review}

Open **User management › Agents**, open the agent, and choose **Timeline** from its **⋯** menu. The commands it ran, the files it changed and the sessions it opened are listed in order, and you can replay the sessions.

![An agent's page with its role and what it may do now](/media/guide/agent-page-en.webp)

## Pause it or end its access {#stop}

Pick the one that goes as far as you need:

- **Keep it off the machines**: on the agent's page, click **Edit** and choose **No machines**. Any session it has open is closed immediately.
- **Disconnect it completely**: on the agent's page, click **Revoke** under **Credentials**. It has to sign in and be allowed again before it can reconnect.
- **Stop everyone**: under **Bastion › SSH access**, click **Pause all SSH access**. Note that this [pauses](access.md#stop) people as well.

## Next {#next}

- [Let an agent handle alerts](agent-alerts.md)
- [Limit the machines it can use](access.md)
- [MCP tools](../reference/mcp.md)
