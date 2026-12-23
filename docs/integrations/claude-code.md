# Claude Code

1. **Add Beacon.** On the workstation where Claude Code runs:

   ```bash
   claude mcp add --transport http --scope user beacon https://status.example.com/mcp
   ```

2. **Sign in.** Run `/mcp` in Claude Code, choose `beacon` and authenticate. Or, from the shell, run `claude mcp login beacon`.
3. **Allow it.** The browser opens Beacon's consent page. Fill in the items below and choose **Allow**.

## Allow it on Beacon's consent page

If you are not signed in to the console, sign in first.

- **Agent name**: the agent you made earlier for this client, or a new name after it, such as `claude-code`. To reuse an agent made by hand or for another client, type its name. The name of another person's agent is refused.
- **Permissions**: the presets within your role. The strongest is chosen, or the strongest the client asked for. For an agent you reuse, none is stronger than the agent's own.
- **Machines**: all of them, or only the ones you tick. For an agent you reuse, only among its own.
- **Valid for**: 1 day, 30 days or 90 days; 30 by default.

Allow only a client you started signing in yourself. The client's name is what the client says about itself, so check its origin at the top of the page: the host of its metadata document (`claude.ai` for Claude Code), or when it registered itself. When the answer goes to a website rather than to a program on your machine, a warning names the site.

Once allowed, `/mcp` shows `beacon` connected. Allowing and denying are in the audit log (`oauth_allow`, `oauth_deny`), and allowing is echoed to the chat.

The access token is valid for an hour, and Claude Code refreshes it by itself. When the time you allowed is up, sign in again.

- **No browser at hand**, as over ssh: run `claude mcp login beacon --no-browser` in an interactive terminal, open the address it prints elsewhere, and paste in the address you are sent back to.
- **Signing out**: run `claude mcp logout beacon`, or **Revoke** it under **OAuth sign-ins** on the agent's page. `claude mcp remove beacon` alone does not revoke the tokens.
- **Using a token**: a server added with `--header "Authorization: Bearer …"` uses that token and never signs in with OAuth ([Run agents in the background](headless.md#make-an-agent-and-its-token)).

Claude Code's client ID metadata document is `https://claude.ai/oauth/claude-code-client-metadata`. It listens for the answer on `http://localhost:<port>/callback`.

What the agent may do is read afresh on every request: [What a sign-in may do](../guide/people.md#what-a-sign-in-may-do).

## Connect with your own ssh, scp and rsync

1. **Register a key for this agent.** On its workstation, make a dedicated key. Beacon accepts each SSH key fingerprint for one identity.

   ```bash
   mkdir -p -m 700 ~/.ssh
   ssh-keygen -t ed25519 -f ~/.ssh/beacon-claude-code
   ```

   Add the public key from `~/.ssh/beacon-claude-code.pub` on the agent's page in the console (**Credentials › Add SSH key**), or with `POST /api/v1/agents/{name}/ssh-keys`. Keep the private key on the workstation. If you set a passphrase, unlock the key in your running `ssh-agent` first with `ssh-add ~/.ssh/beacon-claude-code`.
2. **Get the machines.** `list_machines` (MCP) or `GET /api/v1/machines` returns the machines and whether the agent reaches each, with an `ssh_config` block and a `known_hosts` line.
3. **Put the block in `~/.ssh/beacon-claude-code.conf`** and the line in `~/.ssh/known_hosts`. Add `IdentityFile` and `IdentitiesOnly` to each machine's `Host` block. For `edge-1`:

   ```ssh-config
   Host edge-1
     HostName status.example.com
     Port 17002
     User edge-1
     HostKeyAlias beacon
     SendEnv BEACON_RUN BEACON_REASON
     IdentityFile ~/.ssh/beacon-claude-code
     IdentitiesOnly yes
   ```

4. **Connect.** Ask the agent to run `ssh -F ~/.ssh/beacon-claude-code.conf edge-1 hostname`. Use the same `-F` option for `scp`, `sftp` and `ssh -L`, or `rsync -e 'ssh -F ~/.ssh/beacon-claude-code.conf'`. Then check the command under **Sessions** in the console. It names the person and the agent, such as `alice / claude-code`.

The user name is the machine's name, and the session runs as the default account your access rules allow (`beacon`, unless the machine's accounts were changed). `HostKeyAlias beacon` makes ssh check Beacon's own host key, the same for every machine; Beacon checks each machine's pinned key itself. `SendEnv` passes on the agent's run and its reason ([Name the agent run](../guide/machines.md#run)).

When Beacon refuses the connection, ssh prints why and exits with 1, for example `beacon: you may not reach the machine edge-2; machines you reach: edge-1`. [Troubleshooting](../self-hosting/troubleshooting.md#the-agent-cannot-reach-a-machine) says what to do.

See also [Manage machines](../guide/machines.md), [Pause access](../guide/stop.md) and the [security model](../self-hosting/security.md#the-ssh-channel).
