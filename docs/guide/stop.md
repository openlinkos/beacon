# Pause access

Stop one agent, or pause all access through the bastion, for people and agents.

People can stop their own agents. Stopping someone else's agent, or a person, takes an owner account. Pausing takes a role that gives `machines:write` ([Invite your team](people.md)). The commands run on the centre, as `docker exec beacon beacon …` in the reference deployment.

## Stop one agent {#stop-one-agent}

| Switch | How | What closes |
| --- | --- | --- |
| Revoke a token | **Revoke** under **Credentials** on the agent's page, or `beacon token revoke NAME`. **Revoke** in a token's **…** menu on **Tokens** does the same for a token that reaches machines, for a person with `machines:write` who holds everything the token holds ([Deleting tokens](../reference/permissions.md#deleting-tokens)) | The token is refused from its next request on. What was opened with it (connections, forwarded ports, tool calls) closes at once, and the keys the agent registered with it go |
| Revoke an OAuth sign-in | **Revoke** under **Credentials › OAuth sign-ins** on the agent's page, or the client logging out (`claude mcp logout beacon`) | The same, for what that sign-in opened. The client has to sign in again |
| Remove an SSH key | **Remove** under **Credentials › SSH keys** on the agent's page, or `DELETE /api/v1/agents/{name}/ssh-keys` | The connections signed in with that key close |
| Delete the agent | **… › Delete agent** on its page, or `beacon agent remove NAME` | All its credentials (tokens, sign-ins, keys) and what they had open. What it did stays on record |
| Narrow the agent | On its page, choose **Edit** and take a machine away (or `beacon agent machines` on the centre), or choose a **Preset** without `machines:ssh`. An access rule that names it is narrowed, disabled or removed on **Access rules** or with `beacon access` | What it has open on the machines it may no longer reach closes. The rest keeps working |
| Stop a person's SSH key | **Remove** under **SSH keys** on **My account** | Connections signed in with that key close |
| Stop the owner | **… › Disable**, or **Edit** and a lower **Role**, on the person's page in **People**, or `beacon user disable NAME` or `beacon user role NAME viewer` ([Change a role, disable someone](people.md#change-a-role-disable-someone)) | SSH connections from the person and their agents close. Disabling the person ends their console sign-ins, too |

Revoking a token also ends the console sessions signed in with it.

To stop one session rather than the agent, choose **End session** on the session's page, or run `beacon ssh terminate SESSION -reason TEXT` ([Sessions](machines.md#sessions)).

What the agent did (sessions, recordings, notes) stays for `ssh.keep` (180 days). The audit log has each switch used (`revoke_token`, `ssh_pause`, `user_disable`).

Beacon checks every minute for expired credentials, and closes what they have open.

## Pause all access {#pause-the-whole-channel}

A pause closes the open sessions of people and agents at once and refuses new ones until it is resumed. Pause with **Pause all SSH access** in **Bastion › SSH access**, the command line or the API. Operators see this page with its state and the button; owners also have its settings there. Only a person (**Resume SSH access** there or on **Machines**, or the API) or `beacon ssh resume` on the host resumes: an agent or a token that asks is refused with `ssh.resume_forbidden`.

```bash
docker exec beacon beacon ssh pause     # or: ssh resume
```

You will see `access to machines is paused since …`. `ssh status` shows whether access is paused.

While access is paused:

- ssh, a person's or an agent's, gets `beacon: access to machines is paused since …; a person resumes it with beacon ssh resume`;
- the MCP tools and the API are refused with the same words;
- `kubectl` through Beacon is refused with `kube.paused`, and so are the databases Beacon keeps the logins of, with the words above;
- monitoring is not touched.

The API is `POST /api/v1/ssh/pause` and `/resume`. Both need `machines:write`, and both are audited and echoed to the alert chat.

## Check it

1. **Pause access and ask an agent to run a command.** It is refused with the words above.
2. **Resume, then revoke a token an agent holds.** Its open session is marked ended on the **Sessions** page.

When an agent cannot reach a machine for another reason, see [The agent cannot reach a machine](../self-hosting/troubleshooting.md#the-agent-cannot-reach-a-machine).

## Next

- [Invite your team](people.md)
- [Manage machines](machines.md)
- [The console](console.md)
