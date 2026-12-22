# Send alerts to Slack

Beacon posts firing and recovery messages to a Slack channel through an incoming webhook. It is a [notification channel](../guide/monitoring.md#channels) of type `slack`.

## Set up the channel

1. [Enable Incoming Webhooks in a Slack app](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/) and authorise the app for the channel that should receive alerts. Use a test channel first. The webhook URL contains a credential: keep it out of version control and chat.
2. Set `public_url` (**System settings › General**, **Public address**) to the console address where recipients sign in, so that messages link to the alert.
3. In the console, open **Monitoring › Notification channels** and choose **Add channel**. Choose **Slack** and paste the webhook URL.
4. Tick **Default for new monitors** so that alerts of monitors that name no channel, and alerts of no monitor, go there; or add the channel to the monitors that should use it (**Add to every monitor** adds it to all of them).
5. Choose **Send a test**, and when it arrives, **Add channel**.

Or add it and test it through the REST API, with a credential that has `config:write`:

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Slack alerts", "type": "slack", "default": true,
       "secrets": {"webhook_url": "https://hooks.slack.com/services/…"}}'
curl -fsS -X POST -H "Authorization: Bearer $BEACON_TOKEN" \
  https://status.example.com/api/v1/notification-channels/slack-alerts/test
```

The answer to the first call gives the channel's `id`. The webhook URL is sealed, and the channel says only that it is set (`secrets_set`). The test answers `ok`, or an `error` that says why it failed, such as Slack's HTTP status. A channel does not change the cards and [phone escalation](../reference/config.md#escalation-and-acknowledgements) for the recipients.

In an HA deployment, upgrade both centres before adding the channel.

### The older Slack setting

Earlier versions used the secret `slack_webhook_url`, named by `escalation.<severity>.channel: slack`. That setting still works, and is set only with `PATCH /api/v1/settings/alerting`.

After the upgrade, Beacon makes a default `slack` channel from it, which sends nothing while the setting is in force. To let the channel take over, use **Clear old setting** on it, or send `"secrets": {"slack_webhook_url": ""}` with `PATCH /api/v1/settings/alerting`.

## Buttons in Slack {#buttons}

With **Actions from the chat** on, alerts come from your app's bot, with **Acknowledge** and **Silence** buttons. Only recipients whose Slack member ID is in **Monitoring › Notification rules** can use them.

The app needs:

- Socket Mode with an app-level token (`connections:write`), so Beacon needs no public address;
- interactivity;
- a bot token with `chat:write`, with the bot in the alert channel.

[Act on alerts from the chat](../guide/monitoring.md#chat-actions) gives the steps.

## Verify delivery {#verify-delivery-and-handover}

1. Run a [drill](../guide/drills.md) and check the firing and recovery messages in your test channel. The drill's alerts are the `drill` monitor's, so the channel must be a default channel or named by that monitor.
2. Open the alert from the message and sign in with an account that has the User role. Acknowledge the alert with a note, and have a second person confirm that they see both.
3. If a message is missing, **Monitoring › Notification channels** shows what still waits and the last error (`pending` and `last_error` in `GET /api/v1/notification-channels/{id}`).

A failed message is tried again after a minute, then after doubling pauses up to an hour, and given up after a day, which the audit log records (`channel_give_up`). An alert's firing message is sent before its recovery message, after a restart too. Slack may show a message twice when it accepted the message but its answer did not reach Beacon.
