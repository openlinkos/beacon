# Supervise agents

The more agents work for a team, the more there is to review, and nobody reads every command. An agent with the role **Auditor** reads the records for you as they are made and raises an alert when something looks wrong. It cannot log in to machines, change anything or read what is kept in the vault.

## Set up a supervising agent {#set-up}

You need the role **Owner**, and a computer that stays on, as for [an agent that handles alerts](agent-alerts.md#start). Beacon must be able to reach its port 17007.

1. Under **User management › Agents**, click **Connect agent**. Choose **Command line** under **Client** and **Auditor** under **Role**, enter a name, for example `supervisor`, and click **Connect agent**. The token is shown only once, so copy it now.

   ![The Connect agent dialog with the command line and the role Auditor](/media/guide/agent-auditor-en.webp)

2. On that computer, [unpack `beacon-oncall`](agent-alerts.md#start) in a new folder and save the token there as the file `token`.

3. On the agent's page, click **Set callback** and enter `http://ADDRESS_OF_THIS_COMPUTER:17007` under **URL**. Each call starts the agent once, so tick only what it should review. Click **Save**. The signing secret is shown only once: save it in the same folder as the file `secret`.

   ![The Activity callback dialog with an address and what is sent](/media/guide/agent-callback-en.webp)

4. In that folder, start `beacon-oncall`:

   ```bash
   BEACON_TOKEN_FILE=$PWD/token ./beacon-oncall -secret-file secret -log-dir logs \
     -run-activity contrib/oncall/claude-code.sh
   ```

5. On the agent's page, click **Edit** beside **Activity callback**, then **Send a test**. HTTP 200 means the address and the secret are right.

From now on Claude Code reviews what people and other agents do, seconds after it is recorded. An alert it raises reaches the recipients like any other:

![An alert that the agent supervisor raised about another agent](/media/guide/alert-raised-en.webp)

To say what counts as wrong in your team, add it to `contrib/oncall/supervise.md`.

## Review on a schedule instead {#poll}

An agent that Beacon cannot call can ask for what is new. Give it this task, for example every hour:

```
With Beacon's call_api, read what is new in /api/v1/commands, /api/v1/file-transfers, /api/v1/audit and /api/v1/sign-ins.
Set after to that list's value in resume.txt, or to an hour ago when there is none. Read on while more is true.
Keep each list's resume in resume.txt. Raise an alert if something is wrong.
```

With `resume`, each run [continues where the last one ended](../reference/webhooks.md#after) and misses nothing.

## Disable an agent {#disable}

When an alert is about an agent, open that agent from the alert's page and click **Disable**. Its sessions close at once, its tokens and keys are refused, and the jobs and self-healing rules it saved stop. **Enable** gives everything back.

## Alerts from Beacon itself {#security-alerts}

Beacon also raises an alert when someone is given the role **Owner**, when sign-ins fail repeatedly, when an agent reads many secrets, and when a service gives a secret back to whoever used it. The [exact limits](../reference/metrics.md#security-alerts) are fixed. Turn each on or off in **Monitoring › Notification rules** under **Security alerts**.

## Next {#next}

- [See what an agent did](agents.md#review)
- [Choose who is notified](notifications.md)
- [Read what a callback sends](../reference/webhooks.md#activity)
