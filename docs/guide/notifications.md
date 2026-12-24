# Notifications

## Add a notification channel {#add-a-channel}

An alert is seen in time only when it arrives where you already look. A notification channel decides where alerts go: a chat room, a bot or your phone.

1. Open **Monitoring › Notification channels**, click **Add channel** and choose a type, such as Slack, Telegram, Microsoft Teams, Discord or email.

2. Enter what that type asks for, usually a webhook URL or a bot token. [Notification channel types](../reference/channels.md) explains where to find them.

3. Click **Send a test**. Once the message has arrived, click **Add channel**.

   ![The Add channel dialog after a test was sent](/media/guide/channel-add-en.webp)

Your first channel is used for every monitor. For channels you add later, **Default for new monitors** and **Add to every monitor** decide which monitors use them.

To receive only critical alerts, or only during working hours, set **Severities** and **Hours** in the same dialog.

## Handle an alert {#handle}

Follow the link in the notification, or open the alert from **Monitoring › Alerts**.

![An alert's page with the reason, the timeline and the notification record](/media/guide/alert-page-en.webp)

On the alert's page you can:

- **Acknowledge**: let the others know you are dealing with it. An acknowledged alert is not escalated.
- **Silence**: stop notifications about it for a set time.
- **Check again**: have every probe location check immediately, to confirm after a fix that the service is back.
- **Add note**: write down the cause and what you did. A note that begins with `public:` is shown on the [status page](status-pages.md).

If someone was not notified, the **Notification record** on the page shows whether each channel sent its message, and why one failed.

## Acknowledge from the chat {#chat}

Alert messages from the Feishu app, Slack and Telegram can carry **Acknowledge** and **Silence** buttons, so you can handle an alert in the chat without opening Beacon.

1. Edit the channel and set **Actions from the chat** to **On**. The Feishu app needs no setting: its messages always have the buttons.

2. Open **Monitoring › Notification rules**, click **Add recipient** and enter the person's ID in that chat. The buttons work only for recipients.

To create the bot and find the IDs, see [Slack](../reference/channels.md#slack), [Telegram](../reference/channels.md#telegram) and [Feishu](../reference/channels.md#feishu-app).

## Escalate when nobody acknowledges {#escalate}

When nobody acknowledges a critical alert, Beacon can follow it with a reminder that is harder to miss: a Feishu buzz, Pushover or Bark.

1. Add a channel: in the list of types, choose **Feishu app**, **Pushover** or **Bark** from the group **Notification rules**.

2. Open **Monitoring › Notification rules**. Under **Escalation**, set how long an alert can stay unacknowledged before each is sent, and click **Save**.

By default a Feishu buzz is sent after 10 minutes, Pushover after 15, and Bark not at all. Only critical alerts escalate.

## Next {#next}

- [Run a job when something fails](healing.md)
- [Let an agent handle alerts](agent-alerts.md)
- [Pause alerts during maintenance](maintenance.md)
