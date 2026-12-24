# Authorise an agent

An agent connected to Beacon, such as Claude Code or Codex, can check alerts, log in to machines and run commands for you, within what you authorise. Every step it takes is recorded, and you can withdraw its access at any time.

## Connect Claude Code {#connect}

1. Click your initial at the top right, open **Personal settings › MCP**, copy the Claude Code command and run it in a terminal:

   ```bash
   claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
   ```

2. Sign in:

   ```bash
   claude mcp login beacon
   ```

3. A page opens in your browser. **Agent name** is filled in from the client, for example `claude-code`, and you can change it. Choose its **Permissions**, the **Machines** it can use and how long it is **Valid for**, then click **Allow**.

   ![The page that asks what the agent may do, on which machines and for how long](/media/guide/agent-consent-en.webp)

4. Back in Claude Code, try it: "List the machines in Beacon, and check how much disk web-1 has left."

Other clients sign in on the same page:

| Client | Add | Sign in |
| --- | --- | --- |
| Codex | `codex mcp add beacon --url https://beacon.example.com/mcp` | `codex mcp login beacon` |
| Cursor | Put `{"mcpServers": {"beacon": {"url": "https://beacon.example.com/mcp"}}}` in `~/.cursor/mcp.json` | In its MCP settings |
| Any other | The address `https://beacon.example.com/mcp` | As the client asks |

A program that cannot open a web page, such as a script on a server, needs a token instead. Under **User management › Agents**, click **New agent** and choose **Token** under **How it connects**.

An agent that signed in through the browser cannot use Kubernetes clusters. For `kubectl`, give it a token as well.

## Let it use items in the vault {#secrets}

An agent can use only the items you have explicitly given it access to.

Open the item in the **Vault** and open **Access**. Under **Agent**, enter the agent's name as it was on the page where you allowed it, for example `claude-code`. Choose what it can do and for how long, then click **Give access**.

![An item's Access, being given to an agent](/media/guide/agent-secret-en.webp)

There are two kinds of access:

- **Use without seeing** is for API credentials. Beacon adds the secret and sends the request, and the agent gets only the result.
- **Read the secrets** is for the other types of item. The agent can read the contents, and every read is recorded.

## See what it did {#review}

Open **User management › Agents**, open the agent, and choose **Timeline** from its **⋯** menu. The commands it ran, the files it changed and the sessions it opened are listed in order, and you can replay the sessions.

![An agent's page with its role and what it may do now](/media/guide/agent-page-en.webp)

## Pause it or end its access {#stop}

Choose one of these, depending on how much you want to stop:

- **Keep it off the machines**: on the agent's page, click **Edit** and choose **No machines**. Any session it has open is closed immediately.
- **Disconnect it completely**: on the agent's page, click **Revoke** under **Credentials**. To reconnect, it has to sign in and be allowed again.
- **Stop everyone**: under **Bastion › SSH access**, click **Pause all SSH access**. This [pauses](access.md#stop) people as well.

## Next {#next}

- [Let an agent handle alerts](agent-alerts.md)
- [Limit the machines the agent can reach](access.md)
- [See the MCP tools](../reference/mcp.md)
