# Try it on your laptop

You need Docker with Compose v2, `ssh-keygen` and 2 GB of free memory.

## Start the environment {#start}

```bash
git clone https://github.com/openlinkos/beacon.git
cd beacon/deploy/try
sh up.sh
```

On Windows, run it from Git Bash. Running it again is safe. When it finishes, it prints:

```text
Beacon's try environment is up (…s):
  http://localhost:17001          the console (/workspace/), REST API (/api/v1) and MCP (/mcp)
  http://localhost:18080          the demo service this environment watches

Make the first account (an owner): open this one-time link within 30 minutes:
  http://localhost:17001/workspace/setup?code=…
```

If it fails, read `docker compose logs beacon` and [Troubleshooting](../self-hosting/troubleshooting.md).

## Make your account {#account}

Open the link and choose a username, a display name and a password. This account is an owner. The link works once; `docker compose exec beacon beacon setup` prints a new one.

## Add a monitor {#monitor}

Under **Monitoring › Monitors**, choose **Add monitor**, give it a name and the address of a site of yours, and save. The check runs in a container: `localhost` there is not your computer.

## Get the alert {#notify}

1. Under **Monitoring › Notification channels**, choose **Add channel** and pick a type you have, such as Telegram, Slack, email or a webhook.
2. Fill it in, tick **Default for new monitors**, choose **Send a test**, and save once the message arrives.

Links in the messages start with `http://localhost:17001` and open only on this computer.

## Break the demo service {#break}

```bash
docker compose exec demo stop-web
```

The `demo-web` monitor is checked every 20 seconds and is down after two failures. Within about a minute, **demo-web is down** appears under **Alerts** in the console, and the message arrives on your channel.

## Repair it {#repair}

1. Under **Bastion › Machines**, choose **Connect** in the row of `demo`.
2. Run `start-web`.
3. The alert resolves after the next successful check. The session is under **Sessions**, with its recording.

## Keep a password {#vault}

Under **Vault › Items**, choose **New item**, fill in a name, a username and a password, and choose **Add item**.

## Authorise an agent {#connect}

1. Add Beacon to Claude Code:

   ```bash
   claude mcp add --transport http --scope user beacon http://localhost:17001/mcp
   ```

2. Type `/mcp` in Claude Code, choose `beacon`, and sign in through the browser.
3. On the consent page, choose **Operator**, **All machines, including ones added later** and **30 days**, then **Allow**.

Break the demo service again with `stop-web`, and ask Claude Code:

```text
demo-web is down. Use Beacon to find out why, repair it, check again and leave a note on the alert.
```

The agent's note is on the alert, and its sessions are under **Sessions**.

## Clean up {#clean}

```bash
docker compose down -v
```

This removes the containers, the volumes and the network. `deploy/try/secrets/` stays; delete it if you like.

## Next {#next}

- [On a server](../self-hosting/install.md)
- [Monitor a service](monitoring.md)
- [Manage machines](machines.md)
- [The vault](vault.md)
- [Let an agent handle alerts](on-call.md)
