# The first ten minutes

[Install Beacon](install.md), sign in, and do these four things in turn.

## 1. Watch a website {#monitor}

Open **Monitoring › Monitors**, press **Add monitor**, type an address into **URL**, and press **Add monitor**. Within a minute it says **Up**.

![A monitor's page: up, with its uptime and response time](/media/guide/monitor-page-en.webp)

Databases, scheduled jobs and expiring certificates can be watched too: see [Monitors](monitors.md).

## 2. Get alerts on your phone {#channel}

Open **Monitoring › Notification channels**, press **Add channel** and choose an app you have on your phone, such as Discord, Slack or Telegram. Tick **Default for new monitors** and **Add to every monitor**, then press **Send a test**. When your phone has it, press **Add channel**.

![The Add channel dialog after a test was sent](/media/guide/channel-add-en.webp)

What each kind needs is under [Notification channel types](../reference/channels.md).

## 3. Add a machine {#machine}

Open **Bastion › Machines**, press **Add machine**, give a name and an address, and save. On the page that opens, press **Run setup**, give a root login once, and press **Set up**.

![The machine's Setup tab with Run setup marked](/media/guide/machine-setup-en.webp)

It is ready to use when it says **Ready**. If it does not, see [Troubleshooting](troubleshooting.md#machine-not-ready).

## 4. Run a command, then replay it {#replay}

Press **Connect**, type `uptime`, press Enter, and leave with `exit`. Open **Bastion › Command records** and press **Replay** beside the command.

![A session's replay: the terminal on the left, its commands on the right](/media/guide/replay-en.webp)

## Next {#next}

- [Authorise an agent](agents.md)
- [Invite members](people.md)
- [Keep passwords](vault.md)
