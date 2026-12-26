# Authorise an agent

Each agent you connect to Beacon, such as Claude Code or Codex, has an identity of its own. You set its permissions, the machines it can log in to and an expiry, and within those it takes over your work on alerts and machines. When a team connects several agents, each keeps its own access, and what it does is recorded under its own name.

A connected agent works when you ask it to. To have it start when an alert fires, add a [self-healing rule](agent-alerts.md#start), which starts it.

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

4. Back in Claude Code, give it something to do, for example: "List the machines in Beacon, and check how much disk web-1 has left."

Other clients sign in on the same page:

| Client | Add | Sign in |
| --- | --- | --- |
| Codex | `codex mcp add beacon --url https://beacon.example.com/mcp` | `codex mcp login beacon` |
| Cursor | Put `{"mcpServers": {"beacon": {"url": "https://beacon.example.com/mcp"}}}` in `~/.cursor/mcp.json` | In its MCP settings |
| Any other | The address `https://beacon.example.com/mcp` | As the client asks |

A program that cannot open a web page, such as a script on a server, needs a token instead. Under **User management › Agents**, click **New agent** and choose **Token** under **How it connects**.

For an agent to use Kubernetes clusters with `kubectl`, give it a token as well, because access granted in the browser does not cover clusters.

## Let an agent use the vault {#secrets}

When an agent needs something from the vault, you give it access, and each agent's access is its own.

Open the item in the **Vault** and open **Access**. Under **Agent**, enter the agent's name as it was on the page where you allowed it, for example `claude-code`. Choose a permission and for how long, then click **Give access**.

![An item's Access, being given to an agent](/media/guide/agent-secret-en.webp)

- **View without secrets** is enough when a request, a command on a machine or a configuration file needs the secret. Beacon [puts it in](../reference/vault.md#use), and the agent receives the result.
- **View** also lets the agent read secrets, and every read is recorded.
- **Edit** and **Manage** let it [look after the items](../reference/vault.md#agents) for you.

For a whole collection or **My vault**, click the edit button beside its name and use **Agents** there.

## Fill in a value for an agent {#inputs}

An agent that sets something up for you may need a password or a webhook address. It asks for it with an input request, and you enter the value on a page of Beacon instead of in the conversation.

1. Open the address the agent gives you. You also find the request under **To handle** on the overview and, when Beacon can send email, in your mailbox.
2. Read **Request** and **Body**, and check under each field where the value goes. The agent may be able to read there what the request stores.
3. Enter the value and click **Submit values**. To refuse, click **Decline request**. The agent reads your note.

The request is then made with the agent's permissions, and the result it reads leaves the value out. You have 7 days, and an owner can fill it in too.

## See what an agent did {#review}

Open **User management › Agents**, open the agent, and choose **Timeline** from its **⋯** menu. The commands it ran, the files it changed and the sessions it opened are listed in order, and you can replay the sessions.

![An agent's page with its role and what it may do now](/media/guide/agent-page-en.webp)

## Withdraw an agent's access {#stop}

Choose one of these, depending on how much you want to stop:

- **Keep it off the machines**: on the agent's page, click **Edit** and choose **No machines**. Any session it has open is closed immediately.
- **Disconnect it completely**: on the agent's page, click **Revoke** under **Credentials**. To reconnect, it has to sign in and be allowed again.
- **Stop everyone**: under **Bastion › SSH access**, click **Pause all SSH access**. This [pauses](access.md#stop) people as well.

## Next {#next}

- [Let an agent handle alerts](agent-alerts.md)
- [Limit the machines the agent can reach](access.md)
- [See the MCP tools](../reference/mcp.md)
