# Send alerts to Slack

Beacon posts firing and recovery messages to a Slack channel through an incoming webhook, as a [notification channel](../guide/monitoring.md#channels) of type `slack`. With `public_url` set, the message opens the same incident in the console after sign-in. A responder can claim it, examine the evidence and hand it over with their Beacon account.

## Set up the channel

1. [Enable Incoming Webhooks in a Slack app](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/) and authorise the app for the channel that should receive alerts. Use a test channel for the first drill. The webhook URL contains a credential: keep it out of version control and chat.
2. Set `public_url` to the console address where recipients sign in: **Settings › General**, **Public address**.
3. In the console, open **Notification channels** and choose **Add channel**. Choose **Slack** and paste the webhook URL. Tick **Default: new monitors use this channel** so that alerts of monitors that name no channel, and alerts of no monitor, go there; or add the channel to the monitors that should use it (**Add it to every monitor now** adds it to all of them). Save, then use **Send a test**.

With the REST API, a person or standalone credential with `config:write` adds the same channel and tests it:

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Slack alerts", "type": "slack", "default": true,
       "secrets": {"webhook_url": "https://hooks.slack.com/services/…"}}'
curl -fsS -X POST -H "Authorization: Bearer $BEACON_TOKEN" \
  https://status.example.com/api/v1/notification-channels/slack-alerts/test
```

The answer to the first call gives the channel's `id`. The webhook URL is a secret: Beacon seals it, and the channel says only that it is set (`secrets_set`). The test answers `ok`, or an `error` that names Slack's answer. A channel works beside the people on call: cards, the incident chat and [phone escalation](../reference/config.md#escalation-and-acknowledgements) are unchanged.

In an HA deployment, upgrade both centres before adding the channel.

### The older Slack setting

Before notification channels, Slack was a setting of its own: the secret `slack_webhook_url` in the alerting section, which `escalation.<severity>.channel: slack` named as the route to people. It still works, and is set only through the REST API (`PATCH /api/v1/settings/alerting`). On the first start of the release with channels, a default `slack` channel was made from it. That channel stays quiet while the setting is in force. To let it take over, use **Clear the older setting** on the channel, or send `"secrets": {"slack_webhook_url": ""}` with `PATCH /api/v1/settings/alerting`.

## Buttons for the people on call {#buttons}

With **Actions from the chat** on, the channel posts as your app's bot instead of through the webhook, and its alerts carry **Acknowledge** and **Silence** buttons. The people on call press them in Slack, each known by their Slack member ID under **People on call** in **Settings › Alerting**; anyone else is told that only the people on call can act, and nothing is done. The presses reach Beacon over Socket Mode, so Beacon needs no public address. The app needs Socket Mode with an app-level token (`connections:write`), interactivity, and a bot token with `chat:write` in the alert channel. [Act on alerts from the chat](../guide/monitoring.md#chat-actions) gives the steps.

## Verify delivery and handover

Run a [drill](../guide/drills.md) and check the firing and recovery messages in your test channel. The drill's alerts are the `drill` monitor's, so the channel must be a default channel or named by that monitor. Open the alert from the message, sign in with an on-call account and have a second responder confirm they can see the handover on the same incident. The channel's row on **Notification channels** shows what still waits and the last error (`pending` and `last_error` in `GET /api/v1/notification-channels/{id}`). Verify delivery to the actual recipients in Slack.

Beacon queues messages in its database and retries failed submissions. For the same incident and channel, firing is submitted before recovery, including after a restart. A failed message is tried again after a minute, then after doubling pauses up to an hour, and given up after a day; the audit log records it (`channel_give_up`). Slack incoming webhooks have no delivery ID for deduplication, so Slack may show a duplicate if it already accepted a message whose response Beacon missed. Both copies link to the same incident.
