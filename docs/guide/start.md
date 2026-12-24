# Quick start

Once Beacon is [installed](install.md) and you have signed in, these four steps take you through the things you will use most.

## 1. Monitor a website {#monitor}

Open **Monitoring › Monitors** and click **Add monitor**. Enter your site's address under **URL**, then click **Add monitor** again. After about a minute the monitor shows **Up**, which means checks are running.

![A monitor's page: up, with its uptime and response time](/media/guide/monitor-page-en.webp)

You can monitor databases, scheduled jobs and certificate expiry in the same way. See [Monitors](monitors.md).

## 2. Get alerts on your phone {#channel}

When the site goes down, someone needs to hear about it.

1. Open **Monitoring › Notification channels**, click **Add channel** and pick an app you already use on your phone, such as Discord, Slack or Telegram.
2. Fill in the webhook URL or token it asks for. [Notification channel types](../reference/channels.md) tells you where to find them.
3. Click **Send a test**. Once the message reaches your phone, click **Add channel**.

![The Add channel dialog after a test was sent](/media/guide/channel-add-en.webp)

**Default for new monitors** and **Add to every monitor** are already ticked for your first channel. Leave them as they are.

## 3. Add a machine {#machine}

You need a machine whose SSH port Beacon can reach.

1. Open **Bastion › Machines**, click **Add machine**, enter a name and an address, and click **Add machine**.
2. On the machine's page, which opens next, click **Run setup**. Enter the machine's root password or private key and click **Set up**. Beacon uses it this once and does not keep it.

![The machine's Setup tab with Run setup marked](/media/guide/machine-setup-en.webp)

The machine is ready to use when its status changes to **Ready**. If it never does, work through [Troubleshooting](troubleshooting.md#machine-not-ready).

## 4. Run a command, then replay it {#replay}

On the machine's page, click **Connect**. A terminal opens in the browser. Type `uptime`, press Enter, then type `exit` to leave.

Now open **Bastion › Command records**. Your `uptime` is already in the list. Click **Replay** beside it to watch the terminal exactly as it was.

![A session's replay: the terminal on the left, its commands on the right](/media/guide/replay-en.webp)

This is how you find out later who did what on a machine.

## Next {#next}

- [Invite your colleagues](people.md)
- [Store passwords in the vault](vault.md)
- [Authorise an agent to take over your work](agents.md)
