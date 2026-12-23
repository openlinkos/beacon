# Notifications

## Add a channel {#add-a-channel}

1. Open **Monitoring › Notification channels**, press **Add channel** and choose a type, such as Slack, Telegram, Microsoft Teams, Discord or email.

2. Fill in what it needs. [Notification channel types](../reference/channels.md) says where to find it.

3. The first channel serves every monitor. For a later one, tick **Default for new monitors** or **Add to every monitor** as you need.

4. Press **Send a test**. When the message arrives, press **Add channel**.

   ![The Add channel dialog after a test was sent](/media/guide/channel-add-en.webp)

To get critical alerts only, or only in working hours, set **Severities** and **Hours** in the same dialog.

## Handle an alert {#handle}

Follow the link in the message, or open **Monitoring › Alerts**.

![An alert's page with the reason, the timeline and the notification record](/media/guide/alert-page-en.webp)

- **Acknowledge** tells everyone you are on it, and stops the escalation.
- **Silence** stops the notifications for a while.
- **Check again** has every probe location check once more, now.
- **Add note** keeps what you found. A note that begins with `public:` shows on the [status page](status-pages.md).

If a message did not arrive, look at the **Notification record**, which has the result of each channel.

## Acknowledge from the chat {#chat}

Messages from the Feishu app, Slack and Telegram can carry **Acknowledge** and **Silence** buttons:

1. In the channel, set **Actions from the chat** to **On**. The Feishu app needs no setting.

2. Open **Monitoring › Notification rules**, press **Add recipient** and give the person's ID in that chat. Only recipients can use the buttons.

Where the bot and the IDs come from: [Slack](../reference/channels.md#slack), [Telegram](../reference/channels.md#telegram), [Feishu](../reference/channels.md#feishu-app).

## Escalate when nobody acknowledges {#escalate}

1. Add a channel, and choose **Pushover** or **Bark** from the group **Notification rules** in the list of types.

2. Open **Monitoring › Notification rules**. Under **Escalation**, set how long an alert may wait before it goes to the phone, and press **Save**.

Only critical alerts escalate.

## Next {#next}

- [Run a job when something fails](healing.md)
- [Let an agent handle alerts](agent-alerts.md)
- [Quiet alerts during maintenance](maintenance.md)
