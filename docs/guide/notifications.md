# Notifications

## Add a notification channel {#add-a-channel}

A notification channel is where alerts go: a chat room, a bot, or your phone.

1. Open **Monitoring › Notification channels**, click **Add channel** and choose a type, such as Slack, Telegram, Microsoft Teams, Discord or email.

2. Fill in what that type asks for, usually a webhook URL or a bot token. [Notification channel types](../reference/channels.md) tells you where to find them.

3. Click **Send a test**. Once the message has arrived, click **Add channel**.

   ![The Add channel dialog after a test was sent](/media/guide/channel-add-en.webp)

Your first channel is used for every monitor automatically. For channels you add later, **Default for new monitors** and **Add to every monitor** decide which monitors use them.

To receive only critical alerts, or only during working hours, set **Severities** and **Hours** in the same dialog.

## Handle an alert {#handle}

When a notification arrives, follow its link, or open **Monitoring › Alerts** and open the alert.

![An alert's page with the reason, the timeline and the notification record](/media/guide/alert-page-en.webp)

From here you can:

- **Acknowledge**: tell everyone you are dealing with it. An acknowledged alert is not escalated.
- **Silence**: stop notifications about it for a while.
- **Check again**: have every probe location check once more, right now. Use it after a fix to confirm that the service really is back.
- **Add note**: write down the cause and what you did. A note that begins with `public:` is shown publicly on the [status page](status-pages.md).

If someone who should have been notified was not, look at the **Notification record** on the page. It shows whether each channel sent its message, and why one failed.

## Acknowledge from the chat {#chat}

Alert messages from the Feishu app, Slack and Telegram can carry **Acknowledge** and **Silence** buttons, so you can deal with an alert without opening Beacon.

1. Edit the channel and set **Actions from the chat** to **On**. The Feishu app needs no setting: its messages always have the buttons.

2. Open **Monitoring › Notification rules**, click **Add recipient** and enter the person's ID in that chat. The buttons only work for recipients.

For how to create the bot and where to find the IDs, see [Slack](../reference/channels.md#slack), [Telegram](../reference/channels.md#telegram) and [Feishu](../reference/channels.md#feishu-app).

## Escalate when nobody acknowledges {#escalate}

When a critical alert goes unacknowledged, Beacon can remind people in a way that is harder to miss: a Feishu buzz, Pushover or Bark.

1. Add a channel: in the list of types, choose **Feishu app**, **Pushover** or **Bark** from the group **Notification rules**.

2. Open **Monitoring › Notification rules**. Under **Escalation**, set how long an alert can wait unacknowledged before each is sent, and click **Save**.

Unless you change them, a Feishu buzz is sent after 10 minutes and Pushover after 15, and Bark is not sent. Only critical alerts escalate.

## Next {#next}

- [Run a job when something fails](healing.md)
- [Let an agent handle alerts](agent-alerts.md)
- [Quiet alerts during maintenance](maintenance.md)
