# Notifications

## Add a notification channel {#add-a-channel}

An alert is handled in time when it arrives where your team already looks: the group chat, or a member's phone. Each of those places is a notification channel.

1. Open **Monitoring › Notification channels**, click **Add channel** and choose a type, such as Slack, Telegram, Microsoft Teams, Discord or email.

2. Enter what that type asks for, usually a webhook URL or a bot token. [Notification channel types](../reference/channels.md) explains where to find them.

3. Click **Send a test**. Once the message has arrived, click **Add channel**.

   ![The Add channel dialog after a test was sent](/media/guide/channel-add-en.webp)

Your first channel receives the alerts of every monitor. For channels you add later, choose under **Used for** whose alerts they receive, for example only those of the monitors that name them.

To receive only critical alerts, or only during working hours, set **Severities** and **Hours** in the same dialog.

## Handle an alert {#handle}

Follow the link in the notification, or open the alert from **Monitoring › Alerts**.

![An alert's page with the reason, the response record and the notification record](/media/guide/alert-page-en.webp)

On the alert's page you can:

- **Acknowledge**: let the rest of the team know you are dealing with it. An acknowledged alert is not escalated.
- **Silence**: stop notifications about it for a set time, or until it resolves.
- **Check again**: have every probe location check immediately, to confirm after a fix that the service is back.
- **Add note**: write down the cause and what you did. A note that begins with `public:` is shown on the [status page](status-pages.md).

The **Response record** shows what has been done so far: who acknowledged the alert, the notes, and the jobs and agents that worked on it. The cause is often a recent change, so look at **Changes before it started** for the deployments and configuration changes sent to Beacon around that time.

If someone was not notified, the **Notification record** on the page shows whether each channel sent its message, and why one failed.

## Acknowledge from the chat {#chat}

Recipients can acknowledge or silence an alert in the chat, right on the message from the Feishu app, Slack or Telegram.

1. Edit the channel and set **Actions from the chat** to **On**, and its messages get **Acknowledge** and **Silence** buttons. The Feishu app needs no setting: its cards always have a **Handle** list with the same actions, in a group or sent to each recipient directly.

2. Once the channel is saved, open **Monitoring › Notification rules**, click **Add recipient** and enter the person's ID in that chat. Only recipients can act on alerts.

The [Feishu app](../reference/channels.md#feishu-app) is created by scanning a QR code. To create a bot and find the IDs, see [Slack](../reference/channels.md#slack) and [Telegram](../reference/channels.md#telegram).

## Escalate when nobody acknowledges {#escalate}

When nobody acknowledges a critical alert, Beacon can follow it with a reminder that is harder to miss: a Feishu buzz, Pushover or Bark.

1. Add a channel of the type **Feishu app**, **Pushover** or **Bark**. For Pushover and Bark, choose **Notification rules** under **Used for**.

2. Open **Monitoring › Notification rules**. Under **Escalation**, set how long an alert can stay unacknowledged before each is sent, and click **Save**.

By default a Feishu buzz is sent after 10 minutes, Pushover after 15, and Bark not at all.

## Next {#next}

- [Run a job when something fails](healing.md)
- [Let an agent handle alerts](agent-alerts.md)
- [Pause alerts during maintenance](maintenance.md)
