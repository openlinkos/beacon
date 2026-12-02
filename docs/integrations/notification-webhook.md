# Send alerts to a notification webhook

Beacon sends signed notifications to a receiver you run, as a [notification channel](../guide/monitoring.md#channels) of type `webhook`. The receiver can record them or relay them to your team's chat. People sign in to Beacon to acknowledge the incident, leave a note or check the evidence. Agent wake-ups use a [separate integration](webhooks.md).

## Configure a receiver

Use a dedicated test destination first, such as `https://notifications.example.com/beacon-test`, and a shared random secret. Give the receiver the same secret. Use HTTPS when requests cross a network you do not control. For a receiver on the same machine, loopback HTTP works if Beacon can reach it from its own network.

In the console, open **Notification channels** and choose **Add channel**. Choose **Webhook (signed JSON)**, and give the **URL** and the **Signing secret**. Tick **Default: new monitors use this channel** so that alerts of monitors that name no channel, and alerts of no monitor, go there; or add the channel to the monitors that should use it. Save, then use **Send a test**. Set `public_url` (**Settings › General**, **Public address**) so that notifications link to the incident.

With the REST API, a person or standalone credential with `config:write` adds the same channel and tests it:

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Team relay", "type": "webhook", "default": true,
       "secrets": {"url": "https://notifications.example.com/beacon-test", "signing_secret": "…"}}'
curl -fsS -X POST -H "Authorization: Bearer $BEACON_TOKEN" \
  https://status.example.com/api/v1/notification-channels/team-relay/test
```

The URL and the signing secret are both secrets: Beacon seals them, and the channel says only that they are set (`secrets_set`). The test sends a signed `test` event at once and answers `ok`, or an `error` that names the receiver's answer. A channel works beside the people on call: cards, the incident chat and [phone escalation](../reference/config.md#escalation-and-acknowledgements) are unchanged.

### The older notification webhook setting

Before notification channels, the notification webhook was a setting of its own: the secrets `notification_webhook_url` and `notification_webhook_secret` in the alerting section, which `escalation.<severity>.channel: notification_webhook` named as the route to people. It still works, is set only through the REST API (`PATCH /api/v1/settings/alerting`), and sends `version` 1: the same fields without `title`, `text`, `alert.monitor`, `alert.service` and `alert.reason`, with the title in `alert.title`. On the first start of the release with channels, a default `webhook` channel was made from it. That channel stays quiet while the setting is in force. To let it take over, use **Clear the older setting** on the channel, or send both secrets as `""` with `PATCH /api/v1/settings/alerting`.

## Verify and accept a notification

Beacon posts `application/json` with an `X-Beacon-Signature` header. The header is `sha256=` followed by the hex HMAC-SHA256 of the exact body bytes. Check it in constant time before decoding JSON. Read the shared secret as text and trim surrounding whitespace. Each attempt allows 15 seconds. A redirect counts as a failed submission.

```python
import hmac

def valid_signature(secret: bytes, raw_body: bytes, signature: str) -> bool:
    expected = "sha256=" + hmac.digest(secret, raw_body, "sha256").hex()
    return signature.isascii() and hmac.compare_digest(expected, signature)
```

```json
{
  "version": 2,
  "delivery": "4ba9a1c23fd8e017",
  "event": "firing",
  "at": "2026-11-03T09:24:00Z",
  "title": "[Firing] drill is down",
  "text": "Critical · http_status",
  "alert": {
    "id": "0cdfbada62dd",
    "episode": "57ee04bfe414d211",
    "severity": "critical",
    "monitor": "drill",
    "service": "drill",
    "reason": "http_status",
    "url": "https://status.example.com/workspace/sign-in?next=%2Fconsole%2Falerts%2F0cdfbada62dd%2Fepisodes%2F57ee04bfe414d211"
  }
}
```

- `event` is `firing`, `resolved`, `reminder` (while the monitor stays down, when it asks for reminders) or `test` (from **Send a test**, with empty `alert` fields). `at` is an RFC 3339 timestamp. `severity` is `critical`, `warning` or `info`. `title` and `text` are written for people in the configured language. Render them as untrusted plain text.
- Each event has an opaque `delivery` ID, also sent as the `X-Beacon-Delivery` header. Retries keep that ID and the same body. Use it as a unique key in durable storage and record the notification or enqueue the relay in the same transaction. Keep the key for the retry window. If the delivery is already recorded, return success without doing the work again.
- `alert.id` identifies the alert group, and `alert.episode` identifies one occurrence. Beacon delivers each group's notifications to a channel in order, so `firing` comes before `resolved` for an occurrence. A later recurrence of the group gets a new episode. When `public_url` is configured, `alert.url` opens the same incident through sign-in. The signed-in account needs permission to view or act on the alert.
- Return any `2xx` after recording or durably queuing the notification. Beacon retries a failed submission after one minute, then after doubling pauses up to an hour, and keeps pending deliveries across restarts for a day from queuing. Deliveries given up are recorded in the audit log (`channel_give_up`), and the channel shows its last error. A `2xx` records receiver acceptance. To verify human delivery, check the destination chat or device.

## Rehearse delivery

1. Connect a test receiver, or run the isolated check from the repository root with a local Beacon binary that supports notification channels. The check listens on loopback and uses temporary credentials. It adds a signed webhook channel, rejects the first signed request, restarts Beacon, then checks the retry ID, recovery order, signature, duplicate handling, the incident link and the channel's test.

   ```bash
   python3 deploy/smoke-notification-webhook.py /path/to/beacon
   ```

2. With two probe locations reporting on a test Beacon, [run a drill](../guide/drills.md). The drill's alerts are the `drill` monitor's, so the channel must be a default channel or named by that monitor. Check the signed `firing` notification and open the incident link with a test on-call account. After ending the drill, check that a `resolved` notification arrived with the same episode and a different delivery ID.
