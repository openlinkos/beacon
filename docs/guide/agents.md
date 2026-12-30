# Authorise an agent

Each agent you connect to Beacon, such as Claude Code or a chat bot, has an identity of its own. You choose its role, the machines and passwords it may use and until when, and within those it takes over your work on alerts and machines. What it does is recorded under its own name.

## Connect an agent {#connect}

1. Under **User management › Agents**, click **Connect agent**.

2. Choose the **Client**, the agent's **Role** and its **Machines**. Under **Vault**, choose what it may use, if anything, and under **Valid for** how long it keeps all this.

   ![The Connect agent dialog with a client, a role, machines and a collection](/media/guide/agent-connect-en.webp)

3. Click **Connect agent**, and paste what the next window shows where the client needs it:

   | Client | What to do |
   | --- | --- |
   | Claude Code, Codex | Run the command in a terminal. A page opens in your browser |
   | Cursor | Put the text in `~/.cursor/mcp.json` |
   | Another MCP client | Enter the address and the header in its MCP settings |
   | Command line | Use the token in scripts and with [kubectl](kubernetes.md), the SSH settings with `ssh` |

   ::: warning
   A token is shown only once. Copy it before you close the window.
   :::

4. For Claude Code and Codex, check in the browser that your agent is chosen, and click **Allow**. An agent with the role **Owner** you choose yourself.

   ![The page in the browser, with the agent to sign in as](/media/guide/agent-consent-en.webp)

5. Give the agent something to do, for example: "List the machines in Beacon, and check how much disk web-1 has left."

With **All machines, clusters and databases**, the agent reaches whatever you do, including what is added later. With **Selected machines**, clusters and databases need an [access rule](access.md) for it.

A connected agent works when you ask it to. To have it start when an alert fires, add a [self-healing rule](agent-alerts.md#start).

### Two ways to sign in {#sign-in}

The agent and its role are the same either way.

| | Browser sign-in | Token |
| --- | --- | --- |
| For | A client on a computer with a browser, or on a website | A bot, or a server without a browser |
| What to do | Choose the agent and how long on the page that opens. Nothing to copy | Copy it once into the client's MCP settings, as the header `Authorization: Bearer …` |
| Lasts | 1, 30 or 90 days, or **No end** | 1 to 365 days, or **No end** |

An MCP client that has only the address opens the page by itself. While the token in its header works, no page opens. You end either under **Credentials** on the agent's page, where **Edit** changes how long a token lasts.

## Connect a hosted chat bot {#hosted}

A bot on its provider's servers reaches Beacon over the internet, so give Beacon a [public HTTPS address](https.md) first. Then choose **Another MCP client**, and enter the **MCP address** and the header in the bot's settings, or the **Token** where it asks for that alone.

## Change what it may do {#change}

Open the agent under **User management › Agents**. **Basic** shows its display name, role, machines, vault access, visibility and end, and each is changed there. With a display name, alerts, messages and records show the agent under the name you call it by, and it signs in as before. A change takes effect on the agent's next request, without signing in again. An agent that needs more than it has can [request it](access-requests.md), and you grant it with one click.

![An agent's page with its role, machines and vault access](/media/guide/agent-page-en.webp)

## Let it use the vault {#secrets}

On the agent's page, click **Give access** beside **Vault** and choose a collection or **My vault**. For a single item, open it in the **Vault** and use **Access**.

**Use only** is enough when the agent has to sign in to a website, call an API or run a program with the secret: Beacon [puts it in](../reference/vault.md#use), and the value enters neither the conversation nor the records. An agent that sets out to get a secret it uses can still do so, so give it only items you would trust it with. Choose **View** when it needs the content itself, such as recovery codes. With the [other permissions](../reference/vault.md#agents) it looks after the items for you.

## Fill in a value for an agent {#inputs}

When an agent needs a password or a webhook address to set something up, it sends an input request, and you enter the value on a page of Beacon instead of in the conversation.

1. Open the address the agent gives you. You also find the request under **To handle** on the overview and, when Beacon can send email, in your mailbox.
2. Check what the request changes and which server the value is sent to. A warning tells you when the agent chose that server, any agent changed it in the last 7 days, the connection is not encrypted or verified, or the agent can read the value where it is kept.
3. Enter the value and click **Submit values**. To refuse, click **Decline request**. The agent reads your note.

The request is made with the agent's permissions, and the agent learns whether it worked, never the value. A refused value can be corrected, up to five times in all. If anything shown has changed since you opened the page, nothing is sent and you check it again. A request is open for 7 days.

## See what it did {#review}

Open **Bastion › Command records** and choose the agent under **Done by**. Each command unfolds to its output, and **Replay** shows it as it ran. With the same filter, **File transfers** shows the files the agent changed, and **Audits › Audit log** what it did in Beacon.

To see how it handled one alert, open **Agent runs** on the agent's page. Each run has the reason the agent gave and what it did.

## Withdraw its access {#stop}

- **Keep it off the machines**: click **Edit** beside **Machines** and choose **No machines**. Its open sessions are closed immediately.
- **Disconnect it completely**: click **Disable** on its page, and **Enable** to let it back in. **Delete agent** in the **⋯** menu is for good.
- **Stop everyone**: under **Bastion › SSH access**, click **Pause all SSH access**. This [pauses](access.md#stop) people as well.

## Next {#next}

- [Let an agent handle alerts](agent-alerts.md)
- [Grant what an agent requests](access-requests.md)
- [See the MCP tools](../reference/mcp.md)
