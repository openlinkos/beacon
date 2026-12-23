# Receive alerts by webhook

Beacon sends signed notifications to a receiver you run, which records or relays them. It is a [notification channel](../guide/monitoring.md#channels) of type `webhook`. To notify an agent, see [Notify agents by webhook](webhooks.md).

## Configure a receiver

1. Prepare an address and a random signing secret. Use a dedicated test destination first, such as `https://notifications.example.com/beacon-test`. Use HTTPS when requests cross a network you do not control. For a receiver on the same machine, loopback HTTP works if Beacon can reach it from its own network.
2. In the console, open **Monitoring › Notification channels** and choose **Add channel**. Choose **Webhook (signed JSON)**, and give the **URL** and the **Signing secret**.
3. Tick **Default for new monitors** so that alerts of monitors that name no channel, and alerts of no monitor, go there; or add the channel to the monitors that should use it.
4. Choose **Send a test**, and when it arrives, **Add channel**.
5. Set `public_url` (**System settings › General**, **Public address**) so that notifications link to the alert.

Or add it and test it through the REST API, with a credential that has `config:write`:

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Team relay", "type": "webhook", "default": true,
       "secrets": {"url": "https://notifications.example.com/beacon-test", "signing_secret": "…"}}'
curl -fsS -X POST -H "Authorization: Bearer $BEACON_TOKEN" \
  https://status.example.com/api/v1/notification-channels/team-relay/test
```

The URL and the signing secret are sealed, and the channel says only that they are set (`secrets_set`). The test answers `ok`, or an `error` that says why it failed, such as the receiver's HTTP status. A channel does not change the cards and [phone escalation](../reference/config.md#escalation-and-acknowledgements) for the recipients.

### The older notification webhook setting

Earlier versions used the secrets `notification_webhook_url` and `notification_webhook_secret`, named by `escalation.<severity>.channel: notification_webhook`. That setting still works, is set only with `PATCH /api/v1/settings/alerting`, and sends `version` 1: without `title`, `text`, `alert.monitor`, `alert.service` and `alert.reason`, and with the title in `alert.title`.

After the upgrade, Beacon makes a default `webhook` channel from it, which sends nothing while the setting is in force. To let the channel take over, use **Clear old setting** on it, or send both secrets as `""` with `PATCH /api/v1/settings/alerting`.

## Accept a notification {#verify-and-accept-a-notification}

Beacon posts `application/json` with an `X-Beacon-Signature` header: `sha256=` followed by the hex HMAC-SHA256 of the exact body bytes. Check it in constant time before decoding JSON. Read the signing secret as text and trim surrounding whitespace. Each attempt allows 15 seconds. A redirect counts as a failed submission.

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

- `event` is `firing`, `severity_raised` (with the severity before in `alert.previous_severity`), `alert_added` (another alert began to fire in the group; `text` names it), `silence_ended` (a silence ended and the alert still fires), `ack_ended` (the same for an acknowledgement), `reminder` (when the monitor asks for reminders), `resolved` or `test` (with empty `alert` fields). More may be added: take one you do not know as news of a firing alert. `at` is an RFC 3339 timestamp. `severity` is `critical`, `warning` or `info`. Render `title` and `text` as untrusted plain text.
- `delivery` is each event's ID, also sent as the `X-Beacon-Delivery` header. Retries keep that ID and the same body. Use it as a unique key in durable storage, record the notification or enqueue the relay in the same transaction, and keep the key for the retry window. If the delivery is already recorded, return success.
- `alert.id` identifies the alert, and `alert.episode` one episode of it. An episode's `firing` comes before its `resolved`, and when the alert fires again it gets a new episode. When `public_url` is configured, `alert.url` opens the alert after a sign-in, for an account that may view or act on alerts.
- Return any `2xx` after recording or durably queuing the notification. Beacon retries a failed submission after one minute, then after doubling pauses up to an hour, across restarts, and gives up after a day. Deliveries given up are in the audit log (`channel_give_up`), and the channel shows its last error. A `2xx` says only that the receiver took it: check that people see it in the chat or on the device.

## Rehearse delivery

1. Connect a test receiver, or run the isolated check from the repository root with a Beacon binary that supports notification channels. It listens on loopback and uses temporary credentials:

   ```bash
   python3 deploy/smoke-notification-webhook.py /path/to/beacon
   ```

2. On a test Beacon with a probe location reporting, [run a drill](../guide/drills.md). The drill's alerts are the `drill` monitor's, so the channel must be a default channel or named by that monitor.
3. Check the signature of the `firing` notification and open the alert's link with a test account that has the User role. After ending the drill, check that `resolved` arrived with the same episode and a different delivery ID.
