# Quick start

Once Beacon is [installed](install.md) and you are signed in, work through these four steps to try the features you will use most.

## 1. Monitor a website {#monitor}

Open **Monitoring › Monitors** and click **Add monitor**. Enter your site's address under **URL**, then click **Add monitor** again. After about a minute the monitor shows **Up**, which means checks are running.

![A monitor's page: up, with its uptime and response time](/media/guide/monitor-page-en.webp)

Databases, scheduled jobs and certificate expiry can be monitored in the same way, as [Monitors](monitors.md) describes.

## 2. Get alerts on your phone {#channel}

1. Open **Monitoring › Notification channels**, click **Add channel** and pick an app you already use on your phone, such as Discord, Slack or Telegram.
2. Enter the webhook URL or token it asks for. [Notification channel types](../reference/channels.md) says where to find them.
3. Click **Send a test**. Once the message reaches your phone, click **Add channel**.

![The Add channel dialog after a test was sent](/media/guide/channel-add-en.webp)

For your first channel, **Default for new monitors** and **Add to every monitor** are already ticked. Leave them so, and every monitor you have or add later sends its alerts to this channel.

## 3. Add a machine {#machine}

You need a machine whose SSH port Beacon can reach.

1. Open **Bastion › Machines**, click **Add machine**, enter a name and an address, and click **Add machine**.
2. On the machine's page, which opens next, click **Run setup**. Enter the machine's root password or private key and click **Set up**. The password or key is used for this setup only and is not kept.

![The machine's Setup tab with Run setup marked](/media/guide/machine-setup-en.webp)

The machine can be used once its status changes to **Ready**. If it never does, see [Troubleshooting](troubleshooting.md#machine-not-ready).

## 4. Run a command, then replay it {#replay}

On the machine's page, click **Connect**. A terminal opens in the browser. Type `uptime`, press Enter, then type `exit` to leave.

Then open **Bastion › Command records** and click **Replay** beside your `uptime` to watch the terminal as it was.

Whatever your colleagues and agents do on this machine later can be replayed in the same way.

![A session's replay: the terminal on the left, its commands on the right](/media/guide/replay-en.webp)

## Next {#next}

- [Invite your colleagues](people.md)
- [Store passwords in the vault](vault.md)
- [Authorise an agent to take over your work](agents.md)
