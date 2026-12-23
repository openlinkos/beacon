# Authorise an agent

## Connect Claude Code {#connect}

1. Press your initial at the top right, open **Personal settings › MCP**, and copy the command into a terminal:

   ```bash
   claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
   ```

2. Sign in:

   ```bash
   claude mcp login beacon
   ```

3. In the page that opens, choose the **Permissions**, the **Machines** and how long it is **Valid for**, and press **Allow**.

   ![The page that asks what the agent may do, on which machines and for how long](/media/guide/agent-consent-en.webp)

4. Ask Claude Code: "List the machines in Beacon, and check how much disk web-1 has left."

Other clients are added like this. Signing in opens the same page.

| Client | Add | Sign in |
| --- | --- | --- |
| Codex | `codex mcp add beacon --url https://beacon.example.com/mcp` | `codex mcp login beacon` |
| Cursor | Put `{"mcpServers": {"beacon": {"url": "https://beacon.example.com/mcp"}}}` in `~/.cursor/mcp.json` | In its MCP settings |
| Any other | The address `https://beacon.example.com/mcp` | As the client asks |

A program that cannot open a web page uses a token. Under **User management › Agents**, press **New agent** and choose **Token** under **How it connects**.

## Give it a secret {#secrets}

Open the item in the **Vault** and unfold **Access**. Enter the agent, choose what it may do and for how long, and press **Give access**.

![An item's Access, being given to an agent](/media/guide/agent-secret-en.webp)

- **Use without seeing** is for API credentials. Beacon sends the request, and the agent never sees the secret.
- **Read the secrets** is for the other items. Every reading is recorded.

## See what it did {#review}

Open the agent under **User management › Agents**, and in its **⋯** menu press **Timeline**. The commands it ran, the files it changed and its sessions are there, and you can replay the sessions.

![An agent's page with its role and what it may do now](/media/guide/agent-page-en.webp)

## Pause it or end its access {#stop}

- **Keep it off the machines**: press **Edit** on the agent's page and choose **No machines**. Its open sessions close at once.
- **Disconnect it**: press **Revoke** under **Credentials**.
- **Stop everything**: press **Pause all SSH access** under **Bastion › SSH access**. This pauses people too.

## Next {#next}

- [Let an agent handle alerts](agent-alerts.md)
- [Limit the machines](access.md)
- [MCP tools](../reference/mcp.md)
