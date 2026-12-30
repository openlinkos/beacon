# Let an agent handle alerts

Once [Claude Code is connected](agents.md), you can ask it to handle an alert as soon as one arrives:

```
Handle the alerts firing in Beacon, and leave the cause and the outcome as a note.
```

## Start it automatically {#start}

What starts an agent when an alert fires is a self-healing rule: the rule sends an HTTP callback to a computer, where `beacon-oncall` receives it and starts Claude Code. So you need a macOS or Linux computer that stays on, with Claude Code signed in. It must be able to open Beacon's **Public address** (under **System settings**), and Beacon must be able to reach its port 17007.

1. Under **User management › Agents**, click **Connect agent**, so that the agent the rule starts has an identity of its own. Choose **Command line** under **Client**, enter a name, choose the machines it can log in to under **Machines**, then click **Connect agent**. The **Token** is shown only once, so copy it now.

2. On that computer, copy the link of the `beacon-oncall` for its system from the [releases page](https://github.com/openlinkos/beacon/releases). Unpack it in a new folder and save the token there as the file `token`:

   ```bash
   mkdir ~/beacon-agent && cd ~/beacon-agent
   curl -fsSL LINK | tar -xz
   echo 'TOKEN' > token
   ```

3. Back in the console, open **Monitoring › Self-healing** and click **Add rule**. Enter a name, choose **HTTP callback** under **Kind**, and enter `http://ADDRESS_OF_THIS_COMPUTER:17007` under **URL**. Click **Generate** beside **Signing secret**. The secret is also shown only once, so copy it, save it in the same folder as the file `secret`, then click **Save**.

4. In that folder, start `beacon-oncall`:

   ```bash
   BEACON_TOKEN_FILE=$PWD/token ./beacon-oncall -secret-file secret -log-dir logs \
     -run contrib/oncall/claude-code.sh
   ```

   Leave this terminal open. Closing it stops `beacon-oncall`.

5. In the rule's **⋯** menu, click **Edit**, then **Send a test**. HTTP 200 means the address and the secret are right. A 401 means the `secret` file differs from the rule's secret.

From now on, the rule starts Claude Code when a critical alert fires. It reads what each probe location saw, checks the machines this agent was granted, and writes its findings and conclusion as notes on the alert:

![An alert's response record with an agent's finding and conclusion](/media/guide/alert-agent-en.webp)

The recipients are notified as usual, because the agent's instructions tell it not to acknowledge the alert. Every command the agent runs can be [replayed](sessions.md), and each run's output is in the `logs` folder.

## Adjust how the agent works {#adjust}

- **Notes in another language**: add a line saying so at the end of `contrib/oncall/prompt.md`. Change how it investigates in the same file.
- **Let the agent acknowledge alerts**: this pauses notifications for 4 hours, as when a person acknowledges. Remove the rule that begins with “Do not acknowledge” from the same file.
- **Codex instead of Claude Code**: replace `claude-code.sh` with `codex.sh` in the command.
- **Only some alerts**: edit the rule and choose the **Severity** and the **Services**.

If Beacon cannot reach your computer, start the agent with a [GitHub workflow](../reference/webhooks.md#github) instead.

## Next {#next}

- [Run a job when something fails](healing.md)
- [See what the agent did, or pause it](agents.md#review)
- [See the options of beacon-oncall](../reference/webhooks.md#beacon-oncall)
