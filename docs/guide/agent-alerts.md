# Let an agent handle alerts

Once [Claude Code is connected](agents.md), ask it when something fails:

```
Handle the alerts firing in Beacon, and leave the cause and the outcome as a note.
```

## Start it by itself {#start}

You need a macOS or Linux computer that stays on, with Claude Code signed in. It must reach Beacon, and Beacon must reach its port 17007.

1. Under **User management › Agents**, press **New agent**. Choose **Token** under **How it connects**, and the machines it may use.

2. From the [releases page](https://github.com/openlinkos/beacon/releases), copy the link of the `beacon-oncall` for this computer. Unpack it in a new folder, and save the token there as `token`:

   ```bash
   mkdir ~/beacon-agent && cd ~/beacon-agent
   curl -fsSL LINK | tar -xz
   echo 'TOKEN' > token
   ```

3. Under **Monitoring › Self-healing**, press **Add rule** and choose the kind **HTTP callback**. The **URL** is `http://ADDRESS_OF_THIS_COMPUTER:17007`. Press **Generate**, save the **Signing secret** as the file `secret`, then press **Save**.

4. Start the receiver:

   ```bash
   BEACON_TOKEN_FILE=$PWD/token ./beacon-oncall -secret-file secret -log-dir logs \
     -run contrib/oncall/claude-code.sh
   ```

5. In the rule's **⋯** menu press **Edit**, then **Send a test**. When it answers HTTP 200, you are done.

Claude Code now starts at the next critical alert. It reads what each probe location saw, looks at the machines you gave it, and writes what it finds and its conclusion as notes on the alert:

![An alert's timeline with an agent's finding and conclusion](/media/guide/alert-agent-en.webp)

People are notified as before, and it is for them to acknowledge. Every command it runs can be [replayed](sessions.md).

## Adjust it {#adjust}

- **How it works**: edit `contrib/oncall/prompt.md`. To have its notes in another language, add a line that says so.
- **Codex instead**: put `codex.sh` in place of `claude-code.sh` in the command.
- **Only some alerts**: choose the **Severity** and the **Services** in the rule.

If Beacon cannot reach your computer, start the agent with a [GitHub workflow](../reference/webhooks.md#github).

## Next {#next}

- [Run a job when something fails](healing.md)
- [See what the agent did, or pause it](agents.md#review)
- [Settings of the receiver](../reference/webhooks.md#beacon-oncall)
